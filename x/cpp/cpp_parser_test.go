package cpp

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// TestAltBudgetFor 覆盖 altBudgetFor 的体积分档边界：
//   - size <= 1<<20：返回 maxAltParsesPerFile（64，含 1<<20 边界）；
//   - 1<<20 < size <= 4<<20：16（含 4<<20 边界）；
//   - size > 4<<20：8。
func TestAltBudgetFor(t *testing.T) {
	cases := []struct {
		name string
		size int
		want int
	}{
		{"zero", 0, maxAltParsesPerFile},
		{"one-byte", 1, maxAltParsesPerFile},
		{"mid-small", 1 << 19, maxAltParsesPerFile},
		{"at-1mb-boundary", 1 << 20, maxAltParsesPerFile},
		{"just-over-1mb", (1 << 20) + 1, 16},
		{"mid-large", 2 << 20, 16},
		{"at-4mb-boundary", 4 << 20, 16},
		{"just-over-4mb", (4 << 20) + 1, 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := altBudgetFor(tc.size); got != tc.want {
				t.Errorf("altBudgetFor(%d) = %d, want %d", tc.size, got, tc.want)
			}
		})
	}
}

// TestGroupBranchHashes 覆盖 groupBranchHashes 的核心语义：
//   - 按组内分支切片内容计算哈希，相同文本得到相同哈希；
//   - 不同文本得到不同哈希；
//   - 越界/非法区间（end>len(src) 或 start>end）哈希为 0；
//   - 输出维度与 groups/BranchSpans 一一对应，空组集返回空切片。
func TestGroupBranchHashes(t *testing.T) {
	src := []byte("AAAA\nBBBB\n") // 前 5 字节 "AAAA\n"，后 5 字节 "BBBB\n"

	groups := []preproc.GroupInfo{
		{Branches: 2, BranchSpans: [][2]int{{0, 5}, {5, 10}}},  // 不同文本
		{Branches: 2, BranchSpans: [][2]int{{0, 5}, {0, 5}}},   // 相同文本
		{Branches: 2, BranchSpans: [][2]int{{0, 5}, {5, 100}}}, // 第二分支越界
		{Branches: 1, BranchSpans: [][2]int{{5, 0}}},           // start > end
	}

	hashes := groupBranchHashes(src, groups)

	if len(hashes) != len(groups) {
		t.Fatalf("len(hashes) = %d, want %d", len(hashes), len(groups))
	}
	for gi, g := range groups {
		if len(hashes[gi]) != len(g.BranchSpans) {
			t.Fatalf("group %d: len(hashes[%d]) = %d, want %d", gi, gi, len(hashes[gi]), len(g.BranchSpans))
		}
	}

	// 与 hashBytes 计算结果精确一致。
	if got, want := hashes[0][0], hashBytes(src[0:5]); got != want {
		t.Errorf("hashes[0][0] = %d, want hashBytes(\"AAAA\\n\") = %d", got, want)
	}
	if got, want := hashes[0][1], hashBytes(src[5:10]); got != want {
		t.Errorf("hashes[0][1] = %d, want hashBytes(\"BBBB\\n\") = %d", got, want)
	}

	// 相同文本 -> 相同哈希。
	if hashes[1][0] != hashes[0][0] {
		t.Errorf("same text hashes differ: hashes[1][0] = %d, hashes[0][0] = %d", hashes[1][0], hashes[0][0])
	}
	if hashes[1][1] != hashes[0][0] {
		t.Errorf("same text hashes differ: hashes[1][1] = %d, hashes[0][0] = %d", hashes[1][1], hashes[0][0])
	}

	// 不同文本 -> 不同哈希。
	if hashes[0][0] == hashes[0][1] {
		t.Errorf("different texts produced identical hash %d", hashes[0][0])
	}

	// 越界区间 -> 0。
	if hashes[2][1] != 0 {
		t.Errorf("out-of-range span hash = %d, want 0", hashes[2][1])
	}
	// start > end -> 0。
	if hashes[3][0] != 0 {
		t.Errorf("invalid (start>end) span hash = %d, want 0", hashes[3][0])
	}

	// 空组集 -> 空切片。
	if empty := groupBranchHashes(src, nil); len(empty) != 0 {
		t.Errorf("groupBranchHashes(src, nil) len = %d, want 0", len(empty))
	}
}

