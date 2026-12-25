// Package symbol_resolver 实现 C/C++ 语言的 core.SymbolResolver 接口。
// 职责：统一动作解析入口（Call/Create/Cast/Assign/Use/Throw），
// 以及类型/变量/函数的基础解析（供 binder/extractor 共享）。
//
// 解析采用**两段式**（与 Java 的「Context → Segmenter → ChainResolver」三段式相对）：
//
//	段 1 归一化：把任意动作 AST 节点折叠为统一的 expr 描述
//	             （form + recv + name + typeText + argc），
//	             吸收 field_expression / qualified_identifier / call_expression /
//	             new_expression / cast_expression / template_function 等形态差异。
//	段 2 查找：只依赖 expr，沿「词法作用域链 + 类型继承链」查找目标符号；
//	             需要接收者类型时递归 typeOf(recv)，实现链式调用的类型传播。
//
// 之所以不需要 Java 的三段式：C/C++ 的 AST 已把 receiver 与成员名分开
// （call_expression.function 为 field_expression，其 argument 即 receiver），
// 且无 super / Xxx.class / 方法引用 / 泛型实例化等语法。
package symbol_resolver

import (
	"strings"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/symbol_builder"
)

// SymbolResolver 实现 core.SymbolResolver。
// QN 拼接复用 symbol_builder；基本类型判定因需要先剥模板/限定再判，保留本包实现。
type SymbolResolver struct {
	*symbol_builder.SymbolBuilder

	// sortMu/sortGC/sortCache 缓存「全局短名 → 按 QN 排序的候选」。
	// 同一短名的全局候选集在分析期间不变；未命中时反复排序会成为热路径
	// （protobuf 上 sortedByQN 占总 CPU 约 11%）。缓存按全局上下文重置。
	sortMu    sync.RWMutex
	sortGC    core.GlobalContext
	sortCache map[string][]*core.DefinitionEntry
}

// New 创建 C/C++ SymbolResolver。
func New() *SymbolResolver {
	return &SymbolResolver{SymbolBuilder: symbol_builder.New()}
}

// sortedGlobalShortName 返回全局短名候选的 QN 排序副本（按全局上下文缓存）。
// 定义集在收集阶段结束后不可变，故缓存安全；换上下文（新一次分析）时重建。
func (r *SymbolResolver) sortedGlobalShortName(gc core.GlobalContext, name string) []*core.DefinitionEntry {
	r.sortMu.RLock()
	if r.sortGC == gc {
		if v, ok := r.sortCache[name]; ok {
			r.sortMu.RUnlock()
			return v
		}
	}
	r.sortMu.RUnlock()

	v := sortedByQN(gc.FindByShortName(name))

	r.sortMu.Lock()
	if r.sortGC != gc {
		r.sortGC = gc
		r.sortCache = make(map[string][]*core.DefinitionEntry)
	}
	r.sortCache[name] = v
	r.sortMu.Unlock()
	return v
}

// =============================================================================
// core.SymbolResolver 接口实现
// =============================================================================

// IsPrimitive 判断类型名是否为 C/C++ 基本类型。
// 覆盖 symbol_builder 的实现：需先剥离模板实参/限定前缀再判定。
func (r *SymbolResolver) IsPrimitive(typeName string) bool {
	return helper.IsPrimitive(helper.BaseTypeName(typeName))
}

// ResolveType 解析类型符号；未找到返回外部实体。
// 无使用位置，无法区分不同作用域的同名类型；持有节点时请用 ResolveTypeAt。
func (r *SymbolResolver) ResolveType(gc core.GlobalContext, fc core.FileContext, symbol string, kind model.ElementKind) *model.CodeElement {
	return r.ResolveTypeAt(gc, fc, nil, symbol, kind)
}

