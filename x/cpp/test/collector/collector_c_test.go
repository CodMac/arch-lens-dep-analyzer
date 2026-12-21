package collector_test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// =============================================================================
// 本文件覆盖 C 语言 Collector 的全量元素提取（11 组场景）。
// 每组场景对应 testdata/collector/c/<group>/ 下的独立样例。
// 断言目标是「正确行为」而非当前实现现状。
// =============================================================================

// =============================================================================
// 1. 基准元素
// =============================================================================

func TestCollectorCBase(t *testing.T) {
	gc := testsupport.CollectC(t, "base")

	// 文件元素
	testsupport.AssertDef(t, gc, "collector/c/base/base.c", model.File)
	testsupport.AssertDef(t, gc, "collector/c/base/base.h", model.File)

	// 函数定义 + 头文件原型（同 QN 不同 kind 共存）
	testsupport.AssertDef(t, gc, "add(int,int)", model.Function)
	testsupport.AssertElemInFile(t, gc, "collector/c/base/base.h", "add(int,int)", model.FunctionDecl)
	testsupport.AssertSignature(t, gc, "add(int,int)", []string{"int a", "int b"})
	testsupport.AssertMores(t, gc, "add(int,int)", constants.FunctionReturnType, "int")

	// 全局变量
	testsupport.AssertDef(t, gc, "counter", model.Variable)
	testsupport.AssertMores(t, gc, "counter", constants.VariableIsGlobal, true)
	testsupport.AssertMores(t, gc, "counter", constants.VariableRawType, "int")

	// 结构体与字段
	testsupport.AssertDef(t, gc, "Point", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "Point", []string{"x", "y"})
	testsupport.AssertMores(t, gc, "Point::x", constants.FieldRawType, "int")

	// 枚举与常量
	testsupport.AssertDef(t, gc, "Color", model.Enum)
	testsupport.AssertDef(t, gc, "Color::RED", model.EnumConstant)
	testsupport.AssertDef(t, gc, "Color::GREEN", model.EnumConstant)

	// typedef
	testsupport.AssertDef(t, gc, "ulong_t", model.Type)
	testsupport.AssertMores(t, gc, "ulong_t", constants.TypeUnderlying, "unsigned long")

	// 宏
	testsupport.AssertDef(t, gc, "ANSWER", model.Macro)
	testsupport.AssertMores(t, gc, "ANSWER", constants.MacroBody, "42")
	testsupport.AssertMores(t, gc, "ANSWER", constants.MacroIsFunctionLike, false)
	// 头文件 include guard 宏
	testsupport.AssertDef(t, gc, "BASE_H", model.Macro)
	testsupport.AssertMores(t, gc, "BASE_H", constants.MacroIsFunctionLike, false)

	// 参数与局部变量
	testsupport.AssertDef(t, gc, "add(int,int)::a", model.Variable)
	testsupport.AssertDef(t, gc, "add(int,int)::b", model.Variable)
	testsupport.AssertDef(t, gc, "add(int,int)::sum", model.Variable)
	testsupport.AssertMores(t, gc, "add(int,int)::sum", constants.VariableRawType, "int")
	// 局部变量不是全局变量
	testsupport.AssertNoMores(t, gc, "add(int,int)::sum", constants.VariableIsGlobal)
}

// =============================================================================
// 2. 函数族
// =============================================================================

