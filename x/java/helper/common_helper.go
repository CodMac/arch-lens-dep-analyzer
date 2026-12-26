// Package helper 提供 Java 语言通用解析辅助能力。
// 具体实现已按职责下沉到 types/modelutil/jdk/metrics/resolve 等子包，
// 本包保留少量 AST/位置辅助并作为兼容出口（见 compat.go）。
package helper

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/core/astutil"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// GetNodeContent 返回 AST 节点的源码文本（nil 安全）。Java 口径不 Trim。
func GetNodeContent(n coreast.Node, src []byte) string {
	return astutil.NodeText(n, src, false)
}

// IsCommentKind 判断节点是否为注释（line_comment / block_comment）。
// tree-sitter 把注释作为具名「extra」节点插入语法树，遍历 formal_parameters、
// class_body 等的 NamedChild 时若不过滤，会把注释误当成声明（如参数列表内
// 的行注释被当成一个参数）。
func IsCommentKind(kind string) bool {
	return kind == "line_comment" || kind == "block_comment"
}

// FindNearestKind 自 n 起向上查找第一个匹配 kind 的祖先节点（含自身），
// 遇到语句边界或 class_body 即停。
func FindNearestKind(n coreast.Node, kinds ...string) coreast.Node {
	for curr := n; curr != nil; curr = curr.Parent() {
		for _, k := range kinds {
			if curr.Kind() == k {
				return curr
			}
		}
		if strings.HasSuffix(curr.Kind(), "_statement") || curr.Kind() == "class_body" {
			break
		}
	}
	return nil
}

// MatchLocation 判断 AST 节点位置是否与元素位置一致。
func MatchLocation(n coreast.Node, ele *model.CodeElement) bool {
	if n == nil || ele == nil || ele.Location == nil {
		return false
	}
	sp := n.StartPoint()
	ep := n.EndPoint()
	return (sp.Row+1 == ele.Location.StartLine) &&
		(ep.Row+1 == ele.Location.EndLine) &&
		(sp.Column == ele.Location.StartColumn) &&
		(ep.Column == ele.Location.EndColumn)
}
