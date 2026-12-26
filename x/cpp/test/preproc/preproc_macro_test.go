package preproc_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treeSitterCpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
)

// TestTypeMacroBeforeFinalKeyword 回归：类型注解宏位于 class 关键字与类型名之间，
// 且类名后跟 final 上下文关键字时（`class API_AUI_CORE AByteBuffer final {`），
// 宏名仍被等长置空，class 关键字、类名与 final 均保留。
func TestTypeMacroBeforeFinalKeyword(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/type_macro_before_final_keyword/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("API_AUI_CORE")) {
		t.Errorf("type annotation macro should be blanked: %q", out)
	}
	for _, want := range []string{"class", "AByteBuffer final {", "};"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost after blanking macro: %q", want, out)
		}
	}
}

// TestAttributeObjectMultiToken 回归：对象式宏展开体由多个属性 token/属性宏
// 组合而成（`#define GLM_FUNC_QUALIFIER GLM_CUDA_FUNC_DEF GLM_INLINE`），
// 使用处整个宏名被等长置空，后续返回类型与声明符保留，宏定义行不受影响。
func TestAttributeObjectMultiToken(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"GLM_FUNC_QUALIFIER": {
			Name:  "GLM_FUNC_QUALIFIER",
			Kind:  preproc.MacroObject,
			Body:  "GLM_CUDA_FUNC_DEF GLM_INLINE",
			Shape: preproc.ShapeOther,
		},
		"GLM_CUDA_FUNC_DEF": {
			Name:  "GLM_CUDA_FUNC_DEF",
			Kind:  preproc.MacroObject,
			Body:  "",
			Shape: preproc.ShapeEmpty,
		},
		"GLM_INLINE": {
			Name:  "GLM_INLINE",
			Kind:  preproc.MacroObject,
			Body:  "inline",
			Shape: preproc.ShapeAttribute,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/attribute_object_multi_token/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 使用处的宏名（紧邻返回类型 T）被置空。
	if bytes.Contains(out, []byte("GLM_FUNC_QUALIFIER T")) {
		t.Errorf("multi-token attribute macro usage should be blanked: %q", out)
	}
	// 返回类型与声明符保留。
	if !bytes.Contains(out, []byte("T f(int x);")) {
		t.Errorf("return type and declarator must remain: %q", out)
	}
	// 宏定义行本身必须原样保留。
	if !bytes.Contains(out, []byte("#define GLM_FUNC_QUALIFIER GLM_CUDA_FUNC_DEF GLM_INLINE")) {
		t.Errorf("macro definition line must be preserved: %q", out)
	}
}

// TestAccessSpecifierMacroRewrite 回归：访问说明符宏（`#define signals public`）
// 在 `signals:` 处被等长改写为 `public:`（长度不变），宏定义行保留。
func TestAccessSpecifierMacroRewrite(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"signals": {
			Name:  "signals",
			Kind:  preproc.MacroObject,
			Body:  "public",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/access_specifier_macro_rewrite/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) < 2 {
		t.Fatalf("unexpected output shape: %q", out)
	}
	if lines[0] != "#define signals public" {
		t.Errorf("macro definition line altered: %q", lines[0])
	}
	// 归一化去掉空白后使用行应为 `public:`（原 `signals:` 被等长改写）。
	if got := strings.ReplaceAll(strings.TrimSpace(lines[1]), " ", ""); got != "public:" {
		t.Errorf("`signals:` should be rewritten to `public:`, got %q (out: %q)", got, out)
	}
}

// TestBlankEmitMacros 回归：Qt 风格的 `emit` / `Q_EMIT` 标记被置空，
// 其后的成员调用/函数调用表达式保留。
func TestBlankEmitMacros(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/blank_emit_macros/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	for _, bad := range []string{"emit", "Q_EMIT"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("%q marker should be blanked: %q", bad, out)
		}
	}
	for _, want := range []string{"this->changed();", "valueChanged(1);"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("call expression %q must remain: %q", want, out)
		}
	}
}

// TestVisibilityExportConventionMacros 回归：可见性/导出/调用约定宏出现在任意
// 位置时均被等长置空，周围的声明（extern/friend/类型/函数名）完整保留。
func TestVisibilityExportConventionMacros(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		absent  []string
		present []string
	}{
		{
			name:    "extern-visibility",
			src:     "extern API_AUI_CORE AString name;\n",
			absent:  []string{"API_AUI_CORE"},
			present: []string{"extern", "AString name;"},
		},
		{
			name:    "friend-visibility",
			src:     "friend API_AUI_CORE void f();\n",
			absent:  []string{"API_AUI_CORE"},
			present: []string{"friend", "void f();"},
		},
		{
			name:    "export-after-type",
			src:     "extern int ZEXPORT f();\n",
			absent:  []string{"ZEXPORT"},
			present: []string{"extern int", "f();"},
		},
		{
			name:    "jni-calling-convention",
			src:     "JNIEXPORT void JNICALL Java_x();\n",
			absent:  []string{"JNIEXPORT", "JNICALL"},
			present: []string{"void", "Java_x();"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := preproc.NormalizeMacrosWith([]byte(c.src), nil, nil)
			if len(out) != len(c.src) {
				t.Fatalf("length changed: %d -> %d", len(c.src), len(out))
			}
			for _, bad := range c.absent {
				if bytes.Contains(out, []byte(bad)) {
					t.Errorf("macro %q should be blanked: %q", bad, out)
				}
			}
			for _, want := range c.present {
				if !bytes.Contains(out, []byte(want)) {
					t.Errorf("fragment %q lost: %q", want, out)
				}
			}
		})
	}
}

// TestLineStartBareOperatorCall 回归：语句首的裸 operator 调用
// （`operator=(rhs);`）被等长改写为 `*this   =(...)`（成员 operator= 作用于
// *this，语义等价），恢复为合法表达式。
func TestLineStartBareOperatorCall(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/line_start_bare_operator_call/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("operator=")) {
		t.Errorf("bare operator= should be rewritten: %q", out)
	}
	if !bytes.Contains(out, []byte("*this   =(rhs);")) {
		t.Errorf("expected `*this   =(rhs);`, got %q", out)
	}
}

// TestTypenameExpressionBlanked 回归：表达式中的 `typename X::Y(...)`
// 的 `typename` 关键字被等长置空，限定名调用保留。
func TestTypenameExpressionBlanked(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/typename_expression_blanked/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("typename")) {
		t.Errorf("`typename` in expression should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("Parent::value_type(x);")) {
		t.Errorf("qualified-name call must remain: %q", out)
	}
}

// TestDeferMacroBlockPreserved 回归：defer 宏（展开体以 `= [&]` 结尾）后接块时，
// 使用处宏名被等长置空，块成为普通复合语句并完整保留；宏定义行不受影响。
func TestDeferMacroBlockPreserved(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"AUI_DEFER": {
			Name:  "AUI_DEFER",
			Kind:  preproc.MacroObject,
			Body:  "ARaiiHelper AUI_PP_CAT(x, __LINE__) = [&]",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/defer_macro_block_preserved/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 使用处（`AUI_DEFER {`）被置空，宏定义行（宏名后不是 `{`）保留。
	if bytes.Contains(out, []byte("AUI_DEFER {")) {
		t.Errorf("defer macro usage before block should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("#define AUI_DEFER")) {
		t.Errorf("defer macro definition line must be preserved: %q", out)
	}
	for _, want := range []string{"void f() {", "g();", "};"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("block fragment %q lost: %q", want, out)
		}
	}
}

// TestConceptConstrainedTemplateParams 回归：C++20 概念约束模板形参
// （`convertible Return = void, convertible... Args`）中的概念名被等长改写
// （不越过形参名），形参名/默认值/包展开/函数声明保留，输出长度不变。
func TestConceptConstrainedTemplateParams(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/concept_constrained_template_params/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("convertible")) {
		t.Errorf("concept name should be rewritten away: %q", out)
	}
	for _, want := range []string{"Return = void", "Args", "void f(Return, Args...);"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost after concept rewrite: %q", want, out)
		}
	}
}

// TestShortTemplateParamNameNotOverwritten 回归：非类型形参 `template<usize M>`
// 的首个小写标识符（类型名/概念名）被等长改写，但改写范围不得越过形参名 `M`
// 与收尾 `>`：输出仍应保留 `M>`，且整体长度不变。
func TestShortTemplateParamNameNotOverwritten(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/short_template_param_name/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("usize")) {
		t.Errorf("non-type template type name `usize` should be rewritten away: %q", out)
	}
	// 置空不得覆盖形参名与收尾的 `>`。
	if !bytes.Contains(out, []byte("M>")) {
		t.Errorf("parameter name and closing `>` must remain: %q", out)
	}
	if !bytes.Contains(out, []byte("template <")) {
		t.Errorf("template header must remain intact: %q", out)
	}
	if !bytes.Contains(out, []byte("void g(M);")) {
		t.Errorf("function declaration must remain: %q", out)
	}
}

// TestConstevalIfNormalization 回归：`if consteval {` 改写为 `if (1)      {`，
// `if ! consteval {`（`!` 与关键字间可含空白）改写为 `if (!(1))    {`（条件必须
// 带括号），两处均等长；注释、字符串字面量与块注释中的 `if consteval` 不受影响。
func TestConstevalIfNormalization(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/consteval_if/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("if (1)")) {
		t.Errorf("`if consteval` should become `if (1)`: %q", out)
	}
	if !bytes.Contains(out, []byte("if (!(1))")) {
		t.Errorf("`if ! consteval` should become `if (!(1))`: %q", out)
	}
	// 注释/字符串中的关键字必须原样保留（不得被误改写）。
	for _, want := range []string{
		"// if consteval in line comment must stay",
		`"if consteval"`,
		"* if consteval in block comment",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("skip-region %q must be preserved: %q", want, out)
		}
	}
}

// TestIfMacroKeywordNormalization 回归：`if <MACRO> (cond)`（宏展开为 constexpr）
// 需等长置空宏名得到 `if (cond)`，否则 tree-sitter 级联 ERROR 吞掉外层作用域。
// `if constexpr`、注释、字符串与预处理指令行中的形态不受影响。
func TestIfMacroKeywordNormalization(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/if_macro_keyword/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 代码中的 `if <MACRO> (` 应被置空；仅注释与字符串两处形态保留
	// （宏名后紧跟 `(`），其余两处已被置空。
	if n := bytes.Count(out, []byte("SC_LANGUAGE_IF_CONSTEXPR (")); n != 2 {
		t.Errorf("expected only 2 preserved `MACRO (` forms (comment+string), got %d: %q", n, out)
	}
	// 真实关键字 `if constexpr` 必须原样保留。
	if !bytes.Contains(out, []byte("if constexpr (")) {
		t.Errorf("`if constexpr` must be preserved: %q", out)
	}
	// 注释/字符串/预处理指令中的形态必须原样保留。
	for _, want := range []string{
		"// if SC_LANGUAGE_IF_CONSTEXPR (keep comment)",
		`"if SC_LANGUAGE_IF_CONSTEXPR (keep string)"`,
		"#if defined(SC_LANGUAGE_IF_CONSTEXPR)",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("skip-region %q must be preserved: %q", want, out)
		}
	}
}

// TestIfMacroKeywordExternalMacro 回归：宏定义在其它头文件且展开为空时，
// `if <MACRO> (cond)` 只能置空宏名、保留条件。若属性宏规则把实参一并置空，
// 会留下无条件的裸 `if` 与块，级联 ERROR 吞掉类外定义的整个类型与成员。
func TestIfMacroKeywordExternalMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/if_macro_keyword/external_scope.cpp")
	macros := map[string]preproc.MacroInfo{
		"SC_LANGUAGE_IF_CONSTEXPR": {Name: "SC_LANGUAGE_IF_CONSTEXPR", Kind: preproc.MacroObject},
	}
	out := preproc.NormalizeMacrosWith(src, macros, macros)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("SC_LANGUAGE_IF_CONSTEXPR (")) {
		t.Errorf("`if <MACRO> (` should blank the macro name: %q", out)
	}
	// 条件表达式必须保留，否则 `if` 后无条件导致整段语法塌陷。
	if !bytes.Contains(out, []byte("(x > 0)")) {
		t.Errorf("if condition `(x > 0)` must be preserved: %q", out)
	}
}

