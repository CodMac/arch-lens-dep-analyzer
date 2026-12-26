package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExtractorAnnotationWildcardImportSugar 回归「通配导入的外部注解被 desugar 合成同名嵌套类抢占」。
// `import lombok.*;` + `@Builder` 时，desugar 会合成 `<类>.Builder`（IsFormSugar），
// 注解位置不得绑定到该合成类型，而应解析为外部 lombok.Builder。
func TestExtractorAnnotationWildcardImportSugar(t *testing.T) {
	paths := resolveSuitePaths(t, "annotation_wildcard_sugar")
	gc, rels := RunExtraction(t, "x/java/testdata", paths)

	const (
		classQN   = "com.example.rel.annotation_wildcard.WildSugar"
		sugarQN   = "com.example.rel.annotation_wildcard.WildSugar.Builder"
		externalQ = "lombok.Builder"
	)

	// 前置：desugar 确实合成了 WildSugar.Builder（否则负面断言空转）。
	sugar, ok := gc.FindByQualifiedName(sugarQN)
	if !ok || sugar.Element == nil || !sugar.Element.IsFormSugar {
		t.Fatalf("前置失败：未找到合成的 %s（sugar）", sugarQN)
	}

	// 1. @Builder -> lombok.Builder（外部）。
	if ext := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Annotation && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == classQN && r.Target.QualifiedName == externalQ && r.Target.IsFormExternal
	}); ext == nil {
		t.Errorf("ANNOTATION %s -> %s (external) 未找到：@Builder 应解析为 lombok.Builder", classQN, externalQ)
	}

	// 2. 负面：不得绑定到合成的 WildSugar.Builder。
	if bad := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Annotation && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == classQN && r.Target.QualifiedName == sugarQN
	}); bad != nil {
		t.Errorf("ANNOTATION %s -> %s 不应存在：通配导入的外部注解被合成类型抢占", classQN, sugarQN)
	}
}