// TestUnifiedBranchNoop 表驱动覆盖 unifiedBranchNoop：
// 无组 / 单组全相同 / 单组有差异 / 多组部分不同 / depth>0 忽略 /
// Branches<branch 忽略 / Dead 忽略 / branch==1 恒等。
func TestUnifiedBranchNoop(t *testing.T) {
	const (
		hA uint64 = 11
		hB uint64 = 22
		hC uint64 = 33
	)

	cases := []struct {
		name   string
		groups []preproc.GroupInfo
		hashes [][]uint64
		branch int
		want   bool
	}{
		{
			name:   "no groups",
			groups: nil,
			hashes: nil,
			branch: 2,
			want:   true,
		},
		{
			name:   "single group all same b2",
			groups: []preproc.GroupInfo{{Branches: 3}},
			hashes: [][]uint64{{hA, hA, hA}},
			branch: 2,
			want:   true,
		},
		{
			name:   "single group all same b3",
			groups: []preproc.GroupInfo{{Branches: 3}},
			hashes: [][]uint64{{hA, hA, hA}},
			branch: 3,
			want:   true,
		},
		{
			name:   "single group differs b2",
			groups: []preproc.GroupInfo{{Branches: 3}},
			hashes: [][]uint64{{hA, hB, hA}},
			branch: 2,
			want:   false,
		},
		{
			name:   "single group differs b3",
			groups: []preproc.GroupInfo{{Branches: 3}},
			hashes: [][]uint64{{hA, hA, hB}},
			branch: 3,
			want:   false,
		},
		{
			name:   "multi groups all same",
			groups: []preproc.GroupInfo{{Branches: 2}, {Branches: 2}},
			hashes: [][]uint64{{hA, hA}, {hB, hB}},
			branch: 2,
			want:   true,
		},
		{
			name:   "multi groups one differs",
			groups: []preproc.GroupInfo{{Branches: 2}, {Branches: 2}},
			hashes: [][]uint64{{hA, hA}, {hB, hC}},
			branch: 2,
			want:   false,
		},
		{
			name:   "depth>0 group ignored",
			groups: []preproc.GroupInfo{{Branches: 2, Depth: 1}},
			hashes: [][]uint64{{hA, hB}},
			branch: 2,
			want:   true,
		},
		{
			name:   "depth>0 ignored mixed with equal depth0",
			groups: []preproc.GroupInfo{{Branches: 2, Depth: 1}, {Branches: 2, Depth: 0}},
			hashes: [][]uint64{{hA, hB}, {hC, hC}},
			branch: 2,
			want:   true,
		},
		{
			name:   "Branches<branch ignored",
			groups: []preproc.GroupInfo{{Branches: 1, Depth: 0}},
			hashes: [][]uint64{{hA}},
			branch: 2,
			want:   true,
		},
		{
			name:   "dead group ignored",
			groups: []preproc.GroupInfo{{Branches: 2, Depth: 0, Dead: true}},
			hashes: [][]uint64{{hA, hB}},
			branch: 2,
			want:   true,
		},
		{
			name:   "branch1 always noop",
			groups: []preproc.GroupInfo{{Branches: 2}},
			hashes: [][]uint64{{hA, hB}},
			branch: 1,
			want:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := unifiedBranchNoop(tc.groups, tc.hashes, tc.branch)
			if got != tc.want {
				t.Errorf("unifiedBranchNoop(branch=%d) = %v, want %v (groups=%+v hashes=%v)", tc.branch, got, tc.want, tc.groups, tc.hashes)
			}
		})
	}
}
