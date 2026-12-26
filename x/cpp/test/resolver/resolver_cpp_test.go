package resolver_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// =============================================================================
// Resolver 测试辅助：直接对动作节点调用 ResolveAction，断言精确 QN/Kind/外部性。
// =============================================================================

// cppWalk 深度优先遍历 AST。
func cppWalk(n coreast.Node, visit func(coreast.Node)) {
	if n == nil {
		return
	}
	visit(n)
	for i := 0; i < n.NamedChildCount(); i++ {
		cppWalk(n.NamedChild(i), visit)
	}
}

// cppParse 返回与该文件 FileContext 共享同一语法树的根节点与源码。
// 必须复用 fc 的树：元素定义记录的 Node 来自该树，节点身份判断依赖同一棵树。
func cppParse(t *testing.T, fc core.FileContext) (coreast.Node, []byte) {
	t.Helper()
	return fc.Root(), *fc.SourceBytes()
}

// cppFileContext 取源文件对应的 FileContext（相对 testdata 根）。
func cppFileContext(t *testing.T, gc core.GlobalContext, path string) core.FileContext {
	t.Helper()
	rel, err := filepath.Rel(testsupport.AbsRoot("x/cpp/testdata"), path)
	if err != nil {
		t.Fatalf("rel %s: %v", path, err)
	}
	fc, ok := gc.FileContext(filepath.ToSlash(rel))
	if !ok {
		t.Fatalf("file context not found: %s", path)
	}
	return fc
}

// cppFindNode 查找首个完整文本匹配的节点。
func cppFindNode(t *testing.T, root coreast.Node, content []byte, want string) coreast.Node {
	t.Helper()
	return cppFindNodeOccurrence(t, root, content, want, 1)
}

// cppFindNodeOccurrence 查找第 occurrence 个完整文本匹配的节点（1 起始）。
func cppFindNodeOccurrence(t *testing.T, root coreast.Node, content []byte, want string, occurrence int) coreast.Node {
	t.Helper()
	var found coreast.Node
	idx := 0
	cppWalk(root, func(n coreast.Node) {
		if found != nil {
			return
		}
		if strings.TrimSpace(n.Utf8Text(content)) == want {
			idx++
			if idx == occurrence {
				found = n
			}
		}
	})
	if found == nil {
		t.Fatalf("no node with text %q (occurrence %d)", want, occurrence)
	}
	return found
}

// cppFindNodeKind 查找首个「kind + 完整文本」匹配的节点。
func cppFindNodeKind(t *testing.T, root coreast.Node, content []byte, kind, want string) coreast.Node {
	t.Helper()
	var found coreast.Node
	cppWalk(root, func(n coreast.Node) {
		if found == nil && n.Kind() == kind && strings.TrimSpace(n.Utf8Text(content)) == want {
			found = n
		}
	})
	if found == nil {
		t.Fatalf("no %s node with text %q", kind, want)
	}
	return found
}

// cppFindCall 查找首个完整文本匹配的 call_expression 节点。
func cppFindCall(t *testing.T, root coreast.Node, content []byte, want string) coreast.Node {
	t.Helper()
	var found coreast.Node
	cppWalk(root, func(n coreast.Node) {
		if found == nil && n.Kind() == "call_expression" &&
			strings.TrimSpace(n.Utf8Text(content)) == want {
			found = n
		}
	})
	if found == nil {
		t.Fatalf("no call_expression with text %q", want)
	}
	return found
}

// cppAssertResolve 调用 ResolveAction 并断言 QN / Kind / 外部性。
func cppAssertResolve(t *testing.T, gc core.GlobalContext, fc core.FileContext, node coreast.Node,
	relTyp model.DependencyType, wantQN string, wantKind model.ElementKind, wantExternal bool) {
	t.Helper()
	elem := gc.Resolver().ResolveAction(gc, fc, node, relTyp)
	if elem == nil {
		t.Errorf("ResolveAction(%s) returned nil (want %q)", relTyp, wantQN)
		return
	}
	if elem.QualifiedName != wantQN {
		t.Errorf("ResolveAction(%s) QN = %q, want %q (kind=%s ext=%v)",
			relTyp, elem.QualifiedName, wantQN, elem.Kind, elem.IsFormExternal)
	}
	if wantKind != "" && elem.Kind != wantKind {
		t.Errorf("ResolveAction(%s) kind = %s, want %s (QN=%q)", relTyp, elem.Kind, wantKind, elem.QualifiedName)
	}
	if elem.IsFormExternal != wantExternal {
		t.Errorf("ResolveAction(%s) external = %v, want %v (QN=%q)", relTyp, elem.IsFormExternal, wantExternal, elem.QualifiedName)
	}
}

// cppResolveGroup 跑一组样例并返回 (gc, 主源文件路径)。
func cppResolveGroup(t *testing.T, group, mainFile string) (core.GlobalContext, string) {
	t.Helper()
	paths := testsupport.ResolveTree(t, group)
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)
	for _, p := range paths {
		if filepath.Base(p) == mainFile {
			return gc, p
		}
	}
	t.Fatalf("%s not found in %s", mainFile, group)
	return nil, ""
}

// TestResolverCppForms 覆盖段 1 的 6 种 exprForm 归一化与段 2 分派。
func TestResolverCppForms(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/forms", "forms.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	// formIdent：裸标识符变量
	cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, "local"), model.Use,
		"frm::forms_user(TypeX*)::local", model.Variable, false)

	// formMember：指针成员字段 / 成员方法
	cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, "p->field"), model.Use,
		"frm::TypeX::field", model.Field, false)
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "p->method()"), model.Call,
		"frm::TypeX::method()", model.Method, false)

	// formScoped：命名空间限定 / 静态成员
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "sub::sub_func()"), model.Call,
		"frm::sub::sub_func()", model.Function, false)
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "TypeX::static_method()"), model.Call,
		"frm::TypeX::static_method()", model.Method, false)

	// formCall：自由函数
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "free_func(a)"), model.Call,
		"frm::free_func(int)", model.Function, false)

	// formNew：new 表达式 → 类型
	cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, "new TypeX()"), model.Create,
		"frm::TypeX", model.Struct, false)

	// formCast：C 风格 / static_cast → 类型
	cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, "(TypeX *)p"), model.Cast,
		"frm::TypeX", model.Struct, false)
	cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, "static_cast<TypeX *>(p)"), model.Cast,
		"frm::TypeX", model.Struct, false)

	// 流水线级：指针/引用变量初始化的 ASSIGN 必须解析到变量本身（非 "*n" 退化）。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/forms", "*.cpp", "*.h"), core.LevelRaw)
	for _, v := range []string{"local", "a", "b", "c", "d", "e", "f", "n", "g", "h"} {
		qn := "frm::forms_user(TypeX*)::" + v
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Assign && r.Source.QualifiedName == "frm::forms_user(TypeX*)" &&
				r.Target.QualifiedName == qn
		})
	}
	// 四种调用形态（成员/静态/自由/命名空间限定）+ new + 两种强转。
	for _, target := range []string{"frm::TypeX::method()", "frm::TypeX::static_method()",
		"frm::free_func(int)", "frm::sub::sub_func()"} {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source.QualifiedName == "frm::forms_user(TypeX*)" &&
				r.Target.QualifiedName == target
		})
	}
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Create && r.Source.QualifiedName == "frm::forms_user(TypeX*)" &&
			r.Target.QualifiedName == "frm::TypeX"
	})
	// 声明/定义配对。
	for _, qn := range []string{"frm::TypeX::method()", "frm::TypeX::static_method()",
		"frm::free_func(int)", "frm::sub::sub_func()"} {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink && r.Source.QualifiedName == qn && r.Target.QualifiedName == qn
		})
	}
}

// TestResolverCppOverload 覆盖按实参个数挑选重载（自由函数 + 成员方法）。
func TestResolverCppOverload(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/overload", "overload.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	cases := []struct{ call, want string }{
		{"pick(1)", "ov::pick(int)"},
		{"pick(1, 2)", "ov::pick(int,int)"},
		{"pick()", "ov::pick()"},
		{"s->call(1)", "ov::Svc::call(int)"},
		{"s->call(1, 2)", "ov::Svc::call(int,int)"},
		{"s->call()", "ov::Svc::call()"},
	}
	for _, c := range cases {
		cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, c.call), model.Call, c.want, "", false)
	}

	// ELE：同文件声明（DECL）与定义（FUNCTION/METHOD）共存（QN 相同、Kind 不同）。
	hdr := "resolver/cpp/overload/overload.h"
	for _, qn := range []string{"ov::pick()", "ov::pick(int)", "ov::pick(int,int)"} {
		testsupport.AssertMoresInFile(t, gc, hdr, qn, model.FunctionDecl, constants.FunctionIsDeclaration, true)
		testsupport.AssertDef(t, gc, qn, model.Function)
	}
	for _, qn := range []string{"ov::Svc::call()", "ov::Svc::call(int)", "ov::Svc::call(int,int)"} {
		testsupport.AssertMoresInFile(t, gc, hdr, qn, model.MethodDecl, constants.FunctionIsDeclaration, true)
		testsupport.AssertDef(t, gc, qn, model.Method)
	}

	// 流水线级：6 条 CALL 按实参个数挑选 + 6 组声明/定义配对。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/overload", "*.cpp", "*.h"), core.LevelRaw)
	wantCalls := map[int]string{
		15: "ov::pick(int)", 16: "ov::pick(int,int)", 17: "ov::pick()",
		18: "ov::Svc::call(int)", 19: "ov::Svc::call(int,int)", 20: "ov::Svc::call()",
	}
	gotCalls := 0
	for _, r := range ec.Relations {
		if r.Type != model.Call || r.Source.QualifiedName != "ov::overload_user(Svc*)" {
			continue
		}
		gotCalls++
		line := 0
		if r.Location != nil {
			line = r.Location.StartLine
		}
		if want, ok := wantCalls[line]; !ok || r.Target.QualifiedName != want {
			t.Errorf("CALL at line %d -> %s, want %s", line, r.Target.QualifiedName, want)
		}
	}
	if gotCalls != len(wantCalls) {
		t.Errorf("CALL count = %d, want %d", gotCalls, len(wantCalls))
	}
	for _, qn := range []string{"ov::pick()", "ov::pick(int)", "ov::pick(int,int)",
		"ov::Svc::call()", "ov::Svc::call(int)", "ov::Svc::call(int,int)"} {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink && r.Source.QualifiedName == qn && r.Target.QualifiedName == qn
		})
	}
}

