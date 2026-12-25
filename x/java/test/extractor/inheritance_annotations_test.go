package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorInheritanceTypeUseAnnotations type-use 注解可修饰继承子句中的类型
// （`extends @Marker Base` / `implements @Marker I` / `interface X extends @Marker J`）。
// 清洗父类型文本时必须剥离注解，否则父类型名变成「Marker Base」而解析失败，
// EXTEND/IMPLEMENT 目标错误、继承成员解析断链。
func TestExtractorInheritanceTypeUseAnnotations(t *testing.T) {
	const pkg = "x.anno"

	paths := javatest.ResolvePaths(t, "extractor/inheritance_annotations/x/anno")
	root := filepath.Join(javatest.TestDataDir, "extractor", "inheritance_annotations")
	_, rels := javatest.RunExtraction(t, root, paths)

	for _, c := range []struct {
		typ         model.DependencyType
		src, target string
	}{
		{model.Extend, pkg + ".AnnotChild", pkg + ".Base"},
		{model.Implement, pkg + ".AnnotImpl", pkg + ".RootI"},
		{model.Implement, pkg + ".AnnotImpl", pkg + ".OtherI"},
		{model.Extend, pkg + ".SubI", pkg + ".RootI"},
		{model.Extend, pkg + ".SubI", pkg + ".OtherI"},
		{model.Extend, pkg + ".AnnotGeneric", pkg + ".GenericBase"},
		{model.Call, pkg + ".AnnotChild.run()", pkg + ".Base.hi()"},
		{model.Call, pkg + ".AnnotGeneric.run()", pkg + ".GenericBase.hi()"},
	} {
		if !hasRelTarget(rels, c.typ, c.src, c.target) {
			t.Errorf("%s %s 应指向 %s", c.typ, c.src, c.target)
		}
	}
}

// hasRelTarget 判断是否存在指定类型、指定 Source→Target QN 的关系。
func hasRelTarget(rels []*model.DependencyRelation, typ model.DependencyType, src, target string) bool {
	for _, r := range rels {
		if r.Type == typ && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == src && r.Target.QualifiedName == target {
			return true
		}
	}
	return false
}
