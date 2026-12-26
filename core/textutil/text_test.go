package textutil

import "testing"

func TestPackagePrefix(t *testing.T) {
	cases := []struct {
		qn, sep, fallback, want string
	}{
		{"a.b.C", ".", "<external>", "a.b"},     // Java 包前缀
		{"C", ".", "<external>", "<external>"},  // 无包 -> Java 哨兵
		{"ns::C", "::", "", "ns"},               // C++ 命名空间
		{"C", "::", "", ""},                     // 无命名空间 -> 空
		{".x", ".", "<external>", "<external>"}, // 分隔符在首位不当作包
	}
	for _, c := range cases {
		if got := PackagePrefix(c.qn, c.sep, c.fallback); got != c.want {
			t.Errorf("PackagePrefix(%q,%q,%q)=%q, want %q", c.qn, c.sep, c.fallback, got, c.want)
		}
	}
}