// TestResolverCppInherit 覆盖继承链成员查找：一级/二级基类、多继承、覆盖。
func TestResolverCppInherit(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/inherit", "inherit.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	cases := []struct {
		expr     string
		relTyp   model.DependencyType
		wantQN   string
		wantKind model.ElementKind
	}{
		// 直接成员
		{"leaf->leaf_field", model.Use, "inh::Leaf::leaf_field", model.Field},
		{"leaf->leaf_method()", model.Call, "inh::Leaf::leaf_method()", model.Method},
		// 一级基类
		{"leaf->mid_a_field", model.Use, "inh::MidA::mid_a_field", model.Field},
		{"leaf->mid_a_method()", model.Call, "inh::MidA::mid_a_method()", model.Method},
		{"leaf->mid_b_field", model.Use, "inh::MidB::mid_b_field", model.Field},
		{"leaf->mid_b_method()", model.Call, "inh::MidB::mid_b_method()", model.Method},
		// 二级基类（菱形）
		{"leaf->root_field", model.Use, "inh::Root::root_field", model.Field},
		{"leaf->root_method()", model.Call, "inh::Root::root_method()", model.Method},
		// 覆盖：命中派生类
		{"ov->root_method()", model.Call, "inh::Overrider::root_method()", model.Method},
	}
	for _, c := range cases {
		cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, c.expr), c.relTyp, c.wantQN, c.wantKind, false)
	}

	// ELE：多继承元数据。
	testsupport.AssertMores(t, gc, "inh::Leaf", constants.ClassSuperClass, []string{"MidA", "MidB"})
	testsupport.AssertMores(t, gc, "inh::Leaf", constants.ClassBaseSpec, []string{"public MidA", "public MidB"})

	// 流水线级：EXTEND 拓扑（菱形 5 条边）+ 菱形/覆盖成员查找 + 声明定义配对。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/inherit", "*.cpp", "*.h"), core.LevelRaw)
	for _, e := range [][2]string{
		{"inh::Leaf", "inh::MidA"}, {"inh::Leaf", "inh::MidB"},
		{"inh::MidA", "inh::Root"}, {"inh::MidB", "inh::Root"}, {"inh::Overrider", "inh::Root"},
	} {
		src, tgt := e[0], e[1]
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Extend && r.Source.QualifiedName == src && r.Target.QualifiedName == tgt
		})
	}
	for _, target := range []string{"inh::Root::root_method()", "inh::Overrider::root_method()"} {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source.QualifiedName == "inh::inherit_user(Leaf*,Overrider*)" &&
				r.Target.QualifiedName == target
		})
	}
	for _, qn := range []string{"inh::Leaf::leaf_method()", "inh::MidA::mid_a_method()",
		"inh::MidB::mid_b_method()", "inh::Overrider::root_method()", "inh::Root::root_method()"} {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink && r.Source.QualifiedName == qn && r.Target.QualifiedName == qn
		})
	}
}

// TestResolverCppFwdDeclDef 同 QN 的前向声明（derived.h）不能遮蔽定义（base.h）：
// Derived::run 中 this->value() 必须解析到 Base::value() const。
func TestResolverCppFwdDeclDef(t *testing.T) {
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/fwd_decl_def", "*.cpp", "*.h"), core.LevelRaw)
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "fd::Derived::run()" &&
			r.Target.QualifiedName == "fd::Base::value() const"
	})
}

// TestResolverCppScope 覆盖作用域链：相对限定名补全、嵌套类、块内遮蔽。
func TestResolverCppScope(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/scope", "scope.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	// 相对限定名：outer 内的 inner::scoped_func 补全为 outer::inner::scoped_func
	cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, "inner::scoped_func()"), model.Call,
		"outer::inner::scoped_func()", model.Function, false)
	// 短名上溯：outer_func 在 outer 命名空间
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "outer_func()"), model.Call,
		"outer::outer_func()", model.Function, false)
	// 嵌套类成员
	cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, "n->nested_field"), model.Use,
		"outer::OuterType::NestedType::nested_field", model.Field, false)
	cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, "n->nested_method()"), model.Call,
		"outer::OuterType::NestedType::nested_method()", model.Method, false)

	// 块作用域遮蔽：块内读取 v（第 3 个 v 标识符）解析为 block$1::v。
	cppAssertResolve(t, gc, fc, cppFindNodeOccurrence(t, root, content, "v", 3), model.Use,
		"outer::shadowing(int)::block$1::v", model.Variable, false)
	// 块外读取 v（第 4 个 v）解析为函数参数 v。
	cppAssertResolve(t, gc, fc, cppFindNodeOccurrence(t, root, content, "v", 4), model.Use,
		"outer::shadowing(int)::v", model.Variable, false)

	// ELE：嵌套类、块作用域容器与两个同名 v 共存。
	testsupport.AssertDef(t, gc, "outer::OuterType::NestedType", model.Struct)
	testsupport.AssertDef(t, gc, "outer::shadowing(int)::block$1", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "outer::shadowing(int)::v", model.Variable)
	testsupport.AssertDef(t, gc, "outer::shadowing(int)::block$1::v", model.Variable)

	// 流水线级：相对限定名/短名上溯、嵌套类成员、块内遮蔽的动作归属。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/scope", "*.cpp", "*.h"), core.LevelRaw)
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "outer::use_scoped()" &&
			r.Target.QualifiedName == "outer::inner::scoped_func()"
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "outer::use_scoped()" &&
			r.Target.QualifiedName == "outer::outer_func()"
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "outer::use_nested(OuterType::NestedType*)" &&
			r.Target.QualifiedName == "outer::OuterType::NestedType::nested_method()"
	})
	// 块内 result = v：Source 为 block$1，v 解析到内层 block$1::v。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "outer::shadowing(int)::block$1" &&
			r.Target.QualifiedName == "outer::shadowing(int)::block$1::v"
	})
	// 块外 result += v：Source 为函数，v 解析到参数 v（行 33）。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "outer::shadowing(int)" &&
			r.Target.QualifiedName == "outer::shadowing(int)::v" &&
			r.Location != nil && r.Location.StartLine == 33
	})
	// 嵌套类型字段 TYPE_ARG。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "outer::OuterType::nested" &&
			r.Target.QualifiedName == "outer::OuterType::NestedType"
	})
}

// TestResolverCppSmartPtr 智能指针/optional 解包：p->run() 命中内层 Svc::run。
func TestResolverCppSmartPtr(t *testing.T) {
	paths := testsupport.ResolveTree(t, "resolver/cpp/smart_ptr")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, target := range []string{"sp::Svc::run()", "sp::Svc::value() const"} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == "sp::use_smart()" &&
				r.Target.QualifiedName == target
		})
	}

	// 点号访问智能指针自身的方法：不得解包到内层 Svc。
	for _, target := range []string{"std::shared_ptr::reset", "std::shared_ptr::get", "std::shared_ptr::use_count"} {
		target := target
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == "sp::use_dot()" &&
				r.Target.QualifiedName == target
		})
	}
	for _, bad := range []string{"sp::Svc::reset", "sp::Svc::get", "sp::Svc::use_count"} {
		bad := bad
		for _, r := range rels {
			if r.Type == model.Call && r.Source.QualifiedName == "sp::use_dot()" && r.Target.QualifiedName == bad {
				t.Errorf("dot access on shared_ptr must not unwrap to inner type: got %s", bad)
			}
		}
	}

	// 下标元素是智能指针：v[0]->run() 解包到内层 Svc；v[0].reset() 仍是包装类型。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "sp::use_subscript()" &&
			r.Target.QualifiedName == "sp::Svc::run()"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "sp::use_subscript()" &&
			r.Target.QualifiedName == "std::shared_ptr::reset"
	})
	for _, r := range rels {
		if r.Type == model.Call && r.Source.QualifiedName == "sp::use_subscript()" && r.Target.QualifiedName == "sp::Svc::reset" {
			t.Errorf("dot access on subscript shared_ptr must not unwrap to inner type: got %s", r.Target.QualifiedName)
		}
	}

	// 嵌套模板实参：vector<shared_ptr<Svc>> 的 TYPE_ARG 必须递归命中内层 Svc。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg &&
			r.Source.QualifiedName == "sp::use_subscript()::v" &&
			r.Target.QualifiedName == "sp::Svc"
	})
}

// TestResolverCppOverloadType 覆盖重载类型匹配：类型优先，个数兜底。
func TestResolverCppOverloadType(t *testing.T) {
	paths := testsupport.ResolveTree(t, "resolver/cpp/overload_type")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	source := "ot::caller(int,const char*,const std::string&,Derived*,Base*)"
	for _, target := range []string{
		"ot::f(int)",
		"ot::f(const char*)",
		"ot::f(const std::string&)",
		"ot::g(Derived*)",
		"ot::g(Base*)",
		"ot::h(int)",
		"ot::h(int,int)",
	} {
		target := target
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == source &&
				r.Target.QualifiedName == target
		})
	}
	// 声明文件上下文未解析的 `::string`，按调用点 using 可见性再解析。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "use_cross_tu_using(const std::string&)" &&
			r.Target.QualifiedName == "ot2::k(const string&)"
	})
	// 外部方法调用作实参：s.c_str() 按内置返回类型表推断为 const char*，
	// 从而命中 q(const char*) 而非退化为个数兜底选到 q(const std::string&)。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "ot::caller_external(const std::string&)" &&
			r.Target.QualifiedName == "ot::q(const char*)"
	})
	// 尾部形参带默认值：t(s) 只传 1 个实参，按首形参类型命中 2 形参重载。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "ot::caller_default(const std::string&)" &&
			r.Target.QualifiedName == "ot::t(const std::string&,int)"
	})
	// 取地址实参：&local 推断为 int*，命中 t(int*) 而非个数兜底。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "ot::caller_addr(int)" &&
			r.Target.QualifiedName == "ot::t(int*)"
	})
}

// TestResolverCppUsingNamespace 覆盖 using namespace 与智能指针解包：
// `using namespace caffe;` 后 db::X 解析到 caffe::db::X；
// boost::scoped_ptr<T> 的成员调用解析到内层 T 的成员。
func TestResolverCppUsingNamespace(t *testing.T) {
	paths := testsupport.ResolveTree(t, "resolver/cpp/using_ns")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	calls := []struct{ source, target string }{
		{"use_using_ns(const char*)", "caffe::db::GetDB(const char*)"},
		{"use_using_ns(const char*)", "caffe::db::DB::Open()"},
		{"use_using_ns(const char*)", "caffe::db::DB::Close()"},
		{"use_scoped_ptr(const char*)", "caffe::db::GetDB(const char*)"},
		{"use_scoped_ptr(const char*)", "caffe::db::DB::Open()"},
		{"use_scoped_ptr(const char*)", "caffe::db::DB::NewTransaction()"},
		{"use_scoped_ptr(const char*)", "caffe::db::Transaction::Put()"},
		{"use_scoped_ptr(const char*)", "caffe::db::Transaction::Commit()"},
	}
	for _, c := range calls {
		source, target := c.source, c.target
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == source &&
				r.Target.QualifiedName == target
		})
	}
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use &&
			r.Source.QualifiedName == "use_using_ns(const char*)" &&
			r.Target.QualifiedName == "caffe::db::Mode::NEW"
	})
}

