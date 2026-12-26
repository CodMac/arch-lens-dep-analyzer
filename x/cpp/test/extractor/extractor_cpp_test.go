package extractor_test

import (
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// TestExtractorCppStructural Import / Contain / Extend / Parameter / Return / TypeArg 全形态。
func TestExtractorCppStructural(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/structural")
	// File → 顶层元素的 Contain 由 Linker 产出，故跑完整流水线。
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)
	rels := ec.Relations

	// --- Import：项目内头文件（同目录）---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Import &&
			r.Source.QualifiedName == "extractor/cpp/structural/structural.h" &&
			r.Target.QualifiedName == "extractor/cpp/structural/structural_dep.h" &&
			!r.Target.IsFormExternal
	})
	// --- Import：系统头归外部符号 ---
	sys := testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Import &&
			r.Source.QualifiedName == "extractor/cpp/structural/structural.cpp" &&
			r.Target.QualifiedName == "vector"
	})
	if !sys.Target.IsFormExternal {
		t.Errorf("system include target should be external")
	}
	if v, _ := sys.Mores[constants.RelIncludeIsSystem].(bool); !v {
		t.Errorf("system include is_system = false, want true")
	}
	// --- Import：嵌套路径头文件（路径后缀匹配）---
	nested := testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Import &&
			r.Source.QualifiedName == "extractor/cpp/structural/structural.cpp" &&
			r.Target.QualifiedName == "extractor/cpp/structural/nested/deep.h"
	})
	if nested.Target.IsFormExternal {
		t.Errorf("nested/deep.h should resolve to project File element, got external")
	}
	// --- Import：显式相对路径（../）按包含文件目录归一化 ---
	rel := testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Import &&
			r.Source.QualifiedName == "extractor/cpp/structural/nested/rel.cpp" &&
			r.Target.QualifiedName == "extractor/cpp/structural/structural.h"
	})
	if rel.Target.IsFormExternal {
		t.Errorf("../structural.h should resolve to project File element, got external")
	}

	// --- Contain：File → 顶层元素 / Namespace → 元素 / 类 → 字段 / 函数 → 局部变量 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Contain && r.Source.Kind == model.File &&
			r.Target.QualifiedName == "st::Base"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Contain && r.Source.QualifiedName == "st" &&
			r.Target.QualifiedName == "st::Leaf"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Contain && r.Source.QualifiedName == "st::Holder" &&
			r.Target.QualifiedName == "st::Holder::dep"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Contain && r.Source.QualifiedName == "st::compute(Dep,int)" &&
			r.Target.QualifiedName == "st::compute(Dep,int)::d"
	})
	// Contain 去重（单文件内）：声明/定义同 QN 只产一条。
	impl := testsupport.CppImpl(t)
	oneFile, err := impl.Extractor.Extract("extractor/cpp/structural/structural.cpp", ec.GC)
	if err != nil {
		t.Fatalf("extract structural.cpp: %v", err)
	}
	count := 0
	for _, r := range oneFile {
		if r.Type == model.Contain && r.Source.QualifiedName == "st::compute(Dep,int)" &&
			r.Target.QualifiedName == "st::compute(Dep,int)::d" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("Contain(compute -> d) count in one file = %d, want 1 (dedup by QN)", count)
	}

	// --- Extend：单继承 / 多继承 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Extend && r.Source.QualifiedName == "st::Mid" &&
			r.Target.QualifiedName == "st::Base"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Extend && r.Source.QualifiedName == "st::Leaf" &&
			r.Target.QualifiedName == "st::Mid"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Extend && r.Source.QualifiedName == "st::Leaf" &&
			r.Target.QualifiedName == "st::Dep"
	})
	// --- Extend：模板外层 + 嵌套类基类，目标必须是嵌套类而非外层模板 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Extend && r.Source.QualifiedName == "st::NestedDerived" &&
			r.Target.QualifiedName == "st::Holder::Callback"
	})
	// --- Override：派生方法 → 嵌套基类方法（依赖上面的 EXTEND 目标正确） ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Override && r.Source.QualifiedName == "st::NestedDerived::on_change()" &&
			r.Target.QualifiedName == "st::Holder::Callback::on_change()"
	})

	// --- Parameter：源码类型 + 基本类型 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Parameter && r.Source.QualifiedName == "st::compute(Dep,int)" &&
			r.Target.QualifiedName == "st::Dep"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Parameter && r.Source.QualifiedName == "st::compute(Dep,int)" &&
			r.Target.QualifiedName == "int"
	})
	// --- Return：源码类型 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Return && r.Source.QualifiedName == "st::make_dep()" &&
			r.Target.QualifiedName == "st::Dep"
	})
	// --- Return：void 不产 ---
	if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Return && r.Source.QualifiedName == "st::no_return(Dep)"
	}) {
		t.Errorf("void return should not produce RETURN relation")
	}

	// --- TypeArg：字段类型 + 模板实参 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "st::Holder::dep" &&
			r.Target.QualifiedName == "st::Dep"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "st::Holder::nested" &&
			r.Target.QualifiedName == "st::Holder"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "st::Holder::nested" &&
			r.Target.QualifiedName == "st::Dep"
	})
	// --- TypeArg：局部变量类型 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "st::compute(Dep,int)::d" &&
			r.Target.QualifiedName == "st::Dep"
	})
	// --- TypeArg：全局变量类型 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "st::g_dep" &&
			r.Target.QualifiedName == "st::Dep"
	})
	// --- TypeArg：基本类型不产 ---
	if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "st::g_count"
	}) {
		t.Errorf("primitive variable type should not produce TYPE_ARG")
	}
}

// TestExtractorCppInitUse 初始化表达式里的裸标识符要产 USE：
// int x = gv / Color c = RED 不能因 init_declarator 被整体当成声明点而漏掉。
func TestExtractorCppInitUse(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/init_use", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, want := range []string{"iu_gv", "IuColor::IU_RED"} {
		name := want
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Use && r.Source.QualifiedName == "iu_use()" &&
				r.Target.QualifiedName == name
		})
	}
}

// TestExtractorCppRangeForDeclNotUse range-for 循环变量声明点不产 USE，
// 循环体中对它的引用才产 USE。
func TestExtractorCppRangeForDeclNotUse(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/scope", "scp.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// 声明点（line 25 `for (int v : arr)`）不应有 USE。
	for _, r := range rels {
		if r.Type == model.Use && r.Target != nil &&
			r.Target.QualifiedName == "scope_user(int)::block$5::v" &&
			r.Location != nil && r.Location.StartLine == 25 {
			t.Errorf("range-for 循环变量声明不应产 USE: %s:%d",
				r.Location.FilePath, r.Location.StartLine)
		}
	}
	// 循环体（line 26 `int in_range = v;`）的引用应产 USE。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Target != nil &&
			r.Target.QualifiedName == "scope_user(int)::block$5::v" &&
			r.Location != nil && r.Location.StartLine == 26
	})
}

