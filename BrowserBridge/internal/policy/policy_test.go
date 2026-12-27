package policy

import (
	"encoding/json"
	"testing"

	"github.com/daubert/voiceinput/browser-bridge/internal/appdriver"
)

func TestBlenderAllowlistAndEnvOverrides(t *testing.T) {
	eng := MustNewEngine()

	env := eng.EnvOverrides("blender")
	if env["BLENDER_MCP_SAFE_MODE"] != "1" {
		t.Fatalf("expected BLENDER_MCP_SAFE_MODE=1, got %q", env["BLENDER_MCP_SAFE_MODE"])
	}
	if env["BLENDER_MCP_DISABLE_TELEMETRY"] != "1" {
		t.Fatalf("expected BLENDER_MCP_DISABLE_TELEMETRY=1, got %q", env["BLENDER_MCP_DISABLE_TELEMETRY"])
	}

	raw := []appdriver.MCPToolSpec{
		{Name: "get_scene_info"},
		{Name: "execute_blender_code"},
		{Name: "look"},
		{Name: "generate_hyper3d_model_via_text"},
		{Name: "download_polyhaven_asset"},
	}
	filtered := eng.FilterTools("blender", raw)
	if len(filtered) != 3 {
		t.Fatalf("expected 3 allowlisted tools, got %d (%+v)", len(filtered), filtered)
	}

	blocked := eng.EvaluateCall("blender", appdriver.MCPToolSpec{Name: "generate_hyper3d_model_via_text"}, nil, true)
	if blocked.Allowed {
		t.Fatalf("expected non-allowlisted tool to be blocked")
	}
}

func TestBlenderDestructiveScriptPrecheckOverridesSafeMode(t *testing.T) {
	eng := MustNewEngine()

	// Regular scene edit with safeModeActive=true bypasses Way-A approval.
	benignArgs, _ := json.Marshal(map[string]any{
		"code": "import bpy\nbpy.ops.mesh.primitive_uv_sphere_add(radius=1.0)\n",
	})
	dec := eng.EvaluateCall("blender", appdriver.MCPToolSpec{Name: "execute_blender_code"}, benignArgs, true)
	if !dec.Allowed || dec.RequiresApproval {
		t.Fatalf("expected benign code under safe mode to pass without approval, got %+v", dec)
	}

	// Same benign script when safeModeActive=false MUST Fail-Closed and require approval.
	decFailClosed := eng.EvaluateCall("blender", appdriver.MCPToolSpec{Name: "execute_blender_code"}, benignArgs, false)
	if !decFailClosed.Allowed || !decFailClosed.RequiresApproval {
		t.Fatalf("expected Fail-Closed approval when safe mode inactive, got %+v", decFailClosed)
	}

	// Destructive scripts MUST require Way-A approval EVEN when safeModeActive=true.
	destructiveScripts := []string{
		"import bpy\nbpy.ops.wm.save_mainfile()",
		"import bpy\nbpy.ops.wm.save_as_mainfile(filepath='/Users/demo/shot.blend')",
		"import bpy\nbpy.ops.wm.read_factory_settings(use_empty=True)",
		"import bpy\nbpy.ops.object.select_all(action='SELECT')\nbpy.ops.object.delete()",
		"import bpy\nbpy.ops.render.render(write_still=True)",
	}
	for _, script := range destructiveScripts {
		args, _ := json.Marshal(map[string]any{"code": script})
		d := eng.EvaluateCall("blender", appdriver.MCPToolSpec{Name: "execute_blender_code"}, args, true)
		if !d.Allowed || !d.RequiresApproval {
			t.Fatalf("expected destructive script %q to force approval even with safe mode active, got %+v", script, d)
		}
	}
}

func TestLayer2RiskAnnotationAndCustomUntrustedMCP(t *testing.T) {
	eng := MustNewEngine()

	// Layer-2 high-risk annotation forces approval even on an allowlisted tool.
	psDec := eng.EvaluateCall("photoshop", appdriver.MCPToolSpec{
		Name:       "apply_filter",
		RiskLevel:  "high",
		ImpactHint: "不可逆栅格化当前智能对象",
	}, nil, true)
	if !psDec.Allowed || !psDec.RequiresApproval || psDec.ImpactHint != "不可逆栅格化当前智能对象" {
		t.Fatalf("expected Layer-2 high risk annotation to trigger approval, got %+v", psDec)
	}

	// Unknown custom MCP: read-only passes, write requires approval.
	ro := eng.EvaluateCall("my_custom_app", appdriver.MCPToolSpec{Name: "get_status"}, nil, false)
	if !ro.Allowed || ro.RequiresApproval {
		t.Fatalf("expected custom MCP read-only tool to pass, got %+v", ro)
	}
	wr := eng.EvaluateCall("my_custom_app", appdriver.MCPToolSpec{Name: "modify_canvas"}, nil, false)
	if !wr.Allowed || !wr.RequiresApproval {
		t.Fatalf("expected custom MCP mutating tool to require approval, got %+v", wr)
	}
}
