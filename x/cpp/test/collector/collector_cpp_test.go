package collector_test

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// =============================================================================
// 本文件覆盖 C++ 语言 Collector 的全量元素提取。
// 每组场景对应 testdata/collector/cpp/<group>/ 下的独立样例。
// 断言目标是「正确行为」而非当前实现现状。
// =============================================================================

// =============================================================================
// 1. 基准元素：16 种 ElementKind 冒烟
// =============================================================================

func TestCollectorCppBase(t *testing.T) {
	gc := testsupport.CollectCpp(t, "base")

	// --- File ---
	testsupport.AssertDef(t, gc, "collector/cpp/base/base.h", model.File)
	testsupport.AssertDef(t, gc, "collector/cpp/base/base.cpp", model.File)
	testsupport.AssertDef(t, gc, "collector/cpp/base/cpp_base_dep.h", model.File)

	// --- Namespace ---
	testsupport.AssertDef(t, gc, "base_ns", model.Namespace)

	// --- Struct / Class ---
	testsupport.AssertDef(t, gc, "base_ns::BaseStruct", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "base_ns::BaseStruct", []string{"field"})
	testsupport.AssertDef(t, gc, "base_ns::BaseStruct::field", model.Field)
	testsupport.AssertMores(t, gc, "base_ns::BaseStruct::field", constants.FieldRawType, "int")
	testsupport.AssertDef(t, gc, "base_ns::BaseClass", model.Class)
	testsupport.AssertFieldsOf(t, gc, "base_ns::BaseClass", []string{"member"})

	// --- Enum / EnumConstant ---
	testsupport.AssertDef(t, gc, "base_ns::BaseEnum", model.Enum)
	testsupport.AssertDef(t, gc, "base_ns::BaseEnum::BE_A", model.EnumConstant)
	testsupport.AssertDef(t, gc, "base_ns::BaseEnum::BE_B", model.EnumConstant)
	testsupport.AssertDef(t, gc, "base_ns::ScopedEnum", model.Enum)
	testsupport.AssertMores(t, gc, "base_ns::ScopedEnum", constants.EnumIsScoped, true)
	testsupport.AssertDef(t, gc, "base_ns::ScopedEnum::SE_A", model.EnumConstant)
	testsupport.AssertDef(t, gc, "base_ns::ScopedEnum::SE_B", model.EnumConstant)

	// --- Function / FunctionDecl ---
	testsupport.AssertDef(t, gc, "base_ns::base_func(int)", model.Function)
	testsupport.AssertDef(t, gc, "base_ns::base_lambda_user()", model.Function)
	testsupport.AssertElemInFile(t, gc, "collector/cpp/base/base.h", "base_ns::base_func(int)", model.FunctionDecl)

	// --- Method / MethodDecl ---
	testsupport.AssertDef(t, gc, "base_ns::BaseClass::method()", model.Method)
	testsupport.AssertDef(t, gc, "base_ns::BaseClass::BaseClass()", model.Method)
	testsupport.AssertElemInFile(t, gc, "collector/cpp/base/base.h", "base_ns::BaseClass::method()", model.MethodDecl)
	testsupport.AssertElemInFile(t, gc, "collector/cpp/base/base.h", "base_ns::BaseClass::BaseClass()", model.MethodDecl)

	// --- Field ---
	testsupport.AssertDef(t, gc, "base_ns::BaseClass::member", model.Field)
	testsupport.AssertMores(t, gc, "base_ns::BaseClass::member", constants.FieldRawType, "int")

	// --- Type（typedef / using）---
	testsupport.AssertDef(t, gc, "base_ns::base_ulong_t", model.Type)
	testsupport.AssertMores(t, gc, "base_ns::base_ulong_t", constants.TypeUnderlying, "unsigned long")
	testsupport.AssertDef(t, gc, "base_ns::BaseAlias", model.Type)
	testsupport.AssertMores(t, gc, "base_ns::BaseAlias", constants.TypeUnderlying, "int")

	// --- Variable ---
	testsupport.AssertDef(t, gc, "base_ns::base_global", model.Variable)
	testsupport.AssertMores(t, gc, "base_ns::base_global", constants.VariableIsGlobal, true)
	testsupport.AssertDef(t, gc, "base_ns::base_func(int)::a", model.Variable)
	testsupport.AssertDef(t, gc, "base_ns::base_func(int)::sum", model.Variable)
	testsupport.AssertNoMores(t, gc, "base_ns::base_func(int)::sum", constants.VariableIsGlobal)

	// --- Macro ---
	testsupport.AssertDef(t, gc, "BASE_MACRO", model.Macro)
	testsupport.AssertMores(t, gc, "BASE_MACRO", constants.MacroBody, "42")
	testsupport.AssertMores(t, gc, "BASE_MACRO", constants.MacroIsFunctionLike, false)
	testsupport.AssertDef(t, gc, "BASE_FUNC_MACRO", model.Macro)
	testsupport.AssertMores(t, gc, "BASE_FUNC_MACRO", constants.MacroIsFunctionLike, true)
	testsupport.AssertDef(t, gc, "CPP_BASE_H", model.Macro)

	// --- Lambda ---
	testsupport.AssertDef(t, gc, "base_ns::base_lambda_user()::lambda$1", model.Lambda)
	testsupport.AssertDef(t, gc, "base_ns::base_lambda_user()::lambda$1::x", model.Variable)
	testsupport.AssertDef(t, gc, "base_ns::base_lambda_user()::lam", model.Variable)
	testsupport.AssertMores(t, gc, "base_ns::base_lambda_user()::lam", constants.VariableLambdaQN,
		"base_ns::base_lambda_user()::lambda$1")

	// --- ScopeBlock ---
	testsupport.AssertDef(t, gc, "base_ns::BaseClass::method()::block$1", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "base_ns::BaseClass::method()::block$1::in_block", model.Variable)

	// --- 依赖头 cpp_base_dep.h ---
	testsupport.AssertDef(t, gc, "DepType", model.Struct)
	testsupport.AssertDef(t, gc, "DepType::v", model.Field)
	testsupport.AssertMores(t, gc, "DepType::v", constants.FieldRawType, "int")
	testsupport.AssertDef(t, gc, "CPP_BASE_DEP_H", model.Macro)
}

// =============================================================================
// 2. 命名空间族
// =============================================================================

func TestCollectorCppNamespace(t *testing.T) {
	gc := testsupport.CollectCpp(t, "namespace")

	// 传统嵌套 namespace：逐级拆分
	testsupport.AssertDef(t, gc, "outer", model.Namespace)
	testsupport.AssertDef(t, gc, "outer::middle", model.Namespace)
	testsupport.AssertDef(t, gc, "outer::middle::inner", model.Namespace)
	testsupport.AssertDef(t, gc, "outer::middle::inner::Deep", model.Struct)

	// C++17 嵌套写法 namespace modern::sub
	testsupport.AssertDef(t, gc, "modern::sub", model.Namespace)
	testsupport.AssertDef(t, gc, "modern::sub::Modern", model.Struct)

	// inline namespace
	testsupport.AssertDef(t, gc, "inl", model.Namespace)
	testsupport.AssertDef(t, gc, "inl::v1", model.Namespace)
	testsupport.AssertDef(t, gc, "inl::v1::inline_var", model.Variable)

	// 匿名 namespace 记名 $anon
	testsupport.AssertDef(t, gc, "$anon", model.Namespace)
	testsupport.AssertDef(t, gc, "$anon::anon_var", model.Variable)
	testsupport.AssertDef(t, gc, "$anon::AnonStruct", model.Struct)

	// 重开 namespace：同名即同一实体，不产生 $N，子元素前缀保持 reopen_ns
	testsupport.AssertDef(t, gc, "reopen_ns", model.Namespace)
	testsupport.AssertDef(t, gc, "reopen_ns::R1", model.Struct)
	testsupport.AssertDef(t, gc, "reopen_ns::R2", model.Struct)
	testsupport.AssertNoDef(t, gc, "reopen_ns$2")

	// namespace alias / using 不产元素
	testsupport.AssertNoDef(t, gc, "alias_ns")
	testsupport.AssertNoDef(t, gc, "using")

	// namespace alias 目标（含嵌套限定名）登记到 FileContext
	fcAlias, ok := gc.FileContext("collector/cpp/namespace/ns.cpp")
	if !ok {
		t.Fatal("file context not found")
	}
	if ua, ok := fcAlias.(cppctx.UsingAware); ok {
		if target, found := ua.NamespaceAlias("alias_ns"); !found || target != "outer::middle" {
			t.Errorf("NamespaceAlias(alias_ns) = %q, %v; want outer::middle, true", target, found)
		}
	} else {
		t.Fatal("file context should implement UsingAware")
	}

	// 命名空间列表（NamespaceAware）
	fc, ok := gc.FileContext("collector/cpp/namespace/ns.cpp")
	if !ok {
		t.Fatal("file context not found")
	}
	nfc, ok := fc.(interface{ Namespaces() []string })
	if !ok {
		t.Fatal("file context should implement Namespaces()")
	}
	got := map[string]bool{}
	for _, ns := range nfc.Namespaces() {
		got[ns] = true
	}
	for _, want := range []string{"outer", "outer::middle", "outer::middle::inner", "modern::sub", "inl", "inl::v1", "$anon"} {
		if !got[want] {
			t.Errorf("Namespaces() missing %q, got %v", want, nfc.Namespaces())
		}
	}
}

// =============================================================================
// 3. 声明 / 定义分离
// =============================================================================

func TestCollectorCppDeclDef(t *testing.T) {
	gc := testsupport.CollectCpp(t, "decl_def")

	// 同文件先声明后定义：共享 QN，不产生 $2
	testsupport.AssertDef(t, gc, "local_proto(int)", model.Function)
	testsupport.AssertElemInFile(t, gc, "collector/cpp/decl_def/decl_def.cpp", "local_proto(int)", model.FunctionDecl)
	testsupport.AssertDef(t, gc, "local_proto(int)::a", model.Variable)
	testsupport.AssertNoDef(t, gc, "local_proto(int)$2")

	// 头文件原型 + 源文件定义
	testsupport.AssertDef(t, gc, "header_func(int)", model.Function)
	testsupport.AssertElemInFile(t, gc, "collector/cpp/decl_def/decl_def.h", "header_func(int)", model.FunctionDecl)
	testsupport.AssertDef(t, gc, "header_func(int)::a", model.Variable)
	testsupport.AssertNoDef(t, gc, "header_func(int)$2")

	// 前向声明 + 定义：定义覆盖，不产生 $2
	testsupport.AssertDef(t, gc, "FwdStruct", model.Struct)
	testsupport.AssertNoDef(t, gc, "FwdStruct$2")
	testsupport.AssertFieldsOf(t, gc, "FwdStruct", []string{"fv"})
	testsupport.AssertNoMores(t, gc, "FwdStruct", constants.StructIsDeclaration)

	testsupport.AssertDef(t, gc, "FwdClass", model.Class)
	testsupport.AssertNoDef(t, gc, "FwdClass$2")
	testsupport.AssertFieldsOf(t, gc, "FwdClass", []string{"cv"})
	testsupport.AssertNoMores(t, gc, "FwdClass", constants.ClassIsDeclaration)

	testsupport.AssertDef(t, gc, "FwdEnum", model.Enum)
	testsupport.AssertNoDef(t, gc, "FwdEnum$2")
	testsupport.AssertDef(t, gc, "FwdEnum::FE_A", model.EnumConstant)
	testsupport.AssertDef(t, gc, "FwdEnum::FE_B", model.EnumConstant)
	// 头文件中的前向声明带 enum 专属声明键。
	testsupport.AssertMoresInFile(t, gc, "collector/cpp/decl_def/decl_def.h", "FwdEnum", model.Enum,
		constants.EnumIsDeclaration, true)

	// 类内声明 + 类外定义
	testsupport.AssertDef(t, gc, "DeclaredClass", model.Class)
	testsupport.AssertDef(t, gc, "DeclaredClass::declared_field", model.Field)
	testsupport.AssertDef(t, gc, "DeclaredClass::declared_method()", model.Method)
	testsupport.AssertElemInFile(t, gc, "collector/cpp/decl_def/decl_def.h", "DeclaredClass::declared_method()", model.MethodDecl)

	// extern 声明 + 定义：定义优先，不再保留 is_extern
	testsupport.AssertDef(t, gc, "extern_var", model.Variable)
	testsupport.AssertMores(t, gc, "extern_var", constants.VariableIsGlobal, true)
	testsupport.AssertNoMores(t, gc, "extern_var", constants.VariableIsExtern)
	// 头文件中的 extern 声明标记为声明（供 ImplLink 配对）。
	testsupport.AssertMoresInFile(t, gc, "collector/cpp/decl_def/decl_def.h", "extern_var", model.Variable,
		constants.IsDeclaration, true)

	// 只声明不定义
	testsupport.AssertDef(t, gc, "never_defined(int)", model.FunctionDecl)
	testsupport.AssertNoKind(t, gc, "never_defined(int)", model.Function)
	// 纯声明不下钻形参：不为原型形参产 Variable
	testsupport.AssertNoDef(t, gc, "never_defined(int)::a")

	// 头文件内完整定义的结构体
	testsupport.AssertDef(t, gc, "DefinedInHeader", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "DefinedInHeader", []string{"hv"})

	// 头文件 include guard 宏
	testsupport.AssertDef(t, gc, "CPP_DECL_DEF_H", model.Macro)
}

// =============================================================================
// 4. 类族：访问级别 / 嵌套类型 / friend / static / const / mutable / final
// =============================================================================

func TestCollectorCppClass(t *testing.T) {
	gc := testsupport.CollectCpp(t, "class")

	// 抽象类与纯虚
	testsupport.AssertDef(t, gc, "Abstract", model.Class)
	testsupport.AssertDef(t, gc, "Abstract::pure()", model.MethodDecl)
	testsupport.AssertMores(t, gc, "Abstract::pure()", constants.FunctionIsPureVirtual, true)
	testsupport.AssertMores(t, gc, "Abstract::pure()", constants.FunctionIsVirtual, true)
	testsupport.AssertDef(t, gc, "Abstract::~Abstract()", model.Method)
	testsupport.AssertMores(t, gc, "Abstract::~Abstract()", constants.FunctionIsDestructor, true)
	testsupport.AssertMores(t, gc, "Abstract::~Abstract()", constants.FunctionIsVirtual, true)

	// final 类
	testsupport.AssertDef(t, gc, "FinalClass", model.Class)
	testsupport.AssertFieldsOf(t, gc, "FinalClass", []string{"fv"})

	// friend 类：普通类 + 字段
	testsupport.AssertDef(t, gc, "FriendClass", model.Class)
	testsupport.AssertDef(t, gc, "FriendClass::fc", model.Field)

	// 外层类本身
	testsupport.AssertDef(t, gc, "Outer", model.Class)

	// 嵌套类型：QN 带父级前缀
	testsupport.AssertDef(t, gc, "Outer::NestedStruct", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "Outer::NestedStruct", []string{"ns"})
	testsupport.AssertDef(t, gc, "Outer::NestedClass", model.Class)
	testsupport.AssertFieldsOf(t, gc, "Outer::NestedClass", []string{"nc"})
	testsupport.AssertDef(t, gc, "Outer::NestedEnum", model.Enum)
	testsupport.AssertDef(t, gc, "Outer::NestedEnum::NE_A", model.EnumConstant)
	testsupport.AssertDef(t, gc, "Outer::NestedScoped", model.Enum)
	testsupport.AssertMores(t, gc, "Outer::NestedScoped", constants.EnumIsScoped, true)
	testsupport.AssertDef(t, gc, "Outer::NestedScoped::NS_A", model.EnumConstant)
	testsupport.AssertDef(t, gc, "Outer::nested_alias_t", model.Type)
	testsupport.AssertMores(t, gc, "Outer::nested_alias_t", constants.TypeUnderlying, "int")
	testsupport.AssertDef(t, gc, "Outer::Inner", model.Class)
	testsupport.AssertFieldsOf(t, gc, "Outer::Inner", []string{"deep"})

	// 字段初始化器为限定名时不得产出幻影字段
	testsupport.AssertFieldsOf(t, gc, "QualInit", []string{"a"})
	testsupport.AssertNoKind(t, gc, "QualInit::qi::V", model.Field)

	// 类内前向声明（无类外定义）：保留为 Class 声明元素
	testsupport.AssertDef(t, gc, "FwdOnly::Opaque", model.Class)
	testsupport.AssertMores(t, gc, "FwdOnly::Opaque", constants.ClassIsDeclaration, true)

	// 模板前向声明（无类外定义）：保留为 Class 声明元素
	testsupport.AssertDef(t, gc, "TplFwd", model.Class)
	testsupport.AssertMores(t, gc, "TplFwd", constants.ClassIsDeclaration, true)

	// 类外定义的嵌套类：QN 带完整限定，Name 只取末段
	testsupport.AssertDef(t, gc, "Outer2::Deferred", model.Class)
	testsupport.AssertFieldsOf(t, gc, "Outer2::Deferred", []string{"dv"})
	if el := testsupport.AssertElemInFile(t, gc, "collector/cpp/class/cls.cpp", "Outer2::Deferred", model.Class); el != nil && el.Name != "Deferred" {
		t.Errorf("Outer2::Deferred Name = %q, want Deferred", el.Name)
	}

	// 类外定义的模板嵌套类：外层模板实参剥离后仍保留 ::Inner 后缀，
	// 成员挂在内层类而非外层模板类。
	testsupport.AssertDef(t, gc, "OuterTpl::Inner", model.Class)
	testsupport.AssertFieldsOf(t, gc, "OuterTpl::Inner", []string{"iv"})
	if el := testsupport.AssertElemInFile(t, gc, "collector/cpp/class/cls.cpp", "OuterTpl::Inner", model.Class); el != nil && el.Name != "Inner" {
		t.Errorf("OuterTpl::Inner Name = %q, want Inner", el.Name)
	}

	// 访问级别
	testsupport.AssertDef(t, gc, "Outer::pub_method()", model.MethodDecl)
	testsupport.AssertMores(t, gc, "Outer::pub_method()", constants.Visibility, "public")
	testsupport.AssertMores(t, gc, "Outer::prot_field", constants.Visibility, "protected")
	testsupport.AssertDef(t, gc, "Outer::prot_method()", model.MethodDecl)
	testsupport.AssertMores(t, gc, "Outer::prot_method()", constants.Visibility, "protected")
	testsupport.AssertMores(t, gc, "Outer::priv_field", constants.Visibility, "private")
	testsupport.AssertDef(t, gc, "Outer::priv_method()", model.MethodDecl)
	testsupport.AssertMores(t, gc, "Outer::priv_method()", constants.Visibility, "private")

	// static / const / mutable 成员
	testsupport.AssertDef(t, gc, "Outer::static_field", model.Field)
	testsupport.AssertMores(t, gc, "Outer::static_field", constants.FieldIsStatic, true)
	testsupport.AssertMores(t, gc, "Outer::static_ptr", constants.FieldIsStatic, true)
	testsupport.AssertMores(t, gc, "Outer::static_const_field", constants.FieldIsStatic, true)
	testsupport.AssertMores(t, gc, "Outer::static_const_field", constants.FieldIsConst, true)
	testsupport.AssertMores(t, gc, "Outer::const_field", constants.FieldIsConst, true)
	testsupport.AssertFieldsOf(t, gc, "Outer", []string{
		"static_field", "static_ptr", "static_const_field", "const_field", "mutable_field", "prot_field", "priv_field",
	})
	// 类外定义 `int Outer::static_field = 0;` / `int* Outer::static_ptr = 0;`
	// 的完整声明类型不应混入限定作用域 `Outer::`。
	assertQualifiedVarDeclType(t, gc, "Outer::static_field", "int")
	assertQualifiedVarDeclType(t, gc, "Outer::static_ptr", "int*")

	// friend 声明不是成员：不产 Outer::friend_func
	testsupport.AssertNoDef(t, gc, "Outer::friend_func(Outer&)")
	testsupport.AssertDef(t, gc, "friend_func(Outer&)", model.Function)
	testsupport.AssertDef(t, gc, "friend_func(Outer&)::o", model.Variable)
	// 友元函数声明注册为命名空间级 FunctionDecl（与定义成对）
	if el := testsupport.AssertElemInFile(t, gc, "collector/cpp/class/cls.cpp", "friend_func(Outer&)", model.FunctionDecl); el == nil {
		t.Errorf("friend function declaration should be collected as FunctionDecl")
	}
	// 友元目标记录在类元素 Mores 上
	testsupport.AssertMores(t, gc, "Outer", constants.ClassFriendTypes, []string{"FriendClass"})
	testsupport.AssertMores(t, gc, "Outer", constants.ClassFriendFunctions, []string{"friend_func(Outer&)"})
}

// =============================================================================
// 5. 构造 / 析构
// =============================================================================

