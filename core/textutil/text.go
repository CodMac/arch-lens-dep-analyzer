// Package textutil 提供语言无关的文本处理辅助。
package textutil

import "strings"

// PackagePrefix 从全限定名提取包前缀：最后一段分隔符 sep 之前的部分。
// 无分隔符或位于首位时返回 fallback（不同语言对「无包」的哨兵不同）。
func PackagePrefix(qn, sep, fallback string) string {
	if i := strings.LastIndex(qn, sep); i > 0 {
		return qn[:i]
	}
	return fallback
}
