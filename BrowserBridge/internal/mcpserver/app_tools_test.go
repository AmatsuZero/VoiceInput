package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/daubert/voiceinput/browser-bridge/internal/appdriver"
	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/policy"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
	"github.com/daubert/voiceinput/browser-bridge/internal/safety"
)

type stubAppDriver struct {
	mu               sync.Mutex
	appID            string
	displayName      string
	safeModeActive   bool
	stateFingerprint string
	failCheckpoint   bool
	tools            []appdriver.MCPToolSpec
	calls            []string
	rollbacks        int
	previews         []string
}

func (s *stubAppDriver) AppID() string       { return s.appID }
func (s *stubAppDriver) DisplayName() string { return s.displayName }
func (s *stubAppDriver) Capabilities() appdriver.AppCapabilities {
	return appdriver.AppCapabilities{
		SupportsContext: true,
		SupportsPreview: true,
		UndoTier:        appdriver.UndoTierHubSnapshot,
	}
}
func (s *stubAppDriver) ProbeHealth(_ context.Context) (appdriver.AppHealth, error) {
	return appdriver.AppHealth{
		AppID:          s.appID,
		DisplayName:    s.displayName,
		Enabled:        true,
		Installed:      true,
		Online:         true,
		SafeModeActive: s.safeModeActive,
		Version:        "5.3.1",
	}, nil
}
func (s *stubAppDriver) ListTools(_ context.Context) ([]appdriver.MCPToolSpec, error) {
	return s.tools, nil
}
func (s *stubAppDriver) CallTool(_ context.Context, _ string, toolName string, _ json.RawMessage) (appdriver.ToolCallResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, toolName)
	s.stateFingerprint = "after_ai_edit"
	return appdriver.ToolCallResult{OK: true, Text: "executed:" + toolName}, nil
}
func (s *stubAppDriver) GetContext(_ context.Context) (appdriver.AppContext, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return appdriver.AppContext{
		AppID:            s.appID,
		DisplayName:      s.displayName,
		DocumentName:     "scene.blend",
		StateFingerprint: s.stateFingerprint,
	}, nil
}
func (s *stubAppDriver) CreateCheckpoint(_ context.Context, taskID string, _ string) (*appdriver.CheckpointHandle, error) {
	if s.failCheckpoint {
		return nil, protocol.NewCodedError(protocol.ErrCheckpointFailed, "project exceeds 500MB snapshot budget")
	}
	return &appdriver.CheckpointHandle{
		CheckpointID:   "ckpt_" + taskID,
		AppID:          s.appID,
		TaskID:         taskID,
		Tier:           appdriver.UndoTierHubSnapshot,
		PreTaskStateID: s.stateFingerprint,
		CreatedAt:      time.Now().UnixMilli(),
	}, nil
}
func (s *stubAppDriver) RollbackCheckpoint(_ context.Context, handle appdriver.CheckpointHandle, force bool) (appdriver.RollbackResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !force && handle.PostTaskStateID != "" && s.stateFingerprint != handle.PostTaskStateID {
		return appdriver.RollbackResult{}, protocol.NewCodedError(protocol.ErrPostTaskManualEdit,
			"detected manual edits after AI finished")
	}
	s.rollbacks++
	s.stateFingerprint = handle.PreTaskStateID
	return appdriver.RollbackResult{
		OK:                   true,
		CheckpointID:         handle.CheckpointID,
		VerifiedStateSummary: "restored:" + handle.PreTaskStateID,
	}, nil
}
func (s *stubAppDriver) CapturePreview(_ context.Context, stage string) (*appdriver.PreviewFrame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.previews = append(s.previews, stage)
	return &appdriver.PreviewFrame{
		Stage:      stage,
		MimeType:   "image/png",
		Base64Data: "iVBORw0KGgo=",
		Width:      800,
		Height:     450,
		Bytes:      16,
	}, nil
}
func (s *stubAppDriver) AbortTask(_ context.Context, _ string) error { return nil }
func (s *stubAppDriver) ShutdownIdle(_ context.Context) error        { return nil }

func connectInMemoryMCP(t *testing.T, core *Core) (*mcp.ClientSession, func()) {
	t.Helper()
	t1, t2 := mcp.NewInMemoryTransports()
	srv := core.NewMCPServerInstance(sessionContext{ownerConnID: "test_conn", isExternal: true})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_ = srv.Run(ctx, t1)
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		cancel()
		t.Fatalf("connect in-memory MCP client: %v", err)
	}
	return cs, func() {
		_ = cs.Close()
		cancel()
	}
}

