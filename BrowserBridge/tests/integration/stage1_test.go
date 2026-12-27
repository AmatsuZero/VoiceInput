package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/control"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

func buildTestBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "voiceinput-bridge")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, "../../cmd/voiceinput-bridge")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTELEMETRY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build test binary failed: %v\n%s", err, string(out))
	}
	return bin
}

func readReadyEvent(t *testing.T, r io.Reader, timeout time.Duration) map[string]any {
	t.Helper()
	ch := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(r)
		if sc.Scan() {
			ch <- sc.Text()
		}
		close(ch)
	}()
	select {
	case line, ok := <-ch:
		if !ok || line == "" {
			t.Fatalf("daemon exited without emitting ready line")
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("invalid ready JSON %q: %v", line, err)
		}
		return obj
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for ready event")
		return nil
	}
}

func runNativeHostExpectStatus(t *testing.T, bin, bridgeDir, sockPath, logDir string) protocol.ServiceStatusPayload {
	t.Helper()
	cmd := exec.Command(bin, "native-host",
		"--bridge-dir", bridgeDir,
		"--control-sock", sockPath,
		"--log-dir", logDir,
	)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("native-host failed: %v", err)
	}
	if len(out) < 4 {
		t.Fatalf("native-host output too short: %d bytes", len(out))
	}
	n := binary.LittleEndian.Uint32(out[:4])
	if int(n) != len(out)-4 {
		t.Fatalf("native-host frame length mismatch: header=%d body=%d", n, len(out)-4)
	}
	env, err := protocol.DecodeEnvelope(out[4:])
	if err != nil {
		t.Fatalf("decode native-host envelope: %v", err)
	}
	if env.Type != protocol.TypeServiceStatus {
		t.Fatalf("expected service.status, got %s", env.Type)
	}
	var st protocol.ServiceStatusPayload
	if err := env.DecodePayload(&st); err != nil {
		t.Fatalf("decode service.status payload: %v", err)
	}
	return st
}

