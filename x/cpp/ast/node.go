// Package ast 提供 C/C++ 语言的 tree-sitter 节点到 core/ast 接口的适配。
package ast

import (
	tsadapter "github.com/CodMac/arch-lens-dep-analyzer/adapter/treesitter"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Node 是语言无关 tree-sitter 适配层的别名（实现见 adapter/treesitter）。
type Node = tsadapter.Node

// Wrap 将一个 tree-sitter 节点包装为 core/ast.Node。
func Wrap(n *sitter.Node) coreast.Node { return tsadapter.Wrap(n) }

// Unwrap 还原为底层 tree-sitter 节点。
func Unwrap(n coreast.Node) *sitter.Node { return tsadapter.Unwrap(n) }
