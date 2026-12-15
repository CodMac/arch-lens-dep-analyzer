package helper

import (
	"reflect"
	"testing"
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
		if got := TemplateArgs(c.raw); !reflect.DeepEqual(got, c.want) {
			t.Errorf("TemplateArgs(%q) = %v, want %v", c.raw, got, c.want)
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
		if got := BaseTypeName(s); got != "" {
			t.Errorf("BaseTypeName(%q) = %q, want empty", s, got)
		}
	}
	for _, c := range []struct{ raw, want string }{
		{"::std::string", "std::string"},
		{"const ::std::string&", "std::string"},
		{"::std::vector<int>", "std::vector"},
		{"volatile ::std::wstring *", "std::wstring"},
	} {
		if got := BaseTypeName(c.raw); got != c.want {
			t.Errorf("BaseTypeName(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
	if got := BaseTypeName("const std::vector<int>&"); got != "std::vector" {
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
		if got := BaseClassName(raw); got != want {
			t.Errorf("BaseClassName(%q) = %q, want %q", raw, got, want)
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
		if got := BaseTypeName(s); got != "" {
			t.Errorf("BaseTypeName(%q) = %q, want empty", s, got)
		}
	}
}

// TestIsPrimitiveMSVC 验证 MSVC 定宽整数拼写被识别为基本类型。
func TestIsPrimitiveMSVC(t *testing.T) {
	for _, s := range []string{"unsigned __int64", "signed __int32", "unsigned __int16"} {
		if !IsPrimitive(s) {
			t.Errorf("IsPrimitive(%q) = false, want true", s)
		}
	}
	if IsPrimitive("unsigned constexpr") {
		t.Error("IsPrimitive(unsigned constexpr) = true, want false")
	}
}

// TestIsPackExpansion 验证参数包展开识别。
func TestIsPackExpansion(t *testing.T) {
	for _, s := range []string{"Args...", "T...", "Signatures...", " Args... "} {
		if !IsPackExpansion(s) {
			t.Errorf("IsPackExpansion(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"Args", "T", "std::vector"} {
		if IsPackExpansion(s) {
			t.Errorf("IsPackExpansion(%q) = true, want false", s)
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
		if got := BaseTypeName(raw); got != want {
			t.Errorf("BaseTypeName(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestIsDependentTemplateType(t *testing.T) {
	for _, s := range []string{
		"Context::template partial",
		"template X<T>::type",
	} {
		if !IsDependentTemplateType(s) {
			t.Errorf("IsDependentTemplateType(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"std::vector", "Context", "ns::Type"} {
		if IsDependentTemplateType(s) {
			t.Errorf("IsDependentTemplateType(%q) = true, want false", s)
		}
	}
}

func TestIsNonTypeTemplateArg(t *testing.T) {
	for _, s := range []string{"N - 1", "1", "true", "nullptr", "N * 2", "1 << 3"} {
		if !IsNonTypeTemplateArg(s) {
			t.Errorf("IsNonTypeTemplateArg(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"int", "std::string", "Foo*", "const char&", "std::vector<int>"} {
		if IsNonTypeTemplateArg(s) {
			t.Errorf("IsNonTypeTemplateArg(%q) = true, want false", s)
		}
	}
}

func TestIsValidQualifiedTypeName(t *testing.T) {
	for _, s := range []string{"Foo", "ns::Foo", "$anon::X", "std::string", "_upb_Arena"} {
		if !IsValidQualifiedTypeName(s) {
			t.Errorf("IsValidQualifiedTypeName(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "_Block)", "_Block)*", "A::", "::A", "a b", "Foo<T>"} {
		if IsValidQualifiedTypeName(s) {
			t.Errorf("IsValidQualifiedTypeName(%q) = true, want false", s)
		}
	}
}
