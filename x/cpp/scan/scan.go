// Package scan 提供 C/C++ 源码的字节级扫描原语（引号/行尾/标识符）。
// 各处调用点对口径的差异以显式参数表达，避免同一逻辑多份副本各自漂移。
package scan

// SkipQuoted 从 i 处的引号起跳过字符串/字符字面量（含转义），返回右引号之后的下标。
// stopAtNewline 为 true 时遇未闭合的换行即返回换行下标（宏展开体按行处理）；
// 为 false 时忽略换行，直到闭合或源码结束。
func SkipQuoted(src []byte, i int, quote byte, stopAtNewline bool) int {
	i++
	for i < len(src) {
		if src[i] == '\\' && i+1 < len(src) {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		if stopAtNewline && src[i] == '\n' {
			return i
		}
		i++
	}
	return i
}

// LineEnd 从 p 起找到行尾。includeNewline 为 true 时返回 '\n' 之后的下标，
// 否则返回 '\n' 的下标（到达源码末尾时均返回 len(src)）。
func LineEnd(src []byte, p int, includeNewline bool) int {
	for p < len(src) && src[p] != '\n' {
		p++
	}
	if includeNewline && p < len(src) {
		return p + 1
	}
	return p
}

// IsIdentChar 判断 c 是否为 C/C++ 标识符字符（字母/数字/下划线）。
func IsIdentChar(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
