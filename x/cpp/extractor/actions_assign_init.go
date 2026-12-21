package extractor

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (ac *actionCtx) handleAssign(node coreast.Node) {
	left := node.ChildByFieldName("left")
	if left == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, left, model.Assign)
	// 下标/调用结果赋值（blob->mutable_cpu_data()[i] = v）会解析到方法。
	// 回退到基对象变量，避免产 ASSIGN→METHOD。
	if !isAssignTargetKind(target) {
		if root := assignRoot(left); root != nil && !root.Equal(left) {
			target = ac.resolver.ResolveAction(ac.gc, ac.fCtx, root, model.Assign)
		}
	}
	if !isAssignTargetKind(target) {
		return
	}
	op := ""
	if o := node.ChildByFieldName("operator"); o != nil {
		op = o.Utf8Text(*ac.fCtx.SourceBytes())
	}
	ac.add(model.Assign, source, target, left, map[string]interface{}{
		constants.RelRawText:        helper.GetNodeContent(left, *ac.fCtx.SourceBytes()),
		constants.RelAstKind:        "assignment_expression",
		constants.RelAssignOperator: op,
	})
}

// isAssignTargetKind 判断元素是否可作为赋值目标。
func isAssignTargetKind(e *model.CodeElement) bool {
	if e == nil {
		return false
	}
	return e.Kind == model.Variable || e.Kind == model.Field
}

// assignRoot 沿下标/调用/成员访问向下找到赋值的基对象节点。
// 例：blob->mutable_cpu_data()[i] → identifier(blob)。
func assignRoot(node coreast.Node) coreast.Node {
	cur := node
	for cur != nil {
		switch cur.Kind() {
		case "subscript_expression", "pointer_expression":
			cur = cur.ChildByFieldName("argument")
		case "parenthesized_expression":
			// parenthesized_expression 无字段名，取唯一具名子节点。
			if cur.NamedChildCount() == 0 {
				return nil
			}
			cur = cur.NamedChild(0)
		case "call_expression":
			cur = cur.ChildByFieldName("function")
		case "field_expression":
			// `this->field` 本身就是赋值的基对象（字段）；继续下钻到 this 会
			// 丢失字段，导致 `this->field[i] = v` 漏产 ASSIGN。
			if arg := cur.ChildByFieldName("argument"); arg != nil && (arg.Kind() == "this" || arg.Kind() == "this_expression") {
				return cur
			}
			cur = cur.ChildByFieldName("argument")
		case "binary_expression":
			// 指针算术解引用赋值 `*(p + i) = v`：基对象是左操作数 p。
			cur = cur.ChildByFieldName("left")
		case "update_expression":
			// `*(p++) = v` / `*(++p) = v`：基对象是自增/自减的操作数 p。
			cur = cur.ChildByFieldName("argument")
		default:
			return cur
		}
	}
	return nil
}

// handleInit 处理变量初始化（int x = expr; / Point p{...}）。
func (ac *actionCtx) handleInit(node coreast.Node) {
	decl := node.ChildByFieldName("declarator")
	value := node.ChildByFieldName("value")
	if decl == nil || value == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, decl, model.Assign)
	ac.add(model.Assign, source, target, decl, map[string]interface{}{
		constants.RelRawText:             helper.GetNodeContent(decl, *ac.fCtx.SourceBytes()),
		constants.RelAstKind:             "init_declarator",
		constants.RelAssignIsInitializer: true,
	})

	// 栈对象构造：T x(args) / T x{args} 调用构造器（与 new T(...) 同语义）。
	if value.Kind() != "argument_list" && value.Kind() != "initializer_list" {
		return
	}
	p := node.Parent()
	if p == nil {
		return
	}
	typeNode := p.ChildByFieldName("type")
	if typeNode == nil {
		return
	}
	typ := ac.resolveTypeAt(typeNode, helper.GetNodeContent(typeNode, *ac.fCtx.SourceBytes()))
	if typ == nil {
		return
	}
	if ctor := ac.constructorOf(typ, value.NamedChildCount()); ctor != nil {
		ac.add(model.Call, source, ctor, node, map[string]interface{}{
			constants.RelRawText: typ.Name,
			constants.RelAstKind: "init_declarator",
		})
	}
}

// callWithArgsResolver 是可选能力：显式提供实参列表节点的调用解析。
// most vexing parse 的调用在语法上没有 call_expression，需要单独传入实参节点。
type callWithArgsResolver interface {
	ResolveActionWithArgs(gc core.GlobalContext, fc core.FileContext, node coreast.Node, args coreast.Node, relType model.DependencyType) *model.CodeElement
}

