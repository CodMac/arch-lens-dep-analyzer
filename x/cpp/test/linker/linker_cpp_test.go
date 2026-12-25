package linker_test

import (
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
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

// TestLinkerCppImplLinkVisibilityMatrix 穷举「同一翻译单元」可见性判定的全部
// 结构形态，正向确保该配的都配上，负向确保跨翻译单元不误配：
//   - 定义文件经中间头间接包含声明头（传递 include）；
//   - 尖括号 include 经路径后缀命中项目内头；
//   - 声明头/实现头由第三个 .cc 共同包含（共同包含者是源文件）；
//   - 声明头间接包含实现头（反向传递 include）；
//   - 完全无包含关系 → 不配；
//   - 同名同 QN 的两个独立 TU 各配各的，不交叉；
//   - 重载按参数类型区分，各自配对；
//   - 全局变量的 sibling-header / 无包含负例。
func TestLinkerCppImplLinkVisibilityMatrix(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/impl_visibility", ".hh", ".cc")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	base := "linker/cpp/impl_visibility/"
	type linkCase struct {
		name string
		src  string
		srcK model.ElementKind
		dst  string
		dstK model.ElementKind
	}
	positives := []linkCase{
		{"传递 include", "vis::chain_fn()", model.Function, "vis::chain_fn()", model.FunctionDecl},
		{"尖括号后缀命中", "vis::angle_fn()", model.Function, "vis::angle_fn()", model.FunctionDecl},
		{"共同包含者是 .cc", "vis::common_fn()", model.Function, "vis::common_fn()", model.FunctionDecl},
		{"声明头间接包含实现头", "vis::implchain_fn()", model.Function, "vis::implchain_fn()", model.FunctionDecl},
		{"重载参数区分 int", "vis::ov(int)", model.Function, "vis::ov(int)", model.FunctionDecl},
		{"重载参数区分 double", "vis::ov(double)", model.Function, "vis::ov(double)", model.FunctionDecl},
		{"extern \"C\" 块", "cfn()", model.Function, "cfn()", model.FunctionDecl},
		{"嵌套 namespace", "vis::inner::nn_fn()", model.Function, "vis::inner::nn_fn()", model.FunctionDecl},
		{"C++17 嵌套 namespace", "vis::inner::nn17_fn()", model.Function, "vis::inner::nn17_fn()", model.FunctionDecl},
		{"声明带默认实参", "vis::df(int)", model.Function, "vis::df(int)", model.FunctionDecl},
		{"const& 限定成员", "vis::CR::h() const &", model.Method, "vis::CR::h() const &", model.MethodDecl},
		{"noexcept 成员", "vis::CR::nf()", model.Method, "vis::CR::nf()", model.MethodDecl},
	}
	for _, c := range positives {
		c := c
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink &&
				r.Source.QualifiedName == c.src && r.Source.Kind == c.srcK &&
				r.Target.QualifiedName == c.dst && r.Target.Kind == c.dstK
		})
	}

	// 变量：sibling-header（facade 共同包含）必须配对；无包含关系不得配对。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink &&
			r.Source.QualifiedName == "vis::vis_counter" && r.Source.Kind == model.Variable &&
			r.Source.Path == base+"var_sibling/impl.hh" &&
			r.Target.QualifiedName == "vis::vis_counter" && r.Target.Kind == model.Variable &&
			r.Target.Path == base+"var_sibling/decl.hh"
	})

	// 变量签名的类型归一化（与函数侧对齐）：typedef 别名 / 基本类型等价拼写
	// 的声明与定义必须配对——`extern sz_t v;` ↔ `unsigned long v;`、
	// `extern long int v;` ↔ `long v;`、`extern unsigned v;` ↔ `unsigned int v;`。
	// 签名必须是确定的规范形式（优先展开后的 type_with_qn），不能随 map 迭代
	// 在 `sz_t`/`unsigned long` 等候选键之间摇摆，否则 e2e golden 会间歇性漂移。
	canonical := map[string]string{
		"vis::v_typedef":  "unsigned long",
		"vis::v_long":     "long",
		"vis::v_unsigned": "unsigned int",
	}
	for qn, typ := range canonical {
		qn, typ := qn, typ
		rel := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink &&
				r.Source.QualifiedName == qn && r.Source.Kind == model.Variable &&
				r.Source.Path == base+"var_canon/def.cc" &&
				r.Target.QualifiedName == qn && r.Target.Kind == model.Variable &&
				r.Target.Path == base+"var_canon/decl.hh"
		})
		sig, _ := rel.Mores[constants.RelImplLinkSignature].(string)
		if want := qn + "|" + typ; sig != want {
			t.Errorf("variable ImplLink signature for %s = %q, want %q", qn, sig, want)
		}
	}

	// 负例：同 QN 但类型不同（int 声明 / double 定义）不得因类型归一化被误配。
	if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "vis::v_conflict"
	}) {
		t.Errorf("vis::v_conflict declared int / defined double must not pair")
	}

	// 负例：无任何包含关系，不建 ImplLink。
	for _, qn := range []string{"vis::neg_fn()", "vis::vis_neg"} {
		qn := qn
		if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink && r.Source.QualifiedName == qn
		}) {
			t.Errorf("%s must not get ImplLink without include relationship", qn)
		}
	}

	// 同名同 QN 的两个独立 TU（a/b 各一份 Svc::id() const）各配各的，不得交叉。
	var svcLinks []*model.DependencyRelation
	for _, r := range ec.Relations {
		if r.Type == model.ImplLink && r.Source.QualifiedName == "vis::Svc::id() const" {
			svcLinks = append(svcLinks, r)
		}
	}
	if len(svcLinks) != 2 {
		t.Fatalf("want 2 ImplLink for vis::Svc::id() const (one per TU), got %d", len(svcLinks))
	}
	for _, r := range svcLinks {
		if r.Source.Path == base+"two_tu/a/def.cc" {
			if r.Target.Path != base+"two_tu/a/Svc.hh" {
				t.Errorf("a/def.cc paired with foreign header %q", r.Target.Path)
			}
		} else if r.Source.Path == base+"two_tu/b/def.cc" {
			if r.Target.Path != base+"two_tu/b/Svc.hh" {
				t.Errorf("b/def.cc paired with foreign header %q", r.Target.Path)
			}
		} else {
			t.Errorf("unexpected Svc::id() ImplLink source %q", r.Source.Path)
		}
	}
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