func TestStage1EndToEndSingletonShutdownAndCrashBreaker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGKILL crash simulation runs on Unix/macOS")
	}
	bin := buildTestBinary(t)
	tmp, err := os.MkdirTemp("/tmp", "vib-e2e-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	bridgeDir := filepath.Join(tmp, "bridge")
	logDir := filepath.Join(tmp, "logs")
	sockPath := filepath.Join(bridgeDir, "daemon.sock")

	// 1. Spawn 5 concurrent daemon processes; exactly 1 becomes ready, 4 report already_running and exit 0.
	type proc struct {
		cmd    *exec.Cmd
		stdout io.ReadCloser
	}
	procs := make([]*proc, 5)
	for i := 0; i < 5; i++ {
		c := exec.Command(bin, "daemon",
			"--bridge-dir", bridgeDir,
			"--control-sock", sockPath,
			"--log-dir", logDir,
		)
		stdout, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		procs[i] = &proc{cmd: c, stdout: stdout}
	}

	var mu sync.Mutex
	var readyProc *proc
	var alreadyCount int
	var wg sync.WaitGroup
	for _, p := range procs {
		if err := p.cmd.Start(); err != nil {
			t.Fatalf("start daemon: %v", err)
		}
		wg.Add(1)
		go func(pr *proc) {
			defer wg.Done()
			ev := readReadyEvent(t, pr.stdout, 5*time.Second)
			mu.Lock()
			defer mu.Unlock()
			switch ev["event"] {
			case "ready":
				readyProc = pr
			case "already_running":
				alreadyCount++
			default:
				t.Errorf("unexpected event: %+v", ev)
			}
		}(p)
	}
	wg.Wait()

	if readyProc == nil || alreadyCount != 4 {
		t.Fatalf("expected 1 ready + 4 already_running, got ready=%v already=%d", readyProc != nil, alreadyCount)
	}
	for _, p := range procs {
		if p != readyProc {
			if err := p.cmd.Wait(); err != nil {
				t.Fatalf("duplicate daemon exited non-zero: %v", err)
			}
		}
	}

	// Verify control RPC health & get_mcp_config against the live daemon.
	cli := control.NewClient(sockPath)
	ctx := context.Background()
	var health control.HealthResult
	if err := cli.Call(ctx, control.MethodHealth, nil, &health); err != nil || !health.OK {
		t.Fatalf("bridge.health failed: health=%+v err=%v", health, err)
	}
	var mcpCfg control.MCPConfigResult
	if err := cli.Call(ctx, control.MethodGetMCPConfig, nil, &mcpCfg); err != nil || mcpCfg.HTTPURL == "" {
		t.Fatalf("bridge.get_mcp_config failed: cfg=%+v err=%v", mcpCfg, err)
	}

	// 2. Explicit user_stopped shutdown: daemon exits cleanly AND native-host shim MUST NOT resurrect it.
	if err := cli.Call(ctx, control.MethodShutdown, control.ShutdownParams{Reason: lifecycle.ExitUserStopped}, nil); err != nil {
		t.Fatalf("bridge.shutdown failed: %v", err)
	}
	if err := readyProc.cmd.Wait(); err != nil {
		t.Fatalf("daemon did not exit cleanly after user_stopped: %v", err)
	}

	status := runNativeHostExpectStatus(t, bin, bridgeDir, sockPath, logDir)
	if status.Code != protocol.ErrServiceStoppedByUser {
		t.Fatalf("expected SERVICE_STOPPED_BY_USER, got %+v", status)
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("daemon must NOT have been resurrected by native-host shim")
	}

	// 3. Re-enable with --manual-restart, then simulate 3 SIGKILL crashes inside 60s -> circuit breaker trips!
	startDaemon := func(extra ...string) (*exec.Cmd, map[string]any) {
		args := append([]string{"daemon", "--bridge-dir", bridgeDir, "--control-sock", sockPath, "--log-dir", logDir}, extra...)
		c := exec.Command(bin, args...)
		var stderr bytes.Buffer
		c.Stderr = &stderr
		stdout, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatalf("start daemon: %v", err)
		}
		ev := readReadyEvent(t, stdout, 5*time.Second)
		return c, ev
	}

	// Boot 0 (--manual-restart) -> SIGKILL (crash #1 recorded on next boot)
	c0, ev0 := startDaemon("--manual-restart")
	if ev0["event"] != "ready" {
		t.Fatalf("manual restart expected ready, got %+v", ev0)
	}
	_ = c0.Process.Kill()
	_ = c0.Wait()

	// Recovery 1 -> SIGKILL (crash #2 recorded on next boot)
	c1, ev1 := startDaemon()
	if ev1["event"] != "ready" {
		t.Fatalf("recovery 1 expected ready, got %+v", ev1)
	}
	_ = c1.Process.Kill()
	_ = c1.Wait()

	// Recovery 2 -> SIGKILL (crash #3 recorded on next boot -> trips breaker!)
	c2, ev2 := startDaemon()
	if ev2["event"] != "ready" {
		t.Fatalf("recovery 2 expected ready, got %+v", ev2)
	}
	_ = c2.Process.Kill()
	_ = c2.Wait()

	// Recovery 3 -> MUST trip breaker and exit 0 cleanly!
	c3, ev3 := startDaemon()
	if ev3["event"] != "blocked" || ev3["code"] != string(protocol.ErrServiceCrashLoop) {
		t.Fatalf("expected crash loop block on 3rd crash in 60s, got %+v", ev3)
	}
	if err := c3.Wait(); err != nil {
		t.Fatalf("tripped daemon must exit 0 to stop launchd loop, got err=%v", err)
	}

	// Thin native-host shim must report SERVICE_CRASH_LOOP without spawning.
	crashStatus := runNativeHostExpectStatus(t, bin, bridgeDir, sockPath, logDir)
	if crashStatus.Code != protocol.ErrServiceCrashLoop || crashStatus.CrashCount != 3 {
		t.Fatalf("expected SERVICE_CRASH_LOOP(crashCount=3), got %+v", crashStatus)
	}

	// 4. --manual-restart resets circuit breaker and restores healthy daemon!
	c4, ev4 := startDaemon("--manual-restart")
	if ev4["event"] != "ready" {
		t.Fatalf("post-breaker manual restart expected ready, got %+v", ev4)
	}
	defer func() {
		_ = cli.Call(ctx, control.MethodShutdown, control.ShutdownParams{Reason: lifecycle.ExitCleanShutdown}, nil)
		_ = c4.Wait()
	}()
	if err := cli.Call(ctx, control.MethodHealth, nil, &health); err != nil || !health.OK || health.CircuitBreaker.State != lifecycle.BreakerClosed {
		t.Fatalf("expected healthy closed breaker after manual restart, got health=%+v err=%v", health, err)
	}
}
