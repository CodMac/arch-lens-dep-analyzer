package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestAnnotationElementNameNotUse 注解实参的「元素名」不是值引用：
// `@MagicFlags(flags = {A, B})` 中 `flags` 是注解成员名，只有 A/B 是被引用符号。
//
// 若把元素名当 id_atom 解析，会按词法作用域命中同类同名字段并产出虚假 USE
// （本仓 ActiveJ 的 `@MagicConstant(flags = {...})` 命中本类字段 flags，形成自环 USE）。
func TestAnnotationElementNameNotUse(t *testing.T) {
	const pkg = "com.example.rel.use.annotationargname"
	const cls = pkg + ".AnnotationArgName"
	const annotLine = 12

	paths := javatest.ResolvePaths(t, "extractor/annotation_arg_name")
	root := filepath.Join(javatest.TestDataDir, "extractor", "annotation_arg_name")
	_, rels := javatest.RunExtraction(t, root, paths)

	// 元素名 flags 不得产出任何 USE。
	for _, r := range rels {
		if r.Type != model.Use || r.Target == nil {
			continue
		}
		if r.Target.QualifiedName == cls+".flags" {
			t.Errorf("注解元素名 flags 被当成值引用产出 USE: source=%q target=%q line=%v",
				r.Source.QualifiedName, r.Target.QualifiedName, r.Location)
		}
	}

	// 元素值 A / B 仍必须产出 USE（只去掉元素名，不能误伤元素值）。
	for _, name := range []string{"A", "B"} {
		want := cls + "." + name
		found := false
		for _, r := range rels {
			if r.Type != model.Use || r.Target == nil || r.Location == nil {
				continue
			}
			if r.Target.QualifiedName == want && r.Location.StartLine == annotLine {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("注解元素值 %s 的 USE 丢失（source 应为 %s.annotated()）", want, cls)
		}
	}
}