// ResolveTypeAt 按使用位置解析类型（实现 core.ScopedTypeResolver）。
// node 为类型出现处的 AST 节点：非限定名先沿词法作用域链查找，
// 使 namespace B 内的 Foo 命中 B::Foo 而非其它 namespace 的同名类型。
func (r *SymbolResolver) ResolveTypeAt(gc core.GlobalContext, fc core.FileContext, node coreast.Node, symbol string, kind model.ElementKind) *model.CodeElement {
	raw := helper.NormalizeTypeText(symbol)
	if raw == "" || raw == "?" {
		return nil
	}
	base := helper.BaseTypeName(raw)
	if base == "" {
		return nil
	}
	// 参数包展开（Args... / T...）不是可解析的具名类型。
	if helper.IsPackExpansion(base) {
		return nil
	}
	// 模板声明引入的类型参数（Dtype/TypeParam/N）不是真实类型依赖。
	// 同时覆盖测试宏合成函数（TYPED_TEST 的 TypeParam）等作用域元素声明的参数。
	// 依赖限定名（`typename Dtype::type` / `A::value_type`）的首段同样是形参，
	// 整体不可解析：不能作为外部类型兜底（否则产 `Dtype::type` 幻影 TYPE_ARG）。
	if r.lexicalTemplateParam(fc, node, base) {
		return nil
	}
	if r.IsPrimitive(base) {
		return &model.CodeElement{Name: base, QualifiedName: base, Kind: model.Primitive, IsFormExternal: true}
	}
	// 宏归一化后按原始字节取文本可能混入被置空的宏包裹符号（`X)` / `X)*`），
	// 不是真实类型名；拒绝而非臆造外部类型。
	if !helper.IsValidQualifiedTypeName(base) {
		return nil
	}

	// 单大写字母（T/B/E…）既可能是真实类型名，也可能是模板类型变量。
	// 先查**本文件内**的真实类型：命中则是真实类型；未命中按模板变量处理。
	// 不做跨文件全局查找，避免模板参数 T 被其它文件的 struct T 污染。
	if helper.IsTypeVariable(base) {
		if entries, ok := fc.FindByShortName(base); ok {
			for _, e := range entries {
				if isTypeKind(e.Element.Kind) && e.Element.Kind != model.Namespace {
					return e.Element
				}
			}
		}
		return nil
	}

	if elem := r.lookupTypeAt(newResolveCtx(r, gc, fc), node, base); elem != nil {
		// lookupTypeAt 也服务于「接收者/成员宿主」查找，会返回 Namespace
		// （如 sub::func 的 sub）。类型目标是严格语义：namespace 不是类型。
		if elem.Kind == model.Namespace {
			return nil
		}
		return elem
	}

	// 外部兜底：按 :: 分配命名空间归属。
	return helper.NewExternalElement(kind, base, base)
}

// ResolveVar 解析变量/字段/枚举常量。
func (r *SymbolResolver) ResolveVar(gc core.GlobalContext, fc core.FileContext, node coreast.Node, receiver, symbol string) *model.CodeElement {
	symbol = strings.TrimSpace(symbol)
	if symbol == "" {
		return nil
	}
	e := &expr{form: formIdent, node: node, name: symbol}
	if receiver != "" {
		e.form = formMember
		e.recv = &expr{form: formText, node: node, text: receiver}
	}
	return r.resolveValue(newResolveCtx(r, gc, fc), e)
}

// ResolveFunc 解析函数/方法。
func (r *SymbolResolver) ResolveFunc(gc core.GlobalContext, fc core.FileContext, node coreast.Node, receiver, symbol string) *model.CodeElement {
	symbol = strings.TrimSpace(symbol)
	if symbol == "" {
		return nil
	}
	e := &expr{form: formIdent, node: node, name: symbol, argc: r.argCount(node)}
	if receiver != "" {
		e.form = formMember
		e.recv = &expr{form: formText, node: node, text: receiver}
	}
	return r.resolveFunc(newResolveCtx(r, gc, fc), e)
}