func TestCollectorCppCtorDtor(t *testing.T) {
	gc := testsupport.CollectCpp(t, "ctor_dtor")

	// 构造器族：默认 / 带参 / explicit / 拷贝 / 移动 / 双参
	for _, qn := range []string{
		"Widget::Widget()",
		"Widget::Widget(int)",
		"Widget::Widget(const char*)",
		"Widget::Widget(const Widget&)",
		"Widget::Widget(Widget&&)",
		"Widget::Widget(int,int)",
	} {
		testsupport.AssertElemInFile(t, gc, "collector/cpp/ctor_dtor/ctor.cpp", qn, model.MethodDecl)
		testsupport.AssertMores(t, gc, qn, constants.FunctionIsConstructor, true)
	}

	// 析构器
	testsupport.AssertElemInFile(t, gc, "collector/cpp/ctor_dtor/ctor.cpp", "Widget::~Widget()", model.MethodDecl)
	testsupport.AssertMores(t, gc, "Widget::~Widget()", constants.FunctionIsDestructor, true)

	// 赋值运算符（引用返回，需正确剥 reference_declarator）
	testsupport.AssertElemInFile(t, gc, "collector/cpp/ctor_dtor/ctor.cpp", "Widget::operator=(const Widget&)", model.MethodDecl)
	testsupport.AssertElemInFile(t, gc, "collector/cpp/ctor_dtor/ctor.cpp", "Widget::operator=(Widget&&)", model.MethodDecl)
	testsupport.AssertMores(t, gc, "Widget::operator=(const Widget&)", constants.FunctionIsOperator, true)

	// = default：仍是定义语义（Kind=METHOD），额外记 is_declaration
	for _, qn := range []string{
		"Defaulted::Defaulted()",
		"Defaulted::~Defaulted()",
		"Defaulted::Defaulted(const Defaulted&)",
		"Defaulted::operator=(const Defaulted&)",
	} {
		testsupport.AssertDef(t, gc, qn, model.Method)
		testsupport.AssertMores(t, gc, qn, constants.IsDeclaration, true)
	}

	// = delete：同样产元素
	testsupport.AssertDef(t, gc, "Deleted::Deleted()", model.Method)
	testsupport.AssertDef(t, gc, "Deleted::Deleted(const Deleted&)", model.Method)
	testsupport.AssertDef(t, gc, "Deleted::operator=(const Deleted&)", model.Method)

	// 委托构造：两个构造器各自独立
	testsupport.AssertDef(t, gc, "Delegating::Delegating()", model.Method)
	testsupport.AssertDef(t, gc, "Delegating::Delegating(int)", model.Method)

	// 类内定义的构造/析构
	testsupport.AssertDef(t, gc, "Inline::Inline()", model.Method)
	testsupport.AssertDef(t, gc, "Inline::~Inline()", model.Method)

	// 类外定义：定义优先命中 METHOD
	if elem := testsupport.FindDef(t, gc, "Widget::Widget()"); elem.Kind != model.Method {
		t.Errorf("Widget::Widget() should resolve to definition METHOD, got %s", elem.Kind)
	}

	// 类外析构定义带模板实参 `Boxed<T>::~Boxed<T>()`：需归一化为可解析形态，
	// 否则整个定义丢失（tree-sitter 把 `~Boxed<T>` 判为 ERROR）。
	testsupport.AssertDef(t, gc, "Boxed::Boxed()", model.Method)
	testsupport.AssertDef(t, gc, "Boxed::~Boxed()", model.Method)
	testsupport.AssertMores(t, gc, "Boxed::~Boxed()", constants.FunctionIsDestructor, true)

	// 成员初始化列表的形参仍是变量元素
	testsupport.AssertDef(t, gc, "Widget::Widget(int)::v", model.Variable)

	// explicit / noexcept 修饰符
	testsupport.AssertMores(t, gc, "Widget::Widget(const char*)", constants.FunctionIsExplicit, true)
	testsupport.AssertNoMores(t, gc, "Widget::Widget(int)", constants.FunctionIsExplicit)
	testsupport.AssertMores(t, gc, "Widget::Widget(Widget&&)", constants.FunctionIsNoexcept, true)
	testsupport.AssertMores(t, gc, "Widget::operator=(Widget&&)", constants.FunctionIsNoexcept, true)
	testsupport.AssertNoMores(t, gc, "Widget::Widget(const Widget&)", constants.FunctionIsNoexcept)

	// = default / = delete 可区分
	testsupport.AssertMores(t, gc, "Defaulted::Defaulted()", constants.FunctionIsDefaulted, true)
	testsupport.AssertNoMores(t, gc, "Defaulted::Defaulted()", constants.FunctionIsDeleted)
	testsupport.AssertMores(t, gc, "Deleted::Deleted()", constants.FunctionIsDeleted, true)
	testsupport.AssertNoMores(t, gc, "Deleted::Deleted()", constants.FunctionIsDefaulted)
}

// =============================================================================
// 6. 运算符重载
// =============================================================================

