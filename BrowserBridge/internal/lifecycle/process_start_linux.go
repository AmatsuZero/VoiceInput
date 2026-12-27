//go:build linux

package lifecycle

import (
	"fmt"
	"os"
)

func processStartTimeUnix(pid int) int64 {
	st, err := os.Stat(fmt.Sprintf("/proc/%d", pid))
	if err != nil {
		return 0
	}
	return st.ModTime().Unix()
}
