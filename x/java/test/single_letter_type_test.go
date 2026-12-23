package test

import (
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExtractorSingleLetterRealType 系统性回归「单大写字母是真实类，不是泛型类型变量」。
// 覆盖变量/字段/形参/返回/new/cast/静态访问/方法引用/构造器引用/继承/类型变量上界，
// 以及「单字母类作为泛型实参时必须保留」（Box<A>.wrapped().value().hi()）。
func TestExtractorSingleLetterRealType(t *testing.T) {
	paths := resolveSuitePaths(t, "single_letter_type/letters")
	_, rels := RunExtraction(t, TestDataDir, paths)

	const (
		runSrc = "letters.LetterUse.run(A)"
		aHi    = "letters.A.hi()"
		aCtor  = "letters.A.A()"
		aStat  = "letters.A.staticHi()"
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

	assertRel(model.Parameter, runSrc, "letters.A")
	assertRel(model.Return, "letters.LetterUse.make()", "letters.A")
	assertRel(model.Cast, runSrc, "letters.A")
	assertRel(model.Create, runSrc, "letters.A")
	for _, tgt := range []string{aHi, aCtor, aStat} {
		assertRel(model.Call, runSrc, tgt)
	}
	assertRel(model.Extend, "letters.SubA", "letters.A")
	// 类型变量上界 `<T extends A>` 的接收者按上界解析。
	assertRel(model.Call, "letters.Bounded.run(T)", aHi)

	// 单字母类作为泛型实参：Box<A> 具体化后 W<A>.value() 返回 A，链尾必须命中 A.hi。
	if rel := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == runSrc && r.Target.QualifiedName == aHi &&
			r.Mores["java.rel.raw_text"] == "box.wrapped().value().hi()"
	}); rel == nil {
		t.Errorf("泛型实参 A 在链式具体化中丢失：box.wrapped().value().hi() -> %s 未找到", aHi)
	}

	// 负例：不得产生以类型变量名/裸单字母为前缀的伪外部符号。
	for _, r := range rels {
		if r.Type != model.Call || r.Target == nil || !r.Target.IsFormExternal {
			continue
		}
		qn := r.Target.QualifiedName
		if strings.HasPrefix(qn, "A.") || strings.HasPrefix(qn, "T.") ||
			strings.Contains(qn, ".wrapped().value()") {
			t.Errorf("单字母真实类/类型变量产生伪外部 CALL：%s", qn)
		}
	}
}
