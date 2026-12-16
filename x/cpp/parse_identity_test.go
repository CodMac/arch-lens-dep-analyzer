package cpp

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/profile"
	cppast "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// parseOnce 以白盒方式调用 parseBytes 解析给定源码，并通过 profile.Recorder
// 的 FileTrace + Flush + Report 读取该文件的 ParseCount（raw / projected / alt
// 解析次数之和）。返回投影源码文件与解析次数，供断言原始/投影只解析一次、
// 分批 alt 回补预算等行为。
func parseOnce(t *testing.T, path string, src []byte) (*cppast.SourceFile, int) {
	t.Helper()

	p := &cppParser{parser: sitter.NewParser()}
	defer p.Close()

	rec := profile.NewRecorder(true)
	tr := rec.FileTrace(path)

	raw, err := p.parseBytes(path, src, tr)
	if err != nil {
		t.Fatalf("parseBytes(%q) returned error: %v", path, err)
	}
	// parse 结束即通过 defer 写入了 ParseCount；Flush 将其并入文件明细。
	rec.Flush(tr, time.Millisecond, 0, 0, 0)

	sf, ok := raw.(*cppast.SourceFile)
	if !ok {
		t.Fatalf("parseBytes(%q) returned %T, want *cppast.SourceFile", path, raw)
	}

	rep := rec.Report(1)
	if rep == nil {
		t.Fatalf("Recorder.Report(1) = nil, want non-nil report (recorder enabled)")
	}
	count := -1
	for _, f := range rep.Files {
		if f.Path == path {
			count = f.ParseCount
		}
	}
	if count < 0 {
		t.Fatalf("profile report missing file %q", path)
	}
	return sf, count
}

// TestParseBytes_IdentityOnlyParsesOnce 覆盖「原始/投影源码相同则只解析一次」路径：
// 无任何条件编译分支、无需宏归一化的简单源码，投影最终源码与原始最终源码逐字节
// 相同，parseBytes 应跳过 raw 解析，只解析 projected 一次，ParseCount == 1，
// 且不产生独立的 raw 树与 alt 补充树。
func TestParseBytes_IdentityOnlyParsesOnce(t *testing.T) {
	const path = "identity.cpp"
	src := []byte("int add(int a, int b) { return a + b; }\n")

	sf, count := parseOnce(t, path, src)
	defer sf.Close()

	if count != 1 {
		t.Errorf("identity source ParseCount = %d, want 1 (raw tree should be skipped)", count)
	}

	root := sf.Root()
	if root == nil {
		t.Fatal("identity source Root() = nil, want non-nil")
	}
	if root.ChildCount() == 0 {
		t.Errorf("identity source root ChildCount = 0, want > 0")
	}
	if sf.RawRoot() != nil {
		t.Errorf("identity source RawRoot() = non-nil, want nil (no separate raw tree)")
	}
	if alts := sf.AltRoots(); len(alts) != 0 {
		t.Errorf("identity source AltRoots() len = %d, want 0", len(alts))
	}
}

// TestParseBytes_ConditionalParsesRawAndProjected 覆盖含 #if/#else 的分支源码：
// 投影最终源码与原始最终源码不同，parseBytes 必须同时解析 raw 与 projected，
// ParseCount 至少为 2。两个分支均为合法顶层定义时原始树语法完好，应作为全分支树保留。
func TestParseBytes_ConditionalParsesRawAndProjected(t *testing.T) {
	const path = "conditional.cpp"
	src := []byte("" +
		"#if defined(USE_A)\n" +
		"int a() { return 1; }\n" +
		"#else\n" +
		"int b() { return 2; }\n" +
		"#endif\n")

	sf, count := parseOnce(t, path, src)
	defer sf.Close()

	if count < 2 {
		t.Errorf("conditional source ParseCount = %d, want >= 2 (raw + projected)", count)
	}
	if sf.Root() == nil {
		t.Fatal("conditional source Root() = nil, want non-nil")
	}
	// 两个分支语法均合法，原始树不含 ERROR，应作为可靠的全分支树保留。
	if sf.RawRoot() == nil {
		t.Errorf("conditional valid source RawRoot() = nil, want non-nil (raw tree usable)")
	}
}

