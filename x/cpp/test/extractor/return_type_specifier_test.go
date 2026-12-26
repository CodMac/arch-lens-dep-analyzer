package extractor_test

import (
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	testsupport "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// TestExtractorReturnTypeSpecifierStripped 覆盖「非类型声明说明符被 tree-sitter 并入
// 返回类型节点」的同类场景：`unsigned constexpr f()` 被解析为单个 sized_type_specifier
// "unsigned constexpr"，constexpr 若不剥离会污染 return_type / return_decl_type，
// 使 return_type_with_qn 为空、RETURN 关系丢失。
//
// 穷举的同类形态：类型在前 constexpr 在后（吸收）、constexpr 在前（独立 qualifier）、
// 存储类说明符（static/inline）、类内方法，均须得到干净返回类型且 RETURN 存在。
func TestExtractorReturnTypeSpecifierStripped(t *testing.T) {
	gc, rels := testsupport.RunExtractionDir(t, "extractor/return_type_specifier")

	cases := []struct{ qn, wantRaw string }{
		{"ret_unsigned_trail(const char)", "unsigned"},
		{"ret_long_trail()", "long"},
		{"ret_ull_trail()", "unsigned long long"},
		{"ret_signed_trail()", "signed"},
		{"ret_short_trail()", "short"},
		{"ret_constexpr_prefix()", "int"},
		{"ret_inline_constexpr_prefix()", "unsigned long"},
		{"ret_static_inline()", "int"},
		{"Holder::value() const", "unsigned"},
		{"Holder::value_long() const", "long"},
	}
	for _, c := range cases {
		elem := testsupport.FindDef(t, gc, c.qn)
		mores := elem.GetMores()
		raw, _ := mores[constants.FunctionReturnType].(string)
		if raw != c.wantRaw {
			t.Errorf("%s return_type = %q, want %q", c.qn, raw, c.wantRaw)
		}
		if strings.Contains(raw, "constexpr") {
			t.Errorf("%s return_type leaks constexpr: %q", c.qn, raw)
		}
		declRaw, _ := mores[constants.FunctionReturnDeclType].(string)
		if strings.Contains(declRaw, "constexpr") {
			t.Errorf("%s return_decl_type leaks constexpr: %q", c.qn, declRaw)
		}
		if qn, _ := mores[constants.FunctionReturnTypeWithQN].(string); qn == "" {
			t.Errorf("%s return_type_with_qn empty (unresolved return type)", c.qn)
		}
		testsupport.FindRel(t, rels, func(r *model.DependencyRelation) bool {
			return r.Type == model.Return && r.Source != nil && r.Source.QualifiedName == c.qn
		})
	}
}