// TestLinkerCppImplLinkSignatureFromDefinition 回归：变量/函数 ImplLink 的
// Mores 签名必须由**定义端**推导，不能取「先创建索引项元素」的拼写。声明端
// 的 type_with_qn 可能未解析（`Dep`），定义端解析为 `st::Dep`；若按命中键或
// 先到元素写 Mores，同一关系会在两种拼写间随收集顺序漂移。
func TestLinkerCppImplLinkSignatureFromDefinition(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/structural", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	rel := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink &&
			r.Source.QualifiedName == "st::g_dep" && r.Source.Kind == model.Variable &&
			r.Source.Path == "extractor/cpp/structural/structural.cpp" &&
			r.Target.QualifiedName == "st::g_dep" && r.Target.Kind == model.Variable &&
			r.Target.Path == "extractor/cpp/structural/structural.h"
	})
	sig, _ := rel.Mores[constants.RelImplLinkSignature].(string)
	if sig != "st::g_dep|st::Dep" {
		t.Fatalf("variable ImplLink signature = %q, want definition-side canonical %q", sig, "st::g_dep|st::Dep")
	}
}

// TestLinkerCppImplLinkOrderInvariant 输入文件顺序（影响并行收集的 Definitions
// 顺序）反转后，ImplLink 的签名字符串必须完全一致。
func TestLinkerCppImplLinkOrderInvariant(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "linker/cpp/impl_sig_determinism", "*.hh", "*.cc")
	reversed := []string{paths[len(paths)-1], paths[0]}

	sigOf := func(ps []string) string {
		ec := testsupport.RunPipeline(t, "x/cpp/testdata", ps, core.LevelRaw)
		rel := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink &&
				r.Source.QualifiedName == "sd::f(Box)" && r.Source.Kind == model.Function &&
				r.Target.QualifiedName == "sd::f(Box)" && r.Target.Kind == model.FunctionDecl
		})
		sig, _ := rel.Mores[constants.RelImplLinkSignature].(string)
		return sig
	}
	forward, backward := sigOf(paths), sigOf(reversed)
	if forward != backward {
		t.Fatalf("ImplLink signature depends on input order: %q vs %q", forward, backward)
	}
	if forward != "sd::f(sd::Box)" {
		t.Fatalf("unexpected ImplLink signature %q", forward)
	}
}

