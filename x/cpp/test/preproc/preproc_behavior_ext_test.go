package preproc_test

// 本文件为 C++ 预处理归一化 5 处行为扩展的回归单元测试（实现已提交，
// 仅覆盖测试与 testdata）。每处扩展独立一个用例，全部基于 testsupport.ReadBytes
// 读取 testdata/preproc/{case}/input.cpp，并断言等长不变式成立。
//
//	1. declLikeBody 增加 static_assert/_Static_assert 与 ` operator ` 判定
//	2. 展开体为字符串字面量 / union 等类型关键字的对象宏等长改写
//	3. 表达式上下文中的转换运算符调用 `!operator bool()` 置空
//	4. 小写类型产出宏（展开体含 typename）在返回类型位置置空实参
//	5. 上述改写均保持等长（含换行数不变）

import (
	"bytes"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// assertSameShape 校验归一化结果与原始源码等长且换行数一致。
func assertSameShape(t *testing.T, src, out []byte) {
	t.Helper()
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Count(out, []byte("\n")) != bytes.Count(src, []byte("\n")) {
		t.Fatalf("newline count changed:\n%s", out)
	}
}

// TestTemplateCompileAssertBlankedInClassBody 覆盖行为扩展 1a：类体内的
// `template_compile_assert(cond, name);`（宏展开为 static_assert）因展开体前导
// 为 static_assert 被判为声明式，整段宏调用被等长置空，不再产生语法错误。
// 宏定义行保留，故 usage 出现次数由 2 降为 1。
func TestTemplateCompileAssertBlankedInClassBody(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"template_compile_assert": {
			Name: "template_compile_assert",
			Kind: preproc.MacroFunction,
			Body: "static_assert(c, #n)",
		},
	}
	src := testsupport.ReadBytes(t, "preproc/template_compile_assert_class_body/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	assertSameShape(t, src, out)
	if got := bytes.Count(out, []byte("template_compile_assert")); got != 1 {
		t.Errorf("usage of template_compile_assert should be blanked (only #define left): count=%d\n%s", got, out)
	}
	// 类体与成员声明保留。
	for _, want := range []string{"class Widget {", "int value;", "};"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestObjectMacroStringLiteralRewritten 覆盖行为扩展 2：展开体恰为字符串字面量的
// 对象宏在拼接位置被等长改写为同宽度字符串字面量，OS_STRING 不再出现于 usage，
// 前后拼接片段保留。
func TestObjectMacroStringLiteralRewritten(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"OS_STRING": {
			Name:  "OS_STRING",
			Kind:  preproc.MacroObject,
			Body:  `"Linux"`,
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/object_macro_string_literal_rewrite/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	assertSameShape(t, src, out)
	// 定义行保留，usage 被改写，故出现次数为 1。
	if got := bytes.Count(out, []byte("OS_STRING")); got != 1 {
		t.Errorf("OS_STRING usage should be rewritten (only #define left): count=%d\n%s", got, out)
	}
	for _, want := range []string{`"prefix "`, `" suffix"`} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("concatenation fragment %q lost: %q", want, out)
		}
	}
}

// TestObjectMacroTypeKeywordRewritten 覆盖行为扩展 2：展开体恰为 union/struct/
// class/enum 的对象宏被等长写回关键字，`PROPERTIES { int x; };` 恢复为匿名
// union 声明，且不再被独立行规则整行置空。
func TestObjectMacroTypeKeywordRewritten(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"PROPERTIES": {
			Name:  "PROPERTIES",
			Kind:  preproc.MacroObject,
			Body:  "union",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/object_macro_type_keyword_rewrite/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	assertSameShape(t, src, out)
	// usage 处被写回关键字，定义行保留，故 PROPERTIES 仅剩 1 次。
	if got := bytes.Count(out, []byte("PROPERTIES")); got != 1 {
		t.Errorf("PROPERTIES usage should be rewritten to `union` (only #define left): count=%d\n%s", got, out)
	}
	if !bytes.Contains(out, []byte("union")) {
		t.Errorf("`union` keyword should be written back: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int x; };")) {
		t.Errorf("anonymous union body must remain: %q", out)
	}
}

// TestDeclLikeOperatorMacroBlanked 覆盖行为扩展 1d：展开体含 ` operator ` 的
// 运算符定义宏（BCHAIN_OPERATOR）被判为声明式，类体内整行宏调用被等长置空。
func TestDeclLikeOperatorMacroBlanked(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"BCHAIN_OPERATOR": {
			Name: "BCHAIN_OPERATOR",
			Kind: preproc.MacroFunction,
			Body: "_bchain<T> operator op (T) const { return *this; }",
		},
	}
	src := testsupport.ReadBytes(t, "preproc/decl_like_operator_macro/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	assertSameShape(t, src, out)
	if got := bytes.Count(out, []byte("BCHAIN_OPERATOR")); got != 1 {
		t.Errorf("BCHAIN_OPERATOR usage should be blanked (only #define left): count=%d\n%s", got, out)
	}
	for _, want := range []string{"class B {", "int v;", "};"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestConversionOperatorCallBlanked 覆盖行为扩展 3：表达式中的转换运算符调用
// `!operator bool()` 的 operator 被等长置空；声明 `operator bool() const` 保留。
// 因此输出中仅剩声明处的 1 次 operator。
func TestConversionOperatorCallBlanked(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/conversion_operator_call_blanked/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	assertSameShape(t, src, out)
	if got := bytes.Count(out, []byte("operator")); got != 1 {
		t.Errorf("only the declaration `operator` should remain: count=%d\n%s", got, out)
	}
	// 声明保留。
	if !bytes.Contains(out, []byte("operator bool() const;")) {
		t.Errorf("declaration `operator bool() const` must remain: %q", out)
	}
	// 表达式中的 operator 被置空（`!` 之后为空白再 bool()），调用保留。
	if bytes.Contains(out, []byte("!operator")) {
		t.Errorf("`!operator bool()` operator should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("bool();")) {
		t.Errorf("conversion call target should remain: %q", out)
	}
}

// TestLowercaseTypeMacroReturnTypeBlankedArgs 覆盖行为扩展 4：展开体含 typename
// 的小写类型产出宏在返回类型位置置空实参，宏名与后续声明符保留。
func TestLowercaseTypeMacroReturnTypeBlankedArgs(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"map_type": {
			Name: "map_type",
			Kind: preproc.MacroFunction,
			Body: "typename map_type_(m, t)",
		},
	}
	src := testsupport.ReadBytes(t, "preproc/lowercase_type_macro_return_type/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	assertSameShape(t, src, out)
	if bytes.Contains(out, []byte("ToFloatMapper")) {
		t.Errorf("macro args should be blanked: %q", out)
	}
	for _, want := range []string{"static", "map_type", "result(B b)"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q must remain: %q", want, out)
		}
	}
}