func TestCollectorCFunc(t *testing.T) {
	gc := testsupport.CollectC(t, "func")

	// f(void) 与 f() 都归一到 ()
	testsupport.AssertDef(t, gc, "no_args()", model.Function)
	testsupport.AssertDef(t, gc, "empty_parens()", model.Function)
	testsupport.AssertMores(t, gc, "no_args()", constants.FunctionReturnType, "void")

	// 可变参数
	testsupport.AssertDef(t, gc, "variadic(int,...)", model.Function)
	testsupport.AssertMores(t, gc, "variadic(int,...)", constants.FunctionIsVariadic, true)
	testsupport.AssertSignature(t, gc, "variadic(int,...)", []string{"int first", "..."})
	testsupport.AssertDef(t, gc, "variadic(int,...)::first", model.Variable)

	// 存储类/限定符
	testsupport.AssertDef(t, gc, "static_helper(int)", model.Function)
	testsupport.AssertMods(t, gc, "static_helper(int)", "static")
	testsupport.AssertDef(t, gc, "static_helper(int)::v", model.Variable)
	testsupport.AssertDef(t, gc, "inline_helper(int)", model.Function)
	testsupport.AssertMods(t, gc, "inline_helper(int)", "inline")
	testsupport.AssertDef(t, gc, "inline_helper(int)::v", model.Variable)

	// 递归：函数体作为独立作用域块
	testsupport.AssertDef(t, gc, "fact(int)", model.Function)
	testsupport.AssertDef(t, gc, "fact(int)::block$1", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "fact(int)::n", model.Variable)

	// 函数指针变量 → VARIABLE（不是函数）
	testsupport.AssertDef(t, gc, "gfn", model.Variable)
	testsupport.AssertNoKind(t, gc, "gfn", model.Function)
	testsupport.AssertNoKind(t, gc, "gfn", model.FunctionDecl)

	// 返回函数指针的函数 → FUNCTION
	testsupport.AssertDef(t, gc, "rfp(int)", model.Function)
	testsupport.AssertNoKind(t, gc, "rfp(int)", model.Variable)
	testsupport.AssertSignature(t, gc, "rfp(int)", []string{"int n"})
	testsupport.AssertDef(t, gc, "rfp(int)::n", model.Variable)

	// 返回数组指针的函数 → FUNCTION
	testsupport.AssertDef(t, gc, "rap()", model.Function)
	testsupport.AssertNoKind(t, gc, "rap()", model.Variable)

	// 返回函数指针的函数原型 → FUNCTION_DECL
	testsupport.AssertDef(t, gc, "signal_like(int,void (*))", model.FunctionDecl)
	testsupport.AssertMores(t, gc, "signal_like(int,void (*))", constants.FunctionIsDeclaration, true)
}

// =============================================================================
// 3. 声明与定义分离
// =============================================================================

func TestCollectorCDeclDef(t *testing.T) {
	gc := testsupport.CollectC(t, "decl_def")

	// 同文件先声明后定义：共享同一 QN，不产生 $2 消歧
	testsupport.AssertDef(t, gc, "proto(int)", model.Function)
	testsupport.AssertElemInFile(t, gc, "collector/c/decl_def/decl_def.c", "proto(int)", model.FunctionDecl)
	testsupport.AssertElemInFile(t, gc, "collector/c/decl_def/decl_def.h", "proto(int)", model.FunctionDecl)
	testsupport.AssertDef(t, gc, "proto(int)::a", model.Variable)
	testsupport.AssertNoDef(t, gc, "proto(int)$2")

	// 结构体前向声明 + 定义：定义覆盖声明，同一 QN 只有一个 STRUCT
	testsupport.AssertDef(t, gc, "FwdDef", model.Struct)
	testsupport.AssertNoDef(t, gc, "FwdDef$2")
	testsupport.AssertNoMores(t, gc, "FwdDef", constants.StructIsDeclaration)
	testsupport.AssertFieldsOf(t, gc, "FwdDef", []string{"v"})

	// 枚举前向声明 + 定义
	testsupport.AssertDef(t, gc, "FwdEnum", model.Enum)
	testsupport.AssertNoDef(t, gc, "FwdEnum$2")
	testsupport.AssertDef(t, gc, "FwdEnum::FE_A", model.EnumConstant)

	// extern 变量声明 + 定义：定义优先，is_extern 不再保留
	testsupport.AssertDef(t, gc, "shared_var", model.Variable)
	testsupport.AssertMores(t, gc, "shared_var", constants.VariableIsGlobal, true)
	testsupport.AssertNoMores(t, gc, "shared_var", constants.VariableIsExtern)

	// 只声明不定义
	testsupport.AssertDef(t, gc, "never_defined(int)", model.FunctionDecl)
	testsupport.AssertNoKind(t, gc, "never_defined(int)", model.Function)

	// 头文件原型
	testsupport.AssertDef(t, gc, "header_only(int)", model.FunctionDecl)
	testsupport.AssertMoresInFile(t, gc, "collector/c/decl_def/decl_def.h", "header_only(int)", model.FunctionDecl,
		constants.FunctionIsDeclaration, true)

	// 头文件 include guard 宏
	testsupport.AssertDef(t, gc, "DECL_DEF_H", model.Macro)
}

// =============================================================================
// 4. struct / union
// =============================================================================

