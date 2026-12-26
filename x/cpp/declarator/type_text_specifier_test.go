package declarator

import "testing"

// TestNormalizeTypeTextStripsNonTypeSpecifier 覆盖类型文本中非类型声明说明符的剥离：
// constexpr/consteval/constinit 无论出现在类型节点的哪个位置（tree-sitter 可能把
// `unsigned constexpr` 并入单个 sized_type_specifier）都不得残留在类型文本里。
func TestNormalizeTypeTextStripsNonTypeSpecifier(t *testing.T) {
	cases := map[string]string{
		"unsigned constexpr":           "unsigned",
		"long constexpr":               "long",
		"unsigned long long constexpr": "unsigned long long",
		"signed constexpr":             "signed",
		"short constexpr":              "short",
		"constexpr int":                "int",
		"consteval auto":               "auto",
		"constinit int":                "int",
		"constexpr":                    "",
		// 不受影响的常规类型文本。
		"const char*":   "const char*",
		"unsigned long": "unsigned long",
		"const int":     "const int",
	}
	for in, want := range cases {
		if got := NormalizeTypeText(in); got != want {
			t.Errorf("NormalizeTypeText(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNormalizeTypeTextCanonicalQualifierOrder 覆盖基类型区 cv/原子限定符的书写顺序规范化。
//
// tree-sitter 会把「内置类型 + 后置限定符」（`unsigned const` / `unsigned const volatile`）
// 并入单个 sized_type_specifier 文本，若不规范化，`unsigned const` 与 `const unsigned`
// 会得到不同的签名 QN → 声明/定义不配对、重载与返回类型解析失败。
//
// 保护边界同样要锁死：
//   - 含 `<`（模板实参）或 `(`（函数类型 / decltype）整串不动；
//   - 只在首个 `*`/`&`/`[` 之前的基类型区重排，`T* const` / `T& const` 是指针/引用
//     自身的限定，绝不能前置。
func TestNormalizeTypeTextCanonicalQualifierOrder(t *testing.T) {
	cases := map[string]string{
		// 后置限定符前移。
		"unsigned const":          "const unsigned",
		"unsigned volatile":       "volatile unsigned",
		"unsigned const volatile": "const volatile unsigned",
		"unsigned volatile const": "const volatile unsigned",
		"unsigned long const":     "const unsigned long",
		"unsigned int const":      "const unsigned int",
		"unsigned _Atomic":        "_Atomic unsigned",
		"char const*":             "const char*",
		"unsigned const*":         "const unsigned*",
		"int const[3]":            "const int[3]",
		// 已规范的顺序保持不变。
		"const unsigned":           "const unsigned",
		"volatile unsigned":        "volatile unsigned",
		"const volatile unsigned":  "const volatile unsigned",
		"const char*":              "const char*",
		"const unsigned long long": "const unsigned long long",
		"long long":                "long long",
		"unsigned long":            "unsigned long",
		// 指针/引用自身的限定不前置（在 * / & 之后）。
		"char* const":           "char* const",
		"char* volatile":        "char* volatile",
		"char& const":           "char& const",
		"const char* const":     "const char* const",
		"unsigned const* const": "const unsigned* const",
		// 模板实参 / 函数类型 / decltype 整串不动（限定符可能属于实参或返回类型）。
		"vector<unsigned const>": "vector<unsigned const>",
		"decltype(x)":            "decltype(x)",
		"int (unsigned const)":   "int (unsigned const)",
	}
	for in, want := range cases {
		if got := NormalizeTypeText(in); got != want {
			t.Errorf("NormalizeTypeText(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNormalizeTypeTextCanonicalSpecifierOrder 覆盖内置类型说明符关键字的书写顺序规范化。
//
// C/C++ 允许同一类型多种等价拼写，tree-sitter 按源码原样输出（`long unsigned` 而非
// `unsigned long`）。不规范化会使声明侧与定义侧得到不同签名 QN，破坏 IMPL_LINK 配对。
// 只有非限定词全部是已知内置说明符时才重排，含用户类型 / elaborated 关键字时保持原样。
func TestNormalizeTypeTextCanonicalSpecifierOrder(t *testing.T) {
	cases := map[string]string{
		// 符号性前置。
		"long unsigned":      "unsigned long",
		"long long unsigned": "unsigned long long",
		"int unsigned":       "unsigned int",
		"short unsigned":     "unsigned short",
		"char unsigned":      "unsigned char",
		"short int unsigned": "unsigned short int",
		// 长度前置、基础类型后置。
		"int long":      "long int",
		"double long":   "long double",
		"int long long": "long long int",
		// 规范形式保持不变。
		"unsigned long":        "unsigned long",
		"unsigned long long":   "unsigned long long",
		"unsigned short int":   "unsigned short int",
		"long long int":        "long long int",
		"long double":          "long double",
		"signed long long int": "signed long long int",
		// 与 cv 组合：限定符仍整体前置。
		"long unsigned const": "const unsigned long",
		"unsigned int const":  "const unsigned int",
		// 含用户类型 / elaborated / 限定名时不得重排。
		"Foo unsigned": "Foo unsigned",
		"struct Foo":   "struct Foo",
		"std::size_t":  "std::size_t",
	}
	for in, want := range cases {
		if got := NormalizeTypeText(in); got != want {
			t.Errorf("NormalizeTypeText(%q) = %q, want %q", in, got, want)
		}
	}
}
