//go:build !windows

package lifecycle

import (
	"errors"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type unixManagedProcess struct {
	cmd       *exec.Cmd
	pid       int
	pgid      int
	startUnix int64
}

func prepareAgentCommandPlatform(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func attachStartedAgentPlatform(cmd *exec.Cmd) (ManagedProcess, error) {
	pid := cmd.Process.Pid
	pgid, err := unix.Getpgid(pid)
	if err != nil {
		pgid = pid
	}
	startUnix := processStartTimeUnix(pid)
	if startUnix == 0 {
		startUnix = time.Now().Unix()
	}
	return &unixManagedProcess{
		cmd:       cmd,
		pid:       pid,
		pgid:      pgid,
		startUnix: startUnix,
	}, nil
}

func (p *unixManagedProcess) PID() int             { return p.pid }
func (p *unixManagedProcess) PGID() int            { return p.pgid }
func (p *unixManagedProcess) StartTimeUnix() int64 { return p.startUnix }

func (p *unixManagedProcess) TerminateGracefully(grace time.Duration) error {
	if grace <= 0 {
		grace = DefaultTerminateGrace
	}
	if p.pgid <= 0 {
		return nil
	}
	// Step 1: graceful SIGINT to entire process group
	_ = unix.Kill(-p.pgid, unix.SIGINT)

	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !isProcessGroupAlive(p.pgid) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Step 2: deterministic SIGKILL to entire process group
	if err := unix.Kill(-p.pgid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return err
	}
	return nil
}

func (p *unixManagedProcess) Close() error {
	return nil
}

func isProcessGroupAlive(pgid int) bool {
	err := unix.Kill(-pgid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

func killOrphanProcessGroupPlatform(pgid int, expectedStartUnix int64) bool {
	if pgid <= 1 {
		return false
	}
	if !isProcessGroupAlive(pgid) {
		return false
	}
	if expectedStartUnix > 0 {
		actualStart := processStartTimeUnix(pgid)
		if actualStart > 0 {
			diff := actualStart - expectedStartUnix
			if diff < 0 {
				diff = -diff
			}
			// Guard against PID reuse: allow ±3s clock/granularity tolerance.
			if diff > 3 {
				return false
			}
		}
	}
	_ = unix.Kill(-pgid, unix.SIGKILL)
	return true
}

func processStartTimeUnix(pid int) int64 {
	if runtime.GOOS == "darwin" {
		kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
		if err == nil && kp != nil {
			return kp.Proc.P_starttime.Sec
		}
	}
	return 0
}
