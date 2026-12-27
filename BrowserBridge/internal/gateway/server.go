package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/logging"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

const (
	DefaultPingInterval = 18 * time.Second
)

// HelloAckProvider supplies dynamic daemon state for hello.ack handshakes.
type HelloAckProvider func() protocol.HelloAckPayload

// InboundHandler handles authenticated Wire v1 envelopes from a connected extension.
type InboundHandler func(ctx context.Context, clientID string, env protocol.Envelope)

// Server hosts the 127.0.0.1 loopback WebSocket gateway (/ext/v1), optional /mcp HTTP handler,
// and direct NDJSON streams from thin Native Messaging shims over daemon.sock.
type Server struct {
	pairing      *PairingManager
	registry     *ClientRegistry
	logger       *logging.RedactedLogger
	ackProvider  HelloAckProvider
	onMessage    InboundHandler
	pingInterval time.Duration

	mux       *http.ServeMux
	httpSrv   *http.Server
	ln        net.Listener
	boundPort int

	mu     sync.Mutex
	closed bool
}

// Options configures the Gateway Server.
type Options struct {
	PreferredPort int // 0 probes 19210..19212
	PingInterval  time.Duration
	Pairing       *PairingManager
	Registry      *ClientRegistry
	Logger        *logging.RedactedLogger
	AckProvider   HelloAckProvider
	OnMessage     InboundHandler
	MCPHandler    http.Handler // optional /mcp handler mounted in Stage 3
}

// NewServer constructs the Gateway Server.
func NewServer(opts Options) *Server {
	if opts.PingInterval <= 0 {
		opts.PingInterval = DefaultPingInterval
	}
	if opts.Registry == nil {
		opts.Registry = NewClientRegistry()
	}
	s := &Server{
		pairing:      opts.Pairing,
		registry:     opts.Registry,
		logger:       opts.Logger,
		ackProvider:  opts.AckProvider,
		onMessage:    opts.OnMessage,
		pingInterval: opts.PingInterval,
		mux:          http.NewServeMux(),
	}
	s.mux.HandleFunc("/ws", s.handleExtensionWS)
	s.mux.HandleFunc("/ext/v1", s.handleExtensionWS)
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	if opts.MCPHandler != nil {
		s.MountMCP(opts.MCPHandler)
	}
	return s
}

// MountMCP attaches the Streamable HTTP MCP handler at /mcp before Start().
func (s *Server) MountMCP(h http.Handler) {
	s.mux.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isValidLoopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	}))
}

// Start binds strictly on 127.0.0.1 using preferredPort or the fixed pool 19210->19211->19212.
func (s *Server) Start(ctx context.Context, preferredPort int) (int, error) {
	ln, port, err := bindLoopbackPort(preferredPort)
	if err != nil {
		return 0, err
	}
	s.ln = ln
	s.boundPort = port

	if s.pairing != nil {
		_ = s.pairing.PublishSafariRuntime(port)
	}

	s.httpSrv = &http.Server{
		Handler:           s.mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := s.httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			if s.logger != nil {
				s.logger.Error("gateway_http_serve_error", map[string]any{
					"component": "gateway",
					"reason":    err.Error(),
				})
			}
		}
	}()

	go func() {
		<-ctx.Done()
		_ = s.Close()
	}()

	return port, nil
}

// Port returns the actual bound 127.0.0.1 port.
func (s *Server) Port() int {
	return s.boundPort
}

// Registry returns the shared ClientRegistry.
func (s *Server) Registry() *ClientRegistry {
	return s.registry
}

// Close gracefully shuts down the HTTP/WS listener.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	srv := s.httpSrv
	s.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
	return nil
}

func bindLoopbackPort(preferred int) (net.Listener, int, error) {
	candidates := []int{config.DefaultPortMin, config.DefaultPortMin + 1, config.DefaultPortMax}
	if preferred > 0 {
		candidates = []int{preferred}
	}
	var lastErr error
	for _, port := range candidates {
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			return ln, port, nil
		}
		lastErr = err
	}
	return nil, 0, fmt.Errorf("failed to bind loopback port pool %v: %w", candidates, lastErr)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if !s.isValidLoopbackHost(r.Host) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":              true,
		"protocolVersion": config.ProtocolVersion,
		"wsPort":          s.boundPort,
	})
}

func (s *Server) isValidLoopbackHost(host string) bool {
	expected := "127.0.0.1:" + strconv.Itoa(s.boundPort)
	expectedLocal := "localhost:" + strconv.Itoa(s.boundPort)
	return host == expected || host == "127.0.0.1" || host == expectedLocal || host == "localhost"
}

func isAllowedExtensionOrigin(origin string) bool {
	return strings.HasPrefix(origin, "chrome-extension://") ||
		strings.HasPrefix(origin, "safari-web-extension://") ||
		strings.HasPrefix(origin, "moz-extension://")
}

