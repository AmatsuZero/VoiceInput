//go:build !darwin && !windows

package lifecycle

func processStartTimeUnix(_ int) int64 {
	return 0
}
