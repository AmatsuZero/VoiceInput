package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
	"github.com/daubert/voiceinput/browser-bridge/internal/safety"
)

// ToolAuditEvent is emitted after every MCP tool execution for layered mcp_call UI telemetry.
type ToolAuditEvent struct {
	TaskID       string
	SessionID    string
	WindowID     int
	ClientID     string
	ToolName     string
	RedactedArgs map[string]any
	DurationMs   int64
	Status       string // "ok" | "error"
	ErrorCode    protocol.ErrorCode
}

type sessionContext struct {
	ownerConnID string
	isExternal  bool
	fixedTaskID string // set for internal Agent Bridge requests
}

type sessionStartInput struct {
	Goal       string `json:"goal" jsonschema:"Short description of what you plan to do in the user's browser"`
	ClientName string `json:"client_name,omitempty" jsonschema:"Name of your MCP client (e.g. Manus, Workbuddy, Doubao, Claude Desktop)"`
	Browser    string `json:"browser,omitempty" jsonschema:"Preferred browser: chrome, safari, or firefox (optional)"`
	URL        string `json:"url,omitempty" jsonschema:"Optional initial http(s) URL to navigate to after starting the session"`
}

type sessionEndInput struct {
	Summary string `json:"summary,omitempty" jsonschema:"Optional brief summary of completed work"`
}

type emptyInput struct{}

type tabsInput struct {
	Action string `json:"action" jsonschema:"One of: list, open, switch, close"`
	URL    string `json:"url,omitempty" jsonschema:"http(s) URL when action=open"`
	TabID  int    `json:"tab_id,omitempty" jsonschema:"Target tab ID when action=switch or close"`
}

type navigateInput struct {
	URL       string `json:"url" jsonschema:"Target http:// or https:// URL"`
	TabID     int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
	WaitUntil string `json:"wait_until,omitempty" jsonschema:"domcontentloaded or load"`
}