func TestCollectorCStruct(t *testing.T) {
	gc := testsupport.CollectC(t, "struct")

	// 具名结构体 + 自引用字段
	testsupport.AssertDef(t, gc, "Node", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "Node", []string{"value", "next"})
	testsupport.AssertMores(t, gc, "Node::next", constants.FieldRawType, "struct Node")

	// 嵌套具名结构体：QN 带父级前缀
	testsupport.AssertDef(t, gc, "Outer", model.Struct)
	testsupport.AssertDef(t, gc, "Outer::Inner", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "Outer::Inner", []string{"depth"})
	testsupport.AssertFieldsOf(t, gc, "Outer", []string{"id", "inner", "payload"})

	// 匿名 union 成员：字段挂外层字段名下
	testsupport.AssertFieldsOf(t, gc, "Outer::payload", []string{"as_int", "as_float"})

	// 位域
	testsupport.AssertDef(t, gc, "Bits", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "Bits", []string{"flag", "count"})
	testsupport.AssertMores(t, gc, "Bits::flag", constants.FieldRawType, "unsigned int")

	// 匿名 struct 多声明器：每个变量各挂一份字段（允许冗余）
	testsupport.AssertDef(t, gc, "s1", model.Variable)
	testsupport.AssertDef(t, gc, "s2", model.Variable)
	testsupport.AssertFieldsOf(t, gc, "s1", []string{"m1", "m2"})
	testsupport.AssertFieldsOf(t, gc, "s2", []string{"m1", "m2"})

	// 具名 union
	testsupport.AssertDef(t, gc, "Value", model.Struct)
	testsupport.AssertMores(t, gc, "Value", constants.StructIsUnion, true)
	testsupport.AssertFieldsOf(t, gc, "Value", []string{"i", "d"})

	// 匿名 union 多声明器
	testsupport.AssertDef(t, gc, "MU1", model.Variable)
	testsupport.AssertDef(t, gc, "MU2", model.Variable)
	testsupport.AssertFieldsOf(t, gc, "MU1", []string{"u1", "u2"})
	testsupport.AssertFieldsOf(t, gc, "MU2", []string{"u1", "u2"})
}

// =============================================================================
// 5. enum
// =============================================================================

func TestCollectorCEnum(t *testing.T) {
	gc := testsupport.CollectC(t, "enum")

	// 具名枚举与常量
	testsupport.AssertDef(t, gc, "Color", model.Enum)
	testsupport.AssertFieldsOf(t, gc, "Color", nil) // 枚举常量不是 FIELD
	for _, c := range []string{"RED", "GREEN", "BLUE"} {
		testsupport.AssertDef(t, gc, "Color::"+c, model.EnumConstant)
	}

	// 显式值枚举
	testsupport.AssertDef(t, gc, "Status", model.Enum)
	for _, c := range []string{"OK", "WARN", "FAIL"} {
		testsupport.AssertDef(t, gc, "Status::"+c, model.EnumConstant)
	}

	// 匿名枚举：常量挂文件级，不产 ENUM 元素
	testsupport.AssertDef(t, gc, "ANON_A", model.EnumConstant)
	testsupport.AssertDef(t, gc, "ANON_B", model.EnumConstant)

	// 前向声明 + 定义：定义覆盖，常量挂在枚举下
	testsupport.AssertDef(t, gc, "Forward", model.Enum)
	testsupport.AssertNoDef(t, gc, "Forward$2")
	testsupport.AssertDef(t, gc, "Forward::FWD_A", model.EnumConstant)

	// 枚举类型变量
	testsupport.AssertDef(t, gc, "current", model.Variable)
	testsupport.AssertMores(t, gc, "current", constants.VariableRawType, "enum Color")
}

// =============================================================================
// 6. typedef
// =============================================================================

func TestCollectorCTypedef(t *testing.T) {
	gc := testsupport.CollectC(t, "typedef")

	// 基础别名
	testsupport.AssertDef(t, gc, "ulong_t", model.Type)
	testsupport.AssertMores(t, gc, "ulong_t", constants.TypeUnderlying, "unsigned long")

	// 指针别名 / 数组别名 / 函数指针别名
	testsupport.AssertDef(t, gc, "int_ptr_t", model.Type)
	testsupport.AssertMores(t, gc, "int_ptr_t", constants.TypeUnderlying, "int*")
	testsupport.AssertDef(t, gc, "int_arr_t", model.Type)
	testsupport.AssertMores(t, gc, "int_arr_t", constants.TypeUnderlying, "int[]")
	testsupport.AssertDef(t, gc, "callback_t", model.Type)

	// 多声明器：每个都产 TYPE
	for _, n := range []string{"TI1", "TI2", "TI3", "PTI3"} {
		testsupport.AssertDef(t, gc, n, model.Type)
	}
	testsupport.AssertMores(t, gc, "TI1", constants.TypeUnderlying, "int")
	testsupport.AssertMores(t, gc, "TI2", constants.TypeUnderlying, "int")
	testsupport.AssertMores(t, gc, "PTI3", constants.TypeUnderlying, "int*")

	// 链式别名
	testsupport.AssertDef(t, gc, "my_ulong_t", model.Type)
	testsupport.AssertMores(t, gc, "my_ulong_t", constants.TypeUnderlying, "ulong_t")

	// 匿名 struct typedef：字段挂 typedef 名
	testsupport.AssertDef(t, gc, "Point", model.Type)
	testsupport.AssertFieldsOf(t, gc, "Point", []string{"x", "y"})

	// 匿名 struct 多声明器 typedef：每个承载实体各挂一份字段
	testsupport.AssertDef(t, gc, "TA", model.Type)
	testsupport.AssertDef(t, gc, "PTA", model.Type)
	testsupport.AssertFieldsOf(t, gc, "TA", []string{"a"})
	testsupport.AssertFieldsOf(t, gc, "PTA", []string{"a"})
	testsupport.AssertMores(t, gc, "PTA", constants.TypeUnderlying, "struct { int a; }*")

	// 具名 struct typedef：结构体与别名各自独立
	testsupport.AssertDef(t, gc, "Named", model.Struct)
	testsupport.AssertDef(t, gc, "Named_t", model.Type)
	testsupport.AssertFieldsOf(t, gc, "Named", []string{"n"})
}

