package collector

import "testing"

// TestFriendClassTypeFromText 被降级解析为 declaration 的友元类声明，按文本提取目标类型。
func TestFriendClassTypeFromText(t *testing.T) {
	cases := map[string]string{
		"friend class web::json::details::_Object;": "web::json::details::_Object",
		"  friend struct Foo;":                      "Foo",
		"friend class details::_Array;":             "details::_Array",
		"friend void f(Outer&);":                    "",
		"friend class Foo::Bar<int>;":               "Foo::Bar",
		"class Foo;":                                "",
	}
	for in, want := range cases {
		if got := friendClassTypeFromText(in); got != want {
			t.Errorf("friendClassTypeFromText(%q) = %q, want %q", in, got, want)
		}
	}
}
