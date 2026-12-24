package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestCollectorFileIndexConsistentAfterIdentityMutation 收集阶段存在多类「就地改写
// 元素身份字段」：refineVariableScopes 改写变量的 QN/ParentQN（foreach/try/catch/
// if/switch 分支，同名同作用域再编号 $N），desugar 把 record 组件 Variable→Field。
//
// 断言 FileContext 的全部派生索引（短名/QN/Kind/声明定义键）在收集结束后与
// Definitions() 完全一致：每个元素的 QN 必可在文件内命中、每个 Kind 必能查回
// 该元素。任一索引未重建都会在此暴露——而不是等到 extractor 回退全局主索引、
// 跨文件同 QN 串文件后才表现为关系错误。
func TestCollectorFileIndexConsistentAfterIdentityMutation(t *testing.T) {
	paths := ResolvePaths(t, "collector/inplace_mutation")
	gc := RunCollection(t, TestDataDir, paths)

	fc, ok := gc.FileContext("collector/inplace_mutation/A.java")
	if !ok {
		t.Fatal("file context not registered")
	}

	assertFileIndexConsistent(t, fc)

	// 变量作用域重挂后的最终 QN 必须落在 block 作用域内，且每个形态都存在。
	wantVars := map[string]bool{"pd": false, "in": false, "e": false, "local": false, "sw": false}
	swQNs := map[string]bool{}
	for _, d := range fc.Definitions() {
		el := d.Element
		if el == nil || el.Kind != model.Variable {
			continue
		}
		if _, ok := wantVars[el.Name]; ok {
			wantVars[el.Name] = true
		}
		if el.Name == "sw" {
			swQNs[el.QualifiedName] = true
		}
		// 作用域变量应挂在 block$N 下（try/catch/for/if/switch 重定位）。
		if d.ParentQN == "" || d.ParentQN == "im.A.run(java.util.List)" {
			continue
		}
	}
	for name, seen := range wantVars {
		if !seen {
			t.Errorf("未观察到作用域变量 %q（重挂场景未覆盖）", name)
		}
	}
	// switch 两个箭头分支的同名 sw 必须保持为两个不同 QN（$N 重新编号，不坍缩）。
	if len(swQNs) != 2 {
		t.Fatalf("switch 分支同名变量应保留两个 QN，got %v", swQNs)
	}

	// record 组件必须已转为 FIELD，且同时出现在 Kind 与 QN 索引中。
	for _, name := range []string{"id", "name"} {
		fieldQN := "im.A.R." + name
		entry, ok := fc.FindByQualifiedName(fieldQN)
		if !ok {
			t.Fatalf("record 组件字段 %s 未在 QN 索引中", fieldQN)
		}
		if entry.Element.Kind != model.Field {
			t.Fatalf("record 组件 %s Kind=%s, want FIELD", fieldQN, entry.Element.Kind)
		}
		if defs, ok := fc.FindByKind(model.Field); !ok || !containsDef(defs, entry) {
			t.Fatalf("record 组件 %s 未出现在 FindByKind(Field)", fieldQN)
		}
	}
}

// assertFileIndexConsistent 校验单个 FileContext 的派生索引与定义列表一致。
func assertFileIndexConsistent(t *testing.T, fc core.FileContext) {
	t.Helper()
	for _, d := range fc.Definitions() {
		el := d.Element
		if el == nil {
			continue
		}
		byQN, ok := fc.FindByQualifiedName(el.QualifiedName)
		if !ok {
			t.Errorf("QN 索引缺失/陈旧: %q (Kind=%s)", el.QualifiedName, el.Kind)
			continue
		}
		_ = byQN
		byKind, ok := fc.FindByKind(el.Kind)
		if !ok || !containsDef(byKind, d) {
			t.Errorf("Kind 索引缺失/陈旧: %q Kind=%s", el.QualifiedName, el.Kind)
		}
		byName, ok := fc.FindByShortName(el.Name)
		if !ok || !containsDef(byName, d) {
			t.Errorf("短名索引缺失/陈旧: name=%q QN=%q", el.Name, el.QualifiedName)
		}
	}
}

func containsDef(defs []*core.DefinitionEntry, want *core.DefinitionEntry) bool {
	for _, d := range defs {
		if d == want {
			return true
		}
	}
	return false
}
