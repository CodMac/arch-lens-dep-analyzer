package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExtractorLombokStaticFieldAccessor 回归：字段级 @Getter/@Setter 作用于 static
// 字段时，合成访问器必须带 static 修饰符。
//
// 缺 static 时，静态调用 `StaticAccessors.getLabel()` 会被成员解析的静态调用过滤
// 拒绝（member_resolver 要求 Modifiers 含 static），CALL 退化为外部符号并被
// LevelBalanced 过滤，表现为整条静态访问器关系静默丢失。
func TestExtractorLombokStaticFieldAccessor(t *testing.T) {
	paths := resolveSuitePaths(t, "lombok_static_accessor")
	_, rels := RunExtraction(t, TestDataDir, paths)

	cases := []struct {
		src, target string
	}{
		{"accessors.StaticAccessors.read()", "accessors.StaticAccessors.getLabel()"},
		{"accessors.StaticAccessors.write(String)", "accessors.StaticAccessors.setLabel(String)"},
	}
	for _, c := range cases {
		if rel := findRel(rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source != nil && r.Target != nil &&
				r.Source.QualifiedName == c.src &&
				r.Target.QualifiedName == c.target && !r.Target.IsFormExternal
		}); rel == nil {
			t.Errorf("%s -> %s 的 CALL 未解析到内部合成访问器（static 修饰符缺失？）", c.src, c.target)
		}
	}
}
