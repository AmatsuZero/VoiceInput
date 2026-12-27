package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/logging"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

type fakeHandler struct {
	mu             sync.Mutex
	shutdownReason string
	resetCalled    bool
	stopCalled     bool
}

func (f *fakeHandler) Health(context.Context) (HealthResult, error) {
	return HealthResult{
		OK:              true,
		PID:             4242,
		Version:         "0.1.0-test",
		ProtocolVersion: protocol.VersionV1,
		WSPort:          19210,
		VoiceAvailable:  false,
		CircuitBreaker:  lifecycle.CircuitBreaker{State: lifecycle.BreakerClosed},
	}, nil
}

func (f *fakeHandler) GetPairingCode(context.Context) (PairingCodeResult, error) {
	return PairingCodeResult{Active: true, Code: "482910", ExpiresInSeconds: 110}, nil
}

func (f *fakeHandler) GetMCPConfig(context.Context) (MCPConfigResult, error) {
	return MCPConfigResult{
		StdioConfig: map[string]any{
			"mcpServers": map[string]any{
				"voiceinput-browser": map[string]any{
					"command": "/Applications/VoiceInput.app/Contents/Helpers/voiceinput-bridge",
					"args":    []string{"mcp-stdio"},
				},
			},
		},
		HTTPURL:        "http://127.0.0.1:19210/mcp",
		RecommendedCmd: "voiceinput-bridge mcp-stdio",
	}, nil
}

func (f *fakeHandler) ResetPairings(context.Context) error {
	f.mu.Lock()
	f.resetCalled = true
	f.mu.Unlock()
	return nil
}

func (f *fakeHandler) StopActiveTask(context.Context) (bool, error) {
	f.mu.Lock()
	f.stopCalled = true
	f.mu.Unlock()
	return true, nil
}

func (f *fakeHandler) Shutdown(_ context.Context, reason string) error {
	f.mu.Lock()
	f.shutdownReason = reason
	f.mu.Unlock()
	return nil
}

func testControlAddress(t *testing.T) (dir, sock string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		dir = t.TempDir()
		sock = fmt.Sprintf(`\\.\pipe\vib-ctrl-test-%d`, time.Now().UnixNano())
	} else {
		var err error
		dir, err = os.MkdirTemp("/tmp", "vib-ctrl-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		sock = filepath.Join(dir, "daemon.sock")
	}
	return dir, sock
}

func TestControlServerAndClientRPC(t *testing.T) {
	dir, sock := testControlAddress(t)
	logger := logging.NewRedactedLogger(logging.Options{Dir: filepath.Join(dir, "logs")})
	defer logger.Close()

	h := &fakeHandler{}
	srv := NewServer(sock, h, logger)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start control server: %v", err)
	}
	defer srv.Close()

	cli := NewClient(sock)

	var health HealthResult
	if err := cli.Call(ctx, MethodHealth, nil, &health); err != nil {
		t.Fatalf("bridge.health failed: %v", err)
	}
	if !health.OK || health.PID != 4242 || health.WSPort != 19210 {
		t.Fatalf("unexpected health: %+v", health)
	}
	// Existing handlers can continue to serve the original methods without implementing subscriptions.
	if err := cli.Call(ctx, MethodSubscribeStatus, nil, nil); err == nil || err.Error() != "rpc error -32601: method not found" {
		t.Fatalf("legacy handler subscription error = %v, want -32601 method not found", err)
	}

	var pair PairingCodeResult
	if err := cli.Call(ctx, MethodGetPairingCode, nil, &pair); err != nil || pair.Code != "482910" {
		t.Fatalf("bridge.get_pairing_code failed: pair=%+v err=%v", pair, err)
	}

	var mcpCfg MCPConfigResult
	if err := cli.Call(ctx, MethodGetMCPConfig, nil, &mcpCfg); err != nil || mcpCfg.HTTPURL != "http://127.0.0.1:19210/mcp" {
		t.Fatalf("bridge.get_mcp_config failed: cfg=%+v err=%v", mcpCfg, err)
	}

	if err := cli.Call(ctx, MethodShutdown, ShutdownParams{Reason: lifecycle.ExitUserStopped}, nil); err != nil {
		t.Fatalf("bridge.shutdown failed: %v", err)
	}
	h.mu.Lock()
	gotReason := h.shutdownReason
	h.mu.Unlock()
	if gotReason != lifecycle.ExitUserStopped {
		t.Fatalf("expected shutdown reason user_stopped, got %q", gotReason)
	}
}