// TestEmitBlankOnlyBeforeIdentifier 回归：Qt 的 `emit`/`Q_EMIT` 仅在后跟标识符
// （调用前缀）时置空；变量名（`const auto emit = ...`）、同名函数（`void emit(...)`）
// 与成员名（`obj.emit()`）必须保留。
func TestEmitBlankOnlyBeforeIdentifier(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/emit_identifier_only/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 调用前缀形态：宏名被置空，信号名/调用保留。
	if bytes.Contains(out, []byte("emit changed")) {
		t.Errorf("`emit` before identifier should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("changed();")) {
		t.Errorf("signal call `changed();` must remain: %q", out)
	}
	if bytes.Contains(out, []byte("Q_EMIT")) {
		t.Errorf("`Q_EMIT` before identifier should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("ready();")) {
		t.Errorf("signal call `ready();` must remain: %q", out)
	}
	// 非调用前缀形态：变量名、同名函数、成员名保留。
	if !bytes.Contains(out, []byte("const auto emit =")) {
		t.Errorf("variable named `emit` must be preserved: %q", out)
	}
	if !bytes.Contains(out, []byte("void emit(int x);")) {
		t.Errorf("function named `emit` must be preserved: %q", out)
	}
	if !bytes.Contains(out, []byte("obj.emit();")) {
		t.Errorf("member `emit` must be preserved: %q", out)
	}
}

// TestPragmaAndAttributeObjectMacros 回归：展开体为 `_Pragma` 类宏调用
// （`#define PRAGMA_MACRO PRAGMA_IMPL(GCC ...)`，其中 PRAGMA_IMPL 展开为
// `_Pragma(#x)`）以及展开体以 `[[...]]` 开头的属性（`INLINE_G`），均判为
// 纯属性对象宏，使用处的宏名被等长置空，后续声明保留。
func TestPragmaAndAttributeObjectMacros(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"PRAGMA_MACRO": {
			Name:  "PRAGMA_MACRO",
			Kind:  preproc.MacroObject,
			Body:  "PRAGMA_IMPL(GCC ...)",
			Shape: preproc.ShapeOther,
		},
		"PRAGMA_IMPL": {
			Name:  "PRAGMA_IMPL",
			Kind:  preproc.MacroFunction,
			Body:  "_Pragma(#x)",
			Shape: preproc.ShapeOther,
		},
		"INLINE_G": {
			Name:  "INLINE_G",
			Kind:  preproc.MacroObject,
			Body:  "[[gnu::always_inline]] static inline",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/pragma_and_attribute_object_macros/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("void f();")) {
		t.Errorf("declaration `void f();` must remain: %q", out)
	}
	// 仅断言使用行：宏定义行本身保留这些名字，不能全文件判定。
	usage := ""
	for _, ln := range strings.Split(string(out), "\n") {
		if strings.Contains(ln, "void f();") {
			usage = ln
			break
		}
	}
	if usage == "" {
		t.Fatalf("usage line not found in output: %q", out)
	}
	for _, bad := range []string{"PRAGMA_MACRO", "INLINE_G"} {
		if strings.Contains(usage, bad) {
			t.Errorf("attribute object macro %q should be blanked on usage line %q", bad, usage)
		}
	}
}

// TestAttributeObjectClassification 回归：attributeObject 的纯属性判定分支——
// 仅 `[[...]]` 属性块（剥空后为空）、剥属性块后的单标识符别名递归，以及多 token
// 组合（属性词 + `__attribute__((...))`）均判为纯属性；互相引用的别名链因环
// 守卫不判为属性（保留），避免无限递归。
func TestAttributeObjectClassification(t *testing.T) {
	cases := []struct {
		name     string
		macros   map[string]preproc.MacroInfo
		src      string
		blanked  string // 使用行应被置空的宏名（空则不断言置空）
		retained string // 使用行应保留的片段
	}{
		{
			name: "attr-block-only",
			macros: map[string]preproc.MacroInfo{
				"PURE_ATTR": {Name: "PURE_ATTR", Kind: preproc.MacroObject, Body: "[[nodiscard]]", Shape: preproc.ShapeOther},
			},
			src:      "PURE_ATTR int x;\n",
			blanked:  "PURE_ATTR",
			retained: "int x;",
		},
		{
			name: "alias-recursion-after-strip",
			macros: map[string]preproc.MacroInfo{
				"PURE_ATTR":  {Name: "PURE_ATTR", Kind: preproc.MacroObject, Body: "[[nodiscard]]", Shape: preproc.ShapeOther},
				"ALIAS_ATTR": {Name: "ALIAS_ATTR", Kind: preproc.MacroObject, Body: "[[nodiscard]] PURE_ATTR", Shape: preproc.ShapeOther},
			},
			src:      "ALIAS_ATTR int x;\n",
			blanked:  "ALIAS_ATTR",
			retained: "int x;",
		},
		{
			name: "multi-token-with-gcc-attribute",
			macros: map[string]preproc.MacroInfo{
				"MULTI_ATTR": {Name: "MULTI_ATTR", Kind: preproc.MacroObject, Body: "inline __attribute__((always_inline))", Shape: preproc.ShapeOther},
			},
			src:      "MULTI_ATTR void f();\n",
			blanked:  "MULTI_ATTR",
			retained: "void f();",
		},
		{
			name: "alias-cycle-not-attribute",
			macros: map[string]preproc.MacroInfo{
				"CYCLE_A": {Name: "CYCLE_A", Kind: preproc.MacroObject, Body: "CYCLE_B", Shape: preproc.ShapeOther},
				"CYCLE_B": {Name: "CYCLE_B", Kind: preproc.MacroObject, Body: "CYCLE_A", Shape: preproc.ShapeOther},
			},
			src:      "CYCLE_A int y;\n",
			retained: "CYCLE_A int y;",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := []byte(c.src)
			out := preproc.NormalizeMacrosWith(src, c.macros, nil)
			if len(out) != len(src) {
				t.Fatalf("length changed: %d -> %d", len(src), len(out))
			}
			if c.blanked != "" && bytes.Contains(out, []byte(c.blanked)) {
				t.Errorf("attribute object macro %q should be blanked: %q", c.blanked, out)
			}
			if !bytes.Contains(out, []byte(c.retained)) {
				t.Errorf("fragment %q must remain: %q", c.retained, out)
			}
		})
	}
}

// TestUnknownStatementMacroMemberChain 回归：本文件不可见的全大写语句宏后跟
// 「标识符 + 成员链」（`ASSERT_OK mDirectSound->play();`），宏名被等长置空，
// 成员链表达式保留。
func TestUnknownStatementMacroMemberChain(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/unknown_statement_macro_member_chain/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("ASSERT_OK")) {
		t.Errorf("unknown statement macro should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("mDirectSound->play();")) {
		t.Errorf("member chain must remain: %q", out)
	}
}

// TestObjectMacroBeforeOperatorKeepsRealTypeMacro 回归：项目级宏并集里可能存在
// 真实类型/值宏（如 sqlite3.c 的 `#define float sqlite_int64`），它不是属性宏，
// 不能作为「operator 之前的对象式宏」被无条件置空，否则 `float operator()(...)`
// 的返回类型被抹掉。属性宏（空展开/属性词）仍应等长置空。
func TestObjectMacroBeforeOperatorKeepsRealTypeMacro(t *testing.T) {
	t.Run("keeps-known-type-macro", func(t *testing.T) {
		macros := map[string]preproc.MacroInfo{
			"float": {Kind: preproc.MacroObject, Body: "sqlite_int64"},
		}
		src := testsupport.ReadBytes(t, "preproc/object_macro_before_operator_keeps_real_type_macro/keeps_known_type_macro/input.cpp")
		out := preproc.NormalizeMacrosWith(src, macros, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 已知且非属性的真实类型宏 `float` 位于 operator 之前时必须保留。
		if !bytes.Contains(out, []byte("float operator()")) {
			t.Errorf("known type macro `float` before operator must be preserved: %q", out)
		}
	})

	t.Run("blanks-attribute-macro", func(t *testing.T) {
		macros := map[string]preproc.MacroInfo{
			"PUGIXML_FUNCTION": {Kind: preproc.MacroObject, Body: "", Shape: preproc.ShapeEmpty},
		}
		src := testsupport.ReadBytes(t, "preproc/object_macro_before_operator_keeps_real_type_macro/blanks_attribute_macro/input.cpp")
		out := preproc.NormalizeMacrosWith(src, macros, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 属性宏（空展开）位于 operator 之前时仍被等长置空。
		if bytes.Contains(out, []byte("PUGIXML_FUNCTION")) {
			t.Errorf("attribute macro before operator should be blanked: %q", out)
		}
		if !bytes.Contains(out, []byte("operator&&")) {
			t.Errorf("operator token must remain: %q", out)
		}
	})
}

// TestLeadingObjectMacroKeepsQualifiedDeclarator 回归：未知全大写宏后直接是
// `Class::method(`（限定声明符、无额外类型 token）时，更可能是「未知返回类型 +
// 类外定义」（`ULONG_PTR WinIoCompletionPort::nextKey()`），不应把宏当属性宏置空，
// 否则返回类型丢失、定义被误判为构造器。相反，「宏 + 类型 + 限定声明符」仍置空。
func TestLeadingObjectMacroKeepsQualifiedDeclarator(t *testing.T) {
	t.Run("keeps-return-type-before-qualified-declarator", func(t *testing.T) {
		src := testsupport.ReadBytes(t, "preproc/leading_object_macro_keeps_qualified_declarator/keeps_return_type_before_qualified_declarator/input.cpp")
		out := preproc.NormalizeMacrosWith(src, nil, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 未知返回类型宏后直接是 `W::nextKey(`：保留宏，返回类型不丢。
		if !bytes.Contains(out, []byte("ULONG_PTR W::nextKey()")) {
			t.Errorf("return-type macro before qualified declarator must be preserved: %q", out)
		}
	})

	t.Run("blanks-macro-before-type-and-qualified-declarator", func(t *testing.T) {
		src := testsupport.ReadBytes(t, "preproc/leading_object_macro_keeps_qualified_declarator/blanks_macro_before_type_and_qualified_declarator/input.cpp")
		out := preproc.NormalizeMacrosWith(src, nil, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 「宏 + 类型 + 限定声明符」：注解宏仍被等长置空。
		if bytes.Contains(out, []byte("PUGI__FN")) {
			t.Errorf("annotation macro before type + qualified declarator should be blanked: %q", out)
		}
		if !bytes.Contains(out, []byte("xml_attribute xml_node::append_attribute")) {
			t.Errorf("type and qualified declarator must remain: %q", out)
		}
	})
}

// TestEmptyFunctionMacroBeforeBlockIsDefinition 回归：空展开的函数式宏
// （`#define setBinaryMode(X,Y)`，常放在 `#else` 分支用于编译掉调用）在另一
// 条件分支里可能同名于真实函数定义。函数式宏调用后直接跟块 `{` 时，它是同名
// 函数定义而非属性宏调用，不能整段置空，否则函数名与参数丢失、只剩无名函数。
// 对照：属性函数宏后不跟块时仍整段置空。
func TestEmptyFunctionMacroBeforeBlockIsDefinition(t *testing.T) {
	t.Run("keeps-definition-before-block", func(t *testing.T) {
		macros := map[string]preproc.MacroInfo{
			"setBinaryMode": {Kind: preproc.MacroFunction, Body: "", Shape: preproc.ShapeEmpty},
		}
		src := testsupport.ReadBytes(t, "preproc/empty_function_macro_before_block_is_definition/keeps_definition_before_block/input.cpp")
		out := preproc.NormalizeMacrosWith(src, macros, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 函数式宏名后紧跟 `{`，是同名函数定义：宏名/参数必须保留。
		if !bytes.Contains(out, []byte("setBinaryMode(FILE *file, int isOutput)")) {
			t.Errorf("empty function macro before block must be treated as definition and preserved: %q", out)
		}
		// 块体与预处理指令保持完整。
		for _, want := range []string{"if( isOutput ) fflush(file);", "# define setBinaryMode(X,Y)"} {
			if !bytes.Contains(out, []byte(want)) {
				t.Errorf("fragment %q lost: %q", want, out)
			}
		}
	})

	t.Run("keeps-multiline-definition-before-block", func(t *testing.T) {
		macros := map[string]preproc.MacroInfo{
			"invalidateIncrblobCursors": {Kind: preproc.MacroFunction, Body: "", Shape: preproc.ShapeEmpty},
		}
		src := testsupport.ReadBytes(t, "preproc/empty_function_macro_before_block_is_definition/keeps_multiline_definition_before_block/input.cpp")
		out := preproc.NormalizeMacrosWith(src, macros, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 跨行函数式宏调用后紧跟 `{`，是同名函数定义：宏名与形参必须保留。
		if !bytes.Contains(out, []byte("invalidateIncrblobCursors(")) {
			t.Errorf("multiline empty function macro before block must be treated as definition and preserved: %q", out)
		}
		if !bytes.Contains(out, []byte("Btree *p")) {
			t.Errorf("parameter list must remain: %q", out)
		}
	})

	t.Run("blanks-attribute-call-without-block", func(t *testing.T) {
		macros := map[string]preproc.MacroInfo{
			"CASABLANCA_DEPRECATED": {Kind: preproc.MacroFunction, Body: "", Shape: preproc.ShapeEmpty},
		}
		src := testsupport.ReadBytes(t, "preproc/empty_function_macro_before_block_is_definition/blanks_attribute_call_without_block/input.cpp")
		out := preproc.NormalizeMacrosWith(src, macros, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 属性函数宏后不跟块：整个宏调用被置空。
		if bytes.Contains(out, []byte("CASABLANCA_DEPRECATED")) {
			t.Errorf("attribute function macro without block should be blanked: %q", out)
		}
		// 后续声明保留。
		if !bytes.Contains(out, []byte("void f();")) {
			t.Errorf("declaration after blanked macro must remain: %q", out)
		}
	})
}

// TestControlFlowBlockWrapperFunctionMacro 回归：函数式宏（带参）展开体以 `{`
// 开头（形如 BSLMA_TESTALLOCATOR_EXCEPTION_TEST_BEGIN(alloc) { ... }）时，
// 整段宏调用（宏名 + 括号实参）等长置空，仅保留用户块，使其成为普通复合语句。
func TestControlFlowBlockWrapperFunctionMacro(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"WRAP_EXCEPTION_BEGIN": {
			Name:  "WRAP_EXCEPTION_BEGIN",
			Kind:  preproc.MacroFunction,
			Body:  "{ for (;;) {",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/control_flow_block_wrapper_function_macro/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("WRAP_EXCEPTION_BEGIN")) {
		t.Errorf("block-wrapper function macro name should be blanked: %q", out)
	}
	if bytes.Contains(out, []byte("(x)")) {
		t.Errorf("macro argument list `(x)` should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int a = 1; }")) {
		t.Errorf("user block must remain after blanking macro call: %q", out)
	}
}

// TestControlFlowBlockWrapperGlobalObjectKindMismatch 回归：项目级宏并集中同名宏
// 为对象式（Kind=preproc.MacroObject）且展开体以 `{` 开头，但源码以带实参形态
// `MACRO(x) { ... }` 使用。控制流判定不校验宏种类，仍应整段置空，避免因
// Kind 不一致而漏判（宏名残留在块前导致块被解析成无返回类型伪函数）。
func TestControlFlowBlockWrapperGlobalObjectKindMismatch(t *testing.T) {
	global := map[string]preproc.MacroInfo{
		"WRAP_EXCEPTION_BEGIN": {
			Name:  "WRAP_EXCEPTION_BEGIN",
			Kind:  preproc.MacroObject,
			Body:  "{ int guard = 0; (void)guard;",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/control_flow_block_wrapper_global_object_kind_mismatch/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, global)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("WRAP_EXCEPTION_BEGIN")) {
		t.Errorf("object-kind block macro used with args should still be blanked: %q", out)
	}
	if bytes.Contains(out, []byte("(oa)")) {
		t.Errorf("macro argument list `(oa)` should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int a = 1; }")) {
		t.Errorf("user block must remain: %q", out)
	}
}

// TestControlFlowBlockWrapperObjectMacroNoArgs 回归：对象式宏（无参）展开体以
// `{` 开头，源码 `MACRO { ... }` 无实参。宏名置空、用户块保留为普通复合语句。
func TestControlFlowBlockWrapperObjectMacroNoArgs(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"WRAP_SCOPE_BEGIN": {
			Name:  "WRAP_SCOPE_BEGIN",
			Kind:  preproc.MacroObject,
			Body:  "{ int guard = 0; (void)guard;",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/control_flow_block_wrapper_object_macro_no_args/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("WRAP_SCOPE_BEGIN")) {
		t.Errorf("block-wrapper object macro name should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int a = 1; }")) {
		t.Errorf("user block must remain after blanking macro name: %q", out)
	}
}

// TestControlFlowBlockWrapperNonControlKept 对照：普通函数式宏（展开体是普通
// 表达式，不以 `{` 或控制流关键字开头）后接块时不得整段置空，避免过度归一化
// 误伤真实函数式宏调用。
func TestControlFlowBlockWrapperNonControlKept(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"PLAIN_CALL": {
			Name:  "PLAIN_CALL",
			Kind:  preproc.MacroFunction,
			Body:  "do_thing",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/control_flow_block_wrapper_non_control_kept/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("PLAIN_CALL(x)")) {
		t.Errorf("non-control function macro must not be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int a = 1; }")) {
		t.Errorf("block must remain: %q", out)
	}
}

// TestControlFlowBlockWrapperPreservesLengthAndNewlines 回归：块包装宏整段置空
// 为等长改写——整体长度不变，且换行位置逐一保持（函数式与对象式两种形态）。
func TestControlFlowBlockWrapperPreservesLengthAndNewlines(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"WRAP_BEGIN": {
			Name:  "WRAP_BEGIN",
			Kind:  preproc.MacroFunction,
			Body:  "{ for (;;) {",
			Shape: preproc.ShapeOther,
		},
		"WRAP_SCOPE": {
			Name:  "WRAP_SCOPE",
			Kind:  preproc.MacroObject,
			Body:  "{ int guard = 0; (void)guard;",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/control_flow_block_wrapper_preserves_length_and_newlines/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	for _, bad := range []string{"WRAP_BEGIN", "WRAP_SCOPE", "(a)"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("token %q should be blanked: %q", bad, out)
		}
	}
	for _, want := range []string{"int a = 1;", "int b = 2;"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("block content %q must remain: %q", want, out)
		}
	}
	if got, want := bytes.Count(out, []byte("\n")), bytes.Count(src, []byte("\n")); got != want {
		t.Fatalf("newline count changed: %d -> %d", want, got)
	}
	for i := 0; i < len(src); i++ {
		if (src[i] == '\n') != (out[i] == '\n') {
			t.Fatalf("newline position diverged at byte %d", i)
		}
	}
}

// TestBlankQualifiedFunctionMacroSkipsMixedCaseConstructor 回归 A：与构造器同名的
// 混合大小写守卫宏（`#define MutexLockGuard(x) error "..."`，通常定义在类之后，
// 经项目级宏并集在构造函数处可见）不得被 blankQualifiedFunctionMacro 当作返回
// 类型宏置空。`explicit MutexLockGuard(...)` 的构造器声明符必须原样保留。
func TestBlankQualifiedFunctionMacroSkipsMixedCaseConstructor(t *testing.T) {
	// 模拟跨文件宏并集：MutexLockGuard 作为函数式宏进入宏表。
	macros := map[string]preproc.MacroInfo{
		"MutexLockGuard": {
			Name:  "MutexLockGuard",
			Kind:  preproc.MacroFunction,
			Body:  `error "guard macro"`,
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/blank_qualified_function_macro_skips_mixed_case_constructor/input.cpp")

	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 构造器声明符（含类型名与形参）必须完整保留。
	if !bytes.Contains(out, []byte("explicit MutexLockGuard(MutexLock& mutex)")) {
		t.Errorf("constructor declarator was blanked: %q", out)
	}
	// 类声明本身也必须保留。
	if !bytes.Contains(out, []byte("class MutexLockGuard")) {
		t.Errorf("class declaration lost: %q", out)
	}
}

// TestBlankQualifiedFunctionMacroStillBlanksAllCaps 回归 B：全大写返回类型宏
// （GTEST_ADD_REF_ 等）保持原有行为——限定符后的宏名与实参仍被整段置空，
// 紧随其后的正常声明得以解析。
func TestBlankQualifiedFunctionMacroStillBlanksAllCaps(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"GTEST_ADD_REF_": {
			Name:  "GTEST_ADD_REF_",
			Kind:  preproc.MacroFunction,
			Body:  "int", // 非类型宏、非属性宏，走通用置空路径
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/blank_qualified_function_macro_still_blanks_all_caps/input.cpp")

	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 全大写宏名（含实参）应被置空。
	if bytes.Contains(out, []byte("GTEST_ADD_REF_")) {
		t.Errorf("all-caps qualified function macro should be blanked: %q", out)
	}
	// 限定符与后续函数声明必须保留。
	if !bytes.Contains(out, []byte("static ")) || !bytes.Contains(out, []byte("Field() { return 0; }")) {
		t.Errorf("qualifier and following declaration must remain: %q", out)
	}
}

// TestBlankDeclLikeTypeKeywordMacro 回归 C：展开体以内置类型关键字（bool）开头的
// 声明式宏（STRINGPIECE_BINARY_PREDICATE → `bool operator<(...)`），在独占一行
// 且带分号时应被置空，避免 `operator` 等 token 残留劈裂语法。
func TestBlankDeclLikeTypeKeywordMacro(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"STRINGPIECE_BINARY_PREDICATE": {
			Name:  "STRINGPIECE_BINARY_PREDICATE",
			Kind:  preproc.MacroFunction,
			Body:  "bool operator< (const StringPiece& lhs, const StringPiece& rhs) const { return false; }",
			Shape: preproc.ShapeOther,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/blank_decl_like_type_keyword_macro/input.cpp")

	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 宏名与实参整段置空。
	if bytes.Contains(out, []byte("STRINGPIECE_BINARY_PREDICATE")) {
		t.Errorf("decl-like type-keyword macro should be blanked: %q", out)
	}
	// operator 等展开体 token 不得泄漏进源码。
	if bytes.Contains(out, []byte("operator")) {
		t.Errorf("operator token must not leak: %q", out)
	}
	// 分号保留，语句退化为合法空语句。
	if !bytes.Contains(out, []byte(";")) {
		t.Errorf("semicolon must be preserved: %q", out)
	}
	// 花括号仍平衡。
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance: %q", out)
	}
}

// TestMacroIndexIncludeClosure 验证宏表按翻译单元（文件 + 传递 include）构建：
// a.cpp -> b.h -> a.h，a.cpp 应看到 a.h/b.h 的全部宏，a.h 看不到 b.h 的宏。
func TestMacroIndexIncludeClosure(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "macro_index_include_closure")
	aH := filepath.Join(dir, "a.h")
	bH := filepath.Join(dir, "b.h")
	aCpp := filepath.Join(dir, "a.cpp")

	idx := preproc.BuildMacroIndex(dir, []string{aH, bH, aCpp})

	got := idx.ForFile(aCpp)
	for _, name := range []string{"NS_BEGIN", "NS_END", "EXTRA"} {
		if _, ok := got[name]; !ok {
			t.Errorf("a.cpp should see macro %s (TU closure)", name)
		}
	}
	if info := got["NS_BEGIN"]; info.Shape != preproc.ShapeNamespaceOpen || info.BraceDelta != 1 {
		t.Errorf("NS_BEGIN shape=%v delta=%d, want NamespaceOpen/+1", info.Shape, info.BraceDelta)
	}
	if info := got["NS_END"]; info.Shape != preproc.ShapeBraceClose || info.BraceDelta != -1 {
		t.Errorf("NS_END shape=%v delta=%d, want BraceClose/-1", info.Shape, info.BraceDelta)
	}

	if _, ok := idx.ForFile(aH)["EXTRA"]; ok {
		t.Errorf("a.h must not see EXTRA defined in b.h (not included by a.h)")
	}
}

// TestMacroIndexIncFragment 验证 `.inc` 宏片段即使不在扫描文件集中，
// 也会被预扫并参与 include 闭包：a.h -> attrs.inc 的宏应可见。
func TestMacroIndexIncFragment(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "macro_index_inc_fragment")
	aH := filepath.Join(dir, "a.h")

	idx := preproc.BuildMacroIndex(dir, []string{aH})

	if _, ok := idx.ForFile(aH)["ATTR_EMPTY"]; !ok {
		t.Errorf("a.h should see ATTR_EMPTY defined in included .inc fragment")
	}
}

// TestMacroIndexGlobalIncludesUndef 全局并集取「曾定义」并集（忽略 #undef）：
// 成对 def/undef 的宏在文件末尾被撤销，按最终状态会漏掉中途使用点。
// 单文件 ForFile 表仍严格尊重 #undef。
func TestMacroIndexGlobalIncludesUndef(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "macro_index_global_includes_undef")
	aH := filepath.Join(dir, "a.h")
	idx := preproc.BuildMacroIndex(dir, []string{aH})

	if _, ok := idx.Global()["LATE"]; !ok {
		t.Errorf("global union should keep ever-defined macro LATE (ignore #undef)")
	}
	if _, ok := idx.ForFile(aH)["LATE"]; ok {
		t.Errorf("per-file table must respect #undef")
	}
}

// TestNormalizeMultilinePasteMacro 跨行的名字拼接宏调用也要置空包装宏与括号，
// 保留内层标识符；否则宏名会被解析成函数名、参数列表错位。
func TestNormalizeMultilinePasteMacro(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_multiline_paste_macro")
	h := filepath.Join(dir, "ml.h")
	cpp := filepath.Join(dir, "ml.cpp")
	idx := preproc.BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())
	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if bytes.Contains(out, []byte("PRIV")) {
		t.Errorf("multi-line paste macro wrapper should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("Foo")) {
		t.Errorf("paste macro inner identifier should be kept: %q", out)
	}
	if bytes.Count(out, []byte("(")) != bytes.Count(out, []byte(")")) {
		t.Errorf("paren imbalance: %q", out)
	}
}

// TestNormalizeWithMacroIndex 验证跨文件宏被识别并等长置空，且花括号保持平衡。
func TestNormalizeWithMacroIndex(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_with_macro_index")
	aH := filepath.Join(dir, "a.h")
	aCpp := filepath.Join(dir, "a.cpp")

	idx := preproc.BuildMacroIndex(dir, []string{aH, aCpp})
	src, err := os.ReadFile(aCpp)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(aCpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("NS_BEGIN")) || bytes.Contains(out, []byte("NS_END")) {
		t.Errorf("namespace macros should be blanked: %q", out)
	}
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance after normalization: %q", out)
	}
}

// TestNormalizeAttributeObjectMacro 验证「空/纯属性」对象式宏在任意位置置空：
// 行首构造器、表达式语句、声明符尾部。展开后不产生语法，置空不改变语义。
func TestNormalizeAttributeObjectMacro(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_attribute_object_macro")
	h := filepath.Join(dir, "attr.h")
	cpp := filepath.Join(dir, "attr.cpp")
	idx := preproc.BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 代码中的 API/ATTR 置空，但 #define 续行内的 API 必须保留（不得破坏宏体）。
	if bytes.Contains(out, []byte("  API C()")) || bytes.Contains(out, []byte("next_ ATTR")) || bytes.Contains(out, []byte("ATTR_CALL")) {
		t.Errorf("attribute object macros in code should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("API int wrapped")) {
		t.Errorf("macro-definition continuation must not be touched: %q", out)
	}
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance: %q", out)
	}
}

// TestNormalizeDeclLikeFunctionMacro 验证「声明式」函数宏的独立调用（带分号）被置空，
// 而「语句式」函数宏（如断言）保留，以维持调用关系。
func TestNormalizeDeclLikeFunctionMacro(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_decl_like_function_macro")
	h := filepath.Join(dir, "decl.h")
	cpp := filepath.Join(dir, "decl.cpp")
	idx := preproc.BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if bytes.Contains(out, []byte("DECLARE_PTR")) || bytes.Contains(out, []byte("DECLARE_CONST")) || bytes.Contains(out, []byte("DISABLE_COPY_AND_ASSIGN")) {
		t.Errorf("declaration macros (incl. multi-line) should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("ASSERT_EQ")) {
		t.Errorf("statement macro must be preserved: %q", out)
	}
}

// TestNormalizeControlFlowMacro 验证控制流宏（后接块）置空、返回类型宏保留宏名。
func TestNormalizeControlFlowMacro(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_control_flow_macro")
	h := filepath.Join(dir, "cf.h")
	cpp := filepath.Join(dir, "cf.cpp")
	idx := preproc.BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if bytes.Contains(out, []byte("CF {")) {
		t.Errorf("control-flow macro should be blanked: %q", out)
	}
	// 返回类型宏（含嵌套宏调用）保留宏名，仅置空实参。
	if !bytes.Contains(out, []byte("RET_TYPE")) || !bytes.Contains(out, []byte("WRAP")) {
		t.Errorf("return-type macro name should be kept: %q", out)
	}
	if bytes.Contains(out, []byte("(X)")) || bytes.Contains(out, []byte("(Y)")) {
		t.Errorf("return-type macro args should be blanked: %q", out)
	}
}

// TestNormalizePasteAndDefaultMacro 验证名字拼接宏保留内层标识符、默认实参宏置空。
func TestNormalizePasteAndDefaultMacro(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_paste_and_default_macro")
	h := filepath.Join(dir, "pd.h")
	cpp := filepath.Join(dir, "pd.cpp")
	idx := preproc.BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if bytes.Contains(out, []byte("VNAME")) || bytes.Contains(out, []byte("DEFVAL")) || bytes.Contains(out, []byte("REBIND")) {
		t.Errorf("paste/default/type-cast macros should be rewritten: %q", out)
	}
	if !bytes.Contains(out, []byte("fn")) {
		t.Errorf("paste macro inner identifier should be kept: %q", out)
	}
}

// TestNormalizeUnpairedNamespaceOpen 未配对的开宏改写为等长匿名 namespace，保持平衡。
func TestNormalizeUnpairedNamespaceOpen(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_unpaired_namespace_open")
	h := filepath.Join(dir, "open.h")
	cpp := filepath.Join(dir, "open.cpp")

	idx := preproc.BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if !bytes.Contains(out, []byte("namespace{")) {
		t.Errorf("unpaired namespace-open should become namespace{: %q", out)
	}
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance: %q", out)
	}
}

// TestNormalizeSyntaxKeywordsExternTemplate 回归：显式实例化声明 `extern template`
// 中的 `extern` 被等长置空，`template` 之后的函数/类声明仍完整保留。
func TestNormalizeSyntaxKeywordsExternTemplate(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_extern_template/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("extern")) {
		t.Errorf("`extern` should be blanked: %q", out)
	}
	// 声明本身（函数模板/类模板实例化）必须保留。
	for _, want := range []string{"template void f<int>(int);", "template class Foo<int>;"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("declaration %q lost after blanking extern: %q", want, out)
		}
	}
}

// TestNormalizeSyntaxKeywordsUsingTypename 回归：`using typename Base::T;` 中的
// `typename` 被置空，仍保留合法的 `using Base::T` 声明（不产生 ERROR 的前提）。
func TestNormalizeSyntaxKeywordsUsingTypename(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_using_typename/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("typename")) {
		t.Errorf("`typename` should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("using")) {
		t.Errorf("`using` keyword must remain: %q", out)
	}
	if !bytes.Contains(out, []byte("Base::T;")) {
		t.Errorf("using-declaration target `Base::T` must remain: %q", out)
	}
}

// TestNormalizeSyntaxKeywordsRestrict 回归：GCC 扩展限定符 `__restrict` /
// `__restrict__` 被置空，指针形参声明其余部分保留。
func TestNormalizeSyntaxKeywordsRestrict(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_restrict/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("__restrict")) {
		t.Errorf("`__restrict`/`__restrict__` should be blanked: %q", out)
	}
	for _, want := range []string{"int*", "char*", "p);", "q);"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("declarator fragment %q lost: %q", want, out)
		}
	}
}

// TestNormalizeSyntaxKeywordsStandardAttribute 回归：标准属性 `[[maybe_unused]]`
// 整段等长置空，类头/形参声明其余部分保留。
func TestNormalizeSyntaxKeywordsStandardAttribute(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_standard_attribute/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("[[maybe_unused]]")) {
		t.Errorf("standard attribute should be blanked: %q", out)
	}
	for _, want := range []string{"class", "X {};", "void f(", "int a);"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("declaration fragment %q lost: %q", want, out)
		}
	}
}