// =============================================================================
// 7. 宏与预处理
// =============================================================================

func TestCollectorCMacro(t *testing.T) {
	gc := testsupport.CollectC(t, "macro")

	// 对象宏
	testsupport.AssertDef(t, gc, "MAX_SIZE", model.Macro)
	testsupport.AssertMores(t, gc, "MAX_SIZE", constants.MacroBody, "100")
	testsupport.AssertMores(t, gc, "MAX_SIZE", constants.MacroIsFunctionLike, false)

	// 函数式宏
	testsupport.AssertDef(t, gc, "SQUARE", model.Macro)
	testsupport.AssertMores(t, gc, "SQUARE", constants.MacroIsFunctionLike, true)
	testsupport.AssertDef(t, gc, "MULTI_LINE", model.Macro)
	testsupport.AssertMores(t, gc, "MULTI_LINE", constants.MacroIsFunctionLike, true)
	testsupport.AssertDef(t, gc, "STR", model.Macro)
	testsupport.AssertDef(t, gc, "CAT", model.Macro)

	// 空宏：有元素、无 body
	testsupport.AssertDef(t, gc, "EMPTY_MACRO", model.Macro)
	testsupport.AssertMores(t, gc, "EMPTY_MACRO", constants.MacroIsFunctionLike, false)

	// 条件分支内的同名宏：全分支保留，各自标注 condition
	testsupport.AssertDef(t, gc, "FEATURE_VALUE", model.Macro)
	testsupport.AssertMores(t, gc, "FEATURE_VALUE", constants.Condition, "#ifdef FEATURE_X")
	testsupport.AssertMores(t, gc, "FEATURE_VALUE", constants.MacroBody, "1")
	testsupport.AssertDef(t, gc, "FEATURE_VALUE$2", model.Macro)
	testsupport.AssertMores(t, gc, "FEATURE_VALUE$2", constants.Condition, "#else")
	testsupport.AssertMores(t, gc, "FEATURE_VALUE$2", constants.MacroBody, "0")

	// 头文件宏
	testsupport.AssertDef(t, gc, "HEADER_MACRO", model.Macro)
	testsupport.AssertDef(t, gc, "MACRO_H", model.Macro) // include guard
}

// =============================================================================
// 8. 变量与作用域
// =============================================================================

