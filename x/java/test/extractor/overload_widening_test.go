package extractor_test

import (
	"path/filepath"
	"testing"

	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorOverloadPrimitiveWidening 基本类型加宽（JLS 5.1.2）是重载消解的第一
// 阶段，且同一阶段内取「加宽距离最近」的形参；加宽优先于装箱。
// 回归点：原实现只认精确匹配/装箱，int→long/double 等一律不得分，同分时按声明
// 顺序取首个，导致 f(double) 抢走 f(long)、f(Object) 抢走 f(long)。
func TestExtractorOverloadPrimitiveWidening(t *testing.T) {
	const cls = "x.widen.Widen"

	paths := javatest.ResolvePaths(t, "extractor/overload_widening")
	root := filepath.Join(javatest.TestDataDir, "extractor", "overload_widening")
	_, rels := javatest.RunExtraction(t, root, paths)

	for _, c := range []struct{ src, target string }{
		{cls + ".fromInt(int)", cls + ".f(long)"},
		{cls + ".nearestInt(int)", cls + ".g(int)"},
		{cls + ".fromByte(byte)", cls + ".g(int)"},
		{cls + ".fromChar(char)", cls + ".g(int)"},
		{cls + ".wideningBeatsBoxing(int)", cls + ".h(long)"},
		{cls + ".wideningBeatsVarargs(int)", cls + ".k(long)"},
	} {
		if !hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s 应命中 %s", c.src, c.target)
		}
	}
}