// TestLinkerCppRelationOrderDeterministic 关系输出顺序必须与 map 迭代顺序无关：
// 同一输入跑两遍，关系身份序列应逐项相同。
func TestLinkerCppRelationOrderDeterministic(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/structural", "*.h", "*.cpp")

	identity := func() []string {
		ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)
		out := make([]string, 0, len(ec.Relations))
		for _, r := range ec.Relations {
			loc := ""
			if r.Location != nil {
				loc = r.Location.FilePath
			}
			out = append(out, string(r.Type)+"|"+r.Source.Path+"|"+r.Source.QualifiedName+"|"+
				r.Target.Path+"|"+r.Target.QualifiedName+"|"+loc)
		}
		return out
	}
	a, b := identity(), identity()
	if len(a) != len(b) {
		t.Fatalf("relation count differs across runs: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("relation order differs at %d:\n  %s\n  %s", i, a[i], b[i])
		}
	}
}

// TestLinkerCppImplLinkAliasOverload 别名展开后参数签名相同的不同重载
// （`action`/`func` 都展开为 `delegate`）必须按源码拼写各自配对，
// 不得因展开签名相同而交叉误链；声明写短拼写、定义写全限定拼写的
// 同一函数（`event_args` vs `task::event_args`）仍应配对。
func TestLinkerCppImplLinkAliasOverload(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "linker/cpp/impl_alias_overload", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	var rels []*model.DependencyRelation
	for _, r := range ec.Relations {
		if r.Type == model.ImplLink && strings.Contains(r.Source.QualifiedName, "factory::continue_with") {
			rels = append(rels, r)
		}
	}
	if len(rels) != 2 {
		t.Fatalf("want 2 impl links for factory::continue_with, got %d: %v", len(rels), relQNs(rels))
	}
	pairs := map[string]string{}
	for _, r := range rels {
		pairs[r.Source.QualifiedName] = r.Target.QualifiedName
		if r.Source.Kind != model.Method || r.Target.Kind != model.MethodDecl {
			t.Fatalf("unexpected impl link kinds: %s -> %s", r.Source.Kind, r.Target.Kind)
		}
	}
	// 每个来源的 action/func 拼写都必须配到同名拼写的声明，不能交叉。
	for src, tgt := range pairs {
		switch {
		case strings.Contains(src, "action&"):
			if !strings.Contains(tgt, "action&") || strings.Contains(tgt, "func&") {
				t.Fatalf("action overload cross-linked: %s -> %s", src, tgt)
			}
		case strings.Contains(src, "func&"):
			if !strings.Contains(tgt, "func&") || strings.Contains(tgt, "action&") {
				t.Fatalf("func overload cross-linked: %s -> %s", src, tgt)
			}
		default:
			t.Fatalf("unexpected source signature: %s", src)
		}
	}

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink &&
			strings.Contains(r.Source.QualifiedName, "factory::on_about") &&
			strings.Contains(r.Source.QualifiedName, "task::event_args") &&
			strings.Contains(r.Target.QualifiedName, "factory::on_about") &&
			strings.Contains(r.Target.QualifiedName, "const event_args&")
	})
}

func relQNs(rels []*model.DependencyRelation) []string {
	out := make([]string, 0, len(rels))
	for _, r := range rels {
		out = append(out, r.Source.QualifiedName+" -> "+r.Target.QualifiedName)
	}
	return out
}