// TestResolverCppAutoDeduce 覆盖 auto/decltype 占位符声明类型推导：
// auto s = make(); s.run() 按返回类型 Svc 解析，而非退化为短名碰运气。
func TestResolverCppAutoDeduce(t *testing.T) {
	paths := testsupport.ResolveTree(t, "resolver/cpp/auto_deduce")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, target := range []string{"ad::Svc::run()", "ad::Svc::value() const"} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == "ad::use_auto()" &&
				r.Target.QualifiedName == target
		})
	}
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "ad::use_auto_new()" &&
			r.Target.QualifiedName == "ad::Svc::run()"
	})
}

// TestResolverCppExternalChain 覆盖外部类型链式调用：
// s.substr(1).append(...) 经内置返回类型表把 substr 结果解析为 std::string。
func TestResolverCppExternalChain(t *testing.T) {
	paths := testsupport.ResolveTree(t, "resolver/cpp/external_chain")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, target := range []string{"std::string::substr", "std::string::append", "std::string::size"} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == "chain(std::string)" &&
				r.Target.QualifiedName == target
		})
	}
}

// TestResolverCppFuncPtrCall 覆盖函数指针变量调用：
// fp(args) 按初始化器绑定的函数（add / &sub）解析，而非不产 CALL。
func TestResolverCppFuncPtrCall(t *testing.T) {
	paths := testsupport.ResolveTree(t, "resolver/cpp/func_ptr_call")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, target := range []string{"fp::add(int,int)", "fp::sub(int,int)"} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == "fp::use()" &&
				r.Target.QualifiedName == target
		})
	}
}

// TestResolverCppCrossFileAuto 跨文件同名 QN 的 auto 变量/函数指针必须取本文件初始化器：
// a.cpp/b.cpp 的 use()::x、use()::op 同 QN，全局索引会命中他文件节点（曾致越界 panic）。
func TestResolverCppCrossFileAuto(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/cross_file_auto", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, tc := range []struct{ target, file string }{
		{"cfa::A::run()", "resolver/cpp/cross_file_auto/a.cpp"},
		{"cfa::add(int,int)", "resolver/cpp/cross_file_auto/a.cpp"},
		{"cfa::B::run()", "resolver/cpp/cross_file_auto/b.cpp"},
		{"cfa::sub(int,int)", "resolver/cpp/cross_file_auto/b.cpp"},
	} {
		r := testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == "cfa::use()" &&
				r.Target.QualifiedName == tc.target
		})
		if r.Target.Path != tc.file {
			t.Errorf("%s CALL target Path = %q, want %q (本文件初始化器)", tc.target, r.Target.Path, tc.file)
		}
	}
}

// TestResolverCppExternal 覆盖外部符号兜底：外部类型/方法、模板变量不产依赖。
func TestResolverCppExternal(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/external", "external.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	// 外部类型变量调用：s.size() → std::string::size（外部方法，按接收者类型归属）
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "s.size()"), model.Call,
		"std::string::size", model.Method, true)
	// 外部类型容器：vec.push_back / vec.size
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "vec.push_back(1)"), model.Call,
		"std::vector::push_back", model.Method, true)
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "vec.size()"), model.Call,
		"std::vector::size", model.Method, true)
	// 源码内自由函数仍正常解析
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "make_string()"), model.Call,
		"ext::make_string()", model.Function, false)

	// ResolveType：基本类型 → PRIMITIVE
	prim := gc.Resolver().ResolveType(gc, fc, "int", model.Class)
	if prim == nil || prim.Kind != model.Primitive {
		t.Errorf("ResolveType(int) = %v, want PRIMITIVE", prim)
	}
	// 模板类型变量 T → nil（不是真实依赖）
	if got := gc.Resolver().ResolveType(gc, fc, "T", model.Class); got != nil {
		t.Errorf("ResolveType(T) = %v, want nil", got)
	}
	// 外部类型 → 外部元素，QN 保留限定名
	ext := gc.Resolver().ResolveType(gc, fc, "std::string", model.Class)
	if ext == nil || !ext.IsFormExternal || ext.QualifiedName != "std::string" {
		t.Errorf("ResolveType(std::string) = %v, want external std::string", ext)
	}
	if ext != nil && ext.NamespaceQN != "std" {
		t.Errorf("ResolveType(std::string) NamespaceQN = %q, want std", ext.NamespaceQN)
	}

	// ELE：模板参数原文保留，变量类型剥离模板实参，外部引用形参记 const。
	testsupport.AssertMores(t, gc, "ext::identity(T)", constants.TemplateParams, "<typename T>")
	testsupport.AssertMores(t, gc, "ext::external_user()::vec", constants.VariableDeclType, "std::vector<int>")
	testsupport.AssertMores(t, gc, "ext::external_user()::vec", constants.VariableTypeWithQN, "std::vector")
	testsupport.AssertMores(t, gc, "ext::use_external(const std::string&)::s", constants.VariableIsConst, true)

	// 流水线级：外部方法按接收者类型归属；模板参数 T 不产类型依赖；声明/定义配对。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/external", "*.cpp", "*.h"), core.LevelRaw)
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "ext::external_user()" &&
			r.Target.QualifiedName == "std::vector::push_back" && r.Target.IsFormExternal
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "ext::template_user()" &&
			r.Target.QualifiedName == "ext::identity(T)" && !r.Target.IsFormExternal
	})
	for _, r := range ec.Relations {
		if r.Type == model.TypeArg && r.Source.QualifiedName == "ext::identity(T)::v" {
			t.Errorf("template param T should not produce TYPE_ARG, got -> %s", r.Target.QualifiedName)
		}
	}
	for _, qn := range []string{"ext::identity(T)", "ext::make_string()", "ext::use_external(const std::string&)"} {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink && r.Source.QualifiedName == qn && r.Target.QualifiedName == qn
		})
	}
}

// TestResolverCppLambdaVar 覆盖 lambda 变量调用与立即调用 lambda。
func TestResolverCppLambdaVar(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/lambda_var", "lambda_var.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	// auto f = [...](){...}; f(2) → Lambda 元素
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "f(2)"), model.Call,
		"lam::lambda_caller(int)::lambda$1", model.Lambda, false)
	// 立即调用 lambda：[](int v){...}(3) → 该 Lambda 元素
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "[](int v) { return v * 2; }(3)"), model.Call,
		"lam::lambda_caller(int)::lambda$2", model.Lambda, false)

	// ELE：lambda 变量关联 + 捕获列表。
	testsupport.AssertMores(t, gc, "lam::lambda_caller(int)::f", constants.VariableLambdaQN,
		"lam::lambda_caller(int)::lambda$1")
	testsupport.AssertMores(t, gc, "lam::lambda_caller(int)::lambda$1", constants.LambdaCaptures, []string{"base"})
	testsupport.AssertNoMores(t, gc, "lam::lambda_caller(int)::lambda$2", constants.LambdaCaptures)

	// 流水线级：CALL 解析到 Lambda、CAPTURE 推导、声明/定义配对。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/lambda_var", "*.cpp", "*.h"), core.LevelRaw)
	for _, target := range []string{"lam::lambda_caller(int)::lambda$1", "lam::lambda_caller(int)::lambda$2"} {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source.QualifiedName == "lam::lambda_caller(int)" &&
				r.Target.QualifiedName == target
		})
	}
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Capture && r.Source.QualifiedName == "lam::lambda_caller(int)::lambda$1" &&
			r.Target.QualifiedName == "lam::lambda_caller(int)::base"
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "lam::lambda_caller(int)" &&
			r.Target.QualifiedName == "lam::lambda_caller(int)"
	})
	// 多重性：base 在捕获列表 [base] 与函数体 v + base 各读一次（同线不同列），
	// raw 保留两条 USE；快照因 Location 仅记行号而合并为一条。
	baseUses := 0
	for _, r := range ec.Relations {
		if r.Type == model.Use && r.Source.QualifiedName == "lam::lambda_caller(int)::lambda$1" &&
			r.Target.QualifiedName == "lam::lambda_caller(int)::base" {
			baseUses++
		}
	}
	if baseUses != 2 {
		t.Errorf("USE lambda$1 -> base count = %d, want 2 (capture list + body)", baseUses)
	}
}

// TestResolverCppCast 覆盖 C 风格与四种显式转换关键字。
func TestResolverCppCast(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/cast", "cast.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	cases := []struct{ expr, want string }{
		{"(CastA *)raw", "cst::CastA"},
		{"static_cast<CastA *>(raw)", "cst::CastA"},
		{"dynamic_cast<CastPolyD *>(poly)", "cst::CastPolyD"},
		{"const_cast<const CastA *>(c_style)", "cst::CastA"},
		{"reinterpret_cast<CastB *>(raw)", "cst::CastB"},
	}
	for _, c := range cases {
		cppAssertResolve(t, gc, fc, cppFindNode(t, root, content, c.expr), model.Cast, c.want, "", false)
	}
	// (void)x 抑制：ResolveAction(Cast) 返回 void，由 extractor 过滤
	voidCast := gc.Resolver().ResolveAction(gc, fc, cppFindNode(t, root, content, "(void)c_style"), model.Cast)
	if voidCast == nil || voidCast.QualifiedName != "void" {
		t.Errorf("(void)c_style cast = %v, want void", voidCast)
	}
	// 模板参数 Dtype 遮蔽同名全局 typedef：C 风格转换解析为 nil（不产 CAST）。
	if tmplCast := gc.Resolver().ResolveAction(gc, fc, cppFindNode(t, root, content, "(Dtype)x"), model.Cast); tmplCast != nil {
		t.Errorf("(Dtype)x cast = %q, want nil (template parameter shadows global typedef)", tmplCast.QualifiedName)
	}
	// 局部变量遮蔽同名类型：`(n) + x` 是括号表达式，不是 C 风格转换（不产 CAST）。
	var varCastNode coreast.Node
	cppWalk(root, func(n coreast.Node) {
		if varCastNode != nil || n.Kind() != "cast_expression" {
			return
		}
		if ty := n.ChildByFieldName("type"); ty != nil && strings.TrimSpace(ty.Utf8Text(content)) == "n" {
			varCastNode = n
		}
	})
	if varCastNode == nil {
		t.Fatal("expected cast_expression node with type `n`")
	}
	// handleCast 传入的是转换的类型节点（此处为标识符 `n`）。
	if varCast := gc.Resolver().ResolveAction(gc, fc, varCastNode.ChildByFieldName("type"), model.Cast); varCast != nil {
		t.Errorf("(n) cast = %q, want nil (local variable shadows type)", varCast.QualifiedName)
	}

	// 头文件元素：多态基类析构 QN 与继承边。
	testsupport.AssertDef(t, gc, "cst::CastPoly::~CastPoly()", model.Method)
	testsupport.AssertMores(t, gc, "cst::CastPoly::~CastPoly()", constants.FunctionIsDestructor, true)
	testsupport.AssertMores(t, gc, "cst::CastPoly::~CastPoly()", constants.FunctionIsVirtual, true)

	// 流水线级：5 条 CAST（C 风格 + static/dynamic/const/reinterpret），(void) 抑制不产 CAST。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/cast", "*.cpp", "*.h"), core.LevelRaw)
	wantCasts := map[int]string{7: "cst::CastA", 8: "cst::CastA", 9: "cst::CastPolyD", 10: "cst::CastA", 11: "cst::CastB"}
	gotCasts := 0
	for _, r := range ec.Relations {
		if r.Type != model.Cast {
			continue
		}
		gotCasts++
		line := 0
		if r.Location != nil {
			line = r.Location.StartLine
		}
		if want, ok := wantCasts[line]; !ok || r.Target.QualifiedName != want {
			t.Errorf("unexpected CAST at line %d -> %s", line, r.Target.QualifiedName)
		}
		if r.Target.QualifiedName == "void" {
			t.Errorf("(void) suppression should not produce CAST to void at line %d", line)
		}
	}
	if gotCasts != len(wantCasts) {
		t.Errorf("CAST count = %d, want %d", gotCasts, len(wantCasts))
	}
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Extend && r.Source.QualifiedName == "cst::CastPolyD" &&
			r.Target.QualifiedName == "cst::CastPoly"
	})
}

