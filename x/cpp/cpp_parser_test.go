package cpp

import "testing"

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