func TestCollectorCppOperator(t *testing.T) {
	gc := testsupport.CollectCpp(t, "operator")

	// 算术运算符（cv/ref 限定符是签名的一部分，const 成员带 " const"）
	for _, qn := range []string{
		"Num::operator+(const Num&) const", "Num::operator-(const Num&) const",
		"Num::operator*(int) const", "Num::operator+=(const Num&)",
	} {
		testsupport.AssertDef(t, gc, qn, model.MethodDecl)
		testsupport.AssertMores(t, gc, qn, constants.FunctionIsOperator, true)
	}

	// 比较运算符
	for _, qn := range []string{
		"Num::operator==(const Num&) const", "Num::operator!=(const Num&) const",
		"Num::operator<(const Num&) const", "Num::operator<=(const Num&) const",
	} {
		testsupport.AssertDef(t, gc, qn, model.MethodDecl)
		testsupport.AssertMores(t, gc, qn, constants.FunctionIsOperator, true)
	}

	// 赋值运算符（引用返回）
	testsupport.AssertDef(t, gc, "Num::operator=(const Num&)", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator=(Num&&)", model.MethodDecl)
	testsupport.AssertMores(t, gc, "Num::operator=(Num&&)", constants.FunctionIsNoexcept, true)

	// 下标 / 调用运算符（可重载）
	// 仅靠 const 区分的两个 operator[] 是不同重载，QN 带限定符后不再被合并。
	testsupport.AssertDef(t, gc, "Num::operator[](int)", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator[](int) const", model.MethodDecl)
	// 返回类型上的 const（`const int&`）不属于函数修饰符，只有尾置 const 计入。
	if elem := testsupport.FindDef(t, gc, "Num::operator[](int) const"); elem != nil {
		if elem.Extra == nil || len(elem.Extra.Modifiers) != 1 || elem.Extra.Modifiers[0] != "const" {
			var got []string
			if elem.Extra != nil {
				got = elem.Extra.Modifiers
			}
			t.Errorf("operator[](int) const modifiers = %v, want [const]", got)
		}
	}
	testsupport.AssertDef(t, gc, "Num::operator()()", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator()(int,int)", model.MethodDecl)

	// 自增自减（前置/后置靠参数区分）
	testsupport.AssertDef(t, gc, "Num::operator++()", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator++(int)", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator--()", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator--(int)", model.MethodDecl)

	// 转换运算符：转换目标类型建模为返回类型
	testsupport.AssertDef(t, gc, "Num::operator bool() const", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator int() const", model.MethodDecl)
	testsupport.AssertMores(t, gc, "Num::operator bool() const", constants.FunctionIsOperator, true)
	testsupport.AssertMores(t, gc, "Num::operator bool() const", constants.FunctionIsExplicit, true)
	testsupport.AssertMores(t, gc, "Num::operator bool() const", constants.FunctionReturnType, "bool")
	testsupport.AssertMores(t, gc, "Num::operator int() const", constants.FunctionReturnType, "int")

	// 内存分配运算符
	testsupport.AssertDef(t, gc, "Num::operator new(unsigned long)", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator delete(void*)", model.MethodDecl)

	// 逻辑 / 位运算
	testsupport.AssertDef(t, gc, "Num::operator!() const", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator&(const Num&) const", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator|(const Num&) const", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Num::operator~() const", model.MethodDecl)

	// 非成员运算符
	testsupport.AssertDef(t, gc, "operator+(int,const Num&)", model.FunctionDecl)
	testsupport.AssertDef(t, gc, "operator>(const Num&,const Num&)", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "operator+(int,const Num&)", constants.FunctionIsOperator, true)
}

// TestCollectorCppOperatorSpace 运算符与符号之间的空白不影响 QN 身份：
// `operator ()` / `operator =` / `operator ==` 归一化为紧凑写法；
// 字面运算符 `operator new` 保留分隔空格。
func TestCollectorCppOperatorSpace(t *testing.T) {
	gc := testsupport.CollectCpp(t, "operator_space")

	for _, qn := range []string{
		"opspace::S::operator=(const S&)",
		"opspace::S::operator==(const S&) const",
		"opspace::S::operator()(int) const",
		"opspace::S::operator new(unsigned long)",
		"opspace::S::operator delete(void*)",
	} {
		testsupport.AssertDef(t, gc, qn, model.Method)
	}
}

// TestCollectorCppOperatorOutOfLine 类外定义的运算符：QN 由 scope + name
// 结构化拼接，字面运算符名（operator new/delete）保留分隔空格。
func TestCollectorCppOperatorOutOfLine(t *testing.T) {
	gc := testsupport.CollectCpp(t, "operator_outofline")

	for _, qn := range []string{
		"outof::Holder::operator new(unsigned long)",
		"outof::Holder::operator delete(void*)",
		"outof::Holder::operator=(const Holder&)",
	} {
		testsupport.AssertDef(t, gc, qn, model.Method)
		testsupport.AssertMores(t, gc, qn, constants.FunctionIsOperator, true)
	}
}

// =============================================================================
// 7. 模板
// =============================================================================

func TestCollectorCppTemplate(t *testing.T) {
	gc := testsupport.CollectCpp(t, "template")

	// 类模板：模板参数原文记录
	testsupport.AssertDef(t, gc, "Box", model.Struct)
	testsupport.AssertMores(t, gc, "Box", constants.TemplateParams, "<typename T>")
	testsupport.AssertFieldsOf(t, gc, "Box", []string{"value", "int_value", "ptr_value"})
	// 类内声明 + 类外定义：定义优先命中 METHOD，声明在文件上下文中
	testsupport.AssertElemInFile(t, gc, "collector/cpp/template/tpl.cpp", "Box::put(T)", model.MethodDecl)

	// 函数模板
	testsupport.AssertDef(t, gc, "identity(T)", model.Function)
	testsupport.AssertMores(t, gc, "identity(T)", constants.TemplateParams, "<typename T>")
	testsupport.AssertMores(t, gc, "identity(T)", constants.FunctionParameters, []string{"T v"})

	// 多参数 + 默认模板参数
	testsupport.AssertDef(t, gc, "Map", model.Struct)
	testsupport.AssertMores(t, gc, "Map", constants.TemplateParams, "<typename K, typename V = int, int N = 8>")

	// 可变参数模板
	testsupport.AssertDef(t, gc, "Tuple", model.Struct)
	testsupport.AssertMores(t, gc, "Tuple", constants.TemplateParams, "<typename... Ts>")
	// 参数包展开：签名只留类型（Ts...），不含参数名
	testsupport.AssertDef(t, gc, "count_args(Ts...)", model.Function)

	// 全特化 / 偏特化：QN 剥离模板实参，与主模板同 QN
	testsupport.AssertNoDef(t, gc, "Box<int>")
	testsupport.AssertNoDef(t, gc, "Box<T*>")
	testsupport.AssertNoDef(t, gc, "Box<int>$2")
	// 特化声明原文聚合到主模板元素
	testsupport.AssertMores(t, gc, "Box", constants.TemplateSpecializations, []string{"Box<int>", "Box<T*>"})
	// 特化成员可区分所属特化
	testsupport.AssertMores(t, gc, "Box::int_value", constants.TemplateIsSpecialization, true)
	testsupport.AssertMores(t, gc, "Box::int_value", constants.TemplateSpecializationArgs, []string{"int"})
	testsupport.AssertMores(t, gc, "Box::ptr_value", constants.TemplateIsSpecialization, true)
	testsupport.AssertMores(t, gc, "Box::ptr_value", constants.TemplateSpecializationArgs, []string{"T*"})
	// 主模板成员不带特化标记
	if _, ok := testsupport.AssertDef(t, gc, "Box::value", model.Field).GetMores()[constants.TemplateIsSpecialization]; ok {
		t.Errorf("Box::value should not carry %s", constants.TemplateIsSpecialization)
	}

	// 函数模板显式特化：QN 剥离实参
	testsupport.AssertDef(t, gc, "identity(int)", model.Function)
	testsupport.AssertNoDef(t, gc, "identity<int>(int)")
	testsupport.AssertMores(t, gc, "identity(int)", constants.TemplateIsSpecialization, true)
	testsupport.AssertMores(t, gc, "identity(int)", constants.TemplateSpecializationArgs, []string{"int"})

	// 模板实例化：变量/字段记录实参
	testsupport.AssertDef(t, gc, "box_int_var", model.Variable)
	testsupport.AssertMores(t, gc, "box_int_var", constants.TemplateArgs, []string{"int"})
	testsupport.AssertMores(t, gc, "Holder::inner", constants.TemplateArgs, []string{"int"})

	// 别名模板
	testsupport.AssertDef(t, gc, "BoxAlias", model.Type)
	testsupport.AssertMores(t, gc, "BoxAlias", constants.TypeUnderlying, "Box<T>")

	// concept / requires：concept 归 TYPE，约束表达式记 underlying，标记为定义
	testsupport.AssertDef(t, gc, "Small", model.Type)
	testsupport.AssertMores(t, gc, "Small", constants.TypeUnderlying, "sizeof(T) <= 4")
	testsupport.AssertMores(t, gc, "Small", constants.IsDeclaration, false)
	testsupport.AssertDef(t, gc, "constrained_func(T)", model.Function)
	testsupport.AssertMores(t, gc, "constrained_func(T)", constants.TemplateParams, "<Small T>")

	// 模板参数不是变量元素
	testsupport.AssertNoDef(t, gc, "T")

	// 类模板成员类外定义
	testsupport.AssertDef(t, gc, "Box::put(T)", model.Method)

	// 显式实例化（template void f<int>(...); / template struct Box<double>;）
	// 不是新定义，其形参不能被注册成命名空间级 Variable。
	testsupport.AssertDef(t, gc, "explicit_inst_fn(const T&)", model.Function)
	testsupport.AssertNoDef(t, gc, "explicit_inst_arg")
	testsupport.AssertNoDef(t, gc, "explicit_inst_arg$2")
}

// TestCollectorCppTemplatePrimaryAndSpecialization 验证模板特化元数据的边界：
//   - 主模板的类外成员定义 `template<class T> void Primary<T>::run(T)` 的实参列表
//     只是外层模板形参，不得给方法/主模板标记 cpp.template.is_specialization，
//     也不得写 cpp.template.specialization_args；
//   - 显式特化 `identity<int>(int)` 仍标记为特化且实参为 ["int"]；
//   - 偏特化 `Partial<T*>` 的成员仍标记为特化且实参为 ["T*"]。
func TestCollectorCppTemplatePrimaryAndSpecialization(t *testing.T) {
	gc := testsupport.CollectCpp(t, "template_primary_and_specialization")

	// --- 主模板类外成员定义：不得被误判为特化 ---
	testsupport.AssertDef(t, gc, "Primary", model.Struct)
	testsupport.AssertNoMores(t, gc, "Primary", constants.TemplateIsSpecialization)
	testsupport.AssertNoMores(t, gc, "Primary", constants.TemplateSpecializationArgs)
	testsupport.AssertDef(t, gc, "Primary::run(T)", model.Method)
	testsupport.AssertNoMores(t, gc, "Primary::run(T)", constants.TemplateIsSpecialization)
	testsupport.AssertNoMores(t, gc, "Primary::run(T)", constants.TemplateSpecializationArgs)

	// --- 显式特化函数：必须标记为特化并记录实参 ---
	testsupport.AssertDef(t, gc, "identity(int)", model.Function)
	testsupport.AssertMores(t, gc, "identity(int)", constants.TemplateIsSpecialization, true)
	testsupport.AssertMores(t, gc, "identity(int)", constants.TemplateSpecializationArgs, []string{"int"})

	// --- 偏特化类模板：成员标记为特化并记录实参，主模板成员不带标记 ---
	testsupport.AssertMores(t, gc, "Partial::ptr", constants.TemplateIsSpecialization, true)
	testsupport.AssertMores(t, gc, "Partial::ptr", constants.TemplateSpecializationArgs, []string{"T*"})
	testsupport.AssertDef(t, gc, "Partial::value", model.Field)
	testsupport.AssertNoMores(t, gc, "Partial::value", constants.TemplateIsSpecialization)
	testsupport.AssertNoMores(t, gc, "Partial::value", constants.TemplateSpecializationArgs)
}

// =============================================================================
// 8. 继承
// =============================================================================

func TestCollectorCppInherit(t *testing.T) {
	gc := testsupport.CollectCpp(t, "inherit")

	// 单继承
	testsupport.AssertMores(t, gc, "Single", constants.ClassSuperClass, []string{"BaseA"})
	testsupport.AssertMores(t, gc, "Single", constants.ClassBaseSpec, []string{"public BaseA"})
	// 多继承：基类列表保序
	testsupport.AssertMores(t, gc, "Multi", constants.ClassSuperClass, []string{"BaseA", "BaseB"})
	testsupport.AssertMores(t, gc, "Multi", constants.ClassBaseSpec, []string{"public BaseA", "public BaseB"})
	// virtual 继承
	testsupport.AssertMores(t, gc, "VLeft", constants.ClassSuperClass, []string{"BaseA"})
	testsupport.AssertMores(t, gc, "VLeft", constants.ClassBaseSpec, []string{"virtual public BaseA"})
	testsupport.AssertMores(t, gc, "VRight", constants.ClassSuperClass, []string{"BaseA"})
	testsupport.AssertMores(t, gc, "VRight", constants.ClassBaseSpec, []string{"virtual public BaseA"})
	// 菱形继承
	testsupport.AssertMores(t, gc, "Diamond", constants.ClassSuperClass, []string{"VLeft", "VRight"})
	testsupport.AssertMores(t, gc, "Diamond", constants.ClassBaseSpec, []string{"public VLeft", "public VRight"})
	// private / protected 继承
	testsupport.AssertMores(t, gc, "PrivDerived", constants.ClassSuperClass, []string{"BaseB"})
	testsupport.AssertMores(t, gc, "PrivDerived", constants.ClassBaseSpec, []string{"private BaseB"})
	testsupport.AssertMores(t, gc, "ProtDerived", constants.ClassSuperClass, []string{"BaseC"})
	testsupport.AssertMores(t, gc, "ProtDerived", constants.ClassBaseSpec, []string{"protected BaseC"})
	// override / final
	testsupport.AssertMores(t, gc, "Overrider", constants.ClassSuperClass, []string{"BaseA"})
	testsupport.AssertMores(t, gc, "Overrider::fa()", constants.FunctionIsOverride, true)
	testsupport.AssertMores(t, gc, "Overrider::extra()", constants.FunctionIsFinal, true)
	testsupport.AssertMores(t, gc, "FinalDerived", constants.ClassSuperClass, []string{"BaseB"})
	testsupport.AssertMores(t, gc, "FinalDerived", constants.ClassIsFinal, true)
	testsupport.AssertMores(t, gc, "FinalDerived::fb()", constants.FunctionIsOverride, true)
	// 继承 + 混合访问级别
	testsupport.AssertMores(t, gc, "Rich", constants.ClassSuperClass, []string{"BaseA", "BaseC"})
	testsupport.AssertMores(t, gc, "Rich", constants.ClassBaseSpec, []string{"public BaseA", "protected BaseC"})

	// 无继承的类不带 superclass / base_specs
	testsupport.AssertNoMores(t, gc, "BaseA", constants.ClassSuperClass)
	testsupport.AssertNoMores(t, gc, "BaseA", constants.ClassBaseSpec)

	// 派生类的自有成员照常收集
	testsupport.AssertFieldsOf(t, gc, "Multi", []string{"m"})
	testsupport.AssertFieldsOf(t, gc, "Rich", []string{"rich_field"})
	testsupport.AssertDef(t, gc, "Rich::rich_method()", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Overrider::fa()", model.MethodDecl)
	testsupport.AssertDef(t, gc, "Overrider::extra()", model.MethodDecl)
	testsupport.AssertDef(t, gc, "FinalDerived::fb()", model.MethodDecl)
}

// =============================================================================
// 9. 枚举
// =============================================================================

func TestCollectorCppEnum(t *testing.T) {
	gc := testsupport.CollectCpp(t, "enum")

	// 普通 enum
	testsupport.AssertDef(t, gc, "Color", model.Enum)
	testsupport.AssertNoMores(t, gc, "Color", constants.EnumIsScoped)
	for _, c := range []string{"RED", "GREEN", "BLUE"} {
		testsupport.AssertDef(t, gc, "Color::"+c, model.EnumConstant)
	}

	// enum class
	testsupport.AssertDef(t, gc, "Scoped", model.Enum)
	testsupport.AssertMores(t, gc, "Scoped", constants.EnumIsScoped, true)
	testsupport.AssertDef(t, gc, "Scoped::SA", model.EnumConstant)

	// 指定底层类型
	testsupport.AssertDef(t, gc, "Small", model.Enum)
	testsupport.AssertMores(t, gc, "Small", constants.EnumIsScoped, true)
	testsupport.AssertMores(t, gc, "Small", constants.EnumUnderlying, "unsigned char")
	testsupport.AssertDef(t, gc, "Small::MIN", model.EnumConstant)
	testsupport.AssertMores(t, gc, "Small::MIN", constants.EnumConstantValue, "0")
	testsupport.AssertDef(t, gc, "Small::MAX", model.EnumConstant)
	testsupport.AssertMores(t, gc, "Small::MAX", constants.EnumConstantValue, "255")
	testsupport.AssertDef(t, gc, "Tiny", model.Enum)
	testsupport.AssertNoMores(t, gc, "Tiny", constants.EnumIsScoped)
	testsupport.AssertMores(t, gc, "Tiny", constants.EnumUnderlying, "short")
	testsupport.AssertDef(t, gc, "Tiny::T_NEG", model.EnumConstant)
	testsupport.AssertMores(t, gc, "Tiny::T_NEG", constants.EnumConstantValue, "-1")
	// 未指定底层类型的枚举不产 underlying。
	testsupport.AssertNoMores(t, gc, "Color", constants.EnumUnderlying)

	// 前向声明 + 定义：定义覆盖，不产生 $2
	testsupport.AssertDef(t, gc, "FwdEnum", model.Enum)
	testsupport.AssertNoDef(t, gc, "FwdEnum$2")
	testsupport.AssertDef(t, gc, "FwdEnum::FE_A", model.EnumConstant)

	// 匿名 enum：常量挂文件级，不产 ENUM 元素
	testsupport.AssertDef(t, gc, "ANON_X", model.EnumConstant)
	testsupport.AssertDef(t, gc, "ANON_Y", model.EnumConstant)
	// 匿名 enum + 指定底层类型（`enum : int {}`，protobuf 生成代码形态）：
	// 同样不产空名 ENUM，常量挂当前容器。
	testsupport.AssertDef(t, gc, "ANON_TYPED_A", model.EnumConstant)
	testsupport.AssertDef(t, gc, "ANON_TYPED_B", model.EnumConstant)

	// 全大写枚举名：不得被类型宏归一化误置空
	testsupport.AssertDef(t, gc, "COLOR", model.Enum)
	testsupport.AssertDef(t, gc, "COLOR::C_RED", model.EnumConstant)
	testsupport.AssertDef(t, gc, "COLOR::C_GREEN", model.EnumConstant)

	// 显式值
	testsupport.AssertDef(t, gc, "Flags", model.Enum)
	for _, c := range []string{"F_NONE", "F_READ", "F_WRITE", "F_ALL"} {
		testsupport.AssertDef(t, gc, "Flags::"+c, model.EnumConstant)
	}
	testsupport.AssertMores(t, gc, "Flags::F_NONE", constants.EnumConstantValue, "0")
	testsupport.AssertMores(t, gc, "Flags::F_READ", constants.EnumConstantValue, "1 << 0")
	testsupport.AssertMores(t, gc, "Flags::F_WRITE", constants.EnumConstantValue, "1 << 1")
	testsupport.AssertMores(t, gc, "Flags::F_ALL", constants.EnumConstantValue, "F_READ | F_WRITE")
	// 无显式值的常量不产 value。
	testsupport.AssertNoMores(t, gc, "Color::RED", constants.EnumConstantValue)
	// 前向声明 + 定义的底层类型。
	testsupport.AssertMores(t, gc, "FwdEnum", constants.EnumUnderlying, "int")

	// 枚举类型变量
	testsupport.AssertDef(t, gc, "current_color", model.Variable)
	testsupport.AssertMores(t, gc, "current_color", constants.VariableRawType, "Color")
	testsupport.AssertDef(t, gc, "current_scoped", model.Variable)
	testsupport.AssertMores(t, gc, "current_scoped", constants.VariableRawType, "Scoped")
}

// =============================================================================
// 10. typedef / using
// =============================================================================

func TestCollectorCppTypedefUsing(t *testing.T) {
	gc := testsupport.CollectCpp(t, "typedef_using")

	// 基础别名
	testsupport.AssertDef(t, gc, "ulong_t", model.Type)
	testsupport.AssertMores(t, gc, "ulong_t", constants.TypeUnderlying, "unsigned long")
	testsupport.AssertDef(t, gc, "my_int", model.Type)
	testsupport.AssertMores(t, gc, "my_int", constants.TypeUnderlying, "int")

	// 指针 / 引用 / 数组别名
	testsupport.AssertDef(t, gc, "int_ptr_t", model.Type)
	testsupport.AssertMores(t, gc, "int_ptr_t", constants.TypeUnderlying, "int*")
	testsupport.AssertDef(t, gc, "int_ref_t", model.Type)
	testsupport.AssertMores(t, gc, "int_ref_t", constants.TypeUnderlying, "int&")
	testsupport.AssertDef(t, gc, "int_arr_t", model.Type)
	testsupport.AssertMores(t, gc, "int_arr_t", constants.TypeUnderlying, "int[]")

	// 函数指针别名：底层保留完整声明器形态，不退化为返回类型。
	testsupport.AssertDef(t, gc, "callback_t", model.Type)
	testsupport.AssertMores(t, gc, "callback_t", constants.TypeUnderlying, "int (*)(int, int)")
	testsupport.AssertDef(t, gc, "void_cb_t", model.Type)
	testsupport.AssertMores(t, gc, "void_cb_t", constants.TypeUnderlying, "void (*)()")

	// 多声明器：每个都产 TYPE
	for _, n := range []string{"TI1", "TI2", "PTI3"} {
		testsupport.AssertDef(t, gc, n, model.Type)
	}
	testsupport.AssertMores(t, gc, "TI1", constants.TypeUnderlying, "int")
	testsupport.AssertMores(t, gc, "TI2", constants.TypeUnderlying, "int")
	testsupport.AssertMores(t, gc, "PTI3", constants.TypeUnderlying, "int*")

	// 链式别名
	testsupport.AssertDef(t, gc, "my_ulong_t", model.Type)
	testsupport.AssertMores(t, gc, "my_ulong_t", constants.TypeUnderlying, "ulong_t")

	// using 别名
	testsupport.AssertDef(t, gc, "UInt", model.Type)
	testsupport.AssertMores(t, gc, "UInt", constants.TypeUnderlying, "unsigned int")
	testsupport.AssertDef(t, gc, "UIntPtr", model.Type)
	testsupport.AssertMores(t, gc, "UIntPtr", constants.TypeUnderlying, "UInt*")
	testsupport.AssertDef(t, gc, "Callback", model.Type)

	// 别名模板
	testsupport.AssertDef(t, gc, "Vec", model.Type)
	testsupport.AssertMores(t, gc, "Vec", constants.TemplateParams, "<typename T>")
	testsupport.AssertMores(t, gc, "Vec", constants.TypeUnderlying, "T*")

	// 具名 struct + 别名：结构体与别名各自独立
	testsupport.AssertDef(t, gc, "Named", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "Named", []string{"n"})
	testsupport.AssertDef(t, gc, "Named_t", model.Type)
	testsupport.AssertMores(t, gc, "Named_t", constants.TypeUnderlying, "Named")
	testsupport.AssertDef(t, gc, "NamedAlias", model.Type)

	// 匿名 struct typedef：字段挂 typedef 名
	testsupport.AssertDef(t, gc, "Point", model.Type)
	testsupport.AssertFieldsOf(t, gc, "Point", []string{"x", "y"})

	// 具名 struct typedef 同名：tag(STRUCT) 与别名(TYPE) 同 QN 共存，不产生 $2
	kinds := map[model.ElementKind]bool{}
	for _, def := range gc.Definitions() {
		if def.Element.QualifiedName == "TagSame" {
			kinds[def.Element.Kind] = true
		}
	}
	if !kinds[model.Struct] || !kinds[model.Type] {
		t.Errorf("TagSame kinds = %v, want both STRUCT and TYPE", kinds)
	}
	testsupport.AssertNoDef(t, gc, "TagSame$2")
	testsupport.AssertFieldsOf(t, gc, "TagSame", []string{"n"})

	// 别名使用
	for _, n := range []string{"g_ulong", "g_myint", "g_ptr", "g_cb", "g_uint"} {
		testsupport.AssertDef(t, gc, n, model.Variable)
	}
	testsupport.AssertMores(t, gc, "g_ulong", constants.VariableRawType, "ulong_t")
}

// =============================================================================
// 11. 变量与作用域
// =============================================================================

func TestCollectorCppVariable(t *testing.T) {
	gc := testsupport.CollectCpp(t, "variable")

	// 全局变量族
	testsupport.AssertDef(t, gc, "g_counter", model.Variable)
	testsupport.AssertMores(t, gc, "g_counter", constants.VariableIsGlobal, true)
	testsupport.AssertDef(t, gc, "g_static", model.Variable)
	testsupport.AssertMores(t, gc, "g_static", constants.VariableIsStatic, true)
	testsupport.AssertDef(t, gc, "g_const", model.Variable)
	testsupport.AssertMores(t, gc, "g_const", constants.VariableIsConst, true)
	// constexpr / thread_local / alignas 存储说明符
	for _, n := range []string{"g_constexpr", "g_tl", "g_aligned"} {
		testsupport.AssertDef(t, gc, n, model.Variable)
		testsupport.AssertMores(t, gc, n, constants.VariableIsGlobal, true)
	}
	testsupport.AssertMores(t, gc, "g_constexpr", constants.VariableIsConstexpr, true)
	testsupport.AssertMores(t, gc, "g_tl", constants.VariableIsThreadLocal, true)
	testsupport.AssertMores(t, gc, "g_aligned", constants.VariableAlignas, "16")
	// extern 声明
	testsupport.AssertDef(t, gc, "g_extern", model.Variable)
	testsupport.AssertMores(t, gc, "g_extern", constants.VariableIsExtern, true)

	// auto / 引用 / 指针 / 数组
	testsupport.AssertDef(t, gc, "g_auto", model.Variable)
	testsupport.AssertMores(t, gc, "g_auto", constants.VariableRawType, "auto")
	for _, n := range []string{
		"g_ref", "g_rref", "g_ptr", "g_pptr", "g_ptr_to_const", "g_const_ptr", "g_arr", "g_arr2",
	} {
		testsupport.AssertDef(t, gc, n, model.Variable)
	}
	testsupport.AssertMores(t, gc, "g_ptr_to_const", constants.VariableIsConst, true)

	// 多声明器：每个都产 VARIABLE
	for _, n := range []string{"g_m1", "g_m2", "g_m3"} {
		testsupport.AssertDef(t, gc, n, model.Variable)
	}

	// 初始化形式
	testsupport.AssertDef(t, gc, "g_brace", model.Variable)
	testsupport.AssertDef(t, gc, "g_paren", model.Variable)

	// 局部变量
	testsupport.AssertDef(t, gc, "var_user(int)::local", model.Variable)
	testsupport.AssertNoMores(t, gc, "var_user(int)::local", constants.VariableIsGlobal)
	testsupport.AssertDef(t, gc, "var_user(int)::local_static", model.Variable)
	testsupport.AssertMores(t, gc, "var_user(int)::local_static", constants.VariableIsStatic, true)
	testsupport.AssertDef(t, gc, "var_user(int)::local_const", model.Variable)
	testsupport.AssertMores(t, gc, "var_user(int)::local_const", constants.VariableIsConst, true)
	for _, n := range []string{"local_constexpr", "local_tl", "l_auto_int", "l_auto_ptr"} {
		testsupport.AssertDef(t, gc, "var_user(int)::"+n, model.Variable)
	}
	testsupport.AssertMores(t, gc, "var_user(int)::local_constexpr", constants.VariableIsConstexpr, true)
	testsupport.AssertMores(t, gc, "var_user(int)::local_tl", constants.VariableIsThreadLocal, true)

	// 引用与指针
	for _, n := range []string{"l_ref", "l_rref", "l_ptr", "l_pptr", "l_cptr"} {
		testsupport.AssertDef(t, gc, "var_user(int)::"+n, model.Variable)
	}

	// 数组
	testsupport.AssertDef(t, gc, "var_user(int)::l_arr", model.Variable)
	testsupport.AssertDef(t, gc, "var_user(int)::l_arr2", model.Variable)

	// 多声明器
	for _, n := range []string{"l_m1", "l_m2", "l_m3"} {
		testsupport.AssertDef(t, gc, "var_user(int)::"+n, model.Variable)
	}

	// 转换表达式实参是变量构造，不是函数声明（most vexing parse）
	testsupport.AssertDef(t, gc, "var_user(int)::l_cast_init", model.Variable)
	testsupport.AssertNoKind(t, gc, "var_user(int)::l_cast_init", model.FunctionDecl)

	// 具名类型实参 T x(Y(a)); 同样是变量构造，声明类型不含初始化器文本
	testsupport.AssertDef(t, gc, "var_user(int)::l_vexing", model.Variable)
	testsupport.AssertNoKind(t, gc, "var_user(int)::l_vexing", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "var_user(int)::l_vexing", constants.VariableRawType, "Holder<int>")
	testsupport.AssertMores(t, gc, "var_user(int)::l_vexing", constants.VariableDeclType, "Holder<int>")

	// 多参数 most vexing parse：T x(a, b); 实为变量构造，不是函数声明
	testsupport.AssertDef(t, gc, "multi_user(int,int)::mh", model.Variable)
	testsupport.AssertNoKind(t, gc, "multi_user(int,int)::mh", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "multi_user(int,int)::mh", constants.VariableRawType, "MultiHolder")
	testsupport.AssertMores(t, gc, "multi_user(int,int)::mh", constants.VariableDeclType, "MultiHolder")

	// 单参数裸标识符 most vexing parse：T x(a); 实为变量构造，不是函数声明
	testsupport.AssertDef(t, gc, "single_user(int)::sh", model.Variable)
	testsupport.AssertNoKind(t, gc, "single_user(int)::sh", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "single_user(int)::sh", constants.VariableRawType, "SingleHolder")

	// 单参数限定名实参 most vexing parse：T x(E::NUM); 实为变量构造，不是函数声明
	testsupport.AssertDef(t, gc, "qualified_user(int)::qh", model.Variable)
	testsupport.AssertNoKind(t, gc, "qualified_user(int)::qh", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "qualified_user(int)::qh", constants.VariableRawType, "QualHolder")
	testsupport.AssertMores(t, gc, "qualified_user(int)::qh", constants.VariableDeclType, "QualHolder")

	// 多参数含函数调用实参 most vexing parse：T x(f(), a); 实为变量构造，不是函数声明
	testsupport.AssertDef(t, gc, "call_arg_user(int)::cah", model.Variable)
	testsupport.AssertNoKind(t, gc, "call_arg_user(int)::cah", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "call_arg_user(int)::cah", constants.VariableRawType, "CallArgHolder")
	testsupport.AssertMores(t, gc, "call_arg_user(int)::cah", constants.VariableDeclType, "CallArgHolder")

	// 单参数下标实参 most vexing parse：T x(a[i]); 实为变量构造，不是函数声明
	testsupport.AssertDef(t, gc, "subscript_user(char**)::sh", model.Variable)
	testsupport.AssertNoKind(t, gc, "subscript_user(char**)::sh", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "subscript_user(char**)::sh", constants.VariableRawType, "SubscriptHolder")
	testsupport.AssertMores(t, gc, "subscript_user(char**)::sh", constants.VariableDeclType, "SubscriptHolder")

	// 结构化绑定：每个绑定名各产一个变量
	testsupport.AssertDef(t, gc, "var_user(int)::sb_first", model.Variable)
	testsupport.AssertDef(t, gc, "var_user(int)::sb_second", model.Variable)

	// 参数作为变量元素
	testsupport.AssertDef(t, gc, "var_user(int)::param", model.Variable)

	// 块作用域
	testsupport.AssertDef(t, gc, "var_user(int)::block$1", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "var_user(int)::block$1::inner_block", model.Variable)
}

// =============================================================================
// 12. 函数
// =============================================================================

func TestCollectorCppFunction(t *testing.T) {
	gc := testsupport.CollectCpp(t, "function")

	// 无参 / void 参数：QN 均为 ()
	testsupport.AssertDef(t, gc, "no_args()", model.Function)
	testsupport.AssertDef(t, gc, "void_args()", model.Function)
	testsupport.AssertNoMores(t, gc, "no_args()", constants.FunctionParameters)
	testsupport.AssertNoMores(t, gc, "void_args()", constants.FunctionParameters)

	// 可变参数
	testsupport.AssertDef(t, gc, "varargs(const char*,...)", model.Function)
	testsupport.AssertMores(t, gc, "varargs(const char*,...)", constants.FunctionIsVariadic, true)
	testsupport.AssertMores(t, gc, "varargs(const char*,...)", constants.FunctionParameters, []string{"const char* fmt", "..."})

	// noexcept（无对应 Mores 键，仅断言元素存在）
	testsupport.AssertDef(t, gc, "noex()", model.Function)
	testsupport.AssertDef(t, gc, "noex_cond()", model.Function)

	// constexpr：说明符不进入返回类型文本
	testsupport.AssertDef(t, gc, "cx(int)", model.Function)
	testsupport.AssertMores(t, gc, "cx(int)", constants.FunctionReturnType, "int")
	testsupport.AssertMores(t, gc, "cx(int)", constants.FunctionReturnDeclType, "int")

	// 尾置返回类型：语义返回类型取 `->` 后的类型，而非占位符 auto
	testsupport.AssertDef(t, gc, "trailing(int)", model.Function)
	testsupport.AssertMores(t, gc, "trailing(int)", constants.FunctionReturnType, "int")
	testsupport.AssertMores(t, gc, "trailing(int)", constants.FunctionReturnDeclType, "int")

	// 默认实参不进入 QN 签名；带默认值的形参仍是函数作用域内的 Variable
	testsupport.AssertDef(t, gc, "with_defaults(int,int,int)", model.Function)
	testsupport.AssertMores(t, gc, "with_defaults(int,int,int)", constants.FunctionParameters, []string{"int a", "int b", "int c"})
	testsupport.AssertDef(t, gc, "with_defaults(int,int,int)::a", model.Variable)
	testsupport.AssertDef(t, gc, "with_defaults(int,int,int)::b", model.Variable)
	testsupport.AssertDef(t, gc, "with_defaults(int,int,int)::c", model.Variable)

	// 重载组：按参数类型区分 QN
	testsupport.AssertDef(t, gc, "overloaded(int)", model.Function)
	testsupport.AssertDef(t, gc, "overloaded(int,int)", model.Function)
	testsupport.AssertDef(t, gc, "overloaded(double)", model.Function)

	// static / inline
	testsupport.AssertDef(t, gc, "static_fn()", model.Function)
	testsupport.AssertDef(t, gc, "inline_fn()", model.Function)

	// extern "C"：声明产 FunctionDecl，变量照常收集
	testsupport.AssertDef(t, gc, "c_linkage_fn()", model.FunctionDecl)
	testsupport.AssertDef(t, gc, "c_linkage_var", model.Variable)

	// 返回指针 / 引用（reference_declarator 需正确剥壳）
	testsupport.AssertDef(t, gc, "ptr_ret()", model.Function)
	testsupport.AssertMores(t, gc, "ptr_ret()", constants.FunctionReturnType, "int")
	testsupport.AssertDef(t, gc, "ref_ret()", model.Function)
	testsupport.AssertMores(t, gc, "ref_ret()", constants.FunctionReturnType, "int")

	// 递归
	testsupport.AssertDef(t, gc, "factorial(int)", model.Function)
	testsupport.AssertMores(t, gc, "factorial(int)", constants.FunctionParameters, []string{"int n"})
}

// =============================================================================
// 13. 参数形态
// =============================================================================

func TestCollectorCppParam(t *testing.T) {
	gc := testsupport.CollectCpp(t, "param")

	// 值参数
	testsupport.AssertDef(t, gc, "by_value(int,double,char)", model.Function)
	testsupport.AssertSignature(t, gc, "by_value(int,double,char)", []string{"int a", "double b", "char c"})

	// 指针 / 多级指针
	testsupport.AssertDef(t, gc, "by_pointer(int*,int**,char***)", model.Function)
	testsupport.AssertSignature(t, gc, "by_pointer(int*,int**,char***)", []string{"int* p", "int** pp", "char*** ppp"})

	// 引用 / 右值引用：QN 与签名都区分 & 与 &&
	testsupport.AssertDef(t, gc, "by_ref(int&,const int&,int&&)", model.Function)
	testsupport.AssertSignature(t, gc, "by_ref(int&,const int&,int&&)", []string{"int& r", "const int& cr", "int&& rr"})

	// const 各种位置
	testsupport.AssertDef(t, gc, "by_const(const int,const int*,int*,const int&)", model.Function)
	testsupport.AssertSignature(t, gc, "by_const(const int,const int*,int*,const int&)",
		[]string{"const int a", "const int* p", "int* cp", "const int& r"})

	// 数组参数：退化为 []
	testsupport.AssertDef(t, gc, "by_array(int[],int[],int[][])", model.Function)
	testsupport.AssertSignature(t, gc, "by_array(int[],int[],int[][])", []string{"int[] arr", "int[] arr2", "int[][] arr3"})

	// 函数指针参数：记 (*)
	testsupport.AssertDef(t, gc, "by_funcptr(int (*),void (*))", model.Function)
	testsupport.AssertSignature(t, gc, "by_funcptr(int (*),void (*))", []string{"int (*) cb", "void (*) cb2"})

	// 默认值不进入签名
	testsupport.AssertDef(t, gc, "by_default(int,int,const char*)", model.Function)
	testsupport.AssertSignature(t, gc, "by_default(int,int,const char*)", []string{"int a", "int b", "const char* s"})

	// 可变参数：`...` 是签名的一部分（区分 by_variadic(int) 与 by_variadic(int,...)）
	testsupport.AssertDef(t, gc, "by_variadic(int,...)", model.Function)
	testsupport.AssertMores(t, gc, "by_variadic(int,...)", constants.FunctionIsVariadic, true)
	testsupport.AssertSignature(t, gc, "by_variadic(int,...)", []string{"int first", "..."})

	// 无名参数：保留类型
	testsupport.AssertDef(t, gc, "by_unnamed(int,double,int*)", model.Function)
	testsupport.AssertSignature(t, gc, "by_unnamed(int,double,int*)", []string{"int", "double", "int*"})

	// struct / enum 类型参数
	testsupport.AssertDef(t, gc, "by_user_type(PStruct,PEnum,PStruct*)", model.Function)
	testsupport.AssertSignature(t, gc, "by_user_type(PStruct,PEnum,PStruct*)", []string{"PStruct s", "PEnum e", "PStruct* ps"})

	// 模板参数
	testsupport.AssertDef(t, gc, "by_template(T,T*,T&)", model.Function)
	testsupport.AssertSignature(t, gc, "by_template(T,T*,T&)", []string{"T v", "T* pv", "T& rv"})
}

// TestCollectorCppSignature 签名流水线：模板实参剥离、后缀保留、空格归一、$N 位置。
func TestCollectorCppSignature(t *testing.T) {
	gc := testsupport.CollectCpp(t, "param")

	// 模板实参剥离，但保留其后的 & * &&
	testsupport.AssertDef(t, gc, "tpl_param(const Blob&,Blob*,Blob&&)", model.Function)
	testsupport.AssertSignature(t, gc, "tpl_param(const Blob&,Blob*,Blob&&)",
		[]string{"const Blob<Dtype>& b", "Blob<Dtype>* pb", "Blob<Dtype>&& rb"})

	// 嵌套模板实参整体剥离
	testsupport.AssertDef(t, gc, "nested_tpl(std::map)", model.Function)
	testsupport.AssertSignature(t, gc, "nested_tpl(std::map)", []string{"std::map<int, std::vector<float>> m"})

	// 关键字间空格保留；* & 前空格去除
	testsupport.AssertDef(t, gc, "spacing(const char*,unsigned int,const Blob&)", model.Function)
	testsupport.AssertSignature(t, gc, "spacing(const char*,unsigned int,const Blob&)",
		[]string{"const char* s", "unsigned int n", "const Blob<int>& b"})

	// 模板实参 + 数组后缀
	testsupport.AssertDef(t, gc, "tpl_array(Blob[],Blob*[])", model.Function)

	// 同名同签名：序号插在参数列表之前
	testsupport.AssertDef(t, gc, "dup_sig(int,int)", model.Function)
	testsupport.AssertDef(t, gc, "dup_sig$2(int,int)", model.Function)
	testsupport.AssertNoDef(t, gc, "dup_sig(int,int)$2")
}

// =============================================================================
// 14. Lambda
// =============================================================================

func TestCollectorCppLambda(t *testing.T) {
	gc := testsupport.CollectCpp(t, "lambda")

	// Lambda 作字段初始值：挂字段所属类下，字段记录关联 Lambda QN
	testsupport.AssertDef(t, gc, "Holder::lambda$1", model.Lambda)
	testsupport.AssertDef(t, gc, "Holder::lambda$1::x", model.Variable)
	testsupport.AssertMores(t, gc, "Holder::fn_field", constants.FieldLambdaQN, "Holder::lambda$1")

	// 变量初始化 lambda：每个变量都关联到对应 Lambda 元素
	want := map[string]string{
		"no_cap":       "lambda_user()::lambda$1",
		"by_val":       "lambda_user()::lambda$2",
		"by_ref":       "lambda_user()::lambda$3",
		"all_val":      "lambda_user()::lambda$4",
		"all_ref":      "lambda_user()::lambda$5",
		"mut":          "lambda_user()::lambda$6",
		"generic":      "lambda_user()::lambda$7",
		"generic_pack": "lambda_user()::lambda$8",
		"outer_lam":    "lambda_user()::lambda$9",
		"call_with":    "lambda_user()::lambda$10",
	}
	for name, lambdaQN := range want {
		testsupport.AssertDef(t, gc, "lambda_user()::"+name, model.Variable)
		testsupport.AssertMores(t, gc, "lambda_user()::"+name, constants.VariableLambdaQN, lambdaQN)
		testsupport.AssertDef(t, gc, lambdaQN, model.Lambda)
	}

	// 捕获方式
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$2", constants.LambdaCaptures, []string{"outer"})
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$3", constants.LambdaCaptures, []string{"&outer"})
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$4", constants.LambdaCaptureDefault, "value")
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$5", constants.LambdaCaptureDefault, "reference")
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$6", constants.LambdaCaptures, []string{"outer"})
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$6", constants.LambdaIsMutable, true)

	// generic lambda 的形参
	testsupport.AssertDef(t, gc, "lambda_user()::lambda$7::a", model.Variable)
	testsupport.AssertDef(t, gc, "lambda_user()::lambda$7::b", model.Variable)
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$7", constants.LambdaIsGeneric, true)

	// 可变参数泛型 lambda：参数包形参收集为 Variable
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$8", constants.LambdaIsGeneric, true)
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$8", constants.LambdaIsVariadic, true)
	testsupport.AssertDef(t, gc, "lambda_user()::lambda$8::xs", model.Variable)

	// 嵌套 lambda：内层挂在外层 Lambda 下
	testsupport.AssertDef(t, gc, "lambda_user()::lambda$9::lambda$1", model.Lambda)
	testsupport.AssertDef(t, gc, "lambda_user()::lambda$9::inner_lam", model.Variable)
	testsupport.AssertMores(t, gc, "lambda_user()::lambda$9::inner_lam", constants.VariableLambdaQN,
		"lambda_user()::lambda$9::lambda$1")

	// Lambda 作返回值（无变量绑定）
	testsupport.AssertDef(t, gc, "make_adder(int)::lambda$1", model.Lambda)

	// 立即调用 lambda：call_expression 形态，不产变量绑定
	testsupport.AssertDef(t, gc, "lambda_user()::immediate", model.Variable)
	testsupport.AssertNoMores(t, gc, "lambda_user()::immediate", constants.VariableLambdaQN)
}

// =============================================================================
// 15. 作用域
// =============================================================================

func TestCollectorCppScope(t *testing.T) {
	gc := testsupport.CollectCpp(t, "scope")

	// 函数级变量
	testsupport.AssertDef(t, gc, "scope_user(int)::n", model.Variable)
	testsupport.AssertDef(t, gc, "scope_user(int)::fn_level", model.Variable)
	testsupport.AssertDef(t, gc, "scope_user(int)::arr", model.Variable)
	// for 初始化变量只在该语句内可见，挂语句体块下
	testsupport.AssertDef(t, gc, "scope_user(int)::block$4::i", model.Variable)
	testsupport.AssertNoDef(t, gc, "scope_user(int)::i")

	// 各类语句体各产一个 ScopeBlock，局部变量挂其下
	cases := map[string]string{
		"block$1":  "in_bare",
		"block$2":  "in_if",
		"block$3":  "in_else",
		"block$4":  "in_for",
		"block$5":  "in_range",
		"block$6":  "in_while",
		"block$7":  "in_do",
		"block$9":  "in_try",
		"block$10": "in_catch",
		"block$11": "outer_block",
	}
	for block, v := range cases {
		testsupport.AssertDef(t, gc, "scope_user(int)::"+block, model.ScopeBlock)
		testsupport.AssertDef(t, gc, "scope_user(int)::"+block+"::"+v, model.Variable)
	}

	// 作用域块种类：按父节点 AST 类型标注，供展示层折叠/复杂度统计。
	blockKinds := map[string]string{
		"block$1":  "compound",
		"block$2":  "if",
		"block$3":  "else",
		"block$4":  "for",
		"block$5":  "for",
		"block$6":  "while",
		"block$7":  "do",
		"block$9":  "try",
		"block$10": "catch",
		"block$11": "compound",
	}
	for block, kind := range blockKinds {
		testsupport.AssertMores(t, gc, "scope_user(int)::"+block, constants.BlockKind, kind)
	}
	testsupport.AssertMores(t, gc, "scope_user(int)::block$8", constants.BlockKind, "switch")
	testsupport.AssertMores(t, gc, "scope_user(int)::block$8::block$1", constants.BlockKind, "case")
	testsupport.AssertMores(t, gc, "scope_user(int)::block$8::block$2", constants.BlockKind, "case")
	// 函数体不建 SCOPE_BLOCK，由函数元素自身表示。
	testsupport.AssertMores(t, gc, "scope_user(int)", constants.BlockKind, "function_body")
	testsupport.AssertMores(t, gc, "scope_user(int)", constants.BlockIsFunctionBody, true)

	// switch 的 case 体各自成块
	testsupport.AssertDef(t, gc, "scope_user(int)::block$8", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "scope_user(int)::block$8::block$1", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "scope_user(int)::block$8::block$1::in_case", model.Variable)
	testsupport.AssertDef(t, gc, "scope_user(int)::block$8::block$2", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "scope_user(int)::block$8::block$2::in_default", model.Variable)

	// 嵌套 block
	testsupport.AssertDef(t, gc, "scope_user(int)::block$11::block$1", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "scope_user(int)::block$11::block$1::inner_block", model.Variable)

	// 控制流声明作用域：catch 参数 / if 条件声明 / for 初始化变量挂语句体块下，
	// 不同语句的同名变量互不干扰（各自块内计数从 1 开始）。
	testsupport.AssertDef(t, gc, "ctrl_scope(int)::block$1::x", model.Variable)
	testsupport.AssertDef(t, gc, "ctrl_scope(int)::block$3::x", model.Variable)
	testsupport.AssertNoDef(t, gc, "ctrl_scope(int)::x")
	testsupport.AssertDef(t, gc, "ctrl_scope(int)::block$5::i", model.Variable)
	testsupport.AssertDef(t, gc, "ctrl_scope(int)::block$6::i", model.Variable)
	testsupport.AssertNoDef(t, gc, "ctrl_scope(int)::i")
	testsupport.AssertDef(t, gc, "ctrl_scope(int)::block$8::q", model.Variable)
	testsupport.AssertDef(t, gc, "ctrl_scope(int)::block$9::q", model.Variable)
	testsupport.AssertNoDef(t, gc, "ctrl_scope(int)::q")

	// 块内重名：不同作用域各自独立（QN 不同）
	testsupport.AssertDef(t, gc, "scope_user(int)::block$12::dup_name", model.Variable)
	testsupport.AssertDef(t, gc, "scope_user(int)::block$13::dup_name", model.Variable)

	// 函数内局部类型
	testsupport.AssertDef(t, gc, "scope_user(int)::LocalStruct", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "scope_user(int)::LocalStruct", []string{"lv"})
	testsupport.AssertDef(t, gc, "scope_user(int)::LocalClass", model.Class)
	testsupport.AssertFieldsOf(t, gc, "scope_user(int)::LocalClass", []string{"lc"})
	testsupport.AssertDef(t, gc, "scope_user(int)::LocalEnum", model.Enum)
	testsupport.AssertDef(t, gc, "scope_user(int)::LocalEnum::LE_A", model.EnumConstant)
}

// =============================================================================
// 16. 宏与预处理
// =============================================================================

func TestCollectorCppMacro(t *testing.T) {
	gc := testsupport.CollectCpp(t, "macro")

	// 对象宏
	testsupport.AssertDef(t, gc, "OBJ_MACRO", model.Macro)
	testsupport.AssertMores(t, gc, "OBJ_MACRO", constants.MacroBody, "100")
	testsupport.AssertMores(t, gc, "OBJ_MACRO", constants.MacroIsFunctionLike, false)
	testsupport.AssertMores(t, gc, "OBJ_MACRO", constants.MacroName, "OBJ_MACRO")

	// 函数式宏（单参 / 多参 / 可变参数）
	testsupport.AssertDef(t, gc, "FUNC_MACRO", model.Macro)
	testsupport.AssertMores(t, gc, "FUNC_MACRO", constants.MacroIsFunctionLike, true)
	testsupport.AssertMores(t, gc, "FUNC_MACRO", constants.MacroParameters, []string{"x"})
	testsupport.AssertDef(t, gc, "ADD_MACRO", model.Macro)
	testsupport.AssertMores(t, gc, "ADD_MACRO", constants.MacroIsFunctionLike, true)
	testsupport.AssertMores(t, gc, "ADD_MACRO", constants.MacroParameters, []string{"a", "b"})
	testsupport.AssertDef(t, gc, "VAR_MACRO", model.Macro)
	testsupport.AssertMores(t, gc, "VAR_MACRO", constants.MacroIsFunctionLike, true)
	testsupport.AssertMores(t, gc, "VAR_MACRO", constants.MacroParameters, []string{"fmt"})
	testsupport.AssertMores(t, gc, "VAR_MACRO", constants.MacroIsVariadic, true)
	testsupport.AssertNoMores(t, gc, "FUNC_MACRO", constants.MacroIsVariadic)

	// 多行宏
	testsupport.AssertDef(t, gc, "MULTI_LINE", model.Macro)
	testsupport.AssertMores(t, gc, "MULTI_LINE", constants.MacroIsFunctionLike, true)

	// 多行宏体内的块注释不得截断宏体：注释后的续行仍属宏定义，
	// 不能被解析成源码产生幻影声明。
	commented := testsupport.AssertDef(t, gc, "COMMENTED_MACRO", model.Macro)
	if body, _ := commented.GetMores()[constants.MacroBody].(string); !strings.Contains(body, "helper_") {
		t.Errorf("macro body should include continuation after block comment, got %q", body)
	}
	testsupport.AssertNoDef(t, gc, "helper_")

	// 空宏：有元素、无 body
	testsupport.AssertDef(t, gc, "EMPTY_MACRO", model.Macro)
	testsupport.AssertMores(t, gc, "EMPTY_MACRO", constants.MacroIsFunctionLike, false)
	testsupport.AssertNoMores(t, gc, "EMPTY_MACRO", constants.MacroBody)

	// 字符串化 / 连接
	testsupport.AssertDef(t, gc, "STR_MACRO", model.Macro)
	testsupport.AssertDef(t, gc, "CAT_MACRO", model.Macro)

	// 条件分支内同名宏：全分支保留，各自标注 condition
	testsupport.AssertDef(t, gc, "FEATURE_VAL", model.Macro)
	testsupport.AssertMores(t, gc, "FEATURE_VAL", constants.Condition, "#ifdef FEATURE_Y")
	testsupport.AssertMores(t, gc, "FEATURE_VAL", constants.MacroBody, "1")
	testsupport.AssertDef(t, gc, "FEATURE_VAL$2", model.Macro)
	testsupport.AssertMores(t, gc, "FEATURE_VAL$2", constants.Condition, "#else")
	testsupport.AssertMores(t, gc, "FEATURE_VAL$2", constants.MacroBody, "0")

	// #undef 不产元素（OBJ_MACRO 只出现一次）
	testsupport.AssertNoDef(t, gc, "OBJ_MACRO$2")

	// 宏无作用域语义：即使定义在 namespace / 函数体内，QN 仍是裸宏名
	testsupport.AssertDef(t, gc, "NS_MACRO", model.Macro)
	testsupport.AssertNoDef(t, gc, "macro_ns::NS_MACRO")
	testsupport.AssertDef(t, gc, "FUNC_SCOPED_MACRO", model.Macro)
	testsupport.AssertNoDef(t, gc, "macro_in_func()::FUNC_SCOPED_MACRO")
}

// TestCollectorCppTestMacro 测试框架宏的测试体应恢复为 void 函数：
// 函数名对齐原始 args 首个标识符（不再出现 F(FooSui / _TEST(... 等错位），
// 返回类型标记还原为 void，体内局部变量挂在正确函数下。
func TestCollectorCppTestMacro(t *testing.T) {
	gc := testsupport.CollectCpp(t, "test_macro")

	for _, tc := range []struct{ fn, local string }{
		{"PlainSuite()", "plain"},
		{"FixtureSuite()", "fixed"},
		{"ParamSuite()", "param"},
		{"TypedSuite()", "typed"},
		{"TypedParamSuite()", "typedParam"},
		{"FixtureSuite$2()", "second"}, // 同套件第二个 TEST_F 按 $N 消歧
	} {
		testsupport.AssertDef(t, gc, tc.fn, model.Function)
		testsupport.AssertMores(t, gc, tc.fn, constants.FunctionReturnType, "void")
		testsupport.AssertMores(t, gc, tc.fn, constants.FunctionReturnDeclType, "void")
		testsupport.AssertDef(t, gc, tc.fn+"::"+tc.local, model.Variable)
	}
}

// TestCollectorCppMacroIndex 跨头文件命名空间开关宏：宏定义在 .h、使用在 .cpp。
// 预扫宏表后成对开关宏被置空，AST 正常解析（不产生 namespace()/class() 假函数）。
// 宏打开的命名空间层级不建模（宏导致的信息缺失，可接受）。
func TestCollectorCppMacroIndex(t *testing.T) {
	gc := testsupport.CollectCpp(t, "macro_index")

	testsupport.AssertDef(t, gc, "Widget", model.Struct)
	testsupport.AssertDef(t, gc, "Widget::value", model.Field)
	testsupport.AssertDef(t, gc, "use()", model.Function)
	testsupport.AssertDef(t, gc, "use()::local", model.Variable)

	testsupport.AssertNoDef(t, gc, "namespace()")
	testsupport.AssertNoDef(t, gc, "class()")
}

// =============================================================================
// 17. 条件编译
// =============================================================================

func TestCollectorCppConditional(t *testing.T) {
	gc := testsupport.CollectCpp(t, "cond")

	// 各分支的 condition 标签。分支回补（多遍投影合并）后全分支符号都在。
	cases := map[string]string{
		"cond_a":  "#ifdef FEATURE_A",
		"cond_b":  "#ifndef FEATURE_B",
		"cond_c":  "#if defined(FEATURE_C) && FEATURE_C > 0",
		"cond_d1": "#if FEATURE_D == 1",
		"cond_d2": "#elif FEATURE_D == 2",
		"cond_d3": "#else",
		"cond_e1": "#ifdef FEATURE_E",
		"cond_e2": "#else",
	}
	for qn, cond := range cases {
		testsupport.AssertDef(t, gc, qn, model.Variable)
		testsupport.AssertMores(t, gc, qn, constants.Condition, cond)
	}

	// 嵌套条件取最内层标签
	testsupport.AssertMores(t, gc, "cond_nested", constants.Condition, "#ifdef INNER_F")
	testsupport.AssertMores(t, gc, "cond_outer_only", constants.Condition, "#ifdef OUTER_F")

	// 条件分支内的类型与函数照常收集
	testsupport.AssertDef(t, gc, "CondStruct", model.Struct)
	testsupport.AssertMores(t, gc, "CondStruct", constants.Condition, "#ifdef FEATURE_G")
	testsupport.AssertFieldsOf(t, gc, "CondStruct", []string{"cv"})
	testsupport.AssertDef(t, gc, "cond_func()", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "cond_func()", constants.Condition, "#ifdef FEATURE_G")

	// #if 0 死区：只保留活跃分支（dead.cpp / dead_else.cpp）
	testsupport.AssertDef(t, gc, "deadzone", model.Namespace)
	testsupport.AssertDef(t, gc, "deadzone::live()", model.Function)
	testsupport.AssertNoDef(t, gc, "deadzone::dead_fn()")
	testsupport.AssertDef(t, gc, "deadele", model.Namespace)
	testsupport.AssertDef(t, gc, "deadele::live_branch()", model.Function)
	testsupport.AssertNoDef(t, gc, "deadele::dead_branch()")

	// 跨死区边界不吞区外代码（dead_span.cpp）
	testsupport.AssertDef(t, gc, "deadspan", model.Namespace)
	testsupport.AssertDef(t, gc, "deadspan::before()", model.Function)
	testsupport.AssertDef(t, gc, "deadspan::after()", model.Function)
	testsupport.AssertDef(t, gc, "deadspan::chain()", model.Function)

	// 多树动作去重（dup.cpp）：同名局部变量只产一份
	testsupport.AssertDef(t, gc, "dupzone", model.Namespace)
	testsupport.AssertDef(t, gc, "dupzone::g()", model.Function)
	testsupport.AssertDef(t, gc, "dupzone::g()::x", model.Variable)

	// 嵌套条件四组合分支（nested.cpp）
	testsupport.AssertDef(t, gc, "nested", model.Namespace)
	for _, fn := range []string{"f_1_1()", "f_1_2()", "f_2_1()", "f_2_2()"} {
		testsupport.AssertDef(t, gc, "nested::"+fn, model.Function)
	}
}

// =============================================================================
// 18. 边界与负例
// =============================================================================

func TestCollectorCppEdge(t *testing.T) {
	gc := testsupport.CollectCpp(t, "edge")

	// 同名不同 kind 共存
	testsupport.AssertDef(t, gc, "DupTag", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "DupTag", []string{"a"})
	testsupport.AssertDef(t, gc, "DupTag2", model.Class)
	testsupport.AssertFieldsOf(t, gc, "DupTag2", []string{"b"})

	// 同名变量在不同作用域：QN 不同，不消歧
	testsupport.AssertDef(t, gc, "dup_var", model.Variable)
	testsupport.AssertDef(t, gc, "dup_ns::dup_var", model.Variable)

	// 同名函数重载：按参数区分，不产生 $N
	testsupport.AssertDef(t, gc, "dup_fn(int)", model.Function)
	testsupport.AssertDef(t, gc, "dup_fn(int,int)", model.Function)
	testsupport.AssertNoDef(t, gc, "dup_fn(int)$2")

	// 匿名 struct 承载：typedef 名
	testsupport.AssertDef(t, gc, "AnonPoint", model.Type)
	testsupport.AssertFieldsOf(t, gc, "AnonPoint", []string{"tx", "ty"})

	// 匿名 struct 承载：变量名
	testsupport.AssertDef(t, gc, "anon_obj", model.Variable)
	testsupport.AssertFieldsOf(t, gc, "anon_obj", []string{"vx"})

	// 匿名 union 承载：外层字段名
	testsupport.AssertFieldsOf(t, gc, "WithAnonUnion", []string{"payload"})
	testsupport.AssertFieldsOf(t, gc, "WithAnonUnion::payload", []string{"as_int", "as_float"})

	// 类型引用不产元素（RefTarget 只出现一次，不产生 $2）
	testsupport.AssertDef(t, gc, "RefTarget", model.Struct)
	testsupport.AssertNoDef(t, gc, "RefTarget$2")
	testsupport.AssertFieldsOf(t, gc, "RefTarget", []string{"rv"})
	testsupport.AssertDef(t, gc, "use_ref()::local", model.Variable)
	testsupport.AssertDef(t, gc, "use_ref()::ptr", model.Variable)

	// 前向声明：产元素，无字段
	testsupport.AssertDef(t, gc, "FwdOnly", model.Struct)
	testsupport.AssertNoMores(t, gc, "FwdOnly", constants.StructIsUnion)
	testsupport.AssertFieldsOf(t, gc, "FwdOnly", nil)

	// 空 struct / 空函数
	testsupport.AssertDef(t, gc, "EmptyStruct", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "EmptyStruct", nil)
	testsupport.AssertDef(t, gc, "empty_fn()", model.Function)

	// 只声明不定义
	testsupport.AssertDef(t, gc, "declared_only(int)", model.FunctionDecl)
	testsupport.AssertNoKind(t, gc, "declared_only(int)", model.Function)

	// 无名参数：保留类型
	testsupport.AssertDef(t, gc, "unnamed_params(int,char*)", model.FunctionDecl)
	testsupport.AssertSignature(t, gc, "unnamed_params(int,char*)", []string{"int", "char*"})

	// 负例：宏体中的类型名不产元素
	testsupport.AssertDef(t, gc, "FAKE_CLASS", model.Macro)
	testsupport.AssertNoDef(t, gc, "FakeClass")
}

// =============================================================================
// 19. 展示层字段（NamespaceQN / EnclosingQN / TypeQN）
// =============================================================================

// TestCollectorCppDisplayFields 覆盖展示层三字段：
// L1 NamespaceQN（最近外层 namespace）、L2 EnclosingQN（直接词法外层）、
// L2 TypeQN（最外层具名宿主类型）。
func TestCollectorCppDisplayFields(t *testing.T) {
	t.Run("namespace 与嵌套类型", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "namespace")

		// namespace 元素：NamespaceQN 取父 namespace
		testsupport.AssertDisplayFields(t, gc, "outer", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "outer::middle", "outer", "outer", "")
		testsupport.AssertDisplayFields(t, gc, "outer::middle::inner", "outer::middle", "outer::middle", "")
		// namespace 内类型：L1=最近 namespace，L2 宿主=自身
		testsupport.AssertDisplayFields(t, gc, "outer::middle::inner::Deep",
			"outer::middle::inner", "outer::middle::inner", "outer::middle::inner::Deep")
		testsupport.AssertDisplayFields(t, gc, "modern::sub::Modern",
			"modern::sub", "modern::sub", "modern::sub::Modern")
	})

	t.Run("嵌套类与成员", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "class")

		// 顶层类型：TypeQN 取自身
		testsupport.AssertDisplayFields(t, gc, "Outer", "", "", "Outer")
		// 嵌套类型：TypeQN 取最外层具名类型
		testsupport.AssertDisplayFields(t, gc, "Outer::Inner", "", "Outer", "Outer")
		testsupport.AssertDisplayFields(t, gc, "Outer::NestedStruct", "", "Outer", "Outer")
		// 成员：EnclosingQN=直接宿主，TypeQN=最外层
		testsupport.AssertDisplayFields(t, gc, "Outer::Inner::deep", "", "Outer::Inner", "Outer")
		testsupport.AssertDisplayFields(t, gc, "Outer::pub_method()", "", "Outer", "Outer")
		testsupport.AssertDisplayFields(t, gc, "Outer::static_field", "", "Outer", "Outer")
	})

	t.Run("自由函数与全局变量无宿主类型", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "function")

		testsupport.AssertDisplayFields(t, gc, "factorial(int)", "", "", "")
		// 局部变量：EnclosingQN=函数，TypeQN 空
		elem := testsupport.FindDef(t, gc, "factorial(int)")
		if elem.TypeQN != "" {
			t.Errorf("factorial TypeQN = %q, want empty", elem.TypeQN)
		}
		// 函数参数变量：EnclosingQN=函数
		testsupport.AssertDisplayFields(t, gc, "factorial(int)::n", "", "factorial(int)", "")
	})

	t.Run("跨文件类外定义", func(t *testing.T) {
		paths := testsupport.ResolveTree(t, "extractor/cpp/impl_link")
		gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

		// 类外定义在 impl_a.cpp：父类型定义在头文件，TypeQN 仍按 QN 结构推导
		testsupport.AssertDisplayFields(t, gc, "impl::Service::member(int)", "impl", "impl::Service", "impl::Service")
		// 普通自由函数：无宿主类型
		testsupport.AssertDisplayFields(t, gc, "impl::split_a(int)", "impl", "impl", "")
	})

	t.Run("File 元素三字段为空", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "base")
		for _, def := range gc.Definitions() {
			if def.Element.Kind != model.File {
				continue
			}
			if def.Element.NamespaceQN != "" || def.Element.EnclosingQN != "" || def.Element.TypeQN != "" {
				t.Errorf("File %s display fields should be empty, got NS=%q ENC=%q TYPE=%q",
					def.Element.QualifiedName, def.Element.NamespaceQN, def.Element.EnclosingQN, def.Element.TypeQN)
			}
		}
	})
}