// TestExtractorCppStructuredBindingDeclNotUse 结构化绑定声明名不产 USE，
// 初始化表达式中的引用仍产 USE。
func TestExtractorCppStructuredBindingDeclNotUse(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/variable", "var.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, name := range []string{"var_user(int)::sb_first", "var_user(int)::sb_second"} {
		for _, r := range rels {
			if r.Type == model.Use && r.Target != nil &&
				r.Target.QualifiedName == name &&
				r.Location != nil && r.Location.StartLine == 61 {
				t.Errorf("结构化绑定声明名 %s 不应产 USE", name)
			}
		}
	}
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Target != nil &&
			r.Target.QualifiedName == "var_user(int)::pair_like" &&
			r.Location != nil && r.Location.StartLine == 61
	})
}

// TestExtractorCppCrossFileContain 跨文件同 QN 类型的 CONTAIN 归属各自文件：
// 各文件的 Outer 只包含本文件成员，不把其它文件同名类型的成员挂过来。
func TestExtractorCppCrossFileContain(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/alias_scope", "nested.cpp")
	paths = append(paths, testsupport.ResolvePaths(t, "collector/cpp/class", "cls.cpp")...)
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	find := func(srcPath, target string) {
		var found *model.DependencyRelation
		for _, r := range ec.Relations {
			if r.Type != model.Contain || r.Source == nil || r.Target == nil {
				continue
			}
			if r.Source.QualifiedName == "Outer" && r.Target.QualifiedName == target {
				found = r
				break
			}
		}
		if found == nil {
			t.Fatalf("no CONTAIN Outer -> %s", target)
		}
		if found.Source.Path != srcPath {
			t.Errorf("CONTAIN Outer -> %s Source.Path = %q, want %q", target, found.Source.Path, srcPath)
		}
	}
	find("binder/cpp/alias_scope/nested.cpp", "Outer::alias_t")
	find("collector/cpp/class/cls.cpp", "Outer::static_field")
}

// TestExtractorCppTypeArgScope 字段 TYPE_ARG 按使用位置的作用域解析：
// 嵌套同名类型 Payload 必须命中最近的 Outer::Inner::Payload。
func TestExtractorCppTypeArgScope(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/typearg_scope")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg &&
			r.Source.QualifiedName == "ta::Outer::Inner::p" &&
			r.Target.QualifiedName == "ta::Outer::Inner::Payload"
	})
}

// TestExtractorCppOperatorOverload 二元运算符重载：a + b → operator+。
func TestExtractorCppOperatorOverload(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/operator_overload")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, name := range []string{"operator+", "operator=="} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == "op::use(Vec,Vec)" &&
				strings.Contains(r.Target.QualifiedName, name)
		})
	}
	// 内置类型运算不产运算符 CALL。
	for _, r := range rels {
		if r.Type == model.Call && strings.Contains(r.Target.QualifiedName, "operator") &&
			r.Source.QualifiedName == "op::use(Vec,Vec)" && r.Location != nil && r.Location.StartLine == 12 {
			t.Errorf("builtin operator should not produce CALL: %s", r.Target.QualifiedName)
		}
	}
}

// TestExtractorCppFreeOperator 自由函数形式的二元运算符重载：a + b → operator+(A, B)。
func TestExtractorCppFreeOperator(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/free_operator")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, name := range []string{"operator+", "operator=="} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == "fo::use(Money,Money)" &&
				strings.Contains(r.Target.QualifiedName, name)
		})
	}
}

// TestExtractorCppMacroUse 宏不展开，但宏的使用链接到 MACRO 元素（USE）。
func TestExtractorCppMacroUse(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/macro_use")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, name := range []string{"SQUARE", "FLAG"} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Use &&
				r.Source.QualifiedName == "use_macro(int)" &&
				r.Target.QualifiedName == name &&
				r.Target.Kind == model.Macro
		})
	}
	// 函数式宏名裸用（无 `(`）不是宏调用，不应产 USE。
	for _, r := range rels {
		if r.Target != nil && r.Target.QualifiedName == "FUNC_ONLY" {
			t.Fatalf("函数式宏裸用不应产关系，得到 %s -> %s", r.Type, r.Target.QualifiedName)
		}
	}
}

