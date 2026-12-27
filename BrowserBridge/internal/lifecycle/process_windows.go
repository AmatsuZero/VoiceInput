//go:build windows

package lifecycle

import (
	"fmt"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsManagedProcess struct {
	pid       int
	job       windows.Handle
	startUnix int64
}

func prepareAgentCommandPlatform(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}

// attachStartedAgentPlatform creates a dedicated child Job Object solely for the Agent
// subprocess tree (with KILL_ON_JOB_CLOSE so daemon crashes never leave orphan agents).
func attachStartedAgentPlatform(cmd *exec.Cmd) (ManagedProcess, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateJobObject: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("SetInformationJobObject: %w", err)
	}

	procHandle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("OpenProcess(%d): %w", cmd.Process.Pid, err)
	}
	defer windows.CloseHandle(procHandle)

	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("AssignProcessToJobObject: %w", err)
	}

	return &windowsManagedProcess{
		pid:       cmd.Process.Pid,
		job:       job,
		startUnix: time.Now().Unix(),
	}, nil
}

func (p *windowsManagedProcess) PID() int             { return p.pid }
func (p *windowsManagedProcess) PGID() int            { return p.pid }
func (p *windowsManagedProcess) StartTimeUnix() int64 { return p.startUnix }

func (p *windowsManagedProcess) TerminateGracefully(grace time.Duration) error {
	if p.job == 0 {
		return nil
	}
	_ = windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.pid))
	if grace > 0 {
		time.Sleep(min(grace, 150*time.Millisecond))
	}
	return windows.TerminateJobObject(p.job, 1)
}

func (p *windowsManagedProcess) Close() error {
	if p.job == 0 {
		return nil
	}
	err := windows.CloseHandle(p.job)
	p.job = 0
	return err
}

func killOrphanProcessGroupPlatform(pid int, _ int64) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1) == nil
}
