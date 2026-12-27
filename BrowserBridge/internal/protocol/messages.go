package protocol

import "encoding/json"

// WindowSummary describes one open browser window reported by an extension instance.
type WindowSummary struct {
	WindowID     int   `json:"windowId"`
	Focused      bool  `json:"focused"`
	ActiveTabID  int   `json:"activeTabId,omitempty"`
	LastActiveAt int64 `json:"lastActiveAt,omitempty"`
}

// AgentAvailability describes one local external agent status in hello.ack.
type AgentAvailability struct {
	ID      string `json:"id"`     // "claude-code" | "codex"
	Label   string `json:"label"`  // "Claude Code" | "Codex"
	Ready   bool   `json:"ready"`  // true when Status == "ready"
	Status  string `json:"status"` // "ready" | "not_installed" | "not_logged_in" | "sandbox_unsupported"
	Version string `json:"version,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// ActiveTaskSummary describes the global singleton active task for cross-window awareness.
type ActiveTaskSummary struct {
	TaskID             string `json:"taskId"`
	SessionID          string `json:"sessionId"`
	Origin             string `json:"origin"` // "sidepanel" | "external_mcp"
	ExternalClientName string `json:"externalClientName,omitempty"`
	BrowserType        string `json:"browserType"`
	TargetAppID        string `json:"targetAppId,omitempty"`
	UndoTier           string `json:"undoTier,omitempty"`
	WindowID           int    `json:"windowId"`
	Summary            string `json:"summary,omitempty"`
	StartedAt          int64  `json:"startedAt"`
}

// InterruptedTaskSummary describes an interrupted task awaiting manual user decision after recovery.
type InterruptedTaskSummary struct {
	TaskID              string `json:"taskId"`
	SessionID           string `json:"sessionId"`
	Reason              string `json:"reason"` // "agent_crashed" | "bridge_restarted"
	Recoverable         bool   `json:"recoverable"`
	UncertainSideEffect bool   `json:"uncertainSideEffect,omitempty"`
}

// HelloPayload is sent by Chrome/Safari extension upon connecting.
type HelloPayload struct {
	ClientInstanceID string          `json:"clientInstanceId"`
	BrowserType      string          `json:"browserType"` // "chrome" | "safari"
	ExtensionVersion string          `json:"extensionVersion"`
	Transport        string          `json:"transport"` // "native_messaging" | "websocket"
	DeviceToken      string          `json:"deviceToken,omitempty"`
	PairToken        string          `json:"pairToken,omitempty"`
	SafariToken      string          `json:"safariToken,omitempty"`
	ActiveTaskID     string          `json:"activeTaskId,omitempty"`
	Windows          []WindowSummary `json:"windows,omitempty"`
	WindowIDs        []int           `json:"windowIds,omitempty"`
}

// HelloAckPayload is returned by daemon after authenticating hello.
type HelloAckPayload struct {
	ProtocolVersion string                  `json:"protocolVersion"`
	DaemonVersion   string                  `json:"daemonVersion"`
	HelperVersion   string                  `json:"helperVersion"`
	AvailableAgents []AgentAvailability     `json:"availableAgents"`
	VoiceAvailable  bool                    `json:"voiceAvailable"`
	ActiveTask      *ActiveTaskSummary      `json:"activeTask"`
	InterruptedTask *InterruptedTaskSummary `json:"interruptedTask,omitempty"`
	PairToken       string                  `json:"pairToken,omitempty"`
}

// PairChallengePayload initiates 6-digit Chrome WS pairing.
type PairChallengePayload struct {
	Code              string `json:"code,omitempty"`
	HelperFingerprint string `json:"helperFingerprint,omitempty"`
	ExpiresInSeconds  int    `json:"expiresInSeconds"`
	Hint              string `json:"hint,omitempty"`
}

// PairConfirmPayload verifies the 6-digit pairing code entered in Chrome Side Panel.
type PairConfirmPayload struct {
	Code             string `json:"code"`
	ClientInstanceID string `json:"clientInstanceId"`
	BrowserType      string `json:"browserType,omitempty"`
	Accepted         *bool  `json:"accepted,omitempty"`
}

// ServiceStatusPayload is emitted by thin shims or daemon when service cannot run normally.
type ServiceStatusPayload struct {
	State              string    `json:"state"` // "healthy" | "degraded" | "crashed" | "stopped_by_user" | "disabled" | "crash_loop" | "ready"
	VoiceAvailable     *bool     `json:"voiceAvailable,omitempty"`
	Code               ErrorCode `json:"code,omitempty"`
	Message            string    `json:"message"`
	CrashCount         int       `json:"crashCount,omitempty"`
	LastCrashAt        int64     `json:"lastCrashAt,omitempty"`
	DiagnosticsLogPath string    `json:"diagnosticsLogPath,omitempty"`
	CanManualRestart   bool      `json:"canManualRestart,omitempty"`
}

// TabContext carries active tab metadata from BrowserExtension task.start.
type TabContext struct {
	TabID    int    `json:"tabId"`
	URL      string `json:"url"`
	Title    string `json:"title"`
	WindowID int    `json:"windowId,omitempty"`
}

// TaskStartPayload starts a browser automation task from the extension side panel.
type TaskStartPayload struct {
	TaskID           string      `json:"taskId"`
	SessionID        string      `json:"sessionId"`
	ClientInstanceID string      `json:"clientInstanceId,omitempty"`
	AgentID          string      `json:"agentId"` // "claude-code" | "codex"
	WindowID         int         `json:"windowId"`
	AllowedTabIDs    []int       `json:"allowedTabIds"`
	Prompt           string      `json:"prompt"`
	ActiveTabContext *TabContext `json:"activeTabContext,omitempty"`
	CurrentURL       string      `json:"currentUrl,omitempty"`
	CurrentTitle     string      `json:"currentTitle,omitempty"`
}

// EffectiveURL returns the task's starting URL from either activeTabContext or flat currentUrl.
func (p TaskStartPayload) EffectiveURL() string {
	if p.ActiveTabContext != nil && p.ActiveTabContext.URL != "" {
		return p.ActiveTabContext.URL
	}
	return p.CurrentURL
}

// EffectiveTitle returns the task's starting title from either activeTabContext or flat currentTitle.
func (p TaskStartPayload) EffectiveTitle() string {
	if p.ActiveTabContext != nil && p.ActiveTabContext.Title != "" {
		return p.ActiveTabContext.Title
	}
	return p.CurrentTitle
}

// TaskExternalRequestPayload asks the extension to register/authorize an external MCP client session.
type TaskExternalRequestPayload struct {
	TaskID     string `json:"taskId"`
	SessionID  string `json:"sessionId"`
	ClientName string `json:"clientName"`
	Goal       string `json:"goal"`
	URL        string `json:"url,omitempty"`
}

// TaskExternalAcceptPayload confirms an external MCP session with its Way-A tab scope.
type TaskExternalAcceptPayload struct {
	TaskID        string `json:"taskId"`
	WindowID      int    `json:"windowId"`
	AllowedTabIDs []int  `json:"allowedTabIds"`
}

// TaskExternalRejectPayload declines an external MCP session request.
type TaskExternalRejectPayload struct {
	TaskID string `json:"taskId"`
	Reason string `json:"reason,omitempty"`
}

// TaskCancelPayload requests deterministic <=500ms task cancellation.
type TaskCancelPayload struct {
	TaskID string `json:"taskId"`
	Reason string `json:"reason,omitempty"`
}

// TaskResumePayload resumes an interrupted task after the user inspected the page.
type TaskResumePayload struct {
	TaskID    string `json:"taskId"`
	SessionID string `json:"sessionId"`
}

// TaskDiscardPayload discards an interrupted task and clears its checkpoint.
type TaskDiscardPayload struct {
	TaskID string `json:"taskId"`
}

// TaskScopeUpdatePayload adds a user-approved tab to the active session's Way-A scope.
type TaskScopeUpdatePayload struct {
	TaskID        string `json:"taskId"`
	SessionID     string `json:"sessionId"`
	AllowedTabIDs []int  `json:"allowedTabIds"`
}

// TaskEventPayload pushes layered progress or terminal task states to the extension panel.
type TaskEventPayload struct {
	Kind                string         `json:"kind"` // "step_update" | "mcp_call" | "assistant_message" | "done" | "cancelled" | "interrupted" | "error"
	TaskID              string         `json:"taskId"`
	SessionID           string         `json:"sessionId,omitempty"`
	WindowID            int            `json:"windowId,omitempty"`
	Summary             string         `json:"summary,omitempty"`
	ToolName            string         `json:"toolName,omitempty"`
	RedactedArgs        map[string]any `json:"redactedArgs,omitempty"`
	DurationMs          int64          `json:"durationMs,omitempty"`
	Status              string         `json:"status,omitempty"`
	ErrorCode           ErrorCode      `json:"errorCode,omitempty"`
	Message             string         `json:"message,omitempty"`
	Reason              string         `json:"reason,omitempty"`
	Recoverable         bool           `json:"recoverable,omitempty"`
	UncertainSideEffect bool           `json:"uncertainSideEffect,omitempty"`
}

// CommandExecPayload dispatches one atomic browser command to the extension.
type CommandExecPayload struct {
	CmdID             string          `json:"cmdId"`
	TaskID            string          `json:"taskId"`
	TabID             int             `json:"tabId"`
	Action            BrowserAction   `json:"action"`
	Params            json.RawMessage `json:"params"`
	TimeoutMs         int             `json:"timeoutMs"`
	ApprovedRequestID string          `json:"approvedRequestId,omitempty"`
}

// CommandResultError mirrors BrowserExtension's nested command.result.error object.
type CommandResultError struct {
	Code    ErrorCode      `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// CommandResultPayload returns the outcome of a command.exec from the extension.
type CommandResultPayload struct {
	CmdID     string              `json:"cmdId"`
	TaskID    string              `json:"taskId"`
	OK        bool                `json:"ok"`
	Data      json.RawMessage     `json:"data,omitempty"`
	Payload   json.RawMessage     `json:"payload,omitempty"`
	ErrorCode ErrorCode           `json:"errorCode,omitempty"`
	ErrorMsg  string              `json:"errorMessage,omitempty"`
	Error     *CommandResultError `json:"error,omitempty"`
}

// Normalize harmonizes BrowserExtension's (`payload` + `error`) and legacy (`data` + `errorCode`) encodings.
func (r *CommandResultPayload) Normalize() {
	if len(r.Data) == 0 && len(r.Payload) > 0 {
		r.Data = r.Payload
	}
	if r.Error != nil {
		if r.ErrorCode == "" {
			r.ErrorCode = r.Error.Code
		}
		if r.ErrorMsg == "" {
			r.ErrorMsg = r.Error.Message
		}
	}
}

// CommandAbortPayload tells the extension to trip its <=100ms local stop breaker for taskId.
type CommandAbortPayload struct {
	TaskID string `json:"taskId"`
}

// CommandQueryCachePayload queries the extension's idempotent cmdId result cache after reconnect.
type CommandQueryCachePayload struct {
	CmdID  string `json:"cmdId"`
	TaskID string `json:"taskId"`
}

// ApprovalRequestPayload asks the user to confirm a high-risk action (Way-A long hold >=5min).
type ApprovalRequestPayload struct {
	RequestID       string        `json:"requestId"`
	TaskID          string        `json:"taskId"`
	CmdID           string        `json:"cmdId"`
	TabID           int           `json:"tabId"`
	Ref             int           `json:"ref,omitempty"`
	RiskLevel       string        `json:"riskLevel,omitempty"`
	Action          BrowserAction `json:"action"`
	Domain          string        `json:"domain"`
	ActionSummary   string        `json:"actionSummary,omitempty"`
	ImpactNote      string        `json:"impactNote,omitempty"`
	ElementLabel    string        `json:"elementLabel"`
	PotentialImpact string        `json:"potentialImpact"`
	AgentIntent     string        `json:"agentIntent"`
	TimeoutSeconds  int           `json:"timeoutSeconds"`
}

// ApprovalRespondPayload carries the user's decision from the confirmation card.
type ApprovalRespondPayload struct {
	RequestID string `json:"requestId"`
	TaskID    string `json:"taskId"`
	Decision  string `json:"decision"` // "approve" | "reject" | "takeover"
}

// ApprovalExpiredPayload notifies the extension to dismiss an expired confirmation card.
type ApprovalExpiredPayload struct {
	RequestID string `json:"requestId"`
	TaskID    string `json:"taskId"`
}

// TakeoverRequestPayload asks the user to manually handle login, 2FA, captcha, or file upload.
type TakeoverRequestPayload struct {
	RequestID      string `json:"requestId"`
	TaskID         string `json:"taskId"`
	TabID          int    `json:"tabId"`
	Reason         string `json:"reason"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
}

// TakeoverResumePayload notifies daemon that the user finished manual takeover.
type TakeoverResumePayload struct {
	RequestID string `json:"requestId"`
	TaskID    string `json:"taskId"`
}

// VoiceControlPayload starts, stops, or cancels local VoiceInput dictation from the side panel.
type VoiceControlPayload struct {
	RequestID        string `json:"requestId,omitempty"`
	ClientInstanceID string `json:"clientInstanceId,omitempty"`
	WindowID         int    `json:"windowId,omitempty"`
	TaskID           string `json:"taskId,omitempty"`
	PolishMode       string `json:"polishMode,omitempty"` // "light" | "formal" | "raw"
	LanguageHint     string `json:"languageHint,omitempty"`
}

// VoiceTranscriptPayload streams real-time VoiceInput dictation updates to the side panel.
type VoiceTranscriptPayload struct {
	RequestID       string    `json:"requestId,omitempty"`
	WindowID        int       `json:"windowId"`
	Kind            string    `json:"kind"` // "level" | "partial" | "polishing" | "final" | "error"
	Text            string    `json:"text,omitempty"`
	RawText         string    `json:"rawText,omitempty"`
	RmsDb           float64   `json:"rmsDb,omitempty"`
	NormalizedLevel float64   `json:"normalizedLevel,omitempty"`
	AudioLevel      float64   `json:"audioLevel,omitempty"`
	DurationMs      int64     `json:"durationMs,omitempty"`
	Code            ErrorCode `json:"code,omitempty"`
	ErrorCode       ErrorCode `json:"errorCode,omitempty"`
	Message         string    `json:"message,omitempty"`
}

// VoiceStatusPayload notifies extensions when VoiceInput main app connects or disconnects.
type VoiceStatusPayload struct {
	VoiceAvailable bool      `json:"voiceAvailable"`
	Reason         ErrorCode `json:"reason,omitempty"`
}