// TestNormalizeSyntaxKeywordsParenthesizedName 回归：被括号包裹的 min/max/lowest
// 函数名去掉两侧括号，避免被 tree-sitter 解析成「返回函数类型的函数声明」。
func TestNormalizeSyntaxKeywordsParenthesizedName(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_parenthesized_name/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	for _, bad := range []string{"(min)", "(max)", "(lowest)"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("parenthesized name %q should be stripped: %q", bad, out)
		}
	}
	for _, want := range []string{"result_type", "min ()", "max ()", "lowest ()"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost after stripping parentheses: %q", want, out)
		}
	}
}

// TestNormalizeSyntaxKeywordsDefaultValueBraces 回归：形参默认值 `= {}` 改写为
// `= 0 `（等长，避免被解析成变量声明）。
func TestNormalizeSyntaxKeywordsDefaultValueBraces(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_default_value_braces/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("= {}")) {
		t.Errorf("`= {}` default should be rewritten: %q", out)
	}
	if !bytes.Contains(out, []byte("= 0")) {
		t.Errorf("default `{}` should become `0`: %q", out)
	}
	if !bytes.Contains(out, []byte("int a")) {
		t.Errorf("parameter declarator must remain: %q", out)
	}
}

// TestNormalizeSyntaxKeywordsUnnamedPointerDefault 回归：无名指针形参的默认值
// `X<...>* = nullptr` 中的 `*` 被置空（tree-sitter 在 `Type<...>* =` 处报 ERROR）。
func TestNormalizeSyntaxKeywordsUnnamedPointerDefault(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_unnamed_pointer_default/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("* =")) {
		t.Errorf("`*` before default should be blanked: %q", out)
	}
	for _, want := range []string{"std::vector<int>", "= nullptr"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestNormalizeTemplateParamSyntax 回归：模板形参上的指针/默认值写法被等长改写，
// 使 `EnableIf<T>* = nullptr`、`class P = T*`、`class P = const T`、`typename C =
// void()` 均能被 tree-sitter 接受。
func TestNormalizeTemplateParamSyntax(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		absent  []string
		present []string
	}{
		{
			name:    "non-type-pointer-param",
			src:     "template <class T, EnableIf<T>* = nullptr>\nvoid f0(T v);\n",
			absent:  []string{"* ="},
			present: []string{"EnableIf<T>", "nullptr", "void f0(T v);"},
		},
		{
			name:    "type-param-default-trailing-pointer",
			src:     "template <class P = T*>\nclass A {};\n",
			absent:  []string{"T*>"},
			present: []string{"class P = T", "class A {};"},
		},
		{
			name:    "type-param-default-leading-const",
			src:     "template <class P = const T>\nclass B {};\n",
			absent:  []string{"= const T"},
			present: []string{"class P =", "class B {};"},
		},
		{
			name:    "type-param-default-function-type",
			src:     "template <typename C = void()>\nclass D {};\n",
			absent:  []string{"void()"},
			present: []string{"= void", "class D {};"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := preproc.NormalizeMacrosWith([]byte(c.src), nil, nil)
			if len(out) != len(c.src) {
				t.Fatalf("length changed: %d -> %d", len(c.src), len(out))
			}
			for _, bad := range c.absent {
				if bytes.Contains(out, []byte(bad)) {
					t.Errorf("token %q should be rewritten: %q", bad, out)
				}
			}
			for _, want := range c.present {
				if !bytes.Contains(out, []byte(want)) {
					t.Errorf("fragment %q lost: %q", want, out)
				}
			}
		})
	}
}

