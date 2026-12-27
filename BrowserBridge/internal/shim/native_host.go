package shim

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
	"github.com/daubert/voiceinput/browser-bridge/internal/control"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// RunNativeHost runs the thin Chrome Native Messaging shim (4-byte LE stdio <-> daemon.sock NDJSON).
// It strictly respects lifecycle.json (never resurrects user_stopped, reports SERVICE_CRASH_LOOP).
func RunNativeHost(ctx context.Context, paths config.Paths, spawnBinary string, stdin io.Reader, stdout io.Writer) error {
	wakeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	_, blocked, err := control.EnsureDaemonReady(wakeCtx, paths, spawnBinary, nil)
	if err != nil {
		if blocked != nil {
			env, envErr := protocol.NewEnvelope(protocol.TypeServiceStatus, blocked)
			if envErr == nil {
				if raw, encErr := env.Encode(); encErr == nil {
					_ = gateway.WriteNativeFrame(stdout, raw)
				}
			}
			return nil
		}
		return err
	}

	conn, err := control.DialRaw(ctx, paths.ControlSocket)
	if err != nil {
		return fmt.Errorf("dial daemon control socket: %w", err)
	}
	defer conn.Close()

	// Send attach preamble to switch daemon.sock connection into Wire v1 NDJSON stream.
	attachReq, _ := json.Marshal(control.RPCRequest{
		JSONRPC: "2.0",
		ID:      "attach",
		Method:  control.MethodAttachNativeHost,
	})
	if _, err := conn.Write(append(attachReq, '\n')); err != nil {
		return fmt.Errorf("send attach preamble: %w", err)
	}

	reader := bufio.NewReaderSize(conn, 64*1024)
	ackLine, err := reader.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read attach ack: %w", err)
	}
	var ackResp control.RPCResponse
	if err := json.Unmarshal(ackLine, &ackResp); err != nil || ackResp.Error != nil {
		return fmt.Errorf("attach native host rejected: %s", string(ackLine))
	}

	pumpCtx, pumpCancel := context.WithCancel(ctx)
	defer pumpCancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	// Chrome stdio -> daemon.sock NDJSON
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer pumpCancel()
		for {
			frame, rerr := gateway.ReadNativeFrame(stdin)
			if rerr != nil {
				if !errors.Is(rerr, io.EOF) {
					errCh <- rerr
				}
				return
			}
			// Enforce <=800 KB valid Wire v1 frame before forwarding.
			if _, derr := protocol.DecodeEnvelope(frame); derr != nil {
				continue
			}
			if _, werr := conn.Write(append(frame, '\n')); werr != nil {
				errCh <- werr
				return
			}
		}
	}()

	// daemon.sock NDJSON -> Chrome stdio 4-byte LE frame
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer pumpCancel()
		sc := bufio.NewScanner(reader)
		sc.Buffer(make([]byte, 0, 64*1024), protocol.MaxMessageBytes+1024)
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 {
				continue
			}
			if werr := gateway.WriteNativeFrame(stdout, line); werr != nil {
				errCh <- werr
				return
			}
		}
		if serr := sc.Err(); serr != nil && pumpCtx.Err() == nil {
			errCh <- serr
		}
	}()

	<-pumpCtx.Done()
	_ = conn.Close()
	wg.Wait()

	select {
	case e := <-errCh:
		return e
	default:
		return nil
	}
}
