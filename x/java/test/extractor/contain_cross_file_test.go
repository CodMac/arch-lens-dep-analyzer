package extractor_test

import (
	"path/filepath"
	"strings"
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

	// 举一反三：所有「词法/宿主」关系都必须按文件上下文解析，不能命中另一份副本。
	// 1) 构造器 RETURN 的目标宿主类必须与构造器同文件。
	// 2) 同 QN 嵌套类型 p.CrossA.Helper 及其成员：a 文件的引用只能指向 a 的 Helper，
	//    b 文件只能指向 b 的 Helper（两份 Helper 成员不同，串挂会解析到对方的方法）。
	isA := func(p string) bool {
		return strings.HasSuffix(filepath.ToSlash(p), "contain_cross_file/a/CrossA.java")
	}
	isB := func(p string) bool {
		return strings.HasSuffix(filepath.ToSlash(p), "contain_cross_file/b/CrossA.java")
	}
	helperRefs := 0
	for _, rel := range rels {
		if rel.Source == nil || rel.Target == nil {
			continue
		}
		if rel.Type == model.Return && strings.HasSuffix(rel.Source.QualifiedName, ".CrossA()") {
			if isA(rel.Source.Path) && !isA(rel.Target.Path) {
				t.Errorf("ctor RETURN 跨文件: %s(%s) -> %s(%s)",
					rel.Source.QualifiedName, rel.Source.Path, rel.Target.QualifiedName, rel.Target.Path)
			}
			if isB(rel.Source.Path) && !isB(rel.Target.Path) {
				t.Errorf("ctor RETURN 跨文件: %s(%s) -> %s(%s)",
					rel.Source.QualifiedName, rel.Source.Path, rel.Target.QualifiedName, rel.Target.Path)
			}
		}
		tqn := rel.Target.QualifiedName
		if tqn != "p.CrossA.Helper" && !strings.HasPrefix(tqn, "p.CrossA.Helper.") {
			continue
		}
		helperRefs++
		if isA(rel.Source.Path) && rel.Target.Path != "" && !isA(rel.Target.Path) {
			t.Errorf("a 文件引用 Helper 串到其它文件: [%s] %s(%s) -> %s(%s)",
				rel.Type, rel.Source.QualifiedName, rel.Source.Path, tqn, rel.Target.Path)
		}
		if isB(rel.Source.Path) && rel.Target.Path != "" && !isB(rel.Target.Path) {
			t.Errorf("b 文件引用 Helper 串到其它文件: [%s] %s(%s) -> %s(%s)",
				rel.Type, rel.Source.QualifiedName, rel.Source.Path, tqn, rel.Target.Path)
		}
	}
	if helperRefs == 0 {
		t.Fatalf("expected Helper references to be extracted")
	}
}

// TestConstructorReturnSameFile 是上述不变量的独立用例：跨文件同名类的构造器
// 隐式 RETURN 只能指向同文件宿主类（不依赖 CONTAIN 断言即可单独定位回归）。
func TestConstructorReturnSameFile(t *testing.T) {
	paths := javatest.ResolvePaths(t, "extractor/contain_cross_file/a", "extractor/contain_cross_file/b")
	root := filepath.Join(javatest.TestDataDir, "extractor", "contain_cross_file")
	_, rels := javatest.RunExtraction(t, root, paths)

	count := 0
	for _, rel := range rels {
		if rel.Type != model.Return || rel.Source == nil || rel.Target == nil {
			continue
		}
		if !strings.HasSuffix(rel.Source.QualifiedName, ".CrossA()") {
			continue
		}
		count++
		if rel.Source.Path != rel.Target.Path {
			t.Errorf("构造器 RETURN 目标不在同文件: %s(%s) -> %s(%s)",
				rel.Source.QualifiedName, rel.Source.Path, rel.Target.QualifiedName, rel.Target.Path)
		}
	}
	if count < 2 {
		t.Fatalf("expected 2 constructor RETURN edges, got %d", count)
	}
}
