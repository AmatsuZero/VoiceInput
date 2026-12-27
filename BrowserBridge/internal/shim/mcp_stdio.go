package shim

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/control"
)

// RunMCPStdio runs the thin `voiceinput-bridge mcp-stdio` shim so any standard MCP client
// (Manus Desktop, Workbuddy, Doubao, Claude Desktop, Cursor, etc.) can attach directly to the
// sole singleton daemon over OS-permissioned daemon.sock / Named Pipe (§6.1 / §6.6).
func RunMCPStdio(ctx context.Context, paths config.Paths, spawnBinary string, extraDaemonArgs []string, stdin io.Reader, stdout io.Writer) error {
	wakeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	_, blocked, err := control.EnsureDaemonReady(wakeCtx, paths, spawnBinary, extraDaemonArgs)
	if err != nil {
		if blocked != nil {
			b, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"error": map[string]any{
					"code":    -32001,
					"message": blocked.Message,
					"data":    blocked,
				},
			})
			_, _ = stdout.Write(append(b, '\n'))
		}
		return err
	}

	conn, err := control.DialRaw(ctx, paths.ControlSocket)
	if err != nil {
		return fmt.Errorf("dial daemon control socket: %w", err)
	}
	defer conn.Close()

	attachReq, _ := json.Marshal(control.RPCRequest{
		JSONRPC: "2.0",
		ID:      "attach",
		Method:  control.MethodAttachMCPStdio,
	})
	if _, err := conn.Write(append(attachReq, '\n')); err != nil {
		return fmt.Errorf("send mcp attach preamble: %w", err)
	}

	reader := bufio.NewReaderSize(conn, 64*1024)
	ackLine, err := reader.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read mcp attach ack: %w", err)
	}
	var ackResp control.RPCResponse
	if err := json.Unmarshal(ackLine, &ackResp); err != nil || ackResp.Error != nil {
		return fmt.Errorf("mcp-stdio attach rejected: %s", string(ackLine))
	}

	pumpCtx, pumpCancel := context.WithCancel(ctx)
	defer pumpCancel()

	var wg sync.WaitGroup
	wg.Add(2)

	// MCP client stdin -> daemon.sock
	go func() {
		defer wg.Done()
		defer pumpCancel()
		_, _ = io.Copy(conn, stdin)
	}()

	// daemon.sock -> MCP client stdout
	go func() {
		defer wg.Done()
		defer pumpCancel()
		_, _ = io.Copy(stdout, reader)
	}()

	<-pumpCtx.Done()
	_ = conn.Close()
	wg.Wait()
	return nil
}
