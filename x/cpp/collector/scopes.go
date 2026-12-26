package collector

import (
	"fmt"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// =============================================================================
// 声明器工具
// =============================================================================

// isBlockScope 判定 compound_statement 是否应作为独立作用域块。
// 函数体/Lambda 体的块由函数/Lambda 自身承载，不重复建块。
// isControlFlowScope 判定语句是否引入独立声明作用域。
func isControlFlowScope(kind string) bool {
	switch kind {
	case "if_statement", "for_statement", "while_statement", "do_statement",
		"switch_statement", "try_statement", "catch_clause", "for_range_loop":
		return true
	}
	return false
}

// primaryBody 返回语句的主执行体：if 取 consequence，其余取 body 字段；
// 兜底取第一个 compound_statement 子节点。
func primaryBody(node coreast.Node) coreast.Node {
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

// isBodyLike 判定子节点是否应在外层作用域处理（分支体/嵌套语句），
// 而非挂到当前语句的声明作用域。
func isBodyLike(kind string) bool {
	switch kind {
	case "compound_statement", "else_clause", "catch_clause",
		"if_statement", "for_statement", "while_statement", "do_statement",
		"switch_statement", "try_statement", "for_range_loop":
		return true
	}
	return false
}

// collectControlFlowScope 把语句内的声明挂到主执行体的 ScopeBlock 下。
// 先处理主执行体（创建语句体块，编号与原先一致），再把其余子节点按其性质
// 分派：分支体/嵌套语句留在外层作用域，声明/参数/循环变量挂到块下。
func (c *Collector) collectControlFlowScope(node coreast.Node, fCtx core.FileContext, currentQN, tmplParams string, specArgs []string, occurrences map[string]int, depth int) bool {
	body := primaryBody(node)
	if body == nil {
		return false
	}
	// 主执行体是 compound_statement 时才会产 ScopeBlock；用 #block 计数
	// 直接推出块 QN，避免依赖 Definitions 查找（跨树补元素时 AddDefinition
	// 会按 QN 去重，第二棵树新建的块条目不会入库）。
	before := occurrences["#block"]
	c.collectBasicDefinitions(body, fCtx, currentQN, tmplParams, specArgs, occurrences, depth+1)
	if occurrences["#block"] == before {
		return false
	}
	blockQN := c.resolver.BuildQualifiedName(currentQN, fmt.Sprintf("block$%d", occurrences["#block"]))

	childOcc := make(map[string]int)
	src := *fCtx.SourceBytes()
	// range-for 的循环变量不在 declaration 节点内，需显式注册到块下。
	if node.Kind() == "for_range_loop" {
		if items, _ := c.identifyElements(node, fCtx, tmplParams); len(items) > 0 {
			for i := range items {
				it := &items[i]
				c.assignQN(it, blockQN, childOcc, src)
				it.elem.Path = fCtx.FilePath()
				it.elem.Location = helper.ExtractLocation(node, fCtx.FilePath())
				if it.isDecl {
					it.elem.GetMores()[constants.IsDeclaration] = true
				}
				fCtx.AddDefinition(&core.DefinitionEntry{
					Element: it.elem, ParentQN: it.parentQN, Node: node,
				})
			}
		}
	}

	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch == nil || ch.Equal(body) {
			continue
		}
		if isBodyLike(ch.Kind()) {
			// 分支体/嵌套语句仍属外层作用域，必须沿用外层 occurrences，
			// 否则块序号会从 1 重新计数并与已有块 QN 冲突。
			c.collectBasicDefinitions(ch, fCtx, currentQN, tmplParams, specArgs, occurrences, depth+1)
			continue
		}
		c.collectBasicDefinitions(ch, fCtx, blockQN, tmplParams, specArgs, childOcc, depth+1)
	}
	return true
}

// collectFriendDeclaration 处理类内 friend 声明：
//   - friend class/struct X;  → 记录友元类型文本
//   - friend <decl>;          → 记录友元函数 "名(签名)"，并在命名空间作用域
//     注册 FunctionDecl（友元函数不是类成员）
func (c *Collector) collectFriendDeclaration(node coreast.Node, fCtx core.FileContext, currentQN, tmplParams string, specArgs []string, depth int) {
	src := *fCtx.SourceBytes()
	var friendType, friendFunc, friendName string
	var innerDecl coreast.Node

	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "type_identifier", "qualified_identifier":
			friendType = declarator.NormalizeQualified(helper.GetNodeContent(ch, src))
		case "declaration":
			innerDecl = ch
			for _, decl := range declarator.Declarators(ch) {
				// 第二返回值表示「是否限定名」，不是成功标志。
				name, _ := declarator.FullName(decl, src)
				if name == "" {
					continue
				}
				friendName = name
				friendFunc = name + declarator.ParamSignature(decl, src)
				break
			}
		}
	}

	if entry, ok := fCtx.FindByQualifiedName(currentQN); ok {
		mores := entry.Element.GetMores()
		if friendType != "" {
			mores[constants.ClassFriendTypes] = appendMoresString(mores[constants.ClassFriendTypes], friendType)
		}
		if friendFunc != "" {
			mores[constants.ClassFriendFunctions] = appendMoresString(mores[constants.ClassFriendFunctions], friendFunc)
		}
	}

	// 非限定友元函数声明注入最近的命名空间作用域（成为真实 FunctionDecl）；
	// 限定友元（friend void Z::g();）声明的是别的类的成员，不能当自由函数注册。
	if innerDecl != nil && friendName != "" && !strings.Contains(friendName, helper.QNSep) {
		c.collectBasicDefinitions(innerDecl, fCtx, helper.PkgOf(currentQN), tmplParams, specArgs, make(map[string]int), depth+1)
	}
}

// appendMoresString 向 []string 型 Mores 追加值（幂等：原始树补元素会重复遇到同一 friend）。
func appendMoresString(cur interface{}, val string) []string {
	if arr, ok := cur.([]string); ok {
		for _, v := range arr {
			if v == val {
				return arr
			}
		}
		return append(arr, val)
	}
	return []string{val}
}

// blockKind 按复合语句的父节点判定作用域块种类。
// 函数体不建 SCOPE_BLOCK（由 FUNCTION/METHOD 元素表示），故不会返回 function_body。
func blockKind(node coreast.Node) string {
	p := node.Parent()
	if p == nil {
		return ""
	}
	switch p.Kind() {
	case "if_statement":
		return "if"
	case "else_clause":
		return "else"
	case "for_statement", "for_range_loop":
		return "for"
	case "while_statement":
		return "while"
	case "do_statement":
		return "do"
	case "switch_statement":
		return "switch"
	case "case_statement":
		return "case"
	case "try_statement":
		return "try"
	case "catch_clause":
		return "catch"
	default:
		return "compound"
	}
}

func isBlockScope(node coreast.Node) bool {
	p := node.Parent()
	if p == nil {
		return false
	}
	switch p.Kind() {
	case "function_definition", "lambda_expression", "field_declaration_list",
		"declaration_list", "translation_unit":
		return false
	}
	return true
}