type statusHandler struct {
	fakeHandler
	statusMu sync.Mutex
	status   StatusSnapshot
}

func (h *statusHandler) StatusSnapshot() StatusSnapshot {
	h.statusMu.Lock()
	defer h.statusMu.Unlock()
	return h.status
}

func TestStatusSubscriptionCoexistsWithRPCAndShimAttachments(t *testing.T) {
	dir, sock := testControlAddress(t)
	logger := logging.NewRedactedLogger(logging.Options{Dir: filepath.Join(dir, "logs")})
	defer logger.Close()

	initial := StatusSnapshot{
		OK: true, PID: 4242, ProtocolVersion: protocol.VersionV1, AppControlAvailable: true,
	}
	h := &statusHandler{status: initial}
	srv := NewServer(sock, h, logger)
	attached := make(chan string, 2)
	srv.SetStreamHandlers(
		func(context.Context, net.Conn) { attached <- MethodAttachNativeHost },
		func(context.Context, net.Conn) { attached <- MethodAttachMCPStdio },
	)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("start control server: %v", err)
	}
	defer srv.Close()

	conn, err := dialControl(ctx, sock)
	if err != nil {
		t.Fatalf("dial status stream: %v", err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatalf("set status stream deadline: %v", err)
	}
	dec := subscribeStatus(t, conn, initial)

	cli := NewClient(sock)
	var health HealthResult
	if err := cli.Call(ctx, MethodHealth, nil, &health); err != nil || !health.OK || health.PID != 4242 {
		t.Fatalf("health with active subscriber: health=%+v err=%v", health, err)
	}
	for _, method := range []string{MethodAttachNativeHost, MethodAttachMCPStdio} {
		var result struct {
			Attached bool `json:"attached"`
		}
		if err := cli.Call(ctx, method, nil, &result); err != nil || !result.Attached {
			t.Fatalf("%s with active subscriber: attached=%t err=%v", method, result.Attached, err)
		}
		select {
		case got := <-attached:
			if got != method {
				t.Fatalf("attached %q, want %q", got, method)
			}
		case <-ctx.Done():
			t.Fatalf("stream handler %s did not run: %v", method, ctx.Err())
		}
	}

	updated := initial
	updated.ConnectedBrowsers = 1
	updated.VoiceAvailable = true
	updated.ActiveTask = true
	h.statusMu.Lock()
	h.status = updated
	h.statusMu.Unlock()
	var change struct {
		JSONRPC string                     `json:"jsonrpc"`
		ID      json.RawMessage            `json:"id"`
		Method  string                     `json:"method"`
		Params  map[string]json.RawMessage `json:"params"`
	}
	if err := dec.Decode(&change); err != nil {
		t.Fatalf("read status change: %v", err)
	}
	if change.JSONRPC != "2.0" || len(change.ID) != 0 || change.Method != MethodStatusChanged {
		t.Fatalf("wrong status notification envelope: %+v", change)
	}
	assertStatusMetadata(t, change.Params, updated)

	closed := make(chan error, 1)
	go func() { closed <- srv.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("close server with active subscriber: %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("server close waited for active subscriber: %v", ctx.Err())
	}
}

func TestStatusSubscriptionEndsOnDisconnectOrCancellation(t *testing.T) {
	for _, action := range []string{"disconnect", "cancel context"} {
		t.Run(action, func(t *testing.T) {
			status := StatusSnapshot{OK: true, PID: 4242, ProtocolVersion: protocol.VersionV1}
			srv := NewServer("", &statusHandler{status: status}, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				srv.handleConn(ctx, server)
			}()
			if err := client.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatalf("set test client deadline: %v", err)
			}
			subscribeStatus(t, client, status)
			if action == "disconnect" {
				_ = client.Close()
			} else {
				cancel()
				if _, err := client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
					t.Fatalf("read after cancellation: %v, want EOF", err)
				}
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatalf("status subscription survived %s", action)
			}
		})
	}
}

