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

// TestLinkerCppImplLinkNestedInclude 嵌套目录中的显式相对 include（`../ofApp.h`）
// 与尖括号 include（`<helper.h>`）都必须按定义文件所在目录择近配对：
//   - app/sub/helper.cpp 只与 app/sub/helper.h 配对；
//   - other/helper.cpp 只与 other/helper.h 配对，不得挂到 app/sub/helper.h；
//   - app/sub/deep.cpp 的 `../ofApp.h` 与 app/ofApp.h 配对。
func TestLinkerCppImplLinkNestedInclude(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/impl_nested_include", ".h", ".cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	type pair struct{ src, dst string }
	want := []pair{
		{"linker/cpp/impl_nested_include/app/sub/helper.cpp", "linker/cpp/impl_nested_include/app/sub/helper.h"},
		{"linker/cpp/impl_nested_include/other/helper.cpp", "linker/cpp/impl_nested_include/other/helper.h"},
		{"linker/cpp/impl_nested_include/app/sub/deep.cpp", "linker/cpp/impl_nested_include/app/ofApp.h"},
		// Windows 反斜杠 include 与 '/' 路径同规范解析。
		{"linker/cpp/impl_nested_include/app/sub/win.cpp", "linker/cpp/impl_nested_include/app/ofApp.h"},
	}
	for _, w := range want {
		w := w
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink &&
				r.Source.Path == w.src && r.Source.Kind == model.Method &&
				r.Target.Path == w.dst && r.Target.Kind == model.MethodDecl
		})
	}
}

// TestLinkerCppImplLinkSameBasenameHeaders 不同目录存在同名头文件（各示例工程
// 各有 ofApp.h）时，ImplLink 只能与定义文件所在目录的同名头文件配对，
// 不得把所有同名头文件都视为可见，否则关系数呈乘积级膨胀。
func TestLinkerCppImplLinkSameBasenameHeaders(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/impl_dup_header", ".h", ".cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	var links []*model.DependencyRelation
	for _, r := range ec.Relations {
		if r.Type == model.ImplLink && r.Source.QualifiedName == "ofApp::setup()" {
			links = append(links, r)
		}
	}
	if len(links) != 2 {
		t.Fatalf("want 2 ImplLink for ofApp::setup(), got %d", len(links))
	}
	for _, r := range links {
		if r.Source.Path != "linker/cpp/impl_dup_header/a/ofApp.cpp" &&
			r.Source.Path != "linker/cpp/impl_dup_header/b/ofApp.cpp" {
			t.Errorf("unexpected ImplLink source path %q", r.Source.Path)
		}
		want := r.Source.Path[:len(r.Source.Path)-len("ofApp.cpp")] + "ofApp.h"
		if r.Target.Path != want {
			t.Errorf("ImplLink %s -> %s paired with foreign header %s (want %s)",
				r.Source.Path, r.Source.QualifiedName, r.Target.Path, want)
		}
	}
}

// TestLinkerCppImplLinkImplHeader 声明头末尾包含实现头（`Foo.hh` include
// `Foo-impl.hh`，类外成员定义写在 impl 头中）时，定义与声明属于同一翻译
// 单元，必须建 ImplLink。此前的可见性判定只认「定义文件 include 声明文件」，
// 漏掉这一反向形态，导致 seastar iostream/rpc 等大量 impl 头成员未配对。
func TestLinkerCppImplLinkImplHeader(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "linker/cpp/impl_header_inc", "*.hh", "*.cc")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	methods := []string{"Widget::size() const", "Widget::reset()"}
	for _, qn := range methods {
		qn := qn
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink &&
				r.Source.QualifiedName == qn && r.Source.Kind == model.Method &&
				r.Source.Path == "linker/cpp/impl_header_inc/widget-impl.hh" &&
				r.Target.QualifiedName == qn && r.Target.Kind == model.MethodDecl &&
				r.Target.Path == "linker/cpp/impl_header_inc/widget.hh"
		})
	}

	// 全局变量同样：extern 声明在 widget.hh，定义在 widget-impl.hh。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink &&
			r.Source.QualifiedName == "widget_count" &&
			r.Target.QualifiedName == "widget_count"
	})
}

// TestLinkerCppImplLinkSiblingHeaders 声明与定义分别位于两个兄弟头，
// 由第三个头同时包含（`rpc.hh` 同时 include `rpc_types.hh` 与 `rpc_impl.hh`）
// 时，二者出现在同一 TU，必须建 ImplLink。
func TestLinkerCppImplLinkSiblingHeaders(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "linker/cpp/impl_sibling_headers", "*.hh", "*.cc")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink &&
			r.Source.QualifiedName == "Svc::id() const" && r.Source.Kind == model.Method &&
			r.Source.Path == "linker/cpp/impl_sibling_headers/impl.hh" &&
			r.Target.QualifiedName == "Svc::id() const" && r.Target.Kind == model.MethodDecl &&
			r.Target.Path == "linker/cpp/impl_sibling_headers/decl.hh"
	})
}