// TestResolverCppCondReceiver 三元条件表达式接收者按分支类型解析成员调用。
func TestResolverCppCondReceiver(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/cond_recv", "cond_recv.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	cases := []struct{ call, want string }{
		{"(pick ? a : b)->value()", "cr::Box::value() const"},
		{"(pick ? a : b)->data()", "cr::Box::data()"},
	}
	for _, c := range cases {
		cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, c.call), model.Call, c.want, "", false)
	}
}

// TestResolverCppQualifiedCallNotShadowedByLocal 限定调用 std::max(...) 不受局部同名变量遮蔽。
func TestResolverCppQualifiedCallNotShadowedByLocal(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/qual_shadow", "qual_shadow.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	for _, call := range []string{"std::max(lo, min)", "std::max(max, hi)"} {
		cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, call), model.Call, "std::max", model.Function, true)
	}
}

// TestResolverCppThrow 覆盖 throw new T / throw T(...) / throw var。
func TestResolverCppThrow(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/throw", "throw.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	cases := []struct{ expr, kind, want string }{
		{"new ErrA()", "new_expression", "thr::ErrA"},
		{"ErrB()", "call_expression", "thr::ErrB"},
		{"e", "identifier", "thr::ErrA"},
	}
	for _, c := range cases {
		cppAssertResolve(t, gc, fc, cppFindNodeKind(t, root, content, c.kind, c.expr), model.Throw, c.want, "", false)
	}

	// ELE：throw var 的变量类型解析到源码类型；if 块作为动作容器；头文件异常类型。
	testsupport.AssertMores(t, gc, "thr::thrower(int)::e", constants.VariableTypeWithQN, "thr::ErrA")
	testsupport.AssertDef(t, gc, "thr::thrower(int)::block$1", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "thr::thrower(int)::block$2", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "thr::ErrA", model.Struct)
	testsupport.AssertDef(t, gc, "thr::ErrB", model.Struct)
	testsupport.AssertMores(t, gc, "thr::ErrA::code", constants.FieldDeclType, "int")

	// 流水线级：三种 throw 形态 + new 的 CREATE + 字段 ASSIGN。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", testsupport.ResolvePaths(t, "resolver/cpp/throw", "*.cpp", "*.h"), core.LevelRaw)
	for _, tc := range []struct {
		src, tgt string
		line     int
	}{
		{"thr::thrower(int)::block$1", "thr::ErrA", 8},  // throw new ErrA()
		{"thr::thrower(int)::block$2", "thr::ErrB", 11}, // throw ErrB()
		{"thr::thrower(int)", "thr::ErrA", 15},          // throw e
	} {
		src, tgt, line := tc.src, tc.tgt, tc.line
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Throw && r.Source.QualifiedName == src &&
				r.Target.QualifiedName == tgt && r.Location != nil && r.Location.StartLine == line
		})
	}
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Create && r.Source.QualifiedName == "thr::thrower(int)::block$1" &&
			r.Target.QualifiedName == "thr::ErrA"
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "thr::thrower(int)" &&
			r.Target.QualifiedName == "thr::ErrA::code"
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "thr::thrower(int)::e" &&
			r.Target.QualifiedName == "thr::ErrA"
	})
}

// TestResolverCall 覆盖调用解析：自由函数/成员方法/静态方法/命名空间限定调用。
func TestResolverCall(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// 自由函数调用
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "free_func(int)"
	})

	// 成员方法调用（obj.method()）
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "Widget::draw()"
	})

	// 指针成员调用（ptr->method()）
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "Widget::resize(int)"
	})

	// 静态方法调用（Class::staticMethod()）
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "Widget::create()"
	})

	// 命名空间限定调用（ns::func()）
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "util::helper()"
	})
}

// TestResolverCreate 覆盖 C++ new 表达式解析。
func TestResolverCreate(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Create && r.Source.QualifiedName == "maker()" &&
			r.Target.QualifiedName == "Widget"
	})
	// Widget 无显式构造器（隐式构造器）→ 只产 CREATE，不产指向不存在元素的 CALL。
	for _, r := range rels {
		if r.Type == model.Call && r.Source.QualifiedName == "maker()" &&
			strings.HasPrefix(r.Target.QualifiedName, "Widget::Widget") {
			t.Errorf("unexpected constructor CALL to non-existent element: %s", r.Target.QualifiedName)
		}
	}
}

// TestResolverUse 覆盖变量/字段/枚举常量使用解析。
func TestResolverUse(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// 局部变量读取（作为实参）
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "caller()::local"
	})

	// 成员字段读取（w.count）
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "Widget::count"
	})

	// 枚举常量（Color::RED）
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "Color::RED"
	})
}

// TestResolverCast 覆盖 C/C++ 强转解析（C 风格与 static_cast）。
func TestResolverCast(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	casts := testsupport.RelFilter(rels, model.Cast)
	if len(casts) < 2 {
		t.Fatalf("CAST relations = %d, want >= 2", len(casts))
	}
	for _, c := range casts {
		if c.Source.QualifiedName != "caster(void*)" || c.Target.QualifiedName != "Widget" {
			t.Errorf("unexpected CAST: %s -> %s", c.Source.QualifiedName, c.Target.QualifiedName)
		}
	}
}

// TestResolverFieldInitializer 覆盖构造器成员初始化列表（: a(x)）的赋值解析。
func TestResolverFieldInitializer(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "Pair2::Pair2(int,int)" &&
			r.Target.QualifiedName == "Pair2::a"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "Pair2::Pair2(int,int)" &&
			r.Target.QualifiedName == "Pair2::b"
	})
}

// TestResolverCapture 覆盖 Lambda 对外部局部变量的捕获（CAPTURE）。
func TestResolverCapture(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	cap := testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Capture
	})
	if cap.Source.Kind != model.Lambda {
		t.Errorf("capture source kind = %s, want LAMBDA", cap.Source.Kind)
	}
	if cap.Target.QualifiedName != "capture_user(int)::base" {
		t.Errorf("capture target = %s, want capture_user(int)::base", cap.Target.QualifiedName)
	}
}

// TestResolverAssign 覆盖赋值目标解析（局部变量/成员字段）。
func TestResolverAssign(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// 局部变量初始化（int read = ...）
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "caller()::read"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "Widget::count"
	})
}

// TestResolverChain 覆盖链式调用的接收者类型传播：
// f()->g() 取 f 的返回类型、a.b.c 取字段声明类型、this->f()->g() 组合。
func TestResolverChain(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "chain.cpp")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// ELE：链上各层类型/字段/方法、同名方法所在类型、自由函数与局部变量。
	testsupport.AssertDef(t, gc, "L1", model.Struct)
	testsupport.AssertDef(t, gc, "L2", model.Struct)
	testsupport.AssertDef(t, gc, "L3", model.Struct)
	testsupport.AssertDef(t, gc, "Holder", model.Struct)
	testsupport.AssertDef(t, gc, "Alpha", model.Struct)
	testsupport.AssertDef(t, gc, "Beta", model.Struct)
	testsupport.AssertDef(t, gc, "Switcher", model.Struct)
	testsupport.AssertDef(t, gc, "Owner", model.Class)
	testsupport.AssertDef(t, gc, "Holder::l1", model.Field)
	testsupport.AssertDef(t, gc, "L1::l2", model.Field)
	testsupport.AssertDef(t, gc, "L2::l3", model.Field)
	testsupport.AssertDef(t, gc, "L3::v", model.Field)
	testsupport.AssertDef(t, gc, "Alpha::pick()", model.Method)
	testsupport.AssertDef(t, gc, "Beta::pick()", model.Method)
	testsupport.AssertDef(t, gc, "L1::getL2()", model.Method)
	testsupport.AssertDef(t, gc, "L2::getL3()", model.Method)
	testsupport.AssertDef(t, gc, "L3::deep()", model.Method)
	testsupport.AssertDef(t, gc, "Owner::self()", model.Method)
	testsupport.AssertDef(t, gc, "makeL1(Holder*)", model.Function)
	testsupport.AssertDef(t, gc, "chain_use(Holder*,Switcher*)", model.Function)
	testsupport.AssertDef(t, gc, "chain_use(Holder*,Switcher*)::a", model.Variable)
	testsupport.AssertDef(t, gc, "Owner::run()::x", model.Variable)

	// 字段声明类型 TYPE_ARG 与调用返回类型 RETURN：链式传播的数据来源。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "Holder::l1" &&
			r.Target.QualifiedName == "L1"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "Switcher::a" &&
			r.Target.QualifiedName == "Alpha"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Return && r.Source.QualifiedName == "L1::getL2()" &&
			r.Target.QualifiedName == "L2"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Return && r.Source.QualifiedName == "Switcher::getAlpha()" &&
			r.Target.QualifiedName == "Alpha"
	})

	// 字段链 a.b.c：接收者类型逐级传播
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "chain_use(Holder*,Switcher*)" &&
			r.Target.QualifiedName == "L3::deep()"
	})

	// 调用链 f()->g()：取 f 的返回类型作接收者
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "chain_use(Holder*,Switcher*)" &&
			r.Target.QualifiedName == "L2::getL3()"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "chain_use(Holder*,Switcher*)" &&
			r.Target.QualifiedName == "L1::getL2()"
	})

	// 自由函数返回值作接收者：makeL1(h)->getL2()
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "chain_use(Holder*,Switcher*)" &&
			r.Target.QualifiedName == "makeL1(Holder*)"
	})

	// 同名方法区分：Alpha::pick 与 Beta::pick 各按接收者类型命中
	alphaCalls, betaCalls := 0, 0
	for _, r := range rels {
		if r.Type != model.Call || r.Source.QualifiedName != "chain_use(Holder*,Switcher*)" {
			continue
		}
		switch r.Target.QualifiedName {
		case "Alpha::pick()":
			alphaCalls++
		case "Beta::pick()":
			betaCalls++
		}
	}
	if alphaCalls != 2 {
		t.Errorf("Alpha::pick() calls = %d, want 2 (s->getAlpha()->pick / s->a->pick)", alphaCalls)
	}
	if betaCalls != 2 {
		t.Errorf("Beta::pick() calls = %d, want 2 (s->getBeta()->pick / s->b->pick)", betaCalls)
	}

	// this->f()->g()：隐式接收者 + 链式
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "Owner::run()" &&
			r.Target.QualifiedName == "Owner::self()"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "Owner::run()" &&
			r.Target.QualifiedName == "Alpha::pick()"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "Owner::run()" &&
			r.Target.QualifiedName == "Beta::pick()"
	})
}

