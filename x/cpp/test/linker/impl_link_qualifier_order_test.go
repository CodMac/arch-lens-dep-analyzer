package linker_test

import (
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	testsupport "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// TestLinkerCppImplLinkQualifierOrder 覆盖「基类型区 cv/原子限定符书写顺序不同导致
// 声明/定义签名 QN 不一致」的缺陷族：`const unsigned` 与 `unsigned const` 是同一类型，
// 规范化后必须得到相同 QN 并配对出 IMPL_LINK（定义 → 声明），同时返回类型 / 变量类型
// 解析不受污染。
//
// 同类形态穷举：单 cv、cv 组合、指针 cv、const 指针返回类型、指针参数的引用/方法
// 尾随 const、全局变量声明/定义。
func TestLinkerCppImplLinkQualifierOrder(t *testing.T) {
	paths := testsupport.ResolvePaths(t, "linker/cpp/impl_qualifier_order", "*.hpp", "*.cpp")
	ec := testsupport.RunPipeline(t, "x/cpp/testdata", paths, core.LevelRaw)

	// 1) 函数/方法：定义与声明必须配对出 IMPL_LINK，且 QN 已规范为限定符前置。
	funcQNs := []string{
		"qo::east_const(const unsigned)",
		"qo::multi(const volatile unsigned)",
		"qo::ptr_east(const char*)",
		"qo::ret_ptr()",
		"qo::spec_order(unsigned long)",
		"qo::spec_short(unsigned short)",
		"qo::spec_ret()",
		"qo::S::m(const int*) const",
	}
	for _, qn := range funcQNs {
		qn := qn
		link := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
			return r.Type == model.ImplLink && r.Source != nil && r.Source.QualifiedName == qn
		})
		if link.Target == nil || link.Target.QualifiedName != qn {
			t.Errorf("%s ImplLink target QN mismatch: %v", qn, link.Target)
		}
		// 签名 QN 不得残留非规范的「类型在前、限定符在后」拼写。
		for _, bad := range []string{"unsigned const", "unsigned volatile", "int const", "char const", "long unsigned", "int unsigned", "short unsigned"} {
			if strings.Contains(qn, bad) {
				t.Errorf("QN leaks non-canonical qualifier order %q: %q", bad, qn)
			}
		}
	}

	// 2) 返回类型解析：const 指针返回类型的 return_type_with_qn 非空（const int* → int）。
	ret := testsupport.FindDef(t, ec.GC, "qo::ret_ptr()")
	if got, _ := ret.GetMores()[constants.FunctionReturnTypeWithQN].(string); got == "" {
		t.Errorf("qo::ret_ptr return_type_with_qn empty")
	}
	if raw, _ := ret.GetMores()[constants.FunctionReturnType].(string); raw != "int" {
		t.Errorf("qo::ret_ptr return_type = %q, want int", raw)
	}
	specRet := testsupport.FindDef(t, ec.GC, "qo::spec_ret()")
	if raw, _ := specRet.GetMores()[constants.FunctionReturnType].(string); raw != "unsigned long" {
		t.Errorf("qo::spec_ret return_type = %q, want unsigned long", raw)
	}
	if decl, _ := specRet.GetMores()[constants.FunctionReturnDeclType].(string); decl != "unsigned long" {
		t.Errorf("qo::spec_ret return_decl_type = %q, want unsigned long", decl)
	}

	// 3) 全局变量：定义/声明配对，raw_type 规范为 `const unsigned`。
	varRel := testsupport.FindRel(t, ec.Relations, func(r *model.DependencyRelation) bool {
		return r.Type == model.ImplLink && r.Source != nil && r.Source.QualifiedName == "qo::g_global"
	})
	if varRel.Target == nil || varRel.Target.QualifiedName != "qo::g_global" {
		t.Errorf("g_global ImplLink not paired: %v", varRel.Target)
	}
	gv := testsupport.FindDef(t, ec.GC, "qo::g_global")
	if raw, _ := gv.GetMores()[constants.VariableRawType].(string); raw != "const unsigned" {
		t.Errorf("qo::g_global raw_type = %q, want const unsigned", raw)
	}
}
