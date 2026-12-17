package test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// TestTemplateArgsFunctionType 验证函数类型实参内的逗号不被当作分隔符（GAP-3）。
func TestTemplateArgsFunctionType(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{
			"std::function<void(boost::system::error_code, std::size_t)>",
			[]string{"void(boost::system::error_code, std::size_t)"},
		},
		{
			"std::map<int,std::vector<float>>",
			[]string{"int", "std::vector<float>"},
		},
		{
			"std::function<void (peer_manager::)(const peer, const std::vector<int>)>",
			[]string{"void (peer_manager::)(const peer, const std::vector<int>)"},
		},
	}
	for _, c := range cases {
		if got := helper.TemplateArgs(c.raw); !reflect.DeepEqual(got, c.want) {
			t.Errorf("helper.TemplateArgs(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

// TestBaseTypeNameExpressionType 验证 decltype/declval 等表达式型类型不产出类型名（GAP-2）。
func TestBaseTypeNameExpressionType(t *testing.T) {
	for _, s := range []string{
		"decltype(x)",
		"const decltype(x)&",
		"typename decltype(op())::type",
		"declval<T>()",
		"typeof(x)",
	} {
		if got := helper.BaseTypeName(s); got != "" {
			t.Errorf("helper.BaseTypeName(%q) = %q, want empty", s, got)
		}
	}
	for _, c := range []struct{ raw, want string }{
		{"::std::string", "std::string"},
		{"const ::std::string&", "std::string"},
		{"::std::vector<int>", "std::vector"},
		{"volatile ::std::wstring *", "std::wstring"},
	} {
		if got := helper.BaseTypeName(c.raw); got != c.want {
			t.Errorf("helper.BaseTypeName(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
	if got := helper.BaseTypeName("const std::vector<int>&"); got != "std::vector" {
		t.Errorf("BaseTypeName normal type = %q, want std::vector", got)
	}
}

// TestBaseClassNameNested 验证嵌套基类保留 :: 限定段（不被截断成外层模板）。
func TestBaseClassNameNested(t *testing.T) {
	cases := map[string]string{
		"Base":                    "Base",
		"Params<Dtype>":           "Params",
		"Holder<int>::Callback":   "Holder::Callback",
		"Outer<T>::Inner<U>":      "Outer::Inner",
		"Solver<Dtype>::Callback": "Solver::Callback",
	}
	for raw, want := range cases {
		if got := helper.BaseClassName(raw); got != want {
			t.Errorf("helper.BaseClassName(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestBaseTypeNameFunctionType 验证函数类型/成员函数指针类型不产出类型名。
func TestBaseTypeNameFunctionType(t *testing.T) {
	for _, s := range []string{
		"void ()",
		"void(boost::system::error_code, std::size_t)",
		"void (peer_manager::)(const peer, const std::vector<int>)",
		"int ()",
		"void (*)(int)",
	} {
		if got := helper.BaseTypeName(s); got != "" {
			t.Errorf("helper.BaseTypeName(%q) = %q, want empty", s, got)
		}
	}
}

// TestIsPrimitiveMSVC 验证 MSVC 定宽整数拼写被识别为基本类型。
func TestIsPrimitiveMSVC(t *testing.T) {
	for _, s := range []string{"unsigned __int64", "signed __int32", "unsigned __int16"} {
		if !helper.IsPrimitive(s) {
			t.Errorf("helper.IsPrimitive(%q) = false, want true", s)
		}
	}
	if helper.IsPrimitive("unsigned constexpr") {
		t.Error("helper.IsPrimitive(unsigned constexpr) = true, want false")
	}
}

// TestIsPackExpansion 验证参数包展开识别。
func TestIsPackExpansion(t *testing.T) {
	for _, s := range []string{"Args...", "T...", "Signatures...", " Args... "} {
		if !helper.IsPackExpansion(s) {
			t.Errorf("helper.IsPackExpansion(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"Args", "T", "std::vector"} {
		if helper.IsPackExpansion(s) {
			t.Errorf("helper.IsPackExpansion(%q) = true, want false", s)
		}
	}
}

// TestBaseTypeNameStripsTypename 验证依赖类型前缀 typename 不进入类型 QN。
func TestBaseTypeNameStripsTypename(t *testing.T) {
	cases := map[string]string{
		"typename DynamicBuffer::const_buffers_type":  "DynamicBuffer::const_buffers_type",
		"typename DynamicBuffer::const_buffers_type&": "DynamicBuffer::const_buffers_type",
		"typename net::async_result<Handler>::type":   "net::async_result",
		"const typename T::value_type*":               "T::value_type",
	}
	for raw, want := range cases {
		if got := helper.BaseTypeName(raw); got != want {
			t.Errorf("helper.BaseTypeName(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestIsDependentTemplateType(t *testing.T) {
	for _, s := range []string{
		"Context::template partial",
		"template X<T>::type",
	} {
		if !helper.IsDependentTemplateType(s) {
			t.Errorf("helper.IsDependentTemplateType(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"std::vector", "Context", "ns::Type"} {
		if helper.IsDependentTemplateType(s) {
			t.Errorf("helper.IsDependentTemplateType(%q) = true, want false", s)
		}
	}
}

func TestIsNonTypeTemplateArg(t *testing.T) {
	for _, s := range []string{"N - 1", "1", "true", "nullptr", "N * 2", "1 << 3"} {
		if !helper.IsNonTypeTemplateArg(s) {
			t.Errorf("helper.IsNonTypeTemplateArg(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"int", "std::string", "Foo*", "const char&", "std::vector<int>"} {
		if helper.IsNonTypeTemplateArg(s) {
			t.Errorf("helper.IsNonTypeTemplateArg(%q) = true, want false", s)
		}
	}
}

func TestIsValidQualifiedTypeName(t *testing.T) {
	for _, s := range []string{"Foo", "ns::Foo", "$anon::X", "std::string", "_upb_Arena"} {
		if !helper.IsValidQualifiedTypeName(s) {
			t.Errorf("helper.IsValidQualifiedTypeName(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "_Block)", "_Block)*", "A::", "::A", "a b", "Foo<T>"} {
		if helper.IsValidQualifiedTypeName(s) {
			t.Errorf("helper.IsValidQualifiedTypeName(%q) = true, want false", s)
		}
	}
}

// TestStripTemplateArgsKeepSuffixGreaterEqual 回归：类型文本中出现比较运算符 `>=`
// （如 enable_if_t<(N >= 0), T>）时，`>=` 的 `>` 不得被当作模板右括号，否则模板
// 实参会提前闭合、残片（`= 0`）泄漏进结果。
func TestStripTemplateArgsKeepSuffixGreaterEqual(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{
			"std::enable_if_t<(std::tuple_size_v<T> >= 0), std::piecewise_construct_t>",
			"std::enable_if_t",
		},
		{
			"std::enable_if_t<(N >= 0), int>*",
			"std::enable_if_t*",
		},
	}
	for _, c := range cases {
		got := helper.StripTemplateArgsKeepSuffix(c.raw)
		if strings.Contains(got, "= 0") {
			t.Errorf("helper.StripTemplateArgsKeepSuffix(%q) leaked `= 0`: got %q", c.raw, got)
		}
		if got != c.want {
			t.Errorf("helper.StripTemplateArgsKeepSuffix(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

// TestStripTemplateArgsGreaterEqual 回归：`>=` 不导致 StripTemplateArgs 提前闭合，
// 仍返回首个 `<` 之前的类型前缀（行为一致性保护）。
func TestStripTemplateArgsGreaterEqual(t *testing.T) {
	raw := "std::enable_if_t<(std::tuple_size_v<T> >= 0), std::piecewise_construct_t>"
	if got := helper.StripTemplateArgs(raw); got != "std::enable_if_t" {
		t.Errorf("helper.StripTemplateArgs(%q) = %q, want std::enable_if_t", raw, got)
	}
}

func TestIsFunctionPointerDeclType(t *testing.T) {
	cases := []struct {
		decl string
		want bool
	}{
		{"void (*)(int)", true},
		{"void (CJSON_CDECL *)(size_t)", true},
		{"int (Svc::*)(void)", true},
		{"int (*)[4]", false},
		{"int*", false},
		{"int", false},
	}
	for _, c := range cases {
		if got := helper.IsFunctionPointerDeclType(c.decl); got != c.want {
			t.Errorf("helper.IsFunctionPointerDeclType(%q) = %v, want %v", c.decl, got, c.want)
		}
	}
}

// TestFunctionPointerParamSigTemplateArgs 回归：函数指针签名参数中的模板实参必须被
// 剥离，同时保留其后的 `&`/`*` 后缀。
func TestFunctionPointerParamSigTemplateArgs(t *testing.T) {
	cases := []struct{ decl, params string }{
		{
			"trained_function_type (*)(const void* self, const std::vector<sample_type>& samples, const std::vector<scalar_type>& labels)",
			"(const void*,const std::vector&,const std::vector&)",
		},
		{
			"void (*)(const Blob<Dtype>*)",
			"(const Blob*)",
		},
		{
			"void (*)(int, char*)",
			"(int,char*)",
		},
	}
	for _, c := range cases {
		if got := helper.FunctionPointerParamSig(c.decl); got != c.params {
			t.Errorf("helper.FunctionPointerParamSig(%q) = %q, want %q", c.decl, got, c.params)
		}
	}
}

func TestFunctionPointerSignature(t *testing.T) {
	cases := []struct{ decl, sig, params string }{
		{"void (*)(int)", "void(int)", "(int)"},
		{"void (CJSON_CDECL *)(void *pointer)", "void(void*)", "(void*)"},
		{"void*(CJSON_CDECL *)(size_t size)", "void*(size_t)", "(size_t)"},
		{"int (Svc::*)(const char *name, int n)", "int(const char*,int)", "(const char*,int)"},
	}
	for _, c := range cases {
		if got := helper.FunctionPointerSignature(c.decl); got != c.sig {
			t.Errorf("helper.FunctionPointerSignature(%q) = %q, want %q", c.decl, got, c.sig)
		}
		if got := helper.FunctionPointerParamSig(c.decl); got != c.params {
			t.Errorf("helper.FunctionPointerParamSig(%q) = %q, want %q", c.decl, got, c.params)
		}
	}
}

// TestFunctionPointerSignatureStripsComments 回归：函数指针参数列表中的 `//`
// 行注释与 `/* */` 块注释必须被剥离，不得进入签名（METHOD QN 与 field.signature）。
// 例：`bool(*)( // 说明\n const int&, char* p)` → `bool(const int&,char*)`。
func TestFunctionPointerSignatureStripsComments(t *testing.T) {
	cases := []struct{ decl, sig, params string }{
		{
			"bool(*)( // 说明\n const int&, char* p)",
			"bool(const int&,char*)",
			"(const int&,char*)",
		},
		{
			"void (*)(/* a */ int, /* b */ char*)",
			"void(int,char*)",
			"(int,char*)",
		},
	}
	for _, c := range cases {
		sig := helper.FunctionPointerSignature(c.decl)
		params := helper.FunctionPointerParamSig(c.decl)
		if sig != c.sig {
			t.Errorf("helper.FunctionPointerSignature(%q) = %q, want %q", c.decl, sig, c.sig)
		}
		if params != c.params {
			t.Errorf("helper.FunctionPointerParamSig(%q) = %q, want %q", c.decl, params, c.params)
		}
		for _, text := range []string{sig, params} {
			if strings.Contains(text, "//") || strings.Contains(text, "/*") || strings.Contains(text, "说明") {
				t.Errorf("comment text leaked into signature %q (from %q)", text, c.decl)
			}
		}
	}
}
