package control

import (
	"context"
	"fmt"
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

func TestControlServerAndClientRPC(t *testing.T) {
	var dir string
	var sock string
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
