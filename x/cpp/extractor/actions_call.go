package extractor

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/symbol_resolver"
)

func (ac *actionCtx) handleCall(node coreast.Node) {
	fn := node.ChildByFieldName("function")
	if fn == nil {
		return
	}
	// `this->operator!=(x)`：function 字段退化为 `this`，运算符名在 ERROR 子节点。
	// 交给 Resolver 按整个 call 节点归一化为 this->operatorX 成员调用。
	resolveNode := fn
	if _, ok := helper.ThisOperatorCall(node, *ac.fCtx.SourceBytes()); ok {
		resolveNode = node
	}
	// 链式调用 `f()(a)(b)`：外层 call_expression 的 function 是内层
	// call_expression，被调者是「内层调用的返回值」而非最内层函数。
	// 内层已产出 CALL，这里不能把整条链都记成对最内层函数的重复调用。
	if fn.Kind() == "call_expression" {
		return
	}
	// 间接调用 `(*f())()`：被调者是 f() 返回指针的解引用，静态目标未知；
	// 内层 f() 已单独产出 CALL，这里不重复记为对 f 的调用。
	if isDerefOfCall(fn, *ac.fCtx.SourceBytes()) {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	// `(T)(x)`：tree-sitter 把带括号操作数的 C 风格强转解析为 call_expression
	// （function 为 parenthesized_expression）。括号内是已知类型时语义为 CAST；
	// 外部名（如 `(std::signbit)(x)`）保持原样，避免把函数名误判成类型。
	if fn.Kind() == "parenthesized_expression" && fn.NamedChildCount() == 1 {
		inner := fn.NamedChild(0)
		if t := ac.resolver.ResolveAction(ac.gc, ac.fCtx, inner, model.Cast); t != nil &&
			isTypeElementKind(t.Kind) && !t.IsFormExternal {
			ac.add(model.Cast, source, t, inner, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(inner, *ac.fCtx.SourceBytes()),
				constants.RelAstKind: "call_expression",
			})
			return
		}
	}
	// static_cast<T>(x) 等显式转换：语义为 CAST 而非 CALL。
	if isCastCall(fn, *ac.fCtx.SourceBytes()) {
		target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, fn, model.Call)
		if target != nil && target.Kind != model.Primitive {
			ac.add(model.Cast, source, target, fn, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(fn, *ac.fCtx.SourceBytes()),
				constants.RelAstKind: "call_expression",
			})
		}
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, resolveNode, model.Call)
	// 目标解析为类型：说明这是转换/typedef 构造（如 const_cast<T>(x)），语义为 CAST。
	if target != nil && isTypeElementKind(target.Kind) {
		ac.add(model.Cast, source, target, resolveNode, map[string]interface{}{
			constants.RelRawText: helper.GetNodeContent(resolveNode, *ac.fCtx.SourceBytes()),
			constants.RelAstKind: "call_expression",
		})
		return
	}
	// 函数式宏调用：解析器对未知调用会兜底为外部函数，故在外部兜底时改判宏。
	// 宏不展开，但「使用了哪个宏」是真实依赖。
	if target == nil || target.IsFormExternal {
		if m := ac.lookupMacro(macroCallNameNode(fn)); m != nil {
			ac.add(model.Use, source, m, fn, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(fn, *ac.fCtx.SourceBytes()),
				constants.RelAstKind: "call_expression",
			})
			return
		}
	}
	callMores := map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(resolveNode, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "call_expression",
	}
	// 经函数指针字段的间接调用：目标为方法槽，标记便于展示层区分直接/间接调用。
	if target != nil && target.Extra != nil {
		if slot, _ := target.Extra.Mores[constants.MethodIsFunctionPointerSlot].(bool); slot {
			callMores[constants.RelCallIsIndirect] = true
		}
	}
	ac.add(model.Call, source, target, resolveNode, callMores)
	ac.emitCallTemplateArgs(source, fn)
}

// isDerefOfCall 判断被调者是否是「函数调用结果指针的解引用」：
// `(*f())()` / `(*f(a))()` —— 括号包裹的 pointer_expression（operator `*`），
// 其操作数是 call_expression。此类间接调用的静态目标未知，不应记为对 f 的调用。
func isDerefOfCall(fn coreast.Node, src []byte) bool {
	n := fn
	for n != nil && n.Kind() == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if n == nil || n.Kind() != "pointer_expression" {
		return false
	}
	op := n.ChildByFieldName("operator")
	if op == nil || strings.TrimSpace(op.Utf8Text(src)) != "*" {
		return false
	}
	arg := n.ChildByFieldName("argument")
	for arg != nil && arg.Kind() == "parenthesized_expression" && arg.NamedChildCount() == 1 {
		arg = arg.NamedChild(0)
	}
	return arg != nil && arg.Kind() == "call_expression"
}

// overloadableBinaryOps 是建模为成员 operator 重载的二元运算符。
// 赋值类运算符是 assignment_expression，不在此列。
var overloadableBinaryOps = map[string]bool{
	"+": true, "-": true, "*": true, "/": true, "%": true,
	"==": true, "!=": true, "<": true, ">": true, "<=": true, ">=": true,
	"&&": true, "||": true, "&": true, "|": true, "^": true, "<<": true, ">>": true,
}

// handleBinaryOp 解析二元运算符重载：a + b → 左操作数类型的 operator+。
func (ac *actionCtx) handleBinaryOp(node coreast.Node) {
	op := ""
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch == nil || ch.IsNamed() {
			continue
		}
		if overloadableBinaryOps[ch.Kind()] {
			op = ch.Kind()
			break
		}
	}
	if op == "" {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveBinaryOperator(ac.gc, ac.fCtx, node, op)
	if target == nil {
		return
	}
	ac.add(model.Call, source, target, node, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(node, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "binary_expression",
	})
}