func TestCollectorCVariable(t *testing.T) {
	gc := testsupport.CollectC(t, "variable")

	// 全局变量族
	testsupport.AssertDef(t, gc, "g_counter", model.Variable)
	testsupport.AssertMores(t, gc, "g_counter", constants.VariableIsGlobal, true)
	testsupport.AssertDef(t, gc, "g_static", model.Variable)
	testsupport.AssertMores(t, gc, "g_static", constants.VariableIsStatic, true)
	testsupport.AssertDef(t, gc, "g_const", model.Variable)
	testsupport.AssertMores(t, gc, "g_const", constants.VariableIsConst, true)
	testsupport.AssertDef(t, gc, "g_arr", model.Variable)
	testsupport.AssertDef(t, gc, "g_init", model.Variable)

	// 多声明器：每个都产 VARIABLE
	testsupport.AssertDef(t, gc, "g_multi1", model.Variable)
	testsupport.AssertDef(t, gc, "g_multi2", model.Variable)

	// 函数本身
	testsupport.AssertDef(t, gc, "scope_fn(int)", model.Function)

	// 局部变量
	testsupport.AssertDef(t, gc, "scope_fn(int)::local", model.Variable)
	testsupport.AssertNoMores(t, gc, "scope_fn(int)::local", constants.VariableIsGlobal)
	testsupport.AssertDef(t, gc, "scope_fn(int)::local_static", model.Variable)
	testsupport.AssertMores(t, gc, "scope_fn(int)::local_static", constants.VariableIsStatic, true)
	testsupport.AssertDef(t, gc, "scope_fn(int)::local_const", model.Variable)
	testsupport.AssertMores(t, gc, "scope_fn(int)::local_const", constants.VariableIsConst, true)
	testsupport.AssertDef(t, gc, "scope_fn(int)::local_multi_a", model.Variable)
	testsupport.AssertDef(t, gc, "scope_fn(int)::local_multi_b", model.Variable)
	testsupport.AssertDef(t, gc, "scope_fn(int)::local_arr", model.Variable)

	// 参数作为变量元素
	testsupport.AssertDef(t, gc, "scope_fn(int)::param", model.Variable)

	// 块作用域
	testsupport.AssertDef(t, gc, "scope_fn(int)::block$1", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "scope_fn(int)::block$1::inner", model.Variable)
	testsupport.AssertDef(t, gc, "scope_fn(int)::block$2", model.ScopeBlock)
	testsupport.AssertDef(t, gc, "scope_fn(int)::block$2::i", model.Variable)
	testsupport.AssertDef(t, gc, "scope_fn(int)::block$2::loop_body", model.Variable)

	// 混合声明器：函数 + 变量共存，变量不被丢弃
	testsupport.AssertDef(t, gc, "mixf(int)", model.FunctionDecl)
	testsupport.AssertDef(t, gc, "mixv", model.Variable)
	testsupport.AssertMores(t, gc, "mixv", constants.VariableIsGlobal, true)
}

// =============================================================================
// 9. 参数形态
// =============================================================================

func TestCollectorCParam(t *testing.T) {
	gc := testsupport.CollectC(t, "param")

	// 参数引用的类型元素
	testsupport.AssertDef(t, gc, "S", model.Struct)
	testsupport.AssertDef(t, gc, "S::v", model.Field)
	testsupport.AssertDef(t, gc, "E", model.Enum)
	testsupport.AssertDef(t, gc, "E::E_A", model.EnumConstant)
	testsupport.AssertDef(t, gc, "cb_t", model.Type)

	// 具名参数
	testsupport.AssertDef(t, gc, "named(int,char*)", model.Function)
	testsupport.AssertSignature(t, gc, "named(int,char*)", []string{"int a", "char* p"})
	testsupport.AssertDef(t, gc, "named(int,char*)::a", model.Variable)
	testsupport.AssertDef(t, gc, "named(int,char*)::p", model.Variable)

	// 无名参数：签名 QN 剥离 struct/enum 关键字（展示用 parameters 保留原文）
	testsupport.AssertDef(t, gc, "unnamed(int,char*,S)", model.Function)
	testsupport.AssertSignature(t, gc, "unnamed(int,char*,S)", []string{"int", "char*", "struct S"})

	// 多级指针
	testsupport.AssertDef(t, gc, "multilevel(int**,char***)", model.Function)
	testsupport.AssertSignature(t, gc, "multilevel(int**,char***)", []string{"int** pp", "char*** ppp"})
	testsupport.AssertDef(t, gc, "multilevel(int**,char***)::pp", model.Variable)
	testsupport.AssertDef(t, gc, "multilevel(int**,char***)::ppp", model.Variable)

	// 数组参数
	testsupport.AssertDef(t, gc, "arrays(int[],char[])", model.Function)
	testsupport.AssertSignature(t, gc, "arrays(int[],char[])", []string{"int[] arr", "char[] buf"})
	testsupport.AssertDef(t, gc, "arrays(int[],char[])::arr", model.Variable)
	testsupport.AssertDef(t, gc, "arrays(int[],char[])::buf", model.Variable)

	// 函数指针参数
	testsupport.AssertDef(t, gc, "func_ptr_param(cb_t,int (*))", model.Function)
	testsupport.AssertSignature(t, gc, "func_ptr_param(cb_t,int (*))", []string{"cb_t cb", "int (*) direct"})
	testsupport.AssertDef(t, gc, "func_ptr_param(cb_t,int (*))::cb", model.Variable)
	testsupport.AssertDef(t, gc, "func_ptr_param(cb_t,int (*))::direct", model.Variable)

	// const 与 struct/enum 关键字
	testsupport.AssertDef(t, gc, "qualified(const int*,const S*,E)", model.Function)
	testsupport.AssertSignature(t, gc, "qualified(const int*,const S*,E)",
		[]string{"const int* cp", "const struct S* sp", "enum E e"})
	testsupport.AssertDef(t, gc, "qualified(const int*,const S*,E)::cp", model.Variable)
	testsupport.AssertDef(t, gc, "qualified(const int*,const S*,E)::sp", model.Variable)
	testsupport.AssertDef(t, gc, "qualified(const int*,const S*,E)::e", model.Variable)

	// 可变参数
	testsupport.AssertDef(t, gc, "mixed(int,...)", model.Function)
	testsupport.AssertMores(t, gc, "mixed(int,...)", constants.FunctionIsVariadic, true)
	testsupport.AssertDef(t, gc, "mixed(int,...)::first", model.Variable)

	// 无名指针参数不丢 *
	testsupport.AssertDef(t, gc, "unnamed(int,char*,S)", model.Function)
}

