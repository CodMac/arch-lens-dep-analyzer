package extractor

import (
	"sort"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (ac *actionCtx) handleUse(node coreast.Node) {
	if !isUsePosition(node) {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, node, model.Use)
	if target == nil {
		// 对象式宏的使用：链接到 MACRO 元素。
		if m := ac.lookupObjectMacro(node); m != nil {
			ac.add(model.Use, source, m, node, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(node, *ac.fCtx.SourceBytes()),
				constants.RelAstKind: "identifier",
			})
		}
		return
	}
	switch target.Kind {
	case model.Variable, model.Field, model.EnumConstant:
	default:
		return
	}
	ac.add(model.Use, source, target, node, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(node, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "identifier",
	})
}

// handleUseComposite 处理复合左值的使用（w.count / Color::RED）。
// 这类节点由 field_expression / qualified_identifier 整体解析，其内部 identifier 已被
// isUsePosition 排除，故需在此单独处理。
func (ac *actionCtx) handleUseComposite(node coreast.Node) {
	if !isCompositeUsePosition(node) {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, node, model.Use)
	if target == nil {
		return
	}
	switch target.Kind {
	case model.Variable, model.Field, model.EnumConstant:
	default:
		return
	}
	if source.QualifiedName == target.QualifiedName {
		return
	}
	ac.add(model.Use, source, target, node, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(node, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: node.Kind(),
	})
}

// isFieldDefaultValue 判断节点是否为 field_declaration 的默认成员初始化值。
// 类内 `static const T x = Enum::V;` 的 default_value 是真实使用位置，
// 而同一 field_declaration 的 type/declarator 不是。
func isFieldDefaultValue(node coreast.Node) bool {
	p := node.Parent()
	if p == nil || p.Kind() != "field_declaration" {
		return false
	}
	dv := p.ChildByFieldName("default_value")
	return dv != nil && dv.Equal(node)
}

// isCompositeUsePosition 判定复合左值节点是否处于「使用」位置。
func isCompositeUsePosition(node coreast.Node) bool {
	p := node.Parent()
	if p == nil {
		return false
	}
	if p.Kind() == "field_declaration" {
		return isFieldDefaultValue(node)
	}
	switch p.Kind() {
	case "assignment_expression":
		// 赋值左侧由 handleAssign 处理，避免重复。
		if l := p.ChildByFieldName("left"); l != nil && l.Equal(node) {
			return false
		}
	case "init_declarator":
		// 声明器位置（变量名）非使用；value 位置（初始化表达式）是使用。
		if d := p.ChildByFieldName("declarator"); d != nil && d.Equal(node) {
			return false
		}
	case "declaration", "field_declaration", "parameter_declaration",
		"optional_parameter_declaration", "variadic_parameter_declaration", "variadic_declarator",
		"type_definition", "alias_declaration", "qualified_identifier",
		"call_expression", "field_expression", "template_argument_list",
		"base_class_clause", "namespace_definition", "using_declaration":
		return false
	}
	return true
}

// isUsePosition 判定 identifier 是否处于「使用」位置。
func isUsePosition(node coreast.Node) bool {
	p := node.Parent()
	if p == nil {
		return false
	}
	// 声明点（declarator 的 name）。
	if name := p.ChildByFieldName("name"); name != nil && name.Equal(node) {
		return false
	}
	// assignment_expression 的左侧由 handleAssign 处理，避免重复产 USE。
	if p.Kind() == "assignment_expression" {
		if l := p.ChildByFieldName("left"); l != nil && l.Equal(node) {
			return false
		}
	}
	// init_declarator 的 declarator 是声明点，value 是初始化表达式（使用）。
	if p.Kind() == "init_declarator" {
		if d := p.ChildByFieldName("declarator"); d != nil && d.Equal(node) {
			return false
		}
	}
	// range-for 的循环变量（`for (int v : xs)` 的 v）是声明点，不是使用。
	if p.Kind() == "for_range_loop" {
		if d := p.ChildByFieldName("declarator"); d != nil && d.Equal(node) {
			return false
		}
	}
	// field_declaration 的默认成员初始化值是使用位置，type/declarator 不是。
	if p.Kind() == "field_declaration" {
		return isFieldDefaultValue(node)
	}
	switch p.Kind() {
	case "declaration", "field_declaration", "parameter_declaration",
		"optional_parameter_declaration", "variadic_parameter_declaration",
		"variadic_declarator", "function_declarator", "structured_binding_declarator",
		"pointer_declarator", "reference_declarator", "array_declarator",
		"type_definition", "alias_declaration", "preproc_def", "preproc_function_def",
		"qualified_identifier", "namespace_definition", "template_parameter_list",
		"struct_specifier", "class_specifier", "enum_specifier", "enumerator",
		"call_expression", "field_expression", "lambda_expression",
		"preproc_ifdef", "preproc_if", "preproc_elif", "preproc_defined", "preproc_call":
		return false
	}
	// 类型位置（type 字段）。
	if t := p.ChildByFieldName("type"); t != nil && t.Equal(node) {
		return false
	}
	return true
}

// sourceOf 向上定位关系发起者（函数/方法/Lambda/块/字段/全局变量）。
// 局部变量不作为发起者：其声明内的动作（初始化表达式）归属所在函数，
// 与 Java「局部变量不是 source kind」语义一致。
func (ac *actionCtx) sourceOf(node coreast.Node) *model.CodeElement {
	return innermostSpan(ac.sources, node.StartByte(), node.EndByte())
}

// buildSpanIndexes 为文件定义构建「关系发起者」与「声明作用域」两套区间索引。
func buildSpanIndexes(fCtx core.FileContext) (sources, scopes []spanEntry) {
	for _, entry := range fCtx.Definitions() {
		if entry.Node == nil {
			continue
		}
		s, e := entry.Node.StartByte(), entry.Node.EndByte()
		item := spanEntry{start: s, end: e, elem: entry.Element}
		if isSourceKind(entry.Element) {
			sources = append(sources, item)
		}
		if isScopeKind(entry.Element) {
			scopes = append(scopes, item)
		}
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].start < sources[j].start })
	sort.Slice(scopes, func(i, j int) bool { return scopes[i].start < scopes[j].start })
	return sources, scopes
}

// innermostSpan 返回包含 [start,end] 的最小跨度元素。
// spans 按 start 升序，二分定位起点不超过 start 的前缀后向前扫描。
func innermostSpan(spans []spanEntry, start, end int) *model.CodeElement {
	hi := sort.Search(len(spans), func(i int) bool { return spans[i].start > start })
	var best *model.CodeElement
	bestSpan := -1
	for i := hi - 1; i >= 0; i-- {
		sp := spans[i]
		if end <= sp.end {
			if span := sp.end - sp.start; bestSpan < 0 || span < bestSpan {
				bestSpan, best = span, sp.elem
			}
		}
	}
	return best
}

func isSourceKind(elem *model.CodeElement) bool {
	switch elem.Kind {
	case model.Function, model.Method, model.Lambda, model.ScopeBlock, model.Field:
		return true
	case model.Variable:
		// 仅全局变量可作为关系发起者（其初始化表达式归属变量自身）。
		if elem.Extra == nil {
			return false
		}
		isGlobal, _ := elem.Extra.Mores[constants.VariableIsGlobal].(bool)
		return isGlobal
	}
	return false
}

// =============================================================================
// 辅助
// =============================================================================

func isFunctionKind(k model.ElementKind) bool {
	switch k {
	case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
		return true
	}
	return false
}