// TestExtractorCppActions Call / Create / Cast / Assign / Use / Throw 全形态。
func TestExtractorCppActions(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/actions")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// --- Call：自由函数重载按实参个数 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::caller(int)" &&
			r.Target.QualifiedName == "act::free_fn(int)"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::caller(int)" &&
			r.Target.QualifiedName == "act::free_fn(int,int)"
	})
	// --- Call：当前命名空间 / 限定命名空间 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::caller(int)" &&
			r.Target.QualifiedName == "act::ns_free()"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::caller(int)" &&
			r.Target.QualifiedName == "act::inner::ns_free()"
	})
	// --- Call：成员 / 指针成员 / 静态成员 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::caller(int)" &&
			r.Target.QualifiedName == "act::Widget::draw()"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::caller(int)" &&
			r.Target.QualifiedName == "act::Widget::create()"
	})
	// --- Call：可调用对象 obj(args) → operator() ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::caller(int)" &&
			r.Target.QualifiedName == "act::Widget::operator()(int)"
	})
	// --- Call：const 成员 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::caller(int)" &&
			r.Target.QualifiedName == "act::Target::get() const"
	})
	// --- 链式调用 f()(a)(b)：只对最内层函数产一条 CALL，不重复 ---
	chained := 0
	for _, r := range rels {
		if r.Type == model.Call && r.Source.QualifiedName == "act::chained_call()" &&
			r.Target.QualifiedName == "act::free_fn(int)" {
			chained++
		}
	}
	if chained != 1 {
		t.Errorf("chained call free_fn(1)(2)(3) CALL count = %d, want 1", chained)
	}
	// --- 花括号临时对象调用 T{}(args) → operator() ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::brace_call()" &&
			r.Target.QualifiedName == "act::Functor::operator()(int) const"
	})
	// --- 立即调用 lambda（函数体 / 命名空间作用域变量初始化）→ Lambda 元素 ---
	for _, src := range []string{"act::iife()", "act::ns_table"} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source.QualifiedName == src &&
				r.Target.Kind == model.Lambda
		})
	}

	// --- Create + 构造器 CALL ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Create && r.Source.QualifiedName == "act::maker()" &&
			r.Target.QualifiedName == "act::Widget"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::maker()" &&
			r.Target.QualifiedName == "act::Widget::Widget()"
	})
	// 构造器 CALL 按实参个数选重载（new Widget(3) → Widget(int)）。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::maker()" &&
			r.Target.QualifiedName == "act::Widget::Widget(int)"
	})

	// --- Cast：C 风格 / static_cast / dynamic_cast / const_cast / reinterpret_cast ---
	castTargets := map[string]bool{}
	for _, r := range rels {
		if r.Type == model.Cast && r.Source.QualifiedName == "act::caster(void*,Base*)" {
			castTargets[r.Target.QualifiedName] = true
		}
	}
	for _, want := range []string{"act::Target", "act::Base"} {
		if !castTargets[want] {
			t.Errorf("CAST target %s not found (got %v)", want, castTargets)
		}
	}
	// 括号操作数 C 风格强转 (T)(x) 仍产 CAST
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Cast && r.Source.QualifiedName == "act::paren_caster(void*)" &&
			r.Target.QualifiedName == "act::Target"
	})
	// (void)x 抑制不产 CAST
	if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Cast && r.Target.QualifiedName == "void"
	}) {
		t.Errorf("(void)x should not produce CAST")
	}
	// 成员函数指针类型转换：类型内的 call_expression 不得产指向基本类型的幻影 CALL
	for _, prim := range []string{"void", "int"} {
		prim := prim
		if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call && r.Source.QualifiedName == "act::member_cast(Target*)" &&
				r.Target.QualifiedName == prim
		}) {
			t.Errorf("member-function-pointer cast should not produce CALL to %q", prim)
		}
	}

	// --- Assign：初始化 / 赋值 / 字段赋值 / 复合赋值 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "act::assigner(Target*,int)" &&
			r.Target.QualifiedName == "act::assigner(Target*,int)::local"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "act::assigner(Target*,int)" &&
			r.Target.QualifiedName == "act::Target::field"
	})
	// 复合赋值运算符记录
	compound := testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "act::assigner(Target*,int)" &&
			r.Target.QualifiedName == "act::assigner(Target*,int)::local" &&
			r.Mores[constants.RelAssignOperator] == "+="
	})
	if compound == nil {
		t.Errorf("compound assignment operator not recorded")
	}
	// 初始化标记
	init := testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "act::assigner(Target*,int)" &&
			r.Target.QualifiedName == "act::assigner(Target*,int)::local" &&
			r.Mores[constants.RelAssignIsInitializer] == true
	})
	if init == nil {
		t.Errorf("initializer flag not recorded")
	}
	// 括号解引用下标赋值 (*p)[0] = v：assignRoot 穿透 parenthesized_expression 找到基对象 p。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "act::deref_index_assign(int**,int)" &&
			r.Target.QualifiedName == "act::deref_index_assign(int**,int)::p"
	})
	// 指针算术/自增解引用赋值 *(p + n) = v / *(p++) = v：基对象均为 p，共 2 条。
	arithAssigns := 0
	for _, r := range rels {
		if r.Type == model.Assign && r.Source.QualifiedName == "act::deref_ptr_arith_assign(int*,int)" &&
			r.Target.QualifiedName == "act::deref_ptr_arith_assign(int*,int)::p" {
			arithAssigns++
		}
	}
	if arithAssigns != 2 {
		t.Errorf("deref pointer-arith assignments to p = %d, want 2", arithAssigns)
	}
	// this->field[i] = v：基对象是字段 items（不能下钻到 this 而丢失字段）。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Assign && r.Source.QualifiedName == "act::Widget::setItem(int,int)" &&
			r.Target.QualifiedName == "act::Widget::items"
	})

	// 赋值左值只产 ASSIGN，不产指向自身的 USE（避免重复）。
	if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::assigner(Target*,int)" &&
			r.Target.QualifiedName == "act::assigner(Target*,int)::local" &&
			r.Location != nil && r.Location.StartLine == 71
	}) {
		t.Errorf("assignment LHS local should not produce USE")
	}
	if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::Target::set(int)" &&
			r.Target.QualifiedName == "act::Target::field"
	}) {
		t.Errorf("assignment LHS field should not produce USE")
	}

	// --- Use：字段 / 变量 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::user(Target*,int)" &&
			r.Target.QualifiedName == "act::Target::field"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::user(Target*,int)" &&
			r.Target.QualifiedName == "act::user(Target*,int)::a"
	})
	// --- Use：类内默认成员初始化值（static const T x = Enum::V）---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::Config::default_mode" &&
			r.Target.QualifiedName == "act::Mode::MODE_A"
	})

	// --- Throw：throw new T / throw T(...) / throw var ---
	throwTargets := map[string]bool{}
	for _, r := range rels {
		if r.Type == model.Throw {
			throwTargets[r.Target.QualifiedName] = true
		}
	}
	if !throwTargets["act::MyError"] {
		t.Errorf("THROW target act::MyError not found (got %v)", throwTargets)
	}
	// 三种形态各一条
	throwCount := len(testsupport.RelFilter(rels, model.Throw))
	if throwCount != 3 {
		t.Errorf("THROW count = %d, want 3 (new/call/var)", throwCount)
	}

	// --- most vexing parse：T x(Y(a)); 产 Y 的 CALL 与实参 a 的 USE ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::vexing_caller()" &&
			r.Target.QualifiedName == "act::GetValue(int)"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::vexing_caller()" &&
			r.Target.QualifiedName == "act::vexing_arg"
	})

	// --- 多参数 most vexing parse：T x(a, b); 产构造器 CALL 与各实参 USE ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::vexing_multi_caller()" &&
			r.Target.QualifiedName == "act::MultiThing::MultiThing(int,int)"
	})
	for _, arg := range []string{"act::vexing_multi_caller()::mvp_left", "act::vexing_multi_caller()::mvp_right"} {
		arg := arg
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Use && r.Source.QualifiedName == "act::vexing_multi_caller()" &&
				r.Target.QualifiedName == arg
		})
	}

	// --- 单参数裸标识符 most vexing parse：T x(a); 产构造器 CALL 与实参 USE ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::vexing_single_caller()" &&
			r.Target.QualifiedName == "act::SingleThing::SingleThing(int)"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::vexing_single_caller()" &&
			r.Target.QualifiedName == "act::vexing_single_caller()::mvp_count"
	})

	// --- 单参数限定名实参 most vexing parse：T x(E::NUM); 产构造器 CALL 与实参 USE ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::vexing_qual_caller()" &&
			r.Target.QualifiedName == "act::SingleThing::SingleThing(int)"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::vexing_qual_caller()" &&
			r.Target.QualifiedName == "act::QualField::QF_NUM"
	})

	// --- 多参数含函数调用实参 most vexing parse：T x(f(), a); 产构造器 CALL 与实参 USE ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::vexing_call_arg_caller()" &&
			r.Target.QualifiedName == "act::MultiThing::MultiThing(int,int)"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::vexing_call_arg_caller()" &&
			r.Target.QualifiedName == "act::vexing_call_source()"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "act::vexing_call_arg_caller()" &&
			r.Target.QualifiedName == "act::vexing_call_arg_caller()::mvp_tail"
	})

	// --- 间接调用 (*f())()：只产内层 f 的 CALL，不重复记为对 f 的调用 ---
	indirectCalls := 0
	for _, r := range rels {
		if r.Type == model.Call && r.Source.QualifiedName == "act::vexing_indirect_caller()" &&
			r.Target.QualifiedName == "act::vexing_rng_ptr()" {
			indirectCalls++
		}
	}
	if indirectCalls != 1 {
		t.Fatalf("(*f())() should produce exactly 1 CALL to f, got %d", indirectCalls)
	}

	// --- using 引入的外部类型构造调用：不得退化为全局短名命中同名函数 ---
	for _, r := range rels {
		if r.Type == model.Call && r.Source.QualifiedName == "act::using_ext_type_caller(int)" &&
			r.Target.QualifiedName == "act::path(int)" {
			t.Fatalf("using-declared external type cast must not resolve to same-named function act::path(int)")
		}
	}

	// --- 基本类型函数式转换 unsigned(x)/int(x)：不得产函数 CALL ---
	for _, r := range rels {
		if r.Type == model.Call && r.Source.QualifiedName == "act::primitive_cast(int)" &&
			(r.Target.QualifiedName == "int" || r.Target.QualifiedName == "unsigned") {
			t.Fatalf("primitive functional cast must not produce CALL to %q", r.Target.QualifiedName)
		}
	}

	// --- 构造器临时对象链式成员调用：ChainCtor(n).get() → act::ChainCtor::get() const ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::chain_ctor_chain(int)" &&
			r.Target.QualifiedName == "act::ChainCtor::get() const"
	})

	// --- 限定名智能指针包装：internal::scoped_ptr<T> 的 -> 解包到 T ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::HasWrappedPtr::len() const" &&
			r.Target.QualifiedName == "std::string::size"
	})
	for _, r := range rels {
		if r.Type == model.Call && r.Source.QualifiedName == "act::HasWrappedPtr::len() const" &&
			r.Target.QualifiedName == "act::internal::scoped_ptr::size" {
			t.Fatalf("qualified scoped_ptr must unwrap to inner type, got %q", r.Target.QualifiedName)
		}
	}

	// --- 前导 :: 的全局函数调用：::g_global_fn → 全局源码函数 ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "g_lead_global(int)" &&
			r.Target.QualifiedName == "g_global_fn(int)"
	})

	// --- 构造器尾部默认形参：new TailCtor(1) 选中 TailCtor(int,int=0) ---
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "act::tail_maker()" &&
			r.Target.QualifiedName == "act::TailCtor::TailCtor(int,int)"
	})
}