func subscribeStatus(t *testing.T, conn net.Conn, want StatusSnapshot) *json.Decoder {
	t.Helper()
	id := "swift-observer"
	req := RPCRequest{JSONRPC: "2.0", ID: id, Method: MethodSubscribeStatus}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		t.Fatalf("send status subscription: %v", err)
	}
	dec := json.NewDecoder(conn)
	var initial struct {
		JSONRPC string                     `json:"jsonrpc"`
		ID      string                     `json:"id"`
		Result  map[string]json.RawMessage `json:"result"`
		Error   *RPCError                  `json:"error"`
	}
	if err := dec.Decode(&initial); err != nil {
		t.Fatalf("read initial status: %v", err)
	}
	if initial.JSONRPC != "2.0" || initial.ID != id || initial.Error != nil {
		t.Fatalf("wrong initial status envelope: %+v", initial)
	}
	assertStatusMetadata(t, initial.Result, want)
	return dec
}

func assertStatusMetadata(t *testing.T, status map[string]json.RawMessage, want StatusSnapshot) {
	t.Helper()
	fields := map[string]any{
		"ok":                  want.OK,
		"pid":                 want.PID,
		"protocolVersion":     want.ProtocolVersion,
		"appControlAvailable": want.AppControlAvailable,
		"connectedBrowsers":   want.ConnectedBrowsers,
		"voiceAvailable":      want.VoiceAvailable,
		"activeTask":          want.ActiveTask,
	}
	if len(status) != len(fields) {
		t.Fatalf("status exposes unexpected fields: got %d fields, want %d", len(status), len(fields))
	}
	for key, value := range fields {
		expected, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("encode expected status field %s: %v", key, err)
		}
		if string(status[key]) != string(expected) {
			t.Errorf("status field %s = %s, want %s", key, status[key], expected)
		}
	}
}

func TestShimNeverResurrectsUserStoppedOrCrashLoop(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		BridgeDir:     dir,
		LogDir:        filepath.Join(dir, "logs"),
		ControlSocket: filepath.Join(dir, "daemon.sock"),
		LifecycleFile: filepath.Join(dir, "lifecycle.json"),
	}

	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	store := lifecycle.NewStore(paths.LifecycleFile, func() time.Time { return now })

	// Case 1: user_stopped => EnsureDaemonReady must return SERVICE_STOPPED_BY_USER without spawning.
	_, _ = store.RecordStartup(false)
	_, _ = store.RecordShutdown(lifecycle.ExitUserStopped)

	_, status, err := EnsureDaemonReady(context.Background(), paths, "/nonexistent-binary-must-not-run", nil)
	if err == nil || status == nil || status.Code != protocol.ErrServiceStoppedByUser {
		t.Fatalf("expected SERVICE_STOPPED_BY_USER, got status=%+v err=%v", status, err)
	}

	// Case 2: open circuit breaker => EnsureDaemonReady must return SERVICE_CRASH_LOOP without spawning.
	_, _ = store.RecordStartup(true) // reset
	now = now.Add(5 * time.Second)
	_, _ = store.RecordStartup(false) // crash 1
	now = now.Add(5 * time.Second)
	_, _ = store.RecordStartup(false) // crash 2
	now = now.Add(5 * time.Second)
	_, _ = store.RecordStartup(false) // crash 3 -> opens breaker

	_, status2, err2 := EnsureDaemonReady(context.Background(), paths, "/nonexistent-binary-must-not-run", nil)
	if err2 == nil || status2 == nil || status2.Code != protocol.ErrServiceCrashLoop || status2.CrashCount != 3 {
		t.Fatalf("expected SERVICE_CRASH_LOOP with crashCount=3, got status=%+v err=%v", status2, err2)
	}
}
