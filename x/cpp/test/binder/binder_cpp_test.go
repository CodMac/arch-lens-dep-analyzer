package binder_test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// TestBinderCppConceptNotAlias concept 的 underlying 是约束表达式，不是类型别名：
// 不得进入别名表，也不得产出 underlying_with_qn；同名类型引用不得被 concept 污染。
func TestBinderCppConceptNotAlias(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/concept", "*.cpp")
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// concept 归 Type，标记 is_concept，且不绑定 underlying_with_qn。
	concept := testsupport.AssertDef(t, gc, "cpt::Small", model.Type)
	testsupport.AssertMores(t, gc, "cpt::Small", constants.TypeIsConcept, true)
	if concept != nil {
		if _, ok := concept.GetMores()[constants.TypeUnderlyingWithQN]; ok {
			t.Errorf("concept cpt::Small should not have underlying_with_qn")
		}
	}

	// 同名 struct 的引用解析到自身，而不是被 concept 的约束表达式污染。
	testsupport.AssertDef(t, gc, "Small", model.Struct)
	testsupport.AssertMores(t, gc, "use()::s", constants.VariableTypeWithQN, "Small")
}

// TestBinderCppFunctionPointerAlias 函数指针别名不退化为返回类型：
// typedef void (*cb_t)(int) 的别名本身即类型，变量 type_with_qn 指向别名。
func TestBinderCppFunctionPointerAlias(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/typedef_using", "td.cpp")
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "callback_t", constants.TypeUnderlyingWithQN, "callback_t")
	testsupport.AssertMores(t, gc, "g_cb", constants.VariableTypeWithQN, "callback_t")
}

// TestBinderCppFieldTypeAlias 字段的 typedef 别名保留：type_with_qn 展开为底层
// 基本类型 int，type_alias 保留源码拼写 dt_count。
func TestBinderCppFieldTypeAlias(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/decl_type", "decl_type.cpp")
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "dt::AliasHolder::n", constants.FieldTypeWithQN, "int")
	testsupport.AssertMores(t, gc, "dt::AliasHolder::n", constants.FieldTypeAlias, "dt_count")
}

// TestBinderCppAliasScope 别名展开按 owner 词法作用域/文件优先，而非全局扁平。
func TestBinderCppAliasScope(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/alias_scope", "*.cpp")
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// 嵌套类同名别名：内层 float 遮蔽外层 int。
	testsupport.AssertMores(t, gc, "Outer::Inner::v", constants.FieldTypeWithQN, "float")

	// 跨文件同名 typedef：各文件按自身别名展开。
	testsupport.AssertMores(t, gc, "A::v", constants.FieldTypeWithQN, "int")
	testsupport.AssertMores(t, gc, "B::v", constants.FieldTypeWithQN, "float")

	// 模板别名底层退化为模板变量：保留别名自身 QN。
	testsupport.AssertMores(t, gc, "Holder::v", constants.FieldTypeWithQN, "Vec")
}

// TestBinderCppSingleLetterStruct 单大写字母真实类型不被当作模板变量：
// typedef S value_type 的底层应解析为 struct S，而非退回别名自身。
func TestBinderCppSingleLetterStruct(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/single_letter_struct", "*.cpp")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "value_type", constants.TypeUnderlyingWithQN, "S")
	testsupport.AssertMores(t, gc, "A::v", constants.FieldTypeWithQN, "S")

	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "A::v" &&
			r.Target.QualifiedName == "S"
	})
}

// TestBinderCppInlineTypeDefinition 内联类型定义体不得泄漏进 type_with_qn：
// 具名内联类型（struct Inner { ... }）解析为标签 QN，匿名内联类型（struct { ... }）不写键。
func TestBinderCppInlineTypeDefinition(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/inline_type", "*.c")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	// 具名内联类型：字段类型解析为标签 QN。
	testsupport.AssertMores(t, gc, "ItOuter::inner", constants.FieldTypeWithQN, "ItOuter::ItInner")
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.TypeArg && r.Source.QualifiedName == "ItOuter::inner" &&
			r.Target.QualifiedName == "ItOuter::ItInner"
	})

	// 别名与标签同名的内联定义：underlying 取标签名，不得泄漏定义体原文。
	testsupport.AssertMores(t, gc, "ItTagSame", constants.TypeUnderlyingWithQN, "ItTagSame")

	// 匿名内联类型：无 QN，不写 type_with_qn。
	for _, qn := range []string{"ItOuter::payload", "it_f()::local_anon", "it_f()::local_e"} {
		testsupport.AssertNoMores(t, gc, qn, constants.FieldTypeWithQN)
		testsupport.AssertNoMores(t, gc, qn, constants.VariableTypeWithQN)
	}
}

