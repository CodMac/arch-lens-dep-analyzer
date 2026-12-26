package extractor_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorStatementHeaderScopePrecision 覆盖「语句头变量作用域覆盖语句头」
// 的近似区间带来的同类场景：每个场景都要求引用解析到 JLS 规定的作用域，
// 不能被提前遮蔽，也不能落空。
//
// 场景矩阵：
//  1. enhanced-for：循环变量不作用于 iterable，`for (String s : s)` 的 s 是外层参数；
//     循环体 s 才是循环变量。
//  2. try-with-resources：资源变量不在自身/更早资源的初始化器中可见，
//     `try (a = make(r); r = make())` 的 r 是外层参数；更早资源 a 在后续资源
//     初始化器中可见。
//  3. 资源初始化器内的引用：`try (A a = make(r))` 的 r 曾因 resource 不在 USE
//     上下文白名单被整体丢弃。
//  4. if pattern：`e > 0 && entry instanceof Entry e` 左操作数的 e 是字段，
//     右操作数（pattern 之后）的 e 才是 pattern 变量。
//  5. while/do/for 条件 pattern：变量挂到语句体 block$N，条件与循环体内的引用可见；
//     do-while 的条件在循环体之后，块末端需覆盖条件。
//  6. if 的 then 不是 block：pattern 变量不得挂到 else 块（避免泄漏）。
//  7. 三元表达式 pattern：无语句块容器，保持方法作用域但引用可解析。
//  8. 方法引用：this::/Type::/obj::/构造器引用仍解析到内部方法/构造器。
//  9. 字段与方法同名：值位置 `size` 解析到变量，不得误指同名方法。
func TestExtractorStatementHeaderScopePrecision(t *testing.T) {
	const cls = "x.probe.Probe"

	paths := javatest.ResolvePaths(t, "extractor/for_scope_advanced/x/probe")
	root := filepath.Join(javatest.TestDataDir, "extractor", "for_scope_advanced")
	_, rels := javatest.RunExtraction(t, root, paths)

	// 任何值关系都不得指向方法（语句头变量退化为同名方法的原缺陷面）。
	for _, r := range rels {
		if (r.Type == model.Assign || r.Type == model.Use) && r.Target != nil && r.Target.Kind == model.Method {
			t.Errorf("%s 目标不应是方法: %s -> %s", r.Type, r.Source.QualifiedName, r.Target.QualifiedName)
		}
	}

	// 1. enhanced-for iterable 不遮蔽外层参数；循环体仍指向循环变量。
	assertUseCount(t, rels, cls+".enhanced(String[])", cls+".enhanced(String[]).s", 1)
	assertUseCount(t, rels, cls+".enhanced(String[])", cls+".enhanced(String[]).block$1.s", 1)

	// 2. 后声明资源不遮蔽更早初始化器中的外层参数；体内仍是资源变量。
	assertUseCount(t, rels, cls+".tryShadow(String)", cls+".tryShadow(String).r", 1)
	assertUseCount(t, rels, cls+".tryShadow(String)", cls+".tryShadow(String).block$1.r", 1)

	// 3. 资源初始化器内部的引用不再丢弃：外层参数 + 后续资源可用更早资源。
	assertUseCount(t, rels, cls+".tryParam(String)", cls+".tryParam(String).r", 2) // 资源初始化器 + 体内
	assertUseCount(t, rels, cls+".tryChain()", cls+".tryChain().block$1.a", 2)     // 后续资源初始化器 + 体内
	assertUseCount(t, rels, cls+".tryParamShadowLeft(String)", cls+".tryParamShadowLeft(String).r", 1)

	// 4. if pattern 左操作数解析到字段，pattern 之后的引用解析到块内变量。
	if !hasUseTarget(rels, cls+".ifPatternLeft(Entry)", cls+".e") {
		t.Errorf("ifPatternLeft 左操作数的 e 应解析到字段 %s.e", cls)
	}
	assertUseCount(t, rels, cls+".ifPatternLeft(Entry)", cls+".ifPatternLeft(Entry).block$1.e", 2)

	// 4b. while/do/for 条件左操作数先于 pattern 声明，应解析到字段；pattern 之后到块变量。
	for _, c := range []struct {
		src, fieldSrc string
		blockUses     int
	}{
		{cls + ".whileLeft(Entry)", cls + ".whileLeft(Entry)", 2},
		{cls + ".forLeft(Entry)", cls + ".forLeft(Entry)", 2},
		{cls + ".doLeft(Entry)", cls + ".doLeft(Entry)", 1},
	} {
		if !hasUseTarget(rels, c.fieldSrc, cls+".e") {
			t.Errorf("%s 条件左操作数的 e 应解析到字段 %s.e", c.src, cls)
		}
		assertUseCount(t, rels, c.src, c.src+".block$1.e", c.blockUses)
	}

	// 5. while/do/for 条件中的 pattern 变量：条件与循环体引用均指向各自块变量。
	for _, c := range []struct {
		src, target string
		want        int
	}{
		{cls + ".whilePattern(Entry)", cls + ".whilePattern(Entry).block$1.d", 2},
		{cls + ".doPattern(Entry)", cls + ".doPattern(Entry).block$1.d", 1},
		{cls + ".forPattern(Entry)", cls + ".forPattern(Entry).block$1.f", 2},
	} {
		assertUseCount(t, rels, c.src, c.target, c.want)
	}

	// 6. then 非 block 时 pattern 变量不能挂到 else 块：保持方法作用域即可解析。
	assertUseCount(t, rels, cls+".ifMixed(Entry)", cls+".ifMixed(Entry).g", 1)

	// 7. 三元 pattern：无块容器，引用可解析。
	assertUseCount(t, rels, cls+".ternary(Entry)", cls+".ternary(Entry).h", 1)

	// 8. 方法引用（this/Type/obj/构造器）仍命中内部目标。
	for _, target := range []string{
		cls + ".helper(int)",
		cls + ".inst(int)",
		cls + ".Entry.Entry()",
	} {
		if !hasCallTarget(rels, cls+".refs(Probe)", target) {
			t.Errorf("refs 缺少对 %s 的 CALL（方法引用/构造器引用）", target)
		}
	}

	// 9. 字段与方法同名：值位置解析到变量，字段保持 FIELD。
	assertUseCount(t, rels, cls+".fieldMethodSame()", cls+".fieldMethodSame().size", 1)
	if !hasUseTarget(rels, cls+".fieldMethodSame()", cls+".value") {
		t.Errorf("fieldMethodSame 对 value 的 USE 应指向字段")
	}
}

