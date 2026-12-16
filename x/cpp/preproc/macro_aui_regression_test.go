package preproc

import (
	"bytes"
	"strings"
	"testing"
)

// TestTypeMacroBeforeFinalKeyword 回归：类型注解宏位于 class 关键字与类型名之间，
// 且类名后跟 final 上下文关键字时（`class API_AUI_CORE AByteBuffer final {`），
// 宏名仍被等长置空，class 关键字、类名与 final 均保留。
func TestTypeMacroBeforeFinalKeyword(t *testing.T) {
	src := []byte("class API_AUI_CORE AByteBuffer final {\n};\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	macros := map[string]MacroInfo{
		"GLM_FUNC_QUALIFIER": {
			Name:  "GLM_FUNC_QUALIFIER",
			Kind:  MacroObject,
			Body:  "GLM_CUDA_FUNC_DEF GLM_INLINE",
			Shape: ShapeOther,
		},
		"GLM_CUDA_FUNC_DEF": {
			Name:  "GLM_CUDA_FUNC_DEF",
			Kind:  MacroObject,
			Body:  "",
			Shape: ShapeEmpty,
		},
		"GLM_INLINE": {
			Name:  "GLM_INLINE",
			Kind:  MacroObject,
			Body:  "inline",
			Shape: ShapeAttribute,
		},
	}
	src := []byte("#define GLM_FUNC_QUALIFIER GLM_CUDA_FUNC_DEF GLM_INLINE\n" +
		"GLM_FUNC_QUALIFIER T f(int x);\n")
	out := NormalizeMacrosWith(src, macros, nil)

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
	macros := map[string]MacroInfo{
		"signals": {
			Name:  "signals",
			Kind:  MacroObject,
			Body:  "public",
			Shape: ShapeOther,
		},
	}
	src := []byte("#define signals public\nsignals:\n")
	out := NormalizeMacrosWith(src, macros, nil)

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
	src := []byte("emit this->changed();\n" +
		"Q_EMIT valueChanged(1);\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
			out := NormalizeMacrosWith([]byte(c.src), nil, nil)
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
	src := []byte("operator=(rhs);\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("typename Parent::value_type(x);\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	macros := map[string]MacroInfo{
		"AUI_DEFER": {
			Name:  "AUI_DEFER",
			Kind:  MacroObject,
			Body:  "ARaiiHelper AUI_PP_CAT(x, __LINE__) = [&]",
			Shape: ShapeOther,
		},
	}
	src := []byte("#define AUI_DEFER ARaiiHelper AUI_PP_CAT(x, __LINE__) = [&]\n" +
		"void f() {\n" +
		"  AUI_DEFER {\n" +
		"    g();\n" +
		"  };\n" +
		"}\n")
	out := NormalizeMacrosWith(src, macros, nil)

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
// （`convertible Return = void, convertible... Args`）中的概念名被等长改写为
// `typename`，形参名/默认值/包展开保留，输出长度不变。
func TestConceptConstrainedTemplateParams(t *testing.T) {
	src := []byte("template <convertible Return = void, convertible... Args>\nvoid f(Return, Args...);\n")
	out := NormalizeMacrosWith(src, nil, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("convertible")) {
		t.Errorf("concept name should be rewritten to typename: %q", out)
	}
	for _, want := range []string{"typename", "Return = void", "Args", "void f(Return, Args...);"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost after concept rewrite: %q", want, out)
		}
	}
}

// TestUnknownStatementMacroMemberChain 回归：本文件不可见的全大写语句宏后跟
// 「标识符 + 成员链」（`ASSERT_OK mDirectSound->play();`），宏名被等长置空，
// 成员链表达式保留。
func TestUnknownStatementMacroMemberChain(t *testing.T) {
	src := []byte("ASSERT_OK mDirectSound->play();\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
		macros := map[string]MacroInfo{
			"float": {Kind: MacroObject, Body: "sqlite_int64"},
		}
		src := []byte("class A {\npublic:\n  float operator()(float x) { return x; }\n};\n")
		out := NormalizeMacrosWith(src, macros, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 已知且非属性的真实类型宏 `float` 位于 operator 之前时必须保留。
		if !bytes.Contains(out, []byte("float operator()")) {
			t.Errorf("known type macro `float` before operator must be preserved: %q", out)
		}
	})

	t.Run("blanks-attribute-macro", func(t *testing.T) {
		macros := map[string]MacroInfo{
			"PUGIXML_FUNCTION": {Kind: MacroObject, Body: "", Shape: ShapeEmpty},
		}
		src := []byte("bool PUGIXML_FUNCTION operator&&(const A& a, const A& b) { return false; }\n")
		out := NormalizeMacrosWith(src, macros, nil)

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
		src := []byte("ULONG_PTR W::nextKey() noexcept { return 1; }\n")
		out := NormalizeMacrosWith(src, nil, nil)

		if len(out) != len(src) {
			t.Fatalf("length changed: %d -> %d", len(src), len(out))
		}
		// 未知返回类型宏后直接是 `W::nextKey(`：保留宏，返回类型不丢。
		if !bytes.Contains(out, []byte("ULONG_PTR W::nextKey()")) {
			t.Errorf("return-type macro before qualified declarator must be preserved: %q", out)
		}
	})

	t.Run("blanks-macro-before-type-and-qualified-declarator", func(t *testing.T) {
		src := []byte("PUGI__FN xml_attribute xml_node::append_attribute(const char* name) {}\n")
		out := NormalizeMacrosWith(src, nil, nil)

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
		macros := map[string]MacroInfo{
			"setBinaryMode": {Kind: MacroFunction, Body: "", Shape: ShapeEmpty},
		}
		src := []byte("#if defined(WIN32)\n" +
			"static void setBinaryMode(FILE *file, int isOutput){\n" +
			"  if( isOutput ) fflush(file);\n" +
			"}\n" +
			"#else\n" +
			"# define setBinaryMode(X,Y)\n" +
			"#endif\n")
		out := NormalizeMacrosWith(src, macros, nil)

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
		macros := map[string]MacroInfo{
			"invalidateIncrblobCursors": {Kind: MacroFunction, Body: "", Shape: ShapeEmpty},
		}
		src := []byte("static void invalidateIncrblobCursors(\n" +
			"  Btree *p,\n" +
			"  int x\n" +
			"){\n" +
			"  p->x = x;\n" +
			"}\n")
		out := NormalizeMacrosWith(src, macros, nil)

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
		macros := map[string]MacroInfo{
			"CASABLANCA_DEPRECATED": {Kind: MacroFunction, Body: "", Shape: ShapeEmpty},
		}
		src := []byte(`CASABLANCA_DEPRECATED("x") void f();` + "\n")
		out := NormalizeMacrosWith(src, macros, nil)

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