// TestParseBytes_AltBatchBudgetAndDedup 覆盖「分批 alt 回补」路径：
//   - differing 源码：首分支合法、else 分支语法错误。原始树因 else 分支残留
//     报错而不可用，投影首分支干净，故走分支回补，对 else 分支投影解析一次，
//     ParseCount = raw + projected + 1 次 alt，应 >= 3 且不超过 2+altBudgetFor(len)。
//   - identical 源码：两分支文本完全相同，但投影仍按 PassFirst 置空未选中分支，
//     切换分支只是交换「哪一支被置空」，两棵投影源码不同，故同样各触发一次 alt
//     解析，ParseCount 恰好为 3（raw + projected + 1 alt），同样不超过 2+altBudgetFor。
//     两者 ParseCount 大小关系不作断言：相同分支文本并不因此减少解析次数。
func TestParseBytes_AltBatchBudgetAndDedup(t *testing.T) {
	differing := []byte("" +
		"void f() {\n" +
		"#if defined(A)\n" +
		"  int x = 1;\n" +
		"#else\n" +
		"  int y = ;\n" +
		"#endif\n" +
		"}\n")
	identical := []byte("" +
		"void f() {\n" +
		"#if defined(A)\n" +
		"  int y = ;\n" +
		"#else\n" +
		"  int y = ;\n" +
		"#endif\n" +
		"}\n")

	sfDiff, diffCount := parseOnce(t, "alt_diff.cpp", differing)
	defer sfDiff.Close()
	sfSame, sameCount := parseOnce(t, "alt_same.cpp", identical)
	defer sfSame.Close()

	if sfDiff.Root() == nil || sfSame.Root() == nil {
		t.Fatalf("Root() = nil (diff=%v same=%v)", sfDiff.Root() == nil, sfSame.Root() == nil)
	}
	if sfDiff.Root().ChildCount() == 0 {
		t.Errorf("differing source root ChildCount = 0, want > 0")
	}

	// differing：分支回补必须触发，ParseCount = raw + projected + 一次 alt。
	if diffCount < 3 {
		t.Errorf("differing source ParseCount = %d, want >= 3 (raw + projected + alt回补)", diffCount)
	}
	// differing：解析次数受单文件 alt 预算约束，不得超过 2+altBudgetFor。
	if max := 2 + altBudgetFor(len(differing)); diffCount > max {
		t.Errorf("differing source ParseCount = %d, exceeds 2+altBudgetFor(%d) = %d", diffCount, len(differing), max)
	}

	// identical：相同分支文本仍各触发一次 alt 解析，ParseCount 恰好为 3。
	if sameCount != 3 {
		t.Errorf("identical-branch source ParseCount = %d, want 3 (raw + projected + 1 alt)", sameCount)
	}
	// identical：同样受单文件 alt 预算约束，不得超过 2+altBudgetFor。
	if max := 2 + altBudgetFor(len(identical)); sameCount > max {
		t.Errorf("identical-branch source ParseCount = %d, exceeds 2+altBudgetFor(%d) = %d", sameCount, len(identical), max)
	}
}

// TestParseBytes_NestedBranchAltBatch 覆盖逐组 alt 候选生成与分批回补：
// 嵌套条件组（外层 depth 0、内层 depth 1）在首分支合法、else 分支语法错误时，
// 原始树因残留错误而不可用、投影首分支干净，进入分支回补。除统一 Branch 选项外，
// parseBytes 还需为内层组的非首分支生成逐组回补选项（GroupStart/GroupBranch），
// 触发分批 alt 解析，ParseCount > 2 且不超过 1+altBudgetFor。
func TestParseBytes_NestedBranchAltBatch(t *testing.T) {
	const path = "nested_alt.cpp"
	src := []byte("" +
		"void f() {\n" +
		"#if defined(OUTER)\n" +
		"#if defined(INNER)\n" +
		"  int a = 1;\n" +
		"#else\n" +
		"  int b = ;\n" +
		"#endif\n" +
		"#else\n" +
		"  int c = 1;\n" +
		"#endif\n" +
		"}\n")

	sf, count := parseOnce(t, path, src)
	defer sf.Close()

	root := sf.Root()
	if root == nil {
		t.Fatal("nested-branch source Root() = nil, want non-nil")
	}
	if root.ChildCount() == 0 {
		t.Errorf("nested-branch source root ChildCount = 0, want > 0")
	}
	if count <= 2 {
		t.Errorf("nested-branch source ParseCount = %d, want > 2 (逐组 alt 回补应触发)", count)
	}
	budget := altBudgetFor(len(src))
	if max := 1 + budget; count > max {
		t.Errorf("nested-branch source ParseCount = %d, exceeds 1+altBudgetFor(%d) = %d", count, len(src), max)
	}
}

