//go:build darwin

package lifecycle

import "golang.org/x/sys/unix"

func processStartTimeUnix(pid int) int64 {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err == nil && kp != nil {
		return kp.Proc.P_starttime.Sec
	}
	return 0
}
