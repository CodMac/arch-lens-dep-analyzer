package linker_test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// TestLinkerCppTopology Linker 产出的文件/命名空间拓扑：
// File → 顶层元素、Namespace → SubNamespace、Namespace → File，
// 类外定义作为文件根，类内成员不作为文件子节点。
func TestLinkerCppTopology(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/base", "*.c", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	cases := []struct {
		name string
		src  string
		tgt  string
	}{
		{"Namespace→SubNamespace", "app", "app::core"},
		{"Namespace→File", "app", "collector/base/basic.cpp"},
		{"File→顶层类型", "collector/base/basic.cpp", "app::Box"},
		{"File→类外定义", "collector/base/basic.cpp", "app::core::Base::helper()"},
	}
	for _, c := range cases {
		c := c
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Contain && r.Source.QualifiedName == c.src &&
				r.Target.QualifiedName == c.tgt
		})
	}

	// 类内成员（字段/方法声明）不是文件子节点。
	for _, target := range []string{"app::core::Base::m_val", "app::Box::run(int)"} {
		target := target
		if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Contain && r.Source.Kind == model.File &&
				r.Source.QualifiedName == "collector/base/basic.cpp" &&
				r.Target.QualifiedName == target
		}) {
			t.Errorf("File should not directly contain class member %s", target)
		}
	}
}

// TestLinkerCppOverride 派生方法 → 基类方法的 OVERRIDE 关系（含多级/多继承）。
func TestLinkerCppOverride(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/inherit", "inh.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	pairs := [][2]string{
		{"Overrider::fa()", "BaseA::fa()"},
		{"FinalDerived::fb()", "BaseB::fb()"},
	}
	for _, p := range pairs {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Override &&
				r.Source.QualifiedName == p[0] &&
				r.Target.QualifiedName == p[1]
		})
	}
	// 非覆盖的 final 方法不产 OVERRIDE。
	if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Override && r.Source.QualifiedName == "Overrider::extra()"
	}) {
		t.Errorf("non-override method should not produce OVERRIDE")
	}
}

// TestLinkerCppOverrideForwardDecl 同 QN 的前向声明位于定义文件之后时，
// 不得遮蔽定义元素，否则基类链丢失导致 OVERRIDE 不产出。
func TestLinkerCppOverrideForwardDecl(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/inherit_fwd", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Override &&
			r.Source.QualifiedName == "FwdDerived::run()" &&
			r.Target.QualifiedName == "FwdBase::run()"
	})
}

// TestLinkerCppImplLinkDirection ImplLink 方向为定义 → 声明，且只声明不建链。
func TestLinkerCppImplLinkDirection(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/base", "*.c", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "add(int,int)" &&
			r.Source.Kind == model.Function && r.Target.Kind == model.FunctionDecl
	})
}

// TestLinkerCppImplLinkKeytype 类模板成员的声明/定义参数 WithQN 展开不一致
// （声明侧 `Dict::key_type`、定义侧模板参数名）时，仍按相同 QN 配对。
// `operator =` 与 `operator=` 的空白差异同样不应阻断配对。
func TestLinkerCppImplLinkKeytype(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "linker/cpp/impl_keytype", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	for _, qn := range []string{
		"kt::Dict::find(const key_type&) const",
		"kt::Dict::operator=(const Dict&)",
	} {
		qn := qn
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink &&
				r.Source.QualifiedName == qn && r.Source.Kind == model.Method &&
				r.Source.Path == "linker/cpp/impl_keytype/kt.cpp" &&
				r.Target.QualifiedName == qn && r.Target.Kind == model.MethodDecl &&
				r.Target.Path == "linker/cpp/impl_keytype/kt.h"
		})
	}
}

// TestLinkerCppVariableImplLink extern 全局变量的声明/定义建 ImplLink（定义 → 声明）。
func TestLinkerCppVariableImplLink(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/decl_def", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink &&
			r.Source.QualifiedName == "extern_var" && r.Source.Kind == model.Variable &&
			r.Source.Path == "collector/cpp/decl_def/decl_def.cpp" &&
			r.Target.QualifiedName == "extern_var" && r.Target.Kind == model.Variable &&
			r.Target.Path == "collector/cpp/decl_def/decl_def.h"
	})
}

// TestLinkerCppVariableImplLinkElaborated 变量 ImplLink 签名归一化 elaborated-type 关键字：
// 声明侧 `extern struct ElabNode elab_shared;`、定义侧 `ElabNode elab_shared;` 仍能配对。
func TestLinkerCppVariableImplLinkElaborated(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/decl_def/elab", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink &&
			r.Source.QualifiedName == "elab_shared" && r.Source.Kind == model.Variable &&
			r.Source.Path == "collector/cpp/decl_def/elab/elab.cpp" &&
			r.Target.QualifiedName == "elab_shared" && r.Target.Kind == model.Variable &&
			r.Target.Path == "collector/cpp/decl_def/elab/elab.h"
	})
}
