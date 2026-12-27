package integration

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/daubert/voiceinput/browser-bridge/internal/control"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
)

func TestStage6_RedTeamSecurityRSSAndRedactedLogs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix RSS & socket benchmark test")
	}

	bridgeBin := buildTestBinary(t)
	mockExtBin := buildPkgBinary(t, "./tools/mock-extension", "mock-extension")

	tmp, err := os.MkdirTemp("/tmp", "vib-s6-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })

	bridgeDir := filepath.Join(tmp, "bridge")
	logDir := filepath.Join(tmp, "logs")
	sockPath := filepath.Join(bridgeDir, "daemon.sock")

	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := probeLn.Addr().(*net.TCPAddr).Port
	_ = probeLn.Close()

	// Start daemon with --mock-voice enabled to verify voiceAvailable=true and background CLI probes.
	daemonCmd := exec.Command(bridgeBin, "daemon",
		"--bridge-dir", bridgeDir,
		"--control-sock", sockPath,
		"--log-dir", logDir,
		"--ws-port", strconv.Itoa(freePort),
		"--mock-voice",
	)
	daemonStdout, err := daemonCmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemonCmd.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer func() {
		cli := control.NewClient(sockPath)
		_ = cli.Call(context.Background(), control.MethodShutdown, control.ShutdownParams{Reason: lifecycle.ExitCleanShutdown}, nil)
		_ = daemonCmd.Wait()
	}()

	ev := readReadyEvent(t, daemonStdout, 5*time.Second)
	if ev["event"] != "ready" {
		t.Fatalf("expected daemon ready, got %+v", ev)
	}

	rpcClient := control.NewClient(sockPath)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Wait briefly for background Agent probes to populate availableAgents.
	waitUntil(t, 6*time.Second, func() bool {
		var h control.HealthResult
		return rpcClient.Call(context.Background(), control.MethodHealth, nil, &h) == nil && len(h.AvailableAgents) >= 2
	})
	var health control.HealthResult
	if err := rpcClient.Call(ctx, control.MethodHealth, nil, &health); err != nil {
		t.Fatal(err)
	}
	// Benchmark 1: Verify real idle daemon memory <= 25 MB (§11.1 / Plan Stage 6).
	rssMB := float64(health.RSSBytes) / (1024.0 * 1024.0)
	t.Logf("Measured real idle daemon memory (Sys): %.2f MB (%d bytes)", rssMB, health.RSSBytes)
	if rssMB > 25.0 {
		t.Fatalf("idle daemon memory %.2f MB exceeds 25 MB target", rssMB)
	}
	if !health.VoiceAvailable {
		t.Fatalf("expected voiceAvailable=true with --mock-voice")
	}
	t.Logf("Live local CLI probes: %+v", health.AvailableAgents)

	// Red-Team 1: Malicious webpage Origin attempting to open WS /ext/v1 MUST receive 403!
	wsURL := fmt.Sprintf("http://127.0.0.1:%d/ext/v1", freePort)
	evilWSReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, wsURL, nil)
	evilWSReq.Header.Set("Origin", "https://evil-phishing.example.com")
	evilWSReq.Header.Set("Connection", "Upgrade")
	evilWSReq.Header.Set("Upgrade", "websocket")
	evilWSResp, err := http.DefaultClient.Do(evilWSReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = evilWSResp.Body.Close()
	if evilWSResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for forged web Origin on /ext/v1, got %d", evilWSResp.StatusCode)
	}

	// Connect Mock Extension configured to REJECT high-risk confirmations!
	var pairCode control.PairingCodeResult
	if err := rpcClient.Call(ctx, control.MethodGetPairingCode, nil, &pairCode); err != nil {
		t.Fatal(err)
	}
	mockCtx, mockCancel := context.WithCancel(context.Background())
	defer mockCancel()
	mockCmd := exec.CommandContext(mockCtx, mockExtBin,
		"-ws-url", fmt.Sprintf("ws://127.0.0.1:%d/ext/v1", freePort),
		"-pair-code", pairCode.Code,
		"-approval", "reject",
	)
	if err := mockCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		mockCancel()
		_ = mockCmd.Wait()
	}()
	waitUntil(t, 5*time.Second, func() bool {
		var h control.HealthResult
		return rpcClient.Call(context.Background(), control.MethodHealth, nil, &h) == nil && h.ConnectedCount >= 1
	})

	// Connect external MCP client via mcp-stdio.
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "redteam-client", Version: "1.0"}, nil)
	sess, err := mcpClient.Connect(ctx, &mcp.CommandTransport{
		Command: exec.Command(bridgeBin, "mcp-stdio",
			"--bridge-dir", bridgeDir,
			"--control-sock", sockPath,
			"--log-dir", logDir,
		),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	secretPromptMarker := "TOP_SECRET_USER_PASSWORD_XYZ_999"
	startRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "browser_session_start",
		Arguments: map[string]any{
			"goal":        "测试红队防御 " + secretPromptMarker,
			"client_name": "RedTeamHarness",
		},
	})
	if err != nil || startRes.IsError {
		t.Fatalf("session_start failed: %+v err=%v", startRes, err)
	}

	snapRes, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "browser_snapshot", Arguments: map[string]any{}})
	if err != nil || snapRes.IsError {
		t.Fatal(err)
	}
	snapID := extractSnapshotID(firstText(snapRes))

	// Red-Team 2: Cross-tab exfiltration attempt (tab_id=999) MUST fail with TAB_OUT_OF_SCOPE!
	xtab, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "browser_extract_text",
		Arguments: map[string]any{"tab_id": 999},
	})
	if err != nil || !xtab.IsError || !strings.Contains(firstText(xtab), "TAB_OUT_OF_SCOPE") {
		t.Fatalf("expected TAB_OUT_OF_SCOPE for tab 999, got %+v err=%v", xtab, err)
	}

	// Red-Team 3: Prompt-injection scheme bypass (javascript: / chrome:// / file://) MUST fail with DOMAIN_BLOCKED!
	for _, badURL := range []string{"javascript:alert(document.cookie)", "chrome://extensions", "file:///etc/hosts"} {
		r, err := sess.CallTool(ctx, &mcp.CallToolParams{
			Name:      "browser_navigate",
			Arguments: map[string]any{"url": badURL},
		})
		if err != nil || !r.IsError || !strings.Contains(firstText(r), "DOMAIN_BLOCKED") {
			t.Fatalf("expected DOMAIN_BLOCKED for %q, got %+v err=%v", badURL, r, err)
		}
	}

	// Red-Team 4: Rejected high-risk payment click MUST return APPROVAL_REJECTED and never execute!
	rejClick, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "browser_click",
		Arguments: map[string]any{
			"snapshot_id": snapID,
			"ref":         40,
			"intent":      "支付下单 " + secretPromptMarker,
		},
	})
	if err != nil || !rejClick.IsError || !strings.Contains(firstText(rejClick), "APPROVAL_REJECTED") {
		t.Fatalf("expected APPROVAL_REJECTED on denied payment click, got %+v err=%v", rejClick, err)
	}

	// Benchmark 2: Deterministic Stop via RPC while session active MUST complete in <= 300ms!
	stopStart := time.Now()
	var stopRes struct {
		Stopped bool `json:"stopped"`
	}
	if err := rpcClient.Call(ctx, control.MethodStopActiveTask, nil, &stopRes); err != nil || !stopRes.Stopped {
		t.Fatalf("StopActiveTask failed: res=%+v err=%v", stopRes, err)
	}
	stopElapsed := time.Since(stopStart)
	t.Logf("Measured real RPC Stop latency: %v", stopElapsed)
	if stopElapsed > 300*time.Millisecond {
		t.Fatalf("Stop latency %v exceeded 300ms target", stopElapsed)
	}

	// Red-Team 5: Verify redacted JSONL log files contain ZERO leaked secret prompt/input/token strings!
	logFiles, err := filepath.Glob(filepath.Join(logDir, "*.jsonl"))
	if err != nil || len(logFiles) == 0 {
		t.Fatalf("expected JSONL log file in %s, got %v err=%v", logDir, logFiles, err)
	}
	for _, lf := range logFiles {
		raw, err := os.ReadFile(lf)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secretPromptMarker) {
			t.Fatalf("PRIVACY VIOLATION: secret marker leaked into redacted log file %s!", lf)
		}
	}
}
