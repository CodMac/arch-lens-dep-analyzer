package declarator

import "testing"

// TestParamTypeOnly 覆盖 ParamTypeOnly 从「类型 + 参数名」剥离参数名的边界：
// 多词内置类型（const int / unsigned long / long long）末词是类型本身，不能剥离；
// 带自定义类型/引用/指针的参数名可正常剥离（`size_t count`、`const Foo& value`）。
func TestParamTypeOnly(t *testing.T) {
	cases := map[string]string{
		"const int":        "const int",
		"unsigned long":    "unsigned long",
		"long long":        "long long",
		"size_t count":     "size_t",
		"const Foo& value": "const Foo&",
	}
	for in, want := range cases {
		if got := ParamTypeOnly(in); got != want {
			t.Errorf("ParamTypeOnly(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNormalizeQualifiedCRLF CRLF 源文件的跨行限定名不得把 \r 写进 QN。
func TestNormalizeQualifiedCRLF(t *testing.T) {
	got := NormalizeQualified("TextFormatConformanceTestSuiteImpl<MessageType>::\r     TextFormatConformanceTestSuiteImpl")
	want := "TextFormatConformanceTestSuiteImpl::TextFormatConformanceTestSuiteImpl"
	if got != want {
		t.Fatalf("NormalizeQualified = %q, want %q", got, want)
	}
}

// TestNormalizeQualifiedLeadingGlobal 前导全局作用域 `::` 不是 QN 的一部分。
func TestNormalizeQualifiedLeadingGlobal(t *testing.T) {
	cases := map[string]string{
		"::_pbi::DescriptorTable":           "_pbi::DescriptorTable",
		"::google::protobuf::internal::Foo": "google::protobuf::internal::Foo",
		"::std::false_type":                 "std::false_type",
		"app::core::Base":                   "app::core::Base",
	}
	for in, want := range cases {
		if got := NormalizeQualified(in); got != want {
			t.Errorf("NormalizeQualified(%q) = %q, want %q", in, got, want)
		}
	}
}
