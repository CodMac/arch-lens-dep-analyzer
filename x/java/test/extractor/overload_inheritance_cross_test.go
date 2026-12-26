package extractor_test

import (
	"path/filepath"
	"testing"

	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorCrossFileInheritanceOverload 跨文件多级继承下的重载消歧：
// 调用方 Caller 只 import 顶层父类型 Param/Parent，并不 import 中间父类
// MidParam（它只在 NameParam 的声明文件可见）。子类型链判定必须按每一级
// 父类型的「声明文件」解析，否则 NameParam -> MidParam -> Param 断链，
// NameParam 无法认定为 Param 子类，继承的 take(Param)/pick(Param...) 落选。
func TestExtractorCrossFileInheritanceOverload(t *testing.T) {
	const (
		base   = "x.base"
		use    = "x.use"
		caller = use + ".Caller"
		parent = base + ".Parent"
	)

	paths := javatest.ResolvePaths(t,
		"extractor/overload_inheritance_cross/x/base",
		"extractor/overload_inheritance_cross/x/use")
	root := filepath.Join(javatest.TestDataDir, "extractor", "overload_inheritance_cross")
	_, rels := javatest.RunExtraction(t, root, paths)

	cases := []struct{ src, target, why string }{
		{caller + ".runTake(NameParam)", parent + ".take(Param)",
			"NameParam 经未 import 的 MidParam 间接继承 Param，应命中父类 take(Param) 而非 Caller.take(String)"},
		{caller + ".runPick(Param,NameParam)", parent + ".pick(Param...)",
			"实参类型跨文件多级继承后应命中继承的变长重载"},
		{caller + ".runZero()", parent + ".pick(Param...)",
			"0 实参调用变长重载优先于多声明一个参数的普通重载"},
		{caller + ".runMark(Tagged)", parent + ".mark(Marker)",
			"Tagged 经未 import 的父接口 SubMarker 间接继承 Marker，应命中父类 mark(Marker) 而非 Caller.mark(String)"},
	}
	for _, c := range cases {
		if !hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s 应命中 %s（%s）", c.src, c.target, c.why)
		}
	}
}
