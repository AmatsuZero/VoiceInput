package control

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// Client calls JSON-RPC 2.0 methods on the local daemon control socket.
type Client struct {
	addr string
}

// NewClient constructs a control Client for addr.
func NewClient(addr string) *Client {
	return &Client{addr: addr}
}

// Call executes a single JSON-RPC 2.0 method and decodes its result into out.
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	conn, err := dialControl(ctx, c.addr)
	if err != nil {
		return err
	}
	defer conn.Close()

	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	}

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}
	req := RPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  method,
		Params:  rawParams,
	}
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return err
	}

	reader := bufio.NewReader(conn)
	respLine, err := reader.ReadBytes('\n')
	if err != nil {
		return err
	}
	var rawResp struct {
		JSONRPC string          `json:"jsonrpc"`
		Result  json.RawMessage `json:"result"`
		Error   *RPCError       `json:"error"`
	}
	if err := json.Unmarshal(respLine, &rawResp); err != nil {
		return err
	}
	if rawResp.Error != nil {
		return fmt.Errorf("rpc error %d: %s", rawResp.Error.Code, rawResp.Error.Message)
	}
	if out != nil && len(rawResp.Result) > 0 {
		return json.Unmarshal(rawResp.Result, out)
	}
	return nil
}

// EnsureDaemonReady is used by thin shims (native-host / mcp-stdio).
// It NEVER resurrects a user-stopped or breaker-open daemon (§4.3).
// When desiredState == "running" and breaker is closed, it connects to an existing daemon
// or performs one bounded wake-up spawn if spawnBinary != "".
func EnsureDaemonReady(
	ctx context.Context,
	paths config.Paths,
	spawnBinary string,
	extraDaemonArgs []string,
) (HealthResult, *protocol.ServiceStatusPayload, error) {
	store := lifecycle.NewStore(paths.LifecycleFile, nil)
	canWake, code, st, err := store.CanShimWakeUp()
	if err != nil {
		return HealthResult{}, nil, err
	}
	if !canWake {
		return HealthResult{}, buildBlockedServiceStatus(code, st, paths.LogDir), protocol.NewCodedError(code, "daemon unavailable")
	}

	client := NewClient(paths.ControlSocket)
	var health HealthResult
	if err := client.Call(ctx, MethodHealth, nil, &health); err == nil && health.OK {
		return health, nil, nil
	}

	if spawnBinary == "" {
		return HealthResult{}, nil, errors.New("daemon not reachable and auto-spawn disabled")
	}

	args := append([]string{
		"daemon",
		"--bridge-dir", paths.BridgeDir,
		"--control-sock", paths.ControlSocket,
		"--log-dir", paths.LogDir,
	}, extraDaemonArgs...)
	cmd := exec.Command(spawnBinary, args...)
	if err := cmd.Start(); err != nil {
		return HealthResult{}, nil, fmt.Errorf("spawn daemon: %w", err)
	}
	_ = cmd.Process.Release()

	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return HealthResult{}, nil, ctx.Err()
		case <-time.After(75 * time.Millisecond):
		}
		// Re-check lifecycle.json in case the spawned daemon tripped the 60s 3-crash breaker!
		canWakeNow, codeNow, stNow, _ := store.CanShimWakeUp()
		if !canWakeNow {
			return HealthResult{}, buildBlockedServiceStatus(codeNow, stNow, paths.LogDir), protocol.NewCodedError(codeNow, "daemon blocked by lifecycle policy")
		}
		if err := client.Call(ctx, MethodHealth, nil, &health); err == nil && health.OK {
			return health, nil, nil
		}
	}
	return HealthResult{}, nil, errors.New("timed out waiting for voiceinput-bridge daemon readiness")
}

func buildBlockedServiceStatus(code protocol.ErrorCode, st lifecycle.State, logDir string) *protocol.ServiceStatusPayload {
	if code == protocol.ErrServiceCrashLoop {
		var lastCrash int64
		if n := len(st.CrashWindowTimestamps); n > 0 {
			lastCrash = st.CrashWindowTimestamps[n-1]
		}
		return &protocol.ServiceStatusPayload{
			State:              "crash_loop",
			Code:               protocol.ErrServiceCrashLoop,
			Message:            "VoiceInput 浏览器伴生服务在 60 秒内连续异常退出 3 次，已停止自动重启以保护系统资源。请点击手动重启或查看诊断日志。",
			CrashCount:         len(st.CrashWindowTimestamps),
			LastCrashAt:        lastCrash,
			DiagnosticsLogPath: logDir,
			CanManualRestart:   true,
		}
	}
	return &protocol.ServiceStatusPayload{
		State:            st.DesiredState,
		Code:             protocol.ErrServiceStoppedByUser,
		Message:          "VoiceInput 浏览器自动化服务已手动停止，请在 VoiceInput 桌面客户端中重新开启。",
		CanManualRestart: true,
	}
}

// DialRaw opens a raw connection to the local daemon control socket/pipe.
func DialRaw(ctx context.Context, addr string) (net.Conn, error) {
	return dialControl(ctx, addr)
}