// TestExtractorCppCapture Lambda 捕获推导全形态。
func TestExtractorCppCapture(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/capture")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	caps := testsupport.RelFilter(rels, model.Capture)
	// 值捕获 / 引用捕获 / 全捕获 / 嵌套 lambda / 赋值推导
	want := map[string]bool{
		"capture_cases(int)::by_value":      false,
		"capture_cases(int)::by_ref":        false,
		"capture_cases(int)::assigned":      false,
		"capture_cases(int)::lambda$6::mid": false,
	}
	for _, c := range caps {
		if c.Source.Kind != model.Lambda {
			t.Errorf("CAPTURE source kind = %s, want LAMBDA", c.Source.Kind)
		}
		if _, ok := want[c.Target.QualifiedName]; ok {
			want[c.Target.QualifiedName] = true
		}
	}
	for qn, found := range want {
		if !found {
			t.Errorf("CAPTURE target %s not found", qn)
		}
	}
	// 无捕获 lambda 不产 CAPTURE
	for _, c := range caps {
		if c.Source.QualifiedName == "capture_cases(int)::lambda$4" {
			t.Errorf("captureless lambda should not produce CAPTURE")
		}
	}
	// lambda 自身参数/局部变量不构成捕获
	for _, c := range caps {
		if c.Target.QualifiedName == "capture_cases(int)::lambda$5::p" ||
			c.Target.QualifiedName == "capture_cases(int)::lambda$5::inner" {
			t.Errorf("lambda-internal variable %s should not be CAPTURE", c.Target.QualifiedName)
		}
	}
	// CAPTURE 去重：同一 (lambda, target) 只一条
	seen := map[string]bool{}
	for _, c := range caps {
		key := c.Source.QualifiedName + "->" + c.Target.QualifiedName
		if seen[key] {
			t.Errorf("duplicate CAPTURE %s", key)
		}
		seen[key] = true
	}
}

// TestExtractorCppImplLink 声明-实现链接：1 头多源 / static / 只声明 / 类外定义。
func TestExtractorCppImplLink(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/impl_link")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 1 头 ↔ 多源：split_a 与 split_b 分散在两个源文件
	a := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "impl::split_a(int)"
	})
	if a.Source.Path != "extractor/cpp/impl_link/impl_a.cpp" ||
		a.Target.Path != "extractor/cpp/impl_link/impl.h" {
		t.Errorf("split_a ImplLink paths = %s -> %s", a.Source.Path, a.Target.Path)
	}
	b := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "impl::split_b(int)"
	})
	if b.Source.Path != "extractor/cpp/impl_link/impl_b.cpp" ||
		b.Target.Path != "extractor/cpp/impl_link/impl.h" {
		t.Errorf("split_b ImplLink paths = %s -> %s", b.Source.Path, b.Target.Path)
	}

	// 正常配对 + 签名
	paired := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "impl::paired(int)"
	})
	if sig, _ := paired.Mores[constants.RelImplLinkSignature].(string); sig != "impl::paired(int)" {
		t.Errorf("paired signature = %q", sig)
	}
	// ImplLink 定位由定义端承载。
	if paired.Location == nil {
		t.Errorf("paired ImplLink should carry Location")
	}

	// 类外定义配对
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "impl::Service::member(int)"
	})

	// static 函数不配对
	if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "impl::file_local(int)"
	}) {
		t.Errorf("static function should not be ImplLink-paired")
	}
	// 只声明不定义不建链接
	if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "impl::declared_only(int)"
	}) {
		t.Errorf("declaration-only function should not be ImplLink-paired")
	}
	// 类内 inline 定义不配对
	if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "impl::Service::inline_member(int)"
	}) {
		t.Errorf("inline member should not be ImplLink-paired")
	}
	// 定义文件未 include 声明所在头文件：同签名也不得跨 TU 配对。
	if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "impl::orphan(int)"
	}) {
		t.Errorf("definition must not pair with declaration outside its include closure")
	}

	// 同一 QN 在多文件各有定义：去重键须含定义路径，两份定义都应配对。
	dupDefs := make(map[string]bool)
	for _, r := range ec.Relations {
		if r.Type == model.ImplLink && r.Source.QualifiedName == "impl::dup_def(int)" {
			if r.Target.Path != "extractor/cpp/impl_link/impl.h" {
				t.Errorf("dup_def ImplLink target = %s", r.Target.Path)
			}
			dupDefs[r.Source.Path] = true
		}
	}
	for _, want := range []string{
		"extractor/cpp/impl_link/dup_a.cpp",
		"extractor/cpp/impl_link/dup_b.cpp",
	} {
		if !dupDefs[want] {
			t.Errorf("missing ImplLink for duplicate-QN definition %s", want)
		}
	}
}

// TestExtractorContainNamespace 覆盖 namespace 层级拓扑。
func TestExtractorContainNamespace(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/base", "*.cpp", "*.h")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// Namespace → SubNamespace
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Contain && r.Source.Kind == model.Namespace &&
			r.Source.QualifiedName == "app" && r.Target.QualifiedName == "app::core"
	})
	// Namespace → File
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Contain && r.Source.Kind == model.Namespace &&
			r.Source.QualifiedName == "app" && r.Target.Kind == model.File
	})
	// File → 顶层元素
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Contain && r.Source.Kind == model.File &&
			r.Target.QualifiedName == "app::Box"
	})
}

// TestExtractorCppFriend 友元关系：类 → 友元类型 / 友元函数。
func TestExtractorCppFriend(t *testing.T) {
	paths := testsupport.ResolveTree(t, "collector/cpp/class")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// friend class FriendClass;
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Friend &&
			r.Source.QualifiedName == "Outer" &&
			r.Target.QualifiedName == "FriendClass"
	})
	// friend void friend_func(Outer&);（目标为命名空间级函数）
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Friend &&
			r.Source.QualifiedName == "Outer" &&
			r.Target.QualifiedName == "friend_func(Outer&)"
	})
}

