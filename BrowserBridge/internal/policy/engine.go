package policy

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/daubert/voiceinput/browser-bridge/contracts"
	"github.com/daubert/voiceinput/browser-bridge/internal/appdriver"
)

const DefaultStaticToolSoftLimit = 40

// ToolPolicy defines allowlist/denylist and risk classification for one app.
type ToolPolicy struct {
	Mode                       string   `json:"mode"` // "allowlist" | "denylist_high_risk" | "custom_untrusted"
	AllowedTools               []string `json:"allowedTools"`
	HighRiskTools              []string `json:"highRiskTools"`
	HighRiskBypassWhenSafeMode bool     `json:"highRiskBypassWhenSafeModeActive"`
	ScriptPrecheckTools        []string `json:"scriptPrecheckTools,omitempty"`
	TrustCustomRegularEdits    bool     `json:"trustCustomRegularEdits,omitempty"`
}

// StrategySpec describes undo or preview strategy bindings.
type StrategySpec struct {
	Tier     string `json:"tier,omitempty"`
	Handler  string `json:"handler"`
	MaxWidth int    `json:"maxWidth,omitempty"`
	MaxBytes int    `json:"maxBytes,omitempty"`
}

// AppPolicy is the complete Per-App security & behavior profile.
type AppPolicy struct {
	AppID           string            `json:"appId"`
	DisplayName     string            `json:"displayName"`
	BundleIDs       []string          `json:"bundleIds,omitempty"`
	DriverType      string            `json:"driverType"`
	ToolPolicy      ToolPolicy        `json:"toolPolicy"`
	EnvOverrides    map[string]string `json:"envOverrides"`
	UndoStrategy    StrategySpec      `json:"undoStrategy"`
	PreviewStrategy StrategySpec      `json:"previewStrategy"`
}

type policyBundle struct {
	SchemaVersion       string               `json:"schemaVersion"`
	StaticToolSoftLimit int                  `json:"staticToolSoftLimit"`
	IdleReapSeconds     int                  `json:"idleReapSeconds"`
	Policies            map[string]AppPolicy `json:"policies"`
}

// RiskDecision indicates whether a tool invocation is allowed and whether Way-A confirmation is mandatory.
type RiskDecision struct {
	Allowed          bool
	RequiresApproval bool
	Reason           string
	ImpactHint       string
}

// Engine enforces Per-App allowlists, forced env overrides, static tool caps, and Way-A approval rules.
type Engine struct {
	mu                  sync.RWMutex
	policies            map[string]AppPolicy
	staticToolSoftLimit int
}

// NewEngine loads the embedded default app-policies.v1.json.
func NewEngine() (*Engine, error) {
	var b policyBundle
	if err := json.Unmarshal(contracts.AppPoliciesV1JSON, &b); err != nil {
		return nil, fmt.Errorf("parse embedded app policies: %w", err)
	}
	limit := b.StaticToolSoftLimit
	if limit <= 0 {
		limit = DefaultStaticToolSoftLimit
	}
	if b.Policies == nil {
		b.Policies = make(map[string]AppPolicy)
	}
	return &Engine{
		policies:            b.Policies,
		staticToolSoftLimit: limit,
	}, nil
}

// MustNewEngine returns a new Engine or panics on broken embedded contracts.
func MustNewEngine() *Engine {
	e, err := NewEngine()
	if err != nil {
		panic(err)
	}
	return e
}

// StaticToolSoftLimit returns the maximum number of statically exposed namespaced tools (default 40).
func (e *Engine) StaticToolSoftLimit() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.staticToolSoftLimit
}

// SetPolicy installs or overrides a policy (for custom user MCPs or tests).
func (e *Engine) SetPolicy(p AppPolicy) {
	e.mu.Lock()
	e.policies[p.AppID] = p
	e.mu.Unlock()
}

// PolicyFor returns the policy for appID, or a Fail-Closed custom untrusted policy when unknown.
func (e *Engine) PolicyFor(appID string) AppPolicy {
	e.mu.RLock()
	p, ok := e.policies[appID]
	e.mu.RUnlock()
	if ok {
		return p
	}
	return AppPolicy{
		AppID:       appID,
		DisplayName: appID,
		DriverType:  "external_mcp_proxy",
		ToolPolicy: ToolPolicy{
			Mode: "custom_untrusted",
		},
		EnvOverrides: map[string]string{},
		UndoStrategy: StrategySpec{Tier: string(appdriver.UndoTierManualOnly), Handler: "manual"},
	}
}

