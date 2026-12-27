package control

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"

	"github.com/daubert/voiceinput/browser-bridge/internal/logging"
)

// StreamHandler takes ownership of a raw control socket connection after an attach preamble.
type StreamHandler func(ctx context.Context, conn net.Conn)

const (
	MethodAttachNativeHost = "internal.attach_native_host"
	MethodAttachMCPStdio   = "internal.attach_mcp_stdio"
)

// Server serves NDJSON JSON-RPC 2.0 over daemon.sock / Windows Named Pipe.
type Server struct {
	addr           string
	handler        Handler
	logger         *logging.RedactedLogger
	onAttachNative StreamHandler
	onAttachMCP    StreamHandler

	mu     sync.Mutex
	ln     net.Listener
	closed bool
	wg     sync.WaitGroup
}

// NewServer creates a local control plane Server.
func NewServer(addr string, handler Handler, logger *logging.RedactedLogger) *Server {
	return &Server{
		addr:    addr,
		handler: handler,
		logger:  logger,
	}
}

// SetStreamHandlers registers upgrade handlers for thin shims (native-host and mcp-stdio).
func (s *Server) SetStreamHandlers(nativeHandler, mcpHandler StreamHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onAttachNative = nativeHandler
	s.onAttachMCP = mcpHandler
}

// Start opens the local socket/pipe and starts accepting connections in a background goroutine.
func (s *Server) Start(ctx context.Context) error {
	ln, err := listenControl(s.addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.acceptLoop(ctx, ln)
	}()
	return nil
}

// Close stops accepting new connections and removes the socket file.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.ln
	s.mu.Unlock()

	var err error
	if ln != nil {
		err = ln.Close()
	}
	s.wg.Wait()
	cleanupControl(s.addr)
	return err
}

func (s *Server) acceptLoop(ctx context.Context, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed || ctx.Err() != nil {
				return
			}
			continue
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer c.Close()
			s.handleConn(ctx, c)
		}(conn)
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	enc := json.NewEncoder(conn)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req RPCRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(RPCResponse{
				JSONRPC: "2.0",
				Error:   &RPCError{Code: -32700, Message: "parse error"},
			})
			continue
		}
		if req.Method == MethodAttachNativeHost || req.Method == MethodAttachMCPStdio {
			s.mu.Lock()
			var sh StreamHandler
			if req.Method == MethodAttachNativeHost {
				sh = s.onAttachNative
			} else {
				sh = s.onAttachMCP
			}
			s.mu.Unlock()
			if sh == nil {
				_ = enc.Encode(RPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &RPCError{Code: -32601, Message: "stream handler not registered"},
				})
				return
			}
			_ = enc.Encode(RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  map[string]bool{"attached": true},
			})
			sh(ctx, conn)
			return
		}
		resp := s.dispatch(ctx, req)
		if req.ID != nil {
			_ = enc.Encode(resp)
		}
	}
}

func (s *Server) dispatch(ctx context.Context, req RPCRequest) RPCResponse {
	resp := RPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
	}
	switch req.Method {
	case MethodHealth:
		res, err := s.handler.Health(ctx)
		if err != nil {
			resp.Error = &RPCError{Code: -32000, Message: err.Error()}
		} else {
			resp.Result = res
		}
	case MethodGetPairingCode:
		res, err := s.handler.GetPairingCode(ctx)
		if err != nil {
			resp.Error = &RPCError{Code: -32000, Message: err.Error()}
		} else {
			resp.Result = res
		}
	case MethodGetMCPConfig:
		res, err := s.handler.GetMCPConfig(ctx)
		if err != nil {
			resp.Error = &RPCError{Code: -32000, Message: err.Error()}
		} else {
			resp.Result = res
		}
	case MethodResetPairings:
		if err := s.handler.ResetPairings(ctx); err != nil {
			resp.Error = &RPCError{Code: -32000, Message: err.Error()}
		} else {
			resp.Result = map[string]bool{"ok": true}
		}
	case MethodStopActiveTask:
		stopped, err := s.handler.StopActiveTask(ctx)
		if err != nil {
			resp.Error = &RPCError{Code: -32000, Message: err.Error()}
		} else {
			resp.Result = map[string]bool{"stopped": stopped}
		}
	case MethodShutdown:
		var p ShutdownParams
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &p)
		}
		if err := s.handler.Shutdown(ctx, p.Reason); err != nil {
			resp.Error = &RPCError{Code: -32000, Message: err.Error()}
		} else {
			resp.Result = map[string]bool{"ok": true}
		}
	default:
		resp.Error = &RPCError{Code: -32601, Message: "method not found"}
	}
	return resp
}