// TestAttrBodyStripsLeadingStandardAttribute 回归：展开体以标准属性开头
// （ABSL_DEPRECATE_AND_INLINE → `[[deprecated]] ABSL_REFACTOR_INLINE`），
// 剥掉 `[[...]]` 后按属性对象别名识别，整段调用被置空。
func TestAttrBodyStripsLeadingStandardAttribute(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"ABSL_DEPRECATE_AND_INLINE": {
			Name:  "ABSL_DEPRECATE_AND_INLINE",
			Kind:  preproc.MacroFunction,
			Body:  "[[deprecated]] ABSL_REFACTOR_INLINE",
			Shape: preproc.ShapeOther,
		},
		"ABSL_REFACTOR_INLINE": {
			Name:  "ABSL_REFACTOR_INLINE",
			Kind:  preproc.MacroObject,
			Body:  "inline",
			Shape: preproc.ShapeAttribute,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/attr_body_strips_leading_standard_attribute/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("ABSL_DEPRECATE_AND_INLINE")) {
		t.Errorf("attribute-alias macro should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("void f() {}")) {
		t.Errorf("following function declaration must remain: %q", out)
	}
}

// TestBlankStandaloneFunctionMacroSkipsMemberChain 回归：独占一行的函数式宏调用
// 若其后接 `.` 或 `->`（表达式链），不得置空，否则成员访问成为悬空 ERROR；
// 无后续成员访问的同类宏仍应被置空（对照）。
func TestBlankStandaloneFunctionMacroSkipsMemberChain(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"ABSL_FLAG": {
			Name:  "ABSL_FLAG",
			Kind:  preproc.MacroFunction,
			Body:  "absl::Flag",
			Shape: preproc.ShapeOther,
		},
		"GET_PTR": {
			Name:  "GET_PTR",
			Kind:  preproc.MacroFunction,
			Body:  "ptr",
			Shape: preproc.ShapeOther,
		},
	}

	t.Run("dot-chain-not-blanked", func(t *testing.T) {
		src := testsupport.ReadBytes(t, "preproc/blank_standalone_function_macro_skips_member_chain/dot_chain/input.cpp")
		out := preproc.NormalizeMacrosWith(src, macros, nil)
		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		if !bytes.Contains(out, []byte("ABSL_FLAG")) {
			t.Errorf("macro followed by `.` must not be blanked: %q", out)
		}
		if !bytes.Contains(out, []byte(".OnUpdate()")) {
			t.Errorf("member access `.OnUpdate()` must remain: %q", out)
		}
	})

	t.Run("arrow-chain-not-blanked", func(t *testing.T) {
		src := testsupport.ReadBytes(t, "preproc/blank_standalone_function_macro_skips_member_chain/arrow_chain/input.cpp")
		out := preproc.NormalizeMacrosWith(src, macros, nil)
		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		if !bytes.Contains(out, []byte("GET_PTR")) {
			t.Errorf("macro followed by `->` must not be blanked: %q", out)
		}
		if !bytes.Contains(out, []byte("->method()")) {
			t.Errorf("member access `->method()` must remain: %q", out)
		}
	})

	t.Run("standalone-blanked-control", func(t *testing.T) {
		src := testsupport.ReadBytes(t, "preproc/blank_standalone_function_macro_skips_member_chain/standalone_control/input.cpp")
		out := preproc.NormalizeMacrosWith(src, nil, nil)
		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		if bytes.Contains(out, []byte("GTEST_DISABLE_MSC_WARNINGS_PUSH_")) {
			t.Errorf("standalone function-like macro should be blanked: %q", out)
		}
	})
}

// TestNormalizeSyntaxKeywordsPredefinedFileMacro 回归：BDE 测试驱动惯用
// `cout << "Error " __FILE__ "(" << line << "): " << message`，`__FILE__`
// 等长改写为空字符串字面量，相邻字符串可拼接且不残留原标识符。
func TestNormalizeSyntaxKeywordsPredefinedFileMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_predefined_file_macro/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("__FILE__")) {
		t.Errorf("`__FILE__` should be rewritten: %q", out)
	}
	if !bytes.Contains(out, []byte("\"Error \" \"\"")) {
		t.Errorf("adjacent literal `\"Error \" \"\"` expected for concatenation: %q", out)
	}
}

// TestNormalizeSyntaxKeywordsPredefinedLineMacro 回归：数值型预定义宏
// `__LINE__` / `__COLUMN__` 等长改写为 `0`，可作为表达式与拼接片段。
func TestNormalizeSyntaxKeywordsPredefinedLineMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_predefined_line_macro/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	for _, bad := range []string{"__LINE__", "__COLUMN__"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("%q should be rewritten: %q", bad, out)
		}
	}
	for _, want := range []string{"int n = 0", "int c = 0"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("numeric macro should become 0 (%q): %q", want, out)
		}
	}
}

// TestNormalizeSyntaxKeywordsPredefinedSkipLiteralAndComment 回归：字符串字面量内
// 的 `"__FILE__"` 与注释 `// __FILE__` 均不被改写，原样保留。
func TestNormalizeSyntaxKeywordsPredefinedSkipLiteralAndComment(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_predefined_skip_literal_and_comment/input.cpp")
	out := preproc.NormalizeMacros(src)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("\"__FILE__\"")) {
		t.Errorf("string literal `\"__FILE__\"` must be preserved: %q", out)
	}
	if !bytes.Contains(out, []byte("// __FILE__")) {
		t.Errorf("comment `// __FILE__` must be preserved: %q", out)
	}
}

// TestNormalizeSyntaxKeywordsPredefinedFuncMacro 回归：`__func__` / `__FUNCTION__`
// 作为表达式（如 `return __func__;`）被改写为空字符串字面量，不残留原标识符。
func TestNormalizeSyntaxKeywordsPredefinedFuncMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_predefined_func_macro/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	for _, bad := range []string{"__func__", "__FUNCTION__"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("%q should be rewritten: %q", bad, out)
		}
	}
	if got := bytes.Count(out, []byte("return \"\"")); got != 2 {
		t.Errorf("both `return` expressions should become `return \"\"`, got %d: %q", got, out)
	}
}

// TestNormalizeSyntaxKeywordsPredefinedPreservesLengthAndNewlines 回归：预定义宏
// 归一化为等长改写——整体长度不变，且换行位置逐一保持。
func TestNormalizeSyntaxKeywordsPredefinedPreservesLengthAndNewlines(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_syntax_keywords_predefined_preserves_length_and_newlines/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	for _, bad := range []string{
		"__FILE__", "__LINE__", "__func__", "__DATE__", "__TIME__",
		"__TIMESTAMP__", "__FUNCTION__", "__COLUMN__",
	} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("%q should be rewritten: %q", bad, out)
		}
	}
	if got, want := bytes.Count(out, []byte("\n")), bytes.Count(src, []byte("\n")); got != want {
		t.Fatalf("newline count changed: %d -> %d", want, got)
	}
	for i := 0; i < len(src); i++ {
		if (src[i] == '\n') != (out[i] == '\n') {
			t.Fatalf("newline position diverged at byte %d", i)
		}
	}
}

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	p := filepath.Join("..", "..", "testdata", "preproc", name)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

// TestProjectLengthPreserved 投影必须等长（Location 不变的前提）。
func TestProjectLengthPreserved(t *testing.T) {
	for _, name := range []string{
		"split_args.cpp", "has_include.cpp", "if_zero.cpp",
		"member_init.cpp", "nested.cpp", "guard.h", "macro_class.h",
	} {
		src := loadFixture(t, name)
		res := preproc.Project(src)
		if len(res.Source) != len(src) {
			t.Errorf("%s: length changed %d -> %d", name, len(src), len(res.Source))
		}
	}
}

// TestBlankPragmaLines 置空 #pragma 行：等长（字节偏移不变）、保留换行，
// 不影响其它行。期望值直接由输入推导，避免用会丢失行尾空格的文本夹具比较。
func TestBlankPragmaLines(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/blank_pragma_lines/input.cpp")
	out := preproc.BlankPragmaLines(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: got %d want %d", len(out), len(src))
	}
	srcLines := strings.Split(string(src), "\n")
	outLines := strings.Split(string(out), "\n")
	if len(srcLines) != len(outLines) {
		t.Fatalf("line count changed: got %d want %d", len(outLines), len(srcLines))
	}
	pragmaCount := 0
	for i, sl := range srcLines {
		trimmed := strings.TrimSpace(sl)
		if strings.HasPrefix(trimmed, "#pragma") || strings.HasPrefix(trimmed, "# pragma") {
			pragmaCount++
			if strings.TrimSpace(outLines[i]) != "" {
				t.Errorf("pragma line %d not blanked: %q", i+1, outLines[i])
			}
			if len(outLines[i]) != len(sl) {
				t.Errorf("pragma line %d length changed: %d != %d", i+1, len(outLines[i]), len(sl))
			}
			continue
		}
		if outLines[i] != sl {
			t.Errorf("non-pragma line %d changed: %q -> %q", i+1, sl, outLines[i])
		}
	}
	if pragmaCount == 0 {
		t.Fatal("fixture contains no #pragma line")
	}
}

// TestGroupOverrideNested 逐组覆盖：内层组的 #else 分支可在外层组保持首分支时选出。
// 统一 Branch 序号会把外层组也切走，从而遮蔽内层候选分支。
func TestGroupOverrideNested(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/group_override_nested/input.cpp")
	var inner preproc.GroupInfo
	found := false
	for _, g := range preproc.Groups(src) {
		if g.Depth == 1 {
			inner, found = g, true
		}
	}
	if !found {
		t.Fatal("inner group not found")
	}
	res := preproc.ProjectWithOptions(src, preproc.Options{
		Pass:         preproc.PassFirst,
		GroupStart:   inner.Start,
		GroupBranch:  2,
		KeepIncludes: true,
	})
	out := string(res.Source)
	for _, want := range []string{"int a;", "int c;"} {
		if !strings.Contains(out, want) {
			t.Errorf("selected branch missing %q: %q", want, out)
		}
	}
	for _, notWant := range []string{"int b;", "int d;"} {
		if strings.Contains(out, notWant) {
			t.Errorf("unselected branch leaked %q: %q", notWant, out)
		}
	}
}

// TestProjectLineStructurePreserved 投影后行数与每行长度必须不变。
func TestProjectLineStructurePreserved(t *testing.T) {
	src := loadFixture(t, "split_args.cpp")
	res := preproc.Project(src)
	origLines := bytes.Split(src, []byte("\n"))
	newLines := bytes.Split(res.Source, []byte("\n"))
	if len(origLines) != len(newLines) {
		t.Fatalf("line count changed %d -> %d", len(origLines), len(newLines))
	}
	for i := range origLines {
		if len(origLines[i]) != len(newLines[i]) {
			t.Fatalf("line %d length changed %d -> %d", i+1, len(origLines[i]), len(newLines[i]))
		}
	}
}

// TestSplitArgs 跨 #ifdef 的函数实参：投影后括号必须平衡。
func TestSplitArgs(t *testing.T) {
	src := loadFixture(t, "split_args.cpp")
	res := preproc.Project(src)

	if got := bracketBalanceForTest(res.Source, 0, len(res.Source)); got != 0 {
		t.Errorf("projected source unbalanced: %d", got)
	}
	// 首分支（_WIN32）被选中，static_cast 保留，ptr, size 被置空。
	if !bytes.Contains(res.Source, []byte("static_cast<char *>(ptr)")) {
		t.Errorf("chosen branch content missing")
	}
	if bytes.Contains(res.Source, []byte("ptr, size,")) {
		t.Errorf("dropped branch content still present")
	}
	if len(res.Dropped) == 0 {
		t.Errorf("expected dropped branch recorded")
	}
}

// TestIfZeroDropped #if 0 整组丢弃。
func TestIfZeroDropped(t *testing.T) {
	src := loadFixture(t, "if_zero.cpp")
	res := preproc.Project(src)
	if bytes.Contains(res.Source, []byte("dead_function")) {
		t.Errorf("#if 0 body should be blanked")
	}
	if !bytes.Contains(res.Source, []byte("live_function")) {
		t.Errorf("live function should survive")
	}
}

// TestIfZeroElseKeepsLiveBranch #if 0 只丢弃 #if 分支，#else 分支按多收保留。
func TestIfZeroElseKeepsLiveBranch(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/if_zero_else_keeps_live_branch/input.cpp")
	res := preproc.Project(src)
	if len(res.Dead) != 1 {
		t.Fatalf("dead regions = %d, want 1 (only #if branch)", len(res.Dead))
	}
	// #else 分支必须落在 Dropped（非死区），供原始树补元素。
	foundElse := false
	for _, r := range res.Dropped {
		if strings.Contains(r.Label, "else") {
			foundElse = true
		}
	}
	if !foundElse {
		t.Errorf("#else branch should be in Dropped (live, 多收), got dropped=%v", res.Dropped)
	}
	for _, r := range res.Dead {
		if strings.Contains(r.Label, "else") {
			t.Errorf("#else branch must not be marked Dead")
		}
	}
}

// TestHasInclude 无法静态判定的条件选首分支。
func TestHasInclude(t *testing.T) {
	src := loadFixture(t, "has_include.cpp")
	res := preproc.Project(src)
	if got := bracketBalanceForTest(res.Source, 0, len(res.Source)); got != 0 {
		t.Errorf("unbalanced: %d", got)
	}
	if !bytes.Contains(res.Source, []byte("namespace demo")) {
		t.Errorf("namespace lost")
	}
}

// TestMemberInit 构造器初始化列表跨分支。
func TestMemberInit(t *testing.T) {
	src := loadFixture(t, "member_init.cpp")
	res := preproc.Project(src)
	if got := bracketBalanceForTest(res.Source, 0, len(res.Source)); got != 0 {
		t.Errorf("unbalanced: %d", got)
	}
	if !bytes.Contains(res.Source, []byte("session(other.session)")) {
		t.Errorf("chosen member init missing")
	}
}

// TestNested 嵌套条件逐组独立决策。
func TestNested(t *testing.T) {
	src := loadFixture(t, "nested.cpp")
	res := preproc.Project(src)
	if got := bracketBalanceForTest(res.Source, 0, len(res.Source)); got != 0 {
		t.Errorf("unbalanced: %d", got)
	}
	if len(res.Regions) == 0 {
		t.Errorf("expected chosen regions")
	}
}

// TestGuard 包含守卫：选守卫体，#else 丢弃。
func TestGuard(t *testing.T) {
	src := loadFixture(t, "guard.h")
	res := preproc.Project(src)
	if !bytes.Contains(res.Source, []byte("class Guarded")) {
		t.Errorf("guarded body missing")
	}
	if bytes.Contains(res.Source, []byte("class Fallback")) {
		t.Errorf("#else body should be blanked")
	}
}

// TestMacroClass 类型注解宏归一化。
func TestMacroClass(t *testing.T) {
	src := loadFixture(t, "macro_class.h")
	res := preproc.Project(src)
	if len(res.MacroAnns) == 0 {
		t.Fatalf("expected macro annotation recorded")
	}
	if res.MacroAnns[0].Macro != "GTEST_API_" || res.MacroAnns[0].Type != "Test" {
		t.Errorf("unexpected ann: %+v", res.MacroAnns[0])
	}
	if bytes.Contains(res.Source, []byte("GTEST_API_")) {
		t.Errorf("macro token should be blanked")
	}
	if !bytes.Contains(res.Source, []byte("class")) || !bytes.Contains(res.Source, []byte("Test {")) {
		t.Errorf("class declaration should remain recognizable")
	}
}

// TestProtoMacroReturnType 返回类型宏 `MACRO(type) fn(...)` 应还原为普通函数声明。
func TestProtoMacroReturnType(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/proto_macro_return_type/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("CJSON_PUBLIC")) {
		t.Errorf("return-type macro should be rewritten: %q", out)
	}
	if !bytes.Contains(out, []byte("const char*")) || !bytes.Contains(out, []byte("cJSON_Version(void);")) {
		t.Errorf("first prototype not restored: %q", out)
	}
	// 返回类型必须留在原字节位置：Collector 从原始源码按 AST 区间取文本，
	// 若前移到宏名处会读到 `CJSON_PUBLIC` 前缀。
	if got, want := bytes.Index(out, []byte("const char*")), bytes.Index(src, []byte("const char*")); got != want {
		t.Errorf("return type moved: got offset %d, want %d (%q)", got, want, out)
	}
	if !bytes.Contains(out, []byte("cJSON *")) || !bytes.Contains(out, []byte("cJSON_Parse(const char *value);")) {
		t.Errorf("second prototype not restored: %q", out)
	}
	// 带逗号的宏（TEST_F）不是返回类型宏，由 normalizeTestMacros 转成函数定义。
	if bytes.Contains(out, []byte("TEST_F(Foo, Bar)")) {
		t.Errorf("test macro should be rewritten to a function: %q", out)
	}
}

// TestNormalizeCXKeywords C++/CX 的 ref/value/interface class|struct 与 sealed
// 应等长置空，恢复为标准 class/struct 声明。
func TestNormalizeCXKeywords(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_c_x_keywords/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	for _, bad := range []string{"ref class", "value struct", "interface class", "sealed"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("CX keyword %q should be blanked: %q", bad, out)
		}
	}
	for _, want := range []string{"class App", "struct Point", "class IFoo"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("standard declaration %q not found: %q", want, out)
		}
	}
}

// TestTestMacroBody `TEST(args) { ... }` 应改写为等长函数定义，使 body 获得容器。
func TestTestMacroBody(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/test_macro_body/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("TEST(Suite, Name)")) || bytes.Contains(out, []byte("TEST_F(Foo, Bar)")) {
		t.Errorf("test macro call should be rewritten: %q", out)
	}
	// 保留宏名作返回类型标记；函数名对齐原始 args 首个标识符（Collector 按节点区间读原文）。
	if !bytes.Contains(out, []byte("TEST Suite()")) {
		t.Errorf("expected TEST Suite(): %q", out)
	}
	if !bytes.Contains(out, []byte("TEST_F Foo()")) {
		t.Errorf("expected TEST_F Foo(): %q", out)
	}
}