// =============================================================================
// 10. 条件编译
// =============================================================================

func TestCollectorCConditional(t *testing.T) {
	gc := testsupport.CollectC(t, "cond")

	testsupport.AssertDef(t, gc, "cond_a", model.Variable)
	testsupport.AssertMores(t, gc, "cond_a", constants.Condition, "#ifdef FOO")
	testsupport.AssertDef(t, gc, "cond_b", model.Variable)
	testsupport.AssertMores(t, gc, "cond_ifndef", constants.Condition, "#ifndef FOO")
	testsupport.AssertDef(t, gc, "cond_c", model.Variable)
	testsupport.AssertMores(t, gc, "cond_if", constants.Condition, "#if defined(BAR)")
	// 分支回补后 #elif/#else 分支元素同样产出。
	testsupport.AssertDef(t, gc, "cond_elif", model.Variable)
	testsupport.AssertMores(t, gc, "cond_elif", constants.Condition, "#elif defined(BAZ)")
	testsupport.AssertDef(t, gc, "cond_else", model.Variable)
	testsupport.AssertMores(t, gc, "cond_else", constants.Condition, "#else")
	// 嵌套分支取最内层
	testsupport.AssertDef(t, gc, "cond_nested", model.Variable)
	testsupport.AssertMores(t, gc, "cond_nested", constants.Condition, "#ifdef INNER")
	// 条件分支内的函数
	testsupport.AssertDef(t, gc, "cond_fn()", model.Function)
	testsupport.AssertMores(t, gc, "cond_fn()", constants.Condition, "#ifdef FOO")
	testsupport.AssertDef(t, gc, "cond_d()", model.Function)
	testsupport.AssertMores(t, gc, "cond_d()", constants.Condition, "#ifndef BAZ")
}

// =============================================================================
// 11. 边界与负例
// =============================================================================

func TestCollectorCEdge(t *testing.T) {
	gc := testsupport.CollectC(t, "edge")

	// 类型引用不产元素：struct Tag t; 只产变量，不产新的 STRUCT
	testsupport.AssertDef(t, gc, "use_type_ref()", model.Function)
	testsupport.AssertDef(t, gc, "use_type_ref()::t", model.Variable)
	testsupport.AssertDef(t, gc, "use_type_ref()::local_e", model.Variable)
	testsupport.AssertNoKind(t, gc, "use_type_ref()::Tag", model.Struct)
	// 局部匿名 enum 的常量挂当前作用域，不产 ENUM 元素
	testsupport.AssertDef(t, gc, "use_type_ref()::LOCAL_A", model.EnumConstant)

	// 不同块内同名局部变量：各自独立 QN
	testsupport.AssertDef(t, gc, "dup_blocks()", model.Function)
	testsupport.AssertDef(t, gc, "dup_blocks()::block$1::dup", model.Variable)
	testsupport.AssertDef(t, gc, "dup_blocks()::block$2::dup", model.Variable)

	// 同名不同签名函数
	testsupport.AssertDef(t, gc, "overload_like(int)", model.Function)
	testsupport.AssertDef(t, gc, "overload_like(int)::a", model.Variable)
	testsupport.AssertDef(t, gc, "overload_like2(int,int)", model.Function)
	testsupport.AssertDef(t, gc, "overload_like2(int,int)::a", model.Variable)
	testsupport.AssertDef(t, gc, "overload_like2(int,int)::b", model.Variable)

	// 无名指针参数
	testsupport.AssertDef(t, gc, "no_name_ptr(char*)", model.Function)
	testsupport.AssertSignature(t, gc, "no_name_ptr(char*)", []string{"char*"})

	// 嵌套具名结构体
	testsupport.AssertDef(t, gc, "NestedOuter", model.Struct)
	testsupport.AssertDef(t, gc, "NestedOuter::NestedInner", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "NestedOuter::NestedInner", []string{"deep"})
	testsupport.AssertFieldsOf(t, gc, "NestedOuter", []string{"inner"})

	// 顶层具名结构体只产一次
	testsupport.AssertDef(t, gc, "Tag", model.Struct)
	testsupport.AssertFieldsOf(t, gc, "Tag", []string{"v"})
}

