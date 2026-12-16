package main

import "fmt"

// 构建信息由发布流水线通过 `-ldflags -X` 注入；源码构建保留默认值。
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// versionString 返回单行构建版本信息（供 -version 输出）。
func versionString() string {
	return fmt.Sprintf("arch-lens-dep-analyzer %s (commit %s, built %s)", version, commit, date)
}
