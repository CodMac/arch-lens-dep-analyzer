package helper

import (
	"strings"
	"testing"
)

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
		got := StripTemplateArgsKeepSuffix(c.raw)
		if strings.Contains(got, "= 0") {
			t.Errorf("StripTemplateArgsKeepSuffix(%q) leaked `= 0`: got %q", c.raw, got)
		}
		if got != c.want {
			t.Errorf("StripTemplateArgsKeepSuffix(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

// TestStripTemplateArgsGreaterEqual 回归：`>=` 不导致 StripTemplateArgs 提前闭合，
// 仍返回首个 `<` 之前的类型前缀（行为一致性保护）。
func TestStripTemplateArgsGreaterEqual(t *testing.T) {
	raw := "std::enable_if_t<(std::tuple_size_v<T> >= 0), std::piecewise_construct_t>"
	if got := StripTemplateArgs(raw); got != "std::enable_if_t" {
		t.Errorf("StripTemplateArgs(%q) = %q, want std::enable_if_t", raw, got)
	}
}