// TestTestMacroMultiline 跨行的测试宏调用（TYPED_TEST(Suite,\n  Name)）也应改写：
// 否则宏调用留在命名空间作用域，Collector 会把 `TYPED_TEST(...)` 当成函数元素。
func TestTestMacroMultiline(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/test_macro_multiline/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("TYPED_TEST(AdaGradSolverTest")) {
		t.Errorf("multiline test macro call should be rewritten: %q", out)
	}
	if !bytes.Contains(out, []byte("TYPED_TEST AdaGradSolverTest()")) {
		t.Errorf("expected TYPED_TEST AdaGradSolverTest(): %q", out)
	}
	// 原区间内的换行必须保留，避免投影合并行影响 `//` 注释与行结构。
	if got := bytes.Count(out, []byte("\n")); got != bytes.Count(src, []byte("\n")) {
		t.Errorf("newline count changed: %d -> %d", bytes.Count(src, []byte("\n")), got)
	}
}

// TestTestMacroNameAlignment 所有测试宏改写后，函数名必须落在原始 args 首个标识符处，
// 否则 Collector 按 AST 节点区间读原始源码会得到错位文本（如 TEST_F -> F(FooSui）。
func TestTestMacroNameAlignment(t *testing.T) {
	var cases struct {
		Cases []struct {
			Macro string `json:"macro"`
			Input string `json:"input"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(testsupport.ReadBytes(t, "preproc/test_macro_name_alignment/cases.json"), &cases); err != nil {
		t.Fatalf("decode test macro cases: %v", err)
	}
	for _, c := range cases.Cases {
		macro, src := c.Macro, []byte(c.Input)
		out := preproc.NormalizeMacros(src)
		if len(out) != len(src) {
			t.Fatalf("%s: length changed: %d -> %d", macro, len(src), len(out))
		}
		s := bytes.Index(out, []byte(macro))
		if s < 0 {
			t.Fatalf("%s: macro marker lost: %q", macro, out)
		}
		argsStart := s + len(macro) + 1
		if got := string(out[argsStart : argsStart+len("Suite")]); got != "Suite" {
			t.Errorf("%s: name at args start = %q, want Suite (out=%q)", macro, got, out)
		}
	}
}

// TestTypeMacroMultiline 类型注解宏后接换行再 `:`/`{` 时也应归一化。
func TestTypeMacroMultiline(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/type_macro_multiline/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("GTEST_API_")) {
		t.Errorf("type macro should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("class ")) || !bytes.Contains(out, []byte("ScopedReporter\n    : public Base {")) {
		t.Errorf("class declaration must remain: %q", out)
	}
}

// TestEnumClassAllCapsName `enum class E {` 不得被 typeMacroAfterRe 误判为
// 「类型名 + 宏」：group2 是 class 关键字，group4 是枚举名，两者都必须保留。
func TestEnumClassAllCapsName(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/enum_class_all_caps_name/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("enum class E {")) {
		t.Errorf("enum class E must remain: %q", out)
	}
	if !bytes.Contains(out, []byte("enum struct COLOR : int {")) {
		t.Errorf("enum struct COLOR must remain: %q", out)
	}
}

// TestStatementMacro 独占一行的对象式宏调用应被置空，避免 C 声明歧义吞并后续代码。
func TestStatementMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/statement_macro/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 独立成行的宏被置空。
	if bytes.Contains(out, []byte("\n    EXPECT_BEGIN\n")) || bytes.Contains(out, []byte("\n    EXPECT_END\n")) {
		t.Errorf("standalone statement macro should be blanked: %q", out)
	}
	// 同一行的用法保持不变（不在本次处理范围）。
	if !bytes.Contains(out, []byte("void h(void) { EXPECT_BEGIN g(2); EXPECT_END }")) {
		t.Errorf("inline macro usage should be untouched: %q", out)
	}
	// #define 行必须保留。
	if !bytes.Contains(out, []byte("#define EXPECT_BEGIN")) {
		t.Errorf("#define must be preserved: %q", out)
	}
}

// TestLeadingObjectMacros 行首可见性宏序列后紧跟类型时应置空，避免与返回类型粘连。
func TestLeadingObjectMacros(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/leading_object_macros/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("GTEST_NO_INLINE_ GTEST_NO_TAIL_CALL_ std::string")) {
		t.Errorf("leading visibility macros should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("std::string\nGetCurrentOsStackTraceExceptTop")) {
		t.Errorf("return type and function name must remain: %q", out)
	}
}

// TestLeadingMacroCustomType 行首注解宏后接自定义类型 + 函数名时应置空宏。
func TestLeadingMacroCustomType(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/leading_macro_custom_type/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("GTEST_API_ AssertionResult")) || bytes.Contains(out, []byte("PUGI__FN xml_")) {
		t.Errorf("leading annotation macros should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("AssertionResult AssertionSuccess();")) {
		t.Errorf("declarator must remain: %q", out)
	}
	if !bytes.Contains(out, []byte("xml_node::append_attribute(const char_t* name_)")) {
		t.Errorf("qualified declarator must remain: %q", out)
	}
	// 注解宏后接无 `(` 的变量声明同样按属性宏置空，但声明本身必须保留。
	if bytes.Contains(out, []byte("GTEST_API_ SomeType plain_variable;")) {
		t.Errorf("annotation macro before variable declaration should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("SomeType plain_variable;")) {
		t.Errorf("variable declaration must remain: %q", out)
	}
}

// TestMacroBeforeOperator 紧邻 operator 之前的对象式宏应置空。
func TestMacroBeforeOperator(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/macro_before_operator/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("PUGIXML_FUNCTIONoperator")) {
		t.Errorf("macro before operator should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("operator&&(const xml_attribute& lhs, bool rhs);")) {
		t.Errorf("operator declarator must remain: %q", out)
	}
}

// TestTrailingMacroAfterParen 函数声明符之后的尾随宏应置空。
func TestTrailingMacroAfterParen(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/trailing_macro_after_paren/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("PUGIXML_NOEXCEPT\n{")) || bytes.Contains(out, []byte("PUGIXML_NOEXCEPT;")) {
		t.Errorf("trailing macro should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("void f(int a) ")) || !bytes.Contains(out, []byte("int h() ")) {
		t.Errorf("declarator must remain: %q", out)
	}
}

// TestFunctionMacroAsTypeName 函数式宏作类型名时应置空实参、保留宏名。
func TestFunctionMacroAsTypeName(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/function_macro_as_type_name/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("class GTEST_1_TUPLE_(T)")) {
		t.Errorf("macro args should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("class GTEST_1_TUPLE_ ")) {
		t.Errorf("macro name should remain as type name: %q", out)
	}
}

// TestQualifiedFunctionMacro 限定符后的函数式返回类型宏应连同实参置空。
func TestQualifiedFunctionMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/qualified_function_macro/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("static GTEST_ADD_REF_(")) {
		t.Errorf("qualified function macro should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("  static ")) || !bytes.Contains(out, []byte("Field(Tuple& t)")) {
		t.Errorf("qualifier and function name must remain: %q", out)
	}
}

// TestStandaloneFunctionMacro 整行的函数式宏调用应置空，避免破坏类体大括号。
func TestStandaloneFunctionMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/standalone_function_macro/input.cpp")
	out := preproc.NormalizeMacros(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("\n  PUSH_(4180)\n")) {
		t.Errorf("standalone annotation macro should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("void f();")) || !bytes.Contains(out, []byte("};")) {
		t.Errorf("class body must remain: %q", out)
	}
	// 带分号的是语句宏，调用关系需保留，不得置空。
	if !bytes.Contains(out, []byte("\n  PUSH_(1);\n")) {
		t.Errorf("statement macro with semicolon must be kept: %q", out)
	}
}

// TestKeepIncludes 未选中分支中的 #include 默认保留。
func TestKeepIncludes(t *testing.T) {
	src := loadFixture(t, "has_include.cpp")
	withKeep := preproc.ProjectWithOptions(src, preproc.Options{Pass: preproc.PassFirst, KeepIncludes: true})
	withoutKeep := preproc.ProjectWithOptions(src, preproc.Options{Pass: preproc.PassFirst, KeepIncludes: false})
	// #else 分支（未选中）中的 include 应保留 / 可关闭。
	if !bytes.Contains(withKeep.Source, []byte("sys/un.h")) {
		t.Errorf("include in dropped branch should be kept")
	}
	if bytes.Contains(withoutKeep.Source, []byte("sys/un.h")) {
		t.Errorf("include should be blanked when KeepIncludes=false")
	}
}

// TestKeepMultilineMacro 未选中分支中的多行宏必须整组保留（含续行）。
// 只保留首行会留下悬挂的 `\`，把后续行乃至 #endif 吞进宏体，条件组永不闭合。
func TestKeepMultilineMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/keep_multiline_macro/input.cpp")
	res := preproc.Project(src)
	if got := bracketBalanceForTest(res.Source, 0, len(res.Source)); got != 0 {
		t.Errorf("unbalanced: %d", got)
	}
	if !bytes.Contains(res.Source, []byte("((x) + 1)")) {
		t.Errorf("continuation lines of kept macro should be preserved")
	}
	if !bytes.Contains(res.Source, []byte("int tail;")) {
		t.Errorf("code after #endif should survive")
	}
}

// TestBlankMultilineDirective 未选中分支中的多行指令（如多行 #if 条件）必须整组置空。
func TestBlankMultilineDirective(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/blank_multiline_directive/input.cpp")
	res := preproc.Project(src)
	if got := bracketBalanceForTest(res.Source, 0, len(res.Source)); got != 0 {
		t.Errorf("unbalanced: %d", got)
	}
	if bytes.Contains(res.Source, []byte("defined(B)")) {
		t.Errorf("continuation line of directive should be blanked")
	}
	if !bytes.Contains(res.Source, []byte("int y;")) {
		t.Errorf("code after #endif should survive")
	}
}

// TestNormalizeMacroComments 多行宏体内的块注释按字节置空（等长、保留换行），
// 避免 tree-sitter 的 preproc_arg 在注释处提前结束宏定义、把续行解析成源码。
func TestNormalizeMacroComments(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_macro_comments/input.cpp")
	out := preproc.NormalizeMacroComments(src)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("/* c */")) {
		t.Errorf("block comment in macro body should be blanked")
	}
	if !bytes.Contains(out, []byte("b(x);")) {
		t.Errorf("continuation after comment should survive")
	}
	if bytes.Count(out, []byte("\n")) != bytes.Count(src, []byte("\n")) {
		t.Errorf("line structure should be preserved")
	}
	// 宏定义之外的注释不受影响。
	out2 := preproc.NormalizeMacroComments([]byte("int x; /* keep */\n#define M 1\n"))
	if !bytes.Contains(out2, []byte("/* keep */")) {
		t.Errorf("comment outside macro should be preserved")
	}
}

func TestNormalizeMacroLineCommentKeepsFollowingLine(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_macro_line_comment_keeps_following_line/input.cpp")
	out := preproc.NormalizeMacroComments(src)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("int tail;\n")) {
		t.Errorf("line following macro comment lost: %q", out)
	}
	if bytes.Contains(out, []byte("macro comment")) {
		t.Errorf("line comment in macro should be blanked: %q", out)
	}
}

// TestNormalizeEmptyDefineCommentKeepsNextLine 回归：宏体只含注释的
// `#define X /* comment */` 注释置空后必须立即结束，后续 #include 与声明
// 不被 tree-sitter 吞进 preproc_arg；宏定义与后续行均保留、行数不变。
func TestNormalizeEmptyDefineCommentKeepsNextLine(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_empty_define_comment_keeps_next_line/input.cpp")
	out := preproc.NormalizeMacroComments(src)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("/* nothing */")) {
		t.Errorf("macro-body comment should be blanked: %q", out)
	}
	// 宏体只含空白：换行前移到宏签名之后，宏定义在首行内立即结束。
	if !bytes.HasPrefix(out, []byte("#define X\n")) {
		t.Errorf("empty macro body should end right after signature: %q", out)
	}
	// 后续 #include 与声明完整保留。
	for _, want := range []string{"#include <vector>", "int tail;"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("following fragment %q lost: %q", want, out)
		}
	}
	if bytes.Count(out, []byte("\n")) != bytes.Count(src, []byte("\n")) {
		t.Errorf("line count changed: %q", out)
	}

	// 同样的空宏体后紧跟声明（非 #include）也不得被吞。
	src2 := testsupport.ReadBytes(t, "preproc/normalize_empty_define_comment_keeps_next_line/decl_after.cpp")
	out3 := preproc.NormalizeMacroComments(src2)
	if !bytes.HasPrefix(out3, []byte("#define Y\n")) {
		t.Errorf("empty macro body should end right after signature: %q", out3)
	}
	if !bytes.Contains(out3, []byte("struct S { int v; };")) {
		t.Errorf("declaration after empty-body macro lost: %q", out3)
	}
}

// TestPassLast 末分支策略（分支回补用）。
func TestPassLast(t *testing.T) {
	src := loadFixture(t, "split_args.cpp")
	first := preproc.ProjectWithOptions(src, preproc.Options{Pass: preproc.PassFirst, KeepIncludes: true})
	last := preproc.ProjectWithOptions(src, preproc.Options{Pass: preproc.PassLast, KeepIncludes: true})
	if bytes.Equal(first.Source, last.Source) {
		t.Errorf("first/last passes should differ")
	}
	if !bytes.Contains(last.Source, []byte("ptr, size,")) {
		t.Errorf("last pass should choose #else branch")
	}
}

// TestDirectiveInCommentIgnored 注释中的 #if 不参与配对。
func TestDirectiveInCommentIgnored(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/directive_in_comment_ignored/input.cpp")
	res := preproc.Project(src)
	if len(res.Regions) != 0 || len(res.Dropped) != 0 {
		t.Errorf("comment directives should be ignored, got regions=%d dropped=%d", len(res.Regions), len(res.Dropped))
	}
	if !bytes.Contains(res.Source, []byte("int x;")) {
		t.Errorf("code should be untouched")
	}
}

// TestUnbalancedFallback 所有分支都不平衡时回退首分支。
func TestUnbalancedFallback(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/unbalanced_fallback/input.cpp")
	res := preproc.Project(src)
	if len(res.Source) != len(src) {
		t.Fatalf("length changed")
	}
	if !strings.Contains(string(res.Source), "{") {
		t.Errorf("fallback should choose first branch")
	}
}

// TestDirectiveInRawStringIgnored 原始字符串字面量内的 #if 0 不是条件编译指令（B2）。
func TestDirectiveInRawStringIgnored(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/directive_in_raw_string_ignored/input.cpp")
	res := preproc.Project(src)
	if len(res.Regions) != 0 || len(res.Dropped) != 0 || len(res.Dead) != 0 {
		t.Errorf("raw string directives should be ignored, got regions=%d dropped=%d dead=%d",
			len(res.Regions), len(res.Dropped), len(res.Dead))
	}
	if len(res.Source) != len(src) {
		t.Fatalf("length changed %d -> %d", len(src), len(res.Source))
	}
	for _, want := range []string{"#if 0", "raw content", "#endif", "int x;"} {
		if !bytes.Contains(res.Source, []byte(want)) {
			t.Errorf("raw string content %q should be preserved", want)
		}
	}
}

// TestDirectiveInRawStringDelimiter 带自定义分隔符的原始字符串同样被忽略。
func TestDirectiveInRawStringDelimiter(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/directive_in_raw_string_delimiter/input.cpp")
	res := preproc.Project(src)
	if len(res.Regions) != 0 || len(res.Dropped) != 0 {
		t.Errorf("raw string with delimiter should be ignored, got regions=%d dropped=%d", len(res.Regions), len(res.Dropped))
	}
}

// TestDirectiveInNormalStringStillLineStartOnly 普通字符串内的 # 不会成指令（行首约束）。
func TestDirectiveInNormalStringStillLineStartOnly(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/directive_in_normal_string_still_line_start_only/input.cpp")
	res := preproc.Project(src)
	if len(res.Regions) != 0 || len(res.Dropped) != 0 {
		t.Errorf("inline string directive should be ignored")
	}
}

// TestNormalizeDeprecatedFunctionAttrMacro 跨行函数式属性宏（实参含多个字符串字面量）
// 应被整体置空，避免 tree-sitter 把派生类体吞进 ERROR。CASABLANCA_DEPRECATED 定义在
// 头文件中，由跨文件宏表识别为函数式宏。
func TestNormalizeDeprecatedFunctionAttrMacro(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_deprecated_function_attr_macro")
	h := filepath.Join(dir, "attrs.h")
	cpp := filepath.Join(dir, "attr.cpp")

	idx := preproc.BuildMacroIndex(dir, []string{h, cpp})
	src, err := os.ReadFile(cpp)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("CASABLANCA_DEPRECATED")) {
		t.Errorf("deprecated attribute macro should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("class Derived")) || !bytes.Contains(out, []byte("virtual void f();")) {
		t.Errorf("class body must remain recognizable: %q", out)
	}
}

// TestNormalizeChainedObjectAttributeMacro 对象式属性宏的递归链
// （SAFEINT_CPP_THROW → SAFEINT_NOTHROW → throw()）应被解析为纯属性并置空，
// 保持函数体括号平衡。
func TestNormalizeChainedObjectAttributeMacro(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_chained_object_attribute_macro")
	cpp := filepath.Join(dir, "si.cpp")

	idx := preproc.BuildMacroIndex(dir, []string{cpp})
	src, err := os.ReadFile(cpp)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("SAFEINT_CPP_THROW {")) {
		t.Errorf("trailing attribute macro should be blanked: %q", out)
	}
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance after normalization: %q", out)
	}
}

// bracketBalanceForTest 是生产 preproc.bracketBalance 的本地等价实现（仅测试用）。
// 返回区间内 ()[]{} 的净差值绝对值，跳过行注释、块注释、字符串与字符字面量。
// 因生产函数未导出，此处复刻相同逻辑以校验投影后括号平衡。
func bracketBalanceForTest(src []byte, from, to int) int {
	depth := 0
	i := from
	for i < to && i < len(src) {
		c := src[i]
		switch c {
		case '/':
			if i+1 < to && src[i+1] == '/' {
				for i < to && src[i] != '\n' {
					i++
				}
				continue
			}
			if i+1 < to && src[i+1] == '*' {
				i += 2
				for i+1 < to && (src[i] != '*' || src[i+1] != '/') {
					i++
				}
				i += 2
				continue
			}
		case '"', '\'':
			quote := c
			i++
			for i < to && src[i] != quote {
				if src[i] == '\\' {
					i++
				}
				i++
			}
			i++
			continue
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		}
		i++
	}
	if depth < 0 {
		return -depth
	}
	return depth
}

// TestProjectJoinOperatorAssignLines 回归：类内「返回类型单独成行、下一行以
// operator= 开头」的声明（EASTL shared_ptr 形态）被合并为一行，tree-sitter 不再
// 把 operator= 误解析为声明符、提前闭合外围类。变换保持字节数与换行数不变。
func TestProjectJoinOperatorAssignLines(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/project_join_operator_assign_lines/input.cpp")
	out := preproc.Project(src).Source

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Count(out, []byte("\n")) != bytes.Count(src, []byte("\n")) {
		t.Fatalf("newline count changed: %d -> %d",
			bytes.Count(src, []byte("\n")), bytes.Count(out, []byte("\n")))
	}
	// 返回类型与 operator= 合并到同一行；不再存在单独成行的返回类型。
	for _, line := range bytes.Split(out, []byte("\n")) {
		if !bytes.Contains(line, []byte("operator=")) {
			continue
		}
		if !bytes.Contains(line, []byte("S")) {
			t.Errorf("operator= line lost return type: %q (out=%q)", line, out)
		}
	}
	if bytes.Contains(out, []byte("    S &\n")) {
		t.Errorf("return type line should be merged, still standalone: %q", out)
	}
}

// TestNormalizeEABaseConstexprSpecifier 回归：EABase 的 constexpr/inline 说明符宏
// （EA_CONSTEXPR 等）即使项目内不可见也按纯属性置空，真实返回类型 `int` 与函数名
// `f` 保留，不会被并入函数名。
func TestNormalizeEABaseConstexprSpecifier(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_e_a_base_constexpr_specifier/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("EA_CONSTEXPR")) {
		t.Errorf("EA_CONSTEXPR should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("int f()")) {
		t.Errorf("return type/name must remain intact: %q", out)
	}
	var specifiers struct {
		Cases []struct {
			Name  string `json:"name"`
			Input string `json:"input"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(testsupport.ReadBytes(t, "preproc/normalize_e_a_base_constexpr_specifier/specifiers.json"), &specifiers); err != nil {
		t.Fatalf("decode specifier cases: %v", err)
	}
	for _, c := range specifiers.Cases {
		name, in := c.Name, []byte(c.Input)
		o := preproc.NormalizeMacrosWith(in, nil, nil)
		if len(o) != len(in) {
			t.Fatalf("%s: length changed %d -> %d", name, len(in), len(o))
		}
		if bytes.Contains(o, []byte(name)) {
			t.Errorf("%s should be blanked: %q", name, o)
		}
		if !bytes.Contains(o, []byte("void g()")) {
			t.Errorf("%s: declaration must remain: %q", name, o)
		}
	}
}

// TestNormalizeEABaseSuffixNoexceptIf 回归：后缀属性宏 `f(args) EA_NOEXCEPT_IF(pred)
// { body }` 出现在函数体之前也应整段置空（即便后面跟块），不残留伪参数/伪方法。
func TestNormalizeEABaseSuffixNoexceptIf(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/normalize_e_a_base_suffix_noexcept_if/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("EA_NOEXCEPT_IF")) {
		t.Errorf("EA_NOEXCEPT_IF should be blanked: %q", out)
	}
	if bytes.Contains(out, []byte("true")) {
		t.Errorf("attribute macro argument should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("int f(int x)")) {
		t.Errorf("real signature lost: %q", out)
	}
	if !bytes.Contains(out, []byte("{ return x; }")) {
		t.Errorf("function body lost: %q", out)
	}
}

// TestNormalizeEABaseObjectMacroAsCall 回归：属性对象宏被函数式使用
// （config.h 中 `#define EA_NOEXCEPT`，使用处 `EA_NOEXCEPT(expr)`）时连同实参置空，
// 否则残余 `(expr)` 会被解析成参数列表。
func TestNormalizeEABaseObjectMacroAsCall(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"EA_NOEXCEPT": {
			Name:  "EA_NOEXCEPT",
			Kind:  preproc.MacroObject,
			Body:  "",
			Shape: preproc.ShapeEmpty,
		},
	}
	src := testsupport.ReadBytes(t, "preproc/normalize_e_a_base_object_macro_as_call/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("EA_NOEXCEPT")) {
		t.Errorf("EA_NOEXCEPT should be blanked: %q", out)
	}
	if bytes.Contains(out, []byte("(true)")) {
		t.Errorf("object macro call argument should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("void f()")) {
		t.Errorf("declaration must remain: %q", out)
	}
}

// TestConditionalControlMacroRewritesToKeyword 回归 ffead-cpp：对象式宏展开体仅为
// `if` / `if constexpr` 时，`MC_IF (cond) { } else if (...) { }` 调用点应把宏名
// 等长改写为关键字（而非整体置空）；整体置空会让 `else`/`else if` 失去配对的
// `if`，tree-sitter 将孤立的 `else` 解析成 ERROR 使整段语法塌陷。
// 判据：等长改写 + 去空白后仍为完整的 `if (c) { } else if (d) { }` 链。
func TestConditionalControlMacroRewritesToKeyword(t *testing.T) {
	cases := map[string]struct {
		dir   string
		macro preproc.MacroInfo
	}{
		"if": {
			"preproc/conditional_control_macro_rewrites_to_keyword/if/input.cpp",
			preproc.MacroInfo{Name: "MC_IF", Kind: preproc.MacroObject, Body: "if", Shape: preproc.ShapeOther},
		},
		"if_constexpr": {
			"preproc/conditional_control_macro_rewrites_to_keyword/if_constexpr/input.cpp",
			preproc.MacroInfo{Name: "MC_IF", Kind: preproc.MacroObject, Body: "if constexpr", Shape: preproc.ShapeOther},
		},
	}
	for name, tc := range cases {
		src := testsupport.ReadBytes(t, tc.dir)
		out := preproc.NormalizeMacrosWith(src, map[string]preproc.MacroInfo{"MC_IF": tc.macro}, nil)

		if len(out) != len(src) {
			t.Fatalf("[%s] length changed: %d -> %d", name, len(src), len(out))
		}
		// 宏名被改写为关键字，使用处不再残留 MC_IF。
		if bytes.Contains(out, []byte("MC_IF")) {
			// 定义行 `#define MC_IF ...` 仍应保留，故仅检查非定义行。
			code := out[bytes.IndexByte(out, '\n')+1:]
			if bytes.Contains(code, []byte("MC_IF")) {
				t.Errorf("[%s] MC_IF usage should be rewritten to keyword: %q", name, out)
			}
		}
		// 去空白后仍是完整的 if/else-if 链，证明关键字改写保住了 else 配对。
		compact := strings.ReplaceAll(string(out), " ", "")
		if !strings.Contains(compact, "if(c){g();}elseif(d){h();}") {
			t.Errorf("[%s] conditional macro not rewritten to `if` (else-chain broken): %q", name, out)
		}
	}
}

// TestConditionalControlMacroRewriteGuards 反向守卫：展开体自带语句/块
// （`#define CHECK() if (x) { return; }`）或调用实参为空（`MC_IF ()`）时，
// 不得把宏名改写为裸 `if`（会在调用点留下空的 `if ()` 与残块），应保持可解析。
func TestConditionalControlMacroRewriteGuards(t *testing.T) {
	// 展开体自带块：函数式宏 CHECK() → if (x) { return; }，调用点无对应块。
	macros := map[string]preproc.MacroInfo{
		"CHECK": {Name: "CHECK", Kind: preproc.MacroFunction, Body: "if (x) { return; }", Shape: preproc.ShapeOther},
	}
	src := testsupport.ReadBytes(t, "preproc/conditional_control_macro_rewrite_guards/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("if ()")) {
		t.Errorf("body-with-block macro must not be rewritten to bare `if`: %q", out)
	}
	if !bytes.Contains(out, []byte("CHECK()")) {
		t.Errorf("body-with-block macro invocation should remain intact: %q", out)
	}

	// 空实参：`MC_IF ()` 不得改写为 `if ()`。
	macros2 := map[string]preproc.MacroInfo{
		"MC_IF": {Name: "MC_IF", Kind: preproc.MacroObject, Body: "if", Shape: preproc.ShapeOther},
	}
	src2 := testsupport.ReadBytes(t, "preproc/conditional_control_macro_rewrite_guards/empty_arg.cpp")
	out2 := preproc.NormalizeMacrosWith(src2, macros2, nil)
	if len(out2) != len(src2) {
		t.Fatalf("length changed: %d -> %d", len(src2), len(out2))
	}
	if bytes.Contains(out2, []byte("if ()")) {
		t.Errorf("empty-arg conditional macro must not be rewritten to bare `if`: %q", out2)
	}
}

// TestProjectMacroUnionSkipsKeywordLeak 回归 ffead-cpp：项目级宏并集（global）
// 含 `#define inline __inline`（ShapeAttribute）时，未在翻译单元可见该定义的
// 文件里 `inline bool f()` 的 `inline` 必须保留——关键字形态的宏不得从项目级
// 并集泄漏、把 C++ 关键字当成属性宏整体置空。
func TestProjectMacroUnionSkipsKeywordLeak(t *testing.T) {
	global := map[string]preproc.MacroInfo{
		"inline": {Name: "inline", Kind: preproc.MacroObject, Body: "__inline", Shape: preproc.ShapeAttribute},
	}
	src := testsupport.ReadBytes(t, "preproc/project_macro_union_skips_keyword_leak/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, global)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("inline bool f")) {
		t.Errorf("project-global keyword macro leaked and blanked `inline`: %q", out)
	}
}

// TestTranslationUnitKeywordMacroStillApplies 对照：翻译单元自身可见的 macros
// 表仍允许 `#define inline __inline` 生效——`inline` 行首宏被置空，返回类型
// `bool` 与声明符保留。用于确认「跳过」仅作用于项目级并集，不误伤 TU 内定义。
func TestTranslationUnitKeywordMacroStillApplies(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"inline": {Name: "inline", Kind: preproc.MacroObject, Body: "__inline", Shape: preproc.ShapeAttribute},
	}
	src := testsupport.ReadBytes(t, "preproc/translation_unit_keyword_macro_still_applies/input.cpp")
	out := preproc.NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("inline bool f")) {
		t.Errorf("translation-unit `inline` macro should still apply: %q", out)
	}
	if !bytes.Contains(out, []byte("bool f(int x)")) {
		t.Errorf("return type and declarator must remain after blanking: %q", out)
	}
}

// TestProjectBlankFnPtrTypeQualifiers 回归：抽象成员函数指针类型
// `R (C::*)(A...) const volatile` 的参数列表之后的 cv 限定符在投影阶段被等长
// 置空（tree-sitter-cpp 无法解析该抽象声明符），但结构（模板/类名/参数）保留，
// 整体长度与换行数量不变。
func TestProjectBlankFnPtrTypeQualifiers(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/project_blank_fn_ptr_type_qualifiers/input.cpp")
	res := preproc.Project(src)
	out := res.Source

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if got, want := bytes.Count(out, []byte("\n")), bytes.Count(src, []byte("\n")); got != want {
		t.Fatalf("newline count changed: %d -> %d", want, got)
	}
	// `const volatile` 限定符区间必须被等长替换为空格。
	qi := bytes.Index(src, []byte("const volatile"))
	if qi < 0 {
		t.Fatal("test source must contain `const volatile`")
	}
	if got, want := out[qi:qi+len("const volatile")], bytes.Repeat([]byte(" "), len("const volatile")); !bytes.Equal(got, want) {
		t.Errorf("cv qualifiers not blanked: span = %q (out=%q)", got, out)
	}
	if bytes.Contains(out, []byte("const")) || bytes.Contains(out, []byte("volatile")) {
		t.Errorf("cv qualifiers should be gone after blanking: %q", out)
	}
	// 参数列表之后到 `>` 之间只剩空格：`(int)` + 分隔空格 + cv 等长空格 + `>`。
	wantFrag := "(int)" + strings.Repeat(" ", 1+len("const volatile")) + ">"
	if !bytes.Contains(out, []byte(wantFrag)) {
		t.Errorf("expected %q after blanking cv qualifiers: %q", wantFrag, out)
	}
	for _, want := range []string{"template <class R, class C>", "struct FT<R (C::*)(int)", "{ };"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost after blanking qualifiers: %q", want, out)
		}
	}
}

// TestProjectFnPtrNamedDeclaratorKeepsTrailingConst 对照：具名成员函数指针声明符
// `int (C::*getter)() const` 的尾随 const 不在置空范围内——tree-sitter 能正确
// 解析具名形式，若置空会退化成表达式，因此必须原样保留。
func TestProjectFnPtrNamedDeclaratorKeepsTrailingConst(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/project_fn_ptr_named_declarator_keeps_trailing_const/input.cpp")
	out := preproc.Project(src).Source

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Equal(out, src) {
		t.Errorf("named member-pointer declarator must be untouched:\n got %q\nwant %q", out, src)
	}
	if !bytes.Contains(out, []byte("(C::*getter)() const")) {
		t.Errorf("named declarator trailing const must be preserved: %q", out)
	}
}

// TestProjectBlankInlinePragmaExpressions 回归：内联编译指令 `__pragma(...)` 与
// `_Pragma(...)` 必须被等长置空为空格（保留换行），否则 tree-sitter 会把它当成
// 声明并吞掉后续 `}`，使类体/作用域提前闭合。
func TestProjectBlankInlinePragmaExpressions(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/project_blank_inline_pragma_expressions/input.cpp")
	res := preproc.Project(src)
	out := res.Source

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if got, want := bytes.Count(out, []byte("\n")), bytes.Count(src, []byte("\n")); got != want {
		t.Fatalf("newline count changed: %d -> %d", want, got)
	}
	lines := bytes.Split(out, []byte("\n"))
	if !bytes.Equal(lines[0], []byte("int a;")) {
		t.Errorf("line 0 should be preserved: %q", lines[0])
	}
	if got, want := lines[1], bytes.Repeat([]byte(" "), len("__pragma(warning(push))")); !bytes.Equal(got, want) {
		t.Errorf("`__pragma(...)` not blanked to equal-length spaces: got %q want %q", got, want)
	}
	if got, want := lines[2], bytes.Repeat([]byte(" "), len(`_Pragma("push")`)); !bytes.Equal(got, want) {
		t.Errorf("`_Pragma(...)` not blanked to equal-length spaces: got %q want %q", got, want)
	}
	if !bytes.Equal(lines[3], []byte("int b;")) {
		t.Errorf("line 3 should be preserved: %q", lines[3])
	}
	for _, tok := range []string{"__pragma", "_Pragma", "warning", "push"} {
		if bytes.Contains(out, []byte(tok)) {
			t.Errorf("%q should be blanked: %q", tok, out)
		}
	}
}

// TestProjectConstexprKeywordMacroAfterIf 回归：对象式宏展开体恰为 `constexpr`
// （`#define CONSTEXPR constexpr`），调用点紧跟 `if`（`if CONSTEXPR(cond)`）时，
// 只置空宏名而保留 `(cond)`，得到 `if      (cond)`；其它位置（`CONSTEXPR int y;`）
// 仍整名置空。此前整段调用被置空会留下裸 `if` + 块，触发后续 struct 错误嵌套。
// 判据：等长、换行数不变、`(x > 1)` 原样保留、仅宏名被空格覆盖。
func TestProjectConstexprKeywordMacroAfterIf(t *testing.T) {
	macros := map[string]preproc.MacroInfo{
		"CONSTEXPR": {
			Name:  "CONSTEXPR",
			Kind:  preproc.MacroObject,
			Body:  "constexpr",
			Shape: preproc.ShapeAttribute,
		},
	}
	src := []byte("void f() {\n" +
		"    if CONSTEXPR(x > 1) { }\n" +
		"    CONSTEXPR int y;\n" +
		"}\n")
	out := preproc.ProjectWithOptions(src, preproc.Options{
		Pass: preproc.PassFirst, KeepIncludes: true, Macros: macros,
	}).Source

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if got, want := bytes.Count(out, []byte("\n")), bytes.Count(src, []byte("\n")); got != want {
		t.Fatalf("newline count changed: %d -> %d", want, got)
	}

	lines := bytes.Split(out, []byte("\n"))
	// if 后仅宏名被空格覆盖，`(x > 1)` 与块原样保留。
	wantIf := []byte("    if " + strings.Repeat(" ", len("CONSTEXPR")) + "(x > 1) { }")
	if !bytes.Equal(lines[1], wantIf) {
		t.Errorf("`if CONSTEXPR(x > 1)` not normalized as expected:\n got %q\nwant %q", lines[1], wantIf)
	}
	// 非调用位置 `CONSTEXPR int y;` 仅宏名置空。
	wantDecl := []byte("    " + strings.Repeat(" ", len("CONSTEXPR")) + " int y;")
	if !bytes.Equal(lines[2], wantDecl) {
		t.Errorf("`CONSTEXPR int y;` not name-blanked as expected:\n got %q\nwant %q", lines[2], wantDecl)
	}
	// 条件表达式必须原样存在，否则会退化为裸 `if`。
	if !bytes.Contains(out, []byte("(x > 1)")) {
		t.Errorf("if condition `(x > 1)` must be preserved, got %q", out)
	}
	if bytes.Contains(out, []byte("CONSTEXPR")) {
		t.Errorf("macro name CONSTEXPR should be blanked, got %q", out)
	}

	// 边界：`if <任意宏>(cond)` 都只能置空宏名、保留条件。非 constexpr 宏
	// 若整段置空会留下无条件的裸 `if` 与块，同样触发语法塌陷。
	macros2 := map[string]preproc.MacroInfo{
		"CONSTEXPR": macros["CONSTEXPR"],
		"ATTR":      {Name: "ATTR", Kind: preproc.MacroObject, Body: "inline", Shape: preproc.ShapeAttribute},
	}
	src2 := []byte("void g() {\n    if ATTR(y) { }\n}\n")
	out2 := preproc.ProjectWithOptions(src2, preproc.Options{
		Pass: preproc.PassFirst, KeepIncludes: true, Macros: macros2,
	}).Source
	if len(out2) != len(src2) {
		t.Fatalf("[non-constexpr] length changed: %d -> %d", len(src2), len(out2))
	}
	lines2 := bytes.Split(out2, []byte("\n"))
	wantAttr := []byte("    if " + strings.Repeat(" ", len("ATTR")) + "(y) { }")
	if !bytes.Equal(lines2[1], wantAttr) {
		t.Errorf("`if ATTR(y)` should blank only the macro name:\n got %q\nwant %q", lines2[1], wantAttr)
	}
}

// TestProjectNormalizeTypeidKeyword 回归：`typeid(T)` 等长改写为 `sizeof(T)`，
// 使 tree-sitter 能解析操作数；非调用形式（`typeid` 后不紧跟 '('）不得改写。
func TestProjectNormalizeTypeidKeyword(t *testing.T) {
	src := []byte("void f() {\n" +
		"    typeid(void);\n" +
		"    typeid(SomeType);\n" +
		"    int typeid;\n" +
		"}\n")
	out := preproc.Project(src).Source

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	lines := bytes.Split(out, []byte("\n"))
	if !bytes.Equal(lines[1], []byte("    sizeof(void);")) {
		t.Errorf("typeid(void) not rewritten to sizeof(void): %q", lines[1])
	}
	if !bytes.Equal(lines[2], []byte("    sizeof(SomeType);")) {
		t.Errorf("typeid(SomeType) not rewritten to sizeof(SomeType): %q", lines[2])
	}
	// 非调用形式：`typeid` 后无 '(' 时保持原字节。
	if !bytes.Equal(lines[3], []byte("    int typeid;")) {
		t.Errorf("non-call `typeid` must not be rewritten: %q", lines[3])
	}
	if bytes.Contains(out, []byte("typeid(")) {
		t.Errorf("all `typeid(` call forms should be rewritten: %q", out)
	}
}

// TestProjectNormalizeUsingConversionOperator 回归：`using super::operator bool;`
// 中 operator 与类型名之间的空白改写为 '_'（`operator_bool`），长度不变；
// 普通转换运算符声明 `operator bool() const;` 必须保持原样。
func TestProjectNormalizeUsingConversionOperator(t *testing.T) {
	src := []byte("using super::operator bool;\n" +
		"operator bool() const;\n")
	out := preproc.Project(src).Source

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	lines := bytes.Split(out, []byte("\n"))
	if !bytes.Equal(lines[0], []byte("using super::operator_bool;")) {
		t.Errorf("using conversion operator not rewritten to operator_bool: %q", lines[0])
	}
	if !bytes.Equal(lines[1], []byte("operator bool() const;")) {
		t.Errorf("ordinary conversion operator declaration must be untouched: %q", lines[1])
	}
}

// TestProjectNormalizeQualifiedOperatorCall 回归：语句级显式基类运算符调用
// `Base::operator=(args);`（允许跨行实参）整条语句等长置空（保留换行）；
// 类外定义 `T& X::operator=(const T&) { ... }` 必须逐字节保持原样。
func TestProjectNormalizeQualifiedOperatorCall(t *testing.T) {
	// 语句级调用：整段被置空，仅剩空格与换行。
	src := []byte("void f() {\n" +
		"    function::operator=(\n" +
		"        int x\n" +
		"    );\n" +
		"}\n")
	out := preproc.Project(src).Source

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if got, want := bytes.Count(out, []byte("\n")), bytes.Count(src, []byte("\n")); got != want {
		t.Fatalf("newline count changed: %d -> %d", want, got)
	}
	lines := bytes.Split(out, []byte("\n"))
	if !bytes.Equal(lines[0], []byte("void f() {")) {
		t.Errorf("surrounding statement altered: %q", lines[0])
	}
	if !bytes.Equal(lines[4], []byte("}")) {
		t.Errorf("closing brace altered: %q", lines[4])
	}
	// 语句体三行（实参跨行）应只剩空白。
	for i := 1; i <= 3; i++ {
		if len(bytes.TrimSpace(lines[i])) != 0 {
			t.Errorf("qualified operator= statement line %d not blanked: %q", i, lines[i])
		}
	}
	if bytes.Contains(out, []byte("operator=")) || bytes.Contains(out, []byte("function")) {
		t.Errorf("qualified operator= call should be fully blanked, got %q", out)
	}

	// 类外定义：逐字节不变。
	def := []byte("T& X::operator=(const T&) { return *this; }\n")
	defOut := preproc.Project(def).Source
	if !bytes.Equal(defOut, def) {
		t.Errorf("class-external operator= definition must be byte-identical:\n got %q\nwant %q", defOut, def)
	}

	// 边界：`operator==` 比较调用不属于赋值运算符，不得被置空。
	cmp := []byte("function::operator==(a);\n")
	cmpOut := preproc.Project(cmp).Source
	if !bytes.Equal(cmpOut, cmp) {
		t.Errorf("`operator==` comparison must not be blanked:\n got %q\nwant %q", cmpOut, cmp)
	}
}

// TestNormalizeGlobalFunctionMacroNotLeaked 验证实现文件内的普通小写函数式宏
// （如 `#define swap(a,i,j)`）不会被项目级宏并集套到无关文件，把同名真实
// 方法/调用当成宏调用置空。
func TestNormalizeGlobalFunctionMacroNotLeaked(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_global_function_macro")
	def := filepath.Join(dir, "def.cpp")
	use := filepath.Join(dir, "use.cpp")
	idx := preproc.BuildMacroIndex(dir, []string{def, use})

	if _, ok := idx.ForFile(def)["swap"]; !ok {
		t.Fatalf("macro must stay visible in its defining translation unit")
	}

	src, err := os.ReadFile(use)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(use), idx.Global())
	if got, want := bytes.Count(out, []byte("swap")), bytes.Count(src, []byte("swap")); got != want {
		t.Errorf("unrelated file lost swap identifiers: got %d, want %d\n%s", got, want, out)
	}
	if !bytes.Contains(out, []byte("void swap(Buffer")) {
		t.Errorf("method declaration mangled:\n%s", out)
	}
}

// TestNormalizeVaArgsPassthroughMacro 验证展开体恰为 `__VA_ARGS__` 的透传宏
// （如 `#define DEPRECATED_MSG(message, ...) __VA_ARGS__`）只保留可变实参：
// 宏名/括号/具名实参置空后，声明仍能被正常解析；否则未展开的宏调用会让
// 整个类/函数体判为 ERROR，类元素与成员归属丢失。
func TestNormalizeVaArgsPassthroughMacro(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "normalize_va_args_passthrough")
	file := filepath.Join(dir, "input.cpp")
	idx := preproc.BuildMacroIndex(dir, []string{file})
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(file), idx.Global())
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	code := stripDefineLines(out)
	for _, bad := range []string{"DEPRECATED_MSG("} {
		if bytes.Contains(code, []byte(bad)) {
			t.Errorf("passthrough macro wrapper should be removed: %q", bad)
		}
	}
	for _, want := range []string{"void legacy(void)", "int value = 0", "class Legacy"} {
		if !bytes.Contains(code, []byte(want)) {
			t.Errorf("variadic argument lost, missing %q:\n%s", want, out)
		}
	}
	parser := sitter.NewParser()
	if err := parser.SetLanguage(sitter.NewLanguage(treeSitterCpp.Language())); err != nil {
		t.Fatalf("set C++ language: %v", err)
	}
	tree := parser.Parse(out, nil)
	if nerr := countPreprocParseErrors(tree.RootNode()); nerr != 0 {
		t.Fatalf("normalized source still has %d parse errors:\n%s", nerr, out)
	}
}

