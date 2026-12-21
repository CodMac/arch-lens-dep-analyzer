package ele

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func countEffectiveLOC(src []byte) int {
	text := string(src)
	// 移除块注释。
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

// isGlobalDeclaration 判定 declaration 是否为全局变量（顶层或 namespace 内）。
// declaration_list（namespace/extern "C" 的体）与 linkage_specification 不改变作用域，
// 需继续上溯；否则 `extern "C" { int v; }` 内的全局变量会被误判为非全局。
func isGlobalDeclaration(node coreast.Node) bool {
	for curr := node.Parent(); curr != nil; curr = curr.Parent() {
		switch curr.Kind() {
		case "translation_unit", "namespace_definition":
			return true
		case "declaration_list", "linkage_specification":
			continue
		default:
			return false
		}
	}
	return false
}

// linkageOf 返回元素最近外层链接规范（extern "C" -> "C"）；无则空。
func linkageOf(node coreast.Node, src []byte) string {
	for anc := node.Parent(); anc != nil; anc = anc.Parent() {
		if anc.Kind() != "linkage_specification" {
			continue
		}
		for i := 0; i < anc.NamedChildCount(); i++ {
			ch := anc.NamedChild(i)
			if ch != nil && ch.Kind() == "string_literal" {
				return strings.Trim(helper.GetNodeContent(ch, src), `"`)
			}
		}
		return ""
	}
	return ""
}

// visibilityOf 返回成员所在的访问级别（最近的前置 access_specifier）。
func visibilityOf(node coreast.Node, src []byte) string {
	p := node.Parent()
	if p == nil || p.Kind() != "field_declaration_list" {
		return ""
	}
	vis := ""
	for i := 0; i < p.ChildCount(); i++ {
		ch := p.Child(i)
		if ch.Kind() == "access_specifier" {
			vis = strings.TrimSpace(ch.Utf8Text(src))
			continue
		}
		if ch.Equal(node) {
			return vis
		}
	}
	return vis
}