// TestResolverCppScopedType 同名类型按使用位置解析：
// namespace B 内的 Foo 应命中 B::Foo，而不是其它 namespace 的同名类型。
func TestResolverCppScopedType(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/scoped_type", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	cases := []struct {
		relType model.DependencyType
		src     string
	}{
		{model.Extend, "B::D"},
		{model.Create, "B::f()"},
		{model.Cast, "B::f()"},
		{model.Throw, "B::f()"},
	}
	for _, c := range cases {
		c := c
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == c.relType && r.Source.QualifiedName == c.src &&
				r.Target.QualifiedName == "B::Foo"
		})
	}

	// 除 a.cpp 自身的 CONTAIN 外，不应有指向 A::Foo 的关系。
	for _, r := range ec.Relations {
		if r.Target.QualifiedName != "A::Foo" {
			continue
		}
		if r.Type == model.Contain {
			continue
		}
		t.Errorf("unexpected %s -> A::Foo from %s", r.Type, r.Source.QualifiedName)
	}
}

// TestResolverCppThisPtr this-> 按宿主类型与继承链解析（含类外定义）。
func TestResolverCppThisPtr(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/this_ptr", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	for _, target := range []string{"Base::baseM()"} {
		target := target
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source.QualifiedName == "Derived::f()" &&
				r.Target.QualifiedName == target
		})
	}
	for _, target := range []string{"Base::baseFld"} {
		target := target
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Assign && r.Source.QualifiedName == "Derived::f()" &&
				r.Target.QualifiedName == target
		})
	}

	// 不应误命中同名成员所在的 X 类。
	for _, r := range ec.Relations {
		if r.Source.QualifiedName != "Derived::f()" {
			continue
		}
		if r.Target.QualifiedName == "X::baseM()" || r.Target.QualifiedName == "X::baseFld" {
			t.Errorf("this-> resolved to unrelated X member: %s", r.Target.QualifiedName)
		}
	}

	// ELE：Derived 继承 Base；X/Base 同名成员各自独立共存。
	testsupport.AssertMores(t, ec.GC, "Derived", constants.ClassSuperClass, []string{"Base"})
	testsupport.AssertDef(t, ec.GC, "X::baseM()", model.Method)
	testsupport.AssertDef(t, ec.GC, "Base::baseM()", model.Method)
	testsupport.AssertDef(t, ec.GC, "X::baseFld", model.Field)
	testsupport.AssertDef(t, ec.GC, "Base::baseFld", model.Field)
	// EXTEND 拓扑 + 类外定义与类内声明配对。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Extend && r.Source.QualifiedName == "Derived" && r.Target.QualifiedName == "Base"
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "Derived::f()" &&
			r.Target.QualifiedName == "Derived::f()"
	})
}

// TestResolverCppUnknownReceiver 接收者类型未知时不回退非限定查找。
func TestResolverCppUnknownReceiver(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/unknown_recv", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	for _, r := range ec.Relations {
		if r.Source.QualifiedName != "g()" {
			continue
		}
		if r.Type == model.Call && r.Target.QualifiedName == "freeFn(int)" {
			t.Errorf("zz.freeFn should not resolve to global freeFn(int)")
		}
		if r.Type == model.Assign && r.Target.QualifiedName == "Base::baseField" {
			t.Errorf("zz.baseField should not resolve to Base::baseField")
		}
	}
	// 调用仍应产外部方法 zz::freeFn（保留接收者原文）。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "g()" &&
			r.Target.QualifiedName == "zz::freeFn" && r.Target.IsFormExternal
	})

	// ELE：Base 字段与 freeFn 独立存在。
	testsupport.AssertDef(t, ec.GC, "Base::baseField", model.Field)
	testsupport.AssertDef(t, ec.GC, "freeFn(int)", model.Function)
	// 接收者未知的字段赋值不产 ASSIGN（不回退 Base::baseField）。
	for _, r := range ec.Relations {
		if r.Source.QualifiedName == "g()" && r.Type == model.Assign {
			t.Errorf("zz.baseField should not produce ASSIGN, got -> %s", r.Target.QualifiedName)
		}
	}
}

// TestResolverCppNamespaceReceiver 命名空间接收者只在目标命名空间子树内查找：
// 源码内存在 std 命名空间时，`using std::set/string;` 不得退回全局短名命中
// 其它命名空间的同名方法/类型（testing::internal::ThreadLocal::set / string）。
func TestResolverCppNamespaceReceiver(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/ns_receiver", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// using 声明指向外部 std::set。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "app" &&
			r.Target.QualifiedName == "std::set" && r.Target.IsFormExternal
	})
	// using std::string 不得命中同名的源码类型 testing::internal::string。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "app" &&
			r.Target.QualifiedName == "std::string" && r.Target.IsFormExternal
	})
	// 不得命中其它命名空间里的同名方法/类型。
	for _, r := range ec.Relations {
		if r.Type != model.Use {
			continue
		}
		switch r.Target.QualifiedName {
		case "testing::internal::ThreadLocal::set(const int&)", "testing::internal::string":
			t.Errorf("using std::set/string must not resolve to %s", r.Target.QualifiedName)
		}
	}
	// 变量声明类型同样按 using 目标解析为外部 std::string，而非同名的源码 typedef。
	testsupport.AssertMores(t, ec.GC, "app::g_name", constants.VariableTypeWithQN, "std::string")
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "app::g_name" &&
			r.Target.QualifiedName == "std::string" && r.Target.IsFormExternal
	})
	// 智能指针解包后的成员调用同样按 using 目标解析：p->c_str() → std::string::c_str，
	// 不得命中同名的 testing::internal::string::c_str。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "app::Holder::f()" &&
			r.Target.QualifiedName == "std::string::c_str" && r.Target.IsFormExternal
	})
	for _, r := range ec.Relations {
		if r.Type == model.Call && r.Target.QualifiedName == "testing::internal::string::c_str" {
			t.Errorf("p->c_str() must not resolve to %s", r.Target.QualifiedName)
		}
	}
}

// TestResolverCppUsingAlias using 声明与命名空间别名参与解析：
// 非限定名优先命中 using 引入的目标，na::f() 按别名目标命名空间解析。
func TestResolverCppUsingAlias(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/using_alias", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// using ns2::f; f(1) → ns2::f(int)（而非同文件 ns1::f）
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "u1::call()" &&
			r.Target.QualifiedName == "ns2::f(int)"
	})
	// using ns2::v; v = 2 → ns2::v
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "u1::setv()" &&
			r.Target.QualifiedName == "ns2::v"
	})
	// using ns2::T; T t → ns2::T（变量类型依赖）
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "u2::mk()::t" &&
			r.Target.QualifiedName == "ns2::T"
	})
	// namespace na = ns2; na::f(1) → ns2::f(int)
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "useAlias()" &&
			r.Target.QualifiedName == "ns2::f(int)"
	})
	// using 目标为相对限定名：outer 内 using inner::g; g(1) → outer::inner::g(int)
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "outer::callg()" &&
			r.Target.QualifiedName == "outer::inner::g(int)"
	})

	// 不应误命中 ns1 的同名符号。
	for _, r := range ec.Relations {
		if r.Target.QualifiedName == "ns1::f(int)" || r.Target.QualifiedName == "ns1::v" ||
			r.Target.QualifiedName == "ns1::T" {
			if r.Type == model.Contain {
				continue
			}
			t.Errorf("unexpected %s -> %s from %s", r.Type, r.Target.QualifiedName, r.Source.QualifiedName)
		}
	}

	// using 声明本身的依赖边须指向源码符号（非外部）：using ns2::f; / using ns2::v;
	for _, tgt := range []string{"ns2::f(int)", "ns2::v"} {
		tgt := tgt
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Use && r.Source.QualifiedName == "u1" &&
				r.Target.QualifiedName == tgt && !r.Target.IsFormExternal
		})
	}
	// namespace na = ns2; 的依赖边指向源码命名空间。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Target.QualifiedName == "ns2" && !r.Target.IsFormExternal
	})
	// ELE：using 目标符号独立存在。
	testsupport.AssertDef(t, ec.GC, "ns2::f(int)", model.FunctionDecl)
	testsupport.AssertDef(t, ec.GC, "ns2::v", model.Variable)
	testsupport.AssertDef(t, ec.GC, "ns2::T", model.Struct)
}

// TestResolverCppMemberTypeFallback 接收者未知的成员访问不回退按成员名查类型。
func TestResolverCppMemberTypeFallback(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/member_type_fallback", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	for _, r := range ec.Relations {
		if r.Source.QualifiedName != "g()" {
			continue
		}
		if r.Type == model.Call && strings.HasPrefix(r.Target.QualifiedName, "field::run") {
			t.Errorf("zz.field.run should not resolve via member name as type field")
		}
	}
	// 接收者 `zz.field` 是成员访问表达式：真实宿主未知，既不能把成员名 field
	// 当类型（field::run），也不能退化成裸名外部函数 run（幻影），应不产 CALL。
	for _, r := range ec.Relations {
		if r.Source.QualifiedName == "g()" && r.Type == model.Call {
			t.Errorf("zz.field.run should not produce CALL, got -> %s", r.Target.QualifiedName)
		}
	}

	// ELE：field 类型与 const 成员声明（QN 含 const）。
	testsupport.AssertDef(t, ec.GC, "field", model.Struct)
	testsupport.AssertDef(t, ec.GC, "field::run() const", model.MethodDecl)
	testsupport.AssertMores(t, ec.GC, "field::run() const", constants.FunctionIsDeclaration, true)
}

