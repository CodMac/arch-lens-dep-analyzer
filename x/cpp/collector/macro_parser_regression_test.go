package collector_test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestCollectorCppAttributeSpecifierParses 回归 D1：`__attribute__((unused))`
// 出现在函数声明之后或变量声明之后时，应被当作内置属性宏整段置空，语法可解析、
// 不产生 ERROR。
func TestCollectorCppAttributeSpecifierParses(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_attr.cpp": "void f(void) __attribute__((unused));\n" +
			"int x __attribute__((unused));\n",
	}, "case_attr.cpp")

	assertNoParseError(t, sf)
	if firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.FunctionDecl && def.Element.Name == "f"
	}) == nil {
		t.Errorf("FUNCTION_DECL f not collected after __attribute__ blanking")
	}
}

// TestCollectorCppPriFormatMacroParses 回归 D2：`printf("%" PRId64, x)` 中的
// PRI* 格式化串拼接宏置空后仍为合法字符串字面量，语法可解析、不产生 ERROR。
func TestCollectorCppPriFormatMacroParses(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_pri.cpp": "void h(long v) { printf(\"%\" PRId64, v); }\n",
	}, "case_pri.cpp")

	assertNoParseError(t, sf)
	if firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.Function && def.Element.Name == "h"
	}) == nil {
		t.Errorf("function h not collected after PRId64 blanking")
	}
}

// TestCollectorCppBeginEndDeclsParses 回归 D3：`__BEGIN_DECLS ... __END_DECLS`
// 包裹的声明成对置空后按普通声明解析，语法可解析、不产生 ERROR。
func TestCollectorCppBeginEndDeclsParses(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_decls.cpp": "__BEGIN_DECLS\nvoid g(void);\n__END_DECLS\n",
	}, "case_decls.cpp")

	assertNoParseError(t, sf)
	if firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.FunctionDecl && def.Element.Name == "g"
	}) == nil {
		t.Errorf("FUNCTION_DECL g not collected after __BEGIN_DECLS/__END_DECLS blanking")
	}
}