// handleVexingInit 处理 most vexing parse 形式的变量构造：
// `T x(Y(a, b));` 被 tree-sitter 解析为函数声明，语义是变量 x 用 Y(a, b) 初始化。
// 产出 Y 的 CALL 与各实参的 USE（collector 已把 x 重分类为 VARIABLE）。
func (ac *actionCtx) handleVexingInit(node coreast.Node) {
	decl := node.ChildByFieldName("declarator")
	typeNode, args, ok := helper.VexingInit(decl, *ac.fCtx.SourceBytes())
	if !ok {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	src := *ac.fCtx.SourceBytes()
	// 多参数形态的 typeNode 是声明的类型（T x(a, b)），按栈对象构造解析构造器；
	// 单参数形态的 typeNode 是函数类型参数（T x(Y(a))），按被调者解析。
	var callee *model.CodeElement
	if p := typeNode.Parent(); p != nil && p.Kind() == "declaration" {
		typ := ac.resolveTypeAt(typeNode, helper.GetNodeContent(typeNode, src))
		callee = ac.constructorOf(typ, args.NamedChildCount())
	} else {
		callee = ac.resolver.ResolveActionWithArgs(ac.gc, ac.fCtx, typeNode, args, model.Call)
	}
	// 被调者是函数式宏（`Container temp(EASTL_MOVE(a))`）：解析器兜底为外部
	// 函数时改判 USE→MACRO。
	if callee == nil || callee.IsFormExternal {
		if m := ac.lookupMacro(macroCallNameNode(typeNode)); m != nil {
			ac.add(model.Use, source, m, typeNode, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(typeNode, src),
				constants.RelAstKind: "call_expression",
			})
			callee = nil
		}
	}
	if callee != nil {
		ac.add(model.Call, source, callee, typeNode, map[string]interface{}{
			constants.RelRawText: helper.GetNodeContent(typeNode, src),
			constants.RelAstKind: "vexing_init",
		})
	}
	for i := 0; i < args.NamedChildCount(); i++ {
		p := args.NamedChild(i)
		if p == nil {
			continue
		}
		argType := p.ChildByFieldName("type")
		if argType == nil {
			continue
		}
		// 函数调用实参 f(...)：tree-sitter 把它解析为「返回 f 的函数类型参数」
		// （type + abstract_function_declarator），语义是 CALL f 而非 USE f。
		if isCallShapedArg(p) {
			target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, argType, model.Call)
			// 函数式宏（`T temp(EASTL_MOVE(a))`）：解析器对未知调用兜底为外部
			// 函数，故在外部兜底时改判 USE→MACRO，与普通调用表达式一致。
			if target == nil || target.IsFormExternal {
				if m := ac.lookupMacro(macroCallNameNode(argType)); m != nil {
					ac.add(model.Use, source, m, argType, map[string]interface{}{
						constants.RelRawText: helper.GetNodeContent(argType, src),
						constants.RelAstKind: "call_expression",
					})
					continue
				}
			}
			if target != nil {
				ac.add(model.Call, source, target, argType, map[string]interface{}{
					constants.RelRawText: helper.GetNodeContent(argType, src),
					constants.RelAstKind: "call_expression",
				})
			}
			continue
		}
		if target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, argType, model.Use); target != nil {
			ac.add(model.Use, source, target, argType, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(argType, src),
				constants.RelAstKind: "identifier",
			})
		}
	}
}

// isCallShapedArg 判断 most vexing parse 的实参参数声明是否是函数调用形态
// （`f()` / `f(a)`：type + abstract_function_declarator），而非裸名/限定名实参。
func isCallShapedArg(p coreast.Node) bool {
	if p == nil || p.ChildByFieldName("type") == nil {
		return false
	}
	for i := 0; i < p.NamedChildCount(); i++ {
		if ch := p.NamedChild(i); ch != nil && ch.Kind() == "abstract_function_declarator" {
			return true
		}
	}
	return false
}

// handleThrow 处理 throw 语句。
func (ac *actionCtx) handleThrow(node coreast.Node) {
	var arg coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		arg = node.NamedChild(i)
		break
	}
	if arg == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, arg, model.Throw)
	ac.add(model.Throw, source, target, arg, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(arg, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "throw_statement",
	})
}