// TestBinderCppMultiWordPrimitive 多词基本类型识别为 PRIMITIVE，不落为外部类型。
func TestBinderCppMultiWordPrimitive(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/primitive", "*.cpp")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	for qn, want := range map[string]string{
		"P::a": "unsigned long long",
		"P::b": "long double",
		"P::c": "unsigned int",
		"P::d": "signed char",
		"P::e": "long long",
		"P::f": "int", // volatile 被剥离
	} {
		testsupport.AssertMores(t, gc, qn, constants.FieldTypeWithQN, want)
	}

	// 参数类型目标必须是 PRIMITIVE（而非外部 CLASS）。
	for _, want := range []string{"unsigned long long", "long double"} {
		name := want
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Parameter && r.Target.Kind == model.Primitive &&
				r.Target.QualifiedName == name
		})
	}
}

// TestBinderCppTemplateParamNoAlias 模板类型参数（多字符名 Dtype）不绑定同名 typedef：
// 返回值/参数/字段的 *_with_qn 保留裸名，而不是展开到同文件或其它文件的 typedef。
func TestBinderCppTemplateParamNoAlias(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/template_param", "*.cpp")
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "Blob::asum_data() const", constants.FunctionReturnTypeWithQN, "Dtype")
	testsupport.AssertMores(t, gc, "Blob::scale_data(Dtype)", constants.FunctionParametersWithQN,
		[]string{"Dtype scale_factor"})
	testsupport.AssertMores(t, gc, "Blob::data_", constants.FieldTypeWithQN, "Dtype")
}

// TestBinderCppTemplateParamAliasLeak 别名链展开到模板类型参数时停止：
// `using ParentType = P` 的 P 不能命中同文件另一类的 `using P = int;`。
func TestBinderCppTemplateParamAliasLeak(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "resolver/cpp/template_alias_leak", "*.cpp")
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "tal::Iterator::parent", constants.FieldTypeWithQN,
		"tal::Iterator::ParentType")
	testsupport.AssertMores(t, gc, "tal::Iterator::current", constants.FieldTypeWithQN,
		"tal::Iterator::CurrentType")
}

// TestBinderCppTransitiveUsing 传递 include 的命名空间感知 using：
// blob.hpp 经 base.hpp -> common.hpp 的 `using std::string;`（位于 namespace caffe）
// 把 string 解析为 std::string，而不是退化为全局短名。
func TestBinderCppTransitiveUsing(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/transitive_using", "*.hpp")
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "caffe::Blob::shape_string() const", constants.FunctionReturnTypeWithQN, "std::string")
}

// TestBinderCppGlobalUsing 前导 `::` 的 using 声明（`using ::ns::T;`）：
// tree-sitter 把外层 qualified_identifier 的 name 字段解析为内层限定名（`ns::T`），
// 需取最后一段作为短名并去掉目标前导 `::`；否则别名不注册，裸名 T 会退化为
// 全局短名命中其它文件的同名类型（如 gtest 的 proto2::Message）。
func TestBinderCppGlobalUsing(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "binder/cpp/global_using", "*.h")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "caffe::use(Message*)", constants.FunctionParametersWithQN,
		[]string{"google::protobuf::Message m"})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Parameter && r.Source.QualifiedName == "caffe::use(Message*)" &&
			r.Target.QualifiedName == "google::protobuf::Message" && r.Target.IsFormExternal
	})
}

// TestBinderCppNestedForwardDecl 类内前向声明（class Opaque;）应保留为 Class 元素，
// 字段类型 Opaque* 按 owner 词法作用域解析到 FwdOnly::Opaque。
func TestBinderCppNestedForwardDecl(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/cpp/class", "*.cpp")
	gc, _ := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "FwdOnly::ptr", constants.FieldTypeWithQN, "FwdOnly::Opaque")
}

// TestBinderCppUnnamedStructParam 无名形参 `struct S` 的标签是类型一部分，
// 不是参数名：parameters_with_qn 应为 S，PARAMETER 目标应为源码 struct S。
func TestBinderCppUnnamedStructParam(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "collector/c/param", "*.c")
	gc, rels := testsupport.RunExtraction(t, "x/cpp/testdata", paths)

	testsupport.AssertMores(t, gc, "unnamed(int,char*,S)", constants.FunctionParametersWithQN,
		[]string{"int", "char", "S"})
	testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Parameter && r.Source.QualifiedName == "unnamed(int,char*,S)" &&
			r.Target.QualifiedName == "S" && !r.Target.IsFormExternal
	})
}

// TestBinderCppTypeKindFilterAvoidsBlockVar 回归：typedef 别名展开为短名后，
// owner 作用域查找必须只接受类型元素。`segment_type` 展开为 `segment` 时，
// 块内同名变量 `segment` 不得抢先命中，变量类型应解析到真实 struct n::segment。
func TestBinderCppTypeKindFilterAvoidsBlockVar(t *testing.T) {
	gc, _ := testsupport.RunExtractionDir(t, "binder/binder_cpp_type_kind_filter_avoids_block_var")

	testsupport.AssertMores(t, gc, "n::Holder::f()::p", constants.VariableTypeWithQN, "n::segment")
}