// ResolveBinaryOperator 解析二元运算符重载（实现 core.BinaryOperatorResolver）。
// 先按左操作数类型查找成员 operator<op>；未命中再按作用域/ADL 近似查找
// 自由函数 operator<op>(A, B)（两个显式形参）。
func (r *SymbolResolver) ResolveBinaryOperator(gc core.GlobalContext, fc core.FileContext, node coreast.Node, op string) *model.CodeElement {
	if node == nil || op == "" {
		return nil
	}
	rc := newResolveCtx(r, gc, fc)
	src := *fc.SourceBytes()
	name := "operator" + op
	var leftType, rightType *model.CodeElement
	if left := node.ChildByFieldName("left"); left != nil {
		if e := r.normalize(left, src); e != nil {
			leftType = r.typeOf(rc, e)
		}
	}
	if leftType != nil && !leftType.IsFormExternal && leftType.Kind != model.Primitive {
		if m := r.lookupMemberFunc(rc, leftType, name, &callInfo{argc: 1}); m != nil {
			return m
		}
	}
	if right := node.ChildByFieldName("right"); right != nil {
		if e := r.normalize(right, src); e != nil {
			rightType = r.typeOf(rc, e)
		}
	}
	// 自由函数形式 operator+(A, B)：操作数至少一侧是源码类型才可能是重载，
	// 且要求 2 个显式形参、形参类型与某个操作数类型匹配（近似 ADL），
	// 避免把内置 `1 + 2` 误连到别处的同名自由运算符。
	if !isSourceOperandType(leftType) && !isSourceOperandType(rightType) {
		return nil
	}
	return r.lookupFreeBinaryOperator(rc, node, name, leftType, rightType)
}

// isSourceOperandType 判断操作数类型是否可能是源码内用户定义类型。
func isSourceOperandType(t *model.CodeElement) bool {
	return t != nil && !t.IsFormExternal && t.Kind != model.Primitive && t.Kind != model.Namespace
}

// lookupFreeBinaryOperator 查找 2 形参的自由函数运算符，并按形参类型近似匹配操作数。
func (r *SymbolResolver) lookupFreeBinaryOperator(rc *resolveCtx, node coreast.Node, name string, leftType, rightType *model.CodeElement) *model.CodeElement {
	cand := r.lookupScopedFunc(rc, node, name, &callInfo{argc: 2})
	if cand == nil || cand.Extra == nil {
		return nil
	}
	params, _ := cand.Extra.Mores[constants.FunctionParameters].([]string)
	if len(params) != 2 {
		return nil
	}
	for _, t := range []*model.CodeElement{leftType, rightType} {
		if t == nil || t.Name == "" {
			continue
		}
		for _, p := range params {
			if strings.Contains(p, t.Name) {
				return cand
			}
		}
	}
	return nil
}

// ResolveAction 统一动作解析入口：段 1 归一化 → 段 2 查找。
func (r *SymbolResolver) ResolveAction(gc core.GlobalContext, fc core.FileContext, node coreast.Node, relType model.DependencyType) *model.CodeElement {
	if node == nil {
		return nil
	}
	src := *fc.SourceBytes()
	e := r.normalize(node, src)
	if e == nil {
		return nil
	}
	return r.resolveActionExpr(newResolveCtx(r, gc, fc), node, e, relType, false)
}

// ResolveActionWithArgs 与 ResolveAction 相同，但显式提供实参列表节点。
// 用于 most vexing parse 等语法上没有 call_expression 的调用形态。
func (r *SymbolResolver) ResolveActionWithArgs(gc core.GlobalContext, fc core.FileContext, node coreast.Node, args coreast.Node, relType model.DependencyType) *model.CodeElement {
	if node == nil {
		return nil
	}
	src := *fc.SourceBytes()
	e := r.normalize(node, src)
	if e == nil {
		return nil
	}
	argsProvided := false
	if relType == model.Call && args != nil {
		e.argc = args.NamedChildCount()
		e.args = namedChildren(args)
		argsProvided = true
	}
	return r.resolveActionExpr(newResolveCtx(r, gc, fc), node, e, relType, argsProvided)
}

// resolveActionExpr 是 ResolveAction/ResolveActionWithArgs 的共享实现。
