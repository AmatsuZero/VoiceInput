package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/daubert/voiceinput/browser-bridge/internal/config"
)

// RuntimeInfo is atomically written to 0600 runtime.json by the sole active daemon.
type RuntimeInfo struct {
	PID             int    `json:"pid"`
	WSPort          int    `json:"wsPort"`
	ControlSock     string `json:"controlSock"`
	ProtocolVersion string `json:"protocolVersion"`
	Version         string `json:"version"`
	StartedAt       int64  `json:"startedAt"`
}

// AlreadyRunningError indicates another healthy daemon already owns the singleton lock.
type AlreadyRunningError struct {
	Existing RuntimeInfo
}

func (e *AlreadyRunningError) Error() string {
	return fmt.Sprintf("voiceinput-bridge daemon already running (pid=%d, wsPort=%d)", e.Existing.PID, e.Existing.WSPort)
}

// IsAlreadyRunning extracts AlreadyRunningError if present.
func IsAlreadyRunning(err error) (*AlreadyRunningError, bool) {
	var target *AlreadyRunningError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// SingletonLock represents ownership of the machine-wide daemon lock.
type SingletonLock interface {
	WriteRuntime(info RuntimeInfo) error
	Release() error
}

// ReadRuntimeInfo loads runtime.json if present.
func ReadRuntimeInfo(path string) (RuntimeInfo, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return RuntimeInfo{}, err
	}
	var info RuntimeInfo
	if err := json.Unmarshal(b, &info); err != nil {
		return RuntimeInfo{}, err
	}
	return info, nil
}

func writeRuntimeInfo(path string, info RuntimeInfo) error {
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(path, append(b, '\n'))
}