// TestExtractorCppModule C++20 模块导入合成 IMPORT（cpp.import.is_module）。
func TestExtractorCppModule(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/module", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	mods := map[string]bool{}
	for _, r := range ec.Relations {
		if r.Type != model.Import || r.Source.QualifiedName != "collector/cpp/module/mod.cpp" {
			continue
		}
		if v, _ := r.Mores[constants.RelImportIsModule].(bool); !v {
			continue
		}
		mods[r.Target.QualifiedName] = true
		if r.Target.QualifiedName == "reexport.mod" {
			if v, _ := r.Mores[constants.RelImportIsExport].(bool); !v {
				t.Errorf("reexport.mod should be marked is_export")
			}
		}
	}
	for _, want := range []string{"vector", "local.h", "other.mod", "reexport.mod"} {
		if !mods[want] {
			t.Errorf("missing module import target %q (got %v)", want, mods)
		}
	}
}

// TestExtractorCppSingleLetterType 单大写字母的真实类型（T/B）不被当作模板变量。
func TestExtractorCppSingleLetterType(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/single_letter", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// 继承：U : T、n::D : n::B
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Extend && r.Source.QualifiedName == "U" && r.Target.QualifiedName == "T"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Extend && r.Source.QualifiedName == "n::D" && r.Target.QualifiedName == "n::B"
	})
	// 参数：take_t(T)、n::take_b(n::B)
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Parameter && r.Source.QualifiedName == "take_t(T)" && r.Target.QualifiedName == "T"
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Parameter && r.Source.QualifiedName == "n::take_b(B)" && r.Target.QualifiedName == "n::B"
	})
	// 返回类型：make_t() → T
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Return && r.Source.QualifiedName == "make_t()" && r.Target.QualifiedName == "T"
	})
}

// TestExtractorCppNamedParamAlias 命名参数应使用 Binder 的作用域化 QN，
// 而不是回退到 raw 文本（否则嵌套同名别名会命中外层）。
func TestExtractorCppNamedParamAlias(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/param_alias", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Parameter &&
			r.Source.QualifiedName == "O::I::f(AA)" &&
			r.Target.QualifiedName == "YY"
	})
	// 不应解析到外层别名 O::AA。
	if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Parameter && r.Source.QualifiedName == "O::I::f(AA)" &&
			r.Target.QualifiedName == "O::AA"
	}) {
		t.Errorf("parameter AA should resolve to inner YY, not outer O::AA")
	}
}

// TestExtractorCppCaseEnumUse case 标签中的枚举常量应产 USE。
func TestExtractorCppCaseEnumUse(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/case_use", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, want := range []string{"Color::RED", "Color::GREEN"} {
		target := want
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Use && r.Source.QualifiedName == "f(Color)::block$1" &&
				r.Target.QualifiedName == target
		})
	}
}

// TestExtractorCppTypedefDependency typedef/using 的底层类型产 TypeArg。
func TestExtractorCppTypedefDependency(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/typedef_dep", "*.cpp")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, tc := range []struct{ src, tgt string }{
		{"TdAlias", "TdBase"},
		{"TdBoxFoo", "TdBox"},
		{"TdBoxFoo", "TdFoo"},
		// typedef 展开为基本类型时仍依赖别名本身，不能退化为外部 int。
		{"g_count_alias", "TdCount"},
	} {
		src, tgt := tc.src, tc.tgt
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.TypeArg && r.Source.QualifiedName == src && r.Target.QualifiedName == tgt
		})
	}
	// 匿名 struct 承载的 typedef 不产关系，也不绑定底层 QN（底层文本不是类型名）。
	if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "TdAnon"
	}) {
		t.Errorf("anonymous typedef should not produce TypeArg")
	}
	if anon := testsupport.AssertDef(t, gc, "TdAnon", model.Type); anon != nil {
		if _, ok := anon.GetMores()[constants.TypeUnderlyingWithQN]; ok {
			t.Errorf("anonymous typedef TdAnon should not have underlying_with_qn")
		}
	}
}

// TestExtractorCppStackCtorCall 栈对象构造（T x(args) / T x{args}）产构造器 CALL。
func TestExtractorCppStackCtorCall(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/ctor_init", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// Ctor a(1) 与 Ctor c = Ctor(3) 各产一条 CALL → Ctor::Ctor(int)。
	n := 0
	for _, r := range rels {
		if r.Type == model.Call && r.Source.QualifiedName == "ci_fn()" && r.Target.QualifiedName == "Ctor::Ctor(int)" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("CALL Ctor::Ctor(int) count = %d, want 2", n)
	}
	// Ctor b{1, 2} → Ctor::Ctor(int,int)
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "ci_fn()" &&
			r.Target.QualifiedName == "Ctor::Ctor(int,int)"
	})
}

// TestExtractorCppDelegatingCtor 委托构造 `Delegating() : Delegating(0) {}` 产 CALL。
func TestExtractorCppDelegatingCtor(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/ctor_dtor", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// 委托目标：同类另一构造器
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call &&
			r.Source.QualifiedName == "Delegating::Delegating()" &&
			r.Target.QualifiedName == "Delegating::Delegating(int)"
	})
	// 普通成员初始化 value_(v) 仍是 ASSIGN，不应误产 CALL
	if testsupport.HasRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "Delegating::Delegating(int)"
	}) {
		t.Errorf("member initializer value_(v) should not produce CALL")
	}
}

// TestExtractorCppDesignatedInit 指定初始化 P p{.x = 1} 产字段 ASSIGN。
func TestExtractorCppDesignatedInit(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/designated_init", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, field := range []string{"DiPoint::x", "DiPoint::y"} {
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Assign && r.Source.QualifiedName == "di_fn()" &&
				r.Target.QualifiedName == field
		})
	}
}

// TestExtractorCppUsingDecl using 声明 / 命名空间别名产 USE 依赖。
func TestExtractorCppUsingDecl(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/using_decl", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	cases := []struct {
		src, tgt string
	}{
		{"UdDerived", "UdBase::ud_method()"},
		{"ud_fn()", "udns::ud_free()"},
		{"extractor/cpp/using_decl/ud.cpp", "udns"},
	}
	for _, tc := range cases {
		src, tgt := tc.src, tc.tgt
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Use && r.Source.QualifiedName == src && r.Target.QualifiedName == tgt
		})
	}
	// `using ns::Type;` 应解析到源码内类型，而非外部函数兜底。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Target.QualifiedName == "udns::UdType" &&
			r.Target.Kind == model.Struct && !r.Target.IsFormExternal
	})
	// `using namespace ns;` 目标是命名空间，不得误判为外部函数。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Target.QualifiedName == "udns2" &&
			r.Target.Kind == model.Namespace
	})
	// 限定名别名指向源码内命名空间。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Target.QualifiedName == "udns_outer::inner" &&
			r.Target.Kind == model.Namespace && !r.Target.IsFormExternal
	})
	// 外部命名空间别名（简单名 / 限定名）兜底为外部 Namespace，不得静默丢弃。
	for _, tgt := range []string{"extns", "boost::python"} {
		tgt := tgt
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Use && r.Target.QualifiedName == tgt &&
				r.Target.Kind == model.Namespace && r.Target.IsFormExternal
		})
	}
	// using namespace 的相对命名空间按当前作用域补前缀解析到源码命名空间。
	for _, src := range []string{"rel_ns::deep::rel_user()", "rel_ns::rel_qual_user()", "rel_ns::abs_qual_user()"} {
		src := src
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Use && r.Source.QualifiedName == src &&
				r.Target.QualifiedName == "rel_ns::inner" &&
				r.Target.Kind == model.Namespace && !r.Target.IsFormExternal
		})
	}
}

