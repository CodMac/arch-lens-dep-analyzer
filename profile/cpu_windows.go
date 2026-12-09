//go:build windows

package profile

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procGetProcessTimes = kernel32.NewProc("GetProcessTimes")
)

// ProcessCPU 返回当前进程累计的 user+sys CPU 时间。
func ProcessCPU() (time.Duration, bool) {
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, false
	}
	var creation, exit, kernel, user syscall.Filetime
	r, _, _ := procGetProcessTimes.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&creation)),
		uintptr(unsafe.Pointer(&exit)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if r == 0 {
		return 0, false
	}
	return filetimeToDuration(kernel) + filetimeToDuration(user), true
}

// filetimeToDuration 将 FILETIME（100ns 单位）转为 time.Duration。
func filetimeToDuration(ft syscall.Filetime) time.Duration {
	n := (uint64(ft.HighDateTime) << 32) | uint64(ft.LowDateTime)
	return time.Duration(n * 100)
}
