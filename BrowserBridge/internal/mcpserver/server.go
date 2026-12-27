package mcpserver

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/daubert/voiceinput/browser-bridge/internal/appdriver"
	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/logging"
	"github.com/daubert/voiceinput/browser-bridge/internal/policy"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
	"github.com/daubert/voiceinput/browser-bridge/internal/safety"
)

// Core is the Unified Browser MCP Server backing both Streamable HTTP (/mcp)
// and `voiceinput-bridge mcp-stdio` for any standard MCP client.
type Core struct {
	leases     *LeaseManager
	driver     driver.BrowserDriver
	appReg     *appdriver.Registry
	policyEng  *policy.Engine
	gate       *safety.Gate
	riskEngine *safety.RiskEngine
	pairing    *gateway.PairingManager
	logger     *logging.RedactedLogger

	mu           sync.Mutex
	onAudit      func(ToolAuditEvent)
	onHUDEvent   func(event string, payload map[string]any)
	checkpoints  map[string]appdriver.CheckpointHandle
	previews     map[string][]appdriver.PreviewFrame
	approvalHook func(ctx context.Context, req AppApprovalRequest) (bool, error)
}

// CoreOptions configures the Unified Browser MCP Core.
type CoreOptions struct {
	Leases     *LeaseManager
	Driver     driver.BrowserDriver
	AppReg     *appdriver.Registry
	PolicyEng  *policy.Engine
	Gate       *safety.Gate
	RiskEngine *safety.RiskEngine
	Pairing    *gateway.PairingManager
	Logger     *logging.RedactedLogger
}

// NewCore constructs the Unified Browser MCP Core.
func NewCore(opts CoreOptions) *Core {
	pol := opts.PolicyEng
	if pol == nil {
		pol = policy.MustNewEngine()
	}
	return &Core{
		leases:      opts.Leases,
		driver:      opts.Driver,
		appReg:      opts.AppReg,
		policyEng:   pol,
		gate:        opts.Gate,
		riskEngine:  opts.RiskEngine,
		pairing:     opts.Pairing,
		logger:      opts.Logger,
		checkpoints: make(map[string]appdriver.CheckpointHandle),
		previews:    make(map[string][]appdriver.PreviewFrame),
	}
}

// SetAuditHandler registers a listener invoked after every MCP tool call.
func (s *Core) SetAuditHandler(fn func(ToolAuditEvent)) {
	s.mu.Lock()
	s.onAudit = fn
	s.mu.Unlock()
}

// SetHUDEventHandler registers a listener for HUD wake, preview, and stopping_host_op events.
func (s *Core) SetHUDEventHandler(fn func(event string, payload map[string]any)) {
	s.mu.Lock()
	s.onHUDEvent = fn
	s.mu.Unlock()
}

// SetAppApprovalHandler installs a Way-A approval handler for desktop application high-risk calls.
func (s *Core) SetAppApprovalHandler(fn func(ctx context.Context, req AppApprovalRequest) (bool, error)) {
	s.mu.Lock()
	s.approvalHook = fn
	s.mu.Unlock()
}

// NewMCPServerInstance builds an *mcp.Server bound to one client session context.
func (s *Core) NewMCPServerInstance(sc sessionContext) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "voiceinput-control",
		Version: config.Version,
	}, nil)
	s.registerTools(srv, sc)
	s.registerAppTools(srv, sc)
	return srv
}

// ServeStdioConn serves a standard MCP stdio session proxied over daemon.sock / Named Pipe
// (for Manus Desktop, Workbuddy, Doubao, Claude Desktop, Cursor, etc.).
// Automatically releases any held external browser session lease the instant the client disconnects!
func (s *Core) ServeStdioConn(ctx context.Context, conn net.Conn) {
	connID := protocol.NewID("mcpstdio")
	defer func() {
		s.leases.ReleaseByOwnerConn(connID)
		_ = conn.Close()
	}()

	srv := s.NewMCPServerInstance(sessionContext{
		ownerConnID: connID,
		isExternal:  true,
	})
	_ = srv.Run(ctx, &mcp.IOTransport{
		Reader: conn,
		Writer: conn,
	})
}

type authCtxKey struct{}

// HTTPHandler returns the authenticated Streamable HTTP handler mounted at /mcp.
// Accepts BOTH:
//  1. Internal Agent Bridge ephemeral task token (`Authorization: Bearer <taskMcpToken>` + `X-VoiceInput-Task-Id`);
//  2. External HTTP MCP clients (`Authorization: Bearer <externalMcpToken>`).
func (s *Core) HTTPHandler() http.Handler {
	streamable := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		sc, _ := r.Context().Value(authCtxKey{}).(sessionContext)
		return s.NewMCPServerInstance(sc)
	}, &mcp.StreamableHTTPOptions{
		Stateless: false,
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer := extractBearerToken(r.Header.Get("Authorization"))
		if bearer == "" {
			http.Error(w, "missing bearer token", http.StatusUnauthorized)
			return
		}
		taskIDHeader := r.Header.Get("X-VoiceInput-Task-Id")

		// Path 1: Internal Agent Bridge ephemeral per-task token.
		if lease, ok := s.leases.ValidateInternalTaskToken(bearer, taskIDHeader); ok {
			sc := sessionContext{
				ownerConnID: "internal_" + lease.TaskID,
				isExternal:  false,
				fixedTaskID: lease.TaskID,
			}
			streamable.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authCtxKey{}, sc)))
			return
		}

		// Path 2: External universal HTTP MCP client token (Manus / Workbuddy / Doubao / etc.).
		if s.pairing != nil && s.pairing.ValidateExternalMCPToken(bearer) {
			httpSessionID := r.Header.Get("Mcp-Session-Id")
			if httpSessionID == "" {
				httpSessionID = "exthttp_default"
			}
			sc := sessionContext{
				ownerConnID: "http_" + httpSessionID,
				isExternal:  true,
			}
			streamable.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authCtxKey{}, sc)))
			return
		}

		http.Error(w, "invalid or revoked MCP bearer token", http.StatusUnauthorized)
	})
}

func extractBearerToken(header string) string {
	if header == "" {
		return ""
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}
