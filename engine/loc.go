package engine

import "github.com/CodMac/arch-lens-dep-analyzer/metrics"

// CountLOC 统计源码行数（物理行数 / 非空行数），实现见 metrics.CountLOC。
func CountLOC(src []byte) (lines, codeLines int) {
	return metrics.CountLOC(src)
}