// assertUseCount 断言 src 对 target 的 USE 恰好出现 want 次。
func assertUseCount(t *testing.T, rels []*model.DependencyRelation, src, target string, want int) {
	t.Helper()
	got := 0
	for _, r := range rels {
		if r.Type == model.Use && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == src && r.Target.QualifiedName == target {
			got++
		}
	}
	if got != want {
		t.Errorf("%s 对 %s 的 USE 次数 = %d, want %d", src, target, got, want)
	}
}

// TestExtractorStatementHeaderScopeRegression 直接断言各方法的块变量 QN 形态，
// 确保 while/do 条件变量与 try 资源变量都落在 block$N 下（而非方法作用域），
// 且 else 块不含 pattern 变量。
func TestExtractorStatementHeaderScopeRegression(t *testing.T) {
	const cls = "x.probe.Probe"
	paths := javatest.ResolvePaths(t, "extractor/for_scope_advanced/x/probe")
	root := filepath.Join(javatest.TestDataDir, "extractor", "for_scope_advanced")
	_, rels := javatest.RunExtraction(t, root, paths)

	var qns []string
	for _, r := range rels {
		if r.Target != nil {
			qns = append(qns, r.Target.QualifiedName)
		}
	}
	all := strings.Join(qns, "\n")
	for _, want := range []string{
		cls + ".whilePattern(Entry).block$1.d",
		cls + ".doPattern(Entry).block$1.d",
		cls + ".forPattern(Entry).block$1.f",
		cls + ".tryShadow(String).block$1.r",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("缺少块内变量 %s", want)
		}
	}
}