// TestOperatorAssignMultilineReturnType 回归：返回类型写在上一行的
// `operator=(const char* value) {` 是函数定义，不能按「语句首 operator= 调用」
// 改写为 `*this   =`。只有真正的表达式调用 `operator=(rhs);` 才改写。
func TestOperatorAssignMultilineReturnType(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/operator_assign_multiline_return/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)
	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if !bytes.Contains(out, []byte("operator=(const char *value)")) {
		t.Errorf("operator= definition must be preserved:\n%s", out)
	}
	if bytes.Contains(out, []byte("*this   =")) {
		t.Errorf("operator= definition wrongly rewritten as *this =:\n%s", out)
	}
}

// TestNormalizeVaArgsPassthroughEdges 覆盖透传宏的形态矩阵：
// 无具名参数 / 1 个 / 2 个具名参数、实参含嵌套逗号与字符串逗号、跨行调用、
// 零可变实参、展开体末尾带分号。
func TestNormalizeVaArgsPassthroughEdges(t *testing.T) {
	file := filepath.Join(testsupport.TestDataDir, "preproc", "macro_passthrough_edges", "input.cpp")
	dir := filepath.Dir(file)
	idx := preproc.BuildMacroIndex(dir, []string{file})
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(file), idx.Global())
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	code := stripDefineLines(out)
	for _, bad := range []string{"KEEP_ALL(", "KEEP_LAST(", "KEEP_AFTER_TWO(", "DECL_SEMI("} {
		if bytes.Contains(code, []byte(bad)) {
			t.Errorf("passthrough wrapper should be removed: %q\n%s", bad, out)
		}
	}
	wants := []string{
		"void legacy(int a, int b)",
		"int x = 0",
		"int y = 1",
		"int z = 3",
		"std::pair<int, int> p = {1, 2}",
		"int multi = 4",
		"int q = 5",
	}
	for _, want := range wants {
		if !bytes.Contains(code, []byte(want)) {
			t.Errorf("variadic argument lost, missing %q:\n%s", want, out)
		}
	}
	parser := sitter.NewParser()
	if err := parser.SetLanguage(sitter.NewLanguage(treeSitterCpp.Language())); err != nil {
		t.Fatalf("set C++ language: %v", err)
	}
	tree := parser.Parse(out, nil)
	if nerr := countPreprocParseErrors(tree.RootNode()); nerr != 0 {
		t.Fatalf("normalized source still has %d parse errors:\n%s", nerr, out)
	}
}

