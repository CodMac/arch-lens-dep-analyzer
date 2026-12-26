// Package astutil 提供语言无关的 AST 节点读取辅助。
// 各语言在文本 Trim、列号基等口径上的差异以显式参数表达，避免重复实现各自漂移。
package astutil

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// NodeText 返回节点源码文本（nil 安全）。trim 为 true 时去除首尾空白
// （C/C++ 口径），为 false 时原样返回（Java 口径）。
func NodeText(n coreast.Node, src []byte, trim bool) string {
	if n == nil {
		return ""
	}
	s := n.Utf8Text(src)
	if trim {
		return strings.TrimSpace(s)
	}
	return s
}

// ExtractLocation 从节点提取 Location（行号恒 1 基）。
// oneBasedColumn 为 true 时列号 1 基（C/C++ 口径），为 false 时 0 基（Java 口径）。
func ExtractLocation(node coreast.Node, path string, oneBasedColumn bool) *model.Location {
	if node == nil {
		return nil
	}
	sp := node.StartPoint()
	ep := node.EndPoint()
	columnOffset := 0
	if oneBasedColumn {
		columnOffset = 1
	}
	return &model.Location{
		FilePath:    path,
		StartLine:   sp.Row + 1,
		EndLine:     ep.Row + 1,
		StartColumn: sp.Column + columnOffset,
		EndColumn:   ep.Column + columnOffset,
	}
}
