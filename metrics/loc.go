// Package metrics 提供与语言无关的源码度量计算。
package metrics

import (
	"bytes"
	"strings"
)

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

// CountEffectiveLines 统计有效代码行数：移除块注释后，排除空行与整行单行注释。
// 用于元素/文件的「有效 LOC」指标（Java/C++ 共用同一口径）。
func CountEffectiveLines(src []byte) int {
	text := string(src)
	// 移除块注释（不处理字符串字面量中的注释标记，与既有实现一致）。
	for {
		start := strings.Index(text, "/*")
		if start < 0 {
			break
		}
		end := strings.Index(text[start+2:], "*/")
		if end < 0 {
			text = text[:start]
			break
		}
		text = text[:start] + text[start+2+end+2:]
	}
	loc := 0
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "//") {
			loc++
		}
	}
	return loc
}
