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
	if got := BaseTypeName("const std::vector<int>&"); got != "std::vector" {
		t.Errorf("BaseTypeName normal type = %q, want std::vector", got)
	}
}
