package lifecycle

import (
	"os/exec"
	"time"
)

const DefaultTerminateGrace = 500 * time.Millisecond

// ManagedProcess wraps a spawned Agent child process tree (macOS process group / Windows child Job Object).
// The daemon itself is NEVER bound to a parent VoiceInput Job Object (design §4.3 decoupling).
type ManagedProcess interface {
	PID() int
	PGID() int
	StartTimeUnix() int64
	TerminateGracefully(grace time.Duration) error
	Close() error
}

// PrepareAgentCommand configures platform-specific process group isolation before cmd.Start().
func PrepareAgentCommand(cmd *exec.Cmd) {
	prepareAgentCommandPlatform(cmd)
}

// AttachStartedAgent attaches platform process-tree lifecycle tracking immediately after cmd.Start().
func AttachStartedAgent(cmd *exec.Cmd) (ManagedProcess, error) {
	return attachStartedAgentPlatform(cmd)
}

// KillOrphanProcessGroup kills a leftover Agent process group after verifying its start time
// to guard against PID reuse after crash recovery.
func KillOrphanProcessGroup(pgid int, expectedStartUnix int64) bool {
	return killOrphanProcessGroupPlatform(pgid, expectedStartUnix)
}