// handleFieldInitializer 处理构造器成员初始化列表（: a(x), b(y)）。
// 语义为对成员字段的赋值。
func (ac *actionCtx) handleFieldInitializer(node coreast.Node) {
	field := node.NamedChild(0)
	if field == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	// 委托构造：`Delegating() : Delegating(0) {}` 的 field_initializer 目标是宿主类名
	// 本身（field_identifier 文本 == 类简名），语义为对同类另一构造器的调用。
	if field.Kind() == "field_identifier" && isConstructorElem(source) {
		if classQN, className, ok := classScopeOfCtor(source); ok &&
			strings.TrimSpace(field.Utf8Text(*ac.fCtx.SourceBytes())) == className {
			if target := ac.resolveDelegatingCtor(classQN, className, node); target != nil {
				ac.add(model.Call, source, target, node, map[string]interface{}{
					constants.RelRawText: helper.GetNodeContent(field, *ac.fCtx.SourceBytes()),
					constants.RelAstKind: "field_initializer",
				})
			}
			return
		}
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, field, model.Assign)
	// 基类初始化器（`StringObject(...) : String (str, n)`）不是对成员字段的赋值；
	// 裸名兜底还可能把它误解析成同名枚举常量。仅保留真正解析到变量/字段的目标。
	if !isAssignTargetKind(target) {
		return
	}
	ac.add(model.Assign, source, target, field, map[string]interface{}{
		constants.RelRawText:             helper.GetNodeContent(field, *ac.fCtx.SourceBytes()),
		constants.RelAstKind:             "field_initializer",
		constants.RelAssignIsInitializer: true,
	})
}

// isConstructorElem 判断元素是否为构造函数。
func isConstructorElem(e *model.CodeElement) bool {
	if e == nil {
		return false
	}
	v, _ := e.GetMores()[constants.FunctionIsConstructor].(bool)
	return v
}

// classScopeOfCtor 从构造器 QN（`A::B::B(...)`）推导宿主类 QN 与类简名。
func classScopeOfCtor(e *model.CodeElement) (classQN, className string, ok bool) {
	base := e.QualifiedName
	if i := strings.IndexByte(base, '('); i >= 0 {
		base = base[:i]
	}
	i := strings.LastIndex(base, "::")
	if i < 0 {
		return "", "", false
	}
	return base[:i], base[i+2:], true
}

// resolveDelegatingCtor 按实参个数在宿主类中挑选委托目标构造器（定义优先）。
func (ac *actionCtx) resolveDelegatingCtor(classQN, className string, node coreast.Node) *model.CodeElement {
	argc := 0
	if args := node.NamedChild(1); args != nil && args.Kind() == "argument_list" {
		argc = args.NamedChildCount()
	}
	entries, ok := ac.gc.FindOverloadCandidates(helper.BuildQN(classQN, className))
	if !ok {
		return nil
	}
	var best *model.CodeElement
	for _, e := range entries {
		if e.Element == nil || paramCountOf(e.Element) != argc {
			continue
		}
		if best == nil || (best.Kind == model.MethodDecl && e.Element.Kind == model.Method) {
			best = e.Element
		}
	}
	return best
}

// paramCountOf 返回函数元素的参数个数。
func paramCountOf(e *model.CodeElement) int {
	if e == nil {
		return 0
	}
	if v, ok := e.GetMores()[constants.FunctionParameters].([]string); ok {
		return len(v)
	}
	return 0
}

// handleDesignatedInit 处理指定初始化（P p{.x = 1}）的字段赋值。
// initializer_pair 的 field_designator 指明目标字段，语义为对成员字段的赋值。
func (ac *actionCtx) handleDesignatedInit(node coreast.Node) {
	designator := node.NamedChild(0)
	if designator == nil || designator.Kind() != "field_designator" {
		return
	}
	fieldName := ""
	for i := 0; i < designator.NamedChildCount(); i++ {
		if c := designator.NamedChild(i); c != nil && c.Kind() == "field_identifier" {
			fieldName = c.Utf8Text(*ac.fCtx.SourceBytes())
			break
		}
	}
	if fieldName == "" {
		return
	}
	typ := ac.declaredTypeOfInit(node)
	if typ == nil {
		return
	}
	target, ok := ac.gc.FindByQualifiedName(typ.QualifiedName + "::" + fieldName)
	if !ok || target.Element.Kind != model.Field {
		return
	}
	source := ac.sourceOf(node)
	ac.add(model.Assign, source, target.Element, designator, map[string]interface{}{
		constants.RelRawText:             helper.GetNodeContent(designator, *ac.fCtx.SourceBytes()),
		constants.RelAstKind:             "initializer_pair",
		constants.RelAssignIsInitializer: true,
	})
}

// declaredTypeOfInit 从 initializer_pair 向上找到所属声明并解析其类型。
func (ac *actionCtx) declaredTypeOfInit(node coreast.Node) *model.CodeElement {
	cur := node.Parent()
	for cur != nil && cur.Kind() != "init_declarator" {
		cur = cur.Parent()
	}
	if cur == nil {
		return nil
	}
	decl := cur.Parent()
	if decl == nil {
		return nil
	}
	typeNode := decl.ChildByFieldName("type")
	if typeNode == nil {
		return nil
	}
	return ac.resolveTypeAt(typeNode, helper.GetNodeContent(typeNode, *ac.fCtx.SourceBytes()))
}

// handleUsingDecl 处理 using 声明（using ns::f; / using Base::m;），
// 语义为声明作用域对目标符号的依赖（USE）。