// TestExtractorCppCallTemplateArg 调用表达式模板实参产 TYPE_ARG。
// 覆盖非限定名、限定名（std::make_shared）与成员模板调用（box.put）三种形态。
func TestExtractorCppCallTemplateArg(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/call_targ", "*.cpp")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	var got []*model.DependencyRelation
	for _, r := range rels {
		if r.Type == model.TypeArg && r.Source.QualifiedName == "ct_fn()" &&
			r.Target.QualifiedName == "CtFoo" {
			got = append(got, r)
		}
	}
	if len(got) != 3 {
		t.Fatalf("期望 3 条 TYPE_ARG→CtFoo（非限定/限定/成员模板调用），实际 %d", len(got))
	}
}

// TestExtractorCppImplLinkSignature ImplLink 签名规范化：
// typedef 别名 / struct tag / 数组↔指针 配对，const/引用/指针重载各自区分。
func TestExtractorCppImplLinkSignature(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/impl_signature")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	pairs := [][2]string{
		{"sig_alias(int)", "sig_alias(SigInt)"},
		{"sig_tag(SigPoint)", "sig_tag(SigPoint)"},
		{"sig_arr(int*)", "sig_arr(int[])"},
		{"sig_ov(SigPoint)", "sig_ov(SigPoint)"},
		{"sig_ov(const SigPoint&)", "sig_ov(const SigPoint&)"},
		{"sig_ov(SigPoint*)", "sig_ov(SigPoint*)"},
		{"sig_unsigned(unsigned int)", "sig_unsigned(unsigned)"},
		{"sig_long(long int)", "sig_long(long)"},
	}
	for _, p := range pairs {
		src, tgt := p[0], p[1]
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink && r.Source.QualifiedName == src &&
				r.Target.QualifiedName == tgt
		})
	}
	// 三种重载各自独立配对，不互相误并。
	n := 0
	for _, r := range ec.Relations {
		if r.Type == model.ImplLink && strings.HasPrefix(r.Source.QualifiedName, "sig_ov(") {
			n++
		}
	}
	if n != 3 {
		t.Errorf("sig_ov ImplLink count = %d, want 3", n)
	}
}

// TestExtractorCppImplLinkMultiDecl 同一函数在多个头文件声明时全部建 ImplLink。
func TestExtractorCppImplLinkMultiDecl(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/impl_multi_decl")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	targets := map[string]bool{}
	for _, r := range ec.Relations {
		if r.Type == model.ImplLink && r.Source.QualifiedName == "md::shared(int)" {
			targets[r.Target.Path] = true
		}
	}
	for _, want := range []string{
		"linker/cpp/impl_multi_decl/ma.h",
		"linker/cpp/impl_multi_decl/mb.h",
	} {
		if !targets[want] {
			t.Errorf("ImplLink target %s missing, got %v", want, targets)
		}
	}
}

// TestExtractorCppImplLinkStatic static 成员函数参与 ImplLink，static 自由函数不参与。
func TestExtractorCppImplLinkStatic(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/impl_static")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source.QualifiedName == "sd::Svc::make(int)" &&
			r.Target.QualifiedName == "sd::Svc::make(int)"
	})
	if testsupport.HasRel(ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && strings.Contains(r.Source.QualifiedName, "local")
	}) {
		t.Errorf("static free function should not be ImplLink-paired")
	}
}

// TestExtractorCppNestedNamespace C++17 嵌套 namespace 创建中间层级元素与边。
func TestExtractorCppNestedNamespace(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/nested_ns")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 每个前缀都是真实元素。
	for _, qn := range []string{"na", "na::nb", "na::nb::nc"} {
		testsupport.AssertDef(t, ec.GC, qn, model.Namespace)
	}
	// 层级边 na → na::nb → na::nb::nc。
	for _, pair := range [][2]string{{"na", "na::nb"}, {"na::nb", "na::nb::nc"}} {
		src, tgt := pair[0], pair[1]
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Contain && r.Source.Kind == model.Namespace &&
				r.Source.QualifiedName == src && r.Target.QualifiedName == tgt
		})
	}
	// Namespace → File 的源必须是真实元素（无悬空中间层）。
	nsSet := map[string]bool{}
	for _, def := range ec.GC.Definitions() {
		if def.Element.Kind == model.Namespace {
			nsSet[def.Element.QualifiedName] = true
		}
	}
	for _, r := range ec.Relations {
		if r.Type == model.Contain && r.Source.Kind == model.Namespace && r.Target.Kind == model.File {
			if !nsSet[r.Source.QualifiedName] {
				t.Errorf("dangling Namespace→File source: %s", r.Source.QualifiedName)
			}
		}
	}
}

// TestExtractorCppOutOfLineFileRoot 类外/跨文件定义产 File → 元素 边。
func TestExtractorCppOutOfLineFileRoot(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/out_of_line")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	const file = "linker/cpp/out_of_line/ool.cpp"
	for _, qn := range []string{"ol::Svc::m()", "ol::freef(int)"} {
		want := qn
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Contain && r.Source.Kind == model.File &&
				r.Source.QualifiedName == file && r.Target.QualifiedName == want
		})
	}

	// Kind 归正：namespace 限定的自由函数定义是 FUNCTION，类外方法定义仍是 METHOD。
	kinds := map[string]model.ElementKind{}
	for _, d := range ec.GC.FindAllByQualifiedName("ol::freef(int)") {
		if d.Element.Path == file {
			kinds["freef"] = d.Element.Kind
		}
	}
	if kinds["freef"] != model.Function {
		t.Errorf("ol::freef(int) kind = %s, want FUNCTION", kinds["freef"])
	}
	for _, d := range ec.GC.FindAllByQualifiedName("ol::Svc::m()") {
		if d.Element.Path == file {
			kinds["m"] = d.Element.Kind
		}
	}
	if kinds["m"] != model.Method {
		t.Errorf("ol::Svc::m() kind = %s, want METHOD", kinds["m"])
	}
}

// TestExtractorCppOutOfLineUsingDirective 类外定义在 using-directive 引入的
// 命名空间下，QN 应补全命名空间前缀，否则父级 QN 不存在（E11）。
func TestExtractorCppOutOfLineUsingDirective(t *testing.T) {
	paths := testsupport.ResolveTree(t, "linker/cpp/out_of_line_using")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	for _, qn := range []string{
		"olu::Buf::kSize",
		"olu::Buf::Inner",
		"olu::Buf::Inner::v",
		"olu::Buf::get()",
	} {
		if !testsupport.DefExists(ec.GC, qn) {
			t.Errorf("definition not found: %s", qn)
		}
	}
	// 裸首段的旧 QN 不应残留。
	for _, qn := range []string{"Buf::kSize", "Buf::Inner", "Buf::get()"} {
		if testsupport.DefExists(ec.GC, qn) {
			t.Errorf("stale unqualified definition remains: %s", qn)
		}
	}
}

// TestExtractorCppRecursionCall 递归调用（fact 调 fact）是真实控制流边，
// 不得被通用自引用守卫丢弃，必须产出自环 CALL。
func TestExtractorCppRecursionCall(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/c/func", "*.c")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "fact(int)" &&
			r.Target.QualifiedName == "fact(int)"
	})
}

