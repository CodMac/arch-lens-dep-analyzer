package extractor_test

import (
	"path/filepath"
	"testing"

	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorInheritedOverloadVarargs 继承链上的同名重载消歧：
//   - 子类恰好同参数个数但类型不兼容的方法，不得抢走继承的变长重载；
//   - 变长重载以 0 个实参调用时，应优先于「多声明一个参数」的普通重载；
//   - 真正精确匹配的子类重载仍应优先。
func TestExtractorInheritedOverloadVarargs(t *testing.T) {
	const cls = "com.example.rel.overloadinherit.OverloadInheritance"

	paths := javatest.ResolvePaths(t, "extractor/overload_inheritance")
	root := filepath.Join(javatest.TestDataDir, "extractor", "overload_inheritance")
	_, rels := javatest.RunExtraction(t, root, paths)

	cases := []struct{ src, target string }{
		{cls + ".Builder.run(Param,ChildParam)", cls + ".Parent.pick(Param...)"},
		{cls + ".Builder.runZero()", cls + ".Parent.pick(Param...)"},
		{cls + ".Control.run(Param,ChildParam)", cls + ".Control.pick(Param,ChildParam)"},
	}
	for _, c := range cases {
		if !hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s 应命中 %s", c.src, c.target)
		}
	}
}
