package driver

import (
	"context"
	"encoding/json"

	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// DriverCapabilities advertises optional features supported by a BrowserDriver backend.
type DriverCapabilities struct {
	SupportsAuthenticatedTabs bool `json:"supportsAuthenticatedTabs"`
	SupportsScreenshot        bool `json:"supportsScreenshot"`
	SupportsNetworkDebug      bool `json:"supportsNetworkDebug"`
}

// DriverCommand is a normalized atomic command sent to the active BrowserDriver.
type DriverCommand struct {
	CmdID             string
	TaskID            string
	ClientInstanceID  string
	TabID             int
	Action            protocol.BrowserAction
	Params            json.RawMessage
	TimeoutMs         int
	ApprovedRequestID string
}

// DriverResult is the normalized result returned by a BrowserDriver backend.
type DriverResult struct {
	CmdID     string
	OK        bool
	Data      json.RawMessage
	ErrorCode protocol.ErrorCode
	ErrorMsg  string
}

// BrowserDriver is the pluggable browser execution backend abstraction (§5.1).
// v1 ships WebExtensionDriver; v2 may mount SafariOfficialMCPDriver or ChromeCDPDriver.
type BrowserDriver interface {
	ID() string
	Capabilities() DriverCapabilities
	ListClients(ctx context.Context) ([]gateway.ClientInfo, error)
	Execute(ctx context.Context, req DriverCommand) (DriverResult, error)
	AbortTask(ctx context.Context, clientID string, taskID string) error
}