// TestExtractorCppAnonymousInlineNoTypeArg 匿名内联类型（struct {..}/union {..}）
// 无 QN，不得产出把定义体原文当目标名的 TYPE_ARG；具名内联类型仍产 TYPE_ARG。
func TestExtractorCppAnonymousInlineNoTypeArg(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/c/struct", "*.c")
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for _, src := range []string{"s1", "s2", "MU1", "MU2", "Outer::payload"} {
		for _, r := range rels {
			if r.Type == model.TypeArg && r.Source.QualifiedName == src {
				t.Errorf("%s 不应为匿名内联类型产 TYPE_ARG，got target %q", src, r.Target.QualifiedName)
			}
		}
	}
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "Outer::inner" &&
			r.Target.QualifiedName == "Outer::Inner"
	})
}

// TestExtractorCppIncludeSameDir 相对 include 优先命中包含文件同目录的头文件：
// collector/cpp/base/base.cpp 的 "base.h" 应指向 collector/cpp/base/base.h，
// 而非跨目录的 collector/c/base/base.h。
func TestExtractorCppIncludeSameDir(t *testing.T) {
	paths := append(
		testsupport.ResolvePaths(t, "collector/c/base", "*.c", "*.h"),
		testsupport.ResolvePaths(t, "collector/cpp/base", "*.cpp", "*.h")...,
	)
	_, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Import && r.Source.QualifiedName == "collector/cpp/base/base.cpp" &&
			r.Target.QualifiedName == "collector/cpp/base/base.h"
	})
	for _, r := range rels {
		if r.Type == model.Import && r.Source.QualifiedName == "collector/cpp/base/base.cpp" &&
			r.Target.QualifiedName == "collector/c/base/base.h" {
			t.Errorf("base.cpp 的 base.h 误命中跨目录 collector/c/base/base.h")
		}
	}
}

// TestExtractorCppConversionOperator 转换运算符：转换目标类型建模为返回类型产 RETURN；
// 类外定义与类内声明共享带 cv 限定符的 QN，并由 ImplLink 配对。
func TestExtractorCppConversionOperator(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/conv_op", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 类外定义 operator Target() const → RETURN cv::Target（源码类型）
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Return &&
			r.Source.QualifiedName == "cv::Holder::operator Target() const" &&
			r.Target.QualifiedName == "cv::Target" && !r.Target.IsFormExternal
	})
	// 类内声明 operator bool() const → RETURN bool（外部基本类型）
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Return &&
			r.Source.QualifiedName == "cv::Holder::operator bool() const" &&
			r.Target.QualifiedName == "bool" && r.Target.IsFormExternal
	})
	// 声明/定义共享 QN，ImplLink 定义→声明
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink &&
			r.Source.QualifiedName == "cv::Holder::operator Target() const" &&
			r.Target.QualifiedName == "cv::Holder::operator Target() const"
	})
}

// TestExtractorCppNamespaceAliasType 命名空间别名前缀参与类型解析：
// alias_ns::inner::Deep → outer::middle::inner::Deep（TYPE_ARG 与成员 USE）。
func TestExtractorCppNamespaceAliasType(t *testing.T) {
	paths := testsupport.ResolveTree(t, "collector/cpp/namespace")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg &&
			r.Source.QualifiedName == "use_all()::e" &&
			r.Target.QualifiedName == "outer::middle::inner::Deep" && !r.Target.IsFormExternal
	})
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use &&
			r.Source.QualifiedName == "use_all()" &&
			r.Target.QualifiedName == "outer::middle::inner::Deep::d"
	})
}

// TestExtractorCppCondDupDefinition 条件编译两分支对同一方法各定义一次：
// 两个分支的顶层动作关系都要产出，但结构性关系（PARAMETER）只产一份。
func TestExtractorCppCondDupDefinition(t *testing.T) {
	paths := testsupport.ResolveTree(t, "extractor/cpp/cond_dup")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)
	const setupQN = "cd::Thing::setup(int)"

	// 两分支各自的 CALL 都要出现（helper_a / helper_b 为外部函数）。
	for _, name := range []string{"helper_a", "helper_b"} {
		testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.Call &&
				r.Source.QualifiedName == setupQN &&
				r.Target.QualifiedName == name && r.Target.IsFormExternal
		})
	}

	// 两分支各自对 value_ 的赋值都保留（位置不同）。
	assignLines := map[int]bool{}
	for _, r := range ec.Relations {
		if r.Type == model.Assign &&
			r.Source.QualifiedName == setupQN &&
			r.Target.QualifiedName == "cd::Thing::value_" && r.Location != nil {
			assignLines[r.Location.StartLine] = true
		}
	}
	if len(assignLines) != 2 {
		t.Errorf("ASSIGN(value_) distinct lines = %d (%v), want 2 (both branches)", len(assignLines), assignLines)
	}

	// 结构性 PARAMETER 不随重复定义条目翻倍：类内声明 + 一个定义各一份，
	// 若两个分支定义各产一份则会是 3。
	paramCount := 0
	for _, r := range ec.Relations {
		if r.Type == model.Parameter &&
			r.Source.QualifiedName == setupQN &&
			r.Target.QualifiedName == "int" {
			paramCount++
		}
	}
	if paramCount != 2 {
		t.Errorf("PARAMETER(setup -> int) count = %d, want 2 (decl + one definition, not per branch)", paramCount)
	}
}

// TestExtractorCppLocalVarCrossFile 验证局部变量查找不跨文件回退：
// 两个文件各自定义 main(int,char**)，a.cpp 在 main 作用域声明 datum、在 for 块内使用；
// 不得命中 b.cpp 中同 QN 的 main::block$1::datum。
func TestExtractorCppLocalVarCrossFile(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/local_var_cross_file", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	const aPath = "resolver/cpp/local_var_cross_file/a.cpp"
	rel := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use &&
			r.Source.Path == aPath &&
			r.Target.Name == "datum"
	})
	if rel.Target.Path != aPath {
		t.Fatalf("USE datum target path = %q, want %q", rel.Target.Path, aPath)
	}
	if rel.Target.QualifiedName != "main(int,char**)::datum" {
		t.Fatalf("USE datum target QN = %q, want main(int,char**)::datum", rel.Target.QualifiedName)
	}
}

// TestExtractorCppCastMacroSanitized 拼接宏包裹的 cast 类型：宏归一化后按原始
// 字节取节点文本会混入被置空的 `)`，畸形类型名不得臆造为外部类型 QN。
func TestExtractorCppCastMacroSanitized(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "extractor/cpp/cast_macro", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 普通 cast 仍正常解析。
	testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.Cast && r.Source.QualifiedName == "cast_known(void*)" &&
			r.Target.QualifiedName == "Real"
	})
	// 拼接宏包裹的未知类型：节点文本含被置空的 `)`，直接丢弃该 CAST。
	for _, r := range ec.Relations {
		if r.Type != model.Cast || r.Source.QualifiedName != "cast_paste_unknown(void*)" {
			continue
		}
		if strings.ContainsAny(r.Target.QualifiedName, "()*&") {
			t.Fatalf("malformed cast target QN leaked: %q", r.Target.QualifiedName)
		}
	}
}

