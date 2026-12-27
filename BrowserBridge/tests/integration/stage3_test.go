package integration

import (
	"context"
	"encoding/json"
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

func TestStage3_ExternalMCPClientStdioAndHTTPFullLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket integration test")
	}

	bridgeBin := buildTestBinary(t)
	mockExtBin := buildPkgBinary(t, "./tools/mock-extension", "mock-extension")

	tmp, err := os.MkdirTemp("/tmp", "vib-s3-*")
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

	// 1. Start singleton daemon.
	daemonCmd := exec.Command(bridgeBin, "daemon",
		"--bridge-dir", bridgeDir,
		"--control-sock", sockPath,
		"--log-dir", logDir,
		"--ws-port", strconv.Itoa(freePort),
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

	// 2. Pair and connect Mock Chrome Extension (simulating user's real Chrome browser).
	rpcClient := control.NewClient(sockPath)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var pairCode control.PairingCodeResult
	if err := rpcClient.Call(ctx, control.MethodGetPairingCode, nil, &pairCode); err != nil || !pairCode.Active {
		t.Fatalf("GetPairingCode failed: %+v err=%v", pairCode, err)
	}

	mockCtx, mockCancel := context.WithCancel(context.Background())
	defer mockCancel()
	mockCmd := exec.CommandContext(mockCtx, mockExtBin,
		"-ws-url", fmt.Sprintf("ws://127.0.0.1:%d/ext/v1", freePort),
		"-pair-code", pairCode.Code,
		"-approval", "approve",
	)
	if err := mockCmd.Start(); err != nil {
		t.Fatalf("start mock-extension: %v", err)
	}
	defer func() {
		mockCancel()
		_ = mockCmd.Wait()
	}()

	// Wait until daemon sees connected extension.
	waitUntil(t, 5*time.Second, func() bool {
		var h control.HealthResult
		return rpcClient.Call(context.Background(), control.MethodHealth, nil, &h) == nil && h.ConnectedCount >= 1
	})

	// 3. Connect an external standard MCP client (simulating Manus / Workbuddy / Doubao / Claude Desktop)
	// via `voiceinput-bridge mcp-stdio`!
	mcpClient := mcp.NewClient(&mcp.Implementation{
		Name:    "manus-desktop-test-client",
		Version: "1.0.0",
	}, nil)
	stdioTransport := &mcp.CommandTransport{
		Command: exec.Command(bridgeBin, "mcp-stdio",
			"--bridge-dir", bridgeDir,
			"--control-sock", sockPath,
			"--log-dir", logDir,
		),
	}
	session, err := mcpClient.Connect(ctx, stdioTransport, nil)
	if err != nil {
		t.Fatalf("external MCP client connect via mcp-stdio failed: %v", err)
	}

	// 4. Verify tools/list returns EXACTLY 17 pure browser tools (zero shell/eval_js/get_cookies!).
	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	forbidden := map[string]bool{
		"eval_js": true, "execute_script": true, "get_cookies": true,
		"read_storage": true, "shell_exec": true, "run_command": true, "read_file": true,
	}
	browserCount := 0
	appCount := 0
	for _, tl := range toolsRes.Tools {
		if forbidden[tl.Name] {
			t.Fatalf("FORBIDDEN tool %q exposed!", tl.Name)
		}
		switch {
		case strings.HasPrefix(tl.Name, "browser_"):
			browserCount++
		case strings.HasPrefix(tl.Name, "app_"):
			appCount++
		default:
			t.Fatalf("unexpected tool %q exposed in baseline App Control Hub MCP", tl.Name)
		}
	}
	if browserCount != 17 || appCount != 6 {
		t.Fatalf("expected 17 browser_* + 6 app_* tools, got browser=%d app=%d (total=%d)",
			browserCount, appCount, len(toolsRes.Tools))
	}

	// 5. Calling browser_snapshot BEFORE browser_session_start MUST fail with UNSOLICITED_TASK_REJECTED.
	unsolicited, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "browser_snapshot",
		Arguments: map[string]any{},
	})
	if err != nil || !unsolicited.IsError || !strings.Contains(firstText(unsolicited), "UNSOLICITED_TASK_REJECTED") {
		t.Fatalf("expected UNSOLICITED_TASK_REJECTED before session_start, got res=%+v err=%v", unsolicited, err)
	}

	// 6. Start external browser session -> Mock Extension approves task.external_request -> acquires global lease!
	startRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "browser_session_start",
		Arguments: map[string]any{
			"goal":        "打开抖音找到 MrBeast 最火视频并验证高风险闸门",
			"client_name": "Manus Desktop",
			"browser":     "chrome",
		},
	})
	if err != nil || startRes.IsError {
		t.Fatalf("browser_session_start failed: res=%+v err=%v", startRes, err)
	}

	var health control.HealthResult
	if err := rpcClient.Call(ctx, control.MethodHealth, nil, &health); err != nil || health.ActiveTask == nil || health.ActiveTask.Origin != "external_mcp" || health.ActiveTask.ExternalClientName != "Manus Desktop" {
		t.Fatalf("expected active external_mcp task in daemon health, got %+v err=%v", health, err)
	}

	// 7. Capture compact DOM snapshot.
	snapRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "browser_snapshot",
		Arguments: map[string]any{},
	})
	if err != nil || snapRes.IsError {
		t.Fatalf("browser_snapshot failed: res=%+v err=%v", snapRes, err)
	}
	snapText := firstText(snapRes)
	if !strings.Contains(snapText, "MrBeast") || !strings.Contains(snapText, "确认支付下单") {
		t.Fatalf("unexpected snapshot content: %s", snapText)
	}
	snapID := extractSnapshotID(snapText)
	if snapID == "" {
		t.Fatalf("could not parse snapshot_id from %q", snapText)
	}

	// 8. Low-risk click on MrBeast video (ref=31) succeeds automatically without blocking!
	lowClick, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "browser_click",
		Arguments: map[string]any{
			"snapshot_id": snapID,
			"ref":         31,
			"intent":      "打开播放量最高的 MrBeast 视频",
		},
	})
	if err != nil || lowClick.IsError {
		t.Fatalf("low-risk click failed: res=%+v err=%v", lowClick, err)
	}

	// 9. High-risk click on payment button (ref=40, isSubmit=true "确认支付下单") triggers Way-A Gate ->
	// mock-extension auto-approves -> daemon consumes one-shot approvedRequestId -> executes!
	highClick, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "browser_click",
		Arguments: map[string]any{
			"snapshot_id": snapID,
			"ref":         40,
			"intent":      "点击确认支付下单",
		},
	})
	if err != nil || highClick.IsError {
		t.Fatalf("high-risk approved click failed: res=%+v err=%v", highClick, err)
	}

	// 10. Way-A security check: file:// navigation MUST be rejected with DOMAIN_BLOCKED!
	badNav, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "browser_navigate",
		Arguments: map[string]any{
			"url": "file:///etc/passwd",
		},
	})
	if err != nil || !badNav.IsError || !strings.Contains(firstText(badNav), "DOMAIN_BLOCKED") {
		t.Fatalf("expected DOMAIN_BLOCKED for file:// URL, got res=%+v err=%v", badNav, err)
	}

	// 11. Way-A security check: closing user's pre-existing tab 101 MUST be rejected with TAB_OUT_OF_SCOPE!
	badClose, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "browser_tabs",
		Arguments: map[string]any{
			"action": "close",
			"tab_id": 101,
		},
	})
	if err != nil || !badClose.IsError || !strings.Contains(firstText(badClose), "TAB_OUT_OF_SCOPE") {
		t.Fatalf("expected TAB_OUT_OF_SCOPE when closing user pre-existing tab, got res=%+v err=%v", badClose, err)
	}

	// 12. Lease Release Guarantee #2: closing external MCP stdio client MUST immediately release global browser lock!
	_ = session.Close()
	waitUntil(t, 3*time.Second, func() bool {
		var h control.HealthResult
		return rpcClient.Call(context.Background(), control.MethodHealth, nil, &h) == nil && h.ActiveTask == nil
	})

	// 13. Verify Streamable HTTP `/mcp` endpoint with external Bearer Token AND 401/403 security!
	var mcpCfg control.MCPConfigResult
	if err := rpcClient.Call(ctx, control.MethodGetMCPConfig, nil, &mcpCfg); err != nil || mcpCfg.ExternalToken == "" || mcpCfg.HTTPURL == "" {
		t.Fatalf("GetMCPConfig failed: %+v err=%v", mcpCfg, err)
	}

	// 13a. Missing token -> 401 Unauthorized
	unauthReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, mcpCfg.HTTPURL, strings.NewReader(`{}`))
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /mcp request, got %d", unauthResp.StatusCode)
	}

	// 13b. Forged Host header -> 403 Forbidden
	forgedReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, mcpCfg.HTTPURL, strings.NewReader(`{}`))
	forgedReq.Host = "evil.example.com:19210"
	forgedReq.Header.Set("Authorization", "Bearer "+mcpCfg.ExternalToken)
	forgedResp, err := http.DefaultClient.Do(forgedReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = forgedResp.Body.Close()
	if forgedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for forged Host on /mcp, got %d", forgedResp.StatusCode)
	}

	// 13c. Valid Streamable HTTP MCP client connects with Bearer externalToken and runs full session!
	httpClient := &http.Client{
		Transport: &bearerRoundTripper{
			base:  http.DefaultTransport,
			token: mcpCfg.ExternalToken,
		},
	}
	httpMCPClient := mcp.NewClient(&mcp.Implementation{Name: "doubao-http-client", Version: "1.0"}, nil)
	httpSess, err := httpMCPClient.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   mcpCfg.HTTPURL,
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("Streamable HTTP MCP connect failed: %v", err)
	}
	defer httpSess.Close()

	httpStart, err := httpSess.CallTool(ctx, &mcp.CallToolParams{
		Name: "browser_session_start",
		Arguments: map[string]any{
			"goal":        "HTTP MCP 外部客户端测试",
			"client_name": "Doubao Desktop",
		},
	})
	if err != nil || httpStart.IsError {
		t.Fatalf("HTTP browser_session_start failed: res=%+v err=%v", httpStart, err)
	}

	// Verify browser_session_end releases lease cleanly (Guarantee #1).
	httpEnd, err := httpSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "browser_session_end",
		Arguments: map[string]any{"summary": "done"},
	})
	if err != nil || httpEnd.IsError {
		t.Fatalf("HTTP browser_session_end failed: res=%+v err=%v", httpEnd, err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		var h control.HealthResult
		return rpcClient.Call(context.Background(), control.MethodHealth, nil, &h) == nil && h.ActiveTask == nil
	})
}

type bearerRoundTripper struct {
	base  http.RoundTripper
	token string
}

func (b *bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	cp := req.Clone(req.Context())
	cp.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(cp)
}

func firstText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			return tc.Text
		}
	}
	b, _ := json.Marshal(res.Content)
	return string(b)
}

func extractSnapshotID(compact string) string {
	idx := strings.Index(compact, "snapshot_id=")
	if idx < 0 {
		return ""
	}
	rest := compact[idx+len("snapshot_id="):]
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func buildPkgBinary(t *testing.T, pkg, name string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), name)
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", out, pkg)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s failed: %v\n%s", pkg, err, string(combined))
	}
	return out
}

func waitUntil(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", timeout)
}