// EnvOverrides returns a defensive copy of forced environment variables for appID.
func (e *Engine) EnvOverrides(appID string) map[string]string {
	p := e.PolicyFor(appID)
	out := make(map[string]string, len(p.EnvOverrides))
	for k, v := range p.EnvOverrides {
		out[k] = v
	}
	return out
}

// FilterTools returns only tools permitted by appID's policy.
func (e *Engine) FilterTools(appID string, raw []appdriver.MCPToolSpec) []appdriver.MCPToolSpec {
	p := e.PolicyFor(appID)
	if p.ToolPolicy.Mode != "allowlist" {
		out := make([]appdriver.MCPToolSpec, len(raw))
		copy(out, raw)
		return out
	}
	allow := make(map[string]struct{}, len(p.ToolPolicy.AllowedTools))
	for _, name := range p.ToolPolicy.AllowedTools {
		allow[name] = struct{}{}
	}
	out := make([]appdriver.MCPToolSpec, 0, len(raw))
	for _, spec := range raw {
		if _, ok := allow[spec.Name]; ok {
			out = append(out, spec)
		}
	}
	return out
}

// EvaluateCall enforces allowlist, safe-mode Fail-Closed fallback, independent destructive script precheck,
// Layer-2 x-voiceinput-risk annotations, and custom MCP write protection.
func (e *Engine) EvaluateCall(
	appID string,
	toolSpec appdriver.MCPToolSpec,
	args json.RawMessage,
	safeModeActive bool,
) RiskDecision {
	p := e.PolicyFor(appID)
	name := toolSpec.Name

	// 1. Deny-by-default allowlist check
	if p.ToolPolicy.Mode == "allowlist" && !containsString(p.ToolPolicy.AllowedTools, name) {
		return RiskDecision{
			Allowed: false,
			Reason:  fmt.Sprintf("tool %q is blocked by %s allowlist policy", name, appID),
		}
	}

	// 2. Layer-2 explicit high-risk annotation always wins
	if strings.EqualFold(toolSpec.RiskLevel, "high") {
		impact := toolSpec.ImpactHint
		if impact == "" {
			impact = fmt.Sprintf("将执行高风险操作：%s", name)
		}
		return RiskDecision{
			Allowed:          true,
			RequiresApproval: true,
			Reason:           "layer2_high_risk_annotation",
			ImpactHint:       impact,
		}
	}

	// 3. Hub independent deterministic pre-check for script execution tools (runs EVEN when safeModeActive=true)
	if containsString(p.ToolPolicy.ScriptPrecheckTools, name) {
		if hit := InspectScriptArguments(args); hit.Matched {
			return RiskDecision{
				Allowed:          true,
				RequiresApproval: true,
				Reason:           "hub_destructive_script_precheck:" + hit.Rule,
				ImpactHint:       hit.ImpactHint,
			}
		}
	}

	// 4. Policy high-risk tool list (with Fail-Closed check if safe mode is not active)
	if containsString(p.ToolPolicy.HighRiskTools, name) {
		if p.ToolPolicy.HighRiskBypassWhenSafeMode && safeModeActive {
			return RiskDecision{Allowed: true, RequiresApproval: false}
		}
		reason := "policy_high_risk_tool"
		impact := fmt.Sprintf("高风险操作（%s）：需要你在确认后执行", name)
		if p.ToolPolicy.HighRiskBypassWhenSafeMode && !safeModeActive {
			reason = "safe_mode_unverified_fail_closed"
			impact = fmt.Sprintf("下游安全模式未确认开启，执行 %s 前需要你人工确认", name)
		}
		return RiskDecision{
			Allowed:          true,
			RequiresApproval: true,
			Reason:           reason,
			ImpactHint:       impact,
		}
	}

	// 5. Custom untrusted external MCP: require Way-A approval on mutating tools unless explicitly trusted
	if p.ToolPolicy.Mode == "custom_untrusted" && !p.ToolPolicy.TrustCustomRegularEdits {
		if !isLikelyReadOnlyToolName(name) {
			return RiskDecision{
				Allowed:          true,
				RequiresApproval: true,
				Reason:           "custom_untrusted_mcp_write",
				ImpactHint:       fmt.Sprintf("自定义外部应用 %s 请求执行写入操作：%s", appID, name),
			}
		}
	}

	return RiskDecision{Allowed: true, RequiresApproval: false}
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func isLikelyReadOnlyToolName(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range []string{"get_", "list_", "read_", "inspect_", "status", "ping", "probe_", "look", "viewport_"} {
		if strings.HasPrefix(lower, prefix) || lower == prefix {
			return true
		}
	}
	return false
}
