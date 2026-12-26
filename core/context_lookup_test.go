package core

import "testing"

// TestSameFilePath 断言跨阶段路径身份判定不因绝对/相对、分隔符差异而漏匹配。
func TestSameFilePath(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"a/CrossA.java", "a/CrossA.java", true},
		{"D:\\repo\\a\\CrossA.java", "a/CrossA.java", true},
		{"D:/repo/a/CrossA.java", "./a/CrossA.java", true},
		{"a/CrossA.java", "b/CrossA.java", false},
		{"", "a/CrossA.java", false},
	}
	for _, c := range cases {
		if got := SameFilePath(c.a, c.b); got != c.want {
			t.Errorf("SameFilePath(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
