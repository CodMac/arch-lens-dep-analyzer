package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorGenericReturnSubstitution 回归：接收者泛型实参参与方法返回类型具体化。
// Pair<String, Dest>.second() 的 B 与 Box<Dest>.get() 的 T 都应具体化为 Dest，
// 使后续 `.address` 解析到 Dest.address，而不是把目标错归为接收者方法。
func TestExtractorGenericReturnSubstitution(t *testing.T) {
	paths := javatest.ResolvePaths(t, "extractor/generic_return_subst/pkg")
	root := filepath.Join(javatest.TestDataDir, "extractor", "generic_return_subst")
	_, rels := javatest.RunExtraction(t, root, paths)

	const (
		cls    = "com.example.rel.genericret.GenericReturnSubst."
		user   = cls + "User."
		field  = cls + "Dest.address"
		method = model.Method
	)

	cases := []struct {
		relType model.DependencyType
		src     string
	}{
		{model.Assign, user + "copyFromPair(Pair)"},
		{model.Assign, user + "copyFromBox(Box)"},
		{model.Use, user + "readFromPair(Pair)"},
		{model.Use, user + "readFromBox(Box)"},
	}
	for _, c := range cases {
		found := false
		for _, r := range rels {
			if r.Type != c.relType || r.Source == nil || r.Target == nil || r.Source.QualifiedName != c.src {
				continue
			}
			if r.Target.QualifiedName == field && r.Target.Kind == model.Field {
				found = true
			}
			if r.Target.Kind == method {
				t.Errorf("%s 的 %s 目标退化为方法：%s", c.src, c.relType, r.Target.QualifiedName)
			}
		}
		if !found {
			t.Errorf("%s 缺少 %s -> %s（FIELD）", c.src, c.relType, field)
		}
	}
}
