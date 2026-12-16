package collector_test

import (
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
)

// TestCollectorCppMutableSizeAssignmentNotPseudoFunction 回归：函数体内
// `mutable_size() = 0;` 被 tree-sitter 误解析为「无体、无类型 + pure_virtual_clause」
// 的 function_definition 时，collector 必须整节点跳过，不得产出
// `clear()::mutable_size()` 这类伪 FUNCTION/METHOD；外层 clear 仍正常收集。
func TestCollectorCppMutableSizeAssignmentNotPseudoFunction(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_mutable.cpp": "struct Container {\n" +
			"  void clear() {\n" +
			"    mutable_size() = 0;\n" +
			"  }\n" +
			"};\n",
	}, "case_mutable.cpp")

	assertNoParseError(t, sf)

	// 外层方法 clear 必须仍被收集。
	if !hasMemberNamed(fc, "Container", "clear") {
		t.Errorf("method Container::clear missing")
	}
	// 不得出现任何以 mutable_size 命名的伪函数元素。
	for _, def := range fc.Definitions() {
		el := def.Element
		if el == nil {
			continue
		}
		if strings.Contains(el.Name, "mutable_size") {
			t.Errorf("spurious function element for `mutable_size() = 0;`: QN=%q kind=%v",
				el.QualifiedName, el.Kind)
		}
	}
}

// TestCollectorCppParenthesizedNameMethod 回归：成员函数名被括号包裹
// （`result_type (min)() const`，规避 Windows min/max 宏）时，collector 收集到
// 的方法名为 min/max，返回类型为 result_type，而非 `result_type$2()` 之类伪方法。
func TestCollectorCppParenthesizedNameMethod(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_paren_name.cpp": "struct Range {\n" +
			"  result_type (min)() const;\n" +
			"  result_type (max)() const;\n" +
			"};\n",
	}, "case_paren_name.cpp")

	assertNoParseError(t, sf)

	for _, want := range []string{"min", "max"} {
		el := firstElement(fc, func(def *core.DefinitionEntry) bool {
			k := def.Element.Kind
			return (k == model.Method || k == model.MethodDecl) && def.Element.Name == want
		})
		if el == nil {
			t.Errorf("method %q not collected (parentheses not stripped?)", want)
			continue
		}
		if got := el.GetMores()[constants.FunctionReturnType]; got != "result_type" {
			t.Errorf("method %q return_type = %v, want result_type", want, got)
		}
	}

	// 不得出现以 result_type 开头并带括号的伪方法，方法名也不应包含括号。
	for _, def := range fc.Definitions() {
		el := def.Element
		if el == nil {
			continue
		}
		if strings.Contains(el.Name, "(") {
			t.Errorf("element name contains parenthesis (pseudo method): QN=%q", el.QualifiedName)
		}
		if strings.HasPrefix(el.Name, "result_type$") {
			t.Errorf("spurious pseudo method: QN=%q", el.QualifiedName)
		}
	}
}
