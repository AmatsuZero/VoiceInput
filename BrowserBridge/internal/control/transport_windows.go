//go:build windows

package control

import (
	"context"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

func listenControl(addr string) (net.Listener, error) {
	cfg := &winio.PipeConfig{
		// Owner-only full access DACL (prevents other local users from connecting).
		SecurityDescriptor: "D:P(A;;GA;;;OW)",
		MessageMode:        false,
		InputBufferSize:    64 * 1024,
		OutputBufferSize:   64 * 1024,
	}
	return winio.ListenPipe(addr, cfg)
}

func cleanupControl(_ string) {}

func dialControl(ctx context.Context, addr string) (net.Conn, error) {
	timeout := 2 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem < timeout {
			timeout = rem
		}
	}
	return winio.DialPipeContext(ctx, addr)
}
