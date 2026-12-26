package declarator

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// HasChildKind 判断节点是否含指定 kind 的直接子节点。
func HasChildKind(node coreast.Node, kind string) bool {
	if node == nil {
		return false
	}
	for i := 0; i < node.ChildCount(); i++ {
		if node.Child(i).Kind() == kind {
			return true
		}
	}
	return false
}

// ScanStorage 提取 static/extern/const 标记。
func ScanStorage(node coreast.Node, src []byte) (static, extern, isConst bool) {
	if node == nil {
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		switch ch.Kind() {
		case "storage_class_specifier":
			switch strings.TrimSpace(ch.Utf8Text(src)) {
			case "static":
				static = true
			case "extern":
				extern = true
			}
		case "type_qualifier":
			if strings.TrimSpace(ch.Utf8Text(src)) == "const" {
				isConst = true
			}
		}
	}
	return
}

// TemplateDeclName 取声明实体的原始名称文本（可能含模板实参）。
func TemplateDeclName(node coreast.Node, src []byte) string {
	switch node.Kind() {
	case "class_specifier", "struct_specifier", "union_specifier", "enum_specifier":
		if n := node.ChildByFieldName("name"); n != nil {
			return helper.GetNodeContent(n, src)
		}
	case "function_definition", "declaration":
		decl := node.ChildByFieldName("declarator")
		if decl == nil {
			return ""
		}
		// 显式特化的函数名是 template_function 节点（identity<int>）。
		if decl.Kind() == "template_function" {
			return helper.GetNodeContent(decl, src)
		}
		if d := FindFunctionDeclarator(decl); d != nil {
			if inner := d.ChildByFieldName("declarator"); inner != nil {
				return helper.GetNodeContent(inner, src)
			}
		}
	}
	return ""
}

// SpecializationArgs 取模板声明内层声明的模板实参（Box<int> -> ["int"]）；
// 非特化声明返回 nil。
func SpecializationArgs(node coreast.Node, src []byte) []string {
	if node == nil {
		return nil
	}
	args := helper.TemplateArgs(TemplateDeclName(node, src))
	if len(args) == 0 {
		return nil
	}
	return args
}
