//go:build !windows && !linux && !darwin && !freebsd && !netbsd && !openbsd

package profile

import "time"

// ProcessCPU 在不支持的平台返回 false，调用方应忽略 CPU 指标。
func ProcessCPU() (time.Duration, bool) { return 0, false }