func (s *Server) handleExtensionWS(w http.ResponseWriter, r *http.Request) {
	// 1. Strictly enforce Host: 127.0.0.1:<port> (blocks DNS rebinding).
	if !s.isValidLoopbackHost(r.Host) {
		if s.logger != nil {
			s.logger.Warn("ws_rejected_host", map[string]any{"component": "gateway", "host": r.Host})
		}
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}

	// 2. Strictly enforce extension Origin (or verified Safari .appex token when Origin is absent).
	origin := r.Header.Get("Origin")
	safariHeaderToken := r.Header.Get("X-VoiceInput-Safari-Token")
	isSafariHeaderAuthed := false

	if origin != "" {
		if !isAllowedExtensionOrigin(origin) {
			if s.logger != nil {
				s.logger.Warn("ws_rejected_origin", map[string]any{"component": "gateway", "reason": "non_extension_origin"})
			}
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
	} else {
		if s.pairing == nil || !s.pairing.ValidateSafariToken(safariHeaderToken) {
			if s.logger != nil {
				s.logger.Warn("ws_rejected_missing_origin", map[string]any{"component": "gateway", "reason": "missing_origin_and_safari_token"})
			}
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		isSafariHeaderAuthed = true
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Origin strictly validated above
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(protocol.MaxMessageBytes)

	tr := &wsTransport{conn: conn}
	defer tr.Close()

	s.serveExtensionSession(r.Context(), tr, true, isSafariHeaderAuthed)
}

// ServeNativeStream serves an OS-authenticated Native Messaging shim connection over daemon.sock / Named Pipe.
func (s *Server) ServeNativeStream(ctx context.Context, conn net.Conn) {
	tr := newNDJSONTransport(conn)
	defer tr.Close()
	s.serveExtensionSession(ctx, tr, false, false)
}

type sessionTransport interface {
	ClientTransport
	ReadMessage(ctx context.Context) ([]byte, error)
}

func (s *Server) serveExtensionSession(ctx context.Context, tr sessionTransport, requireWSPairing bool, preAuthedSafari bool) {
	assembler := protocol.NewChunkAssembler(30*time.Second, nil)
	var clientID string
	var pendingHello *protocol.HelloPayload
	authed := false

	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	defer func() {
		if clientID != "" {
			s.registry.Unregister(clientID, tr)
		}
	}()

	var pingStarted bool
	startPing := func() {
		if pingStarted {
			return
		}
		pingStarted = true
		go func() {
			ticker := time.NewTicker(s.pingInterval)
			defer ticker.Stop()
			for {
				select {
				case <-sessionCtx.Done():
					return
				case <-ticker.C:
					pingEnv, err := protocol.NewEnvelope(protocol.TypePing, map[string]any{})
					if err != nil {
						continue
					}
					if err := tr.Send(pingEnv); err != nil {
						cancel()
						return
					}
				}
			}
		}()
	}

	for {
		raw, err := tr.ReadMessage(sessionCtx)
		if err != nil {
			return
		}
		env, err := protocol.DecodeEnvelope(raw)
		if err != nil {
			s.sendCodedError(tr, err)
			continue
		}
		fullEnv, ready, err := assembler.Feed(env)
		if err != nil {
			s.sendCodedError(tr, err)
			continue
		}
		if !ready {
			continue
		}

		if !authed {
			switch fullEnv.Type {
			case protocol.TypeHello:
				var hp protocol.HelloPayload
				if err := fullEnv.DecodePayload(&hp); err != nil {
					s.sendCodedError(tr, err)
					return
				}
				if hp.ClientInstanceID == "" {
					s.sendCodedError(tr, protocol.NewCodedError(protocol.ErrInvalidMessage, "clientInstanceId required"))
					return
				}
				if requireWSPairing {
					ok := preAuthedSafari
					candidateTok := hp.DeviceToken
					if candidateTok == "" {
						candidateTok = hp.PairToken
					}
					if !ok && s.pairing != nil {
						if hp.SafariToken != "" && s.pairing.ValidateSafariToken(hp.SafariToken) {
							ok = true
						} else if candidateTok != "" && s.pairing.ValidateDeviceToken(hp.ClientInstanceID, candidateTok) {
							ok = true
						}
					}
					if !ok {
						if s.pairing == nil {
							return
						}
						code, expSec, perr := s.pairing.EnsureActiveCode()
						if perr != nil {
							s.sendCodedError(tr, perr)
							return
						}
						hpCopy := hp
						pendingHello = &hpCopy
						chEnv, _ := protocol.NewEnvelope(protocol.TypePairChallenge, protocol.PairChallengePayload{
							Code:              code,
							HelperFingerprint: "voiceinput-bridge-v1",
							ExpiresInSeconds:  expSec,
							Hint:              "请核对 VoiceInput 桌面端显示的 6 位配对码并确认配对",
						})
						_ = tr.Send(chEnv)
						continue
					}
				}
				authed = true
				clientID = hp.ClientInstanceID
				if hp.Transport == "" {
					if requireWSPairing {
						hp.Transport = "websocket"
					} else {
						hp.Transport = "native_messaging"
					}
				}
				s.registry.Register(hp, tr)
				s.sendHelloAck(tr, "")
				startPing()

			case protocol.TypePairConfirm:
				if !requireWSPairing || s.pairing == nil {
					continue
				}
				var pc protocol.PairConfirmPayload
				if err := fullEnv.DecodePayload(&pc); err != nil {
					s.sendCodedError(tr, err)
					continue
				}
				if pc.Accepted != nil && !*pc.Accepted {
					s.sendCodedError(tr, protocol.NewCodedError(protocol.ErrPairingRequired, "pairing rejected by user"))
					continue
				}
				browserType := pc.BrowserType
				if browserType == "" && pendingHello != nil {
					browserType = pendingHello.BrowserType
				}
				if browserType == "" {
					browserType = "chrome"
				}
				tok, perr := s.pairing.ConfirmCode(pc.Code, pc.ClientInstanceID, browserType)
				if perr != nil {
					s.sendCodedError(tr, perr)
					continue
				}
				hp := protocol.HelloPayload{
					ClientInstanceID: pc.ClientInstanceID,
					BrowserType:      browserType,
					Transport:        "websocket",
					DeviceToken:      tok,
					PairToken:        tok,
				}
				if pendingHello != nil {
					hp = *pendingHello
					hp.DeviceToken = tok
					hp.PairToken = tok
				}
				authed = true
				clientID = hp.ClientInstanceID
				s.registry.Register(hp, tr)
				s.sendHelloAck(tr, tok)
				startPing()
			default:
				s.sendCodedError(tr, protocol.NewCodedError(protocol.ErrPairingRequired, "hello handshake required first"))
			}
			continue
		}

		switch fullEnv.Type {
		case protocol.TypePing:
			pongEnv, _ := protocol.NewEnvelope(protocol.TypePong, map[string]any{
				"serverTime": time.Now().UnixMilli(),
			})
			_ = tr.Send(pongEnv)
			s.registry.TouchPong(clientID)
		case protocol.TypePong:
			s.registry.TouchPong(clientID)
		default:
			if s.onMessage != nil {
				s.onMessage(sessionCtx, clientID, fullEnv)
			}
		}
	}
}

func (s *Server) sendHelloAck(tr ClientTransport, issuedToken string) {
	ack := protocol.HelloAckPayload{
		ProtocolVersion: config.ProtocolVersion,
		DaemonVersion:   config.Version,
		HelperVersion:   config.Version,
		AvailableAgents: []protocol.AgentAvailability{},
	}
	if s.ackProvider != nil {
		ack = s.ackProvider()
	}
	if ack.HelperVersion == "" {
		ack.HelperVersion = ack.DaemonVersion
	}
	if issuedToken != "" {
		ack.PairToken = issuedToken
	}
	env, err := protocol.NewEnvelope(protocol.TypeHelloAck, ack)
	if err == nil {
		_ = tr.Send(env)
	}
}

func (s *Server) sendCodedError(tr ClientTransport, err error) {
	code := protocol.ErrInvalidMessage
	msg := err.Error()
	var ce *protocol.CodedError
	if errors.As(err, &ce) {
		code = ce.Code
		msg = ce.Message
	}
	env, envErr := protocol.NewEnvelope(protocol.TypeTaskEvent, protocol.TaskEventPayload{
		Kind:      "error",
		ErrorCode: code,
		Message:   msg,
	})
	if envErr == nil {
		_ = tr.Send(env)
	}
}

type wsTransport struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (w *wsTransport) ReadMessage(ctx context.Context) ([]byte, error) {
	_, data, err := w.conn.Read(ctx)
	return data, err
}

func (w *wsTransport) Send(env protocol.Envelope) error {
	raw, err := env.Encode()
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return w.conn.Write(ctx, websocket.MessageText, raw)
}

func (w *wsTransport) Close() error {
	return w.conn.Close(websocket.StatusNormalClosure, "closed")
}

type ndjsonTransport struct {
	mu      sync.Mutex
	conn    net.Conn
	scanner *bufio.Scanner
}

func newNDJSONTransport(conn net.Conn) *ndjsonTransport {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64*1024), protocol.MaxMessageBytes+1024)
	return &ndjsonTransport{conn: conn, scanner: sc}
}

func (n *ndjsonTransport) ReadMessage(ctx context.Context) ([]byte, error) {
	type res struct {
		b   []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		if n.scanner.Scan() {
			cp := append([]byte(nil), n.scanner.Bytes()...)
			ch <- res{b: cp}
			return
		}
		err := n.scanner.Err()
		if err == nil {
			err = errors.New("eof")
		}
		ch <- res{err: err}
	}()
	select {
	case <-ctx.Done():
		_ = n.conn.Close()
		return nil, ctx.Err()
	case r := <-ch:
		return r.b, r.err
	}
}

func (n *ndjsonTransport) Send(env protocol.Envelope) error {
	raw, err := env.Encode()
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	_, err = n.conn.Write(append(raw, '\n'))
	return err
}

func (n *ndjsonTransport) Close() error {
	return n.conn.Close()
}
