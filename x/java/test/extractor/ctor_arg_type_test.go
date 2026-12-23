package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorCtorDelegationArgType 回归：实参为 `new X(...)` 时的重载消歧。
// `new Model()` 必须按单类型导入解析为 ext.Model，而不是同包同名 LocalModel；
// 否则构造器委托 this(...) 与普通 new 调用都会错选先声明的重载。
func TestExtractorCtorDelegationArgType(t *testing.T) {
	paths := javatest.ResolvePaths(t,
		"extractor/ctor_arg_type/a",
		"extractor/ctor_arg_type/b",
		"extractor/ctor_arg_type/pkg")
	root := filepath.Join(javatest.TestDataDir, "extractor", "ctor_arg_type")
	_, rels := javatest.RunExtraction(t, root, paths)

	const (
		cls      = "com.example.rel.ctorarg.Delegating"
		ctorWant = cls + ".Delegating(com.example.rel.ctorarg.a.Model)"
		ctorSame = cls + ".Delegating(com.example.rel.ctorarg.b.Model)"
	)

	hasCtor := func(src string) bool {
		for _, r := range rels {
			if r.Type == model.Call && r.Source != nil && r.Target != nil &&
				r.Source.QualifiedName == src && r.Target.QualifiedName == ctorWant {
				return true
			}
		}
		return false
	}

	if !hasCtor(cls + ".Delegating()") {
		t.Errorf("this(new Model()) 应解析到 %s", ctorWant)
	}
	if !hasCtor(cls + ".create()") {
		t.Errorf("new Delegating(new Model()) 应解析到 %s", ctorWant)
	}

	for _, r := range rels {
		if r.Type == model.Call && r.Source != nil && r.Target != nil &&
			(r.Source.QualifiedName == cls+".Delegating()" || r.Source.QualifiedName == cls+".create()") &&
			r.Target.QualifiedName == ctorSame {
			t.Errorf("%s 误命中同包重载 %s", r.Source.QualifiedName, ctorSame)
		}
	}

	// 同一歧义也存在于 cast / array_creation 实参：都必须按单类型导入选 a.Model。
	for _, c := range []struct{ src, tgt string }{
		{cls + ".useCast(Object)", cls + ".take(com.example.rel.ctorarg.a.Model)"},
		{cls + ".useArray()", cls + ".takeArray(com.example.rel.ctorarg.a.Model[])"},
	} {
		found := false
		for _, r := range rels {
			if r.Type == model.Call && r.Source != nil && r.Target != nil &&
				r.Source.QualifiedName == c.src && r.Target.QualifiedName == c.tgt {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s 应命中 %s", c.src, c.tgt)
		}
	}
}
