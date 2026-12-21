package collector_test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// =============================================================================
// 20. 展示层字段边界（NamespaceQN / EnclosingQN / TypeQN）
// =============================================================================

// TestCollectorCppDisplayFieldsEdge 逐场景断言展示层三字段的边界行为。
func TestCollectorCppDisplayFieldsEdge(t *testing.T) {
	t.Run("namespace 全形态", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "display")

		// 三层嵌套 namespace
		testsupport.AssertDisplayFields(t, gc, "ns_outer", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "ns_outer::ns_middle", "ns_outer", "ns_outer", "")
		testsupport.AssertDisplayFields(t, gc, "ns_outer::ns_middle::ns_inner", "ns_outer::ns_middle", "ns_outer::ns_middle", "")
		testsupport.AssertDisplayFields(t, gc, "ns_outer::ns_middle::ns_inner::DeepType",
			"ns_outer::ns_middle::ns_inner", "ns_outer::ns_middle::ns_inner",
			"ns_outer::ns_middle::ns_inner::DeepType")
		testsupport.AssertDisplayFields(t, gc, "ns_outer::ns_middle::ns_inner::DeepType::d",
			"ns_outer::ns_middle::ns_inner", "ns_outer::ns_middle::ns_inner::DeepType",
			"ns_outer::ns_middle::ns_inner::DeepType")
		// C++17 嵌套写法：每个前缀都是真实 namespace 元素
		testsupport.AssertDisplayFields(t, gc, "ns_modern", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "ns_modern::ns_sub", "ns_modern", "ns_modern", "")
		testsupport.AssertDisplayFields(t, gc, "ns_modern::ns_sub::ModernType",
			"ns_modern::ns_sub", "ns_modern::ns_sub", "ns_modern::ns_sub::ModernType")
		// inline namespace
		testsupport.AssertDisplayFields(t, gc, "ns_inline::v1", "ns_inline", "ns_inline", "")
		testsupport.AssertDisplayFields(t, gc, "ns_inline::v1::InlineType",
			"ns_inline::v1", "ns_inline::v1", "ns_inline::v1::InlineType")
		// 匿名 namespace
		testsupport.AssertDisplayFields(t, gc, "$anon", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "$anon::anon_var", "$anon", "$anon", "")
		testsupport.AssertDisplayFields(t, gc, "$anon::AnonType", "$anon", "$anon", "$anon::AnonType")
		// 重开 namespace：同名即同一实体，不产生 $N，子元素前缀保持 ns_reopen
		testsupport.AssertDisplayFields(t, gc, "ns_reopen::First", "ns_reopen", "ns_reopen", "ns_reopen::First")
		testsupport.AssertNoDef(t, gc, "ns_reopen$2")
		testsupport.AssertDisplayFields(t, gc, "ns_reopen::Second", "ns_reopen", "ns_reopen", "ns_reopen::Second")
		testsupport.AssertDisplayFields(t, gc, "ns_reopen::Second::b", "ns_reopen", "ns_reopen::Second", "ns_reopen::Second")
	})

	t.Run("类型全形态", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "display")

		// 三层嵌套 struct：TypeQN 恒为最外层 L1
		testsupport.AssertDisplayFields(t, gc, "ty::L1", "ty", "ty", "ty::L1")
		testsupport.AssertDisplayFields(t, gc, "ty::L1::L2", "ty", "ty::L1", "ty::L1")
		testsupport.AssertDisplayFields(t, gc, "ty::L1::L2::L3", "ty", "ty::L1::L2", "ty::L1")
		testsupport.AssertDisplayFields(t, gc, "ty::L1::L2::L3::deep", "ty", "ty::L1::L2::L3", "ty::L1")
		// union / enum
		testsupport.AssertDisplayFields(t, gc, "ty::U", "ty", "ty", "ty::U")
		testsupport.AssertDisplayFields(t, gc, "ty::U::ui", "ty", "ty::U", "ty::U")
		testsupport.AssertDisplayFields(t, gc, "ty::ScopedE", "ty", "ty", "ty::ScopedE")
		testsupport.AssertDisplayFields(t, gc, "ty::ScopedE::A", "ty", "ty::ScopedE", "ty::ScopedE")
		testsupport.AssertDisplayFields(t, gc, "ty::PlainE::P_A", "ty", "ty::PlainE", "ty::PlainE")
		// 模板类内嵌套
		testsupport.AssertDisplayFields(t, gc, "ty::Box", "ty", "ty", "ty::Box")
		testsupport.AssertDisplayFields(t, gc, "ty::Box::Nested", "ty", "ty::Box", "ty::Box")
		testsupport.AssertDisplayFields(t, gc, "ty::Box::Nested::n", "ty", "ty::Box::Nested", "ty::Box")
		testsupport.AssertDisplayFields(t, gc, "ty::Box::get()", "ty", "ty::Box", "ty::Box")
		// 模板特化：QN 剥离实参
		testsupport.AssertDisplayFields(t, gc, "ty::Box::special", "ty", "ty::Box", "ty::Box")

		// 匿名承载：typedef 名 / 变量名 / 字段名 —— 均无具名宿主类型
		testsupport.AssertDisplayFields(t, gc, "AnonPoint", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "AnonPoint::tx", "", "AnonPoint", "")
		testsupport.AssertDisplayFields(t, gc, "anon_obj", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "anon_obj::vx", "", "anon_obj", "")
		// 匿名 union 挂在具名 struct 字段下：宿主类型为外层 struct
		testsupport.AssertDisplayFields(t, gc, "WithUnion::payload", "", "WithUnion", "WithUnion")
		testsupport.AssertDisplayFields(t, gc, "WithUnion::payload::as_int", "", "WithUnion::payload", "WithUnion")
		testsupport.AssertDisplayFields(t, gc, "OuterHolder::pair::pair_a", "", "OuterHolder::pair", "OuterHolder")
	})

	t.Run("局部类型", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "display")

		// 方法内局部类型：TypeQN=宿主类
		testsupport.AssertDisplayFields(t, gc, "lc::Host::methodWithLocal()::LocalInMethod",
			"lc", "lc::Host::methodWithLocal()", "lc::Host")
		testsupport.AssertDisplayFields(t, gc, "lc::Host::methodWithLocal()::LocalInMethod::x",
			"lc", "lc::Host::methodWithLocal()::LocalInMethod", "lc::Host")
		testsupport.AssertDisplayFields(t, gc, "lc::Host::methodWithLocal()::LocalEnumInMethod::LE_A",
			"lc", "lc::Host::methodWithLocal()::LocalEnumInMethod", "lc::Host")
		// 自由函数内局部类型：无具名宿主类型，TypeQN 为空
		testsupport.AssertDisplayFields(t, gc, "freeFnWithLocal()::LocalInFree",
			"", "freeFnWithLocal()", "")
		testsupport.AssertDisplayFields(t, gc, "freeFnWithLocal()::LocalInFree::z",
			"", "freeFnWithLocal()::LocalInFree", "")
		testsupport.AssertDisplayFields(t, gc, "freeFnWithLocal()::block$1::LocalInBlock",
			"", "freeFnWithLocal()::block$1", "")
		// lambda 内局部类型：无具名宿主类型
		testsupport.AssertDisplayFields(t, gc, "lambdaWithLocal()::lambda$1::LocalInLambda",
			"", "lambdaWithLocal()::lambda$1", "")
		// 局部类套局部类
		testsupport.AssertDisplayFields(t, gc, "localInLocal()::OuterLocal",
			"", "localInLocal()", "")
		testsupport.AssertDisplayFields(t, gc, "localInLocal()::OuterLocal::deepen()::InnerLocal",
			"", "localInLocal()::OuterLocal::deepen()", "")
	})

	t.Run("跨文件类外定义", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "display")

		// 有 namespace 块：正常
		testsupport.AssertDisplayFields(t, gc, "ool::Service::member(int)", "ool", "ool::Service", "ool::Service")
		testsupport.AssertDisplayFields(t, gc, "ool::Service::Service()", "ool", "ool::Service", "ool::Service")
		testsupport.AssertDisplayFields(t, gc, "ool::Service::~Service()", "ool", "ool::Service", "ool::Service")
		testsupport.AssertDisplayFields(t, gc, "ool::Service::operator=(const Service&)",
			"ool", "ool::Service", "ool::Service")
		testsupport.AssertDisplayFields(t, gc, "ool::Service::staticMember(int)", "ool", "ool::Service", "ool::Service")
		testsupport.AssertDisplayFields(t, gc, "ool::freeFn(int)", "ool", "ool", "")
		testsupport.AssertDisplayFields(t, gc, "ool::nested::Inner::innerMethod(int)",
			"ool::nested", "ool::nested::Inner", "ool::nested::Inner")

		// 无 namespace 块：从 QN 结构推导
		testsupport.AssertDisplayFields(t, gc, "GlobalCls::method(int)", "", "GlobalCls", "GlobalCls")
		testsupport.AssertDisplayFields(t, gc, "globalFreeFn(int)", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "ool_no_block::Remote::method(int)",
			"ool_no_block", "ool_no_block::Remote", "ool_no_block::Remote")
		testsupport.AssertDisplayFields(t, gc, "ool_no_block::Remote::Remote()",
			"ool_no_block", "ool_no_block::Remote", "ool_no_block::Remote")
		testsupport.AssertDisplayFields(t, gc, "ool_no_block::Remote::~Remote()",
			"ool_no_block", "ool_no_block::Remote", "ool_no_block::Remote")
	})

	t.Run("纯 C 文件", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "display")

		// C 无 namespace：NamespaceQN 恒空
		testsupport.AssertDisplayFields(t, gc, "CStruct", "", "", "CStruct")
		testsupport.AssertDisplayFields(t, gc, "CStruct::a", "", "CStruct", "CStruct")
		testsupport.AssertDisplayFields(t, gc, "CTypedef", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "CTypedef::x", "", "CTypedef", "")
		testsupport.AssertDisplayFields(t, gc, "CEnum::C_A", "", "CEnum", "CEnum")
		testsupport.AssertDisplayFields(t, gc, "CUnion::ui", "", "CUnion", "CUnion")
		testsupport.AssertDisplayFields(t, gc, "c_global", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "c_func()", "", "", "")
		testsupport.AssertDisplayFields(t, gc, "c_func()::local", "", "c_func()", "")
		testsupport.AssertDisplayFields(t, gc, "c_func()::CLocal", "", "c_func()", "")
	})

	t.Run("杂项", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "display")

		// 全局变量 / 多声明器：无宿主类型
		testsupport.AssertDisplayFields(t, gc, "misc::g_var", "misc", "misc", "")
		testsupport.AssertDisplayFields(t, gc, "misc::multi_a", "misc", "misc", "")
		testsupport.AssertDisplayFields(t, gc, "misc::multi_ptr", "misc", "misc", "")
		// = default / = delete / 运算符
		testsupport.AssertDisplayFields(t, gc, "misc::Defaulted::Defaulted()", "misc", "misc::Defaulted", "misc::Defaulted")
		testsupport.AssertDisplayFields(t, gc, "misc::Defaulted::Defaulted(const Defaulted&)",
			"misc", "misc::Defaulted", "misc::Defaulted")
		testsupport.AssertDisplayFields(t, gc, "misc::Operated::operator+=(int)", "misc", "misc::Operated", "misc::Operated")
		testsupport.AssertDisplayFields(t, gc, "misc::Operated::operator bool() const", "misc", "misc::Operated", "misc::Operated")
		// extern "C"
		testsupport.AssertDisplayFields(t, gc, "misc::c_linkage_fn(int)", "misc", "misc", "")
		testsupport.AssertDisplayFields(t, gc, "misc::c_linkage_var", "misc", "misc", "")
	})

	t.Run("File 元素三字段为空", func(t *testing.T) {
		gc := testsupport.CollectCpp(t, "display")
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