func TestAppToolsFullLifecycleScopeLockPolicyAndManualEditGuard(t *testing.T) {
	ctx := context.Background()
	clients := gateway.NewClientRegistry()
	webDrv := driver.NewWebExtensionDriver(clients)
	gate := safety.NewGate(clients, 0, 0)
	riskEng, _ := safety.NewRiskEngine("")
	leases := NewLeaseManager(LeaseManagerOptions{Registry: clients, Driver: webDrv, Gate: gate})

	appReg := appdriver.NewRegistry(5 * time.Minute)
	blenderDrv := &stubAppDriver{
		appID:            "blender",
		displayName:      "Blender",
		safeModeActive:   true,
		stateFingerprint: "initial_scene",
		tools: []appdriver.MCPToolSpec{
			{Name: "get_scene_info", Description: "inspect scene"},
			{Name: "execute_blender_code", Description: "run bpy code"},
			{Name: "generate_hyper3d_model_via_text", Description: "cloud paid tool"},
		},
	}
	appReg.Register(appdriver.NewBrowserAppDriver(webDrv, clients))
	appReg.Register(blenderDrv)
	_ = appReg.SetEnabled(ctx, "blender", true)

	core := NewCore(CoreOptions{
		Leases:     leases,
		Driver:     webDrv,
		AppReg:     appReg,
		PolicyEng:  policy.MustNewEngine(),
		Gate:       gate,
		RiskEngine: riskEng,
	})

	var hudEvents []string
	core.SetHUDEventHandler(func(event string, _ map[string]any) {
		hudEvents = append(hudEvents, event)
	})

	var approvalSeen bool
	core.SetAppApprovalHandler(func(_ context.Context, req AppApprovalRequest) (bool, error) {
		approvalSeen = true
		if req.ToolName == "execute_blender_code" {
			return false, nil // simulate user rejecting destructive save_mainfile
		}
		return true, nil
	})

	cs, cleanup := connectInMemoryMCP(t, core)
	defer cleanup()

	// 1. Verify tools/list preserves browser_* tools AND exposes app_* + allowlisted blender__* (not hyper3d!)
	tl, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	toolSet := make(map[string]bool)
	for _, tool := range tl.Tools {
		toolSet[tool.Name] = true
	}
	for _, required := range []string{"browser_session_start", "browser_click", "app_list", "app_session_start", "app_call_tool", "app_rollback", "blender__get_scene_info", "blender__execute_blender_code"} {
		if !toolSet[required] {
			t.Fatalf("expected tool %q in tools/list", required)
		}
	}
	if toolSet["blender__generate_hyper3d_model_via_text"] {
		t.Fatalf("blocked tool must NOT appear in tools/list")
	}

	// 2. Start single-app Blender session
	startRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "app_session_start",
		Arguments: map[string]any{
			"app_id":      "blender",
			"goal":        "做一个电影感冷色调金属球体",
			"client_name": "DoubaoWork",
		},
	})
	if err != nil || startRes.IsError {
		t.Fatalf("app_session_start failed: err=%v res=%+v", err, startRes)
	}
	var started map[string]any
	_ = json.Unmarshal([]byte(startRes.Content[0].(*mcp.TextContent).Text), &started)
	sessID := started["session_id"].(string)
	ckptID := started["checkpoint_id"].(string)
	taskID := started["task_id"].(string)
	if ckptID == "" || sessID == "" {
		t.Fatalf("expected non-empty session_id and checkpoint_id, got %+v", started)
	}

	// 3. Cross-app scope lock MUST block browser_* AND photoshop via app_call_tool
	browserRes, _ := cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_status", Arguments: map[string]any{}})
	if !browserRes.IsError || !strings.Contains(browserRes.Content[0].(*mcp.TextContent).Text, string(protocol.ErrAppOutOfScope)) {
		t.Fatalf("expected APP_OUT_OF_SCOPE for browser_status during blender session, got %+v", browserRes)
	}
	psRes, _ := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "app_call_tool",
		Arguments: map[string]any{
			"session_id": sessID,
			"app_id":     "photoshop",
			"tool_name":  "list_layers",
		},
	})
	if !psRes.IsError || !strings.Contains(psRes.Content[0].(*mcp.TextContent).Text, string(protocol.ErrAppOutOfScope)) {
		t.Fatalf("expected APP_OUT_OF_SCOPE for photoshop call during blender session, got %+v", psRes)
	}

	// 4. Static client fallback app_call_tool invokes allowlisted benign code cleanly
	okRes, _ := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "app_call_tool",
		Arguments: map[string]any{
			"session_id": sessID,
			"app_id":     "blender",
			"tool_name":  "execute_blender_code",
			"arguments":  map[string]any{"code": "import bpy\nbpy.ops.mesh.primitive_uv_sphere_add()"},
		},
	})
	if okRes.IsError {
		t.Fatalf("expected benign execute_blender_code to succeed, got %+v", okRes)
	}

	// 5. Blocked tool returns TOOL_BLOCKED_BY_POLICY
	blkRes, _ := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "app_call_tool",
		Arguments: map[string]any{
			"session_id": sessID,
			"app_id":     "blender",
			"tool_name":  "generate_hyper3d_model_via_text",
		},
	})
	if !blkRes.IsError || !strings.Contains(blkRes.Content[0].(*mcp.TextContent).Text, string(protocol.ErrToolBlockedByPolicy)) {
		t.Fatalf("expected TOOL_BLOCKED_BY_POLICY, got %+v", blkRes)
	}

	// 6. Destructive script triggers Way-A approval even with safeModeActive=true
	destRes, _ := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "app_call_tool",
		Arguments: map[string]any{
			"session_id": sessID,
			"app_id":     "blender",
			"tool_name":  "execute_blender_code",
			"arguments":  map[string]any{"code": "import bpy\nbpy.ops.wm.save_mainfile()"},
		},
	})
	if !approvalSeen || !destRes.IsError || !strings.Contains(destRes.Content[0].(*mcp.TextContent).Text, string(protocol.ErrApprovalRejected)) {
		t.Fatalf("expected destructive script to invoke approval hook and be rejected, seen=%v res=%+v", approvalSeen, destRes)
	}

	// 7. End session (captures after preview & postTaskStateId)
	endRes, _ := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "app_session_end",
		Arguments: map[string]any{"session_id": sessID, "summary": "done"},
	})
	if endRes.IsError {
		t.Fatalf("app_session_end failed: %+v", endRes)
	}
	if len(core.GetPreviews(taskID)) != 2 {
		t.Fatalf("expected before+after preview frames, got %d", len(core.GetPreviews(taskID)))
	}

	// 8. Simulate user manual edit after AI round -> rollback without force MUST return POST_TASK_MANUAL_EDIT
	blenderDrv.mu.Lock()
	blenderDrv.stateFingerprint = "human_tweaked_scene"
	blenderDrv.mu.Unlock()

	rbBlocked, _ := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "app_rollback",
		Arguments: map[string]any{"checkpoint_id": ckptID},
	})
	if !rbBlocked.IsError || !strings.Contains(rbBlocked.Content[0].(*mcp.TextContent).Text, string(protocol.ErrPostTaskManualEdit)) {
		t.Fatalf("expected POST_TASK_MANUAL_EDIT guard, got %+v", rbBlocked)
	}

	// 9. Rollback with explicit user confirmation (force_after_manual_edit=true) succeeds & captures after_rollback preview
	rbOK, _ := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "app_rollback",
		Arguments: map[string]any{"checkpoint_id": ckptID, "force_after_manual_edit": true},
	})
	if rbOK.IsError || blenderDrv.rollbacks != 1 {
		t.Fatalf("expected forced rollback to succeed, res=%+v rollbacks=%d", rbOK, blenderDrv.rollbacks)
	}
	if len(core.GetPreviews(taskID)) != 3 {
		t.Fatalf("expected before+after+after_rollback previews, got %d", len(core.GetPreviews(taskID)))
	}
	if len(hudEvents) == 0 {
		t.Fatalf("expected HUD wake/preview events")
	}
}

