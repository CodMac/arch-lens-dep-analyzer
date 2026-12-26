package test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExtractorMethodRefImportShadow 回归：单类型导入优先于同包同名类型（JLS §7.5.1），
// 方法引用接收者的类型名必须按导入解析，而不是被同包同名类抢占。
//
// 覆盖两类根因：
//  1. 作用域回溯（ResolveVar）在包层级命中同包顶层类型，绕过单类型导入；
//  2. 单大写字母类名被 IsTypeVariable 误判为泛型类型变量而直接放弃解析。
func TestExtractorMethodRefImportShadow(t *testing.T) {
	root := filepath.Join(RepoRoot(), "x", "java", "testdata", "extractor", "import_shadow")
	paths := []string{
		filepath.Join(root, "beans", "Bean.java"),
		filepath.Join(root, "p1", "AResource.java"),
		filepath.Join(root, "p2", "AResource.java"),
		filepath.Join(root, "p2", "ShadowUser.java"),
		filepath.Join(root, "p2", "BeanUser.java"),
	}
	_, rels := RunExtraction(t, root, paths)

	assertCall := func(src, tgt string) {
		t.Helper()
		if rel := findRel(rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source != nil && r.Target != nil &&
				r.Source.QualifiedName == src && r.Target.QualifiedName == tgt &&
				!r.Target.IsFormExternal
		}); rel == nil {
			t.Errorf("CALL %s -> %s (internal) 未找到", src, tgt)
		}
	}

	// import p1.AResource 必须优先于同包 p2.AResource。
	assertCall("p2.ShadowUser.run()", "p1.AResource.getAnotherString()")
	// 单大写字母类名 Bean 不是泛型类型变量，方法引用应解析到真实方法。
	assertCall("p2.BeanUser.run()", "beans.Bean.getName()")
	assertCall("p2.BeanUser.run()", "beans.Bean.setName(String)")

	// 不得把同包同名类当作方法引用接收者。
	for _, r := range rels {
		if r.Type == model.Call && r.Target != nil &&
			r.Target.QualifiedName == "p2.AResource.getAnotherString()" {
			t.Errorf("方法引用被同包同名类抢占：%s -> %s", r.Source.QualifiedName, r.Target.QualifiedName)
		}
	}
}