// TestCollectorCpp 覆盖 C++ 元素收集：namespace/class/继承/模板/纯虚/访问级别。
func TestCollectorCpp(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/base", "*.cpp", "*.h")
	gc := testsupport.RunCollection(t, "x/cpp/testdata", paths)

	// --- 命名空间层级 ---
	testsupport.AssertDef(t, gc, "app", model.Namespace)
	testsupport.AssertDef(t, gc, "app::core", model.Namespace)

	// --- 类与成员 ---
	testsupport.AssertDef(t, gc, "app::core::Base", model.Class)
	testsupport.AssertDef(t, gc, "app::core::Base::K", model.Field)
	testsupport.AssertDef(t, gc, "app::core::Base::m_val", model.Field)
	// 声明元素（qnPrimary 定义优先，故直接查文件上下文）
	testsupport.AssertDeclInFile(t, gc, "collector/base/basic.cpp", "app::core::Base::run(int)", model.MethodDecl)
	testsupport.AssertDeclInFile(t, gc, "collector/base/basic.cpp", "app::core::Base::helper()", model.MethodDecl)

	// 纯虚函数
	testsupport.AssertMores(t, gc, "app::core::Base::run(int)", constants.FunctionIsPureVirtual, true)
	testsupport.AssertMores(t, gc, "app::core::Base::run(int)", constants.FunctionIsVirtual, true)

	// 访问级别
	testsupport.AssertMores(t, gc, "app::core::Base::K", constants.Visibility, "public")
	testsupport.AssertMores(t, gc, "app::core::Base::m_val", constants.Visibility, "protected")
	testsupport.AssertDeclMores(t, gc, "collector/base/basic.cpp", "app::core::Base::helper()", constants.Visibility, "private")

	// static 字段
	testsupport.AssertMores(t, gc, "app::core::Base::K", constants.FieldIsStatic, true)

	// --- 类外定义（out-of-line）挂到类下：定义优先命中 METHOD ---
	if elem := testsupport.FindDef(t, gc, "app::core::Base::helper()"); elem.Kind != model.Method {
		t.Errorf("Base::helper() should resolve to definition METHOD, got %s", elem.Kind)
	}
	testsupport.AssertDef(t, gc, "app::core::Base::helper_impl", model.Variable)

	// --- 继承 ---
	testsupport.AssertMores(t, gc, "app::Box", constants.ClassSuperClass, []string{"core::Base"})

	// --- 模板 ---
	testsupport.AssertMores(t, gc, "app::Box", constants.TemplateParams, "<typename T>")
	testsupport.AssertDef(t, gc, "app::Box::value", model.Field)
	testsupport.AssertDef(t, gc, "app::Box::run(int)", model.Method)

	// --- enum class ---
	testsupport.AssertDef(t, gc, "app::Scoped", model.Enum)
	testsupport.AssertMores(t, gc, "app::Scoped", constants.EnumIsScoped, true)
	testsupport.AssertDef(t, gc, "app::Scoped::A", model.EnumConstant)

	// --- 普通 struct ---
	testsupport.AssertDef(t, gc, "app::Point3", model.Struct)
	testsupport.AssertDef(t, gc, "app::Point3::x", model.Field)

	// --- 命名空间列表 ---
	fc, ok := gc.FileContext("collector/base/basic.cpp")
	if !ok {
		t.Fatalf("file context not found")
	}
	nfc, ok := fc.(cppctx.NamespaceAware)
	if !ok {
		t.Fatalf("file context should implement cppctx.NamespaceAware")
	}
	ns := nfc.Namespaces()
	if len(ns) != 2 || ns[0] != "app" || ns[1] != "app::core" {
		t.Errorf("Namespaces = %v, want [app app::core]", ns)
	}
}

