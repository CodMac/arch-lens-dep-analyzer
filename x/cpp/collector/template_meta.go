package collector

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// typedTestMacroOf 报告 node 是否为类型参数化测试宏（TYPED_TEST/TYPED_TEST_P）
// 合成出的函数定义。其返回类型位保留宏名作为标记（见 preproc.normalizeTestMacros）。
func typedTestMacroOf(node coreast.Node, src []byte) bool {
	if node.Kind() != "function_definition" {
		return false
	}
	t := node.ChildByFieldName("type")
	if t == nil {
		return false
	}
	return preproc.IsTypedTestMacroName(strings.TrimSpace(helper.GetNodeContent(t, src)))
}

// markTemplateMeta 记录模板特化/实例化元数据：
//   - 本节点即特化声明（Box<int>）时标记 TemplateIsSpecialization 并记录实参；
//     同时把源码原文聚合到同 QN 的主模板元素（fCtx 中已存在的另一元素）。
//   - 位于特化声明内的成员：标记来源并记录所属特化实参。
func markTemplateMeta(elem *model.CodeElement, node coreast.Node, src []byte, tmplParams string, specArgs []string, fCtx core.FileContext) {
	if elem == nil || node == nil {
		return
	}
	mores := elem.GetMores()

	// 本节点即特化声明：把原文聚合到同 QN 的存活元素（主模板）上。
	// 类外成员定义 `template<class T> void Box<T>::f()` 的声明名含 `<T>`，
	// 但 T 是模板形参而非具体实参，主模板定义不得标记为特化。
	if name := declarator.TemplateDeclName(node, src); name != "" {
		if args := helper.TemplateArgs(name); len(args) > 0 && !allArgsAreTemplateParams(args, tmplParams) {
			mores[constants.TemplateIsSpecialization] = true
			mores[constants.TemplateSpecializationArgs] = args
			if fCtx != nil {
				if existing, ok := fCtx.FindByQualifiedName(elem.QualifiedName); ok &&
					existing.Element != nil && existing.Element != elem &&
					existing.Element.Kind == elem.Kind {
					appendTemplateSpecialization(existing.Element, name)
				}
			}
		}
	}

	// 特化声明自身/其成员：标记来源并记录所属特化实参。
	if specArgs != nil {
		mores[constants.TemplateIsSpecialization] = true
		if len(specArgs) > 0 {
			mores[constants.TemplateSpecializationArgs] = specArgs
		}
	}
}

// allArgsAreTemplateParams 判断声明名中的模板实参是否全部就是外层模板形参。
// 例：`template<class T> void Box<T>::f()` 的 args=[T]、tmplParams=<class T>，
// 这是主模板的类外成员定义，不是特化；偏特化 `Box<T*>`、显式特化 `Box<int>`
// 的实参不是单个形参名，仍按特化处理。
func allArgsAreTemplateParams(args []string, tmplParams string) bool {
	params := templateParamNames(tmplParams)
	if len(params) == 0 {
		return false
	}
	for _, arg := range args {
		if !params[strings.TrimSpace(arg)] {
			return false
		}
	}
	return true
}

// templateParamNames 提取模板形参名：`<class T, int N = 3, typename... Args>`
// -> {T, N, Args}。只取每项的最后一个标识符，避免把 `int`/`class` 当形参名。
func templateParamNames(tmplParams string) map[string]bool {
	items := helper.TemplateArgs(tmplParams)
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]bool, len(items))
	for _, item := range items {
		if i := strings.Index(item, "="); i >= 0 {
			item = item[:i]
		}
		i := len(item) - 1
		for i >= 0 && !isCppIdentChar(item[i]) {
			i--
		}
		end := i + 1
		for i >= 0 && isCppIdentChar(item[i]) {
			i--
		}
		if end > i+1 {
			out[item[i+1:end]] = true
		}
	}
	return out
}

func isCppIdentChar(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

// appendTemplateSpecialization 把特化声明原文追加到主模板元素的聚合列表（去重）。
func appendTemplateSpecialization(elem *model.CodeElement, name string) {
	mores := elem.GetMores()
	var list []string
	if v, ok := mores[constants.TemplateSpecializations].([]string); ok {
		list = v
	}
	for _, s := range list {
		if s == name {
			return
		}
	}
	mores[constants.TemplateSpecializations] = append(list, name)
}
