//go:build linux || darwin || freebsd || netbsd || openbsd

package profile

import (
	"syscall"
	"time"
)

// ProcessCPU 返回当前进程累计的 user+sys CPU 时间。
func ProcessCPU() (time.Duration, bool) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, false
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano()), true
}