// TestCollectorCppCrossFileSameQN 跨文件同 QN+Kind 必须共存（C/C++ static/main/合并副本）。
// 回归 D1：全局索引键曾不含文件路径，导致后注册文件的同名定义整体丢失。
func TestCollectorCppCrossFileSameQN(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/dup_files", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	var got []string
	for _, d := range ec.GC.Definitions() {
		if d.Element.Kind == model.Function && d.Element.QualifiedName == "main()" {
			got = append(got, d.Element.Path)
		}
	}
	sort.Strings(got)
	want := []string{
		"collector/cpp/dup_files/a.cpp",
		"collector/cpp/dup_files/b.cpp",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("main() definitions across files = %v, want %v", got, want)
	}
}

// TestCollectorCppModule C++20 module/import：不产伪 VARIABLE，合成模块导入。
func TestCollectorCppModule(t *testing.T) {
	gc := testsupport.CollectCpp(t, "module")

	// 模块声明记到 File 元素，不产元素。
	testsupport.AssertMores(t, gc, "collector/cpp/module/mod.cpp", constants.ModuleName, "demo.core")
	testsupport.AssertMores(t, gc, "collector/cpp/module/mod.cpp", constants.ModuleIsExport, true)
	// 全局模块片段 module; 与私有模块片段 module :private; 记到 File 元素。
	testsupport.AssertMores(t, gc, "collector/cpp/module/mod.cpp", constants.ModuleHasGlobalFragment, true)
	testsupport.AssertMores(t, gc, "collector/cpp/module/mod.cpp", constants.ModuleHasPrivateFragment, true)
	for _, qn := range []string{"module", "import", "vector", "other", "reexport", "private"} {
		testsupport.AssertNoDef(t, gc, qn)
	}

	// 正常声明照常收集。
	testsupport.AssertDef(t, gc, "answer()", model.Function)
}

// TestCollectorCppLinkage extern "C" 链接规范与 inline namespace 元数据。
func TestCollectorCppLinkage(t *testing.T) {
	gc := testsupport.CollectCpp(t, "linkage")

	testsupport.AssertMores(t, gc, "v1", constants.NamespaceIsInline, true)
	testsupport.AssertDef(t, gc, "v1::inline_fn()", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "c_func(int)", constants.Linkage, "C")
	testsupport.AssertMores(t, gc, "c_var", constants.Linkage, "C")
	// extern "C" 不改变作用域：块内变量仍是全局变量。
	testsupport.AssertMores(t, gc, "c_var", constants.VariableIsGlobal, true)
	testsupport.AssertMores(t, gc, "CStruct", constants.Linkage, "C")
	testsupport.AssertMores(t, gc, "c_direct()", constants.Linkage, "C")

	// inline namespace 内的元素不属于 extern "C"。
	elem := testsupport.FindDef(t, gc, "v1::inline_fn()")
	if _, ok := elem.GetMores()[constants.Linkage]; ok {
		t.Errorf("v1::inline_fn should not have linkage")
	}
}

// TestCollectorCppDeclType 完整声明类型 decl_type：保留 cv/指针/引用/数组/函数指针；
// raw_type 仍只保留基类型（供依赖解析）。
func TestCollectorCppDeclType(t *testing.T) {
	gc := testsupport.CollectCpp(t, "decl_type")

	cases := []struct{ qn, decl, raw string }{
		{"dt::plain", "int", "int"},
		{"dt::ptr", "int*", "int"},
		{"dt::cint", "const int", "int"},
		{"dt::cptr", "int* const", "int"},
		{"dt::ref", "int&", "int"},
		{"dt::arr", "int[4]", "int"},
		{"dt::fp", "void (*)(int)", "void"},
		{"dt::multi_a", "int", "int"},
		{"dt::multi_b", "int*", "int"},
		{"dt::multi_c", "int[2]", "int"},
		{"dt::use(int*,const int&,int[])::p", "int*", "int"},
		{"dt::use(int*,const int&,int[])::r", "const int&", "int"},
		{"dt::use(int*,const int&,int[])::arr", "int[]", "int"},
		{"dt::use(int*,const int&,int[])::lp", "int*", "int"},
	}
	for _, c := range cases {
		testsupport.AssertMores(t, gc, c.qn, constants.VariableDeclType, c.decl)
		testsupport.AssertMores(t, gc, c.qn, constants.VariableRawType, c.raw)
	}
	// 字段使用 Field 专属键。
	fieldCases := []struct{ qn, decl, raw string }{
		{"dt::Holder::p", "int*", "int"},
		{"dt::Holder::r", "const int&", "int"},
		{"dt::Holder::arr", "int[3]", "int"},
		{"dt::FpHolder::cb", "void (*)(size_t n)", "void"},
	}
	for _, c := range fieldCases {
		testsupport.AssertMores(t, gc, c.qn, constants.FieldDeclType, c.decl)
		testsupport.AssertMores(t, gc, c.qn, constants.FieldRawType, c.raw)
	}

	// 函数指针字段：结构化标记 + 签名；同时产同名方法槽供间接调用。
	testsupport.AssertMores(t, gc, "dt::FpHolder::cb", constants.FieldIsFunctionPointer, true)
	testsupport.AssertMores(t, gc, "dt::FpHolder::cb", constants.FieldSignature, "void(size_t)")
	testsupport.AssertDef(t, gc, "dt::FpHolder::cb(size_t)", model.Method)

}

// TestCollectorCppReturnDeclType 完整返回类型 return_decl_type：保留声明器中的 * / & / const；
// return_type 仍为基类型（不含声明器限定符）。
func TestCollectorCppReturnDeclType(t *testing.T) {
	gc := testsupport.CollectCpp(t, "decl_type")

	cases := []struct{ qn, decl, base string }{
		{"rt::plain()", "int", "int"},
		{"rt::ptr()", "int*", "int"},
		{"rt::cptr()", "const char*", "char"},
		{"rt::macro_cptr()", "const char*", "char"},
		{"rt::macro_sptr()", "S*", "S"},
		{"rt::ref()", "S&", "S"},
		{"rt::rref()", "S&&", "S"},
		{"rt::cref()", "const S&", "S"},
		{"rt::T::operator S&()", "S&", "S"},
		{"rt::T::operator S*()", "S*", "S"},
		{"rt::T::operator=(const S&)", "S&", "S"},
	}
	for _, c := range cases {
		testsupport.AssertMores(t, gc, c.qn, constants.FunctionReturnDeclType, c.decl)
		testsupport.AssertMores(t, gc, c.qn, constants.FunctionReturnType, c.base)
	}
	// 尾置 decltype 逗号表达式不应把 static_cast 等误解析为函数声明。
	testsupport.AssertDef(t, gc, "rt::handler_test(Handler)", model.FunctionDecl)
	testsupport.AssertNoKind(t, gc, "rt::static_cast", model.FunctionDecl)
}

