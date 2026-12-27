package appdriver

import (
	"context"
	"encoding/json"
)

// UndoTier defines the honest 3-tier rollback capability exposed to the UI and MCP clients.
type UndoTier string

const (
	UndoTierNativeTransaction UndoTier = "tier1_native_transaction"
	UndoTierHubSnapshot       UndoTier = "tier2_hub_snapshot"
	UndoTierManualOnly        UndoTier = "tier3_manual_only"
)

// AppCapabilities describes what optional VoiceInput Layer-2 capabilities a driver supports.
type AppCapabilities struct {
	SupportsContext   bool     `json:"supportsContext"`
	SupportsPreview   bool     `json:"supportsPreview"`
	SupportsHostPanel bool     `json:"supportsHostPanel"`
	UndoTier          UndoTier `json:"undoTier"`
}

// AppHealth summarizes liveness and setup state for an application driver.
type AppHealth struct {
	AppID           string `json:"appId"`
	DisplayName     string `json:"displayName"`
	Enabled         bool   `json:"enabled"`
	Installed       bool   `json:"installed"`
	Online          bool   `json:"online"`
	SafeModeActive  bool   `json:"safeModeActive,omitempty"`
	Version         string `json:"version,omitempty"`
	StatusMessage   string `json:"statusMessage,omitempty"`
	RequiresUpgrade bool   `json:"requiresUpgrade,omitempty"`
}

// AppContext carries host-document and selection metadata with redacted path hash (never plaintext path in logs).
type AppContext struct {
	AppID            string         `json:"appId"`
	DisplayName      string         `json:"displayName"`
	DocumentName     string         `json:"documentName,omitempty"`
	DocumentPathHash string         `json:"documentPathHash,omitempty"`
	SelectionSummary string         `json:"selectionSummary,omitempty"`
	DirtyState       bool           `json:"dirtyState"`
	StateFingerprint string         `json:"stateFingerprint,omitempty"`
	Extra            map[string]any `json:"extra,omitempty"`
}

// PreviewFrame holds a size-bounded (<= 800px, <= 600KB) preview capture for the HUD.
type PreviewFrame struct {
	Stage      string `json:"stage"` // "before" | "live" | "after" | "after_rollback"
	MimeType   string `json:"mimeType"`
	Base64Data string `json:"base64Data"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Bytes      int    `json:"bytes"`
	Summary    string `json:"summary,omitempty"`
}

// CheckpointHandle identifies one single-round rollback point.
type CheckpointHandle struct {
	CheckpointID    string         `json:"checkpointId"`
	AppID           string         `json:"appId"`
	TaskID          string         `json:"taskId"`
	Tier            UndoTier       `json:"tier"`
	PreTaskStateID  string         `json:"preTaskStateId,omitempty"`
	PostTaskStateID string         `json:"postTaskStateId,omitempty"`
	Metadata        map[string]any `json:"metadata,omitempty"`
	CreatedAt       int64          `json:"createdAt"`
}

// RollbackResult captures verified rollback output.
type RollbackResult struct {
	OK                   bool   `json:"ok"`
	CheckpointID         string `json:"checkpointId"`
	VerifiedStateSummary string `json:"verifiedStateSummary,omitempty"`
	DurationMs           int64  `json:"durationMs"`
}

// MCPToolSpec describes one downstream MCP tool with optional VoiceInput Layer-2 risk annotations.
type MCPToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
	RiskLevel   string         `json:"riskLevel,omitempty"`  // "low" | "medium" | "high"
	ImpactHint  string         `json:"impactHint,omitempty"` // short user-facing Chinese impact note
}

// ToolCallResult normalizes downstream MCP tool execution output.
type ToolCallResult struct {
	OK         bool           `json:"ok"`
	Text       string         `json:"text,omitempty"`
	Structured map[string]any `json:"structured,omitempty"`
	IsError    bool           `json:"isError,omitempty"`
	ErrorCode  string         `json:"errorCode,omitempty"`
	ErrorMsg   string         `json:"errorMsg,omitempty"`
	DurationMs int64          `json:"durationMs"`
}

// AppDriver is the unified abstraction across BrowserExtension, External MCP Proxies, and Layer-2 Thin Plugins.
type AppDriver interface {
	AppID() string
	DisplayName() string
	Capabilities() AppCapabilities
	ProbeHealth(ctx context.Context) (AppHealth, error)
	ListTools(ctx context.Context) ([]MCPToolSpec, error)
	CallTool(ctx context.Context, taskID string, toolName string, args json.RawMessage) (ToolCallResult, error)
	GetContext(ctx context.Context) (AppContext, error)
	CreateCheckpoint(ctx context.Context, taskID string, label string) (*CheckpointHandle, error)
	RollbackCheckpoint(ctx context.Context, handle CheckpointHandle, forceAfterManualEdit bool) (RollbackResult, error)
	CapturePreview(ctx context.Context, stage string) (*PreviewFrame, error)
	AbortTask(ctx context.Context, taskID string) error
	ShutdownIdle(ctx context.Context) error
}