// TestResolverCppGlobalFallbackArgCount 全局短名回退按实参个数挑选重载。
func TestResolverCppGlobalFallbackArgCount(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/global_fallback", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "ns::h(int,int)"
	})
	for _, r := range ec.Relations {
		if r.Type == model.Call && r.Source.QualifiedName == "caller()" &&
			r.Target.QualifiedName == "ns::h(int)" {
			t.Errorf("caller() should not resolve h(1,2) to 1-arg overload")
		}
	}

	// ELE：两个重载声明（仅声明，无定义）+ caller。
	testsupport.AssertDef(t, ec.GC, "ns::h(int)", model.FunctionDecl)
	testsupport.AssertDef(t, ec.GC, "ns::h(int,int)", model.FunctionDecl)
	testsupport.AssertMores(t, ec.GC, "ns::h(int,int)", constants.FunctionParameters, []string{"int x", "int y"})
	testsupport.AssertDef(t, ec.GC, "caller()", model.Function)

	// 恰好一条 CALL，目标为 2 参重载。
	calls := 0
	for _, r := range ec.Relations {
		if r.Type != model.Call || r.Source.QualifiedName != "caller()" {
			continue
		}
		calls++
		if r.Target.QualifiedName != "ns::h(int,int)" {
			t.Errorf("caller() CALL target = %s, want ns::h(int,int)", r.Target.QualifiedName)
		}
	}
	if calls != 1 {
		t.Errorf("caller() CALL count = %d, want 1", calls)
	}
}

// TestResolverCppBoundaryForms 边界形态：函数指针/成员函数指针/delete/虚派发/
// 智能指针/auto 的当前解析约定。
func TestResolverCppBoundaryForms(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/boundary", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 函数指针变量调用 fp(1) 与成员函数指针调用 (s->*pm)() 不产 CALL。
	for _, r := range ec.Relations {
		if r.Type != model.Call {
			continue
		}
		switch r.Source.QualifiedName {
		case "callFuncPtr(int (*))", "callMemberPtr(Svc*,int (*))":
			t.Errorf("unexpected CALL from %s -> %s", r.Source.QualifiedName, r.Target.QualifiedName)
		}
		if strings.Contains(r.Target.QualifiedName, "->*") || strings.Contains(r.Target.QualifiedName, ".*") {
			t.Errorf("malformed member-pointer CALL target %q", r.Target.QualifiedName)
		}
	}

	// 函数指针字段调用 h->fn(1)：CALL 目标为方法槽（Kind=METHOD），不是 FIELD。
	fieldCall := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "callFieldPtr(Hook*)" &&
			r.Target.QualifiedName == "Hook::fn(int)" && r.Target.Kind == model.Method
	})
	if got, _ := fieldCall.Mores[constants.RelCallIsIndirect].(bool); !got {
		t.Errorf("field-pointer CALL should carry %s=true", constants.RelCallIsIndirect)
	}

	// delete p 不产动作关系（仅形参/包含/使用变量 p）。
	for _, r := range ec.Relations {
		if r.Source.QualifiedName != "destroy(Svc*)" {
			continue
		}
		switch r.Type {
		case model.Call, model.Create, model.Cast, model.Assign, model.Throw:
			t.Errorf("delete should not produce %s relation -> %s", r.Type, r.Target.QualifiedName)
		}
	}

	// 虚派发按静态类型解析。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "dispatch(Svc*)" &&
			r.Target.QualifiedName == "Svc::run()" && !r.Target.IsFormExternal
	})

	// 智能指针解包：p->run() 归属内层 Svc。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "smartPtr()" &&
			r.Target.QualifiedName == "Svc::run()" && !r.Target.IsFormExternal
	})

	// auto 推导：s = makeSvc() 的返回类型为 Svc，s.run() 归属 Svc::run。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "autoVar()" &&
			r.Target.QualifiedName == "makeSvc()"
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "autoVar()" &&
			r.Target.QualifiedName == "Svc::run()" && !r.Target.IsFormExternal
	})

	// 成员函数指针形参名是 pm（非 Svc::*pm），(s->*pm)() 使用该变量。
	testsupport.AssertDef(t, ec.GC, "callMemberPtr(Svc*,int (*))::pm", model.Variable)
	testsupport.AssertMores(t, ec.GC, "callMemberPtr(Svc*,int (*))::pm", constants.VariableDeclType, "int (Svc::*)(void)")
	testsupport.AssertMores(t, ec.GC, "callMemberPtr(Svc*,int (*))", constants.FunctionParameters,
		[]string{"Svc* s", "int (*) pm"})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "callMemberPtr(Svc*,int (*))" &&
			r.Target.QualifiedName == "callMemberPtr(Svc*,int (*))::pm"
	})
}

// TestResolverCppReturnExternalChain 返回类型链式调用：外部返回类型按外部
// 类型归属接收者，源码内返回类型仍按源码类型解析。
func TestResolverCppReturnExternalChain(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/ret_external", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// makeName().size() → std::string::size（外部方法）
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "ret::useExternalChain()" &&
			r.Target.QualifiedName == "std::string::size" && r.Target.IsFormExternal
	})
	// makeSvc().run() → ret::Svc::run()（源码方法）
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "ret::useSourceChain()" &&
			r.Target.QualifiedName == "ret::Svc::run() const" && !r.Target.IsFormExternal
	})

	// ELE：返回类型 QN 区分外部/源码。
	testsupport.AssertMores(t, ec.GC, "ret::makeName()", constants.FunctionReturnTypeWithQN, "std::string")
	testsupport.AssertMores(t, ec.GC, "ret::makeSvc()", constants.FunctionReturnTypeWithQN, "ret::Svc")

	// 链式内层调用仍解析到源码函数。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "ret::useExternalChain()" &&
			r.Target.QualifiedName == "ret::makeName()" && !r.Target.IsFormExternal
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "ret::useSourceChain()" &&
			r.Target.QualifiedName == "ret::makeSvc()" && !r.Target.IsFormExternal
	})
	// 源码内返回类型保留 RETURN → 源码类型。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Return && r.Source.QualifiedName == "ret::makeSvc()" &&
			r.Target.QualifiedName == "ret::Svc"
	})
}

// TestResolverCppSameNameCrossFile 跨文件同名类型必须解析到本文件定义：
// a.cpp/b.cpp 各自定义 SncfDup，TYPE_ARG 目标 Path 应指向各自文件。
func TestResolverCppSameNameCrossFile(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/same_name_cross_file", "*.cpp")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, tc := range []struct{ fn, file, field string }{
		{"sncf_use_a", "resolver/cpp/same_name_cross_file/a.cpp", "SncfDup::a"},
		{"sncf_use_b", "resolver/cpp/same_name_cross_file/b.cpp", "SncfDup::b"},
	} {
		r := testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.TypeArg && r.Source.QualifiedName == tc.fn+"()::d"
		})
		if r.Target.QualifiedName != "SncfDup" {
			t.Errorf("%s TYPE_ARG target QN = %q, want SncfDup", tc.fn, r.Target.QualifiedName)
		}
		if r.Target.Path != tc.file {
			t.Errorf("%s TYPE_ARG target Path = %q, want %q (同文件定义优先)", tc.fn, r.Target.Path, tc.file)
		}

		// ELE：同名 SncfDup 在各文件独立存在（QN|Kind|Path 区分），字段各异。
		fc, ok := gc.FileContext(tc.file)
		if !ok {
			t.Fatalf("file context %s not found", tc.file)
		}
		if _, ok := fc.FindByQualifiedName("SncfDup"); !ok {
			t.Errorf("%s missing SncfDup", tc.file)
		}
		if _, ok := fc.FindByQualifiedName(tc.field); !ok {
			t.Errorf("%s missing field %s", tc.file, tc.field)
		}
	}
}

// TestResolverCppCtorSameNameCrossFile 跨文件同名类型的构造器不串扰：
// calls.cpp 的 Widget 无显式构造器，new Widget() 不应错配到 ctor_dtor/ctor.cpp 的 Widget::Widget()。
func TestResolverCppCtorSameNameCrossFile(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp", "*.cpp")
	paths = append(paths, testsupport.ResolvePaths(t, "collector/cpp/ctor_dtor", "*.cpp")...)
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// calls.cpp 的 new Widget() 产 CREATE→Widget（Path=calls.cpp）。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Create && r.Source.QualifiedName == "maker()" &&
			r.Target.QualifiedName == "Widget" && r.Target.Path == "resolver/cpp/calls.cpp"
	})
	// 无显式构造器 → 不产构造器 CALL（不得跨文件错配到 ctor_dtor 的 Widget::Widget()）。
	for _, r := range ec.Relations {
		if r.Type == model.Call && r.Source.QualifiedName == "maker()" &&
			r.Target.QualifiedName == "Widget::Widget()" {
			t.Errorf("new Widget() in calls.cpp must not resolve to another file's ctor (Path=%s)", r.Target.Path)
		}
	}
}

// TestResolverCppLocalVariableShadowsFunction 局部变量遮蔽同名函数：
// `auto f = [](){}; f();` 的 f 是 lambda 变量，不能回退到其它文件的同名全局函数。
func TestResolverCppLocalVariableShadowsFunction(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/display", "display_local.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "lambdaWithLocal()" &&
			r.Target.QualifiedName == "lambdaWithLocal()::lambda$1" &&
			r.Target.Kind == model.Lambda
	})
	if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "lambdaWithLocal()" &&
			r.Target.QualifiedName == "f(Color)"
	}) {
		t.Errorf("lambda 变量调用 f() 误命中其它文件的全局函数 f(Color)")
	}
}

// TestResolverCppGlobalScopeAndTemplateCall 覆盖前导 `::` 全局作用域调用
// 不误命中同名命名空间函数，以及外部模板函数 QN 剥离模板实参。
func TestResolverCppGlobalScopeAndTemplateCall(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/global_scope", "gs.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	// `::accept(1)` 是全局作用域调用，不应命中 gs::accept（自指）。
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "::accept(1)"), model.Call,
		"accept", model.Function, true)

	// 外部模板函数：QN 剥离模板实参与内部空白。
	cppAssertResolve(t, gc, fc,
		cppFindCall(t, root, content, "external_ns::async_initiate<CompletionToken, void(ec)>(init, token)"),
		model.Call, "external_ns::async_initiate", model.Function, true)

	// `A::template f<X>` 消歧符：剥离 `template` 与实参，命中真实成员。
	cppAssertResolve(t, gc, fc,
		cppFindCall(t, root, content, "tplns::Box::template put<int>(1)"),
		model.Call, "gs::tplns::Box::put(T)", model.Method, false)

	// typedef 别名作限定符（`rp::Endpoint`）：接收者类型经别名展开为 ali::Real，
	// 成员 Endpoint 是其嵌套类型；该嵌套类型无显式构造器（隐式构造），
	// 按「隐式构造不产悬空 CALL」约定返回 nil，不再退化为外部 METHOD
	// `gs::ali::Real::Endpoint`。cppAssertResolve 无法断言 nil，直接调用 ResolveAction。
	if elem := gc.Resolver().ResolveAction(gc, fc,
		cppFindCall(t, root, content, "rp::Endpoint()"), model.Call); elem != nil {
		t.Errorf("typedef-qualified nested type without explicit ctor should resolve nil, got %q (kind=%s ext=%v)",
			elem.QualifiedName, elem.Kind, elem.IsFormExternal)
	}

	// `obj.template f<X>` 成员访问：剥离 `template` 与实参，命中真实成员。
	cppAssertResolve(t, gc, fc,
		cppFindCall(t, root, content, "b.template put<int>(1)"),
		model.Call, "gs::tplns::Box::put(T)", model.Method, false)

	// 模板类型作 scope：QN 剥离模板实参。
	cppAssertResolve(t, gc, fc,
		cppFindCall(t, root, content, "std::allocator<int>::allocate(1)"),
		model.Call, "std::allocator::allocate", model.Function, true)
}

