package extractor_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorForHeaderVariableScope for 语句头部声明的变量，其作用域是整个 for
// 语句（含初始化/条件/更新与循环体）。Collector 把头部变量挂到循环体 block$N，
// 但 block$N 的 Location 原仅覆盖循环体，导致头部位置（初始化、条件、更新）解析
// 该变量时找不到 block，退化为方法/同名方法目标。
func TestExtractorForHeaderVariableScope(t *testing.T) {
	const cls = "x.forscope.ForScope"

	paths := javatest.ResolvePaths(t, "extractor/for_scope/x/forscope")
	root := filepath.Join(javatest.TestDataDir, "extractor", "for_scope")
	_, rels := javatest.RunExtraction(t, root, paths)

	// 头部初始化（=）与更新（--）都指向循环体块下的变量。
	for _, src := range []string{cls + ".loop(Entry)", cls + ".condOnly(Entry,int)"} {
		varBlock := src + ".block$1.length"
		found := false
		for _, r := range rels {
			if r.Type != model.Assign || r.Source == nil || r.Target == nil || r.Source.QualifiedName != src {
				continue
			}
			if strings.HasSuffix(r.Target.QualifiedName, ".length") {
				found = true
				if r.Target.QualifiedName != varBlock {
					t.Errorf("%s 的 ASSIGN 目标应为变量 %s，实际 %s", src, varBlock, r.Target.QualifiedName)
				}
			}
			if strings.HasSuffix(r.Target.QualifiedName, "Entry.length()") {
				t.Errorf("%s 的 ASSIGN 不应指向方法 %s", src, r.Target.QualifiedName)
			}
		}
		if !found {
			t.Errorf("%s 缺少对循环头变量 length 的 ASSIGN", src)
		}
	}

	// 条件与循环体中的 USE 指向同一变量。
	loopVar := cls + ".loop(Entry).block$1.length"
	if !hasUseTarget(rels, cls+".loop(Entry)", loopVar) {
		t.Errorf("%s 中条件/循环体对 length 的 USE 应指向 %s", cls+".loop(Entry)", loopVar)
	}

	// try-with-resources 资源变量同样声明在语句头：初始化动作必须指向该变量。
	for _, r := range rels {
		if r.Type == model.Assign && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == cls+".tryResource(Entry)" &&
			strings.HasSuffix(r.Target.QualifiedName, ".length") {
			if r.Target.Kind != model.Variable {
				t.Errorf("tryResource 的资源变量 ASSIGN 目标应为 VARIABLE，实际 %s", r.Target.Kind)
			}
			if !strings.HasPrefix(r.Target.QualifiedName, cls+".tryResource(Entry)") {
				t.Errorf("tryResource 的资源变量应解析到本方法作用域变量，实际 %s", r.Target.QualifiedName)
			}
		}
	}

	// if 条件中的 pattern 变量在条件处即被引用，作用域需覆盖 if 头。
	patternUse := false
	for _, r := range rels {
		if r.Type == model.Use && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == cls+".patternVar(Entry)" &&
			strings.HasSuffix(r.Target.QualifiedName, ".length") {
			if r.Target.Kind != model.Variable {
				t.Errorf("patternVar 中 length 的 USE 目标应为 VARIABLE，实际 %s", r.Target.Kind)
			}
			if !strings.HasPrefix(r.Target.QualifiedName, cls+".patternVar(Entry)") {
				t.Errorf("patternVar 中的 length 应解析到本方法作用域变量，实际 %s", r.Target.QualifiedName)
			}
			patternUse = true
		}
	}
	if !patternUse {
		t.Error("patternVar 中条件处对 pattern 变量 length 的 USE 缺失")
	}
}

// TestExtractorForHeaderVariableScopeMatrix 覆盖头部变量的多声明、顺序复用与
// 嵌套/同名场景：每处引用必须解析到其所属语句体块下的变量，不能跨块串扰。
func TestExtractorForHeaderVariableScopeMatrix(t *testing.T) {
	const cls = "x.forscope.ForScope"

	paths := javatest.ResolvePaths(t, "extractor/for_scope/x/forscope")
	root := filepath.Join(javatest.TestDataDir, "extractor", "for_scope")
	_, rels := javatest.RunExtraction(t, root, paths)

	expectUses := []struct{ src, target string }{
		{cls + ".multiDecl()", cls + ".multiDecl().block$1.a"},
		{cls + ".multiDecl()", cls + ".multiDecl().block$1.b"},
		{cls + ".sequential()", cls + ".sequential().block$1.idx"},
		{cls + ".sequential()", cls + ".sequential().block$2.idx"},
		{cls + ".nested()", cls + ".nested().block$1.row"},
		{cls + ".nested()", cls + ".nested().block$1.block$1.row2"},
	}
	for _, c := range expectUses {
		if !hasUseTarget(rels, c.src, c.target) {
			t.Errorf("%s 应出现对 %s 的 USE", c.src, c.target)
		}
	}

	// 顺序两个 for 的初始化/更新分别落到各自块。
	for _, target := range []string{
		cls + ".sequential().block$1.idx",
		cls + ".sequential().block$2.idx",
	} {
		found := false
		for _, r := range rels {
			if r.Type == model.Assign && r.Source != nil && r.Target != nil &&
				r.Source.QualifiedName == cls+".sequential()" && r.Target.QualifiedName == target {
				found = true
			}
		}
		if !found {
			t.Errorf("%s 缺少对 %s 的 ASSIGN", cls+".sequential()", target)
		}
	}
}