// cppElementInventory 是 testdata/collector/cpp/<group>/ 下每个元素的完整清单
// （Kind|QN|Path），由逐文件审计确认后固化，用于保证 ELE 提取断言无遗漏。
var cppElementInventory = map[string][]string{
	"base": {
		"CLASS|base_ns::BaseClass|collector/cpp/base/base.h",
		"ENUM_CONSTANT|base_ns::BaseEnum::BE_A|collector/cpp/base/base.h",
		"ENUM_CONSTANT|base_ns::BaseEnum::BE_B|collector/cpp/base/base.h",
		"ENUM_CONSTANT|base_ns::ScopedEnum::SE_A|collector/cpp/base/base.h",
		"ENUM_CONSTANT|base_ns::ScopedEnum::SE_B|collector/cpp/base/base.h",
		"ENUM|base_ns::BaseEnum|collector/cpp/base/base.h",
		"ENUM|base_ns::ScopedEnum|collector/cpp/base/base.h",
		"FIELD|DepType::v|collector/cpp/base/cpp_base_dep.h",
		"FIELD|base_ns::BaseClass::member|collector/cpp/base/base.h",
		"FIELD|base_ns::BaseStruct::field|collector/cpp/base/base.h",
		"FILE|collector/cpp/base/base.cpp|collector/cpp/base/base.cpp",
		"FILE|collector/cpp/base/base.h|collector/cpp/base/base.h",
		"FILE|collector/cpp/base/cpp_base_dep.h|collector/cpp/base/cpp_base_dep.h",
		"FUNCTION_DECL|base_ns::base_func(int)|collector/cpp/base/base.h",
		"FUNCTION|base_ns::base_func(int)|collector/cpp/base/base.cpp",
		"FUNCTION|base_ns::base_lambda_user()|collector/cpp/base/base.cpp",
		"LAMBDA|base_ns::base_lambda_user()::lambda$1|collector/cpp/base/base.cpp",
		"MACRO|BASE_FUNC_MACRO|collector/cpp/base/base.h",
		"MACRO|BASE_MACRO|collector/cpp/base/base.h",
		"MACRO|CPP_BASE_DEP_H|collector/cpp/base/cpp_base_dep.h",
		"MACRO|CPP_BASE_H|collector/cpp/base/base.h",
		"METHOD_DECL|base_ns::BaseClass::BaseClass()|collector/cpp/base/base.h",
		"METHOD_DECL|base_ns::BaseClass::method()|collector/cpp/base/base.h",
		"METHOD|base_ns::BaseClass::BaseClass()|collector/cpp/base/base.cpp",
		"METHOD|base_ns::BaseClass::method()|collector/cpp/base/base.cpp",
		"NAMESPACE|base_ns|collector/cpp/base/base.cpp",
		"NAMESPACE|base_ns|collector/cpp/base/base.h",
		"SCOPE_BLOCK|base_ns::BaseClass::method()::block$1|collector/cpp/base/base.cpp",
		"STRUCT|DepType|collector/cpp/base/cpp_base_dep.h",
		"STRUCT|base_ns::BaseStruct|collector/cpp/base/base.h",
		"TYPE|base_ns::BaseAlias|collector/cpp/base/base.h",
		"TYPE|base_ns::base_ulong_t|collector/cpp/base/base.h",
		"VARIABLE|base_ns::BaseClass::method()::block$1::in_block|collector/cpp/base/base.cpp",
		"VARIABLE|base_ns::BaseClass::method()::local|collector/cpp/base/base.cpp",
		"VARIABLE|base_ns::base_func(int)::a|collector/cpp/base/base.cpp",
		"VARIABLE|base_ns::base_func(int)::sum|collector/cpp/base/base.cpp",
		"VARIABLE|base_ns::base_global|collector/cpp/base/base.cpp",
		"VARIABLE|base_ns::base_global|collector/cpp/base/base.h",
		"VARIABLE|base_ns::base_lambda_user()::lambda$1::x|collector/cpp/base/base.cpp",
		"VARIABLE|base_ns::base_lambda_user()::lam|collector/cpp/base/base.cpp",
	},
	"class": {
		"CLASS|Abstract|collector/cpp/class/cls.cpp",
		"CLASS|FinalClass|collector/cpp/class/cls.cpp",
		"CLASS|FriendClass|collector/cpp/class/cls.cpp",
		"CLASS|FwdOnly::Opaque|collector/cpp/class/cls.cpp",
		"CLASS|FwdOnly|collector/cpp/class/cls.cpp",
		"CLASS|TplFwd|collector/cpp/class/cls.cpp",
		"CLASS|Outer::Inner|collector/cpp/class/cls.cpp",
		"CLASS|Outer::NestedClass|collector/cpp/class/cls.cpp",
		"CLASS|Outer|collector/cpp/class/cls.cpp",
		"CLASS|Outer2::Deferred|collector/cpp/class/cls.cpp",
		"CLASS|Outer2|collector/cpp/class/cls.cpp",
		"CLASS|OuterTpl::Inner|collector/cpp/class/cls.cpp",
		"CLASS|OuterTpl|collector/cpp/class/cls.cpp",
		"ENUM_CONSTANT|Outer::NestedEnum::NE_A|collector/cpp/class/cls.cpp",
		"ENUM_CONSTANT|qi::E::V|collector/cpp/class/cls.cpp",
		"ENUM_CONSTANT|Outer::NestedScoped::NS_A|collector/cpp/class/cls.cpp",
		"ENUM|Outer::NestedEnum|collector/cpp/class/cls.cpp",
		"ENUM|Outer::NestedScoped|collector/cpp/class/cls.cpp",
		"ENUM|qi::E|collector/cpp/class/cls.cpp",
		"FIELD|FinalClass::fv|collector/cpp/class/cls.cpp",
		"FIELD|FriendClass::fc|collector/cpp/class/cls.cpp",
		"FIELD|FwdOnly::ptr|collector/cpp/class/cls.cpp",
		"FIELD|Outer::Inner::deep|collector/cpp/class/cls.cpp",
		"FIELD|Outer::NestedClass::nc|collector/cpp/class/cls.cpp",
		"FIELD|Outer::NestedStruct::ns|collector/cpp/class/cls.cpp",
		"FIELD|Outer2::Deferred::dv|collector/cpp/class/cls.cpp",
		"FIELD|OuterTpl::Inner::iv|collector/cpp/class/cls.cpp",
		"FIELD|QualInit::a|collector/cpp/class/cls.cpp",
		"FIELD|Outer::const_field|collector/cpp/class/cls.cpp",
		"FIELD|Outer::mutable_field|collector/cpp/class/cls.cpp",
		"FIELD|Outer::priv_field|collector/cpp/class/cls.cpp",
		"FIELD|Outer::prot_field|collector/cpp/class/cls.cpp",
		"FIELD|Outer::static_const_field|collector/cpp/class/cls.cpp",
		"FIELD|Outer::static_field|collector/cpp/class/cls.cpp",
		"FIELD|Outer::static_ptr|collector/cpp/class/cls.cpp",
		"FILE|collector/cpp/class/cls.cpp|collector/cpp/class/cls.cpp",
		"FUNCTION_DECL|friend_func(Outer&)|collector/cpp/class/cls.cpp",
		"FUNCTION|friend_func(Outer&)|collector/cpp/class/cls.cpp",
		"METHOD_DECL|Abstract::pure()|collector/cpp/class/cls.cpp",
		"METHOD_DECL|Outer::priv_method()|collector/cpp/class/cls.cpp",
		"METHOD_DECL|Outer::prot_method()|collector/cpp/class/cls.cpp",
		"METHOD_DECL|Outer::pub_method()|collector/cpp/class/cls.cpp",
		"METHOD|Abstract::~Abstract()|collector/cpp/class/cls.cpp",
		"NAMESPACE|qi|collector/cpp/class/cls.cpp",
		"STRUCT|Outer::NestedStruct|collector/cpp/class/cls.cpp",
		"STRUCT|QualInit|collector/cpp/class/cls.cpp",
		"TYPE|Outer::nested_alias_t|collector/cpp/class/cls.cpp",
		"VARIABLE|Outer::static_field|collector/cpp/class/cls.cpp",
		"VARIABLE|Outer::static_ptr|collector/cpp/class/cls.cpp",
		"VARIABLE|friend_func(Outer&)::o|collector/cpp/class/cls.cpp",
	},
	"cond": {
		"FIELD|CondStruct::cv|collector/cpp/cond/cnd.cpp",
		"FILE|collector/cpp/cond/cnd.cpp|collector/cpp/cond/cnd.cpp",
		"FILE|collector/cpp/cond/dead.cpp|collector/cpp/cond/dead.cpp",
		"FILE|collector/cpp/cond/dead_else.cpp|collector/cpp/cond/dead_else.cpp",
		"FILE|collector/cpp/cond/dead_span.cpp|collector/cpp/cond/dead_span.cpp",
		"FILE|collector/cpp/cond/dup.cpp|collector/cpp/cond/dup.cpp",
		"FILE|collector/cpp/cond/nested.cpp|collector/cpp/cond/nested.cpp",
		"FUNCTION_DECL|cond_func()|collector/cpp/cond/cnd.cpp",
		"FUNCTION|deadele::live_branch()|collector/cpp/cond/dead_else.cpp",
		"FUNCTION|deadspan::after()|collector/cpp/cond/dead_span.cpp",
		"FUNCTION|deadspan::before()|collector/cpp/cond/dead_span.cpp",
		"FUNCTION|deadspan::chain()|collector/cpp/cond/dead_span.cpp",
		"FUNCTION|deadzone::live()|collector/cpp/cond/dead.cpp",
		"FUNCTION|dupzone::g()|collector/cpp/cond/dup.cpp",
		"FUNCTION|nested::f_1_1()|collector/cpp/cond/nested.cpp",
		"FUNCTION|nested::f_1_2()|collector/cpp/cond/nested.cpp",
		"FUNCTION|nested::f_2_1()|collector/cpp/cond/nested.cpp",
		"FUNCTION|nested::f_2_2()|collector/cpp/cond/nested.cpp",
		"NAMESPACE|deadele|collector/cpp/cond/dead_else.cpp",
		"NAMESPACE|deadspan|collector/cpp/cond/dead_span.cpp",
		"NAMESPACE|deadzone|collector/cpp/cond/dead.cpp",
		"NAMESPACE|dupzone|collector/cpp/cond/dup.cpp",
		"NAMESPACE|nested|collector/cpp/cond/nested.cpp",
		"STRUCT|CondStruct|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_a|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_b|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_c|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_d1|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_d2|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_d3|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_e1|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_e2|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_nested|collector/cpp/cond/cnd.cpp",
		"VARIABLE|cond_outer_only|collector/cpp/cond/cnd.cpp",
		"VARIABLE|dupzone::g()::x|collector/cpp/cond/dup.cpp",
	},
	"ctor_dtor": {
		"CLASS|Boxed|collector/cpp/ctor_dtor/ctor.cpp",
		"CLASS|Defaulted|collector/cpp/ctor_dtor/ctor.cpp",
		"CLASS|Delegating|collector/cpp/ctor_dtor/ctor.cpp",
		"CLASS|Deleted|collector/cpp/ctor_dtor/ctor.cpp",
		"CLASS|Inline|collector/cpp/ctor_dtor/ctor.cpp",
		"CLASS|Widget|collector/cpp/ctor_dtor/ctor.cpp",
		"FIELD|Boxed::value_|collector/cpp/ctor_dtor/ctor.cpp",
		"FIELD|Delegating::value_|collector/cpp/ctor_dtor/ctor.cpp",
		"FIELD|Inline::a_|collector/cpp/ctor_dtor/ctor.cpp",
		"FIELD|Inline::b_|collector/cpp/ctor_dtor/ctor.cpp",
		"FIELD|Widget::name_|collector/cpp/ctor_dtor/ctor.cpp",
		"FIELD|Widget::value_|collector/cpp/ctor_dtor/ctor.cpp",
		"FILE|collector/cpp/ctor_dtor/ctor.cpp|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Boxed::Boxed()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Boxed::~Boxed()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::Widget()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::Widget(Widget&&)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::Widget(const Widget&)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::Widget(const char*)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::Widget(int)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::Widget(int,int)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::operator=(Widget&&)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::operator=(const Widget&)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD_DECL|Widget::~Widget()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Boxed::Boxed()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Boxed::~Boxed()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Defaulted::Defaulted()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Defaulted::Defaulted(const Defaulted&)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Defaulted::operator=(const Defaulted&)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Defaulted::~Defaulted()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Delegating::Delegating()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Delegating::Delegating(int)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Deleted::Deleted()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Deleted::Deleted(const Deleted&)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Deleted::operator=(const Deleted&)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Inline::Inline()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Inline::~Inline()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Widget::Widget()|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Widget::Widget(int)|collector/cpp/ctor_dtor/ctor.cpp",
		"METHOD|Widget::~Widget()|collector/cpp/ctor_dtor/ctor.cpp",
		"VARIABLE|Delegating::Delegating(int)::v|collector/cpp/ctor_dtor/ctor.cpp",
		"VARIABLE|Widget::Widget(int)::v|collector/cpp/ctor_dtor/ctor.cpp",
	},
	"decl_def": {
		"CLASS|DeclaredClass|collector/cpp/decl_def/decl_def.h",
		"CLASS|FwdClass|collector/cpp/decl_def/decl_def.cpp",
		"CLASS|FwdClass|collector/cpp/decl_def/decl_def.h",
		"ENUM_CONSTANT|FwdEnum::FE_A|collector/cpp/decl_def/decl_def.cpp",
		"ENUM_CONSTANT|FwdEnum::FE_B|collector/cpp/decl_def/decl_def.cpp",
		"ENUM|FwdEnum|collector/cpp/decl_def/decl_def.cpp",
		"ENUM|FwdEnum|collector/cpp/decl_def/decl_def.h",
		"FIELD|DeclaredClass::declared_field|collector/cpp/decl_def/decl_def.h",
		"FIELD|DefinedInHeader::hv|collector/cpp/decl_def/decl_def.h",
		"FIELD|ElabNode::v|collector/cpp/decl_def/elab/elab.h",
		"FIELD|FwdClass::cv|collector/cpp/decl_def/decl_def.cpp",
		"FIELD|FwdStruct::fv|collector/cpp/decl_def/decl_def.cpp",
		"FILE|collector/cpp/decl_def/decl_def.cpp|collector/cpp/decl_def/decl_def.cpp",
		"FILE|collector/cpp/decl_def/decl_def.h|collector/cpp/decl_def/decl_def.h",
		"FILE|collector/cpp/decl_def/elab/elab.cpp|collector/cpp/decl_def/elab/elab.cpp",
		"FILE|collector/cpp/decl_def/elab/elab.h|collector/cpp/decl_def/elab/elab.h",
		"FUNCTION_DECL|header_func(int)|collector/cpp/decl_def/decl_def.h",
		"FUNCTION_DECL|local_proto(int)|collector/cpp/decl_def/decl_def.cpp",
		"FUNCTION_DECL|never_defined(int)|collector/cpp/decl_def/decl_def.cpp",
		"FUNCTION|header_func(int)|collector/cpp/decl_def/decl_def.cpp",
		"FUNCTION|local_proto(int)|collector/cpp/decl_def/decl_def.cpp",
		"MACRO|CPP_DECL_DEF_H|collector/cpp/decl_def/decl_def.h",
		"MACRO|ELAB_H|collector/cpp/decl_def/elab/elab.h",
		"METHOD_DECL|DeclaredClass::declared_method()|collector/cpp/decl_def/decl_def.h",
		"METHOD|DeclaredClass::declared_method()|collector/cpp/decl_def/decl_def.cpp",
		"STRUCT|DefinedInHeader|collector/cpp/decl_def/decl_def.h",
		"STRUCT|ElabNode|collector/cpp/decl_def/elab/elab.h",
		"STRUCT|FwdStruct|collector/cpp/decl_def/decl_def.cpp",
		"STRUCT|FwdStruct|collector/cpp/decl_def/decl_def.h",
		"VARIABLE|elab_shared|collector/cpp/decl_def/elab/elab.cpp",
		"VARIABLE|elab_shared|collector/cpp/decl_def/elab/elab.h",
		"VARIABLE|extern_var|collector/cpp/decl_def/decl_def.cpp",
		"VARIABLE|extern_var|collector/cpp/decl_def/decl_def.h",
		"VARIABLE|header_func(int)::a|collector/cpp/decl_def/decl_def.cpp",
		"VARIABLE|local_proto(int)::a|collector/cpp/decl_def/decl_def.cpp",
	},
	"decl_type": {
		"CLASS|rt::T|collector/cpp/decl_type/return_type.cpp",
		"FIELD|dt::AliasHolder::n|collector/cpp/decl_type/decl_type.cpp",
		"FIELD|dt::FpHolder::cb|collector/cpp/decl_type/decl_type.cpp",
		"FIELD|dt::Holder::arr|collector/cpp/decl_type/decl_type.cpp",
		"FIELD|dt::Holder::p|collector/cpp/decl_type/decl_type.cpp",
		"FIELD|dt::Holder::r|collector/cpp/decl_type/decl_type.cpp",
		"FIELD|rt::S::v|collector/cpp/decl_type/return_type.cpp",
		"FILE|collector/cpp/decl_type/decl_type.cpp|collector/cpp/decl_type/decl_type.cpp",
		"FILE|collector/cpp/decl_type/return_type.cpp|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::cptr()|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::cref()|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::handler_test(Handler)|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::macro_cptr()|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::macro_sptr()|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::plain()|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::ptr()|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::ref()|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION_DECL|rt::rref()|collector/cpp/decl_type/return_type.cpp",
		"FUNCTION|dt::use(int*,const int&,int[])|collector/cpp/decl_type/decl_type.cpp",
		"MACRO|CJSON_PUBLIC|collector/cpp/decl_type/return_type.cpp",
		"METHOD|dt::FpHolder::cb(size_t)|collector/cpp/decl_type/decl_type.cpp",
		"METHOD_DECL|rt::T::operator S&()|collector/cpp/decl_type/return_type.cpp",
		"METHOD_DECL|rt::T::operator S*()|collector/cpp/decl_type/return_type.cpp",
		"METHOD_DECL|rt::T::operator=(const S&)|collector/cpp/decl_type/return_type.cpp",
		"NAMESPACE|dt|collector/cpp/decl_type/decl_type.cpp",
		"NAMESPACE|rt|collector/cpp/decl_type/return_type.cpp",
		"STRUCT|dt::AliasHolder|collector/cpp/decl_type/decl_type.cpp",
		"STRUCT|dt::FpHolder|collector/cpp/decl_type/decl_type.cpp",
		"STRUCT|dt::Holder|collector/cpp/decl_type/decl_type.cpp",
		"STRUCT|rt::S|collector/cpp/decl_type/return_type.cpp",
		"TYPE|dt::dt_count|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::arr|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::cint|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::cptr|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::fp|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::fp_named|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::multi_a|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::multi_b|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::multi_c|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::plain|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::ptr|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::ref|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::use(int*,const int&,int[])::arr|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::use(int*,const int&,int[])::lp|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::use(int*,const int&,int[])::p|collector/cpp/decl_type/decl_type.cpp",
		"VARIABLE|dt::use(int*,const int&,int[])::r|collector/cpp/decl_type/decl_type.cpp",
	},
	"display": {
		"CLASS|lc::Host::methodWithLocal()::LocalClassInMethod|collector/cpp/display/display_local.cpp",
		"ENUM_CONSTANT|CEnum::C_A|collector/cpp/display/display_c.c",
		"ENUM_CONSTANT|CEnum::C_B|collector/cpp/display/display_c.c",
		"ENUM_CONSTANT|lc::Host::methodWithLocal()::LocalEnumInMethod::LE_A|collector/cpp/display/display_local.cpp",
		"ENUM_CONSTANT|ty::PlainE::P_A|collector/cpp/display/display_types.cpp",
		"ENUM_CONSTANT|ty::PlainE::P_B|collector/cpp/display/display_types.cpp",
		"ENUM_CONSTANT|ty::ScopedE::A|collector/cpp/display/display_types.cpp",
		"ENUM_CONSTANT|ty::ScopedE::B|collector/cpp/display/display_types.cpp",
		"ENUM|CEnum|collector/cpp/display/display_c.c",
		"ENUM|lc::Host::methodWithLocal()::LocalEnumInMethod|collector/cpp/display/display_local.cpp",
		"ENUM|ty::PlainE|collector/cpp/display/display_types.cpp",
		"ENUM|ty::ScopedE|collector/cpp/display/display_types.cpp",
		"FIELD|$anon::AnonType::af|collector/cpp/display/display_ns.cpp",
		"FIELD|AnonPoint::tx|collector/cpp/display/display_types.cpp",
		"FIELD|AnonPoint::ty|collector/cpp/display/display_types.cpp",
		"FIELD|CStruct::a|collector/cpp/display/display_c.c",
		"FIELD|CTypedef::x|collector/cpp/display/display_c.c",
		"FIELD|CTypedef::y|collector/cpp/display/display_c.c",
		"FIELD|CUnion::uf|collector/cpp/display/display_c.c",
		"FIELD|CUnion::ui|collector/cpp/display/display_c.c",
		"FIELD|OuterHolder::pair::pair_a|collector/cpp/display/display_types.cpp",
		"FIELD|OuterHolder::pair::pair_b|collector/cpp/display/display_types.cpp",
		"FIELD|OuterHolder::pair|collector/cpp/display/display_types.cpp",
		"FIELD|WithUnion::payload::as_float|collector/cpp/display/display_types.cpp",
		"FIELD|WithUnion::payload::as_int|collector/cpp/display/display_types.cpp",
		"FIELD|WithUnion::payload|collector/cpp/display/display_types.cpp",
		"FIELD|anon_obj::vx|collector/cpp/display/display_types.cpp",
		"FIELD|c_func()::CLocal::l|collector/cpp/display/display_c.c",
		"FIELD|freeFnWithLocal()::LocalInFree::z|collector/cpp/display/display_local.cpp",
		"FIELD|freeFnWithLocal()::block$1::LocalInBlock::w|collector/cpp/display/display_local.cpp",
		"FIELD|lambdaWithLocal()::lambda$1::LocalInLambda::v|collector/cpp/display/display_local.cpp",
		"FIELD|lc::Host::NestedInHost::n|collector/cpp/display/display_local.cpp",
		"FIELD|lc::Host::hf|collector/cpp/display/display_local.cpp",
		"FIELD|lc::Host::methodWithLocal()::LocalClassInMethod::y|collector/cpp/display/display_local.cpp",
		"FIELD|lc::Host::methodWithLocal()::LocalInMethod::x|collector/cpp/display/display_local.cpp",
		"FIELD|localInLocal()::OuterLocal::deepen()::InnerLocal::deep|collector/cpp/display/display_local.cpp",
		"FIELD|misc::Defaulted::value|collector/cpp/display/display_misc.cpp",
		"FIELD|misc::Operated::v|collector/cpp/display/display_misc.cpp",
		"FIELD|ns_inline::v1::InlineType::i|collector/cpp/display/display_ns.cpp",
		"FIELD|ns_modern::ns_sub::ModernType::m|collector/cpp/display/display_ns.cpp",
		"FIELD|ns_outer::ns_middle::ns_inner::DeepType::d|collector/cpp/display/display_ns.cpp",
		"FIELD|ns_reopen::First::a|collector/cpp/display/display_ns.cpp",
		"FIELD|ns_reopen::Second::b|collector/cpp/display/display_ns.cpp",
		"FIELD|ty::Box::Nested::n|collector/cpp/display/display_types.cpp",
		"FIELD|ty::Box::special|collector/cpp/display/display_types.cpp",
		"FIELD|ty::Box::value|collector/cpp/display/display_types.cpp",
		"FIELD|ty::L1::L2::L3::deep|collector/cpp/display/display_types.cpp",
		"FIELD|ty::L1::L2::mid|collector/cpp/display/display_types.cpp",
		"FIELD|ty::L1::top|collector/cpp/display/display_types.cpp",
		"FIELD|ty::U::uf|collector/cpp/display/display_types.cpp",
		"FIELD|ty::U::ui|collector/cpp/display/display_types.cpp",
		"FILE|collector/cpp/display/display_c.c|collector/cpp/display/display_c.c",
		"FILE|collector/cpp/display/display_local.cpp|collector/cpp/display/display_local.cpp",
		"FILE|collector/cpp/display/display_misc.cpp|collector/cpp/display/display_misc.cpp",
		"FILE|collector/cpp/display/display_ns.cpp|collector/cpp/display/display_ns.cpp",
		"FILE|collector/cpp/display/display_outofline.cpp|collector/cpp/display/display_outofline.cpp",
		"FILE|collector/cpp/display/display_outofline.h|collector/cpp/display/display_outofline.h",
		"FILE|collector/cpp/display/display_types.cpp|collector/cpp/display/display_types.cpp",
		"FUNCTION_DECL|globalFreeFn(int)|collector/cpp/display/display_outofline.h",
		"FUNCTION_DECL|misc::c_linkage_fn(int)|collector/cpp/display/display_misc.cpp",
		"FUNCTION_DECL|ool::freeFn(int)|collector/cpp/display/display_outofline.h",
		"FUNCTION|c_func()|collector/cpp/display/display_c.c",
		"FUNCTION|freeFnWithLocal()|collector/cpp/display/display_local.cpp",
		"FUNCTION|globalFreeFn(int)|collector/cpp/display/display_outofline.cpp",
		"FUNCTION|lambdaWithLocal()|collector/cpp/display/display_local.cpp",
		"FUNCTION|localInLocal()|collector/cpp/display/display_local.cpp",
		"FUNCTION|ool::freeFn(int)|collector/cpp/display/display_outofline.cpp",
		"LAMBDA|lambdaWithLocal()::lambda$1|collector/cpp/display/display_local.cpp",
		"MACRO|DISPLAY_OUTOFLINE_H|collector/cpp/display/display_outofline.h",
		"MACRO|DISP_FUNC_MACRO|collector/cpp/display/display_misc.cpp",
		"MACRO|DISP_MACRO|collector/cpp/display/display_misc.cpp",
		"METHOD_DECL|GlobalCls::method(int)|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool::Service::Service()|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool::Service::member(int)|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool::Service::operator=(const Service&)|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool::Service::operator==(const Service&) const|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool::Service::staticMember(int)|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool::Service::~Service()|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool::nested::Inner::innerMethod(int)|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool_no_block::Remote::Remote()|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool_no_block::Remote::method(int)|collector/cpp/display/display_outofline.h",
		"METHOD_DECL|ool_no_block::Remote::~Remote()|collector/cpp/display/display_outofline.h",
		"METHOD|GlobalCls::method(int)|collector/cpp/display/display_outofline.cpp",
		"METHOD|lc::Host::methodWithLocal()|collector/cpp/display/display_local.cpp",
		"METHOD|localInLocal()::OuterLocal::deepen()|collector/cpp/display/display_local.cpp",
		"METHOD|misc::Defaulted::Defaulted()|collector/cpp/display/display_misc.cpp",
		"METHOD|misc::Defaulted::Defaulted(const Defaulted&)|collector/cpp/display/display_misc.cpp",
		"METHOD|misc::Defaulted::~Defaulted()|collector/cpp/display/display_misc.cpp",
		"METHOD|misc::Operated::operator bool() const|collector/cpp/display/display_misc.cpp",
		"METHOD|misc::Operated::operator()(int) const|collector/cpp/display/display_misc.cpp",
		"METHOD|misc::Operated::operator+=(int)|collector/cpp/display/display_misc.cpp",
		"METHOD|ool::Service::Service()|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool::Service::member(int)|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool::Service::operator=(const Service&)|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool::Service::operator==(const Service&) const|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool::Service::staticMember(int)|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool::Service::~Service()|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool::nested::Inner::innerMethod(int)|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool_no_block::Remote::Remote()|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool_no_block::Remote::method(int)|collector/cpp/display/display_outofline.cpp",
		"METHOD|ool_no_block::Remote::~Remote()|collector/cpp/display/display_outofline.cpp",
		"METHOD|ty::Box::get()|collector/cpp/display/display_types.cpp",
		"NAMESPACE|$anon|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|lc|collector/cpp/display/display_local.cpp",
		"NAMESPACE|misc|collector/cpp/display/display_misc.cpp",
		"NAMESPACE|ns_inline::v1|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|ns_inline|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|ns_modern::ns_sub|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|ns_modern|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|ns_outer::ns_middle::ns_inner|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|ns_outer::ns_middle|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|ns_outer|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|ns_reopen|collector/cpp/display/display_ns.cpp",
		"NAMESPACE|ool::nested|collector/cpp/display/display_outofline.cpp",
		"NAMESPACE|ool::nested|collector/cpp/display/display_outofline.h",
		"NAMESPACE|ool_no_block|collector/cpp/display/display_outofline.h",
		"NAMESPACE|ool|collector/cpp/display/display_outofline.cpp",
		"NAMESPACE|ool|collector/cpp/display/display_outofline.h",
		"NAMESPACE|ty|collector/cpp/display/display_types.cpp",
		"SCOPE_BLOCK|freeFnWithLocal()::block$1|collector/cpp/display/display_local.cpp",
		"STRUCT|$anon::AnonType|collector/cpp/display/display_ns.cpp",
		"STRUCT|CStruct|collector/cpp/display/display_c.c",
		"STRUCT|CUnion|collector/cpp/display/display_c.c",
		"STRUCT|GlobalCls|collector/cpp/display/display_outofline.h",
		"STRUCT|OuterHolder|collector/cpp/display/display_types.cpp",
		"STRUCT|WithUnion|collector/cpp/display/display_types.cpp",
		"STRUCT|c_func()::CLocal|collector/cpp/display/display_c.c",
		"STRUCT|freeFnWithLocal()::LocalInFree|collector/cpp/display/display_local.cpp",
		"STRUCT|freeFnWithLocal()::block$1::LocalInBlock|collector/cpp/display/display_local.cpp",
		"STRUCT|lambdaWithLocal()::lambda$1::LocalInLambda|collector/cpp/display/display_local.cpp",
		"STRUCT|lc::Host::NestedInHost|collector/cpp/display/display_local.cpp",
		"STRUCT|lc::Host::methodWithLocal()::LocalInMethod|collector/cpp/display/display_local.cpp",
		"STRUCT|lc::Host|collector/cpp/display/display_local.cpp",
		"STRUCT|localInLocal()::OuterLocal::deepen()::InnerLocal|collector/cpp/display/display_local.cpp",
		"STRUCT|localInLocal()::OuterLocal|collector/cpp/display/display_local.cpp",
		"STRUCT|misc::Defaulted|collector/cpp/display/display_misc.cpp",
		"STRUCT|misc::Operated|collector/cpp/display/display_misc.cpp",
		"STRUCT|ns_inline::v1::InlineType|collector/cpp/display/display_ns.cpp",
		"STRUCT|ns_modern::ns_sub::ModernType|collector/cpp/display/display_ns.cpp",
		"STRUCT|ns_outer::ns_middle::ns_inner::DeepType|collector/cpp/display/display_ns.cpp",
		"STRUCT|ns_reopen::First|collector/cpp/display/display_ns.cpp",
		"STRUCT|ns_reopen::Second|collector/cpp/display/display_ns.cpp",
		"STRUCT|ool::Service|collector/cpp/display/display_outofline.h",
		"STRUCT|ool::nested::Inner|collector/cpp/display/display_outofline.h",
		"STRUCT|ool_no_block::Remote|collector/cpp/display/display_outofline.h",
		"STRUCT|ty::Box::Nested|collector/cpp/display/display_types.cpp",
		"STRUCT|ty::Box|collector/cpp/display/display_types.cpp",
		"STRUCT|ty::L1::L2::L3|collector/cpp/display/display_types.cpp",
		"STRUCT|ty::L1::L2|collector/cpp/display/display_types.cpp",
		"STRUCT|ty::L1|collector/cpp/display/display_types.cpp",
		"STRUCT|ty::U|collector/cpp/display/display_types.cpp",
		"TYPE|AnonPoint|collector/cpp/display/display_types.cpp",
		"TYPE|CTypedef|collector/cpp/display/display_c.c",
		"VARIABLE|$anon::anon_var|collector/cpp/display/display_ns.cpp",
		"VARIABLE|GlobalCls::method(int)::x|collector/cpp/display/display_outofline.cpp",
		"VARIABLE|anon_obj|collector/cpp/display/display_types.cpp",
		"VARIABLE|c_func()::cl|collector/cpp/display/display_c.c",
		"VARIABLE|c_func()::local|collector/cpp/display/display_c.c",
		"VARIABLE|c_global|collector/cpp/display/display_c.c",
		"VARIABLE|c_static|collector/cpp/display/display_c.c",
		"VARIABLE|freeFnWithLocal()::block$1::b|collector/cpp/display/display_local.cpp",
		"VARIABLE|freeFnWithLocal()::l|collector/cpp/display/display_local.cpp",
		"VARIABLE|globalFreeFn(int)::a|collector/cpp/display/display_outofline.cpp",
		"VARIABLE|lambdaWithLocal()::f|collector/cpp/display/display_local.cpp",
		"VARIABLE|lambdaWithLocal()::lambda$1::x|collector/cpp/display/display_local.cpp",
		"VARIABLE|lc::Host::methodWithLocal()::c|collector/cpp/display/display_local.cpp",
		"VARIABLE|lc::Host::methodWithLocal()::l|collector/cpp/display/display_local.cpp",
		"VARIABLE|localInLocal()::OuterLocal::deepen()::i|collector/cpp/display/display_local.cpp",
		"VARIABLE|localInLocal()::o|collector/cpp/display/display_local.cpp",
		"VARIABLE|misc::Operated::operator()(int) const::x|collector/cpp/display/display_misc.cpp",
		"VARIABLE|misc::Operated::operator+=(int)::x|collector/cpp/display/display_misc.cpp",
		"VARIABLE|misc::c_linkage_var|collector/cpp/display/display_misc.cpp",
		"VARIABLE|misc::g_static|collector/cpp/display/display_misc.cpp",
		"VARIABLE|misc::g_var|collector/cpp/display/display_misc.cpp",
		"VARIABLE|misc::multi_a|collector/cpp/display/display_misc.cpp",
		"VARIABLE|misc::multi_b|collector/cpp/display/display_misc.cpp",
		"VARIABLE|misc::multi_ptr|collector/cpp/display/display_misc.cpp",
		"VARIABLE|ool::Service::member(int)::x|collector/cpp/display/display_outofline.cpp",
		"VARIABLE|ool::Service::operator=(const Service&)::o|collector/cpp/display/display_outofline.cpp",
		"VARIABLE|ool::Service::operator==(const Service&) const::o|collector/cpp/display/display_outofline.cpp",
		"VARIABLE|ool::Service::staticMember(int)::x|collector/cpp/display/display_outofline.cpp",
		"VARIABLE|ool::freeFn(int)::a|collector/cpp/display/display_outofline.cpp",
		"VARIABLE|ool::nested::Inner::innerMethod(int)::x|collector/cpp/display/display_outofline.cpp",
		"VARIABLE|ool_no_block::Remote::method(int)::x|collector/cpp/display/display_outofline.cpp",
	},
	"dup_files": {
		"FILE|collector/cpp/dup_files/a.cpp|collector/cpp/dup_files/a.cpp",
		"FILE|collector/cpp/dup_files/b.cpp|collector/cpp/dup_files/b.cpp",
		"FUNCTION|main()|collector/cpp/dup_files/a.cpp",
		"FUNCTION|main()|collector/cpp/dup_files/b.cpp",
	},
	"edge": {
		"CLASS|DupTag2|collector/cpp/edge/edg.cpp",
		"FIELD|AnonPoint::tx|collector/cpp/edge/edg.cpp",
		"FIELD|AnonPoint::ty|collector/cpp/edge/edg.cpp",
		"FIELD|DupTag2::b|collector/cpp/edge/edg.cpp",
		"FIELD|DupTag::a|collector/cpp/edge/edg.cpp",
		"FIELD|RefTarget::rv|collector/cpp/edge/edg.cpp",
		"FIELD|WithAnonUnion::payload::as_float|collector/cpp/edge/edg.cpp",
		"FIELD|WithAnonUnion::payload::as_int|collector/cpp/edge/edg.cpp",
		"FIELD|WithAnonUnion::payload|collector/cpp/edge/edg.cpp",
		"FIELD|anon_obj::vx|collector/cpp/edge/edg.cpp",
		"FILE|collector/cpp/edge/edg.cpp|collector/cpp/edge/edg.cpp",
		"FUNCTION_DECL|declared_only(int)|collector/cpp/edge/edg.cpp",
		"FUNCTION_DECL|unnamed_params(int,char*)|collector/cpp/edge/edg.cpp",
		"FUNCTION|dup_fn(int)|collector/cpp/edge/edg.cpp",
		"FUNCTION|dup_fn(int,int)|collector/cpp/edge/edg.cpp",
		"FUNCTION|empty_fn()|collector/cpp/edge/edg.cpp",
		"FUNCTION|use_ref()|collector/cpp/edge/edg.cpp",
		"MACRO|FAKE_CLASS|collector/cpp/edge/edg.cpp",
		"NAMESPACE|dup_ns|collector/cpp/edge/edg.cpp",
		"STRUCT|DupTag|collector/cpp/edge/edg.cpp",
		"STRUCT|EmptyStruct|collector/cpp/edge/edg.cpp",
		"STRUCT|FwdOnly|collector/cpp/edge/edg.cpp",
		"STRUCT|RefTarget|collector/cpp/edge/edg.cpp",
		"STRUCT|WithAnonUnion|collector/cpp/edge/edg.cpp",
		"TYPE|AnonPoint|collector/cpp/edge/edg.cpp",
		"VARIABLE|anon_obj|collector/cpp/edge/edg.cpp",
		"VARIABLE|dup_fn(int)::a|collector/cpp/edge/edg.cpp",
		"VARIABLE|dup_fn(int,int)::a|collector/cpp/edge/edg.cpp",
		"VARIABLE|dup_fn(int,int)::b|collector/cpp/edge/edg.cpp",
		"VARIABLE|dup_ns::dup_var|collector/cpp/edge/edg.cpp",
		"VARIABLE|dup_var2|collector/cpp/edge/edg.cpp",
		"VARIABLE|dup_var|collector/cpp/edge/edg.cpp",
		"VARIABLE|use_ref()::local|collector/cpp/edge/edg.cpp",
		"VARIABLE|use_ref()::ptr|collector/cpp/edge/edg.cpp",
	},
	"enum": {
		"ENUM_CONSTANT|ANON_TYPED_A|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|ANON_TYPED_B|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|ANON_X|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|ANON_Y|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|COLOR::C_GREEN|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|COLOR::C_RED|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Color::BLUE|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Color::GREEN|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Color::RED|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Flags::F_ALL|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Flags::F_NONE|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Flags::F_READ|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Flags::F_WRITE|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|FwdEnum::FE_A|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|FwdEnum::FE_B|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Scoped::SA|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Scoped::SB|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Scoped::SC|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Small::MAX|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Small::MIN|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Tiny::T_NEG|collector/cpp/enum/en.cpp",
		"ENUM_CONSTANT|Tiny::T_POS|collector/cpp/enum/en.cpp",
		"ENUM|COLOR|collector/cpp/enum/en.cpp",
		"ENUM|Color|collector/cpp/enum/en.cpp",
		"ENUM|Flags|collector/cpp/enum/en.cpp",
		"ENUM|FwdEnum|collector/cpp/enum/en.cpp",
		"ENUM|Scoped|collector/cpp/enum/en.cpp",
		"ENUM|Small|collector/cpp/enum/en.cpp",
		"ENUM|Tiny|collector/cpp/enum/en.cpp",
		"FILE|collector/cpp/enum/en.cpp|collector/cpp/enum/en.cpp",
		"VARIABLE|current_color|collector/cpp/enum/en.cpp",
		"VARIABLE|current_scoped|collector/cpp/enum/en.cpp",
	},
	"function": {
		"FILE|collector/cpp/function/fn.cpp|collector/cpp/function/fn.cpp",
		"FUNCTION_DECL|c_linkage_fn()|collector/cpp/function/fn.cpp",
		"FUNCTION|cx(int)|collector/cpp/function/fn.cpp",
		"FUNCTION|factorial(int)|collector/cpp/function/fn.cpp",
		"FUNCTION|inline_fn()|collector/cpp/function/fn.cpp",
		"FUNCTION|no_args()|collector/cpp/function/fn.cpp",
		"FUNCTION|noex()|collector/cpp/function/fn.cpp",
		"FUNCTION|noex_cond()|collector/cpp/function/fn.cpp",
		"FUNCTION|overloaded(double)|collector/cpp/function/fn.cpp",
		"FUNCTION|overloaded(int)|collector/cpp/function/fn.cpp",
		"FUNCTION|overloaded(int,int)|collector/cpp/function/fn.cpp",
		"FUNCTION|ptr_ret()|collector/cpp/function/fn.cpp",
		"FUNCTION|ref_ret()|collector/cpp/function/fn.cpp",
		"FUNCTION|static_fn()|collector/cpp/function/fn.cpp",
		"FUNCTION|trailing(int)|collector/cpp/function/fn.cpp",
		"FUNCTION|varargs(const char*,...)|collector/cpp/function/fn.cpp",
		"FUNCTION|void_args()|collector/cpp/function/fn.cpp",
		"FUNCTION|with_defaults(int,int,int)|collector/cpp/function/fn.cpp",
		"VARIABLE|c_linkage_var|collector/cpp/function/fn.cpp",
		"VARIABLE|cx(int)::v|collector/cpp/function/fn.cpp",
		"VARIABLE|factorial(int)::n|collector/cpp/function/fn.cpp",
		"VARIABLE|overloaded(double)::a|collector/cpp/function/fn.cpp",
		"VARIABLE|overloaded(int)::a|collector/cpp/function/fn.cpp",
		"VARIABLE|overloaded(int,int)::a|collector/cpp/function/fn.cpp",
		"VARIABLE|overloaded(int,int)::b|collector/cpp/function/fn.cpp",
		"VARIABLE|ref_ret()::v|collector/cpp/function/fn.cpp",
		"VARIABLE|trailing(int)::v|collector/cpp/function/fn.cpp",
		"VARIABLE|varargs(const char*,...)::fmt|collector/cpp/function/fn.cpp",
		"VARIABLE|with_defaults(int,int,int)::a|collector/cpp/function/fn.cpp",
		"VARIABLE|with_defaults(int,int,int)::b|collector/cpp/function/fn.cpp",
		"VARIABLE|with_defaults(int,int,int)::c|collector/cpp/function/fn.cpp",
	},
	"inherit": {
		"FIELD|BaseA::a|collector/cpp/inherit/inh.cpp",
		"FIELD|BaseB::b|collector/cpp/inherit/inh.cpp",
		"FIELD|BaseC::c|collector/cpp/inherit/inh.cpp",
		"FIELD|Diamond::d|collector/cpp/inherit/inh.cpp",
		"FIELD|Multi::m|collector/cpp/inherit/inh.cpp",
		"FIELD|PrivDerived::p|collector/cpp/inherit/inh.cpp",
		"FIELD|ProtDerived::q|collector/cpp/inherit/inh.cpp",
		"FIELD|Rich::rich_field|collector/cpp/inherit/inh.cpp",
		"FIELD|Single::s|collector/cpp/inherit/inh.cpp",
		"FIELD|VLeft::l|collector/cpp/inherit/inh.cpp",
		"FIELD|VRight::r|collector/cpp/inherit/inh.cpp",
		"FILE|collector/cpp/inherit/inh.cpp|collector/cpp/inherit/inh.cpp",
		"METHOD_DECL|BaseA::fa()|collector/cpp/inherit/inh.cpp",
		"METHOD_DECL|BaseB::fb()|collector/cpp/inherit/inh.cpp",
		"METHOD_DECL|FinalDerived::fb()|collector/cpp/inherit/inh.cpp",
		"METHOD_DECL|Overrider::extra()|collector/cpp/inherit/inh.cpp",
		"METHOD_DECL|Overrider::fa()|collector/cpp/inherit/inh.cpp",
		"METHOD_DECL|Rich::rich_method()|collector/cpp/inherit/inh.cpp",
		"METHOD|BaseA::~BaseA()|collector/cpp/inherit/inh.cpp",
		"STRUCT|BaseA|collector/cpp/inherit/inh.cpp",
		"STRUCT|BaseB|collector/cpp/inherit/inh.cpp",
		"STRUCT|BaseC|collector/cpp/inherit/inh.cpp",
		"STRUCT|Diamond|collector/cpp/inherit/inh.cpp",
		"STRUCT|FinalDerived|collector/cpp/inherit/inh.cpp",
		"STRUCT|Multi|collector/cpp/inherit/inh.cpp",
		"STRUCT|Overrider|collector/cpp/inherit/inh.cpp",
		"STRUCT|PrivDerived|collector/cpp/inherit/inh.cpp",
		"STRUCT|ProtDerived|collector/cpp/inherit/inh.cpp",
		"STRUCT|Rich|collector/cpp/inherit/inh.cpp",
		"STRUCT|Single|collector/cpp/inherit/inh.cpp",
		"STRUCT|VLeft|collector/cpp/inherit/inh.cpp",
		"STRUCT|VRight|collector/cpp/inherit/inh.cpp",
	},
	"lambda": {
		"FIELD|Holder::fn_field|collector/cpp/lambda/lam.cpp",
		"FILE|collector/cpp/lambda/lam.cpp|collector/cpp/lambda/lam.cpp",
		"FUNCTION|lambda_user()|collector/cpp/lambda/lam.cpp",
		"FUNCTION|make_adder(int)|collector/cpp/lambda/lam.cpp",
		"LAMBDA|Holder::lambda$1|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$10|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$11|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$1|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$2|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$3|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$4|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$5|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$6|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$7|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$8|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$9::lambda$1|collector/cpp/lambda/lam.cpp",
		"LAMBDA|lambda_user()::lambda$9|collector/cpp/lambda/lam.cpp",
		"LAMBDA|make_adder(int)::lambda$1|collector/cpp/lambda/lam.cpp",
		"METHOD|Holder::fn_field(int)|collector/cpp/lambda/lam.cpp",
		"STRUCT|Holder|collector/cpp/lambda/lam.cpp",
		"VARIABLE|Holder::lambda$1::x|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::all_ref|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::all_val|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::by_ref|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::by_val|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::call_with|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::generic_pack|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::generic|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::immediate|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$10::cb|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$10::v|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$11::x|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$1::x|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$2::x|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$3::x|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$4::x|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$5::x|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$6::x|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$7::a|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$7::b|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$8::xs|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::lambda$9::inner_lam|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::mut|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::no_cap|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::other|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::outer_lam|collector/cpp/lambda/lam.cpp",
		"VARIABLE|lambda_user()::outer|collector/cpp/lambda/lam.cpp",
		"VARIABLE|make_adder(int)::base|collector/cpp/lambda/lam.cpp",
		"VARIABLE|make_adder(int)::lambda$1::x|collector/cpp/lambda/lam.cpp",
	},
	"linkage": {
		"FIELD|CStruct::v|collector/cpp/linkage/link.cpp",
		"FIELD|v1::InlineType::x|collector/cpp/linkage/link.cpp",
		"FILE|collector/cpp/linkage/link.cpp|collector/cpp/linkage/link.cpp",
		"FUNCTION_DECL|c_direct()|collector/cpp/linkage/link.cpp",
		"FUNCTION_DECL|c_func(int)|collector/cpp/linkage/link.cpp",
		"FUNCTION_DECL|v1::inline_fn()|collector/cpp/linkage/link.cpp",
		"NAMESPACE|v1|collector/cpp/linkage/link.cpp",
		"STRUCT|CStruct|collector/cpp/linkage/link.cpp",
		"STRUCT|v1::InlineType|collector/cpp/linkage/link.cpp",
		"VARIABLE|c_var|collector/cpp/linkage/link.cpp",
	},
	"macro": {
		"FILE|collector/cpp/macro/mac.cpp|collector/cpp/macro/mac.cpp",
		"FUNCTION|macro_in_func()|collector/cpp/macro/mac.cpp",
		"FUNCTION|use_macros()|collector/cpp/macro/mac.cpp",
		"MACRO|ADD_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|CAT_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|COMMENTED_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|EMPTY_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|FEATURE_VAL$2|collector/cpp/macro/mac.cpp",
		"MACRO|FEATURE_VAL|collector/cpp/macro/mac.cpp",
		"MACRO|FUNC_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|FUNC_SCOPED_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|MULTI_LINE|collector/cpp/macro/mac.cpp",
		"MACRO|NS_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|OBJ_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|STR_MACRO|collector/cpp/macro/mac.cpp",
		"MACRO|VAR_MACRO|collector/cpp/macro/mac.cpp",
		"NAMESPACE|macro_ns|collector/cpp/macro/mac.cpp",
		"VARIABLE|use_macros()::v|collector/cpp/macro/mac.cpp",
	},
	"module": {
		"FILE|collector/cpp/module/mod.cpp|collector/cpp/module/mod.cpp",
		"FUNCTION|answer()|collector/cpp/module/mod.cpp",
	},
	"namespace": {
		"FIELD|$anon::AnonStruct::a|collector/cpp/namespace/ns.cpp",
		"FIELD|modern::sub::Modern::m|collector/cpp/namespace/ns.cpp",
		"FIELD|outer::middle::inner::Deep::d|collector/cpp/namespace/ns.cpp",
		"FIELD|reopen_ns::R1::a|collector/cpp/namespace/ns.cpp",
		"FIELD|reopen_ns::R2::b|collector/cpp/namespace/ns.cpp",
		"FILE|collector/cpp/namespace/ns.cpp|collector/cpp/namespace/ns.cpp",
		"FUNCTION|use_all()|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|$anon|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|inl::v1|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|inl|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|modern::sub|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|modern|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|outer::middle::inner|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|outer::middle|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|outer|collector/cpp/namespace/ns.cpp",
		"NAMESPACE|reopen_ns|collector/cpp/namespace/ns.cpp",
		"STRUCT|$anon::AnonStruct|collector/cpp/namespace/ns.cpp",
		"STRUCT|modern::sub::Modern|collector/cpp/namespace/ns.cpp",
		"STRUCT|outer::middle::inner::Deep|collector/cpp/namespace/ns.cpp",
		"STRUCT|reopen_ns::R1|collector/cpp/namespace/ns.cpp",
		"STRUCT|reopen_ns::R2|collector/cpp/namespace/ns.cpp",
		"VARIABLE|$anon::anon_var|collector/cpp/namespace/ns.cpp",
		"VARIABLE|inl::v1::inline_var|collector/cpp/namespace/ns.cpp",
		"VARIABLE|use_all()::d|collector/cpp/namespace/ns.cpp",
		"VARIABLE|use_all()::e|collector/cpp/namespace/ns.cpp",
	},
	"operator": {
		"CLASS|Num|collector/cpp/operator/op.cpp",
		"FIELD|Num::v_|collector/cpp/operator/op.cpp",
		"FILE|collector/cpp/operator/op.cpp|collector/cpp/operator/op.cpp",
		"FUNCTION_DECL|operator+(int,const Num&)|collector/cpp/operator/op.cpp",
		"FUNCTION_DECL|operator>(const Num&,const Num&)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator bool() const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator delete(void*)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator int() const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator new(unsigned long)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator!() const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator!=(const Num&) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator&(const Num&) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator()()|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator()(int,int)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator*(int) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator+(const Num&) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator++()|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator++(int)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator+=(const Num&)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator-(const Num&) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator--()|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator--(int)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator<(const Num&) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator<=(const Num&) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator=(Num&&)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator=(const Num&)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator==(const Num&) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator[](int) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator[](int)|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator|(const Num&) const|collector/cpp/operator/op.cpp",
		"METHOD_DECL|Num::operator~() const|collector/cpp/operator/op.cpp",
		"METHOD|Num::Num()|collector/cpp/operator/op.cpp",
		"METHOD|Num::Num(int)|collector/cpp/operator/op.cpp",
		"VARIABLE|Num::Num(int)::v|collector/cpp/operator/op.cpp",
	},
	"param": {
		"ENUM_CONSTANT|PEnum::PE_A|collector/cpp/param/prm.cpp",
		"ENUM|PEnum|collector/cpp/param/prm.cpp",
		"FIELD|Blob::v|collector/cpp/param/signature.cpp",
		"FIELD|PStruct::v|collector/cpp/param/prm.cpp",
		"FILE|collector/cpp/param/prm.cpp|collector/cpp/param/prm.cpp",
		"FILE|collector/cpp/param/signature.cpp|collector/cpp/param/signature.cpp",
		"FUNCTION|by_array(int[],int[],int[][])|collector/cpp/param/prm.cpp",
		"FUNCTION|by_const(const int,const int*,int*,const int&)|collector/cpp/param/prm.cpp",
		"FUNCTION|by_default(int,int,const char*)|collector/cpp/param/prm.cpp",
		"FUNCTION|by_funcptr(int (*),void (*))|collector/cpp/param/prm.cpp",
		"FUNCTION|by_pointer(int*,int**,char***)|collector/cpp/param/prm.cpp",
		"FUNCTION|by_ref(int&,const int&,int&&)|collector/cpp/param/prm.cpp",
		"FUNCTION|by_template(T,T*,T&)|collector/cpp/param/prm.cpp",
		"FUNCTION|by_unnamed(int,double,int*)|collector/cpp/param/prm.cpp",
		"FUNCTION|by_user_type(PStruct,PEnum,PStruct*)|collector/cpp/param/prm.cpp",
		"FUNCTION|by_value(int,double,char)|collector/cpp/param/prm.cpp",
		"FUNCTION|by_variadic(int,...)|collector/cpp/param/prm.cpp",
		"FUNCTION|dep_param(Blob::value_type)|collector/cpp/param/signature.cpp",
		"FUNCTION|dup_sig$2(int,int)|collector/cpp/param/signature.cpp",
		"FUNCTION|dup_sig(int,int)|collector/cpp/param/signature.cpp",
		"FUNCTION|nested_tpl(std::map)|collector/cpp/param/signature.cpp",
		"FUNCTION|spacing(const char*,unsigned int,const Blob&)|collector/cpp/param/signature.cpp",
		"FUNCTION|tpl_array(Blob[],Blob*[])|collector/cpp/param/signature.cpp",
		"FUNCTION|tpl_param(const Blob&,Blob*,Blob&&)|collector/cpp/param/signature.cpp",
		"STRUCT|Blob|collector/cpp/param/signature.cpp",
		"STRUCT|PStruct|collector/cpp/param/prm.cpp",
		"VARIABLE|by_array(int[],int[],int[][])::arr2|collector/cpp/param/prm.cpp",
		"VARIABLE|by_array(int[],int[],int[][])::arr3|collector/cpp/param/prm.cpp",
		"VARIABLE|by_array(int[],int[],int[][])::arr|collector/cpp/param/prm.cpp",
		"VARIABLE|by_const(const int,const int*,int*,const int&)::a|collector/cpp/param/prm.cpp",
		"VARIABLE|by_const(const int,const int*,int*,const int&)::cp|collector/cpp/param/prm.cpp",
		"VARIABLE|by_const(const int,const int*,int*,const int&)::p|collector/cpp/param/prm.cpp",
		"VARIABLE|by_const(const int,const int*,int*,const int&)::r|collector/cpp/param/prm.cpp",
		"VARIABLE|by_default(int,int,const char*)::a|collector/cpp/param/prm.cpp",
		"VARIABLE|by_default(int,int,const char*)::b|collector/cpp/param/prm.cpp",
		"VARIABLE|by_default(int,int,const char*)::s|collector/cpp/param/prm.cpp",
		"VARIABLE|by_funcptr(int (*),void (*))::cb2|collector/cpp/param/prm.cpp",
		"VARIABLE|by_funcptr(int (*),void (*))::cb|collector/cpp/param/prm.cpp",
		"VARIABLE|by_pointer(int*,int**,char***)::ppp|collector/cpp/param/prm.cpp",
		"VARIABLE|by_pointer(int*,int**,char***)::pp|collector/cpp/param/prm.cpp",
		"VARIABLE|by_pointer(int*,int**,char***)::p|collector/cpp/param/prm.cpp",
		"VARIABLE|by_ref(int&,const int&,int&&)::cr|collector/cpp/param/prm.cpp",
		"VARIABLE|by_ref(int&,const int&,int&&)::rr|collector/cpp/param/prm.cpp",
		"VARIABLE|by_ref(int&,const int&,int&&)::r|collector/cpp/param/prm.cpp",
		"VARIABLE|by_template(T,T*,T&)::pv|collector/cpp/param/prm.cpp",
		"VARIABLE|by_template(T,T*,T&)::rv|collector/cpp/param/prm.cpp",
		"VARIABLE|by_template(T,T*,T&)::v|collector/cpp/param/prm.cpp",
		"VARIABLE|by_user_type(PStruct,PEnum,PStruct*)::e|collector/cpp/param/prm.cpp",
		"VARIABLE|by_user_type(PStruct,PEnum,PStruct*)::ps|collector/cpp/param/prm.cpp",
		"VARIABLE|by_user_type(PStruct,PEnum,PStruct*)::s|collector/cpp/param/prm.cpp",
		"VARIABLE|by_value(int,double,char)::a|collector/cpp/param/prm.cpp",
		"VARIABLE|by_value(int,double,char)::b|collector/cpp/param/prm.cpp",
		"VARIABLE|by_value(int,double,char)::c|collector/cpp/param/prm.cpp",
		"VARIABLE|by_variadic(int,...)::first|collector/cpp/param/prm.cpp",
		"VARIABLE|dep_param(Blob::value_type)::v|collector/cpp/param/signature.cpp",
		"VARIABLE|dup_sig$2(int,int)::a|collector/cpp/param/signature.cpp",
		"VARIABLE|dup_sig$2(int,int)::b|collector/cpp/param/signature.cpp",
		"VARIABLE|dup_sig(int,int)::a|collector/cpp/param/signature.cpp",
		"VARIABLE|dup_sig(int,int)::b|collector/cpp/param/signature.cpp",
		"VARIABLE|nested_tpl(std::map)::m|collector/cpp/param/signature.cpp",
		"VARIABLE|spacing(const char*,unsigned int,const Blob&)::b|collector/cpp/param/signature.cpp",
		"VARIABLE|spacing(const char*,unsigned int,const Blob&)::n|collector/cpp/param/signature.cpp",
		"VARIABLE|spacing(const char*,unsigned int,const Blob&)::s|collector/cpp/param/signature.cpp",
		"VARIABLE|tpl_array(Blob[],Blob*[])::arr|collector/cpp/param/signature.cpp",
		"VARIABLE|tpl_array(Blob[],Blob*[])::ptrs|collector/cpp/param/signature.cpp",
		"VARIABLE|tpl_param(const Blob&,Blob*,Blob&&)::b|collector/cpp/param/signature.cpp",
		"VARIABLE|tpl_param(const Blob&,Blob*,Blob&&)::pb|collector/cpp/param/signature.cpp",
		"VARIABLE|tpl_param(const Blob&,Blob*,Blob&&)::rb|collector/cpp/param/signature.cpp",
	},
	"scope": {
		"CLASS|scope_user(int)::LocalClass|collector/cpp/scope/scp.cpp",
		"ENUM_CONSTANT|scope_user(int)::LocalEnum::LE_A|collector/cpp/scope/scp.cpp",
		"ENUM|scope_user(int)::LocalEnum|collector/cpp/scope/scp.cpp",
		"FIELD|scope_user(int)::LocalClass::lc|collector/cpp/scope/scp.cpp",
		"FIELD|scope_user(int)::LocalStruct::lv|collector/cpp/scope/scp.cpp",
		"FILE|collector/cpp/scope/scp.cpp|collector/cpp/scope/scp.cpp",
		"FUNCTION|ctrl_scope(int)|collector/cpp/scope/scp.cpp",
		"FUNCTION|scope_user(int)|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$1|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$2|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$3|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$4|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$5|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$6|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$7|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$8|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|ctrl_scope(int)::block$9|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$10|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$11::block$1|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$11|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$12|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$13|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$1|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$2|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$3|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$4|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$5|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$6|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$7|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$8::block$1|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$8::block$2|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$8|collector/cpp/scope/scp.cpp",
		"SCOPE_BLOCK|scope_user(int)::block$9|collector/cpp/scope/scp.cpp",
		"STRUCT|scope_user(int)::LocalStruct|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$1::a|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$1::x|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$2::b|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$3::c|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$3::x|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$4::d|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$5::e|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$5::i|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$6::f|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$6::i|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$7::g|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$8::h|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$8::q|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$9::k|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::block$9::q|collector/cpp/scope/scp.cpp",
		"VARIABLE|ctrl_scope(int)::n|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::arr|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$10::in_catch|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$11::block$1::inner_block|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$11::outer_block|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$12::dup_name|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$13::dup_name|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$1::in_bare|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$2::in_if|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$3::in_else|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$4::in_for|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$4::i|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$5::in_range|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$5::v|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$6::in_while|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$7::in_do|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$8::block$1::in_case|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$8::block$2::in_default|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::block$9::in_try|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::fn_level|collector/cpp/scope/scp.cpp",
		"VARIABLE|scope_user(int)::n|collector/cpp/scope/scp.cpp",
	},
	"template": {
		"FIELD|Box::int_value|collector/cpp/template/tpl.cpp",
		"FIELD|Box::ptr_value|collector/cpp/template/tpl.cpp",
		"FIELD|Box::value|collector/cpp/template/tpl.cpp",
		"FIELD|Holder::inner|collector/cpp/template/tpl.cpp",
		"FIELD|Map::key|collector/cpp/template/tpl.cpp",
		"FIELD|Map::val|collector/cpp/template/tpl.cpp",
		"FIELD|Tuple::size|collector/cpp/template/tpl.cpp",
		"FILE|collector/cpp/template/tpl.cpp|collector/cpp/template/tpl.cpp",
		"FUNCTION|constrained_func(T)|collector/cpp/template/tpl.cpp",
		"FUNCTION|count_args(Ts...)|collector/cpp/template/tpl.cpp",
		"FUNCTION|explicit_inst_fn(const T&)|collector/cpp/template/tpl.cpp",
		"FUNCTION|identity(T)|collector/cpp/template/tpl.cpp",
		"FUNCTION|identity(int)|collector/cpp/template/tpl.cpp",
		"METHOD_DECL|Box::put(T)|collector/cpp/template/tpl.cpp",
		"METHOD|Box::put(T)|collector/cpp/template/tpl.cpp",
		"STRUCT|Box|collector/cpp/template/tpl.cpp",
		"STRUCT|Holder|collector/cpp/template/tpl.cpp",
		"STRUCT|Map|collector/cpp/template/tpl.cpp",
		"STRUCT|Tuple|collector/cpp/template/tpl.cpp",
		"TYPE|BoxAlias|collector/cpp/template/tpl.cpp",
		"TYPE|Small|collector/cpp/template/tpl.cpp",
		"VARIABLE|Box::put(T)::v|collector/cpp/template/tpl.cpp",
		"VARIABLE|box_int_var|collector/cpp/template/tpl.cpp",
		"VARIABLE|constrained_func(T)::v|collector/cpp/template/tpl.cpp",
		"VARIABLE|count_args(Ts...)::args|collector/cpp/template/tpl.cpp",
		"VARIABLE|explicit_inst_fn(const T&)::explicit_inst_arg|collector/cpp/template/tpl.cpp",
		"VARIABLE|identity(T)::v|collector/cpp/template/tpl.cpp",
		"VARIABLE|identity(int)::v|collector/cpp/template/tpl.cpp",
	},
	"typedef_using": {
		"FIELD|Named::n|collector/cpp/typedef_using/td.cpp",
		"FIELD|Point::x|collector/cpp/typedef_using/td.cpp",
		"FIELD|Point::y|collector/cpp/typedef_using/td.cpp",
		"FIELD|TagSame::n|collector/cpp/typedef_using/td.cpp",
		"FILE|collector/cpp/typedef_using/td.cpp|collector/cpp/typedef_using/td.cpp",
		"STRUCT|Named|collector/cpp/typedef_using/td.cpp",
		"STRUCT|TagSame|collector/cpp/typedef_using/td.cpp",
		"TYPE|Callback|collector/cpp/typedef_using/td.cpp",
		"TYPE|NamedAlias|collector/cpp/typedef_using/td.cpp",
		"TYPE|Named_t|collector/cpp/typedef_using/td.cpp",
		"TYPE|PTI3|collector/cpp/typedef_using/td.cpp",
		"TYPE|Point|collector/cpp/typedef_using/td.cpp",
		"TYPE|TI1|collector/cpp/typedef_using/td.cpp",
		"TYPE|TI2|collector/cpp/typedef_using/td.cpp",
		"TYPE|TagSame|collector/cpp/typedef_using/td.cpp",
		"TYPE|UIntPtr|collector/cpp/typedef_using/td.cpp",
		"TYPE|UInt|collector/cpp/typedef_using/td.cpp",
		"TYPE|Vec|collector/cpp/typedef_using/td.cpp",
		"TYPE|callback_t|collector/cpp/typedef_using/td.cpp",
		"TYPE|int_arr_t|collector/cpp/typedef_using/td.cpp",
		"TYPE|int_ptr_t|collector/cpp/typedef_using/td.cpp",
		"TYPE|int_ref_t|collector/cpp/typedef_using/td.cpp",
		"TYPE|my_int|collector/cpp/typedef_using/td.cpp",
		"TYPE|my_ulong_t|collector/cpp/typedef_using/td.cpp",
		"TYPE|ulong_t|collector/cpp/typedef_using/td.cpp",
		"TYPE|void_cb_t|collector/cpp/typedef_using/td.cpp",
		"VARIABLE|g_cb|collector/cpp/typedef_using/td.cpp",
		"VARIABLE|g_myint|collector/cpp/typedef_using/td.cpp",
		"VARIABLE|g_ptr|collector/cpp/typedef_using/td.cpp",
		"VARIABLE|g_uint|collector/cpp/typedef_using/td.cpp",
		"VARIABLE|g_ulong|collector/cpp/typedef_using/td.cpp",
	},
	"variable": {
		"FILE|collector/cpp/variable/var.cpp|collector/cpp/variable/var.cpp",
		"FUNCTION_DECL|make_value(int)|collector/cpp/variable/var.cpp",
		"FUNCTION|var_user(int)|collector/cpp/variable/var.cpp",
		"METHOD_DECL|Holder::Holder(T*)|collector/cpp/variable/var.cpp",
		"METHOD_DECL|MultiHolder::MultiHolder(int,int)|collector/cpp/variable/var.cpp",
		"FUNCTION|multi_user(int,int)|collector/cpp/variable/var.cpp",
		"STRUCT|MultiHolder|collector/cpp/variable/var.cpp",
		"VARIABLE|multi_user(int,int)::a|collector/cpp/variable/var.cpp",
		"VARIABLE|multi_user(int,int)::b|collector/cpp/variable/var.cpp",
		"VARIABLE|multi_user(int,int)::mh|collector/cpp/variable/var.cpp",
		"METHOD_DECL|SingleHolder::SingleHolder(int)|collector/cpp/variable/var.cpp",
		"FUNCTION|single_user(int)|collector/cpp/variable/var.cpp",
		"STRUCT|SingleHolder|collector/cpp/variable/var.cpp",
		"VARIABLE|single_user(int)::count|collector/cpp/variable/var.cpp",
		"VARIABLE|single_user(int)::sh|collector/cpp/variable/var.cpp",
		"METHOD_DECL|QualHolder::QualHolder(int)|collector/cpp/variable/var.cpp",
		"STRUCT|QualHolder|collector/cpp/variable/var.cpp",
		"STRUCT|QualEnumHost|collector/cpp/variable/var.cpp",
		"ENUM|QualEnumHost::Field|collector/cpp/variable/var.cpp",
		"ENUM_CONSTANT|QualEnumHost::Field::QF_A|collector/cpp/variable/var.cpp",
		"ENUM_CONSTANT|QualEnumHost::Field::QF_NUM|collector/cpp/variable/var.cpp",
		"FUNCTION|qualified_user(int)|collector/cpp/variable/var.cpp",
		"VARIABLE|qualified_user(int)::count|collector/cpp/variable/var.cpp",
		"VARIABLE|qualified_user(int)::qh|collector/cpp/variable/var.cpp",
		"METHOD_DECL|CallArgHolder::CallArgHolder(int,int)|collector/cpp/variable/var.cpp",
		"STRUCT|CallArgHolder|collector/cpp/variable/var.cpp",
		"FUNCTION_DECL|call_arg_source()|collector/cpp/variable/var.cpp",
		"FUNCTION|call_arg_user(int)|collector/cpp/variable/var.cpp",
		"VARIABLE|call_arg_user(int)::count|collector/cpp/variable/var.cpp",
		"VARIABLE|call_arg_user(int)::cah|collector/cpp/variable/var.cpp",
		"METHOD_DECL|SubscriptHolder::SubscriptHolder(int)|collector/cpp/variable/var.cpp",
		"STRUCT|SubscriptHolder|collector/cpp/variable/var.cpp",
		"FUNCTION|subscript_user(char**)|collector/cpp/variable/var.cpp",
		"VARIABLE|subscript_user(char**)::argv|collector/cpp/variable/var.cpp",
		"VARIABLE|subscript_user(char**)::sh|collector/cpp/variable/var.cpp",
		"METHOD_DECL|CondHolder::CondHolder(int)|collector/cpp/variable/var.cpp",
		"STRUCT|CondHolder|collector/cpp/variable/var.cpp",
		"FUNCTION|cond_user(bool,const CondHolder&,const CondHolder&)|collector/cpp/variable/var.cpp",
		"VARIABLE|cond_user(bool,const CondHolder&,const CondHolder&)::a|collector/cpp/variable/var.cpp",
		"VARIABLE|cond_user(bool,const CondHolder&,const CondHolder&)::b|collector/cpp/variable/var.cpp",
		"VARIABLE|cond_user(bool,const CondHolder&,const CondHolder&)::c|collector/cpp/variable/var.cpp",
		"VARIABLE|cond_user(bool,const CondHolder&,const CondHolder&)::ch|collector/cpp/variable/var.cpp",
		"SCOPE_BLOCK|var_user(int)::block$1|collector/cpp/variable/var.cpp",
		"STRUCT|Holder|collector/cpp/variable/var.cpp",
		"VARIABLE|g_aligned|collector/cpp/variable/var.cpp",
		"VARIABLE|g_arr2|collector/cpp/variable/var.cpp",
		"VARIABLE|g_arr|collector/cpp/variable/var.cpp",
		"VARIABLE|g_auto|collector/cpp/variable/var.cpp",
		"VARIABLE|g_brace|collector/cpp/variable/var.cpp",
		"VARIABLE|g_const_ptr|collector/cpp/variable/var.cpp",
		"VARIABLE|g_constexpr|collector/cpp/variable/var.cpp",
		"VARIABLE|g_const|collector/cpp/variable/var.cpp",
		"VARIABLE|g_counter|collector/cpp/variable/var.cpp",
		"VARIABLE|g_extern|collector/cpp/variable/var.cpp",
		"VARIABLE|g_m1|collector/cpp/variable/var.cpp",
		"VARIABLE|g_m2|collector/cpp/variable/var.cpp",
		"VARIABLE|g_m3|collector/cpp/variable/var.cpp",
		"VARIABLE|g_paren|collector/cpp/variable/var.cpp",
		"VARIABLE|g_pptr|collector/cpp/variable/var.cpp",
		"VARIABLE|g_ptr_to_const|collector/cpp/variable/var.cpp",
		"VARIABLE|g_ptr|collector/cpp/variable/var.cpp",
		"VARIABLE|g_ref|collector/cpp/variable/var.cpp",
		"VARIABLE|g_rref|collector/cpp/variable/var.cpp",
		"VARIABLE|g_static|collector/cpp/variable/var.cpp",
		"VARIABLE|g_tl|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::block$1::inner_block|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_arr2|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_arr|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_auto_int|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_auto_ptr|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_cast_init|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_cptr|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_m1|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_m2|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_m3|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_pptr|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_ptr|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_ref|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_rref|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::l_vexing|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::local_constexpr|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::local_const|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::local_static|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::local_tl|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::local|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::pair_like|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::param|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::sb_first|collector/cpp/variable/var.cpp",
		"VARIABLE|var_user(int)::sb_second|collector/cpp/variable/var.cpp",
	},
}

