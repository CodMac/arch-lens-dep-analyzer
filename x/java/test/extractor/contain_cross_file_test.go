package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestContainCrossFileDuplicateQN 验证跨文件同名（同包同名类）时，
// CONTAIN 父元素必须按文件上下文解析，不能串到另一份同名类的成员。
func TestContainCrossFileDuplicateQN(t *testing.T) {
	paths := javatest.ResolvePaths(t, "extractor/contain_cross_file/a", "extractor/contain_cross_file/b")
	root := filepath.Join(javatest.TestDataDir, "extractor", "contain_cross_file")

	_, rels := javatest.RunExtraction(t, root, paths)
	cross, owned := 0, 0
	for _, rel := range rels {
		if rel.Type != model.Contain || rel.Source == nil || rel.Target == nil {
			continue
		}
		sp, tp := rel.Source.Path, rel.Target.Path
		if sp == "" || tp == "" || rel.Source.Kind == model.File {
			continue
		}
		if sp != tp {
			cross++
			t.Errorf("cross-file CONTAIN: %s(%s) -> %s(%s)", rel.Source.QualifiedName, sp, rel.Target.QualifiedName, tp)
			continue
		}
		owned++
	}
	if cross != 0 {
		t.Fatalf("expected no cross-file CONTAIN, got %d", cross)
	}
	// 两个文件的字段/方法都应挂回各自的 CrossA 下。
	if owned < 4 {
		t.Fatalf("expected at least 4 same-file CONTAIN edges, got %d", owned)
	}
}