// TestCollectorC 覆盖 C 语言元素收集：函数/声明/结构体/枚举/typedef/宏/全局与局部变量。
func TestCollectorC(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/base", "*.c", "*.h")
	gc := testsupport.RunCollection(t, "x/cpp/testdata", paths)

	// --- 函数定义与声明成对 ---
	testsupport.AssertDef(t, gc, "add(int,int)", model.Function)
	testsupport.AssertDef(t, gc, "internal_helper(int)", model.Function)
	testsupport.AssertDef(t, gc, "process()", model.Function)

	// 声明（头文件原型）与定义共存：FindByQualifiedName 定义优先。
	if entry, ok := gc.FindByQualifiedName("add(int,int)"); !ok || entry.Element.Kind != model.Function {
		t.Errorf("add(int,int) should resolve to definition, got %v", entry)
	}

	// --- 结构体与字段 ---
	testsupport.AssertDef(t, gc, "Node", model.Struct)
	testsupport.AssertDef(t, gc, "Node::value", model.Field)
	testsupport.AssertDef(t, gc, "Node::next", model.Field)

	// --- 匿名 struct 承载实体：typedef struct {...} Point → 字段挂 Point ---
	testsupport.AssertDef(t, gc, "Point", model.Type)
	testsupport.AssertDef(t, gc, "Point::x", model.Field)
	testsupport.AssertDef(t, gc, "Point::y", model.Field)

	// --- typedef 别名 ---
	testsupport.AssertDef(t, gc, "ulong_t", model.Type)
	testsupport.AssertMores(t, gc, "ulong_t", constants.TypeUnderlying, "unsigned long")

	// --- 枚举 ---
	testsupport.AssertDef(t, gc, "Color", model.Enum)
	testsupport.AssertDef(t, gc, "Color::RED", model.EnumConstant)
	testsupport.AssertDef(t, gc, "Color::GREEN", model.EnumConstant)
	testsupport.AssertDef(t, gc, "Color::BLUE", model.EnumConstant)

	// --- 宏（含函数式宏） ---
	testsupport.AssertDef(t, gc, "MAX_SIZE", model.Macro)
	testsupport.AssertMores(t, gc, "MAX_SIZE", constants.MacroBody, "100")
	testsupport.AssertMores(t, gc, "MAX_SIZE", constants.MacroIsFunctionLike, false)
	testsupport.AssertDef(t, gc, "SQUARE", model.Macro)
	testsupport.AssertMores(t, gc, "SQUARE", constants.MacroIsFunctionLike, true)

	// --- 全局变量与局部变量 ---
	// 注：头文件 extern 声明与源文件定义同 QN 同 kind，跨文件注册顺序不定，
	// 故按文件上下文分别校验（basic.c 的定义必须标记 is_global）。
	testsupport.AssertDef(t, gc, "global_counter", model.Variable)
	if fc, ok := gc.FileContext("collector/base/basic.c"); ok {
		if entry, found := fc.FindByQualifiedName("global_counter"); found {
			if !testsupport.IsTrue(entry.Element.GetMores()[constants.VariableIsGlobal]) {
				t.Errorf("basic.c global_counter should be marked is_global")
			}
		} else {
			t.Errorf("basic.c global_counter not found")
		}
	}
	testsupport.AssertDef(t, gc, "add(int,int)::local", model.Variable)

	// --- 局部类型引用不应产元素（struct Node n; / enum Color c;） ---
	testsupport.AssertNoDef(t, gc, "process()::Node")
	testsupport.AssertNoDef(t, gc, "process()::Color")

	// --- 参数作为变量元素 ---
	testsupport.AssertDef(t, gc, "add(int,int)::a", model.Variable)
	testsupport.AssertDef(t, gc, "add(int,int)::b", model.Variable)

	// --- static 函数不参与 ImplLink，但元素存在且带 static 修饰符 ---
	testsupport.AssertDef(t, gc, "internal_helper(int)", model.Function)
	if elem := testsupport.FindDef(t, gc, "internal_helper(int)"); elem.Extra == nil || !testsupport.ContainsStr(elem.Extra.Modifiers, "static") {
		t.Errorf("internal_helper should carry static modifier, got %v", elem.Extra)
	}
}

// TestCollectorConditional 覆盖条件编译分支标注。
func TestCollectorConditional(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/c/cond", "*.c")
	gc := testsupport.RunCollection(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "cond_a", constants.Condition, "#ifdef FOO")
	// 分支回补后 #elif/#else 分支元素同样产出。
	testsupport.AssertMores(t, gc, "cond_b", constants.Condition, "#elif defined(BAR)")
	testsupport.AssertMores(t, gc, "cond_c", constants.Condition, "#else")
	testsupport.AssertMores(t, gc, "cond_d()", constants.Condition, "#ifndef BAZ")
}

