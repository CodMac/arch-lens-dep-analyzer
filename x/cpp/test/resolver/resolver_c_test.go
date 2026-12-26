package resolver_test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// TestResolverAnonymousTypedefField 覆盖匿名 struct 承载 typedef 的字段解析：
// typedef struct {...} Point; 的变量 p 其 type_with_qn 必须是 Point（而非匿名结构体文本），
// 否则 p.x 会退化为全局短名扫描，命中同名参数 x（并行收集顺序不定 → 结果不稳定）。
func TestResolverAnonymousTypedefField(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/c")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// ELE：匿名 struct 承载 typedef，字段挂 typedef 名；匿名结构体文本记 underlying。
	testsupport.AssertDef(t, gc, "Point", model.Type)
	testsupport.AssertMores(t, gc, "Point", constants.TypeUnderlying, "struct { int x; int y; }")
	testsupport.AssertDef(t, gc, "Point::x", model.Field)
	testsupport.AssertDef(t, gc, "Point::y", model.Field)
	testsupport.AssertDef(t, gc, "process()", model.Function)
	testsupport.AssertDef(t, gc, "process()::p", model.Variable)
	testsupport.AssertDef(t, gc, "process()::read", model.Variable)

	// Binder 必须把 p 的类型绑定到 Point 本身，而不是匿名结构体文本。
	if entry, ok := gc.FindByQualifiedName("process()::p"); !ok {
		t.Fatal("process()::p not found")
	} else if got, _ := entry.Element.GetMores()[constants.VariableTypeWithQN].(string); got != "Point" {
		t.Errorf("process()::p type_with_qn = %q, want Point", got)
	}

	// REL：p.x 的读写都解析到 Point::x，不退化为全局短名。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "process()" &&
			r.Target.QualifiedName == "Point::x"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "process()" &&
			r.Target.QualifiedName == "Point::x"
	})
	// 局部变量 read 的赋值与使用。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "process()" &&
			r.Target.QualifiedName == "process()::read"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "process()" &&
			r.Target.QualifiedName == "process()::read"
	})
	// p 的类型实参指向 Point。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "process()::p" &&
			r.Target.QualifiedName == "Point"
	})
}
