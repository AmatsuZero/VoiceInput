//go:build windows

package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
)

type windowsSingletonLock struct {
	handle      windows.Handle
	runtimePath string
}

// AcquireSingletonLock acquires the per-user session Windows Named Mutex.
func AcquireSingletonLock(lockPath, runtimePath string) (SingletonLock, error) {
	if err := config.EnsurePrivateDir(filepath.Dir(runtimePath)); err != nil {
		return nil, err
	}
	mutexName := windowsMutexName(lockPath)
	ptr, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return nil, fmt.Errorf("encode mutex name: %w", err)
	}
	h, err := windows.CreateMutex(nil, true, ptr)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			if h != 0 {
				_ = windows.CloseHandle(h)
			}
			existing, _ := ReadRuntimeInfo(runtimePath)
			return nil, &AlreadyRunningError{Existing: existing}
		}
		return nil, fmt.Errorf("CreateMutex(%s): %w", mutexName, err)
	}
	return &windowsSingletonLock{
		handle:      h,
		runtimePath: runtimePath,
	}, nil
}

func windowsMutexName(lockPath string) string {
	clean := strings.ToLower(filepath.Clean(lockPath))
	if strings.Contains(clean, `\appdata\local\voiceinput\bridge\bridge.lock`) {
		return `Local\VoiceInputBridgeDaemonV1`
	}
	sum := sha256.Sum256([]byte(clean))
	return `Local\VoiceInputBridgeDaemonV1_` + hex.EncodeToString(sum[:8])
}

func (l *windowsSingletonLock) WriteRuntime(info RuntimeInfo) error {
	return writeRuntimeInfo(l.runtimePath, info)
}

func (l *windowsSingletonLock) Release() error {
	if l.handle == 0 {
		return nil
	}
	_ = os.Remove(l.runtimePath)
	_ = windows.ReleaseMutex(l.handle)
	err := windows.CloseHandle(l.handle)
	l.handle = 0
	return err
}