// TestResolverCppNestedTypeCtor 嵌套类型构造解析回归：
//   - 显式构造器：CALL 目标为 `Outer::Inner::Inner(参数)` 构造器 METHOD，非外部；
//   - 隐式构造器（空 struct）：无显式构造器元素，ResolveAction 返回 nil（不产 CALL）；
//   - typedef 别名作限定符 + 显式构造器：目标 QN 用底层类型而非别名前缀。
func TestResolverCppNestedTypeCtor(t *testing.T) {
	// 用例位于 testdata 下，e2e 全量扫描会纳入并参与 baseline.golden。
	gc, _ := testsupport.RunExtractionDir(t, "resolver/nested_type_ctor")
	fc, ok := gc.FileContext("nc.cpp")
	if !ok {
		t.Fatalf("file context not found: nc.cpp")
	}
	root, content := cppParse(t, fc)

	// 显式构造器：嵌套类型构造命中构造器元素（METHOD、非外部）。
	cppAssertResolve(t, gc, fc,
		cppFindCall(t, root, content, "Outer::Inner(1)"),
		model.Call, "nc::Outer::Inner::Inner(int)", model.Method, false)

	// 隐式构造器（空 struct）：无显式构造器 → 不产 CALL。
	if elem := gc.Resolver().ResolveAction(gc, fc,
		cppFindCall(t, root, content, "OuterImplicit::Empty()"), model.Call); elem != nil {
		t.Errorf("implicit nested ctor should resolve nil, got %q (kind=%s ext=%v)",
			elem.QualifiedName, elem.Kind, elem.IsFormExternal)
	}

	// typedef 别名限定符 + 显式构造器：目标 QN 用底层类型 nc::base::Real 而非 rp。
	cppAssertResolve(t, gc, fc,
		cppFindCall(t, root, content, "rp::Endpoint(8080)"),
		model.Call, "nc::base::Real::Endpoint::Endpoint(int)", model.Method, false)
}

// TestResolverCppLocalTypeMember 函数内局部类型作接收者：成员调用/字段读取
// 应命中局部类型成员（type_with_qn 含函数作用域前缀），不退化外部 o::get。
func TestResolverCppLocalTypeMember(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/local_type", "local.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	cppAssertResolve(t, gc, fc,
		cppFindCall(t, root, content, "o.get()"),
		model.Call, "run_local()::Local::get() const", model.Method, false)
	cppAssertResolve(t, gc, fc,
		cppFindNode(t, root, content, "o.v"),
		model.Use, "run_local()::Local::v", model.Field, false)
}

// TestResolverCppEnumInject 无作用域枚举的枚举项注入外层类作用域：
// Caffe::CPU 应命中 Caffe::Brew::CPU（Brew 非 enum class）。
func TestResolverCppEnumInject(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/enum_inject", "enum_inject.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	for _, tc := range []struct{ text, want string }{
		{"Caffe::CPU", "ei::Caffe::Brew::CPU"},
		{"Caffe::GPU", "ei::Caffe::Brew::GPU"},
	} {
		cppAssertResolve(t, gc, fc,
			cppFindNode(t, root, content, tc.text),
			model.Use, tc.want, model.EnumConstant, false)
	}
	// enum class 的枚举项不注入外层作用域。
	cppAssertResolve(t, gc, fc,
		cppFindNode(t, root, content, "Caffe::Scoped::A"),
		model.Use, "ei::Caffe::Scoped::A", model.EnumConstant, false)
}

// TestResolverCppSubscriptElement 下标访问的静态类型是容器元素类型：
// net->input_blobs()[0]->cpu_data() / v[0].cpu_data() 都应解析到 Blob 的成员。
func TestResolverCppSubscriptElement(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/subscript_elem", "subscript_elem.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	for _, call := range []string{
		"net->input_blobs()[0]->cpu_data()",
		"blobs[0].cpu_data()",
	} {
		cppAssertResolve(t, gc, fc,
			cppFindCall(t, root, content, call),
			model.Call, "se::Blob::cpu_data() const", model.Method, false)
	}

	// 容器元素类型为不带限定的嵌套类：按当前类作用域解析到 Host::Callback，
	// 不能命中先声明的同名嵌套类 Other::Callback。
	cppAssertResolve(t, gc, fc,
		cppFindCall(t, root, content, "callbacks_[0]->on_start()"),
		model.Call, "se::Host::Callback::on_start()", model.Method, false)
}

// TestResolverCppIndirectCallNoPhantom 下标取出函数指针后的间接调用没有静态目标，
// 不能拼出 `fns::` 这类空名幻影外部函数。
func TestResolverCppIndirectCallNoPhantom(t *testing.T) {
	paths := testsupport.ResolveTree(t, "resolver/cpp/subscript_elem")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)
	for _, r := range rels {
		if r.Type != model.Call || r.Source.QualifiedName != "se::indirect()" {
			continue
		}
		if r.Target.Name == "" || strings.HasSuffix(r.Target.QualifiedName, "::") {
			t.Errorf("indirect call produced phantom target: %q", r.Target.QualifiedName)
		}
	}
}

// TestResolverCppTestMacroThis 测试宏合成函数（TEST_F/TYPED_TEST 等）位于命名空间
// 作用域，但其函数体语义上是测试套件类的成员函数：this-> 应绑定到套件类，
// 不能退化为命名空间内按短名命中的同名成员（Other::value_）。
func TestResolverCppTestMacroThis(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/test_macro_this", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 首个合成函数无 $N 后缀，第二个为 $2。
	for _, src := range []string{"ns::Fixture()", "ns::Fixture$2()"} {
		src := src
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Assign && r.Source.QualifiedName == src &&
				r.Target.QualifiedName == "ns::Fixture::value_"
		})
	}
	for _, r := range ec.Relations {
		if r.Target == nil || r.Target.QualifiedName != "ns::Other::value_" {
			continue
		}
		if strings.HasPrefix(r.Source.QualifiedName, "ns::Fixture") {
			t.Errorf("this-> in test macro resolved to unrelated Other::value_: %s -> %s",
				r.Source.QualifiedName, r.Target.QualifiedName)
		}
	}
	// 跨行的测试宏调用（TYPED_TEST(Suite,\n  Name)）也应改写为合成函数，
	// 不能留下 `TYPED_TEST(...)` 形态的伪函数元素。
	for _, def := range ec.GC.Definitions() {
		if def.Element.Kind == model.Function && strings.HasPrefix(def.Element.Name, "TYPED_TEST") {
			t.Errorf("unrewritten multiline test macro became FUNCTION: %s", def.Element.QualifiedName)
		}
	}
	testsupport.AssertDef(t, ec.GC, "TypedFixture$5()", model.Function)
	// TYPED_TEST 测试体中的 TypeParam 是 fixture 的类型参数，不是真实类型依赖：
	// 函数式转换 TypeParam(3) 不应产 CALL，局部变量类型也不应产 TYPE_ARG。
	for _, r := range ec.Relations {
		if r.Target == nil || r.Target.Name != "TypeParam" {
			continue
		}
		if r.Type == model.Call || r.Type == model.TypeArg || r.Type == model.Cast {
			t.Errorf("TypeParam in TYPED_TEST produced %s: %s -> %s",
				r.Type, r.Source.QualifiedName, r.Target.QualifiedName)
		}
	}
}

// TestResolverCppTemplateParamReceiver 模板类型参数作限定接收者（D::Desc()）：
// D 是未知类型，不得命中其它文件无关函数体内的局部类型别名 D。
func TestResolverCppTemplateParamReceiver(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/template_receiver", "*.h")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	for _, r := range ec.Relations {
		if r.Type != model.Call || r.Target == nil {
			continue
		}
		if strings.Contains(r.Target.QualifiedName, "other::UserData::set") {
			t.Errorf("template param D resolved to unrelated local alias: %s -> %s",
				r.Source.QualifiedName, r.Target.QualifiedName)
		}
		if strings.HasSuffix(r.Target.QualifiedName, "::D::Desc") ||
			strings.HasSuffix(r.Target.QualifiedName, "::D::NegatedDesc") {
			t.Errorf("template param D produced CALL: %s -> %s",
				r.Source.QualifiedName, r.Target.QualifiedName)
		}
	}
}

// TestResolverCppGlobalQualifiedType 前导 `::` 的类型 QN 归一化：
// ::std::string 与 std::string 必须是同一外部符号，不出现 `::std::` 前缀。
func TestResolverCppGlobalQualifiedType(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/global_qualified_type", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	found := false
	for _, r := range ec.Relations {
		if r.Target == nil {
			continue
		}
		if strings.HasPrefix(r.Target.QualifiedName, "::") {
			t.Errorf("target QN keeps leading :: -> %s (%s)", r.Target.QualifiedName, r.Type)
		}
		if r.Type == model.Parameter && r.Target.QualifiedName == "std::string" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected PARAMETER target std::string")
	}
}

// TestResolverCppDependentTemplate 依赖模板类型（Context::template partial<N-1>）
// 没有具体 QN，不应产 TYPE_ARG，也不应把 `Context::template partial` / `N - 1`
// 当作外部类型。
func TestResolverCppDependentTemplate(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/dependent_template", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	qn := "dep::Helper::parent_context_t"
	testsupport.AssertNoMores(t, ec.GC, qn, constants.TypeUnderlyingWithQN)
	for _, r := range ec.Relations {
		if r.Type != model.TypeArg || r.Source == nil || r.Source.QualifiedName != qn {
			continue
		}
		t.Errorf("dependent template alias produced TYPE_ARG -> %s", r.Target.QualifiedName)
	}
}

// TestResolverCppAutoLambda auto 变量从 lambda 调用推导返回类型：
// 尾置返回类型参与推导（s.size() → std::string::size）；推导失败时
// 成员调用不得拼成 `var::method` 幻影外部符号。
func TestResolverCppAutoLambda(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/auto_lambda", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.AssertMores(t, ec.GC, "al::use()::lambda$1", constants.FunctionReturnType, "std::string")
	found := false
	for _, r := range ec.Relations {
		if r.Type != model.Call || r.Target == nil {
			continue
		}
		if r.Target.QualifiedName == "std::string::size" {
			found = true
		}
		if r.Target.QualifiedName == "s::size" || r.Target.QualifiedName == "t::foo" {
			t.Errorf("unknown-typed variable produced phantom CALL: %s", r.Target.QualifiedName)
		}
	}
	if !found {
		t.Errorf("expected s.size() -> std::string::size")
	}
}

