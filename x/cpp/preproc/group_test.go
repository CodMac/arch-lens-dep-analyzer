package preproc

import "testing"

// TestGroups_BranchSpans 验证 Groups 为每个条件编译组的每个分支填充源文件
// [start,end) 区间，且分支体文本与源码切片一致。
//
// 源码包含两个顶层组与一个嵌套组：
//   - 组 A（depth 0）：#if / #elif / #else，共 3 个分支；
//   - 组 OUTER（depth 0）：仅 #ifdef，1 个分支（体覆盖内部嵌套组整段）；
//   - 组 C（depth 1）：位于 OUTER 内的 #if / #else，2 个分支。
func TestGroups_BranchSpans(t *testing.T) {
	// 用显式 "\n" 拼接，避免源文件 CRLF 影响原始字符串的字面换行。
	src := []byte("" +
		"#if defined(A)\n" +
		"int a;\n" +
		"#elif defined(B)\n" +
		"int b;\n" +
		"#else\n" +
		"int c;\n" +
		"#endif\n" +
		"#ifdef OUTER\n" +
		"#if defined(C)\n" +
		"int inner_c;\n" +
		"#else\n" +
		"int inner_else;\n" +
		"#endif\n" +
		"#endif\n")

	groups := Groups(src)

	want := []struct {
		name     string
		branches int
		depth    int
		texts    []string
	}{
		{
			name:     "group-A",
			branches: 3,
			depth:    0,
			texts:    []string{"int a;\n", "int b;\n", "int c;\n"},
		},
		{
			name:     "group-OUTER",
			branches: 1,
			depth:    0,
			texts:    []string{"#if defined(C)\nint inner_c;\n#else\nint inner_else;\n#endif\n"},
		},
		{
			name:     "group-C",
			branches: 2,
			depth:    1,
			texts:    []string{"int inner_c;\n", "int inner_else;\n"},
		},
	}

	if len(groups) != len(want) {
		t.Fatalf("Groups returned %d groups, want %d", len(groups), len(want))
	}

	for i, w := range want {
		g := groups[i]

		if g.Branches != w.branches {
			t.Errorf("%s: Branches = %d, want %d", w.name, g.Branches, w.branches)
		}
		if g.Depth != w.depth {
			t.Errorf("%s: Depth = %d, want %d", w.name, g.Depth, w.depth)
		}
		// BranchSpans 数量必须与分支数一致。
		if len(g.BranchSpans) != w.branches {
			t.Errorf("%s: len(BranchSpans) = %d, want %d", w.name, len(g.BranchSpans), w.branches)
		}
		if len(g.BranchSpans) != len(w.texts) {
			t.Fatalf("%s: len(BranchSpans) = %d, expected texts count = %d", w.name, len(g.BranchSpans), len(w.texts))
		}

		for bi, sp := range g.BranchSpans {
			if sp[0] < 0 || sp[0] > sp[1] || sp[1] > len(src) {
				t.Errorf("%s: branch %d span [%d,%d) out of range for src len %d", w.name, bi, sp[0], sp[1], len(src))
				continue
			}
			got := string(src[sp[0]:sp[1]])
			if got != w.texts[bi] {
				t.Errorf("%s: branch %d text = %q, want %q", w.name, bi, got, w.texts[bi])
			}
		}
	}
}

// TestGroups_NoConditionals 验证无 #if 组时返回空切片。
func TestGroups_NoConditionals(t *testing.T) {
	src := []byte("int a;\nvoid f() {}\n")
	if groups := Groups(src); len(groups) != 0 {
		t.Fatalf("Groups on source without conditionals returned %d groups, want 0", len(groups))
	}
}
