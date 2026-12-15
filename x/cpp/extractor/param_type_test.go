package extractor

import "testing"

// TestParamTypeOnly 覆盖 paramTypeOnly 从「类型 + 参数名」剥离参数名的边界：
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
		if got := paramTypeOnly(in); got != want {
			t.Errorf("paramTypeOnly(%q) = %q, want %q", in, got, want)
		}
	}
}