// TestCollectorCUnixAttributeTypeMacros 回归：ck 风格的类型宏/属性宏不展开时，
// Collector 必须保留真实声明符名，不能把宏实参当元素名或整段丢弃。
//   - `CK_LIST_ENTRY(T) field;`     → FIELD field（不是 FIELD T）
//   - `typedef HEAD(a,b) name;`     → TYPE name
//   - `T v CK_CC_CACHELINE;`        → FIELD/VARIABLE v（尾随属性宏被剔除）
//   - `static HEAD(...) v = INIT(v);` → VARIABLE v（初始化构造宏被剔除）
//   - `CK_STACK_CONTAINER(struct T, ...)` 后紧跟的函数名不得退化为 void。
func TestCollectorCUnixAttributeTypeMacros(t *testing.T) {
	fc, sf := collectFromSourceDir(t, "collector/cpp/unix_attribute_type_macros")

	assertNoParseError(t, sf)

	if findQN(fc, "thread::pool_ent", model.Field) == nil {
		t.Errorf("FIELD thread::pool_ent missing (CK_LIST_ENTRY macro arg used as field name)")
	}
	if findQN(fc, "thread_list_t", model.Type) == nil {
		t.Errorf("TYPE thread_list_t missing (multiline typedef type macro)")
	}
	if findQN(fc, "block::seqno", model.Field) == nil {
		t.Errorf("FIELD block::seqno missing (trailing CK_CC_CACHELINE dropped declaration)")
	}
	if findQN(fc, "pool::consumer", model.Field) == nil {
		t.Errorf("FIELD pool::consumer missing (trailing attribute macro dropped declaration)")
	}
	if findQN(fc, "all_pools", model.Variable) == nil {
		t.Errorf("VARIABLE all_pools missing (initializer constructor macro dropped declaration)")
	}
	if findQN(fc, "after_container()", model.Function) == nil {
		t.Errorf("FUNCTION after_container() missing (CK_STACK_CONTAINER corrupted following function)")
	}
	for _, bad := range []string{"thread::thread", "block::block", "pool::pool", "void()"} {
		if findQN(fc, bad, model.Field) != nil || findQN(fc, bad, model.Function) != nil {
			t.Errorf("phantom element %s should not exist", bad)
		}
	}
}

// TestCollectorCQueueGuardMacros 回归：BSD 队列宏 + carpal 守卫宏 + C 复数类型
// 不展开时必须保留真实元素，且不产生语法错误。
//   - `LIST_HEAD(a,b) *hmap;`       → FIELD hmap
//   - `TAILQ_ENTRY(T) next;`        → FIELD next
//   - `typedef LIST_HEAD(, T) TD;`  → TYPE TD（别名不能被当尾随属性宏）
//   - `dbg_ifb (x) return;` / `dbg_ifb (x) {` → 守卫宏改写为 if，函数体完整
//   - `nop_return_if(x, )`          → 尾部空实参逗号不破坏语法
//   - `float _Complex v;`           → FIELD v（类型退化为 float）
//   - `(size_t) u_vm_page_sz`       → 表达式中的对象宏不被置空
func TestCollectorCQueueGuardMacros(t *testing.T) {
	fc, sf := collectFromSourceDir(t, "collector/cpp/c_queue_guard_macros")

	assertNoParseError(t, sf)

	if findQN(fc, "hmap_s::hmap", model.Field) == nil {
		t.Errorf("FIELD hmap_s::hmap missing (LIST_HEAD pointer declarator)")
	}
	if findQN(fc, "hmap_s::next", model.Field) == nil {
		t.Errorf("FIELD hmap_s::next missing (TAILQ_ENTRY macro)")
	}
	if findQN(fc, "TD", model.Type) == nil {
		t.Errorf("TYPE TD missing (typedef alias blanked as attribute macro)")
	}
	if findQN(fc, "guard(int)", model.Function) == nil {
		t.Errorf("FUNCTION guard(int) missing (guard macro corrupted body)")
	}
	if findQN(fc, "complex_s::v", model.Field) == nil {
		t.Errorf("FIELD complex_s::v missing (_Complex keyword not normalized)")
	}
	if findQN(fc, "after_all()", model.Function) == nil {
		t.Errorf("FUNCTION after_all() missing")
	}
	if findQN(fc, "after_all()::pg", model.Variable) == nil {
		t.Errorf("VARIABLE after_all()::pg missing (object macro blanked in cast expression)")
	}
}
