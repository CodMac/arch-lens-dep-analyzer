package preproc

import (
	"bytes"
	"testing"
)

// TestNormalizeSyntaxKeywordsExternTemplate 回归：显式实例化声明 `extern template`
// 中的 `extern` 被等长置空，`template` 之后的函数/类声明仍完整保留。
func TestNormalizeSyntaxKeywordsExternTemplate(t *testing.T) {
	src := []byte("extern template void f<int>(int);\n" +
		"extern template class Foo<int>;\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("using typename Base::T;\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("void f(int* __restrict p);\n" +
		"void g(char* __restrict__ q);\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("class [[maybe_unused]] X {};\n" +
		"void f([[maybe_unused]] int a);\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("result_type(min)() const;\n" +
		"result_type(max)() const;\n" +
		"result_type(lowest)() const;\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("void f(int a = {});\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("void g(std::vector<int>* = nullptr);\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
			out := NormalizeMacrosWith([]byte(c.src), nil, nil)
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
	macros := map[string]MacroInfo{
		"ABSL_DEPRECATE_AND_INLINE": {
			Name:  "ABSL_DEPRECATE_AND_INLINE",
			Kind:  MacroFunction,
			Body:  "[[deprecated]] ABSL_REFACTOR_INLINE",
			Shape: ShapeOther,
		},
		"ABSL_REFACTOR_INLINE": {
			Name:  "ABSL_REFACTOR_INLINE",
			Kind:  MacroObject,
			Body:  "inline",
			Shape: ShapeAttribute,
		},
	}
	src := []byte("ABSL_DEPRECATE_AND_INLINE() void f() {}\n")
	out := NormalizeMacrosWith(src, macros, nil)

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
	macros := map[string]MacroInfo{
		"ABSL_FLAG": {
			Name:  "ABSL_FLAG",
			Kind:  MacroFunction,
			Body:  "absl::Flag",
			Shape: ShapeOther,
		},
		"GET_PTR": {
			Name:  "GET_PTR",
			Kind:  MacroFunction,
			Body:  "ptr",
			Shape: ShapeOther,
		},
	}

	t.Run("dot-chain-not-blanked", func(t *testing.T) {
		src := []byte("ABSL_FLAG(int, foo, 0, \"d\")\n    .OnUpdate();\n")
		out := NormalizeMacrosWith(src, macros, nil)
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
		src := []byte("GET_PTR(1)\n    ->method();\n")
		out := NormalizeMacrosWith(src, macros, nil)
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
		src := []byte("GTEST_DISABLE_MSC_WARNINGS_PUSH_(4180)\n")
		out := NormalizeMacrosWith(src, nil, nil)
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
	src := []byte("cout << \"Error \" __FILE__ \"(\" << line << \"): \" << message;\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("int n = __LINE__;\nint c = __COLUMN__;\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("const char* f = \"__FILE__\"; // __FILE__\n")
	out := NormalizeMacros(src)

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
	src := []byte("return __func__;\nreturn __FUNCTION__;\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
	src := []byte("const char* f = __FILE__ __LINE__ __func__;\n" +
		"const char* g = __DATE__ __TIME__ __TIMESTAMP__ __FUNCTION__ __COLUMN__;\n")
	out := NormalizeMacrosWith(src, nil, nil)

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