type tabOnlyInput struct {
	TabID int `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

type snapshotInput struct {
	TabID       int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
	Mode        string `json:"mode,omitempty" jsonschema:"interactive or readable"`
	MaxElements int    `json:"max_elements,omitempty" jsonschema:"Maximum interactive elements (default 150)"`
}

type screenshotInput struct {
	TabID        int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
	AnnotateRefs bool   `json:"annotate_refs,omitempty" jsonschema:"Overlay [ref] badges on screenshot"`
	Quality      string `json:"quality,omitempty" jsonschema:"standard or high"`
}

type extractTextInput struct {
	TabID    int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
	Selector string `json:"selector,omitempty" jsonschema:"Optional CSS selector"`
	MaxChars int    `json:"max_chars,omitempty" jsonschema:"Maximum characters to return (default 8000)"`
}

type clickInput struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"snapshot_id returned by the latest browser_snapshot"`
	Ref        int    `json:"ref" jsonschema:"Short integer element ref from browser_snapshot"`
	Intent     string `json:"intent" jsonschema:"Concise description of why you are clicking this element"`
	TabID      int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

type typeInput struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"snapshot_id returned by the latest browser_snapshot"`
	Ref        int    `json:"ref" jsonschema:"Short integer element ref from browser_snapshot"`
	Text       string `json:"text" jsonschema:"Text to type into the target input"`
	Clear      bool   `json:"clear,omitempty" jsonschema:"Clear existing text before typing"`
	Submit     bool   `json:"submit,omitempty" jsonschema:"Press Enter to submit after typing"`
	Intent     string `json:"intent" jsonschema:"Concise description of what you are typing"`
	TabID      int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

type selectOptionInput struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"snapshot_id returned by the latest browser_snapshot"`
	Ref        int    `json:"ref" jsonschema:"Short integer element ref from browser_snapshot"`
	Value      string `json:"value" jsonschema:"Option value or visible text"`
	Intent     string `json:"intent" jsonschema:"Concise description of selection"`
	TabID      int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

type pressKeyInput struct {
	Key        string `json:"key" jsonschema:"Keyboard key name (e.g. Enter, Escape, PageDown, ArrowDown)"`
	Intent     string `json:"intent" jsonschema:"Concise description of why pressing this key"`
	SnapshotID string `json:"snapshot_id,omitempty" jsonschema:"Optional latest snapshot_id"`
	Ref        int    `json:"ref,omitempty" jsonschema:"Optional focused element ref"`
	TabID      int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

type scrollInput struct {
	Direction  string `json:"direction,omitempty" jsonschema:"up, down, left, or right (default down)"`
	Amount     string `json:"amount,omitempty" jsonschema:"half or page (default half)"`
	SnapshotID string `json:"snapshot_id,omitempty" jsonschema:"Optional snapshot_id when scrolling a container"`
	Ref        int    `json:"ref,omitempty" jsonschema:"Optional container element ref"`
	TabID      int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

type hoverInput struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"snapshot_id returned by the latest browser_snapshot"`
	Ref        int    `json:"ref" jsonschema:"Short integer element ref from browser_snapshot"`
	TabID      int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

type waitForInput struct {
	Text      string `json:"text,omitempty" jsonschema:"Wait until visible text appears"`
	IdleMs    int    `json:"idle_ms,omitempty" jsonschema:"Wait until DOM settles for idle_ms"`
	TimeoutMs int    `json:"timeout_ms,omitempty" jsonschema:"Timeout in ms (default 10000, max 30000)"`
	TabID     int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

type takeoverInput struct {
	Reason string `json:"reason" jsonschema:"Clear explanation shown to the user (e.g. please scan QR code to log in)"`
	TabID  int    `json:"tab_id,omitempty" jsonschema:"Optional authorized tab ID"`
}

func (s *Core) registerTools(srv *mcp.Server, sc sessionContext) {
	// 1. browser_session_start (for external MCP clients: Manus / Workbuddy / Doubao / Claude Desktop / Cursor)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_session_start",
		Description: "Start a Way-A isolated browser automation session on the user's real Chrome or Safari browser. Required before calling other browser_* tools from an external MCP client.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sessionStartInput) (*mcp.CallToolResult, any, error) {
		if !sc.isExternal {
			if lease := s.leases.Active(); lease != nil {
				return textOK(fmt.Sprintf("Side-panel session already active: taskId=%s browser=%s allowedTabs=%v",
					lease.TaskID, lease.BrowserType, lease.Scope.AllowedTabIDs())), nil, nil
			}
		}
		if strings.TrimSpace(in.Goal) == "" {
			return codedToolError(protocol.ErrInvalidMessage, "goal is required"), nil, nil
		}
		lease, err := s.leases.StartExternalSession(ctx, sc.ownerConnID, in.ClientName, in.Goal, in.Browser, in.URL)
		if err != nil {
			return errResult(err), nil, nil
		}
		msg := fmt.Sprintf("Browser session started: taskId=%s browser=%s activeTab=%d allowedTabs=%v",
			lease.TaskID, lease.BrowserType, lease.Scope.ActiveTabID(), lease.Scope.AllowedTabIDs())
		if in.URL != "" {
			navRes, navErr := s.execSimpleAction(ctx, lease, lease.Scope.ActiveTabID(), protocol.ActionNavigate, map[string]any{"url": in.URL}, 15000)
			if navErr != nil {
				msg += fmt.Sprintf(" (initial navigation warning: %v)", navErr)
			} else if !navRes.OK {
				msg += fmt.Sprintf(" (initial navigation error: %s %s)", navRes.ErrorCode, navRes.ErrorMsg)
			}
		}
		return textOK(msg), nil, nil
	})

	// 2. browser_session_end
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_session_end",
		Description: "End the active external browser automation session and release the machine-wide browser lock.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in sessionEndInput) (*mcp.CallToolResult, any, error) {
		ended, err := s.leases.EndExternalSession(sc.ownerConnID, in.Summary)
		if err != nil {
			return errResult(err), nil, nil
		}
		if !ended {
			return textOK("No active external browser session owned by this client."), nil, nil
		}
		return textOK("Browser session ended and lock released."), nil, nil
	})

	// 3. browser_status
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_status",
		Description: "Inspect connected browsers, active Way-A tab scope, and current session status.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		statusObj := map[string]any{
			"taskId":        lease.TaskID,
			"origin":        lease.Origin,
			"browserType":   lease.BrowserType,
			"windowId":      lease.WindowID,
			"activeTabId":   lease.Scope.ActiveTabID(),
			"allowedTabIds": lease.Scope.AllowedTabIDs(),
		}
		b, _ := json.Marshal(statusObj)
		return textOK(string(b)), nil, nil
	})

	// 4. browser_tabs
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_tabs",
		Description: "Manage authorized tabs inside Way-A scope: action=list|open|switch|close. Only agent-opened tabs may be closed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tabsInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		switch strings.ToLower(in.Action) {
		case "list":
			b, _ := json.Marshal(map[string]any{
				"activeTabId":   lease.Scope.ActiveTabID(),
				"allowedTabIds": lease.Scope.AllowedTabIDs(),
			})
			s.emitAudit(lease, "browser_tabs", map[string]any{"action": "list"}, start, nil)
			return textOK(string(b)), nil, nil

		case "open":
			if in.URL != "" {
				if _, err := safety.CheckNavigateURL(in.URL); err != nil {
					s.emitAudit(lease, "browser_tabs", map[string]any{"action": "open"}, start, err)
					return errResult(err), nil, nil
				}
			}
			res, err := s.execSimpleAction(ctx, lease, lease.Scope.ActiveTabID(), protocol.ActionOpenTab, map[string]any{"url": in.URL}, 15000)
			if err != nil || !res.OK {
				finalErr := combineDriverErr(res, err)
				s.emitAudit(lease, "browser_tabs", map[string]any{"action": "open"}, start, finalErr)
				return errResult(finalErr), nil, nil
			}
			var opened struct {
				TabID int `json:"tabId"`
			}
			_ = json.Unmarshal(res.Data, &opened)
			if opened.TabID > 0 {
				lease.Scope.AddOpenedTab(opened.TabID)
			}
			s.emitAudit(lease, "browser_tabs", map[string]any{"action": "open", "tabId": opened.TabID}, start, nil)
			return textOK(fmt.Sprintf("Opened tab %d and added to Way-A scope.", opened.TabID)), nil, nil

		case "switch":
			if err := lease.Scope.SetActiveTab(in.TabID); err != nil {
				s.emitAudit(lease, "browser_tabs", map[string]any{"action": "switch"}, start, err)
				return errResult(err), nil, nil
			}
			res, err := s.execSimpleAction(ctx, lease, in.TabID, protocol.ActionSwitchTab, map[string]any{"tabId": in.TabID}, 15000)
			if err != nil || !res.OK {
				finalErr := combineDriverErr(res, err)
				s.emitAudit(lease, "browser_tabs", map[string]any{"action": "switch"}, start, finalErr)
				return errResult(finalErr), nil, nil
			}
			s.emitAudit(lease, "browser_tabs", map[string]any{"action": "switch", "tabId": in.TabID}, start, nil)
			return textOK(fmt.Sprintf("Switched active tab to %d.", in.TabID)), nil, nil

		case "close":
			if err := lease.Scope.CheckCloseTab(in.TabID); err != nil {
				s.emitAudit(lease, "browser_tabs", map[string]any{"action": "close"}, start, err)
				return errResult(err), nil, nil
			}
			res, err := s.execSimpleAction(ctx, lease, in.TabID, protocol.ActionCloseTab, map[string]any{"tabId": in.TabID}, 15000)
			if err != nil || !res.OK {
				finalErr := combineDriverErr(res, err)
				s.emitAudit(lease, "browser_tabs", map[string]any{"action": "close"}, start, finalErr)
				return errResult(finalErr), nil, nil
			}
			lease.Scope.RemoveClosedTab(in.TabID)
			s.emitAudit(lease, "browser_tabs", map[string]any{"action": "close", "tabId": in.TabID}, start, nil)
			return textOK(fmt.Sprintf("Closed agent-opened tab %d.", in.TabID)), nil, nil

		default:
			return codedToolError(protocol.ErrInvalidMessage, "action must be one of list, open, switch, close"), nil, nil
		}
	})

	// 5. browser_navigate
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_navigate",
		Description: "Navigate an authorized tab to an http:// or https:// URL.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in navigateInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		host, err := safety.CheckNavigateURL(in.URL)
		if err != nil {
			s.emitAudit(lease, "browser_navigate", map[string]any{}, start, err)
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionNavigate, map[string]any{
			"url":       in.URL,
			"waitUntil": in.WaitUntil,
		}, 15000)
		if err != nil || !res.OK {
			finalErr := combineDriverErr(res, err)
			s.emitAudit(lease, "browser_navigate", map[string]any{"host": host}, start, finalErr)
			return errResult(finalErr), nil, nil
		}
		s.emitAudit(lease, "browser_navigate", map[string]any{"host": host}, start, nil)
		return textOK(fmt.Sprintf("Navigated tab %d to %s.", tabID, host)), nil, nil
	})

	// 6. browser_go_back
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_go_back",
		Description: "Navigate back one history entry in an authorized tab.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tabOnlyInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionGoBack, map[string]any{}, 15000)
		if err != nil || !res.OK {
			finalErr := combineDriverErr(res, err)
			s.emitAudit(lease, "browser_go_back", nil, start, finalErr)
			return errResult(finalErr), nil, nil
		}
		s.emitAudit(lease, "browser_go_back", nil, start, nil)
		return textOK(fmt.Sprintf("Navigated back in tab %d.", tabID)), nil, nil
	})

	// 7. browser_snapshot
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_snapshot",
		Description: "Capture a compact interactive DOM snapshot with snapshot_id and short integer element [ref] numbers.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in snapshotInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		maxEl := in.MaxElements
		if maxEl <= 0 {
			maxEl = 150
		}
		compact, snapData, err := s.captureSnapshot(ctx, lease, tabID, in.Mode, maxEl)
		takeoverNeeded := false
		takeoverReason := "页面检测到登录拦截或验证码，需要你先在浏览器中手动完成验证。"
		if err != nil {
			var ce *protocol.CodedError
			if errors.As(err, &ce) && ce.Code == protocol.ErrTakeoverRequired {
				takeoverNeeded = true
				if ce.Message != "" {
					takeoverReason = ce.Message
				}
			} else {
				s.emitAudit(lease, "browser_snapshot", nil, start, err)
				return errResult(err), nil, nil
			}
		} else if snapData.Signals.LoginWall || snapData.Signals.Captcha {
			takeoverNeeded = true
		}
		// Automatically escalate login wall or captcha signals to Way-A human takeover (§10.2)!
		if takeoverNeeded {
			if err := s.gate.RequestTakeover(lease.Ctx, lease.ClientInstanceID, protocol.TakeoverRequestPayload{
				TaskID: lease.TaskID,
				TabID:  tabID,
				Reason: takeoverReason,
			}, s.makeKeepAlive(req)); err != nil {
				s.emitAudit(lease, "browser_snapshot", map[string]any{"takeover": true}, start, err)
				return errResult(err), nil, nil
			}
			// Re-snapshot cleanly after human finished login/captcha!
			compact, snapData, err = s.captureSnapshot(ctx, lease, tabID, in.Mode, maxEl)
			if err != nil {
				s.emitAudit(lease, "browser_snapshot", nil, start, err)
				return errResult(err), nil, nil
			}
		}
		s.emitAudit(lease, "browser_snapshot", map[string]any{"elements": len(snapData.Elements)}, start, nil)
		return textOK(compact), nil, nil
	})

	// 8. browser_screenshot
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_screenshot",
		Description: "Capture a compressed visible-area screenshot (JPEG) of an authorized tab when visual context is needed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in screenshotInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionScreenshot, map[string]any{
			"annotateRefs": in.AnnotateRefs,
			"quality":      in.Quality,
		}, 15000)
		if err != nil || !res.OK {
			finalErr := combineDriverErr(res, err)
			s.emitAudit(lease, "browser_screenshot", nil, start, finalErr)
			return errResult(finalErr), nil, nil
		}
		var img struct {
			DataBase64 string `json:"dataBase64"`
			DataURL    string `json:"dataUrl"`
			MIMEType   string `json:"mimeType"`
		}
		_ = json.Unmarshal(res.Data, &img)
		if img.DataBase64 == "" && img.DataURL != "" {
			if comma := strings.IndexByte(img.DataURL, ','); comma > 0 {
				header := img.DataURL[:comma]
				img.DataBase64 = img.DataURL[comma+1:]
				if img.MIMEType == "" && strings.HasPrefix(header, "data:") {
					rest := strings.TrimPrefix(header, "data:")
					if semi := strings.IndexByte(rest, ';'); semi > 0 {
						img.MIMEType = rest[:semi]
					}
				}
			}
		}
		if img.DataBase64 != "" {
			rawBytes, decErr := base64.StdEncoding.DecodeString(img.DataBase64)
			if decErr == nil {
				mime := img.MIMEType
				if mime == "" {
					mime = "image/jpeg"
				}
				s.emitAudit(lease, "browser_screenshot", map[string]any{"bytes": len(rawBytes)}, start, nil)
				return &mcp.CallToolResult{
					Content: []mcp.Content{
						&mcp.ImageContent{Data: rawBytes, MIMEType: mime},
					},
				}, nil, nil
			}
		}
		s.emitAudit(lease, "browser_screenshot", nil, start, nil)
		return textOK(string(res.Data)), nil, nil
	})

	// 9. browser_extract_text
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_extract_text",
		Description: "Extract readable text content from an authorized tab (optionally scoped by CSS selector).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in extractTextInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		maxChars := in.MaxChars
		if maxChars <= 0 {
			maxChars = 8000
		}
		extractParams := map[string]any{
			"maxChars": maxChars,
		}
		if strings.TrimSpace(in.Selector) != "" {
			extractParams["selector"] = in.Selector
		}
		res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionExtractText, extractParams, 15000)
		if err != nil || !res.OK {
			finalErr := combineDriverErr(res, err)
			s.emitAudit(lease, "browser_extract_text", nil, start, finalErr)
			return errResult(finalErr), nil, nil
		}
		s.emitAudit(lease, "browser_extract_text", nil, start, nil)
		return textOK(string(res.Data)), nil, nil
	})

	// 10. browser_click (Way-A guarded!)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_click",
		Description: "Click an element by snapshot_id and ref. High-risk buttons (submit/send/pay/delete) automatically pause for user confirmation.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in clickInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		meta, domain, err := lease.Snapshots.Lookup(tabID, in.SnapshotID, in.Ref)
		if err != nil {
			s.emitAudit(lease, "browser_click", map[string]any{"ref": in.Ref}, start, err)
			return errResult(err), nil, nil
		}
		out, err := s.execGuardedAction(ctx, req, lease, tabID, domain, protocol.ActionClick, &meta, false, "", in.Intent, map[string]any{
			"snapshotId": in.SnapshotID,
			"ref":        in.Ref,
		})
		s.emitAudit(lease, "browser_click", map[string]any{"ref": in.Ref, "host": domain}, start, err)
		if err != nil {
			return errResult(err), nil, nil
		}
		return textOK(out), nil, nil
	})

	// 11. browser_type (Way-A guarded!)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_type",
		Description: "Type text into an input element by snapshot_id and ref. Passwords or sensitive form submits automatically pause for user confirmation.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in typeInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		meta, domain, err := lease.Snapshots.Lookup(tabID, in.SnapshotID, in.Ref)
		if err != nil {
			s.emitAudit(lease, "browser_type", map[string]any{"ref": in.Ref}, start, err)
			return errResult(err), nil, nil
		}
		out, err := s.execGuardedAction(ctx, req, lease, tabID, domain, protocol.ActionType, &meta, in.Submit, "", in.Intent, map[string]any{
			"snapshotId": in.SnapshotID,
			"ref":        in.Ref,
			"text":       in.Text,
			"clear":      in.Clear,
			"submit":     in.Submit,
			"pressEnter": in.Submit,
		})
		s.emitAudit(lease, "browser_type", map[string]any{"ref": in.Ref, "host": domain, "submit": in.Submit}, start, err)
		if err != nil {
			return errResult(err), nil, nil
		}
		return textOK(out), nil, nil
	})

	// 12. browser_select_option
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_select_option",
		Description: "Select an option in a <select> element by snapshot_id and ref.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in selectOptionInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		if _, _, err := lease.Snapshots.Lookup(tabID, in.SnapshotID, in.Ref); err != nil {
			return errResult(err), nil, nil
		}
		res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionSelectOption, map[string]any{
			"snapshotId": in.SnapshotID,
			"ref":        in.Ref,
			"value":      in.Value,
		}, 15000)
		finalErr := combineDriverErr(res, err)
		s.emitAudit(lease, "browser_select_option", map[string]any{"ref": in.Ref}, start, finalErr)
		if finalErr != nil {
			return errResult(finalErr), nil, nil
		}
		return textOK("Option selected."), nil, nil
	})

	// 13. browser_press_key (Way-A guarded!)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_press_key",
		Description: "Press a keyboard key in an authorized tab. Enter inside forms or chat composers pauses for user confirmation.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in pressKeyInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		var metaPtr *safety.RefMeta
		domain := lease.Snapshots.LatestDomain(tabID)
		if in.Ref > 0 {
			if m, d, lerr := lease.Snapshots.Lookup(tabID, in.SnapshotID, in.Ref); lerr == nil {
				metaPtr = &m
				domain = d
			}
		}
		out, err := s.execGuardedAction(ctx, req, lease, tabID, domain, protocol.ActionPressKey, metaPtr, false, in.Key, in.Intent, map[string]any{
			"key": in.Key,
		})
		s.emitAudit(lease, "browser_press_key", map[string]any{"key": in.Key}, start, err)
		if err != nil {
			return errResult(err), nil, nil
		}
		return textOK(out), nil, nil
	})

	// 14. browser_scroll
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_scroll",
		Description: "Scroll the page or a specific scrollable container in an authorized tab.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in scrollInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		dir := in.Direction
		if dir == "" {
			dir = "down"
		}
		amt := in.Amount
		if amt == "" {
			amt = "half"
		}
		res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionScroll, map[string]any{
			"direction":  dir,
			"amount":     amt,
			"snapshotId": in.SnapshotID,
			"ref":        in.Ref,
		}, 15000)
		finalErr := combineDriverErr(res, err)
		s.emitAudit(lease, "browser_scroll", map[string]any{"direction": dir}, start, finalErr)
		if finalErr != nil {
			return errResult(finalErr), nil, nil
		}
		return textOK(fmt.Sprintf("Scrolled %s (%s).", dir, amt)), nil, nil
	})

	// 15. browser_hover
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_hover",
		Description: "Hover the pointer over an element by snapshot_id and ref.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in hoverInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		if _, _, err := lease.Snapshots.Lookup(tabID, in.SnapshotID, in.Ref); err != nil {
			return errResult(err), nil, nil
		}
		res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionHover, map[string]any{
			"snapshotId": in.SnapshotID,
			"ref":        in.Ref,
		}, 15000)
		finalErr := combineDriverErr(res, err)
		s.emitAudit(lease, "browser_hover", map[string]any{"ref": in.Ref}, start, finalErr)
		if finalErr != nil {
			return errResult(finalErr), nil, nil
		}
		return textOK("Hovered element."), nil, nil
	})

	// 16. browser_wait_for
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_wait_for",
		Description: "Wait for visible text or DOM idle in an authorized tab (max 30000ms).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in waitForInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		timeoutMs := in.TimeoutMs
		if timeoutMs <= 0 {
			timeoutMs = 10000
		}
		if timeoutMs > driver.MaxWaitForTimeoutMs {
			timeoutMs = driver.MaxWaitForTimeoutMs
		}
		res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionWaitFor, map[string]any{
			"text":      in.Text,
			"idleMs":    in.IdleMs,
			"timeoutMs": timeoutMs,
		}, timeoutMs)
		finalErr := combineDriverErr(res, err)
		s.emitAudit(lease, "browser_wait_for", map[string]any{"timeoutMs": timeoutMs}, start, finalErr)
		if finalErr != nil {
			return errResult(finalErr), nil, nil
		}
		return textOK("Wait condition satisfied."), nil, nil
	})

	// 17. browser_request_takeover
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_request_takeover",
		Description: "Pause automation and ask the user to manually complete login, QR code, captcha, 2FA, or local file upload in the browser.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in takeoverInput) (*mcp.CallToolResult, any, error) {
		start := time.Now()
		lease, err := s.requireLease(sc)
		if err != nil {
			return errResult(err), nil, nil
		}
		tabID, err := lease.Scope.ResolveTab(in.TabID)
		if err != nil {
			return errResult(err), nil, nil
		}
		if err := s.gate.RequestTakeover(lease.Ctx, lease.ClientInstanceID, protocol.TakeoverRequestPayload{
			TaskID: lease.TaskID,
			TabID:  tabID,
			Reason: in.Reason,
		}, s.makeKeepAlive(req)); err != nil {
			s.emitAudit(lease, "browser_request_takeover", nil, start, err)
			return errResult(err), nil, nil
		}
		// Automatically capture fresh snapshot after user resumes (§10.2)!
		compact, _, snapErr := s.captureSnapshot(ctx, lease, tabID, "interactive", 150)
		s.emitAudit(lease, "browser_request_takeover", nil, start, snapErr)
		if snapErr != nil {
			return textOK("User completed manual takeover; please call browser_snapshot to inspect updated page."), nil, nil
		}
		return textOK("User completed manual takeover. Latest page snapshot:\n" + compact), nil, nil
	})
}

func (s *Core) requireLease(sc sessionContext) (*TaskLease, error) {
	lease := s.leases.Active()
	if lease == nil {
		if sc.isExternal {
			return nil, protocol.NewCodedError(protocol.ErrUnsolicitedTaskRejected,
				"no active browser session; call browser_session_start(goal) first")
		}
		return nil, protocol.NewCodedError(protocol.ErrUnsolicitedTaskRejected, "no active task lease")
	}
	if sc.fixedTaskID != "" && lease.TaskID != sc.fixedTaskID {
		return nil, protocol.NewCodedError(protocol.ErrUnsolicitedTaskRejected, "taskId does not match active lease")
	}
	if sc.isExternal && lease.Origin == "external_mcp" && lease.OwnerConnID != sc.ownerConnID {
		return nil, protocol.NewCodedError(protocol.ErrTaskBusy, "another external client owns the active browser session")
	}
	if lease.TargetAppID != "" && lease.TargetAppID != "browser" {
		return nil, protocol.NewCodedError(protocol.ErrAppOutOfScope,
			fmt.Sprintf("active session is locked to app %q; cannot call browser_* tools", lease.TargetAppID))
	}
	lease.Touch()
	return lease, nil
}

func (s *Core) execSimpleAction(
	ctx context.Context,
	lease *TaskLease,
	tabID int,
	action protocol.BrowserAction,
	params any,
	timeoutMs int,
) (driver.DriverResult, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return driver.DriverResult{}, err
	}
	mergedCtx, cancel := mergeCancel(ctx, lease.Ctx)
	defer cancel()

	return s.driver.Execute(mergedCtx, driver.DriverCommand{
		CmdID:            protocol.NewID("cmd"),
		TaskID:           lease.TaskID,
		ClientInstanceID: lease.ClientInstanceID,
		TabID:            tabID,
		Action:           action,
		Params:           rawParams,
		TimeoutMs:        timeoutMs,
	})
}

func (s *Core) captureSnapshot(
	ctx context.Context,
	lease *TaskLease,
	tabID int,
	mode string,
	maxElements int,
) (string, safety.SnapshotData, error) {
	if mode == "" {
		mode = "interactive"
	}
	res, err := s.execSimpleAction(ctx, lease, tabID, protocol.ActionSnapshot, map[string]any{
		"mode":        mode,
		"maxElements": maxElements,
	}, 15000)
	if err != nil || !res.OK {
		return "", safety.SnapshotData{}, combineDriverErr(res, err)
	}
	var snap safety.SnapshotData
	if err := json.Unmarshal(res.Data, &snap); err != nil {
		return "", safety.SnapshotData{}, fmt.Errorf("decode snapshot payload: %w", err)
	}
	if snap.SnapshotID == "" {
		if snap.Generation > 0 {
			snap.SnapshotID = fmt.Sprintf("gen_%d", snap.Generation)
		} else {
			snap.SnapshotID = protocol.NewID("snap")
		}
	}
	compact := lease.Snapshots.Save(tabID, snap)
	return compact, snap, nil
}

func (s *Core) execGuardedAction(
	ctx context.Context,
	req *mcp.CallToolRequest,
	lease *TaskLease,
	tabID int,
	domain string,
	action protocol.BrowserAction,
	meta *safety.RefMeta,
	submit bool,
	key string,
	intent string,
	params map[string]any,
) (string, error) {
	cmdID := protocol.NewID("cmd")
	ref := 0
	if meta != nil {
		ref = meta.Ref
	}

	decision := s.riskEngine.Evaluate(action, meta, submit, key, intent)
	approvedReqID := ""

	switch decision.Level {
	case safety.RiskTakeover:
		if err := s.gate.RequestTakeover(lease.Ctx, lease.ClientInstanceID, protocol.TakeoverRequestPayload{
			TaskID: lease.TaskID,
			TabID:  tabID,
			Reason: decision.PotentialImpact,
		}, s.makeKeepAlive(req)); err != nil {
			return "", err
		}
		compact, _, snapErr := s.captureSnapshot(ctx, lease, tabID, "interactive", 150)
		if snapErr != nil {
			return "User completed manual takeover.", nil
		}
		return "User completed manual takeover. Latest page snapshot:\n" + compact, nil

	case safety.RiskHigh:
		actionSummary := fmt.Sprintf("执行 %s 操作：%s", action, decision.ElementLabel)
		if decision.ElementLabel == "" {
			actionSummary = fmt.Sprintf("执行高风险 %s 操作", action)
		}
		out, err := s.gate.RequestApproval(lease.Ctx, lease.ClientInstanceID, protocol.ApprovalRequestPayload{
			TaskID:          lease.TaskID,
			CmdID:           cmdID,
			TabID:           tabID,
			Ref:             ref,
			RiskLevel:       "high",
			Action:          action,
			Domain:          domain,
			ActionSummary:   actionSummary,
			ImpactNote:      decision.PotentialImpact,
			ElementLabel:    decision.ElementLabel,
			PotentialImpact: decision.PotentialImpact,
			AgentIntent:     intent,
		}, ref, s.makeKeepAlive(req))
		if err != nil {
			return "", err
		}
		switch out.Decision {
		case "reject":
			return "", protocol.NewCodedError(protocol.ErrApprovalRejected,
				"用户拒绝了此高风险操作，请尊重决定、停止重试同一操作。")
		case "takeover":
			if err := s.gate.RequestTakeover(lease.Ctx, lease.ClientInstanceID, protocol.TakeoverRequestPayload{
				TaskID: lease.TaskID,
				TabID:  tabID,
				Reason: "用户选择亲自完成该操作：" + decision.ElementLabel,
			}, s.makeKeepAlive(req)); err != nil {
				return "", err
			}
			compact, _, _ := s.captureSnapshot(ctx, lease, tabID, "interactive", 150)
			return "User handled action manually. Latest snapshot:\n" + compact, nil
		case "approve":
			if err := s.gate.ConsumeApprovedRequestID(out.ApprovedRequestID, lease.TaskID, cmdID, ref, domain, action); err != nil {
				return "", err
			}
			approvedReqID = out.ApprovedRequestID
		default:
			return "", protocol.NewCodedError(protocol.ErrApprovalRejected, "unrecognized approval decision")
		}
	}

	rawParams, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	mergedCtx, cancel := mergeCancel(ctx, lease.Ctx)
	defer cancel()

	res, err := s.driver.Execute(mergedCtx, driver.DriverCommand{
		CmdID:             cmdID,
		TaskID:            lease.TaskID,
		ClientInstanceID:  lease.ClientInstanceID,
		TabID:             tabID,
		Action:            action,
		Params:            rawParams,
		TimeoutMs:         driver.DefaultCommandTimeoutMs,
		ApprovedRequestID: approvedReqID,
	})
	if err != nil && res.ErrorCode == "" {
		return "", err
	}

	// Handle extension末梢复核 escalation (APPROVAL_REQUIRED / TAKEOVER_REQUIRED, §6.5 & §10.2)!
	if !res.OK && res.ErrorCode == protocol.ErrApprovalRequired && approvedReqID == "" {
		retryCmdID := protocol.NewID("cmd")
		actionSummary := fmt.Sprintf("执行 %s 操作：%s", action, decision.ElementLabel)
		out, aerr := s.gate.RequestApproval(lease.Ctx, lease.ClientInstanceID, protocol.ApprovalRequestPayload{
			TaskID:          lease.TaskID,
			CmdID:           retryCmdID,
			TabID:           tabID,
			Ref:             ref,
			RiskLevel:       "high",
			Action:          action,
			Domain:          domain,
			ActionSummary:   actionSummary,
			ImpactNote:      "浏览器插件二次风险复核检测到高风险操作，需要确认后执行",
			ElementLabel:    decision.ElementLabel,
			PotentialImpact: "浏览器插件二次风险复核检测到高风险操作，需要确认后执行",
			AgentIntent:     intent,
		}, ref, s.makeKeepAlive(req))
		if aerr != nil {
			return "", aerr
		}
		if out.Decision != "approve" {
			return "", protocol.NewCodedError(protocol.ErrApprovalRejected,
				"用户拒绝了此高风险操作，请尊重决定、停止重试。")
		}
		if err := s.gate.ConsumeApprovedRequestID(out.ApprovedRequestID, lease.TaskID, retryCmdID, ref, domain, action); err != nil {
			return "", err
		}
		res, err = s.driver.Execute(mergedCtx, driver.DriverCommand{
			CmdID:             retryCmdID,
			TaskID:            lease.TaskID,
			ClientInstanceID:  lease.ClientInstanceID,
			TabID:             tabID,
			Action:            action,
			Params:            rawParams,
			TimeoutMs:         driver.DefaultCommandTimeoutMs,
			ApprovedRequestID: out.ApprovedRequestID,
		})
	} else if !res.OK && res.ErrorCode == protocol.ErrTakeoverRequired {
		if terr := s.gate.RequestTakeover(lease.Ctx, lease.ClientInstanceID, protocol.TakeoverRequestPayload{
			TaskID: lease.TaskID,
			TabID:  tabID,
			Reason: "页面弹出登录或验证码拦截，需要你手动完成后继续。",
		}, s.makeKeepAlive(req)); terr != nil {
			return "", terr
		}
		compact, _, _ := s.captureSnapshot(ctx, lease, tabID, "interactive", 150)
		return "User completed takeover. Latest snapshot:\n" + compact, nil
	}

	if finalErr := combineDriverErr(res, err); finalErr != nil {
		return "", finalErr
	}
	if len(res.Data) > 0 {
		return string(res.Data), nil
	}
	return fmt.Sprintf("Action %s succeeded on tab %d.", action, tabID), nil
}

func (s *Core) makeKeepAlive(req *mcp.CallToolRequest) func() {
	return func() {
		if req == nil || req.Session == nil {
			return
		}
		tok := req.Params.GetProgressToken()
		if tok == nil {
			return
		}
		_ = req.Session.NotifyProgress(context.Background(), &mcp.ProgressNotificationParams{
			ProgressToken: tok,
			Message:       "waiting for user confirmation/takeover in browser",
		})
	}
}

func (s *Core) emitAudit(lease *TaskLease, toolName string, args map[string]any, start time.Time, err error) {
	if s.onAudit == nil || lease == nil {
		return
	}
	ev := ToolAuditEvent{
		TaskID:       lease.TaskID,
		SessionID:    lease.SessionID,
		WindowID:     lease.WindowID,
		ClientID:     lease.ClientInstanceID,
		ToolName:     toolName,
		RedactedArgs: args,
		DurationMs:   time.Since(start).Milliseconds(),
		Status:       "ok",
	}
	if err != nil {
		ev.Status = "error"
		var ce *protocol.CodedError
		if errors.As(err, &ce) {
			ev.ErrorCode = ce.Code
		}
	}
	s.onAudit(ev)
}

func combineDriverErr(res driver.DriverResult, err error) error {
	if res.ErrorCode != "" {
		return protocol.NewCodedError(res.ErrorCode, res.ErrorMsg)
	}
	if err != nil {
		return err
	}
	if !res.OK {
		return protocol.NewCodedError(protocol.ErrInvalidMessage, "browser command failed")
	}
	return nil
}

func textOK(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
}

func codedToolError(code protocol.ErrorCode, msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: fmt.Sprintf("[%s] %s", code, msg)},
		},
	}
}

func errResult(err error) *mcp.CallToolResult {
	var ce *protocol.CodedError
	if errors.As(err, &ce) {
		return codedToolError(ce.Code, ce.Message)
	}
	return codedToolError(protocol.ErrInvalidMessage, err.Error())
}

func mergeCancel(a, b context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(a)
	go func() {
		select {
		case <-b.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
