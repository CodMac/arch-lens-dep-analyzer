package symbol_resolver

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func isCastKeyword(name string) bool {
	switch name {
	case "static_cast", "dynamic_cast", "const_cast", "reinterpret_cast":
		return true
	}
	return false
}

// castTemplateArg 取 template_function 的模板实参类型文本。
func castTemplateArg(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	if node.Kind() == "template_function" {
		if args := node.ChildByFieldName("arguments"); args != nil {
			for i := 0; i < args.NamedChildCount(); i++ {
				if name := typeNodeName(args.NamedChild(i), src); name != "" {
					return name
				}
			}
		}
	}
	return ""
}

// typeNodeName 提取类型节点的名称文本（template_type 取模板名）。
func typeNodeName(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	switch node.Kind() {
	case "type_descriptor":
		if t := node.ChildByFieldName("type"); t != nil {
			return typeNodeName(t, src)
		}
	case "template_type":
		if n := node.ChildByFieldName("name"); n != nil {
			return helper.GetNodeContent(n, src)
		}
	case "qualified_identifier", "type_identifier", "primitive_type", "sized_type_specifier":
		return helper.GetNodeContent(node, src)
	}
	return helper.GetNodeContent(node, src)
}

// findAncestorOrSelf 向上查找指定 kind 的节点。
func findAncestorOrSelf(node coreast.Node, kinds ...string) coreast.Node {
	for curr := node; curr != nil; curr = curr.Parent() {
		for _, k := range kinds {
			if curr.Kind() == k {
				return curr
			}
		}
		if strings.HasSuffix(curr.Kind(), "_statement") {
			return nil
		}
	}
	return nil
}

// isTypeKind 判定元素能否作为「类型或成员宿主」。
// 含 Namespace：限定名接收者（sub::func 的 sub）需要按 namespace 查找成员。
// 纯类型目标（ResolveTypeAt）另行排除 Namespace，见该函数。
func isTypeKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Struct, model.Enum, model.Type, model.Namespace, model.Interface:
		return true
	}
	return false
}

func isFunctionKind(k model.ElementKind) bool {
	switch k {
	case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
		return true
	}
	return false
}

func isDeclKind(k model.ElementKind) bool {
	return k == model.FunctionDecl || k == model.MethodDecl
}

// isControlFlowKind 判定语句是否引入控制流声明作用域（与 Collector 保持一致）。
func isControlFlowKind(kind string) bool {
	switch kind {
	case "if_statement", "for_statement", "while_statement", "do_statement",
		"switch_statement", "try_statement", "catch_clause", "for_range_loop":
		return true
	}
	return false
}

// primaryBodyNode 返回语句的主执行体节点（if 取 consequence，其余取 body）。
func primaryBodyNode(node coreast.Node) coreast.Node {
	if node.Kind() == "if_statement" {
		if b := node.ChildByFieldName("consequence"); b != nil {
			return b
		}
	} else if b := node.ChildByFieldName("body"); b != nil {
		return b
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		if ch := node.NamedChild(i); ch != nil && ch.Kind() == "compound_statement" {
			return ch
		}
	}
	return nil
}

// nodeInStatementHead 判定 node 是否位于语句的「头部」（条件/初始化/更新/参数），
// 而非主执行体、else 体或 catch 体。只有头部节点才需要补该语句的声明作用域块。
func nodeInStatementHead(node, stmt coreast.Node) bool {
	body := primaryBodyNode(stmt)
	for n := node; n != nil && !n.Equal(stmt); n = n.Parent() {
		if body != nil && n.Equal(body) {
			return false
		}
		switch n.Kind() {
		case "else_clause", "catch_clause":
			return false
		}
	}
	return true
}

// blockQNByRange 按字节区间查找 body 对应的 ScopeBlock QN。
// 用区间而非节点身份，兼容主树/原始树/回补树的不同节点实例。
func blockQNByRange(fc core.FileContext, body coreast.Node) string {
	s, e := body.StartByte(), body.EndByte()
	if sc, ok := fc.(cppctx.ScopeSpanAware); ok {
		return sc.BlockQNAt(s, e)
	}
	for _, entry := range fc.Definitions() {
		if entry.Element.Kind != model.ScopeBlock || entry.Node == nil {
			continue
		}
		if entry.Node.StartByte() == s && entry.Node.EndByte() == e {
			return entry.Element.QualifiedName
		}
	}
	return ""
}
