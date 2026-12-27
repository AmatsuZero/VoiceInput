//go:build !windows

package lifecycle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
)

type unixSingletonLock struct {
	file        *os.File
	lockPath    string
	runtimePath string
}

// AcquireSingletonLock acquires an exclusive non-blocking flock on lockPath.
// On macOS/Unix, the OS kernel automatically releases flock when a process crashes,
// preventing stale locks; if another healthy daemon holds the lock, AlreadyRunningError is returned.
func AcquireSingletonLock(lockPath, runtimePath string) (SingletonLock, error) {
	if err := config.EnsurePrivateDir(filepath.Dir(lockPath)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", lockPath, err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			existing, _ := ReadRuntimeInfo(runtimePath)
			return nil, &AlreadyRunningError{Existing: existing}
		}
		return nil, fmt.Errorf("flock %s: %w", lockPath, err)
	}
	return &unixSingletonLock{
		file:        f,
		lockPath:    lockPath,
		runtimePath: runtimePath,
	}, nil
}

func (l *unixSingletonLock) WriteRuntime(info RuntimeInfo) error {
	return writeRuntimeInfo(l.runtimePath, info)
}

func (l *unixSingletonLock) Release() error {
	if l.file == nil {
		return nil
	}
	_ = os.Remove(l.runtimePath)
	_ = unix.Flock(int(l.file.Fd()), unix.LOCK_UN)
	err := l.file.Close()
	l.file = nil
	return err
}