// TestCollectorCppElementInventory 逐目录断言元素集合（Kind|QN|Path）与审计基线完全一致。
// 每个 testdata/collector/cpp/<group>/ 下的元素都被显式覆盖：缺失或新增都会失败。
func TestCollectorCppElementInventory(t *testing.T) {
	groups := make([]string, 0, len(cppElementInventory))
	for g := range cppElementInventory {
		groups = append(groups, g)
	}
	sort.Strings(groups)

	for _, group := range groups {
		group := group
		t.Run(group, func(t *testing.T) {
			gc := testsupport.CollectCpp(t, group)
			prefix := "collector/cpp/" + group + "/"

			got := map[string]bool{}
			for _, def := range gc.Definitions() {
				el := def.Element
				if strings.HasPrefix(el.Path, prefix) {
					got[string(el.Kind)+"|"+el.QualifiedName+"|"+el.Path] = true
				}
			}

			want := map[string]bool{}
			for _, w := range cppElementInventory[group] {
				want[w] = true
			}

			var missing, extra []string
			for w := range want {
				if !got[w] {
					missing = append(missing, w)
				}
			}
			for g := range got {
				if !want[g] {
					extra = append(extra, g)
				}
			}
			sort.Strings(missing)
			sort.Strings(extra)
			for _, m := range missing {
				t.Errorf("missing element: %s", m)
			}
			for _, e := range extra {
				t.Errorf("unexpected element: %s", e)
			}
		})
	}
}

