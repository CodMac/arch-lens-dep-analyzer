package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExtractorImportPrecedenceMatrix 系统性回归 JLS §7.5.1「单类型导入优先于同包类型」，
// 覆盖接收者/声明类型的各种位置，避免修一处漏一片：
//   - 变量/字段/形参/局部变量/new/cast/静态访问/方法引用/构造器引用/方法返回；
//   - 嵌套类型导入（import pa.Outer.Inner）优先于同包同名顶层类型；
//   - extends 的父类型；
//   - 反例：通配导入 import pa.* 不遮蔽同包类型（同包优先）。
func TestExtractorImportPrecedenceMatrix(t *testing.T) {
	paths := resolveSuitePaths(t, "import_precedence/pa", "import_precedence/use")
	_, rels := RunExtraction(t, TestDataDir, paths)

	const (
		runSrc  = "use.UseShadow.run(Target)"
		paHi    = "pa.Target.hi()"
		paCtor  = "pa.Target.Target()"
		paSt    = "pa.Target.staticHi()"
		innerHi = "pa.Outer.Inner.innerHi()"
		innerCt = "pa.Outer.Inner.Inner()"
	)

	assertRel := func(relType model.DependencyType, src, tgt string) {
		t.Helper()
		if rel := findRel(rels, func(r *model.DependencyRelation) bool {
			return r.Type == relType && r.Source != nil && r.Target != nil &&
				r.Source.QualifiedName == src && r.Target.QualifiedName == tgt &&
				!r.Target.IsFormExternal
		}); rel == nil {
			t.Errorf("%s %s -> %s (internal) 未找到", relType, src, tgt)
		}
	}

	// 接收者/声明类型的全部位置都必须指向导入类型 pa.Target / pa.Outer.Inner。
	assertRel(model.Parameter, runSrc, "pa.Target")
	assertRel(model.Return, "use.UseShadow.make()", "pa.Target")
	assertRel(model.Cast, runSrc, "pa.Target")
	assertRel(model.Create, runSrc, "pa.Target")
	assertRel(model.Create, runSrc, "pa.Outer.Inner")
	for _, tgt := range []string{paHi, paSt, paCtor, innerHi, innerCt} {
		assertRel(model.Call, runSrc, tgt)
	}
	// 方法引用（实例方法 / 构造器）也按导入解析。
	if rel := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == runSrc && r.Target.QualifiedName == paHi &&
			r.Mores["java.rel.context"] == "method_reference" &&
			r.Mores["java.rel.raw_text"] == "Target::hi"
	}); rel == nil {
		t.Errorf("方法引用 Target::hi 未按导入解析到 %s", paHi)
	}
	if rel := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == runSrc && r.Target.QualifiedName == paCtor &&
			r.Mores["java.rel.context"] == "method_reference" &&
			r.Mores["java.rel.raw_text"] == "Target::new"
	}); rel == nil {
		t.Errorf("构造器引用 Target::new 未按导入解析到 %s", paCtor)
	}

	// extends 同样按单类型导入。
	assertRel(model.Extend, "use.ExtendsShadow", "pa.Target")

	// 反例：通配导入不遮蔽同包类型。
	assertRel(model.Call, "use.WildUse.run(Target)", "use.Target.hi()")

	// 负例：UseShadow 内的调用不得落到同包 use.Target。
	for _, r := range rels {
		if r.Type != model.Call || r.Source == nil || r.Target == nil {
			continue
		}
		if r.Source.QualifiedName == runSrc && r.Target.QualifiedName == "use.Target.hi()" {
			t.Errorf("方法调用被同包类型抢占：%s -> %s", r.Source.QualifiedName, r.Target.QualifiedName)
		}
	}
}
