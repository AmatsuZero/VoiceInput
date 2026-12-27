package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/daubert/voiceinput/browser-bridge/internal/appdriver"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// AppApprovalRequest describes a Way-A confirmation prompt for a high-risk desktop application tool call.
type AppApprovalRequest struct {
	TaskID     string
	SessionID  string
	AppID      string
	ToolName   string
	Reason     string
	ImpactHint string
	Intent     string
}

type appSessionStartInput struct {
	AppID      string `json:"app_id" jsonschema:"Target desktop app ID (e.g. blender, davinci_resolve, photoshop, sketch, figma)"`
	Goal       string `json:"goal" jsonschema:"Concise description of the creative editing goal"`
	ClientName string `json:"client_name,omitempty" jsonschema:"Name of the MCP client (e.g. Manus, WorkBuddy, Doubao, Claude Desktop)"`
}

type appGetContextInput struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"Optional active app session ID"`
	AppID     string `json:"app_id,omitempty" jsonschema:"Optional target app ID"`
}

type appCallToolInput struct {
	SessionID string         `json:"session_id" jsonschema:"Active session_id returned by app_session_start"`
	AppID     string         `json:"app_id" jsonschema:"Locked target app_id for this session"`
	ToolName  string         `json:"tool_name" jsonschema:"Downstream tool name from available_tools"`
	Arguments map[string]any `json:"arguments,omitempty" jsonschema:"JSON object arguments passed to the downstream tool"`
	Intent    string         `json:"intent,omitempty" jsonschema:"Concise description of why this tool is called"`
}

type appSessionEndInput struct {
	SessionID string `json:"session_id" jsonschema:"Active session_id returned by app_session_start"`
	Summary   string `json:"summary,omitempty" jsonschema:"Brief summary of completed edits"`
}

type appRollbackInput struct {
	SessionID            string `json:"session_id,omitempty" jsonschema:"Session ID associated with the checkpoint"`
	CheckpointID         string `json:"checkpoint_id" jsonschema:"checkpoint_id returned by app_session_start"`
	ForceAfterManualEdit bool   `json:"force_after_manual_edit,omitempty" jsonschema:"Set true only after user confirms reverting post-task manual edits"`
}

// GetPreviews returns cached Before/After preview frames for taskID (used by HUD UDS RPC).
func (s *Core) GetPreviews(taskID string) []appdriver.PreviewFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.previews[taskID]
	out := make([]appdriver.PreviewFrame, len(src))
	copy(out, src)
	return out
}

// RollbackByCheckpointID executes a verified rollback for checkpointID (invoked by HUD one-click button or app_rollback).
func (s *Core) RollbackByCheckpointID(ctx context.Context, checkpointID string, forceAfterManualEdit bool) (appdriver.RollbackResult, error) {
	if s.appReg == nil {
		return appdriver.RollbackResult{}, protocol.NewCodedError(protocol.ErrAppOffline, "app driver registry not configured")
	}
	if active := s.leases.Active(); active != nil && active.StoppingHostOp.Load() {
		return appdriver.RollbackResult{}, protocol.NewCodedError(protocol.ErrStoppingHostOp,
			"host application operation is still settling; rollback will unlock once completed")
	}
	s.mu.Lock()
	handle, ok := s.checkpoints[checkpointID]
	s.mu.Unlock()
	if !ok {
		return appdriver.RollbackResult{}, protocol.NewCodedError(protocol.ErrInvalidMessage,
			fmt.Sprintf("unknown checkpoint_id %q", checkpointID))
	}
	drv, ok := s.appReg.Get(handle.AppID)
	if !ok {
		return appdriver.RollbackResult{}, protocol.NewCodedError(protocol.ErrAppOffline,
			fmt.Sprintf("app driver %q is not registered", handle.AppID))
	}
	res, err := drv.RollbackCheckpoint(ctx, handle, forceAfterManualEdit)
	if err != nil {
		return res, err
	}
	if drv.Capabilities().SupportsPreview {
		if frame, perr := drv.CapturePreview(ctx, "after_rollback"); perr == nil && frame != nil {
			s.recordPreview(handle.TaskID, *frame)
			s.emitHUD("hud.preview_ready", map[string]any{
				"taskId": handle.TaskID,
				"appId":  handle.AppID,
				"stage":  "after_rollback",
			})
		}
	}
	return res, nil
}

func (s *Core) registerAppTools(srv *mcp.Server, sc sessionContext) {
	// 1. app_list
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_list",
		Description: "List enabled desktop applications, frontmost macOS app, health status, undo tier, and preview capabilities.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		if s.appReg == nil {
			b, _ := json.Marshal(map[string]any{"frontmostAppId": "", "apps": []any{}})
			return textOK(string(b)), nil, nil
		}
		var apps []map[string]any
		for _, entry := range s.appReg.ListCatalog() {
			item := map[string]any{
				"appId":             entry.AppID,
				"displayName":       entry.DisplayName,
				"enabled":           s.appReg.IsEnabled(entry.AppID),
				"undoTier":          entry.UndoTier,
				"supportsPreview":   entry.SupportsPreview,
				"supportsHostPanel": entry.SupportsHostPanel,
				"online":            false,
			}
			if drv, ok := s.appReg.Get(entry.AppID); ok {
				caps := drv.Capabilities()
				item["undoTier"] = caps.UndoTier
				item["supportsPreview"] = caps.SupportsPreview
				if health, err := drv.ProbeHealth(ctx); err == nil {
					item["online"] = health.Online
					item["installed"] = health.Installed
					item["safeModeActive"] = health.SafeModeActive
					item["version"] = health.Version
					item["statusMessage"] = health.StatusMessage
				}
			}
			apps = append(apps, item)
		}
		b, _ := json.Marshal(map[string]any{
			"frontmostAppId": s.appReg.FrontmostAppID(),
			"apps":           apps,
		})
		return textOK(string(b)), nil, nil
	})

	// 2. app_session_start (strict single-app scope in v1)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_session_start",
		Description: "Start a single-app desktop control session. Acquires the machine-wide task lock, wakes the floating HUD, creates a pre-task rollback checkpoint, and captures a Before preview frame.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in appSessionStartInput) (*mcp.CallToolResult, any, error) {
		if s.appReg == nil {
			return codedToolError(protocol.ErrAppOffline, "desktop app control registry is not initialized"), nil, nil
		}
		appID := strings.TrimSpace(in.AppID)
		if appID == "" || strings.TrimSpace(in.Goal) == "" {
			return codedToolError(protocol.ErrInvalidMessage, "app_id and goal are required"), nil, nil
		}
		if appID == "browser" {
			return codedToolError(protocol.ErrInvalidMessage, "use browser_session_start for browser automation"), nil, nil
		}
		if !s.appReg.IsEnabled(appID) {
			return codedToolError(protocol.ErrAppOffline, fmt.Sprintf("app %q is disabled in VoiceInput settings", appID)), nil, nil
		}
		drv, ok := s.appReg.Get(appID)
		if !ok {
			return codedToolError(protocol.ErrAppOffline, fmt.Sprintf("app %q driver is not available", appID)), nil, nil
		}
		health, herr := drv.ProbeHealth(ctx)
		if herr != nil || !health.Online {
			msg := fmt.Sprintf("app %q is offline", appID)
			if herr != nil {
				msg = herr.Error()
			} else if health.StatusMessage != "" {
				msg = health.StatusMessage
			}
			return codedToolError(protocol.ErrAppOffline, msg), nil, nil
		}

		appCtx, _ := drv.GetContext(ctx)
		origin := "external_mcp"
		if !sc.isExternal {
			origin = "hud"
		}
		lease, err := s.leases.StartAppSession(origin, sc.ownerConnID, in.ClientName, appID, in.Goal, drv.Capabilities().UndoTier, appCtx.DocumentName)
		if err != nil {
			return errResult(err), nil, nil
		}
		s.appReg.TouchUsage(appID)

		// Create pre-task checkpoint for Tier-1 / Tier-2 apps
		var ckptID string
		if drv.Capabilities().UndoTier != appdriver.UndoTierManualOnly {
			handle, cerr := drv.CreateCheckpoint(ctx, lease.TaskID, lease.Summary)
			if cerr != nil {
				// Release lock and emit checkpoint failure card so user explicitly decides cancel vs manual-undo fallback.
				s.leases.ReleaseTask(lease.TaskID)
				s.emitHUD("hud.checkpoint_failed", map[string]any{
					"taskId": lease.TaskID,
					"appId":  appID,
					"reason": cerr.Error(),
				})
				return codedToolError(protocol.ErrCheckpointFailed,
					fmt.Sprintf("pre-task checkpoint failed (%v); awaiting user decision to cancel or proceed with manual undo", cerr)), nil, nil
			}
			if handle != nil {
				lease.Checkpoint = handle
				ckptID = handle.CheckpointID
				s.mu.Lock()
				s.checkpoints[handle.CheckpointID] = *handle
				s.mu.Unlock()
			}
		}

		// Capture Before preview frame if supported
		if drv.Capabilities().SupportsPreview {
			if frame, perr := drv.CapturePreview(ctx, "before"); perr == nil && frame != nil {
				s.recordPreview(lease.TaskID, *frame)
				s.emitHUD("hud.preview_ready", map[string]any{
					"taskId": lease.TaskID,
					"appId":  appID,
					"stage":  "before",
				})
			}
		}

		rawTools, _ := drv.ListTools(ctx)
		filteredTools := s.policyEng.FilterTools(appID, rawTools)

		s.emitHUD("hud.wake", map[string]any{
			"taskId":       lease.TaskID,
			"sessionId":    lease.SessionID,
			"appId":        appID,
			"displayName":  drv.DisplayName(),
			"clientName":   lease.ExternalClientName,
			"undoTier":     drv.Capabilities().UndoTier,
			"checkpointId": ckptID,
		})

		resp := map[string]any{
			"task_id":         lease.TaskID,
			"session_id":      lease.SessionID,
			"app_id":          appID,
			"app_context":     appCtx,
			"undo_tier":       drv.Capabilities().UndoTier,
			"checkpoint_id":   ckptID,
			"available_tools": filteredTools,
		}
		b, _ := json.Marshal(resp)
		return textOK(string(b)), nil, nil
	})

	// 3. app_get_context
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_get_context",
		Description: "Fetch live document, selection, and dirty-state context for the locked target application.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in appGetContextInput) (*mcp.CallToolResult, any, error) {
		lease, drv, err := s.requireAppLease(sc, in.SessionID, in.AppID)
		if err != nil {
			return errResult(err), nil, nil
		}
		appCtx, err := drv.GetContext(ctx)
		if err != nil {
			return errResult(err), nil, nil
		}
		s.appReg.TouchUsage(lease.TargetAppID)
		b, _ := json.Marshal(appCtx)
		return textOK(string(b)), nil, nil
	})

	// 4. app_call_tool (universal fallback route for static MCP clients)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_call_tool",
		Description: "Invoke an allowlisted tool on the locked target desktop application. Works reliably even for MCP clients that do not refresh tools/list dynamically.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in appCallToolInput) (*mcp.CallToolResult, any, error) {
		rawArgs, err := json.Marshal(in.Arguments)
		if err != nil {
			return codedToolError(protocol.ErrInvalidMessage, "invalid tool arguments JSON"), nil, nil
		}
		if len(in.Arguments) == 0 {
			rawArgs = []byte("{}")
		}
		return s.dispatchAppTool(ctx, sc, in.SessionID, in.AppID, in.ToolName, rawArgs, in.Intent)
	})

	// 5. app_session_end
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_session_end",
		Description: "Finish the active desktop app session, capture After preview frame, record post-task state for manual-edit protection, and release the global lock while keeping One-Click Rollback available in the HUD.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in appSessionEndInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.SessionID) == "" {
			return codedToolError(protocol.ErrInvalidMessage, "session_id is required"), nil, nil
		}
		lease, drv, err := s.requireAppLease(sc, in.SessionID, "")
		if err != nil {
			return errResult(err), nil, nil
		}
		// Record post-task state fingerprint for human-edit rollback protection
		if lease.Checkpoint != nil {
			if postCtx, cerr := drv.GetContext(ctx); cerr == nil && postCtx.StateFingerprint != "" {
				lease.Checkpoint.PostTaskStateID = postCtx.StateFingerprint
				s.mu.Lock()
				s.checkpoints[lease.Checkpoint.CheckpointID] = *lease.Checkpoint
				s.mu.Unlock()
			}
		}
		if drv.Capabilities().SupportsPreview {
			if frame, perr := drv.CapturePreview(ctx, "after"); perr == nil && frame != nil {
				s.recordPreview(lease.TaskID, *frame)
				s.emitHUD("hud.preview_ready", map[string]any{
					"taskId": lease.TaskID,
					"appId":  lease.TargetAppID,
					"stage":  "after",
				})
			}
		}
		ended, ok := s.leases.EndAppSession(sc.ownerConnID, in.SessionID, in.Summary)
		if !ok || ended == nil {
			return textOK("No active desktop app session owned by this client."), nil, nil
		}
		resp := map[string]any{
			"ok":            true,
			"task_id":       ended.TaskID,
			"app_id":        ended.TargetAppID,
			"checkpoint_id": checkpointIDOrEmpty(ended.Checkpoint),
			"summary":       in.Summary,
		}
		b, _ := json.Marshal(resp)
		return textOK(string(b)), nil, nil
	})

	// 6. app_rollback
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "app_rollback",
		Description: "Roll back an entire desktop app editing round to its pre-task checkpoint. Detects post-task manual edits and refuses silent overwrite unless explicitly confirmed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in appRollbackInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.CheckpointID) == "" {
			return codedToolError(protocol.ErrInvalidMessage, "checkpoint_id is required"), nil, nil
		}
		res, err := s.RollbackByCheckpointID(ctx, in.CheckpointID, in.ForceAfterManualEdit)
		if err != nil {
			return errResult(err), nil, nil
		}
		b, _ := json.Marshal(res)
		return textOK(string(b)), nil, nil
	})

	// 7. Static namespaced tools (<app_id>__<tool_name>) up to soft cap (default 40)
	s.registerNamespacedAppTools(srv, sc)
}

func (s *Core) registerNamespacedAppTools(srv *mcp.Server, sc sessionContext) {
	if s.appReg == nil || s.policyEng == nil {
		return
	}
	softLimit := s.policyEng.StaticToolSoftLimit()
	added := 0
	for _, drv := range s.appReg.EnabledDrivers() {
		if drv.AppID() == "browser" || added >= softLimit {
			continue
		}
		// Only fetch cached/non-blocking tool list if driver is already reachable; never block startup.
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		rawTools, err := drv.ListTools(ctx)
		cancel()
		if err != nil {
			continue
		}
		for _, spec := range s.policyEng.FilterTools(drv.AppID(), rawTools) {
			if added >= softLimit {
				break
			}
			appID := drv.AppID()
			toolName := spec.Name
			nsName := appID + "__" + toolName
			desc := spec.Description
			if desc == "" {
				desc = fmt.Sprintf("[%s] %s", drv.DisplayName(), toolName)
			}
			mcp.AddTool(srv, &mcp.Tool{
				Name:        nsName,
				Description: desc,
			}, func(ctx context.Context, _ *mcp.CallToolRequest, raw map[string]any) (*mcp.CallToolResult, any, error) {
				b, _ := json.Marshal(raw)
				if len(raw) == 0 {
					b = []byte("{}")
				}
				return s.dispatchAppTool(ctx, sc, "", appID, toolName, b, "")
			})
			added++
		}
	}
}

func (s *Core) dispatchAppTool(
	ctx context.Context,
	sc sessionContext,
	sessionID string,
	appID string,
	toolName string,
	rawArgs json.RawMessage,
	intent string,
) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	lease, drv, err := s.requireAppLease(sc, sessionID, appID)
	if err != nil {
		return errResult(err), nil, nil
	}
	if lease.StoppingHostOp.Load() {
		return codedToolError(protocol.ErrStopped, "task stop requested; no new tool calls accepted"), nil, nil
	}

	// Lookup tool metadata for Layer-2 risk annotations & check safe-mode health
	var toolSpec = appdriver.MCPToolSpec{Name: toolName}
	if tools, terr := drv.ListTools(ctx); terr == nil {
		for _, t := range tools {
			if t.Name == toolName {
				toolSpec = t
				break
			}
		}
	}
	safeModeActive := false
	if health, herr := drv.ProbeHealth(ctx); herr == nil {
		safeModeActive = health.SafeModeActive
	}

	decision := s.policyEng.EvaluateCall(lease.TargetAppID, toolSpec, rawArgs, safeModeActive)
	if !decision.Allowed {
		err := protocol.NewCodedError(protocol.ErrToolBlockedByPolicy, decision.Reason)
		s.emitAudit(lease, lease.TargetAppID+"__"+toolName, map[string]any{"appId": lease.TargetAppID, "argBytes": len(rawArgs)}, start, err)
		return errResult(err), nil, nil
	}
	if decision.RequiresApproval {
		s.mu.Lock()
		hook := s.approvalHook
		s.mu.Unlock()
		if hook == nil {
			err := protocol.NewCodedError(protocol.ErrApprovalRequired, decision.ImpactHint)
			s.emitAudit(lease, lease.TargetAppID+"__"+toolName, map[string]any{"appId": lease.TargetAppID, "reason": decision.Reason}, start, err)
			return errResult(err), nil, nil
		}
		approved, aerr := hook(lease.Ctx, AppApprovalRequest{
			TaskID:     lease.TaskID,
			SessionID:  lease.SessionID,
			AppID:      lease.TargetAppID,
			ToolName:   toolName,
			Reason:     decision.Reason,
			ImpactHint: decision.ImpactHint,
			Intent:     intent,
		})
		if aerr != nil {
			s.emitAudit(lease, lease.TargetAppID+"__"+toolName, map[string]any{"appId": lease.TargetAppID}, start, aerr)
			return errResult(aerr), nil, nil
		}
		if !approved {
			err := protocol.NewCodedError(protocol.ErrApprovalRejected, "用户拒绝了此高风险桌面应用操作")
			s.emitAudit(lease, lease.TargetAppID+"__"+toolName, map[string]any{"appId": lease.TargetAppID}, start, err)
			return errResult(err), nil, nil
		}
	}

	s.appReg.TouchUsage(lease.TargetAppID)
	mergedCtx, cancel := mergeCancel(ctx, lease.Ctx)
	defer cancel()

	lease.BeginHostOp()
	res, callErr := drv.CallTool(mergedCtx, lease.TaskID, toolName, rawArgs)
	lease.EndHostOp()

	var auditErr error
	if callErr != nil {
		auditErr = callErr
	} else if !res.OK || res.IsError {
		code := protocol.ErrorCode(res.ErrorCode)
		if code == "" {
			code = protocol.ErrInvalidMessage
		}
		auditErr = protocol.NewCodedError(code, res.ErrorMsg)
	}
	// Privacy redaction: log only metadata (appId + argBytes + duration), never code/prompt content.
	s.emitAudit(lease, lease.TargetAppID+"__"+toolName, map[string]any{
		"appId":    lease.TargetAppID,
		"argBytes": len(rawArgs),
	}, start, auditErr)

	if auditErr != nil {
		return errResult(auditErr), nil, nil
	}
	if res.Text != "" {
		return textOK(res.Text), nil, nil
	}
	if len(res.Structured) > 0 {
		b, _ := json.Marshal(res.Structured)
		return textOK(string(b)), nil, nil
	}
	return textOK("ok"), nil, nil
}

func (s *Core) requireAppLease(sc sessionContext, sessionID string, appID string) (*TaskLease, appdriver.AppDriver, error) {
	if s.appReg == nil {
		return nil, nil, protocol.NewCodedError(protocol.ErrAppOffline, "app driver registry not configured")
	}
	lease := s.leases.Active()
	if lease == nil {
		return nil, nil, protocol.NewCodedError(protocol.ErrUnsolicitedTaskRejected,
			"no active desktop app session; call app_session_start(app_id, goal) first")
	}
	if sc.fixedTaskID != "" && lease.TaskID != sc.fixedTaskID {
		return nil, nil, protocol.NewCodedError(protocol.ErrUnsolicitedTaskRejected, "taskId does not match active lease")
	}
	if lease.TargetAppID == "" || lease.TargetAppID == "browser" {
		return nil, nil, protocol.NewCodedError(protocol.ErrAppOutOfScope, "active session is a browser session")
	}
	if sc.isExternal && (lease.Origin != "external_mcp" || lease.OwnerConnID != sc.ownerConnID) {
		return nil, nil, protocol.NewCodedError(protocol.ErrTaskBusy, "another external client owns the active session")
	}
	if sessionID != "" && lease.SessionID != sessionID {
		return nil, nil, protocol.NewCodedError(protocol.ErrUnsolicitedTaskRejected, "session_id does not match active lease")
	}
	if appID != "" && lease.TargetAppID != appID {
		return nil, nil, protocol.NewCodedError(protocol.ErrAppOutOfScope,
			fmt.Sprintf("active session is locked to app %q; cannot access %q", lease.TargetAppID, appID))
	}
	drv, ok := s.appReg.Get(lease.TargetAppID)
	if !ok {
		return nil, nil, protocol.NewCodedError(protocol.ErrAppOffline,
			fmt.Sprintf("app driver %q is not registered", lease.TargetAppID))
	}
	lease.Touch()
	return lease, drv, nil
}

func (s *Core) recordPreview(taskID string, frame appdriver.PreviewFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.previews[taskID] = append(s.previews[taskID], frame)
}

func (s *Core) emitHUD(event string, payload map[string]any) {
	s.mu.Lock()
	fn := s.onHUDEvent
	s.mu.Unlock()
	if fn != nil {
		fn(event, payload)
	}
}

func checkpointIDOrEmpty(h *appdriver.CheckpointHandle) string {
	if h == nil {
		return ""
	}
	return h.CheckpointID
}
