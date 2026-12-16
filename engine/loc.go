package engine

import "bytes"

// CountLOC 统计源码行数：
//   - lines 为物理行数（'\n' 数量，末行非空时补一行）；
//   - codeLines 为去掉首尾空白后仍非空的行数（不含空行与纯空白行）。
//
// 不剔除注释与字符串，口径与常规 LOC 工具保持一致。兼容 CRLF / 单行无换行
// 等边界情况。
func CountLOC(src []byte) (lines, codeLines int) {
	if len(src) == 0 {
		return 0, 0
	}
	for _, line := range bytes.Split(src, []byte{'\n'}) {
		if n := len(bytes.TrimSpace(line)); n > 0 {
			codeLines++
		}
		lines++
	}
	// 以 '\n' 结尾时 Split 会多出一个空元素，不计为一行。
	if src[len(src)-1] == '\n' {
		lines--
	}
	return lines, codeLines
}