// macroCallNameNode 提取成员式宏调用的宏名节点：链式调用 `obj.MACRO(args)`
// 的函数位是 field_expression（`... .MACRO`），其 field 才是宏名；限定调用
// `ns::MACRO(args)` 取末段标识符。其它形态原样返回。
func macroCallNameNode(fn coreast.Node) coreast.Node {
	if fn == nil {
		return nil
	}
	switch fn.Kind() {
	case "parenthesized_expression":
		// C 风格类型转换的「函数位」是括号包裹的类型名：`(RETURN_TYPE)(x)`。
		// 若括号内是单个标识符且其为源码集内宏，按宏使用处理。
		if fn.NamedChildCount() == 1 {
			if c := fn.NamedChild(0); c != nil && c.Kind() == "identifier" {
				return c
			}
		}
	case "field_expression":
		if f := fn.ChildByFieldName("field"); f != nil {
			return f
		}
	case "qualified_identifier":
		for i := fn.NamedChildCount() - 1; i >= 0; i-- {
			if c := fn.NamedChild(i); c != nil {
				switch c.Kind() {
				case "identifier", "field_identifier", "type_identifier":
					return c
				}
			}
		}
	}
	return fn
}

// lookupMacro 按短名查找宏元素（本文件优先）。宏 QN 为裸宏名。
func (ac *actionCtx) lookupMacro(node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	name := strings.TrimSpace(helper.GetNodeContent(node, *ac.fCtx.SourceBytes()))
	if name == "" || strings.ContainsAny(name, ".:-><(") {
		return nil
	}
	if entries, ok := ac.fCtx.FindByShortName(name); ok {
		for _, e := range entries {
			if e.Element.Kind == model.Macro {
				return e.Element
			}
		}
	}
	for _, def := range ac.gc.FindByShortName(name) {
		if def.Element.Kind == model.Macro {
			return def.Element
		}
	}
	return nil
}

// lookupObjectMacro 按短名查找对象式宏（排除函数式宏）。
// 裸标识符使用位置只可能是对象式宏：函数式宏名后无 `(` 时不是宏调用，
// 否则同名函数式宏（如 gtest 的 TEST）会被误判为使用。
func (ac *actionCtx) lookupObjectMacro(node coreast.Node) *model.CodeElement {
	m := ac.lookupMacro(node)
	if m == nil {
		return nil
	}
	if fn, _ := m.GetMores()[constants.MacroIsFunctionLike].(bool); fn {
		return nil
	}
	return m
}

// emitCallTemplateArgs 提取调用表达式模板实参的类型依赖（make_shared<Foo>() → TYPE_ARG Foo）。
func (ac *actionCtx) emitCallTemplateArgs(source *model.CodeElement, fn coreast.Node) {
	fn = callTemplateName(fn)
	if fn == nil {
		return
	}
	var args coreast.Node
	for i := 0; i < fn.NamedChildCount(); i++ {
		if c := fn.NamedChild(i); c != nil && c.Kind() == "template_argument_list" {
			args = c
			break
		}
	}
	if args == nil {
		return
	}
	var tparams map[string]bool
	if source != nil {
		tparams = templateParamSet(source.GetMores())
	}
	for i := 0; i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg == nil || arg.Kind() != "type_descriptor" {
			continue
		}
		raw := helper.GetNodeContent(arg, *ac.fCtx.SourceBytes())
		// 模板类型参数（含 TYPED_TEST 的 TypeParam）不是真实类型依赖。
		if tparams[helper.BaseTypeName(raw)] {
			continue
		}
		// 非类型实参（constexpr 变量如 `align_up<co::cache_line_size>`）：
		// 精确 QN 命中项目内非类型元素时跳过。
		if sym := symbol_resolver.LookupAnySymbol(ac.gc, ac.fCtx, helper.BaseTypeName(raw)); sym != nil && !isTypeDependencyTarget(sym.Kind) {
			continue
		}
		target := ac.resolveTypeAt(arg, raw)
		if target == nil || !isTypeDependencyTarget(target.Kind) {
			continue
		}
		ac.add(model.TypeArg, source, target, arg, map[string]interface{}{
			constants.RelRawText: raw,
		})
	}
}

// callTemplateName 定位调用目标中的模板函数/方法节点。
// 限定名（std::make_shared<Foo>）、成员调用（obj.method<Foo>）与显式
// template 消歧（obj.template dep<Foo>）会把 template_function/template_method
// 包在 qualified_identifier / field_expression / dependent_name 内。
func callTemplateName(fn coreast.Node) coreast.Node {
	if fn == nil {
		return nil
	}
	switch fn.Kind() {
	case "template_function", "template_method":
		return fn
	case "qualified_identifier", "field_expression", "dependent_name":
		for i := 0; i < fn.NamedChildCount(); i++ {
			c := fn.NamedChild(i)
			if c == nil || c.Kind() == "template_argument_list" {
				continue
			}
			if n := callTemplateName(c); n != nil {
				return n
			}
		}
	}
	return nil
}

// isTypeElementKind 判断元素是否为类型（转换目标 / typedef 构造）。
func isTypeElementKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Struct, model.Enum, model.Type:
		return true
	}
	return false
}

// isCastCall 判断调用目标是否为 C++ 显式转换（static_cast 等）。
func isCastCall(fn coreast.Node, src []byte) bool {
	if fn == nil || fn.Kind() != "template_function" {
		return false
	}
	name := fn.ChildByFieldName("name")
	if name == nil {
		return false
	}
	switch strings.TrimSpace(name.Utf8Text(src)) {
	case "static_cast", "dynamic_cast", "const_cast", "reinterpret_cast":
		return true
	}
	return false
}

// handleNew 处理 C++ new 表达式。
