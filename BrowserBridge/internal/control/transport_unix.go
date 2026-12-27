//go:build !windows

package control

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
)

func listenControl(addr string) (net.Listener, error) {
	if len(addr) >= 104 {
		return nil, fmt.Errorf("unix socket path %q length %d exceeds macOS 103-byte sun_path limit", addr, len(addr))
	}
	if err := config.EnsurePrivateDir(filepath.Dir(addr)); err != nil {
		return nil, err
	}
	// Remove stale socket file if present (singleton lock already guarantees sole ownership).
	_ = os.Remove(addr)

	ln, err := net.Listen("unix", addr)
	if err != nil {
		return nil, fmt.Errorf("listen unix %s: %w", addr, err)
	}
	if err := os.Chmod(addr, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(addr)
		return nil, fmt.Errorf("chmod unix socket %s: %w", addr, err)
	}
	return ln, nil
}

func cleanupControl(addr string) {
	_ = os.Remove(addr)
}

func dialControl(ctx context.Context, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	return d.DialContext(ctx, "unix", addr)
}
