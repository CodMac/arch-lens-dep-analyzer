package test

import (
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExtractorUnknownReceiverNoPseudoCall 系统性回归「接收者声明类型不可知
// （lambda 推断形参 inferred / var）时不产任何 CALL 伪符号」。
//
// 覆盖：普通方法调用、链式调用、字段访问、方法引用、var 局部变量、增强 for 的 var、
// try-with-resources 的 var；同时用真实包名 inferred 与已知外部类型做反例，
// 确保修复不是按名字盲目过滤。
func TestExtractorUnknownReceiverNoPseudoCall(t *testing.T) {
	paths := resolveSuitePaths(t, "unknown_receiver/recv", "unknown_receiver/inferredpkg")
	_, rels := RunExtraction(t, TestDataDir, paths)

	// 只统计非构造器 CALL：`new Item()` 的构造调用是确定的合法关系。
	callSources := func(src string) int {
		n := 0
		for _, r := range rels {
			if r.Type != model.Call || r.Source == nil || r.Source.QualifiedName != src {
				continue
			}
			if isCtor, _ := r.Mores["java.rel.call.is_constructor"].(bool); isCtor {
				continue
			}
			n++
		}
		return n
	}

	// 这些方法体内的接收者类型全部不可知（inferred / var），不得产出任何 CALL。
	// 旧缺陷会产出 x.getName() / var.getName() / it.getName() / r.read() 等伪符号，
	// 或链式 lambda$N.x.getName()。
	for _, src := range []string{
		"recv.VarUse.run()",
		"recv.ForVar.run(List)",
		"recv.TryVar.run()",
		"recv.InferUser.run(List).lambda$1",
		"recv.InferUser.run(List).lambda$2",
	} {
		if n := callSources(src); n != 0 {
			t.Errorf("%s 不应产出 CALL（接收者类型不可知），实际 %d 条", src, n)
		}
	}

	// 任何外部 CALL 都不得是变量名/未知类型拼出的伪符号。
	for _, r := range rels {
		if r.Type != model.Call || r.Target == nil || !r.Target.IsFormExternal {
			continue
		}
		qn := r.Target.QualifiedName
		for _, bad := range []string{
			"x.getName", "x.getChild", "var.", ".var.", "inferred.getName",
			"it.getName", "r.read", "v.getName", "v.getChild", "v.name",
		} {
			if strings.Contains(qn, bad) {
				t.Errorf("未知接收者产生伪外部 CALL：%s（命中 %q）", qn, bad)
			}
		}
	}

	// 反例 1：真实包名 inferred 的内部类型必须正常解析（不得按名字误杀）。
	if rel := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == "inferred.PkgUser.run()" &&
			r.Target.QualifiedName == "inferred.PkgUser.getName()" && !r.Target.IsFormExternal
	}); rel == nil {
		t.Error("真实包 inferred 的内部调用 inferred.PkgUser.getName() 未解析")
	}

	// 反例 2：已知外部类型接收者仍应产出外部 CALL（修复不得过度抑制）。
	if rel := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == "recv.VarUse.ext(java.io.File)" &&
			r.Target.QualifiedName == "java.io.File.getName()" && r.Target.IsFormExternal
	}); rel == nil {
		t.Error("已知外部类型接收者 java.io.File.getName() 被误抑制")
	}

	// 反例 3：推断形参作为实参时的重载消解，不得回退到外层类同名方法。
	// 外层 OverloadInfer.getName() 返回 Integer，参数类型实为 Item.getName() 的 String。
	if rel := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == "recv.OverloadInfer.run(List).lambda$1" &&
			r.Target.QualifiedName == "recv.OverloadInfer.take(String)" && !r.Target.IsFormExternal
	}); rel == nil {
		t.Error("推断形参实参类型被外层同名方法污染：take(String) 未命中")
	}
	if rel := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == "recv.OverloadInfer.run(List).lambda$1" &&
			r.Target.QualifiedName == "recv.OverloadInfer.take(Integer)"
	}); rel != nil {
		t.Error("推断形参实参类型被外层 OverloadInfer.getName() 污染，错误命中 take(Integer)")
	}
}