// TestOperatorAssignDeclForms 覆盖行首 operator= 的声明形态：多行返回类型后的
// 纯声明、noexcept、= delete、= default 必须保留；真正的方法内调用仍改写为
// `*this =`。
func TestOperatorAssignDeclForms(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/operator_assign_decl_forms/input.cpp")
	out := preproc.NormalizeMacrosWith(src, nil, nil)
	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	for _, want := range []string{
		"operator=(const char *value)",
		"operator=(const S &other) noexcept",
		"operator=(const Param &other) = delete",
		"operator=(Param &&other) = default",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("operator= declaration form mangled, missing %q:\n%s", want, out)
		}
	}
	if got := bytes.Count(out, []byte("*this   =")); got != 3 {
		t.Errorf("want 3 call rewrites, got %d:\n%s", got, out)
	}
	if bytes.Contains(out, []byte("*this   =(const")) || bytes.Contains(out, []byte("*this   =(Param")) {
		t.Errorf("declaration wrongly rewritten as call:\n%s", out)
	}
	// `= delete` / `= default` 的引用形参写法本身是 tree-sitter-cpp 的语法边界，
	// 这里只断言改写判定正确，不要求整段 ERROR-free。
}

// TestGlobalUppercaseFunctionMacroStillShared 回归：项目级并集只排除「含小写
// 字母」的函数式宏；`SWAP`/`REQUIRE` 这类全大写（可无下划线）函数宏仍应作为
// 跨文件公共宏在未 include 定义文件的 TU 中生效。
func TestGlobalUppercaseFunctionMacroStillShared(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "global_uppercase_function_macro")
	def := filepath.Join(dir, "def.cpp")
	use := filepath.Join(dir, "use.cpp")
	idx := preproc.BuildMacroIndex(dir, []string{def, use})
	if _, ok := idx.ForFile(use)["SWAP"]; ok {
		t.Fatalf("use.cpp must not see SWAP in its own TU")
	}
	if _, ok := idx.Global()["SWAP"]; !ok {
		t.Fatalf("uppercase function macro must be in project-wide union")
	}
	src, err := os.ReadFile(use)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(use), idx.Global())
	if bytes.Contains(out, []byte("SWAP")) {
		t.Errorf("uppercase function macro should still be applied globally:\n%s", out)
	}
}

// TestAllCapsFunctionNamesNotTreatedAsTypeMacros 全大写函数名（FPS/GCD/LCM）
// 与「类型产出宏 NAME(...) 声明符」形态相同，不能把函数声明的 `()` 当作
// 宏实参置空，否则函数退化为缺失元素/无签名 QN。类型宏仍应只置空实参。
func TestAllCapsFunctionNamesNotTreatedAsTypeMacros(t *testing.T) {
	file := filepath.Join(testsupport.TestDataDir, "preproc", "allcaps_function_names", "input.cpp")
	idx := preproc.BuildMacroIndex(filepath.Dir(file), []string{file})
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(file), idx.Global())
	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	code := stripDefineLines(out)
	for _, want := range []string{
		"int32 FPS() noexcept;",
		"int GCD(int a, int b);",
		"void LCM() const;",
		"void FLAG() const;",
		"void OVERRIDE_LIKE() noexcept;",
		"virtual void PURE() = 0;",
		"int DATA();",
		"void DELETED() = delete;",
	} {
		if !bytes.Contains(code, []byte(want)) {
			t.Errorf("all-caps function declaration mangled, missing %q:\n%s", want, out)
		}
	}
	// 类型产出宏仍只置空实参。
	for _, bad := range []string{"vec_of(", "TYPE_OF("} {
		if bytes.Contains(code, []byte(bad)) {
			t.Errorf("type macro args should still be blanked: %q\n%s", bad, out)
		}
	}
}