// TestExtractorCppTypeArgNonTypeTarget TYPE_ARG 目标必须是类型实体：
// 非类型模板实参（枚举常量 USingletonType::LAZY）不得产 TYPE_ARG；
// 类型实参（外层 USingleton / 内层 GMessageManager / vector<Foo> 的 Foo）仍产。
func TestExtractorCppTypeArgNonTypeTarget(t *testing.T) {
	_, rels := testsupport.RunExtractionDir(t, "extractor/extractor_cpp_type_arg_non_type_target")

	for _, r := range rels {
		if r.Type == model.TypeArg && r.Target != nil &&
			r.Target.QualifiedName == "USingletonType::LAZY" {
			t.Fatalf("非类型实参 USingletonType::LAZY 不应产 TYPE_ARG")
		}
	}
	// 外层模板类型与嵌套模板类型实参仍产 TYPE_ARG。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "singleton_" &&
			r.Target.QualifiedName == "USingleton" && r.Target.Kind == model.Class
	})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "singleton_" &&
			r.Target.QualifiedName == "GMessageManager" && r.Target.Kind == model.Class
	})
	// std::vector<Foo> 中的 Foo 仍产 TYPE_ARG。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "foos_" &&
			r.Target.QualifiedName == "Foo" && r.Target.Kind == model.Class
	})
}

// TestExtractorCppChainedMacroUse 链式成员式宏调用 py::class_<T>(...).CUSTOM_MACRO(x)
// 应产 USE（Target Kind=MACRO），而不是 Target 为外部 FUNCTION 的 CALL；
// 普通成员调用 obj.method() 仍产 CALL。
func TestExtractorCppChainedMacroUse(t *testing.T) {
	_, rels := testsupport.RunExtractionDir(t, "extractor/extractor_cpp_chained_macro_use")

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "reg_chain()" &&
			r.Target.QualifiedName == "CUSTOM_MACRO" && r.Target.Kind == model.Macro
	})
	// 不得退化为指向外部 FUNCTION 的 CALL。
	for _, r := range rels {
		if r.Type == model.Call && r.Source != nil && r.Source.QualifiedName == "reg_chain()" &&
			r.Target != nil && r.Target.Name == "CUSTOM_MACRO" {
			t.Fatalf("链式宏调用不应产 CALL，得到 target=%q", r.Target.QualifiedName)
		}
	}
	// 普通成员函数调用仍产 CALL。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source.QualifiedName == "reg_normal(Svc&)" &&
			r.Target.QualifiedName == "Svc::method()"
	})
}

// TestExtractorCppNonTypeTemplateArgNoTypeArg 回归：模板非类型实参（constexpr
// 变量如 `IntParam<co::cache_line_size>`）是项目内非类型符号，不产 TYPE_ARG；
// 真正的类型实参（`TypeParam<RealType>`）仍产 TYPE_ARG，保证用例非空跑。
func TestExtractorCppNonTypeTemplateArgNoTypeArg(t *testing.T) {
	_, rels := testsupport.RunExtractionDir(t, "extractor/extractor_cpp_non_type_template_arg_no_type_arg")

	// 非类型实参：不得产指向 cache_line_size 的类型依赖。
	for _, r := range rels {
		if r.Type == model.TypeArg && r.Target != nil &&
			strings.Contains(r.Target.QualifiedName, "cache_line_size") {
			t.Errorf("non-type template arg produced TYPE_ARG -> %s", r.Target.QualifiedName)
		}
	}
	// 类型实参仍正常产 TYPE_ARG（防止用例空跑）。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "use_type()::w" &&
			r.Target.QualifiedName == "RealType"
	})
}

// TestExtractorCppParenthesizedMacroCallUse 回归：`(RETURN_TYPE)(x)` 括号包裹的
// 宏调用被识别为宏使用（USE→MACRO），不退化为指向外部 FUNCTION 的 CALL。
func TestExtractorCppParenthesizedMacroCallUse(t *testing.T) {
	_, rels := testsupport.RunExtractionDir(t, "extractor/extractor_cpp_parenthesized_macro_call_use")

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "caller(int)" &&
			r.Target.QualifiedName == "RETURN_TYPE" && r.Target.Kind == model.Macro
	})
	// 不得退化为指向外部 FUNCTION 的 CALL。
	for _, r := range rels {
		if r.Type == model.Call && r.Source != nil && r.Source.QualifiedName == "caller(int)" &&
			r.Target != nil && r.Target.Name == "RETURN_TYPE" {
			t.Fatalf("括号包裹的宏调用不应产 CALL，得到 target=%q", r.Target.QualifiedName)
		}
	}
}

// TestExtractorCppNestedTemplateArgDedup 回归：嵌套模板实参按 (目标 QN + 原文)
// 去重。`Pair<Box<X>, Box<X>>` 两个实参相同，内层 X 不应重复产出内容相同的 TYPE_ARG。
func TestExtractorCppNestedTemplateArgDedup(t *testing.T) {
	_, rels := testsupport.RunExtractionDir(t, "extractor/extractor_cpp_nested_template_arg_dedup")

	count := 0
	for _, r := range rels {
		if r.Type == model.TypeArg && r.Target != nil && r.Target.QualifiedName == "X" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("TYPE_ARG -> X count = %d, want 1 (nested identical args must be deduped)", count)
	}
	// 防止用例空跑：外层 Box 仍应有 TYPE_ARG。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Target != nil && r.Target.QualifiedName == "Box"
	})
}

// TestExtractorCppNonTypeVariableTemplateArg 回归：模板实参以变量模板形式出现
// （`Flag<eastl::is_nothrow_constructible_v<Foo>>`）时，用 BaseTypeName 剥去模板
// 实参后能命中非类型符号，不产 TYPE_ARG。
func TestExtractorCppNonTypeVariableTemplateArg(t *testing.T) {
	_, rels := testsupport.RunExtractionDir(t, "extractor/extractor_cpp_non_type_variable_template_arg")

	for _, r := range rels {
		if r.Type == model.TypeArg && r.Target != nil &&
			strings.Contains(r.Target.QualifiedName, "is_nothrow_constructible_v") {
			t.Errorf("non-type variable template arg produced TYPE_ARG -> %s", r.Target.QualifiedName)
		}
	}
	// 防止用例空跑：外层 Flag 仍应有 TYPE_ARG。
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Target != nil && r.Target.QualifiedName == "Flag"
	})
}

// TestExtractorCppVexingInitMacroUse 回归：vexing init 的实参命中函数式宏
// （`T temp(EASTL_MOVE(a))`）时产 USE→MACRO，不退化为指向外部 FUNCTION 的 CALL。
func TestExtractorCppVexingInitMacroUse(t *testing.T) {
	_, rels := testsupport.RunExtractionDir(t, "extractor/extractor_cpp_vexing_init_macro_use")

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Use && r.Source.QualifiedName == "f(void*)" &&
			r.Target.QualifiedName == "EASTL_MOVE" && r.Target.Kind == model.Macro
	})
	for _, r := range rels {
		if r.Type == model.Call && r.Source != nil && r.Source.QualifiedName == "f(void*)" &&
			r.Target != nil && r.Target.Name == "EASTL_MOVE" {
			t.Fatalf("vexing init macro arg should not produce CALL, got target=%q", r.Target.QualifiedName)
		}
	}
}