func TestSessionEndPreservesIndependentHostLeaseOwnership(t *testing.T) {
	ctx := context.Background()
	clients := gateway.NewClientRegistry()
	webDriver := driver.NewWebExtensionDriver(clients)
	manager := NewLeaseManager(LeaseManagerOptions{Registry: clients, Driver: webDriver})
	core := NewCore(CoreOptions{Leases: manager, AppReg: appdriver.NewRegistry(time.Minute)})

	browser, err := manager.AcquireSidePanelLease(ctx, protocol.TaskStartPayload{
		TaskID: "fixture-browser", SessionID: "fixture-browser-session",
	}, gateway.ClientInfo{ClientInstanceID: "fixture-panel", BrowserType: "chrome"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.ReleaseTask(browser.TaskID) })
	if _, _, err := core.requireAppLease(sessionContext{isExternal: true, ownerConnID: "desktop"}, browser.SessionID, ""); err == nil {
		t.Fatal("app tools must decline a browser lease")
	}
	if _, ended := manager.EndAppSession("", browser.SessionID, ""); ended || manager.Active() != browser {
		t.Fatal("desktop session release changed a browser lease")
	}
	manager.ReleaseTask(browser.TaskID)

	desktop, err := manager.StartAppSession("external_mcp", "desktop", "fixture", "blender", "fixture", appdriver.UndoTierManualOnly, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.ReleaseTask(desktop.TaskID) })
	if ended, err := manager.EndExternalSession("desktop", ""); err != nil || ended || manager.Active() != desktop {
		t.Fatal("browser session release changed a desktop lease")
	}
	if _, ended := manager.EndAppSession("desktop", "", ""); ended {
		t.Fatal("app session release should require a session id")
	}
	if _, ended := manager.EndAppSession("other", desktop.SessionID, ""); ended {
		t.Fatal("app session release should require its original owner")
	}
	if _, ended := manager.EndAppSession("desktop", desktop.SessionID, ""); !ended || manager.Active() != nil {
		t.Fatal("the desktop lease owner could not end its own session")
	}
}
