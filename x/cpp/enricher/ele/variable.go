package ele

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (e *Enricher) enrichVariable(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	if t := node.ChildByFieldName("type"); t != nil {
		raw := declarator.NormalizeTypeText(helper.GetNodeContent(t, src))
		mores[constants.VariableRawType] = raw
		if args := helper.TemplateArgs(raw); len(args) > 0 {
			mores[constants.TemplateArgs] = args
		}
	}
	if dt := declarator.DeclTypeText(node, elem.Name, src); dt != "" {
		mores[constants.VariableDeclType] = dt
	}
	static, extern, isConst := declarator.ScanStorage(node, src)
	if static {
		mores[constants.VariableIsStatic] = true
	}
	if extern {
		mores[constants.VariableIsExtern] = true
		// `extern int x;` 是声明；`extern int x = 0;` 是定义（带初始化器），
		// 不能标成声明，否则 ImplLink 会把定义误当作声明端。
		if !declarator.HasInitializer(node) {
			mores[constants.IsDeclaration] = true
		}
	}
	if isConst {
		mores[constants.VariableIsConst] = true
	}
	isConstexpr, isThreadLocal, alignas := scanVariableSpecifiers(node, src)
	if isConstexpr {
		mores[constants.VariableIsConstexpr] = true
	}
	if isThreadLocal {
		mores[constants.VariableIsThreadLocal] = true
	}
	if alignas != "" {
		mores[constants.VariableAlignas] = alignas
	}
	if isGlobalDeclaration(node) {
		mores[constants.VariableIsGlobal] = true
	}
}

// scanVariableSpecifiers 提取 constexpr / thread_local / alignas 等变量说明符。
// constexpr 与 alignas 是 type_qualifier，thread_local 是 storage_class_specifier。
func scanVariableSpecifiers(node coreast.Node, src []byte) (isConstexpr, isThreadLocal bool, alignas string) {
	if node == nil {
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		switch ch.Kind() {
		case "storage_class_specifier":
			if strings.TrimSpace(ch.Utf8Text(src)) == "thread_local" {
				isThreadLocal = true
			}
		case "type_qualifier":
			text := strings.TrimSpace(ch.Utf8Text(src))
			switch {
			case text == "constexpr":
				isConstexpr = true
			case strings.HasPrefix(text, "alignas"):
				alignas = alignasValue(ch, src)
			}
		}
	}
	return
}

// alignasValue 取 alignas(...) 括号内的对齐表达式原文（如 "16"、"alignof(T)"）。
func alignasValue(qual coreast.Node, src []byte) string {
	for i := 0; i < qual.NamedChildCount(); i++ {
		aq := qual.NamedChild(i)
		if aq == nil || aq.Kind() != "alignas_qualifier" {
			continue
		}
		text := strings.TrimSpace(aq.Utf8Text(src))
		if open := strings.IndexByte(text, '('); open >= 0 {
			if close := strings.LastIndexByte(text, ')'); close > open {
				return strings.TrimSpace(text[open+1 : close])
			}
		}
	}
	return ""
}

// declarator.DeclTypeText 构造变量的完整声明类型：基类型（含 cv 限定符）+ 声明器限定符。
// 例：`int *p` → `int*`、`const Foo& r` → `const Foo&`、`int arr[4]` → `int[4]`、
// `void (*fp)(int)` → `void (*)(int)`。raw_type 仍只保留基类型（供解析/依赖）。