// TestFunctionDeclaratorSuffixes 穷举函数声明符 `)` 之后的后缀形态：
// 异常说明（throw/宏）、GCC 属性、override/final、引用限定、requires、
// 尾置返回、纯虚/delete/default、全大写构造/析构，均不得置空参数。
// 同时确认类型产出宏的各类声明符仍只置空实参。
func TestFunctionDeclaratorSuffixes(t *testing.T) {
	file := filepath.Join(testsupport.TestDataDir, "preproc", "function_declarator_suffixes", "input.cpp")
	idx := preproc.BuildMacroIndex(filepath.Dir(file), []string{file})
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(file), idx.Global())
	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	code := stripDefineLines(out)
	for _, want := range []string{
		"int A() noexcept;",
		"int B() throw();",
		// 后缀属性/后缀宏本身可置空，但函数名与参数必须保留。
		"int C()",
		"int D()",
		"auto E() -> int;",
		"void F() requires true;",
		"void K() const;",
		"void L() override;",
		"void M() = 0;",
		"void N() = delete;",
		"void O() = default;",
		"void P() &;",
		"void Q() && noexcept;",
		"void R()",
		"FOO();",
		"~FOO();",
		"void BAZ() final;",
		"static int SFOO();",
		"inline int IFOO() noexcept;",
		"constexpr int CFOO2() noexcept;",
		"virtual void VFOO() const = 0;",
		"void FOO::BAR() const",
		"int MULTI(int a,",
		"int G(int (*cb)(int));",
		"void (*FP(int))(int);",
		"A();",
		"D();",
	} {
		if !bytes.Contains(code, []byte(want)) {
			t.Errorf("function declarator suffix mangled, missing %q:\n%s", want, out)
		}
	}
	// 类型产出宏仍只置空实参（声明符保留）。
	for _, want := range []string{
		"w;",
		"const *p;",
		"&r;",
		"&&rr;",
		"arr[3];",
		"::nested n;",
		"(*fp)(int);",
	} {
		if !bytes.Contains(code, []byte(want)) {
			t.Errorf("type macro declarator should keep args blanked, missing %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"vec_of(", "TYPE_OF("} {
		if bytes.Contains(code, []byte(bad)) {
			t.Errorf("type macro args should still be blanked: %q\n%s", bad, out)
		}
	}
}

// TestControlKeywordMacroMatrix 穷举「控制/断言关键字 + 宏 + (…)」的各形态：
// 宏名必须等长置空、条件表达式必须保留，否则会留下无条件的裸关键字，
// 使 tree-sitter 级联 ERROR 吞掉后续作用域。覆盖 if/else if/while/do-while/
// switch/for/static_assert/catch/alignas、关键字与宏之间的块注释/行注释、
// 宏种类（空、constexpr、函数式、别名链）以及真实 constexpr/consteval 关键字。
func TestControlKeywordMacroMatrix(t *testing.T) {
	empty := map[string]preproc.MacroInfo{"SC_M": {Name: "SC_M", Kind: preproc.MacroObject}}
	constexpr := map[string]preproc.MacroInfo{"SC_M": {Name: "SC_M", Kind: preproc.MacroObject, Body: "constexpr"}}
	fn := map[string]preproc.MacroInfo{"SC_M": {Name: "SC_M", Kind: preproc.MacroFunction}}
	alias := map[string]preproc.MacroInfo{
		"SC_A": {Name: "SC_A", Kind: preproc.MacroObject, Body: "SC_B"},
		"SC_B": {Name: "SC_B", Kind: preproc.MacroObject},
	}

	cases := []struct {
		name   string
		src    string
		macros map[string]preproc.MacroInfo
		keep   string // 必须保留的条件/实参片段
		absent string // 必须消失的宏名片段
	}{
		{"if", "void f(int x){\n    if SC_M(x) { }\n}\n", empty, "(x)", "SC_M"},
		{"else-if", "void f(int x){\n    if (x) { } else if SC_M(x) { }\n}\n", empty, "(x)", "SC_M"},
		{"while", "void f(int x){\n    while SC_M(x) { break; }\n}\n", empty, "(x)", "SC_M"},
		{"do-while", "void f(int x){\n    do { } while SC_M(x);\n}\n", empty, "(x)", "SC_M"},
		{"switch", "void f(int x){\n    switch SC_M(x) { default: break; }\n}\n", empty, "(x)", "SC_M"},
		{"for", "void f(){\n    for SC_M(int i = 0; i < 3; ++i) { }\n}\n", empty, "(int i = 0; i < 3; ++i)", "SC_M"},
		{"static_assert", "void f(){\n    static_assert SC_M(1 > 0, \"m\");\n}\n", empty, "(1 > 0, \"m\")", "SC_M"},
		{"catch", "void f(){\n    try { } catch SC_M(e) { }\n}\n", empty, "(e)", "SC_M"},
		{"alignas", "struct S {\n    alignas SC_M(16) int x;\n};\n", empty, "(16)", "SC_M"},
		{"constexpr-macro", "void f(int x){\n    if SC_M(x) { }\n}\n", constexpr, "(x)", "SC_M"},
		{"function-macro", "void f(int x){\n    if SC_M(x) { }\n}\n", fn, "(x)", "SC_M"},
		{"alias-chain", "void f(int x){\n    if SC_A(x) { }\n}\n", alias, "(x)", "SC_A"},
		{"block-comment-between", "void f(int x){\n    if /* c */ SC_M (x) { }\n}\n", empty, "(x)", "SC_M"},
		{"line-comment-between", "void f(int x){\n    if // c\n    SC_M(x) { }\n}\n", empty, "(x)", "SC_M"},
		{"crossline-block-comment", "void f(int x){\n    if /* c\n    */ SC_M(x) { }\n}\n", empty, "(x)", "SC_M"},
		{"tabs", "void f(int x){\n    if\tSC_M\t(x) { }\n}\n", empty, "(x)", "SC_M"},
		{"paren-next-line", "void f(int x){\n    if SC_M\n        (x) { }\n}\n", empty, "(x)", "SC_M"},
		{"nested", "void f(int a, int b){\n    if (a) if SC_M(b) { }\n}\n", empty, "(b)", "SC_M"},
		{"lambda", "void f(){\n    auto g = [](int x){ if SC_M(x > 0) { } };\n}\n", empty, "(x > 0)", "SC_M"},
	}
	for _, c := range cases {
		out := preproc.NormalizeMacrosWith([]byte(c.src), c.macros, c.macros)
		if len(out) != len(c.src) {
			t.Errorf("[%s] length changed: %d -> %d", c.name, len(c.src), len(out))
		}
		if c.absent != "" && bytes.Contains(out, []byte(c.absent)) {
			t.Errorf("[%s] macro name %q should be blanked: %q", c.name, c.absent, out)
		}
		if c.keep != "" && !bytes.Contains(out, []byte(c.keep)) {
			t.Errorf("[%s] condition %q must be preserved: %q", c.name, c.keep, out)
		}
	}

	// 真实关键字与 skip 区域必须原样保留（不得被当作宏置空）。
	preserve := []string{
		"if constexpr (sizeof(T) > 0) { }",
		"// if SC_M(x) keep comment",
		`"if SC_M(x) keep string"`,
		"#if defined(SC_M)",
	}
	for _, p := range preserve {
		src := "void f(){\n    " + p + "\n}\n"
		out := preproc.NormalizeMacrosWith([]byte(src), empty, empty)
		if !bytes.Contains(out, []byte(p)) {
			t.Errorf("preserve form %q changed: %q", p, out)
		}
	}

	// `if consteval` 由 normalizeConstevalIf 改写为 `if (1)`，不得被当作宏置空。
	consteval := preproc.NormalizeMacrosWith([]byte("void f(){\n    if consteval { }\n}\n"), empty, empty)
	if !bytes.Contains(consteval, []byte("if (1)")) {
		t.Errorf("`if consteval` should become `if (1)`: %q", consteval)
	}
}

// TestTypenameFunctionalCastMatrix 覆盖「表达式位置依赖类型函数式构造」中的
// `typename` 等长置空（normalizeTypenameFunctionalCast）：
//   - 正值：`typename X<...>(...)` / `typename X::Y(...)` 出现在函数实参、
//     多行嵌套模板实参、`::template` 链时应置空外层 typename，保留内层 typename；
//   - 负值：声明/基类/using/返回类型/模板形参里的 typename 必须原样保留；
//   - 不变式：改写保持字节长度不变。
func TestTypenameFunctionalCastMatrix(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		absent  []string
		present []string
	}{
		{
			name:    "单行实参函数式构造",
			src:     "void f(){ priv(other, typename conj<K, E>()); }\n",
			absent:  []string{"typename conj"},
			present: []string{"conj<K, E>()", "priv(other,"},
		},
		{
			name:    "多行嵌套模板实参",
			src:     "void f(){ priv\n(\n other,\n typename conj\n <\n typename std::is_nothrow<K>,\n typename std::is_nothrow<E>\n >()\n); }\n",
			absent:  []string{"typename conj"},
			present: []string{"conj", "typename std::is_nothrow<K>", "typename std::is_nothrow<E>"},
		},
		{
			name:    "非模板限定名构造",
			src:     "void f(){ g(typename T::type()); }\n",
			absent:  []string{"typename T::type"},
			present: []string{"T::type()"},
		},
		{
			name:    "template 关键字链",
			src:     "void f(){ g(typename A::template rebind<B>()); }\n",
			absent:  []string{"typename A::template"},
			present: []string{"A::template rebind<B>()"},
		},
		{
			// 模板实参可出现在限定名中间：`std::iterator_traits<It>::iterator_category`。
			name:    "中间段模板实参",
			src:     "void f(){ g(typename std::iterator_traits<It>::iterator_category()); }\n",
			absent:  []string{"typename std::iterator_traits"},
			present: []string{"std::iterator_traits<It>::iterator_category()"},
		},
		{
			name:    "负值-声明保留",
			src:     "typename T::type v;\n",
			present: []string{"typename T::type v;"},
		},
		{
			name:    "负值-模板形参保留",
			src:     "template <typename T> void f();\n",
			present: []string{"template <typename T>"},
		},
		{
			name:    "负值-using 保留",
			src:     "using X = typename T::type;\n",
			present: []string{"typename T::type"},
		},
		{
			name:    "基类说明符花括号前",
			src:     "struct D : typename T::base { };\n",
			absent:  []string{"typename T::base"},
			present: []string{"T::base { }"},
		},
		{
			name:    "负值-返回类型保留",
			src:     "typename T::type f();\n",
			present: []string{"typename T::type f();"},
		},
		{
			name:    "负值-字符串与注释保留",
			src:     "// typename conj<K>()\nconst char* s = \"typename conj<K>()\";\n",
			present: []string{"// typename conj<K>()", `"typename conj<K>()"`},
		},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			src := []byte(c.src)
			out := preproc.NormalizeMacrosWith(src, nil, nil)
			if len(out) != len(src) {
				t.Fatalf("length changed: %d -> %d", len(src), len(out))
			}
			for _, bad := range c.absent {
				if bytes.Contains(out, []byte(bad)) {
					t.Errorf("fragment %q should be blanked: %q", bad, out)
				}
			}
			for _, want := range c.present {
				if !bytes.Contains(out, []byte(want)) {
					t.Errorf("fragment %q lost: %q", want, out)
				}
			}
		})
	}
}

// TestMultilineSyntaxFixupsMatrix 穷举「关键字/宏与操作数之间隔着换行、空行或
// 注释」的形态。这些形态此前由逐行规则处理，跨行时静默失效并让整段声明变成
// tree-sitter ERROR：
//   - `if\nconsteval` / `if !\nconsteval` / 中间夹注释；
//   - `if` 与守卫宏之间夹空行、单行注释、多行块注释；
//   - `extern\ntemplate class X<int>;`；
//   - 表达式位置 `typename X<(N > 0)>()` / `typename X<decltype(a > b)>()`：
//     模板实参内的 `>` 是关系运算符，不能提前闭合 angle。
//
// 每个用例同时断言等长与「归一化后可被 tree-sitter 无 ERROR 解析」。
func TestMultilineSyntaxFixupsMatrix(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		absent  []string
		present []string
	}{
		{
			name:    "consteval 换行",
			src:     "void f() { if\nconsteval { g(); } }\n",
			absent:  []string{"consteval"},
			present: []string{"if\n(1)"},
		},
		{
			name:    "consteval 取反换行",
			src:     "void f() { if !\nconsteval { g(); } }\n",
			absent:  []string{"consteval"},
			present: []string{"(!(1))"},
		},
		{
			name:    "consteval 跨行注释",
			src:     "void f() { if /* c\nc */ !\n/* d */consteval { g(); } }\n",
			absent:  []string{"consteval"},
			present: []string{"(!(1))"},
		},
		{
			name:    "控制宏跨空行",
			src:     "#define M(x) (x)\nvoid f() {\nif\n\nM (1) { g(); }\n}\n",
			absent:  []string{"M (1)"},
			present: []string{"(1) { g(); }"},
		},
		{
			name:    "控制宏跨多行行注释",
			src:     "#define M(x) (x)\nvoid f() {\nif\n// a\n// b\nM (1) { g(); }\n}\n",
			absent:  []string{"M (1)"},
			present: []string{"if\n// a\n// b\n"},
		},
		{
			name:    "控制宏跨多行块注释",
			src:     "#define M(x) (x)\nvoid f() {\nif /* a\nb\nc */ M (1) { g(); }\n}\n",
			absent:  []string{"M (1)"},
			present: []string{"c */   (1)"},
		},
		{
			name:    "extern template 换行",
			src:     "template <class T> class X {};\nextern\ntemplate class X<int>;\n",
			absent:  []string{"extern\ntemplate"},
			present: []string{"template class X<int>"},
		},
		{
			name:    "extern template 跨注释",
			src:     "template <class T> class X {};\nextern /* c\nc */ template class X<int>;\n",
			absent:  []string{"extern /*"},
			present: []string{"template class X<int>"},
		},
		{
			name:    "typename 实参内关系运算符",
			src:     "struct X {};\nvoid f() { g(typename X<(1>0)>()); }\n",
			absent:  []string{"typename X"},
			present: []string{"X<(1>0)>()"},
		},
		{
			name:    "typename decltype 内关系运算符",
			src:     "struct X {};\nvoid f() { g(typename X<decltype(1 > 0)>()); }\n",
			absent:  []string{"typename X"},
			present: []string{"X<decltype(1 > 0)>()"},
		},
		{
			name:    "负值-if constexpr 保留",
			src:     "void f() { if constexpr (true) { g(); } }\n",
			present: []string{"if constexpr (true)"},
		},
		{
			name:    "负值-extern C 保留",
			src:     "extern \"C\" { void f(); }\n",
			present: []string{"extern \"C\""},
		},
		{
			name:    "负值-extern 变量保留",
			src:     "extern int g;\n",
			present: []string{"extern int g;"},
		},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			src := []byte(c.src)
			out := preproc.NormalizeMacrosWith(src, nil, nil)
			if len(out) != len(src) {
				t.Fatalf("length changed: %d -> %d\n%s", len(src), len(out), out)
			}
			for _, bad := range c.absent {
				if bytes.Contains(out, []byte(bad)) {
					t.Errorf("fragment %q should be blanked:\n%s", bad, out)
				}
			}
			for _, want := range c.present {
				if !bytes.Contains(out, []byte(want)) {
					t.Errorf("fragment %q lost:\n%s", want, out)
				}
			}
			parser := sitter.NewParser()
			if err := parser.SetLanguage(sitter.NewLanguage(treeSitterCpp.Language())); err != nil {
				t.Fatalf("set C++ language: %v", err)
			}
			tree := parser.Parse(out, nil)
			// 只统计真实 ERROR 节点：extern template 的显式实例化在
			// tree-sitter-cpp 中会补一个零宽 missing identifier（语法容许的
			// 不完整节点），不属于本次要消除的级联 ERROR。
			if nerr := countPreprocErrorNodes(tree.RootNode()); nerr != 0 {
				t.Fatalf("normalized source still has %d ERROR nodes:\n%s", nerr, out)
			}
		})
	}
}

// countPreprocErrorNodes 只统计 ERROR/IsError 节点（不含 IsMissing）。
func countPreprocErrorNodes(n *sitter.Node) int {
	if n == nil {
		return 0
	}
	count := 0
	if n.IsError() || n.Kind() == "ERROR" {
		count++
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		count += countPreprocErrorNodes(n.Child(i))
	}
	return count
}