// TestResolverCppAliasContainer 容器别名的模板实参恢复：
// using Items = std::vector<Item> 的 items[0].content.size() 应解析为
// std::string::size，而不是裸 size。
func TestResolverCppAliasContainer(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/alias_container", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "ac::use(const Items&)" &&
			r.Target.QualifiedName == "std::string::size"
	})
}

// TestResolverCppRangeForAuto range-for 的 auto 循环变量按容器元素类型推导：
// item.content.size() → std::string::size。
func TestResolverCppRangeForAuto(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/range_for_auto", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "rf::use(const std::vector&)::block$1" &&
			r.Target.QualifiedName == "std::string::size"
	})
}

// TestResolverCppTemplateParamAliasLeak 模板参数别名作接收者时没有具体
// 静态类型，不产 `ParentType::operator!=` / `CurrentType::next_sibling`
// 这类幻影 CALL。
func TestResolverCppTemplateParamAliasLeak(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/template_alias_leak", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	for _, src := range []string{
		"tal::Iterator::advance()",
		"tal::Iterator::neq(const Iterator&) const",
	} {
		for _, r := range ec.Relations {
			if r.Type == model.Call && r.Source.QualifiedName == src {
				t.Errorf("%s 产生幻影 CALL -> %s", src, r.Target.QualifiedName)
			}
		}
	}

	// `this->operator!=(other)` 被 tree-sitter 解析为 function=this + ERROR，
	// 应归一化为成员调用并命中真正的运算符方法。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "tal::Ops::operator==(const Ops&) const" &&
			r.Target.QualifiedName == "tal::Ops::operator!=(const Ops&) const"
	})
}

// TestResolverCppFieldShadowsFunction 宿主类字段遮蔽命名空间同名函数：
// 成员函数体内裸名 `f(x)` 先查类作用域，std::function 字段没有静态 CALL
// 目标，不能退化为 fsh::f 或其它类的同名方法；真正的成员方法正常命中。
func TestResolverCppFieldShadowsFunction(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/field_shadow_func", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "fsh::MethodOwner::run(int)" &&
			r.Target.QualifiedName == "fsh::MethodOwner::f(int)"
	})
	for _, r := range ec.Relations {
		if r.Type == model.Call && r.Source.QualifiedName == "fsh::CallableField::run(int)" {
			t.Errorf("std::function field call should not produce CALL relation: -> %s", r.Target.QualifiedName)
		}
	}
}

// TestResolverCppUsingScopeLeak 类体内 using 声明只引入基类成员，不能作为
// 文件级类型别名污染类型解析；跨文件同名模板成员别名也不能越过可见性
// 把裸类型名展开成无关命名空间的别名。
func TestResolverCppUsingScopeLeak(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/using_scope_leak", "*.cpp", "*.h")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 类体内 `using Base::Response;` 不得让参数类型 Response 退化为 Base::Response。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "handler(Response&)" &&
			r.Target.QualifiedName == "net::Response::set_result(int)"
	})
	// 裸名 Request 应解析到 using namespace 引入的 net::Request，
	// 而非 rpc::Skeleton 模板成员别名展开出的 Operation::Request。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "useRequest(Request&)" &&
			r.Target.QualifiedName == "net::Request::reset(int)"
	})
	for _, r := range ec.Relations {
		if r.Type == model.Contain {
			continue
		}
		for _, bad := range []string{"Base::Response::", "Response::Response::", "Operation::Request::"} {
			if strings.Contains(r.Target.QualifiedName, bad) {
				t.Errorf("unexpected leaked type in target QN %q (from %s)", r.Target.QualifiedName, r.Source.QualifiedName)
			}
		}
	}
}

// TestResolverCppTemplateParamReceiverNoForeignBind 回归：模板形参作为限定接收者
// （`A::make()` / `Dtype::make()`）时实际类型未知，绝不能跨文件绑定到同名类型；
// 源码类型缺少成员时不得合成幻影外部方法；真正的外部接收者仍产外部方法。
func TestResolverCppTemplateParamReceiverNoForeignBind(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/template_param_collision", "tparam.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	// 提取器把 call_expression 的 function 字段交给 ResolveAction，这里复刻该入口
	// （整调用节点走的是另一条归一化路径）。
	callFn := func(call string) coreast.Node {
		n := cppFindCall(t, root, content, call)
		if fn := n.ChildByFieldName("function"); fn != nil {
			return fn
		}
		return n
	}

	// 单字母模板形参 A 与多字母模板形参 Dtype：都应返回 nil（不产 CALL），
	// 不能命中 collider.h 的 `using A = Impostor` / `struct Dtype`。
	for _, call := range []string{"A::make()", "Dtype::make()"} {
		if elem := gc.Resolver().ResolveAction(gc, fc, callFn(call), model.Call); elem != nil {
			t.Errorf("ResolveAction(%q) = %s (kind=%s ext=%v), want nil: 模板形参不得绑定到外部同名类型",
				call, elem.QualifiedName, elem.Kind, elem.IsFormExternal)
		}
	}

	// 源码类型 Real 没有 nope 成员：成员式与限定式都不应合成 `Real::nope` 幻影外部方法。
	for _, call := range []string{"r.nope()", "Real::nope()"} {
		if elem := gc.Resolver().ResolveAction(gc, fc, callFn(call), model.Call); elem != nil {
			t.Errorf("ResolveAction(%q) = %s, want nil: 源码类型无该成员，不应产幻影外部方法",
				call, elem.QualifiedName)
		}
	}

	// 真正的外部接收者（std::vector<int>）仍应产出外部方法，收紧不误伤。
	cppAssertResolve(t, gc, fc, cppFindCall(t, root, content, "v.push_back(1)"), model.Call,
		"std::vector::push_back", model.Method, true)

	// 流水线级：CALL 目标不得出现 collide::* 幻影，且保留 std::vector::push_back。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata",
		testsupport.ResolvePaths(t, "resolver/cpp/template_param_collision", "*.cpp", "*.h"), core.LevelRaw)
	for _, r := range ec.Relations {
		if r.Type == model.Call && r.Target != nil && strings.Contains(r.Target.QualifiedName, "collide::") {
			t.Errorf("幻影 CALL 到无关 collider 类型: %s (from %s)", r.Target.QualifiedName, r.Source.QualifiedName)
		}
	}
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Target.QualifiedName == "std::vector::push_back" && r.Target.IsFormExternal
	})
}

// TestResolverCppDependentAndPhantomMatrix 高维穷举「依赖类型」与「幻影外部符号」两类
// 系统性缺陷的所有常见形态，确保修复不是叠叠乐式补丁：
//
// 依赖类型（模板形参及其别名，实际类型未知）绝不跨文件绑定到同名真实类型：
//   - 单/多字母/非类型模板形参作限定接收者（A::make / Dtype::make / N::make）
//   - 局部变量声明为形参类型（类模板/函数模板内 Dtype d; d.inst()）
//   - 形参为形参类型（Dtype* p; p->inst()）
//   - 转换到形参后的成员链（static_cast<Dtype> / (Dtype*)）
//   - 方法返回形参（get().inst()）
//   - 智能指针内层 / 容器元素为形参（shared_ptr<Dtype>->inst / vector<Dtype>）
//   - 别名指向形参作接收者或底层（B::make / value_type::make / typename Dtype::type）
//
// 幻影外部符号：源码类型缺成员时不合成外部方法/函数；this 与表达式接收者
// 不退化为裸名；外部基类继承仍保留外部方法（收紧不误伤）。
func TestResolverCppDependentAndPhantomMatrix(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/dependent_phantom", "*.h", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 诱导弹 trap 中的真实类型名/别名，以及与形参/关键字同形的幻影名，
	// 任何关系都不应以它们为目标（否则即依赖形参被当成真实类型）。
	isPhantom := func(qn string) bool {
		switch {
		case strings.HasPrefix(qn, "trap::"):
			return true
		case qn == "Dtype" || strings.HasPrefix(qn, "Dtype::"):
			return true
		case qn == "A" || qn == "B" || qn == "value_type":
			return true
		case strings.HasPrefix(qn, "B::"), strings.HasPrefix(qn, "value_type::"):
			return true
		case qn == "inst" || qn == "nope" || strings.HasPrefix(qn, "this::"):
			return true
		}
		return false
	}
	for _, r := range ec.Relations {
		if r.Target == nil || !strings.HasSuffix(r.Source.Path, "main.cpp") {
			// 只审计被审计文件 main.cpp 的产出；trap.h 内部的类型结构与别名
			// 展开（trap::A -> trap::A::value）是合法源码关系。
			continue
		}
		if isPhantom(r.Target.QualifiedName) {
			t.Errorf("dependent/phantom target leaked: %s %s -> %s (raw=%v)",
				r.Type, r.Source.QualifiedName, r.Target.QualifiedName, r.Mores)
		}
	}

	// 真实源码成员调用应保留。
	for _, want := range []struct{ src, tgt string }{
		{"app::S6::f()", "app::S6::get()"},                      // 依赖返回类型的方法本身仍可解析
		{"app::ph1(Derived&,Base&)", "app::Base::realInBase()"}, // 继承成员
		{"app::H::f()", "app::Base::realInBase()"},              // 字段接收者的继承成员
		{"app::ph2(R3&,R4&)", "app::Base::realInBase()"},        // typedef/using 别名展开
		{"app::ph5(Real2*,Real2*)", "app::Real2::ok()"},         // 指针接收者
		{"app::ph6()", "app::Real2::ok()"},                      // 链式返回接收者
	} {
		src, tgt := want.src, want.tgt
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source.QualifiedName == src && r.Target.QualifiedName == tgt
		})
	}

	// 外部接收者/外部基类继承仍产外部方法（收紧不误伤）。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "app::S9::f()" &&
			r.Target.QualifiedName == "std::vector::at" && r.Target.IsFormExternal
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "app::ok2(std::vector&)" &&
			r.Target.QualifiedName == "std::vector::push_back" && r.Target.IsFormExternal
	})
	// Ext/Ext2 继承自外部基类：push_back 应保留为外部方法。
	for _, src := range []string{"app::ok1(Ext&)", "app::ok3(Ext2&)"} {
		src := src
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source.QualifiedName == src &&
				r.Target.Name == "push_back" && r.Target.IsFormExternal
		})
	}

	// 枚举常量使用仍解析到源码元素。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "app::ph4()" &&
			r.Target.QualifiedName == "app::E::A"
	})
}
