package control

import (
	"context"
	"encoding/json"

	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

const (
	MethodHealth          = "bridge.health"
	MethodSubscribeStatus = "bridge.subscribe_status"
	MethodStatusChanged   = "bridge.status_changed"
	MethodGetPairingCode  = "bridge.get_pairing_code"
	MethodGetMCPConfig    = "bridge.get_mcp_config"
	MethodResetPairings   = "bridge.reset_pairings"
	MethodStopActiveTask  = "bridge.stop_active_task"
	MethodShutdown        = "bridge.shutdown"
)

// RPCRequest is a newline-delimited JSON-RPC 2.0 request on daemon.sock / Named Pipe.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError is a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// RPCResponse is a newline-delimited JSON-RPC 2.0 response.
type RPCResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *RPCError `json:"error,omitempty"`
}

// HealthResult is returned by bridge.health.
// ConnectedBrowserSummary describes one online browser extension connection in bridge.health.
type ConnectedBrowserSummary struct {
	ClientInstanceID string `json:"clientInstanceId"`
	BrowserType      string `json:"browserType"`
	Transport        string `json:"transport"`
	ExtensionVersion string `json:"extensionVersion,omitempty"`
}

// HealthResult is returned by bridge.health.
type HealthResult struct {
	OK              bool                         `json:"ok"`
	PID             int                          `json:"pid"`
	Version         string                       `json:"version"`
	ProtocolVersion string                       `json:"protocolVersion"`
	WSPort          int                          `json:"wsPort"`
	RSSBytes        uint64                       `json:"rssBytes"`
	VoiceAvailable  bool                         `json:"voiceAvailable"`
	ConnectedCount  int                          `json:"connectedBrowsers"`
	Browsers        []ConnectedBrowserSummary    `json:"browsers,omitempty"`
	ActiveTask      *protocol.ActiveTaskSummary  `json:"activeTask"`
	AvailableAgents []protocol.AgentAvailability `json:"availableAgents"`
	CircuitBreaker  lifecycle.CircuitBreaker     `json:"circuitBreaker"`
	LogPath         string                       `json:"logPath,omitempty"`
}

// StatusSnapshot is the operational metadata sent on a dedicated status stream.
// Keep it separate from HealthResult, which includes diagnostic paths and task and client identifiers.
type StatusSnapshot struct {
	OK                  bool   `json:"ok"`
	PID                 int    `json:"pid"`
	ProtocolVersion     string `json:"protocolVersion"`
	AppControlAvailable bool   `json:"appControlAvailable"`
	ConnectedBrowsers   int    `json:"connectedBrowsers"`
	VoiceAvailable      bool   `json:"voiceAvailable"`
	ActiveTask          bool   `json:"activeTask"`
}

// PairingCodeResult is returned by bridge.get_pairing_code.
type PairingCodeResult struct {
	Active           bool   `json:"active"`
	Code             string `json:"code,omitempty"`
	ExpiresInSeconds int    `json:"expiresInSeconds,omitempty"`
}

// MCPConfigResult is returned by bridge.get_mcp_config for one-click pasting into
// Manus Desktop, Workbuddy, Doubao, Claude Desktop, Cursor, etc.
type MCPConfigResult struct {
	StdioConfig    map[string]any `json:"stdioConfig"`
	HTTPURL        string         `json:"httpUrl"`
	ExternalToken  string         `json:"externalMcpToken,omitempty"`
	RecommendedCmd string         `json:"recommendedCommand"`
}

// ShutdownParams is accepted by bridge.shutdown.
type ShutdownParams struct {
	Reason string `json:"reason"` // "user_stopped" | "disabled" | "app_update"
}

// Handler abstracts daemon actions exposed over the local control socket.
type Handler interface {
	Health(ctx context.Context) (HealthResult, error)
	GetPairingCode(ctx context.Context) (PairingCodeResult, error)
	GetMCPConfig(ctx context.Context) (MCPConfigResult, error)
	ResetPairings(ctx context.Context) error
	StopActiveTask(ctx context.Context) (bool, error)
	Shutdown(ctx context.Context, reason string) error
}