// assertQualifiedVarDeclType 断言类外定义（`T S::x = ...`）产出的 VARIABLE
// 元素的完整声明类型不混入限定作用域。
func assertQualifiedVarDeclType(t *testing.T, gc core.GlobalContext, qn, want string) {
	t.Helper()
	found := false
	for _, d := range gc.FindAllByQualifiedName(qn) {
		if d.Element.Kind != model.Variable {
			continue
		}
		found = true
		if got := d.Element.GetMores()[constants.VariableDeclType]; got != want {
			t.Errorf("%s VARIABLE decl_type = %v, want %s", qn, got, want)
		}
	}
	if !found {
		t.Errorf("VARIABLE not found: %s", qn)
	}
}

// TestCollectorCppConditionalInit 条件表达式初始化器被 tree-sitter 解析成
// 函数声明时，块作用域内应重分类为变量。
func TestCollectorCppConditionalInit(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/variable", "*.cpp")
	gc := testsupport.RunCollection(t, "x/cpp/testdata", paths)

	qn := "cond_user(bool,const CondHolder&,const CondHolder&)::ch"
	testsupport.AssertDef(t, gc, qn, model.Variable)
	testsupport.AssertNoKind(t, gc, qn, model.FunctionDecl)
	testsupport.AssertMores(t, gc, qn, constants.VariableRawType, "CondHolder")
}

// TestCollectorCppVexingNewArg `new T` 表达式实参被 tree-sitter 解析成
// 参数声明（关键字 new 当作类型名）时，块作用域内应重分类为变量。
func TestCollectorCppVexingNewArg(t *testing.T) {
	gc := testsupport.CollectCpp(t, "vexing_new")

	qn := "vex_new_user()::loc"
	testsupport.AssertDef(t, gc, qn, model.Variable)
	testsupport.AssertNoKind(t, gc, qn, model.FunctionDecl)
	testsupport.AssertMores(t, gc, qn, constants.VariableRawType, "VexLocale")
}

// TestCollectorCppMacroStatementDecl 两条宏语句（CGRAPH_FUNCTION_BEGIN +
// CGRAPH_ASSERT_NOT_NULL(...)）被 tree-sitter 误解析为 declaration 时，
// 不得产出 raw_type 为 CGRAPH_FUNCTION_BEGIN 的幻影 VARIABLE；
// 同作用域的合法声明（int y(5); / CGRAPH_UNIQUE_LOCK lock;）不受影响。
func TestCollectorCppMacroStatementDecl(t *testing.T) {
	gc := testsupport.RunCollectionDir(t, "collector/collector_cpp_macro_statement_decl")

	// 任何 raw_type 为 CGRAPH_FUNCTION_BEGIN 的 VARIABLE 都是误解析幻影。
	for _, def := range gc.Definitions() {
		el := def.Element
		if el.Kind != model.Variable {
			continue
		}
		if rt, _ := el.GetMores()[constants.VariableRawType].(string); rt == "CGRAPH_FUNCTION_BEGIN" {
			t.Errorf("phantom VARIABLE from macro statement: %s (raw_type=%q)", el.QualifiedName, rt)
		}
	}
	// 幻影声明符名不得以 VARIABLE 形态出现。
	testsupport.AssertNoKind(t, gc, "Handler::setup()::CGRAPH_ASSERT_NOT_NULL", model.Variable)
	testsupport.AssertNoKind(t, gc, "Handler::start()::CGRAPH_ASSERT_NOT_NULL", model.Variable)

	// 合法声明不受影响。
	testsupport.AssertDef(t, gc, "Handler::legal()::y", model.Variable)
	testsupport.AssertMores(t, gc, "Handler::legal()::y", constants.VariableRawType, "int")
	testsupport.AssertDef(t, gc, "Handler::legal()::lock", model.Variable)
	testsupport.AssertMores(t, gc, "Handler::legal()::lock", constants.VariableRawType, "CGRAPH_UNIQUE_LOCK")
}

// TestCollectorCppIfMacroScope 回归：`if <MACRO> (cond)`（宏展开为 constexpr）
// 不展开时会让 tree-sitter 吞掉外层类模板的 `{`，使整段命名空间塌陷成后续
// 函数的子树（QN 出现 `f()::SC::...`）。归一化后作用域必须保持正确。
func TestCollectorCppIfMacroScope(t *testing.T) {
	gc := testsupport.CollectCpp(t, "if_macro_scope")

	testsupport.AssertDef(t, gc, "SC::Segment", model.Struct)
	testsupport.AssertDef(t, gc, "SC::Segment::Internal", model.Struct)
	testsupport.AssertDef(t, gc, "SC::Segment::Internal::cond(int)", model.Method)
	testsupport.AssertDef(t, gc, "SC::Segment::Internal::after()", model.Method)
}

// TestCollectorCppControlMacroScope 回归：空展开宏出现在 while/switch/
// static_assert 与括号之间时，同样会级联塌陷。归一化应保留条件表达式，
// 使类外定义的 `struct SC::ControlBox<VTable>::Impl` 及成员作用域正确。
func TestCollectorCppControlMacroScope(t *testing.T) {
	gc := testsupport.CollectCpp(t, "control_macro_scope")

	testsupport.AssertDef(t, gc, "SC::ControlBox", model.Struct)
	testsupport.AssertDef(t, gc, "SC::ControlBox::Impl", model.Struct)
	testsupport.AssertDef(t, gc, "SC::ControlBox::Impl::run(int)", model.Method)
	testsupport.AssertDef(t, gc, "SC::ControlBox::Impl::after()", model.Method)
}