// TestParseBytes_AltBudgetTruncation 覆盖分批 alt 回补的预算用尽分支：
// 一个外层组内含 65 个「then 分支合法、else 分支语法错误」的内层组，使原始树
// 因残留错误不可用、投影首分支干净。候选选项数（1 个统一 Branch 选项 + 65 个
// 逐组选项 = 66）超过 altBudgetFor 预算（小文件 64），分批处理耗完预算后应截断
// 剩余选项：解析次数恰好为 raw+projected+预算上限（2+altBudgetFor），并在
// ParseWarnings 中记录「分支回补达到单文件上限」。
func TestParseBytes_AltBudgetTruncation(t *testing.T) {
	const path = "alt_truncate.cpp"
	const innerGroups = 65 // 1 个统一选项 + 65 个逐组选项 = 66 > 预算 64

	var b strings.Builder
	b.WriteString("void f() {\n")
	b.WriteString("#if defined(OUTER)\n")
	for i := 0; i < innerGroups; i++ {
		fmt.Fprintf(&b, "#if defined(G%d)\n  int a%d = %d;\n#else\n  int b%d = ;\n#endif\n", i, i, i, i)
	}
	b.WriteString("#else\n  int c = 0;\n#endif\n")
	b.WriteString("}\n")
	src := []byte(b.String())

	sf, count := parseOnce(t, path, src)
	defer sf.Close()

	if sf.Root() == nil {
		t.Fatal("alt-truncation source Root() = nil, want non-nil")
	}

	budget := altBudgetFor(len(src))
	if want := 2 + budget; count != want {
		t.Errorf("alt-truncation ParseCount = %d, want %d (raw+projected+alt预算上限)", count, want)
	}

	var truncated bool
	for _, w := range sf.ParseWarnings() {
		if strings.Contains(w, "分支回补达到单文件上限") {
			truncated = true
			break
		}
	}
	if !truncated {
		t.Errorf("ParseWarnings = %v, want 含「分支回补达到单文件上限」截断告警", sf.ParseWarnings())
	}
}

// TestDiffRegionSpans 覆盖分支回补区间差集工具 diffRegionSpans：
// 仅保留补充投影相对主投影新增的区间，主投影已有的同 Start 区间被过滤；
// 边界：空主投影返回全部区间，空补充投影返回 nil。
func TestDiffRegionSpans(t *testing.T) {
	cases := []struct {
		name    string
		alt     []preproc.Region
		primary []preproc.Region
		want    [][2]int
	}{
		{
			name:    "drops_shared_keeps_new",
			alt:     []preproc.Region{{Start: 10, End: 20}, {Start: 30, End: 40}, {Start: 30, End: 50}},
			primary: []preproc.Region{{Start: 10, End: 20}},
			want:    [][2]int{{30, 40}, {30, 50}},
		},
		{
			name:    "empty_primary_keeps_all",
			alt:     []preproc.Region{{Start: 5, End: 8}},
			primary: nil,
			want:    [][2]int{{5, 8}},
		},
		{
			name:    "empty_alt_returns_nil",
			alt:     nil,
			primary: []preproc.Region{{Start: 1, End: 2}},
			want:    nil,
		},
		{
			name:    "all_shared_returns_nil",
			alt:     []preproc.Region{{Start: 1, End: 2}},
			primary: []preproc.Region{{Start: 1, End: 2}},
			want:    nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := diffRegionSpans(tc.alt, tc.primary)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("diffRegionSpans(alt=%+v, primary=%+v) = %v, want %v", tc.alt, tc.primary, got, tc.want)
			}
		})
	}
}
