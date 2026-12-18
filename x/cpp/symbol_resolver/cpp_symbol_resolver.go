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
	"sort"
	"strings"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// SymbolResolver 实现 core.SymbolResolver。
type SymbolResolver struct {
	// sortMu/sortGC/sortCache 缓存「全局短名 → 按 QN 排序的候选」。
	// 同一短名的全局候选集在分析期间不变；未命中时反复排序会成为热路径
	// （protobuf 上 sortedByQN 占总 CPU 约 11%）。缓存按全局上下文重置。
	sortMu    sync.RWMutex
	sortGC    core.GlobalContext
	sortCache map[string][]*core.DefinitionEntry
}

// New 创建 C/C++ SymbolResolver。
func New() *SymbolResolver { return &SymbolResolver{} }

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

// BuildQualifiedName 拼接父符号 QN 与子符号名称为完整 QN（:: 分隔）。
func (r *SymbolResolver) BuildQualifiedName(parentQN, name string) string {
	return helper.BuildQN(parentQN, name)
}

// IsPrimitive 判断类型名是否为 C/C++ 基本类型。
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
	if !strings.Contains(base, helper.QNSep) && r.templateParamAtElem(fc, node, base) {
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
func (r *SymbolResolver) resolveActionExpr(rc *resolveCtx, node coreast.Node, e *expr, relType model.DependencyType, argsProvided bool) *model.CodeElement {
	key := rc.key("action", node, "")
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	src := rc.src
	switch relType {
	case model.Call:
		// static_cast<T>(x) 等显式转换：语义为 CAST 而非 CALL。
		if e.form == formCast && e.typeText != "" {
			return r.ResolveTypeAt(gc, fc, e.node, e.typeText, model.Class)
		}
		// 花括号临时对象作为被调者（`T{}(args)`）：语义是临时对象上的
		// operator() 调用，不能把 `T{}` 原文当外部函数名写进 QN。
		if e.form == formNew && e.typeText != "" {
			t := r.ResolveTypeAt(gc, fc, e.node, e.typeText, model.Class)
			if t == nil || t.Kind == model.Primitive {
				return nil
			}
			if elem := r.lookupMemberFunc(rc, t, "operator()", r.callInfoFromNode(node)); elem != nil {
				return elem
			}
			if !t.IsFormExternal {
				return nil
			}
			return helper.NewExternalElement(model.Method, "operator()",
				helper.BuildQN(t.QualifiedName, "operator()"))
		}
		// 被调者是无名表达式（如 `registry[type](param)`：map 下标取出函数指针后
		// 间接调用）：没有静态可解析的目标，不产 CALL，避免拼出 `registry::` 这类
		// 空名幻影外部函数。
		if e.name == "" {
			return nil
		}
		// 基本类型函数式转换（`unsigned(x)` / `int(x)`）：语义为 CAST 而非函数调用。
		// 与 static_cast<基本类型> 一致，不产关系（基本类型无构造器元素）。
		if e.recv == nil && r.IsPrimitive(e.name) {
			return nil
		}
		// extractor 传入的是 call_expression 的 function 字段（非整个调用节点），
		// 此时归一化结果不含实参个数/实参节点，需从祖先调用节点补齐
		// （重载挑选依赖它们）。
		if e.form != formCall && !argsProvided {
			e.argc = r.argCount(node)
			if call := findAncestorOrSelf(node, "call_expression"); call != nil {
				if args := call.ChildByFieldName("arguments"); args != nil {
					e.args = namedChildren(args)
				}
			}
		}
		if elem := r.resolveExpr(rc, e, wantFunc); elem != nil {
			return elem
		}
		// 函数指针字段调用（hooks->deallocate(...)）：成员是字段而非方法，
		// 间接调用没有静态函数目标，不产 CALL（与 fp() 约定一致），
		// 否则会合成 `Type::field` 这类外部方法幻影。
		// resolveFunc 返回 nil 后仍需在此拦截，否则下方兜底会把成员访问原文
		// 拼成 `h::fn` 外部函数。
		if e.recv != nil {
			var recvType *model.CodeElement
			if e.form == formScoped {
				recvType = r.scopeReceiverType(rc, e.recv)
			} else {
				recvType = r.memberReceiverType(rc, e)
			}
			if recvType != nil && recvType.Kind != model.Namespace {
				if f := r.lookupMember(gc, fc, recvType, e.name); f != nil && f.Kind == model.Field {
					if m := functionPointerFieldMethod(f, e.name); m != nil {
						return m
					}
					return nil
				}
			}
		}
		// 可调用对象（operator() 重载 / 函数指针变量）不建模为外部函数调用。
		// 仅限非限定调用：限定调用（std::max(...)）按命名空间查找，局部同名
		// 变量（如 `Dtype max = ...;`）不能遮蔽 `std::max`。
		if e.recv == nil && r.lookupLocalVariable(gc, fc, e.node, e.name) != nil {
			return nil
		}
		// 宿主类字段遮蔽全局同名函数（`f(x)` 在成员函数内指向字段 f）：
		// 字段为函数指针时解析到方法槽，否则无可调用目标，不产外部函数幻影。
		if e.recv == nil {
			if owner := enclosingType(fc, e.node); owner != nil {
				if f := r.lookupMember(gc, fc, owner, e.name); f != nil && f.Kind == model.Field {
					if m := functionPointerFieldMethod(f, e.name); m != nil {
						return m
					}
					return nil
				}
			}
		}
		// 模板类型参数的函数式转换（`T(x)`）：T 是未知类型，无显式构造器可解析，
		// 与 typedef 构造一致不产关系。覆盖词法模板声明与测试宏合成函数
		// （TYPED_TEST 的 TypeParam）。
		if e.recv == nil && r.templateParamAtElem(fc, e.node, helper.BaseTypeName(e.name)) {
			return nil
		}
		// 模板类型参数作为限定接收者（`D::Desc()`）：D 是未知类型，没有静态目标。
		// 不产 CALL，避免退化为外部符号后命中其它文件的同名局部类型别名
		// （如 `using D = ...;` 定义在无关函数体内）。
		if e.form == formScoped && e.recv != nil && e.recv.form == formIdent &&
			r.templateParamAtElem(fc, e.recv.node, e.recv.name) {
			return nil
		}
		// 构造器调用（T(...) 临时对象）：解析到真实的构造器元素（带参数列表）。
		// 无显式构造器（隐式构造器 / typedef）时返回 nil：不产指向不存在元素的 CALL。
		// 限定名（ns::T(...)）必须按完整 QN 查类型，不能退回短名：否则
		// `std::string` 会命中其它文件的同名类型 `testing::internal::string`，
		// 再因无构造器返回 nil，吞掉本应产出的外部函数兜底。
		typeName := e.name
		if recv := receiverQNText(e.recv); recv != "" {
			typeName = helper.BuildQN(recv, e.name)
		}
		// 接收者本身是类型（含 typedef 别名，如 `rp::Endpoint`）时，成员可能是
		// 其嵌套类型：按展开后的类型 QN 定位，避免别名前缀残留进查询键。
		// 接收者可能是标识符（作用域限定）或任意表达式（成员访问），分别取值。
		if e.recv != nil {
			var rt *model.CodeElement
			if e.recv.form == formIdent || e.recv.form == formScoped {
				rt = r.scopeReceiverType(rc, e.recv)
			} else {
				rt = r.memberReceiverType(rc, e)
			}
			if rt != nil && isTypeKind(rt.Kind) {
				typeName = helper.BuildQN(rt.QualifiedName, e.name)
			}
		}
		if t := r.lookupType(gc, fc, typeName); t != nil {
			return r.lookupConstructor(rc, t, callInfoOf(e))
		}
		// 接收者是变量/字段但静态类型未知（auto 推导失败等）：成员名不能拼成
		// `var::method` 外部符号，变量名不是类型。
		if e.recv != nil {
			if v := r.resolveValue(rc, e.recv); v != nil &&
				(v.Kind == model.Variable || v.Kind == model.Field) {
				return nil
			}
		}
		// 兜底：外部函数。仅当接收者是合法限定标识符（A::B）时才拼前缀；
		// 否则（self_->x、foo().bar()、decltype(...) 等表达式）退化为裸名，
		// 避免把源码表达式写进 QN（GAP-1）。
		qn := e.name
		// 优先用归一化后的接收者（已剥离模板实参/typename）；表达式型接收者
		// （成员访问/调用/文本）仍退回原文并由 normalizeQualifiedReceiver 拒绝。
		recvText := receiverQNText(e.recv)
		if recvText == "" {
			recvText = exprText(e.recv, src)
		}
		if recv := normalizeQualifiedReceiver(recvText); recv != "" {
			qn = helper.BuildQN(recv, e.name)
		}
		return helper.NewExternalElement(model.Function, e.name, qn)

	case model.Create, model.Cast:
		return r.resolveExpr(rc, e, wantType)

	case model.Assign, model.Use:
		return r.resolveExpr(rc, e, wantValue)

	case model.Throw:
		// throw new T() → 类型；throw f() → 函数；throw var → 变量声明类型。
		switch e.form {
		case formNew:
			return r.resolveExpr(rc, e, wantType)
		case formCall:
			// throw T(...)：被调用者是类型名时取类型（临时对象）。
			if t := r.lookupTypeAt(rc, e.node, e.name); t != nil {
				return t
			}
			// 兜底：按被调用者全名解析为类型（std::runtime_error(...) 等外部类型）。
			// 不能退回 resolveExpr(wantFunc)：那会把异常类型误判为函数/方法。
			raw := e.name
			if recv := normalizeQualifiedReceiver(exprText(e.recv, src)); recv != "" {
				raw = helper.BuildQN(recv, e.name)
			}
			return r.externalTypeOf(raw)
		default:
			if t := r.typeOf(rc, e); t != nil {
				return t
			}
			// 变量声明类型不在源码中（外部类型）时仍产出外部类型元素。
			if v := r.resolveValue(rc, e); v != nil && v.Extra != nil {
				for _, key := range []string{constants.VariableTypeWithQN, constants.FieldTypeWithQN} {
					if raw, ok := v.Extra.Mores[key].(string); ok && raw != "" {
						return r.ResolveTypeAt(gc, fc, e.node, raw, model.Class)
					}
				}
			}
			return nil
		}
	}
	return nil
}

// =============================================================================
// 段 1：表达式归一化
// =============================================================================

// exprForm 是动作表达式归一化后的形态。
type exprForm int

const (
	formIdent     exprForm = iota // 裸标识符：name
	formMember                    // 成员访问：recv.name / recv->name
	formScoped                    // 限定访问：scope::name
	formCall                      // 调用：callee(...)
	formNew                       // new T(...)
	formCast                      // (T)x / static_cast<T>(x)
	formText                      // 纯文本接收者（公开 SPI 传入 receiver 字符串时）
	formSubscript                 // 下标：recv[i]（静态类型为容器元素类型）
)

// expr 是动作节点的归一化描述（段 1 产出）。
// 段 2 只依赖本结构，不再关心原始 AST 形态。
type expr struct {
	form     exprForm
	node     coreast.Node   // 表达式节点（可为 nil）
	recv     *expr          // 接收者表达式（formMember / formScoped / formCall）
	name     string         // 成员名 / 函数名 / 标识符
	typeText string         // formNew / formCast 的类型文本
	text     string         // formText 的接收者原文
	argc     int            // formCall 的实参个数
	args     []coreast.Node // formCall 的实参节点（重载类型匹配用）
	global   bool           // 前导 `::`（全局作用域限定）
	arrow    bool           // formMember 是否用 `->` 访问（`->` 才解包智能指针）

	// typeResolved/typeElem 缓存本次动作解析中 typeOf 的结果。
	// typeOf 与 memberReceiverType/resolveValue/resolveFunc 互相递归，同一条
	// 接收者子链会被多次重复求值（链式调用上呈指数级），folly 中可致分钟级
	// 卡死。expr 树由 normalize 按动作节点新建、仅单线程使用，故可就地缓存；
	// 缓存先置位后求值，重入同一表达式（理论上不存在）时直接返回 nil 断开环。
	typeResolved bool
	typeElem     *model.CodeElement
}

// normalize 将任意动作节点折叠为统一的 expr（段 1）。
func (r *SymbolResolver) normalize(node coreast.Node, src []byte) *expr {
	return r.normalizeDepth(node, src, 0)
}

func (r *SymbolResolver) normalizeDepth(node coreast.Node, src []byte, depth int) *expr {
	if node == nil || depth > maxASTDepth {
		return nil
	}
	switch node.Kind() {
	case "identifier", "field_identifier", "type_identifier", "namespace_identifier",
		"operator_name", "destructor_name", "primitive_type", "sized_type_specifier":
		return &expr{form: formIdent, node: node, name: strings.TrimSpace(node.Utf8Text(src))}

	case "field_expression":
		field := node.ChildByFieldName("field")
		if field == nil {
			return nil
		}
		// `obj.template f<X>` 的 field 是 dependent_name / template_method：
		// 归一化以剥离 `template` 消歧符与模板实参。
		name := ""
		switch field.Kind() {
		case "template_function", "template_method", "dependent_name":
			if ne := r.normalizeDepth(field, src, depth+1); ne != nil && ne.name != "" {
				name = ne.name
			}
		}
		if name == "" {
			name = helper.GetNodeContent(field, src)
		}
		return &expr{
			form:  formMember,
			node:  node,
			recv:  r.normalizeDepth(node.ChildByFieldName("argument"), src, depth+1),
			name:  name,
			arrow: fieldExprArrow(node),
		}

	case "qualified_identifier":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return nil
		}
		// name 节点可能是 template_function：递归归一化以剥离模板实参与内部空白，
		// 否则外部兜底 QN 会残留 `<...>`（如 async_initiate<CompletionToken, ...>）。
		// 注意：tree-sitter 对 `a::b::c` 采用左嵌套，外层 name 可能是 qualified_identifier
		// （如 detail::svc::f 的 name 是 `svc::f`），此时必须保留原始限定文本，
		// 否则会丢掉中间段导致误命中同名成员。
		name := strings.TrimSpace(nameNode.Utf8Text(src))
		// name 节点可能是 template_function / dependent_name（`A::template f<X>`）：
		// 递归归一化以剥离 `template` 消歧符与模板实参。
		// 左嵌套限定名（`a::b::c` 的 name 是 `b::c`）保留相对限定名，
		// 但同样剥离内层的 `template` 与实参。
		switch nameNode.Kind() {
		case "template_function", "template_method", "dependent_name":
			if ne := r.normalizeDepth(nameNode, src, depth+1); ne != nil && ne.name != "" {
				name = ne.name
			}
		case "qualified_identifier":
			if ne := r.normalizeDepth(nameNode, src, depth+1); ne != nil {
				if full := flattenExprName(ne); full != "" {
					name = full
				}
			}
		}
		// 前导 `::`（全局作用域）：AST 首子为 `::` 且无 scope 字段。
		global := false
		if c0 := node.Child(0); c0 != nil && c0.Kind() == "::" {
			global = true
		}
		return &expr{
			form:   formScoped,
			node:   node,
			recv:   r.normalizeDepth(node.ChildByFieldName("scope"), src, depth+1),
			name:   name,
			global: global,
		}

	case "call_expression":
		// `this->operator!=(x)` / `this->operator*()`：tree-sitter 把 function
		// 字段退化为 `this`，运算符名在 ERROR 子节点。按成员调用归一化。
		if opName, ok := helper.ThisOperatorCall(node, src); ok {
			return &expr{
				form:  formMember,
				node:  node,
				recv:  r.normalizeDepth(node.ChildByFieldName("function"), src, depth+1),
				name:  opName,
				arrow: true,
			}
		}
		fnNode := node.ChildByFieldName("function")
		callee := r.normalizeDepth(fnNode, src, depth+1)
		if callee == nil {
			return nil
		}
		// 立即调用的 lambda：保留 lambda 节点本身，供段 2 直接命中 Lambda 元素。
		if fnNode != nil && fnNode.Kind() == "lambda_expression" {
			callee.form = formCall
			callee.node = fnNode
			callee.name = "lambda"
			if args := node.ChildByFieldName("arguments"); args != nil {
				callee.argc = args.NamedChildCount()
				callee.args = namedChildren(args)
			}
			return callee
		}
		// static_cast<T>(x) 等：保持转换语义，不当作普通调用。
		if callee.form == formCast {
			return callee
		}
		callee.form = formCall
		callee.node = node
		if args := node.ChildByFieldName("arguments"); args != nil {
			callee.argc = args.NamedChildCount()
			callee.args = namedChildren(args)
		}
		return callee

	case "new_expression":
		return &expr{form: formNew, node: node, typeText: typeNodeName(node.ChildByFieldName("type"), src)}

	case "compound_literal_expression":
		// C++ 花括号临时对象 `T{...}`：按类型构造处理。作为调用被调者时
		// （`T{}(args)`）表示临时对象上的 operator() 调用。
		return &expr{form: formNew, node: node, typeText: typeNodeName(node.ChildByFieldName("type"), src)}

	case "cast_expression":
		return &expr{form: formCast, node: node, typeText: typeNodeName(node.ChildByFieldName("type"), src)}

	case "lambda_expression":
		// 立即调用 lambda 作为被调者：名称固定为 lambda，由 resolveFunc 按节点
		// 命中 Lambda 元素；避免默认分支把整段 lambda 源码当函数名。
		return &expr{form: formIdent, node: node, name: "lambda"}

	case "template_type":
		// 模板类型作接收者/限定名段（std::allocator_traits<decltype(d.alloc)>）：
		// 剥离模板实参保留限定名，避免实参（含 typename/decltype）进入 QN。
		return &expr{form: formIdent, node: node, name: helper.BaseTypeName(strings.TrimSpace(node.Utf8Text(src)))}

	case "dependent_name":
		// `template X<...>` 消歧符：取内部模板名的归一化结果，
		// 剥离前导 `template` 关键字与模板实参。
		for i := 0; i < node.NamedChildCount(); i++ {
			ch := node.NamedChild(i)
			if ch.Kind() == "template_function" || ch.Kind() == "template_method" {
				if ne := r.normalizeDepth(ch, src, depth+1); ne != nil {
					return ne
				}
			}
		}
		if n := node.NamedChildCount(); n > 0 {
			return r.normalizeDepth(node.NamedChild(n-1), src, depth+1)
		}
		return nil

	case "template_function", "template_method":
		nameNode := node.ChildByFieldName("name")
		name := ""
		if nameNode != nil {
			name = strings.TrimSpace(nameNode.Utf8Text(src))
		}
		if isCastKeyword(name) {
			return &expr{form: formCast, node: node, typeText: castTemplateArg(node, src)}
		}
		if nameNode != nil {
			return r.normalizeDepth(nameNode, src, depth+1)
		}
		return nil

	case "pointer_expression", "parenthesized_expression":
		arg := node.ChildByFieldName("argument")
		if arg == nil {
			for i := 0; i < node.NamedChildCount(); i++ {
				arg = node.NamedChild(i)
				break
			}
		}
		return r.normalizeDepth(arg, src, depth+1)

	case "subscript_expression":
		// 保留下标形态：接收者类型是容器，静态类型需解包为元素类型
		// （net_->input_blobs()[0]->cpu_data() 应解析到 Blob 的成员）。
		if arg := node.ChildByFieldName("argument"); arg != nil {
			return &expr{form: formSubscript, node: node, recv: r.normalizeDepth(arg, src, depth+1)}
		}
		return nil

	case "pointer_declarator", "reference_declarator", "array_declarator",
		"function_declarator", "parenthesized_declarator", "attributed_declarator":
		// 声明器链：`TypeX *n = ...` 的 init_declarator.declarator 是 pointer_declarator，
		// 需取内层标识符，否则名称退化为 "*n" 导致初始化 ASSIGN 解析不到变量本身。
		if inner := node.ChildByFieldName("declarator"); inner != nil {
			return r.normalizeDepth(inner, src, depth+1)
		}
		if node.NamedChildCount() > 0 {
			return r.normalizeDepth(node.NamedChild(0), src, depth+1)
		}
		return nil

	case "binary_expression":
		// 成员函数指针调用 (s->*pm)(...) / (s.*pm)(...)：不建模为普通 CALL，
		// 否则会退化为畸形外部符号（s->*）。
		if op := node.ChildByFieldName("operator"); op != nil {
			switch strings.TrimSpace(op.Utf8Text(src)) {
			case "->*", ".*":
				return nil
			}
		}

	case "ERROR":
		// 语法错误节点（如 tree-sitter 无法解析的 (s->*pm)）：不产伪符号。
		return nil
	}

	// 未知形态：退化为裸标识符（名称取原文）。
	return &expr{form: formIdent, node: node, name: strings.TrimSpace(node.Utf8Text(src))}
}

// flattenExprName 把归一化表达式还原为限定名字符串（formScoped 递归拼接）。
func flattenExprName(e *expr) string {
	if e == nil {
		return ""
	}
	switch e.form {
	case formScoped:
		recv := flattenExprName(e.recv)
		if recv == "" {
			return e.name
		}
		return helper.BuildQN(recv, e.name)
	case formIdent, formMember, formText:
		if e.name != "" {
			return e.name
		}
		return e.text
	}
	return e.name
}

// receiverQNText 返回可作为 QN 前缀的接收者文本：
// 仅限归一化后的限定名/标识符（formScoped/formIdent），表达式型接收者返回空。
func receiverQNText(e *expr) string {
	if e == nil {
		return ""
	}
	switch e.form {
	case formScoped, formIdent:
		return flattenExprName(e)
	}
	return ""
}

// exprText 返回表达式的源码文本（外部兜底 QN 用）。
func exprText(e *expr, src []byte) string {
	if e == nil {
		return ""
	}
	if e.form == formText {
		return e.text
	}
	if e.node != nil {
		return helper.GetNodeContent(e.node, src)
	}
	return e.text
}

// normalizeQualifiedReceiver 把接收者文本归一化为合法限定标识符（A::B::C）。
// 若文本含成员访问/调用/下标/花括号/模板等表达式成分，返回 ""，
// 让调用方退化为裸名，避免把源码表达式写进 QN（GAP-1）。
func normalizeQualifiedReceiver(s string) string {
	s = strings.TrimSpace(s)
	// 依赖类型前缀 typename 不是限定名的一部分。
	s = strings.TrimPrefix(s, "typename ")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "::")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return ""
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			ok := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
			if !ok && !(i > 0 && c >= '0' && c <= '9') {
				return ""
			}
		}
		out = append(out, p)
	}
	return strings.Join(out, "::")
}

// =============================================================================
// 段 2：查找
// =============================================================================

// wantKind 是段 2 的期望解析类别。
type wantKind int

const (
	wantValue wantKind = iota // 变量/字段/枚举常量
	wantFunc                  // 函数/方法
	wantType                  // 类型
)

// resolveExpr 按期望类别解析归一化表达式（段 2 入口）。
func (r *SymbolResolver) resolveExpr(rc *resolveCtx, e *expr, want wantKind) *model.CodeElement {
	if e == nil {
		return nil
	}
	key := rc.key("expr", e.node, e.name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	switch e.form {
	case formNew, formCast:
		if e.typeText == "" {
			return nil
		}
		return r.ResolveTypeAt(gc, fc, e.node, e.typeText, model.Class)

	case formCall:
		if want == wantType {
			return r.typeOf(rc, e)
		}
		return r.resolveFunc(rc, e)

	case formIdent, formMember, formScoped, formText:
		switch want {
		case wantFunc:
			return r.resolveFunc(rc, e)
		case wantType:
			if t := r.typeOf(rc, e); t != nil {
				return t
			}
			// 局部变量遮蔽同名类型：`(inner_dim) + x` 中 inner_dim 是变量，
			// tree-sitter 会把 `(inner_dim) + ...` 误判为 C 风格转换。变量不是
			// 类型，此处不产 CAST，避免指向外部类型 `inner_dim` 的幻影关系。
			if r.lookupLocalVariable(gc, fc, e.node, e.name) != nil {
				return nil
			}
			// 未命中源码类型：按原文产外部类型（Create/Cast 语义）。
			raw := e.name
			if e.node != nil {
				raw = helper.GetNodeContent(e.node, *fc.SourceBytes())
			}
			return r.ResolveTypeAt(gc, fc, e.node, raw, model.Class)
		default:
			return r.resolveValue(rc, e)
		}
	}
	return nil
}

// resolveFunc 解析函数/方法：接收者类型 → 成员方法；否则作用域链 → 自由函数。
func (r *SymbolResolver) resolveFunc(rc *resolveCtx, e *expr) *model.CodeElement {
	if e == nil || e.name == "" {
		return nil
	}
	key := rc.key("func", e.node, e.name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	// 立即调用的 lambda（[](int v){...}(3)）：直接命中该 Lambda 元素。
	// 匹配不到时返回 nil（不产关系），绝不把 lambda 源码原文当外部函数 QN。
	if e.node != nil && e.node.Kind() == "lambda_expression" {
		return lambdaElementOf(fc, e.node)
	}
	call := callInfoOf(e)
	if e.recv != nil {
		var recvType *model.CodeElement
		if e.form == formScoped {
			recvType = r.scopeReceiverType(rc, e.recv)
		} else {
			recvType = r.memberReceiverType(rc, e)
		}
		if recvType != nil {
			if elem := r.lookupMemberFunc(rc, recvType, e.name, call); elem != nil {
				return elem
			}
			// 命名空间接收者：只在目标命名空间子树内查找（含 inline namespace），
			// 不能退回全局短名，否则 `std::set` 会命中其它文件的同名方法。
			if recvType.Kind == model.Namespace {
				return r.lookupNamespaceFunc(rc, recvType, e.name, call)
			}
			// 函数指针字段调用（hooks->deallocate(...)）：字段同时建模为方法槽，
			// CALL 目标指向方法槽（Target.Kind=METHOD），而非 FIELD。
			// 方法槽未登记时按字段声明类型现场合成。
			if f := r.lookupMember(gc, fc, recvType, e.name); f != nil && f.Kind == model.Field {
				if m := functionPointerFieldMethod(f, e.name); m != nil {
					return m
				}
				return nil
			}
			// 接收者是类型且成员是其嵌套类型（`dir::iterator(...)`、
			// `any::_arr_t(...)`）：这是嵌套类型构造，不是外部方法。
			// 命中显式构造器时返回构造器；隐式构造无函数目标，返回 nil 不产 CALL，
			// 避免把嵌套类型 QN 标成外部 METHOD。
			if t := r.lookupType(gc, fc, helper.BuildQN(recvType.QualifiedName, e.name)); t != nil && isTypeKind(t.Kind) {
				return r.lookupConstructor(rc, t, call)
			}
			// 外部接收者类型：产外部方法。
			return helper.NewExternalElement(model.Method, e.name, helper.BuildQN(recvType.QualifiedName, e.name))
		}
		// 接收者存在但类型未知：不能忽略接收者按非限定名查找
		// （否则 zz.freeFn() 会误命中全局 freeFn）。
		return nil
	}
	// 前导 `::` 表示全局作用域：只在全局/绝对 QN 查找，不命中当前命名空间的
	// 同名函数（`::accept(...)` 不应退化成 sockets::accept 的自指调用）。
	// 命中源码全局函数（如 `::GTestStreamToHelper`）时返回源码元素；
	// 否则返回 nil，由调用方兜底为外部符号。
	if e.global {
		return r.lookupAbsoluteFunc(rc, e.node, e.name, call)
	}
	// 局部变量遮蔽同名函数（C++ 名字查找）：`auto f = [](){}; f();` 的 f 是
	// 变量而非函数，不能回退到其它文件的同名全局函数。命中变量后按
	// lambda / 可调用对象处理，不可调用则返回 nil（不产 CALL）。
	if v := r.lookupLocalVariable(gc, fc, e.node, e.name); v != nil {
		if v.Extra != nil {
			if lambdaQN, ok := v.Extra.Mores[constants.VariableLambdaQN].(string); ok && lambdaQN != "" {
				if entry, found := gc.FindByQualifiedName(lambdaQN); found {
					return entry.Element
				}
			}
			if owner := r.declaredTypeOf(rc, v); owner != nil {
				if elem := r.lookupMemberFunc(rc, owner, "operator()", call); elem != nil {
					return elem
				}
			}
			// 函数指针变量调用：fp(args)，按初始化器里绑定的函数解析。
			if fp := r.functionPointerTarget(rc, v, call); fp != nil {
				return fp
			}
		}
		return nil
	}
	// 宿主类字段遮蔽全局同名函数：成员函数体内的裸名 `f(args)` 先查类作用域，
	// 字段 f 会隐藏命名空间/全局的 f。字段是可调用对象（std::function、模板
	// 参数类型等）时没有静态函数目标，不产 CALL，也不能退化为其它类的同名方法。
	if owner := enclosingType(fc, e.node); owner != nil {
		if f := r.lookupMember(gc, fc, owner, e.name); f != nil && f.Kind == model.Field {
			if m := functionPointerFieldMethod(f, e.name); m != nil {
				return m
			}
			return nil
		}
	}
	// using 声明引入的外部短名优先于全局短名：`using boost::filesystem::path; path(x)`
	// 中 path 是外部类型，不能命中其它文件里同名的全局函数（gtest 的 FilePath::path）。
	// 源码内函数目标按 QN 命中；源码内类型目标交给常规构造器解析。
	if target := usingTarget(fc, e.name); target != "" {
		if f := r.lookupScopedFunc(rc, e.node, e.name, call); f != nil &&
			usingQNMatches(f.QualifiedName, target) {
			return f
		}
		if t := r.lookupType(gc, fc, target); t != nil && isTypeKind(t.Kind) {
			return nil
		}
		return helper.NewExternalElement(model.Function, helper.BaseTypeName(target), target)
	}
	if elem := r.lookupScopedFunc(rc, e.node, e.name, call); elem != nil {
		return elem
	}
	// 变量持有 lambda（auto f = [](){...}; f();）：解析到 Lambda 元素。
	if v := r.lookupScopedSymbol(gc, fc, e.node, e.name); v != nil && v.Extra != nil {
		if lambdaQN, ok := v.Extra.Mores[constants.VariableLambdaQN].(string); ok && lambdaQN != "" {
			if entry, found := gc.FindByQualifiedName(lambdaQN); found {
				return entry.Element
			}
		}
		// 可调用对象（obj(args)）：解析到其类型的 operator() 重载。
		if owner := r.declaredTypeOf(rc, v); owner != nil {
			if elem := r.lookupMemberFunc(rc, owner, "operator()", call); elem != nil {
				return elem
			}
		}
		// 函数指针变量调用：fp(args)，按初始化器里绑定的函数解析。
		if fp := r.functionPointerTarget(rc, v, call); fp != nil {
			return fp
		}
	}
	return nil
}

// functionPointerFieldMethod 把函数指针字段建模为可调用方法槽（Kind=METHOD），
// 供 `obj->fn(...)` 的 CALL 目标使用。非函数指针字段返回 nil。
// 正常情况下 collector 已登记同名方法槽；此函数作为兜底现场合成。
func functionPointerFieldMethod(f *model.CodeElement, name string) *model.CodeElement {
	if f == nil || f.Extra == nil {
		return nil
	}
	dt, _ := f.Extra.Mores[constants.FieldDeclType].(string)
	if dt == "" || !helper.IsFunctionPointerDeclType(dt) {
		return nil
	}
	elem := &model.CodeElement{
		Name:          name,
		QualifiedName: f.QualifiedName + helper.FunctionPointerParamSig(dt),
		Kind:          model.Method,
		Path:          f.Path,
		Location:      f.Location,
		IsFormSource:  true,
		EnclosingQN:   f.EnclosingQN,
		TypeQN:        f.TypeQN,
		NamespaceQN:   f.NamespaceQN,
	}
	mores := elem.GetMores()
	mores[constants.MethodIsFunctionPointerSlot] = true
	mores[constants.FieldDeclType] = dt
	if sig := helper.FunctionPointerSignature(dt); sig != "" {
		mores[constants.FieldSignature] = sig
	}
	return elem
}

// resolveValue 解析变量/字段/枚举常量：接收者类型 → 成员；否则作用域链。
func (r *SymbolResolver) resolveValue(rc *resolveCtx, e *expr) *model.CodeElement {
	if e == nil || e.name == "" {
		return nil
	}
	key := rc.key("value", e.node, e.name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	if e.recv != nil {
		var recvType *model.CodeElement
		if e.form == formScoped {
			recvType = r.scopeReceiverType(rc, e.recv)
		} else {
			recvType = r.memberReceiverType(rc, e)
		}
		if recvType != nil {
			if elem := r.lookupMember(gc, fc, recvType, e.name); elem != nil {
				return elem
			}
			// 命名空间接收者：只在目标命名空间子树内查找（含 inline namespace），
			// 不能退回全局短名，否则会命中其它文件的同名成员。
			if recvType.Kind == model.Namespace {
				return r.lookupNamespaceSymbol(gc, recvType, e.name)
			}
			return nil
		}
		// 接收者存在但类型未知：不按非限定名查找（zz.baseField 不应命中 Base::baseField）。
		return nil
	}
	// 前导 `::` 全局作用域：不做当前命名空间内的非限定查找。
	if e.global {
		return nil
	}
	return r.lookupScopedSymbol(gc, fc, e.node, e.name)
}

// scopeReceiverType 解析限定名 `scope::name` 的 scope 类型。
// 限定名左侧只能是命名空间/类（变量不能作嵌套名限定符），因此不能走
// 「变量优先」的 typeOf，否则同名变量会遮蔽命名空间（如 db::GetDB 中的 db）。
func (r *SymbolResolver) scopeReceiverType(rc *resolveCtx, e *expr) *model.CodeElement {
	if e == nil {
		return nil
	}
	key := rc.key("scope", e.node, e.name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	if e.form == formIdent {
		if target := namespaceAliasTarget(fc, e.name); target != "" {
			if t := r.lookupType(gc, fc, target); t != nil {
				return r.expandAliasType(gc, fc, t)
			}
		}
		return r.expandAliasType(gc, fc, r.lookupTypeAt(rc, e.node, helper.BaseTypeName(e.name)))
	}
	return r.typeOf(rc, e)
}

// typeOf 返回表达式的静态类型（链式接收者传播的递归入口）。
func (r *SymbolResolver) typeOf(rc *resolveCtx, e *expr) (out *model.CodeElement) {
	if e == nil {
		return nil
	}
	key := rc.key("type", e.node, e.name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	if e.typeResolved {
		return e.typeElem
	}
	// 先置位再求值：若同一表达式被重入（环），直接返回 nil 断开。
	e.typeResolved = true
	defer func() { e.typeElem = out }()
	// 三元条件表达式接收者（(cond ? a : b)->m()）：取两个分支中可解析的静态类型。
	// 典型形态 `(bottom.size() > 1 ? bottom[1] : blobs_[0].get())->cpu_data()`。
	if e.node != nil && e.node.Kind() == "conditional_expression" {
		for _, field := range []string{"consequence", "alternative"} {
			if b := e.node.ChildByFieldName(field); b != nil {
				if t := r.typeOf(rc, r.normalize(b, *fc.SourceBytes())); t != nil {
					return t
				}
			}
		}
		return nil
	}
	switch e.form {
	case formNew, formCast:
		if e.typeText == "" {
			return nil
		}
		return r.expandAliasType(gc, fc, r.lookupType(gc, fc, helper.BaseTypeName(e.typeText)))

	case formCall:
		return r.returnTypeOf(rc, r.resolveFunc(rc, e))

	case formText:
		return r.textType(rc, e)

	case formSubscript:
		return r.elementTypeOf(rc, e.recv)

	case formScoped:
		// 命名空间别名接收者（na::sub）：展开别名后按限定名查找。
		if e.recv != nil && e.recv.form == formIdent {
			if target := namespaceAliasTarget(fc, e.recv.name); target != "" {
				if t := r.lookupType(gc, fc, helper.BuildQN(target, e.name)); t != nil {
					return t
				}
			}
		}
		// A::B 先按完整限定名当类型（namespace/嵌套类），再按成员变量。
		if e.node != nil {
			if t := r.lookupType(gc, fc, helper.BaseTypeName(helper.GetNodeContent(e.node, *fc.SourceBytes()))); t != nil {
				return r.expandAliasType(gc, fc, t)
			}
		}
		if t := r.declaredTypeOf(rc, r.resolveValue(rc, e)); t != nil {
			return t
		}
		return r.expandAliasType(gc, fc, r.lookupType(gc, fc, helper.BaseTypeName(e.name)))

	case formIdent, formMember:
		// this / *this：静态类型为宿主类（含类外定义的成员函数）。
		if e.form == formIdent && e.name == "this" {
			return r.thisType(gc, fc, e.node)
		}
		// 命名空间别名（namespace na = ns; na::f()）解析为目标命名空间。
		if e.form == formIdent {
			if target := namespaceAliasTarget(fc, e.name); target != "" {
				if t := r.lookupType(gc, fc, target); t != nil {
					return t
				}
			}
		}
		// 裸标识符/成员作接收者时通常是变量（obj.method()），变量优先于同名类型。
		if t := r.declaredTypeOf(rc, r.resolveValue(rc, e)); t != nil {
			return t
		}
		// 成员名不是类型名：obj.field 的接收者类型未知时不回退按成员名查类型。
		if e.form == formMember {
			return nil
		}
		base := helper.BaseTypeName(e.name)
		// 模板声明引入的类型参数遮蔽同名全局类型：`(Dtype)1.` 中的 Dtype
		// 是模板参数，不应命中其它 TU 的 caffe::Dtype typedef。
		if base != "" && !strings.Contains(base, helper.QNSep) && r.templateParamAtElem(fc, e.node, base) {
			return nil
		}
		return r.expandAliasType(gc, fc, r.lookupTypeAt(rc, e.node, base))
	}
	return nil
}

// thisType 返回 this 的静态类型：宿主类/结构体。
// 类内成员函数直接取区间包含的类；类外定义（void Derived::f() {...}）按
// 作用域链上溯到最近的类型元素。测试宏合成函数（TEST_F/TYPED_TEST 等）位于
// 命名空间作用域，但其函数体语义上是测试套件类的成员函数，`this` 绑定到套件类。
func (r *SymbolResolver) thisType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) *model.CodeElement {
	if t := enclosingType(fc, node); t != nil {
		return t
	}
	for _, scope := range r.scopeChain(fc, node) {
		if scope == "" {
			break
		}
		if t := r.lookupType(gc, fc, scope); t != nil {
			return t
		}
		if t := r.testSuiteType(gc, fc, scope); t != nil {
			return t
		}
	}
	return nil
}

// testSuiteType 解析测试宏合成函数作用域对应的测试套件类。
// 合成函数名形如 `<套件名>` 或 `<套件名>$N`（见 preproc.synthTestFuncDecl 的
// `$N` 消歧），作用域 QN 为 `<ns>::<套件名>[$N]()`。剥去 `()` 与可选 `$N` 后
// 按类型查找：普通自由函数/成员函数/构造器剥壳后不是类型名，返回 nil。
func (r *SymbolResolver) testSuiteType(gc core.GlobalContext, fc core.FileContext, scope string) *model.CodeElement {
	base, ok := strings.CutSuffix(scope, "()")
	if !ok {
		return nil
	}
	if i := strings.LastIndexByte(base, '$'); i >= 0 && i < len(base)-1 {
		digits := true
		for _, c := range base[i+1:] {
			if c < '0' || c > '9' {
				digits = false
				break
			}
		}
		if digits {
			base = base[:i]
		}
	}
	return r.lookupType(gc, fc, base)
}

// textType 解析纯文本接收者的类型（公开 SPI 传入 receiver 字符串时）。
func (r *SymbolResolver) textType(rc *resolveCtx, e *expr) *model.CodeElement {
	if e == nil {
		return nil
	}
	key := rc.key("text", e.node, e.text)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	recv := strings.TrimSpace(e.text)
	if recv == "" {
		return nil
	}
	if recv == "this" || recv == "*this" {
		return r.thisType(gc, fc, e.node)
	}
	if t := r.lookupType(gc, fc, helper.BaseTypeName(recv)); t != nil {
		return r.expandAliasType(gc, fc, t)
	}
	return r.declaredTypeOf(rc, r.lookupScopedSymbol(gc, fc, e.node, recv))
}

// returnTypeOf 取函数元素的返回类型元素（优先 QN 版本，退回原始文本）。
// 源码内类型优先；外部类型（std::string 等）也返回外部类型元素，
// 使 `make().size()` 能按接收者类型解析为 std::string::size 而非 make()::size。
func (r *SymbolResolver) returnTypeOf(rc *resolveCtx, fn *model.CodeElement) *model.CodeElement {
	if fn == nil {
		return nil
	}
	key := rc.key("ret", nil, fn.QualifiedName)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	// 构造器调用：返回类型为宿主类本身（构造器没有返回类型元数据）。
	// 否则 `FilePath(p).RemoveExtension()` / `String(s).Compare()` 的链式
	// 成员调用会因接收者类型未知退化为裸名外部方法。
	if owner := constructorOwnerQN(fn.QualifiedName); owner != "" {
		if t := r.lookupType(gc, fc, owner); t != nil {
			return t
		}
	}
	// 外部类型方法：查内置返回类型表，恢复常见标准库方法的链式类型传播。
	if fn.IsFormExternal {
		if text, ok := builtinExternalReturnTypes[fn.QualifiedName]; ok {
			return r.resolveReturnTypeText(rc, text)
		}
		return nil
	}
	if fn.Extra == nil {
		return nil
	}
	for _, key := range []string{constants.FunctionReturnTypeWithQN, constants.FunctionReturnType} {
		if t, ok := fn.Extra.Mores[key].(string); ok && t != "" {
			base := helper.BaseTypeName(t)
			if elem := r.lookupType(gc, fc, base); elem != nil {
				return elem
			}
			if base == "" || r.IsPrimitive(base) || helper.IsTypeVariable(base) {
				continue
			}
			return helper.NewExternalElement(model.Class, base, base)
		}
	}
	return nil
}

// constructorOwnerQN 判断 QN 是否为构造器（`A::B::B(...)`），返回宿主类 QN。
// 析构器（`~B`）与普通方法返回空。
func constructorOwnerQN(qn string) string {
	base := qn
	if i := strings.Index(base, "("); i >= 0 {
		base = base[:i]
	}
	parts := strings.Split(base, "::")
	if len(parts) < 2 {
		return ""
	}
	last := parts[len(parts)-1]
	if last == "" || strings.HasPrefix(last, "~") || last != parts[len(parts)-2] {
		return ""
	}
	return strings.Join(parts[:len(parts)-1], "::")
}

// builtinExternalReturnTypes 是常见标准库方法的返回类型表（外部符号无源码
// 元数据，链式调用会在此断开）。只收录返回类型确定的少量方法，保持保守。
var builtinExternalReturnTypes = map[string]string{
	"std::string::substr":      "std::string",
	"std::string::append":      "std::string",
	"std::string::replace":     "std::string",
	"std::string::insert":      "std::string",
	"std::string::erase":       "std::string",
	"std::string::assign":      "std::string",
	"std::string::c_str":       "const char*",
	"std::string::data":        "const char*",
	"std::string_view::substr": "std::string_view",
	"std::stringstream::str":   "std::string",
	"std::ostringstream::str":  "std::string",
	"std::stringbuf::str":      "std::string",
}

// resolveReturnTypeText 把返回类型文本解析为类型元素；基本类型返回 nil
// （链式成员调用对基本类型无意义，避免误连 char::xxx 等外部方法）。
func (r *SymbolResolver) resolveReturnTypeText(rc *resolveCtx, text string) *model.CodeElement {
	key := rc.key("rettext", nil, text)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	base := helper.BaseTypeName(text)
	if base == "" || r.IsPrimitive(base) || helper.IsTypeVariable(base) || helper.IsPackExpansion(base) {
		return nil
	}
	if elem := r.lookupType(gc, fc, base); elem != nil {
		return elem
	}
	return helper.NewExternalElement(model.Class, base, base)
}

// elementTypeOf 返回容器下标访问的元素类型（vector<T> -> T，map<K,V> -> V）。
// 需要带模板实参的原始类型文本：type_with_qn 已剥离实参，无法解包。
func (r *SymbolResolver) elementTypeOf(rc *resolveCtx, container *expr) *model.CodeElement {
	if container == nil {
		return nil
	}
	key := rc.key("elem", container.node, container.name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	inner := r.containerElementText(rc, container)
	if inner == "" {
		return nil
	}
	inner = strings.TrimSuffix(inner, "*")
	inner = strings.TrimSuffix(inner, "&")
	base := helper.BaseTypeName(strings.TrimSpace(inner))
	if base == "" || r.IsPrimitive(base) || helper.IsTypeVariable(base) || helper.IsPackExpansion(base) {
		return nil
	}
	// 元素类型可能是不带限定的嵌套类型（如类内 vector<Callback*>），
	// 必须按容器表达式所在作用域解析，否则会跨文件命中同名嵌套类。
	var t *model.CodeElement
	if container.node != nil {
		t = r.lookupTypeAt(rc, container.node, base)
	} else {
		t = r.lookupType(gc, fc, base)
	}
	if t != nil {
		return t
	}
	return helper.NewExternalElement(model.Class, base, base)
}

// containerElementText 返回容器下标访问的元素类型原文（保留模板实参与指针/引用修饰）。
// 例如 vector<shared_ptr<Blob<Dtype>>> -> "shared_ptr<Blob<Dtype>>"。
func (r *SymbolResolver) containerElementText(rc *resolveCtx, container *expr) string {
	if container == nil {
		return ""
	}
	key := rc.key("elemtext", container.node, container.name)
	if !rc.enter(key) {
		return ""
	}
	defer rc.leave(key)
	raw := r.rawTypeTextOf(rc, container)
	args := helper.TemplateArgs(raw)
	if len(args) == 0 {
		return ""
	}
	idx := 0
	switch helper.BaseTypeName(raw) {
	case "std::map", "map", "std::unordered_map", "unordered_map",
		"std::multimap", "multimap", "std::unordered_multimap", "unordered_multimap":
		idx = 1
	}
	if idx >= len(args) {
		return ""
	}
	inner := strings.TrimSpace(args[idx])
	inner = strings.TrimPrefix(inner, "const ")
	return strings.TrimSpace(inner)
}

// rawTypeTextOf 返回表达式的静态类型原文（含模板实参），用于解包容器元素类型。
func (r *SymbolResolver) rawTypeTextOf(rc *resolveCtx, e *expr) string {
	if e == nil {
		return ""
	}
	key := rc.key("raw", e.node, e.name)
	if !rc.enter(key) {
		return ""
	}
	defer rc.leave(key)
	switch e.form {
	case formCall:
		fn := r.resolveFunc(rc, e)
		if fn == nil {
			return ""
		}
		if fn.Extra != nil {
			for _, key := range []string{constants.FunctionReturnDeclType, constants.FunctionReturnTypeWithQN, constants.FunctionReturnType} {
				if t, ok := fn.Extra.Mores[key].(string); ok && t != "" {
					return t
				}
			}
		}
		if fn.IsFormExternal {
			return builtinExternalReturnTypes[fn.QualifiedName]
		}
		return ""
	case formIdent, formMember, formScoped:
		v := r.resolveValue(rc, e)
		raw := declaredTypeWithArgs(v)
		// 容器别名（using Items = std::vector<Item>）的 type_with_qn 只保留
		// 展开后的容器名，模板实参丢失；用源码别名原文找到别名元素，
		// 回退到其 underlying 原文恢复元素类型。
		if raw != "" && !strings.Contains(raw, "<") {
			names := []string{raw}
			if v != nil && v.Extra != nil {
				for _, key := range []string{constants.VariableRawType, constants.FieldRawType} {
					if n, ok := v.Extra.Mores[key].(string); ok && n != "" && n != raw {
						names = append(names, n)
					}
				}
			}
			for _, name := range names {
				base := helper.BaseTypeName(name)
				if t := r.lookupTypeAt(rc, e.node, base); t != nil &&
					t.Kind == model.Type && t.Extra != nil {
					if u, ok := t.Extra.Mores[constants.TypeUnderlying].(string); ok &&
						strings.Contains(u, "<") {
						return u
					}
				}
			}
		}
		return raw
	case formText:
		return e.text
	}
	return ""
}

// declaredTypeKeys 是变量/字段声明类型的 Mores 键（优先 QN 版本，退回原始文本）。
var declaredTypeKeys = []string{
	constants.VariableTypeWithQN, constants.FieldTypeWithQN,
	constants.VariableRawType, constants.FieldRawType,
}

// expandAliasType 若 elem 是 typedef/using 别名，返回其底层类型元素。
// 接收者类型解析需要展开别名（`typedef generic::raw_protocol rp; rp::endpoint`），
// 否则会以别名自身 QN 为前缀拼出畸形成员 QN。
func (r *SymbolResolver) expandAliasType(gc core.GlobalContext, fc core.FileContext, elem *model.CodeElement) *model.CodeElement {
	if elem == nil || elem.Kind != model.Type || elem.Extra == nil {
		return elem
	}
	qn, _ := elem.Extra.Mores[constants.TypeUnderlyingWithQN].(string)
	if qn == "" || qn == elem.QualifiedName {
		return elem
	}
	// 别名底层是模板类型参数（using ParentType = P / using CurrentType = C）：
	// 没有具体静态类型，返回 nil 表示未知，避免把别名 QN 当成真实类型去拼
	// `ParentType::method` 这类幻影外部方法。必须先于短名查找：同文件可能
	// 存在另一类的同名别名 `using C = int;`，会把模板参数错误绑定过去。
	if params, ok := elem.Extra.Mores[constants.TemplateParams].(string); ok {
		if helper.TemplateParamNames(params)[helper.BaseTypeName(qn)] {
			return nil
		}
	}
	if t := r.lookupType(gc, fc, qn); t != nil {
		return t
	}
	return elem
}

// declaredTypeText 取变量/字段元素的声明类型原文。
func declaredTypeText(v *model.CodeElement) string {
	if v == nil || v.Extra == nil {
		return ""
	}
	for _, key := range declaredTypeKeys {
		if t, ok := v.Extra.Mores[key].(string); ok && t != "" {
			return t
		}
	}
	return ""
}

// declaredTypeOf 取变量/字段元素的声明类型元素。
// 源码内类型优先；外部类型（std::string 等）也返回外部类型元素，
// 使 `s.size()` 能按接收者类型解析为 std::string::size 而非退化为 s::size。
func (r *SymbolResolver) declaredTypeOf(rc *resolveCtx, v *model.CodeElement) *model.CodeElement {
	if v == nil {
		return nil
	}
	key := rc.key("decl", nil, v.QualifiedName)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	raw := declaredTypeText(v)
	if raw == "" {
		return nil
	}
	base := helper.BaseTypeName(raw)
	// auto / decltype 占位符：从初始化表达式推导声明类型。
	// `auto s = make(); s.run()` 否则只能靠短名碰运气命中。
	if base == "auto" || strings.HasPrefix(base, "decltype") {
		if t := r.deducePlaceholderType(rc, v); t != nil {
			return t
		}
	}
	if t := r.lookupType(gc, fc, base); t != nil {
		// typedef/using 别名展开到底层类型；别名指向模板类型参数时返回 nil。
		return r.expandAliasType(gc, fc, t)
	}
	// 智能指针/optional 解包：p->run() 的接收者类型是内层 T，而非包装类型。
	// type_with_qn 已剥离模板实参，需从原始声明文本取实参。
	if inner := unwrapPointerWrapper(declaredTypeWithArgs(v)); inner != "" {
		innerBase := helper.BaseTypeName(inner)
		if t := r.lookupType(gc, fc, innerBase); t != nil {
			return t
		}
		if innerBase != "" && !r.IsPrimitive(innerBase) && !helper.IsTypeVariable(innerBase) {
			return helper.NewExternalElement(model.Class, innerBase, innerBase)
		}
	}
	if base == "" || r.IsPrimitive(base) || helper.IsTypeVariable(base) {
		return nil
	}
	return helper.NewExternalElement(model.Class, base, base)
}

// fieldExprArrow 判断 field_expression 用的是 `->` 还是 `.`。
func fieldExprArrow(node coreast.Node) bool {
	for i := 0; i < node.ChildCount(); i++ {
		if c := node.Child(i); c != nil && c.Kind() == "->" {
			return true
		}
	}
	return false
}

// memberReceiverType 解析成员访问的接收者类型。
// `p->run()`（箭头）解包智能指针到内层类型；`p.reset()`（点号）访问的是包装
// 类型自身的方法，不能解包，否则会把 `shared_ptr::reset` 误解析为内层类型的成员。
func (r *SymbolResolver) memberReceiverType(rc *resolveCtx, e *expr) *model.CodeElement {
	if e == nil || e.recv == nil {
		return nil
	}
	key := rc.key("recv", e.node, e.name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	t := r.typeOf(rc, e.recv)
	if t == nil {
		return nil
	}
	if e.arrow {
		// 下标元素为智能指针时（vector<shared_ptr<Blob>> 的 blobs_[i]->m()），
		// typeOf 返回包装类型，需再解包一层到内层类型。
		if w := r.arrowUnwrapTypeOf(rc, e.recv); w != nil {
			return w
		}
		return t
	}
	if w := r.wrapperTypeOf(rc, e.recv); w != nil {
		return w
	}
	return t
}

// arrowUnwrapTypeOf 若接收者的静态类型是智能指针/optional 包装，返回解包后的内层
// 类型；否则返回 nil。用于 `->` 访问（含 `vec[i]->m()` 这类下标接收者）。
func (r *SymbolResolver) arrowUnwrapTypeOf(rc *resolveCtx, e *expr) *model.CodeElement {
	if e == nil {
		return nil
	}
	key := rc.key("arrow", e.node, e.name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	raw := r.rawTypeTextOf(rc, e)
	if raw == "" && e.form == formSubscript {
		raw = r.containerElementText(rc, e.recv)
	}
	inner := unwrapPointerWrapper(raw)
	if inner == "" {
		return nil
	}
	base := helper.BaseTypeName(inner)
	if base == "" || r.IsPrimitive(base) || helper.IsTypeVariable(base) {
		return nil
	}
	// 按接收者所在作用域解析内层类型，使 using 声明（含传递 include 中的
	// `using std::string;`）优先于全局短名，避免命中其它文件的同名类型
	// （如 gtest 的 testing::internal::string）。
	if t := r.lookupTypeAt(rc, e.node, base); t != nil {
		return t
	}
	return helper.NewExternalElement(model.Class, base, base)
}

// wrapperTypeOf 若接收者的声明类型是智能指针/optional 包装，返回包装类型本身
// （如 boost::shared_ptr），否则返回 nil。
func (r *SymbolResolver) wrapperTypeOf(rc *resolveCtx, e *expr) *model.CodeElement {
	key := rc.key("wrapper", nil, "")
	if e != nil {
		key = rc.key("wrapper", e.node, e.name)
	}
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	v := r.resolveValue(rc, e)
	if v == nil || v.Extra == nil {
		return nil
	}
	if unwrapPointerWrapper(declaredTypeWithArgs(v)) == "" {
		return nil
	}
	qn := ""
	if s, ok := v.Extra.Mores[constants.VariableTypeWithQN].(string); ok {
		qn = s
	}
	if qn == "" {
		if s, ok := v.Extra.Mores[constants.FieldTypeWithQN].(string); ok {
			qn = s
		}
	}
	if qn == "" {
		return nil
	}
	if t := r.lookupType(gc, fc, qn); t != nil {
		return t
	}
	return helper.NewExternalElement(model.Class, qn, qn)
}

// deducePlaceholderType 从变量初始化表达式推导 auto/decltype 的声明类型。
// 仅处理有初始化器的变量/字段；推导失败返回 nil，由调用方按占位符兜底。
func (r *SymbolResolver) deducePlaceholderType(rc *resolveCtx, v *model.CodeElement) *model.CodeElement {
	if v == nil || rc == nil || rc.fc == nil {
		return nil
	}
	// 自引用/间接自引用（auto x = f(x)）会让「推导初始化器类型 → 再次推导
	// 同一变量」无限递归；同一 QN 在会话内再次进入直接放弃。
	key := rc.key("auto", nil, v.QualifiedName)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	fc := rc.fc
	// 必须用文件作用域查找：初始化器 AST 节点只存在于当前文件的树。
	// 全局索引按裸 QN 去重，同 QN 跨文件（同名函数/局部变量）会命中他文件的节点，
	// 其字节偏移对当前文件源码越界（曾导致 slice bounds panic）。
	entry, ok := fc.FindByQualifiedName(v.QualifiedName)
	if !ok || entry.Node == nil || entry.Element == nil {
		return nil
	}
	src := *fc.SourceBytes()
	if entry.Node.EndByte() > len(src) {
		return nil
	}
	// range-for 循环变量（for (const auto &x : items)）没有初始化器：
	// 元素类型由被遍历容器的元素类型决定。
	if entry.Node.Kind() == "for_range_loop" {
		if right := entry.Node.ChildByFieldName("right"); right != nil {
			return r.elementTypeOf(rc, r.normalize(right, src))
		}
		return nil
	}
	init := initializerNodeOf(entry.Node, v.Name, src)
	if init == nil {
		return nil
	}
	return r.typeOf(rc, r.normalize(init, src))
}

// initializerNodeOf 在声明节点中定位名为 varName 的声明器的初始化表达式。
func initializerNodeOf(node coreast.Node, varName string, src []byte) coreast.Node {
	// 迭代式 DFS：JUCE 等库存在极深的表达式树（超长链式初始值），
	// 递归实现会击穿 1GB goroutine 栈导致进程崩溃。
	if node == nil {
		return nil
	}
	stack := []coreast.Node{node}
	const maxVisits = 1 << 20
	for visits := 0; len(stack) > 0 && visits < maxVisits; visits++ {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		if n.Kind() == "init_declarator" {
			if d := n.ChildByFieldName("declarator"); d != nil &&
				declaratorBaseName(helper.GetNodeContent(d, src)) == varName {
				if val := n.ChildByFieldName("value"); val != nil {
					return val
				}
			}
		}
		// 逆序压栈，保持与递归前序遍历一致的查找顺序。
		for i := n.NamedChildCount() - 1; i >= 0; i-- {
			stack = append(stack, n.NamedChild(i))
		}
	}
	return nil
}

// functionPointerTarget 解析函数指针变量调用：从初始化器取绑定的函数名。
// 仅处理 `fp = foo` / `fp = &foo` 形态；后续赋值重绑定不追踪。
func (r *SymbolResolver) functionPointerTarget(rc *resolveCtx, v *model.CodeElement, call *callInfo) *model.CodeElement {
	fc := rc.fc
	if v == nil || v.Extra == nil || v.Kind != model.Variable {
		return nil
	}
	declType, _ := v.Extra.Mores[constants.VariableDeclType].(string)
	if !strings.Contains(declType, "(*") {
		return nil
	}
	// 同 deducePlaceholderType：初始化器节点必须取自当前文件，避免跨文件 QN 撞车。
	entry, ok := fc.FindByQualifiedName(v.QualifiedName)
	if !ok || entry.Node == nil || entry.Element == nil {
		return nil
	}
	src := *fc.SourceBytes()
	if entry.Node.EndByte() > len(src) {
		return nil
	}
	init := initializerNodeOf(entry.Node, v.Name, src)
	if init == nil {
		return nil
	}
	name := referencedFuncName(init, src)
	if name == "" {
		return nil
	}
	return r.lookupScopedFunc(rc, init, name, call)
}

// referencedFuncName 取初始化表达式引用的函数名（foo / &foo / ns::foo）。
func referencedFuncName(node coreast.Node, src []byte) string {
	switch node.Kind() {
	case "identifier":
		return helper.GetNodeContent(node, src)
	case "qualified_identifier":
		// ns::foo 按短名查找（FindByShortName 以元素 Name 为键）。
		text := helper.GetNodeContent(node, src)
		if i := strings.LastIndex(text, helper.QNSep); i >= 0 {
			return text[i+len(helper.QNSep):]
		}
		return text
	case "pointer_expression":
		if a := node.ChildByFieldName("argument"); a != nil {
			return referencedFuncName(a, src)
		}
	}
	return ""
}

// declaratorBaseName 取声明器文本中的标识符名（剥离 * / & / 数组 / 参数列表）。
func declaratorBaseName(text string) string {
	text = strings.TrimSpace(text)
	// 函数指针声明器 `(*op)(int, int)`：名字在首对括号内。
	if strings.HasPrefix(text, "(") {
		if end := strings.Index(text, ")"); end > 0 {
			inner := strings.TrimLeft(text[1:end], "*& \t")
			if i := strings.LastIndex(inner, helper.QNSep); i >= 0 {
				inner = inner[i+len(helper.QNSep):]
			}
			return strings.TrimSpace(inner)
		}
	}
	text = strings.TrimLeft(text, "*& \t")
	for i, ch := range text {
		if ch == '(' || ch == '[' || ch == '=' || ch == ' ' || ch == '\t' {
			return text[:i]
		}
	}
	return text
}

// declaredTypeWithArgs 优先返回带模板实参的声明类型文本。
// type_with_qn 已剥离实参（std::unique_ptr<Svc> -> std::unique_ptr），
// 解包包装类型时需要原始文本。
func declaredTypeWithArgs(v *model.CodeElement) string {
	if v == nil || v.Extra == nil {
		return ""
	}
	for _, key := range declaredTypeKeys {
		if t, ok := v.Extra.Mores[key].(string); ok && strings.Contains(t, "<") {
			return t
		}
	}
	return declaredTypeText(v)
}

// pointerWrappers 是「解包后按内层类型解析成员」的包装类型。
// 容器（vector/map 等）不在其中：它们的成员属于容器自身。
var pointerWrappers = map[string]bool{
	"std::unique_ptr": true, "unique_ptr": true,
	"std::shared_ptr": true, "shared_ptr": true,
	"std::weak_ptr": true, "weak_ptr": true,
	"std::optional": true, "optional": true,
	"boost::scoped_ptr": true, "scoped_ptr": true,
	"linked_ptr": true,
}

// unwrapPointerWrapper 返回智能指针/optional 的首个模板实参；非包装类型返回空。
func unwrapPointerWrapper(raw string) string {
	base := helper.BaseTypeName(raw)
	if !pointerWrappers[base] {
		// 限定名包装类型（如 `internal::scoped_ptr`）：按末段匹配已知包装名。
		if i := strings.LastIndex(base, helper.QNSep); i >= 0 {
			base = base[i+len(helper.QNSep):]
		}
		if !pointerWrappers[base] {
			return ""
		}
	}
	args := helper.TemplateArgs(raw)
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// =============================================================================
// 类型/成员查找
// =============================================================================

// usingNamespaces 返回文件通过 `using namespace` 引入的命名空间。
func usingNamespaces(fc core.FileContext) []string {
	if ua, ok := fc.(cppctx.UsingAware); ok {
		return ua.UsingNamespaces()
	}
	return nil
}

// usingQNMatches 判断源码元素 QN 是否命中 using 目标。
// using 目标可能是相对限定名（`using internal::f;`），源码 QN 带当前命名空间
// 前缀（`testing::internal::f(...)`），故除精确/前缀匹配外还接受 `::目标` 后缀。
func usingQNMatches(qn, target string) bool {
	if qn == target || strings.HasPrefix(qn, target+"(") {
		return true
	}
	return strings.HasSuffix(qn, helper.QNSep+target) ||
		strings.Contains(qn, helper.QNSep+target+"(")
}

// usingTarget 返回 using 声明引入的短名对应的目标限定名。
func usingTarget(fc core.FileContext, name string) string {
	if ua, ok := fc.(cppctx.UsingAware); ok {
		if t, found := ua.UsingAlias(name); found {
			return t
		}
	}
	return ""
}

// templateParamAt 判断 name 是否为 node 所在模板声明（类/函数模板）的参数。
// 模板类型参数（Dtype/TypeParam/N）不是真实类型依赖，解析时应返回 nil，
// 否则会被其它文件的同名 typedef 污染（如 caffe 的 Dtype）。
func templateParamAt(node coreast.Node, name string, src []byte) bool {
	if node == nil || name == "" {
		return false
	}
	for anc := node; anc != nil; anc = anc.Parent() {
		if anc.Kind() != "template_declaration" {
			continue
		}
		for i := 0; i < anc.NamedChildCount(); i++ {
			ch := anc.NamedChild(i)
			if ch == nil || ch.Kind() != "template_parameter_list" {
				continue
			}
			found := false
			for j := 0; j < ch.NamedChildCount(); j++ {
				p := ch.NamedChild(j)
				if p == nil {
					continue
				}
				if n := p.ChildByFieldName("name"); n != nil {
					found = true
					if strings.TrimSpace(n.Utf8Text(src)) == name {
						return true
					}
				}
			}
			if found {
				continue
			}
			// 退化：从参数文本解析（部分 grammar 无 name 字段）。
			if helper.TemplateParamNames(ch.Utf8Text(src))[name] {
				return true
			}
		}
	}
	return false
}

// templateParamAtElem 判断 name 是否为 node 所在模板声明的词法参数，或所在
// 作用域元素（如 TYPED_TEST 合成函数）声明的模板参数。
func (r *SymbolResolver) templateParamAtElem(fc core.FileContext, node coreast.Node, name string) bool {
	if name == "" {
		return false
	}
	if templateParamAt(node, name, *fc.SourceBytes()) {
		return true
	}
	if e := enclosingScope(fc, node); e != nil && e.Extra != nil {
		raw, _ := e.Extra.Mores[constants.TemplateParams].(string)
		return helper.TemplateParamNames(raw)[name]
	}
	return false
}

// namespaceAt 返回节点所在元素的命名空间 QN（全局为空）。
func namespaceAt(fc core.FileContext, node coreast.Node) string {
	if e := enclosingScope(fc, node); e != nil {
		return e.NamespaceQN
	}
	return ""
}

// expandNamespaceAlias 若限定名的首段是命名空间别名，替换为目标命名空间。
// 例：alias_ns::inner::Deep → outer::middle::inner::Deep。
func expandNamespaceAlias(fc core.FileContext, qn string) string {
	if !strings.Contains(qn, helper.QNSep) {
		return qn
	}
	parts := strings.SplitN(qn, helper.QNSep, 2)
	if target := namespaceAliasTarget(fc, parts[0]); target != "" {
		return target + helper.QNSep + parts[1]
	}
	return qn
}

// namespaceAliasTarget 返回命名空间别名对应的目标命名空间名。
func namespaceAliasTarget(fc core.FileContext, name string) string {
	if ua, ok := fc.(cppctx.UsingAware); ok {
		if t, found := ua.NamespaceAlias(name); found {
			return t
		}
	}
	return ""
}

// lookupTypeAt 按使用位置查找类型：非限定名先沿词法作用域链查找，
// 再退回全局 lookupType（限定名/文件短名/全局短名）。
func (r *SymbolResolver) lookupTypeAt(rc *resolveCtx, node coreast.Node, name string) *model.CodeElement {
	key := rc.key("lookupType", node, name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	if node != nil && !strings.Contains(name, helper.QNSep) {
		for _, scope := range r.scopeChain(fc, node) {
			// using 声明在声明所在作用域引入符号，优先于全局作用域（空 scope）。
			if scope == "" {
				target := usingTarget(fc, name)
				if target == "" {
					// 本文件无 using 时，查传递 include 中命名空间匹配的 using。
					target = cppctx.TransitiveUsingTarget(gc, fc, name, namespaceAt(fc, node))
				}
				if target != "" && target != name {
					if t := r.lookupTypeAt(rc, node, target); t != nil {
						return t
					}
					// using 目标不在源码内：以目标限定名作为外部符号返回，
					// 不回退全局短名（否则会命中其它文件的同名类型）。
					return helper.NewExternalElement(model.Class, helper.BaseTypeName(target), target)
				}
			}
			qn := helper.BuildQN(scope, name)
			// 本文件内同作用域定义优先，避免命中其它文件的同名类型。
			for _, e := range localEntriesInScope(fc, scope, name) {
				if isTypeKind(e.Element.Kind) {
					return e.Element
				}
			}
			// 全局作用域：本文件短名优先于其它文件的全局精确 QN
			// （否则模板别名 Vec 会遮蔽本文件的 op::Vec）。
			if scope == "" {
				if entries, ok := fc.FindByShortName(name); ok {
					for _, e := range entries {
						if isTypeKind(e.Element.Kind) && !isLocalScopeQN(e.Element.EnclosingQN) {
							return e.Element
						}
					}
				}
			}
			// 局部作用域内的类型只在本文件可见，不能跨文件按 QN 回退。
			if isLocalScopeQN(scope) {
				continue
			}
			for _, entry := range gc.FindAllByQualifiedName(qn) {
				if isTypeKind(entry.Element.Kind) {
					return entry.Element
				}
			}
		}
	}
	return r.lookupType(gc, fc, name)
}

// lookupType 按限定名/短名查找类型元素。
func (r *SymbolResolver) lookupType(gc core.GlobalContext, fc core.FileContext, name string) *model.CodeElement {
	// 命名空间别名前缀展开：alias_ns::inner::Deep → outer::middle::inner::Deep。
	name = expandNamespaceAlias(fc, name)
	// 非限定名：本文件定义优先，避免跨文件同名类型互相污染。
	// 顺序：本文件全局作用域精确 QN → 本文件短名 → 全局精确 QN。
	// 文件短名必须先于全局精确 QN：否则其它文件的全局符号（如模板别名 Vec）
	// 会遮蔽本文件 namespace 内的同名类型（op::Vec）。
	if !strings.Contains(name, helper.QNSep) {
		for _, e := range localEntriesInScope(fc, "", name) {
			if isTypeKind(e.Element.Kind) {
				return e.Element
			}
		}
		if entries, ok := fc.FindByShortName(name); ok {
			for _, e := range entries {
				if isTypeKind(e.Element.Kind) && !isLocalScopeQN(e.Element.EnclosingQN) {
					return e.Element
				}
			}
		}
	}
	for _, entry := range gc.FindAllByQualifiedName(name) {
		if isTypeKind(entry.Element.Kind) {
			return entry.Element
		}
	}
	// 相对限定名：namespace app 内的 core::Base 实为 app::core::Base。
	if strings.Contains(name, helper.QNSep) {
		var namespaces []string
		if nfc, ok := fc.(cppctx.NamespaceAware); ok {
			namespaces = nfc.Namespaces()
		}
		for _, ns := range namespaces {
			if cand := helper.BuildQN(ns, name); cand != name {
				for _, entry := range gc.FindAllByQualifiedName(cand) {
					if isTypeKind(entry.Element.Kind) {
						return entry.Element
					}
				}
			}
		}
	}
	// 文件内短名优先（C 无 ns 时尤其重要）。函数内局部类型只在该函数内可见，
	// 不能作为本文件全局短名命中（避免无关函数里的 `using D = ...` 污染）。
	if entries, ok := fc.FindByShortName(name); ok {
		for _, e := range entries {
			if isTypeKind(e.Element.Kind) && !isLocalScopeQN(e.Element.EnclosingQN) {
				return e.Element
			}
		}
	}
	// using namespace 引入的命名空间：`using namespace caffe;` 后 `db::DB`
	// 应解析为 `caffe::db::DB`，`db` 本身也应解析为 `caffe::db`。
	// 放在文件内短名之后：同文件全局类型优先于 using 引入的同名类型。
	for _, ns := range usingNamespaces(fc) {
		cand := helper.BuildQN(ns, name)
		for _, entry := range gc.FindAllByQualifiedName(cand) {
			if isTypeKind(entry.Element.Kind) {
				return entry.Element
			}
		}
	}
	// 全局短名（跨文件）。按 QN 排序，避免同名类型命中依赖注册顺序。
	// 函数内局部类型不参与跨文件短名匹配。
	for _, def := range r.sortedGlobalShortName(gc, name) {
		if isTypeKind(def.Element.Kind) && !isLocalScopeQN(def.Element.EnclosingQN) {
			return def.Element
		}
	}
	return nil
}

// localEntriesInScope 返回本文件内属于指定作用域 scope、短名为 name 的全部条目。
// 用于在作用域链查找时优先命中同文件定义，避免跨文件同名 QN 互相污染。
func localEntriesInScope(fc core.FileContext, scope, name string) []*core.DefinitionEntry {
	entries, ok := fc.FindByShortName(name)
	if !ok {
		return nil
	}
	// FindByShortName 已按短名过滤（e.Element.Name == name），故
	// BuildQN(e.ParentQN, name) == BuildQN(scope, name) 等价于父 QN 相同
	// （"::" 与空父级等价）。避免逐候选拼 QN 造成热路径开销。
	scope = normalizeParentQN(scope)
	var out []*core.DefinitionEntry
	for _, e := range entries {
		if normalizeParentQN(e.ParentQN) == scope {
			out = append(out, e)
		}
	}
	return out
}

// normalizeParentQN 把「无父级」的两种表示（空串与 "::"）归一。
func normalizeParentQN(qn string) string {
	if qn == "::" {
		return ""
	}
	return qn
}

// sortedByQN 返回按限定名排序的副本，消除跨文件同名符号对注册顺序的依赖。
func sortedByQN(defs []*core.DefinitionEntry) []*core.DefinitionEntry {
	out := append([]*core.DefinitionEntry(nil), defs...)
	sort.Slice(out, func(i, j int) bool {
		qi, qj := out[i].Element.QualifiedName, out[j].Element.QualifiedName
		if qi != qj {
			return qi < qj
		}
		// 同 QN（跨文件的前向声明 + 定义）：定义优先，避免同名声明遮蔽定义成员。
		di, dj := cppctx.IsDeclaration(out[i].Element), cppctx.IsDeclaration(out[j].Element)
		if di != dj {
			return !di
		}
		return out[i].Element.Path < out[j].Element.Path
	})
	return out
}

// lookupMember 在类型（含基类）中查找字段/枚举常量。
func (r *SymbolResolver) lookupMember(gc core.GlobalContext, fc core.FileContext, owner *model.CodeElement, name string) *model.CodeElement {
	for _, o := range r.typeChain(gc, fc, owner, 0) {
		qn := helper.BuildQN(o.QualifiedName, name)
		// 本文件内成员优先，避免跨文件同名类型的成员互相污染。
		for _, e := range localEntriesInScope(fc, o.QualifiedName, name) {
			switch e.Element.Kind {
			case model.Field, model.Variable, model.EnumConstant:
				return e.Element
			}
		}
		for _, entry := range gc.FindAllByQualifiedName(qn) {
			switch entry.Element.Kind {
			case model.Field, model.Variable, model.EnumConstant:
				return entry.Element
			}
		}
		// 无作用域枚举的枚举项注入直接外层类作用域：Caffe::CPU 命中 Caffe::Brew::CPU。
		if e := r.lookupInjectedEnumConstant(gc, fc, o.QualifiedName, name); e != nil {
			return e
		}
	}
	return nil
}

// lookupInjectedEnumConstant 查找无作用域枚举注入到 owner 作用域的枚举项。
// C++ 中无作用域枚举的枚举项注入其直接外层作用域（类/命名空间），
// 因此 `Caffe::CPU` 应命中 `Caffe::Brew::CPU`（Brew 非 enum class）。
func (r *SymbolResolver) lookupInjectedEnumConstant(gc core.GlobalContext, fc core.FileContext, ownerQN, name string) *model.CodeElement {
	if ownerQN == "" || name == "" {
		return nil
	}
	if entries, ok := fc.FindByShortName(name); ok {
		if e := r.matchInjectedEnumConstant(gc, entries, ownerQN, name); e != nil {
			return e
		}
	}
	return r.matchInjectedEnumConstant(gc, r.sortedGlobalShortName(gc, name), ownerQN, name)
}

// matchInjectedEnumConstant 在候选条目中找「直接外层作用域为 ownerQN 的无作用域枚举」的枚举项。
func (r *SymbolResolver) matchInjectedEnumConstant(gc core.GlobalContext, entries []*core.DefinitionEntry, ownerQN, name string) *model.CodeElement {
	for _, entry := range entries {
		e := entry.Element
		if e == nil || e.Kind != model.EnumConstant || e.Name != name {
			continue
		}
		enumQN := helper.PkgOf(e.QualifiedName)
		if enumQN == "" || helper.PkgOf(enumQN) != ownerQN {
			continue
		}
		for _, ee := range gc.FindAllByQualifiedName(enumQN) {
			if ee.Element == nil || ee.Element.Kind != model.Enum {
				continue
			}
			if ee.Element.Extra != nil {
				if scoped, _ := ee.Element.Extra.Mores[constants.EnumIsScoped].(bool); scoped {
					continue
				}
			}
			return e
		}
	}
	return nil
}

// lookupMemberFunc 在类型（含基类）中查找方法。
func (r *SymbolResolver) lookupMemberFunc(rc *resolveCtx, owner *model.CodeElement, name string, call *callInfo) *model.CodeElement {
	gc, fc := rc.gc, rc.fc
	for _, o := range r.typeChain(gc, fc, owner, 0) {
		// 本文件内成员函数优先。
		var localFuncs []*core.DefinitionEntry
		for _, e := range localEntriesInScope(fc, o.QualifiedName, name) {
			if isFunctionKind(e.Element.Kind) {
				localFuncs = append(localFuncs, e)
			}
		}
		if len(localFuncs) > 0 {
			if e := r.pickOverload(rc, localFuncs, call); e != nil {
				return e.Element
			}
		}
		qn := helper.BuildQN(o.QualifiedName, name)
		if entries, ok := gc.FindOverloadCandidates(qn); ok {
			if e := r.pickOverload(rc, entries, call); e != nil {
				return e.Element
			}
		}
	}
	return nil
}

// lookupConstructor 在类型中查找与实参个数匹配的构造器元素。
// 仅 Class/Struct 有构造器语义；typedef（TYPE）等返回 nil。
func (r *SymbolResolver) lookupConstructor(rc *resolveCtx, t *model.CodeElement, call *callInfo) *model.CodeElement {
	gc := rc.gc
	if t == nil || (t.Kind != model.Class && t.Kind != model.Struct) {
		return nil
	}
	qn := helper.BuildQN(t.QualifiedName, t.Name)
	entries, ok := gc.FindOverloadCandidates(qn)
	if !ok {
		return nil
	}
	// 仅保留与类型定义同文件的构造器：跨文件同名类型（如不同 TU 各自定义 Widget）
	// 的构造器 QN 相同，若不过滤会把 new Widget() 错配到另一文件的 Widget 构造器。
	// 构造器必在类体内声明（内联定义或声明），故同文件过滤不会漏掉头/源分离场景。
	sameFile := make([]*core.DefinitionEntry, 0, len(entries))
	for _, e := range entries {
		if e.Element != nil && e.Element.Path == t.Path {
			sameFile = append(sameFile, e)
		}
	}
	if e := r.pickOverload(rc, sameFile, call); e != nil {
		return e.Element
	}
	return nil
}

// externalTypeOf 按类型原文产外部类型元素（保留 :: 限定与原始形态）。
func (r *SymbolResolver) externalTypeOf(raw string) *model.CodeElement {
	raw = strings.TrimPrefix(helper.NormalizeTypeText(raw), "::")
	base := helper.BaseTypeName(raw)
	if base == "" || base == "?" {
		return nil
	}
	// 宏归一化按原始字节取文本可能残留宏包裹符号（`X)` / `X)*`），
	// 不是真实类型名；拒绝而非臆造。
	if !helper.IsValidQualifiedTypeName(base) {
		return nil
	}
	if r.IsPrimitive(base) {
		return &model.CodeElement{Name: base, QualifiedName: base, Kind: model.Primitive, IsFormExternal: true}
	}
	if helper.IsTypeVariable(base) {
		return nil
	}
	return helper.NewExternalElement(model.Class, base, raw)
}

// typeChain 返回类型自身及其基类链（广度优先，去环）。
func (r *SymbolResolver) typeChain(gc core.GlobalContext, fc core.FileContext, owner *model.CodeElement, depth int) []*model.CodeElement {
	return r.typeChainSeen(gc, fc, owner, depth, make(map[string]struct{}))
}

// typeChainSeen 是 typeChain 的实现：用已访问 QN 集合剪掉菱形/循环继承，
// 深度上限仍保留作为兜底。继承链在合法源码中远短于上限。
func (r *SymbolResolver) typeChainSeen(gc core.GlobalContext, fc core.FileContext, owner *model.CodeElement, depth int, seen map[string]struct{}) []*model.CodeElement {
	if owner == nil || depth > 8 {
		return nil
	}
	if _, ok := seen[owner.QualifiedName]; ok {
		return nil
	}
	seen[owner.QualifiedName] = struct{}{}
	out := []*model.CodeElement{owner}
	if owner.Extra == nil {
		return out
	}
	supers, _ := owner.Extra.Mores[constants.ClassSuperClass].([]string)
	for _, s := range supers {
		base := r.lookupType(gc, fc, helper.BaseTypeName(s))
		if base == nil || base.IsFormExternal || base.QualifiedName == owner.QualifiedName {
			continue
		}
		out = append(out, r.typeChainSeen(gc, fc, base, depth+1, seen)...)
	}
	return out
}

// lambdaElementOf 返回与给定 lambda_expression 节点位置一致的 Lambda 元素。
func lambdaElementOf(fc core.FileContext, node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	for _, entry := range fc.Definitions() {
		if entry.Element.Kind != model.Lambda || entry.Node == nil {
			continue
		}
		if entry.Node.Equal(node) {
			return entry.Element
		}
		// 动作遍历可能使用原始树/回补树，节点指针不同但字节区间一致
		// （投影等长），按区间兜底匹配。
		if entry.Node.StartByte() == node.StartByte() && entry.Node.EndByte() == node.EndByte() {
			return entry.Element
		}
		// 不同树对 lambda 尾部 `()` 的归属可能不同，导致 EndByte 不一致；
		// lambda 必以 `[` 开头，起始字节唯一，退化为按 StartByte 匹配。
		if entry.Node.StartByte() == node.StartByte() {
			return entry.Element
		}
	}
	return nil
}

// enclosingType 返回节点所属的类/结构体元素。
func enclosingType(fc core.FileContext, node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	start, end := node.StartByte(), node.EndByte()
	if sc, ok := fc.(cppctx.ScopeSpanAware); ok {
		return sc.EnclosingTypeAt(start, end)
	}
	var best *model.CodeElement
	bestSpan := -1
	for _, entry := range fc.Definitions() {
		k := entry.Element.Kind
		if k != model.Class && k != model.Struct {
			continue
		}
		if entry.Node == nil {
			continue
		}
		s, e := entry.Node.StartByte(), entry.Node.EndByte()
		if s <= start && end <= e {
			if span := e - s; bestSpan < 0 || span < bestSpan {
				bestSpan, best = span, entry.Element
			}
		}
	}
	return best
}

// =============================================================================
// 作用域链查找
// =============================================================================

// scopeChain 返回节点的词法作用域 QN 链（最内层 → 最外层 → ""）。
func (r *SymbolResolver) scopeChain(fc core.FileContext, node coreast.Node) []string {
	var chain []string
	// 控制流语句的条件/初始化/更新表达式不在语句体块内，但语句内声明的变量
	// （if/while/switch 条件声明、for 初始化变量）挂在语句体块下。此处把该块
	// 显式加入作用域链，避免退化为文件短名而误命中同名变量。
	for anc := node.Parent(); anc != nil; anc = anc.Parent() {
		if !isControlFlowKind(anc.Kind()) || !nodeInStatementHead(node, anc) {
			continue
		}
		if body := primaryBodyNode(anc); body != nil {
			if qn := blockQNByRange(fc, body); qn != "" {
				chain = append(chain, qn)
			}
		}
	}
	owner := enclosingScope(fc, node)
	if owner != nil {
		chain = append(chain, owner.QualifiedName)
		for scope := helper.PkgOf(owner.QualifiedName); scope != ""; {
			chain = append(chain, scope)
			next := helper.PkgOf(scope)
			if next == scope {
				break
			}
			scope = next
		}
	}
	chain = append(chain, "")
	return chain
}

// enclosingScope 返回节点所属的最内层作用域元素（函数/方法/类/Lambda/块）。
func enclosingScope(fc core.FileContext, node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	start, end := node.StartByte(), node.EndByte()
	if sc, ok := fc.(cppctx.ScopeSpanAware); ok {
		return sc.EnclosingScopeAt(start, end)
	}
	var best *model.CodeElement
	bestSpan := -1
	for _, entry := range fc.Definitions() {
		if !helper.IsScopeContainer(entry.Element.Kind) {
			continue
		}
		if entry.Node == nil {
			continue
		}
		s, e := entry.Node.StartByte(), entry.Node.EndByte()
		if s <= start && end <= e {
			if span := e - s; bestSpan < 0 || span < bestSpan {
				bestSpan, best = span, entry.Element
			}
		}
	}
	return best
}

// isLocalScopeQN 判断作用域 QN 是否为函数/方法/块/lambda 等局部作用域。
// 局部作用域内的名字只在本文件可见，不能跨文件按 QN 回退（不同文件的同名
// 函数如 main 会共享 QN，跨文件回退会命中其它文件的局部变量）。
func isLocalScopeQN(scope string) bool {
	return strings.Contains(scope, "(")
}

// lookupLocalVariable 仅沿词法作用域链查找局部变量（不跨文件、不查全局短名）。
// 用于判定「被调用者其实是局部可调用对象」，避免误产外部函数。
func (r *SymbolResolver) lookupLocalVariable(gc core.GlobalContext, fc core.FileContext, node coreast.Node, name string) *model.CodeElement {
	for _, scope := range r.scopeChain(fc, node) {
		// 本文件内同作用域局部变量优先。
		for _, e := range localEntriesInScope(fc, scope, name) {
			if e.Element.Kind == model.Variable {
				return e.Element
			}
		}
		if isLocalScopeQN(scope) {
			continue
		}
		qn := helper.BuildQN(scope, name)
		for _, entry := range gc.FindAllByQualifiedName(qn) {
			if entry.Element.Kind == model.Variable {
				return entry.Element
			}
		}
	}
	return nil
}

// lookupScopedSymbol 沿作用域链查找变量/字段/枚举常量。
func (r *SymbolResolver) lookupScopedSymbol(gc core.GlobalContext, fc core.FileContext, node coreast.Node, name string) *model.CodeElement {
	for _, scope := range r.scopeChain(fc, node) {
		// using 声明在声明所在作用域引入符号，优先于全局作用域（空 scope）。
		if scope == "" {
			if target := usingTarget(fc, name); target != "" && target != name {
				if elem := r.lookupScopedSymbol(gc, fc, node, target); elem != nil {
					return elem
				}
			}
		}
		qn := helper.BuildQN(scope, name)
		// 本文件内同作用域定义优先，避免命中其它文件的同名变量/字段/常量。
		for _, e := range localEntriesInScope(fc, scope, name) {
			switch e.Element.Kind {
			case model.Variable, model.Field, model.EnumConstant:
				return e.Element
			}
		}
		// 局部作用域（函数/方法/块/lambda）内的名字只在本文件可见，不能跨文件
		// 按 QN 回退：不同文件的同名函数（如 main）会共享 QN，跨文件回退会命中
		// 其它文件的局部变量（如两个文件各自 main 里的 datum）。
		if isLocalScopeQN(scope) {
			continue
		}
		for _, entry := range gc.FindAllByQualifiedName(qn) {
			switch entry.Element.Kind {
			case model.Variable, model.Field, model.EnumConstant:
				return entry.Element
			}
		}
		// 无作用域枚举的枚举项注入直接外层作用域（类/命名空间）。
		if e := r.lookupInjectedEnumConstant(gc, fc, scope, name); e != nil {
			return e
		}
	}
	// 文件内短名（同文件全局变量/字段）。
	if entries, ok := fc.FindByShortName(name); ok {
		for _, e := range entries {
			switch e.Element.Kind {
			case model.Variable, model.Field, model.EnumConstant:
				return e.Element
			}
		}
	}
	// 全局短名（跨文件全局变量/枚举常量）。按 QN 排序，避免命中依赖注册顺序。
	// 必须排除局部变量与类字段：它们不具全局可见性，按短名跨文件命中会
	// 把 `std::runtime_error(...)` 的 `std` 误解析为别的文件里的局部变量。
	for _, def := range r.sortedGlobalShortName(gc, name) {
		switch def.Element.Kind {
		case model.EnumConstant:
			return def.Element
		case model.Variable:
			if isGlobalVariable(def.Element) {
				return def.Element
			}
		}
	}
	return nil
}

// isGlobalVariable 判断变量是否为文件/全局作用域变量。
func isGlobalVariable(e *model.CodeElement) bool {
	if e == nil || e.Extra == nil {
		return false
	}
	isGlobal, _ := e.Extra.Mores[constants.VariableIsGlobal].(bool)
	return isGlobal
}

// lookupNamespaceSymbol 在命名空间接收者（ns::v）下查找变量/枚举常量。
// 只看 QN 前缀为 ns 的候选，保留 inline namespace 成员，避免全局短名污染。
func (r *SymbolResolver) lookupNamespaceSymbol(gc core.GlobalContext, ns *model.CodeElement, name string) *model.CodeElement {
	if ns == nil || ns.QualifiedName == "" {
		return nil
	}
	prefix := ns.QualifiedName + helper.QNSep
	for _, entry := range gc.FindAllByQualifiedName(helper.BuildQN(ns.QualifiedName, name)) {
		switch entry.Element.Kind {
		case model.Variable, model.Field, model.EnumConstant:
			return entry.Element
		}
	}
	for _, def := range r.sortedGlobalShortName(gc, name) {
		if !strings.HasPrefix(def.Element.QualifiedName, prefix) {
			continue
		}
		switch def.Element.Kind {
		case model.Variable, model.Field, model.EnumConstant:
			return def.Element
		}
	}
	return nil
}

// lookupNamespaceFunc 在命名空间接收者（ns::f）下查找函数。
// 只看 QN 前缀为 ns 的候选，保留 inline namespace 成员，避免全局短名污染。
func (r *SymbolResolver) lookupNamespaceFunc(rc *resolveCtx, ns *model.CodeElement, name string, call *callInfo) *model.CodeElement {
	gc := rc.gc
	if ns == nil || ns.QualifiedName == "" {
		return nil
	}
	if entries, ok := gc.FindOverloadCandidates(helper.BuildQN(ns.QualifiedName, name)); ok {
		if e := r.pickOverload(rc, entries, call); e != nil {
			return e.Element
		}
	}
	prefix := ns.QualifiedName + helper.QNSep
	var funcs []*core.DefinitionEntry
	for _, def := range gc.FindByShortName(name) {
		if isFunctionKind(def.Element.Kind) && strings.HasPrefix(def.Element.QualifiedName, prefix) {
			funcs = append(funcs, def)
		}
	}
	if len(funcs) > 0 {
		if e := r.pickOverload(rc, sortedByQN(funcs), call); e != nil {
			return e.Element
		}
	}
	return nil
}

// lookupAbsoluteFunc 按绝对 QN 查找函数（前导 `::` 限定全局作用域）。
// 不做当前命名空间前缀补全，避免 `::f` 命中当前命名空间里的同名函数。
func (r *SymbolResolver) lookupAbsoluteFunc(rc *resolveCtx, node coreast.Node, name string, call *callInfo) *model.CodeElement {
	gc, fc := rc.gc, rc.fc
	if name == "" {
		return nil
	}
	if entries, ok := gc.FindOverloadCandidates(name); ok {
		if e := r.pickOverload(rc, entries, call); e != nil {
			return e.Element
		}
	}
	scope := helper.PkgOf(name)
	short := helper.BaseTypeName(name)
	var funcs []*core.DefinitionEntry
	for _, e := range localEntriesInScope(fc, scope, short) {
		if isFunctionKind(e.Element.Kind) {
			funcs = append(funcs, e)
		}
	}
	if len(funcs) > 0 {
		if e := r.pickOverload(rc, funcs, call); e != nil {
			return e.Element
		}
	}
	return nil
}

// lookupScopedFunc 沿作用域链查找函数/方法。
func (r *SymbolResolver) lookupScopedFunc(rc *resolveCtx, node coreast.Node, name string, call *callInfo) *model.CodeElement {
	gc, fc := rc.gc, rc.fc
	for _, scope := range r.scopeChain(fc, node) {
		// using 声明在声明所在作用域引入符号，优先于全局作用域（空 scope）。
		if scope == "" {
			if target := usingTarget(fc, name); target != "" && target != name {
				if elem := r.lookupScopedFunc(rc, node, target, call); elem != nil {
					return elem
				}
			}
		}
		// 本文件内同作用域函数优先，避免命中其它文件的同名函数。
		var localFuncs []*core.DefinitionEntry
		for _, e := range localEntriesInScope(fc, scope, name) {
			if isFunctionKind(e.Element.Kind) {
				localFuncs = append(localFuncs, e)
			}
		}
		if len(localFuncs) > 0 {
			if e := r.pickOverload(rc, localFuncs, call); e != nil {
				return e.Element
			}
		}
		// 局部作用域内不能跨文件按 QN 回退（不同文件的同名函数共享 QN）。
		if isLocalScopeQN(scope) {
			continue
		}
		qn := helper.BuildQN(scope, name)
		if entries, ok := gc.FindOverloadCandidates(qn); ok {
			if e := r.pickOverload(rc, entries, call); e != nil {
				return e.Element
			}
		}
	}
	// 文件内短名（static 函数）。按类型/实参个数挑选重载。
	if entries, ok := fc.FindByShortName(name); ok {
		var funcs []*core.DefinitionEntry
		for _, e := range entries {
			if isFunctionKind(e.Element.Kind) {
				funcs = append(funcs, e)
			}
		}
		if len(funcs) > 0 {
			if e := r.pickOverload(rc, funcs, call); e != nil {
				return e.Element
			}
		}
	}
	// 全局短名（跨文件）。按 QN 排序后按类型/实参个数挑选重载，
	// 避免结果依赖注册顺序、忽略实参类型。
	var funcs []*core.DefinitionEntry
	for _, def := range gc.FindByShortName(name) {
		if isFunctionKind(def.Element.Kind) {
			funcs = append(funcs, def)
		}
	}
	if len(funcs) > 0 {
		if e := r.pickOverload(rc, sortedByQN(funcs), call); e != nil {
			return e.Element
		}
	}
	return nil
}

// =============================================================================
// 重载类型匹配
// =============================================================================

// typeSig 是形参/实参的类型签名：base 为 QN 或基本类型，其余为声明修饰。
type typeSig struct {
	base     string
	ptr      int
	ref      bool
	cvConst  bool
	cvVol    bool
	array    bool
	unknown  bool
	variadic bool
}

// callInfo 汇总一次调用的实参信息（惰性计算类型签名）。
type callInfo struct {
	argc      int
	args      []coreast.Node
	node      coreast.Node // 调用/被调者节点（按调用点上下文解析形参类型）
	sigs      []typeSig
	sigsReady bool
}

// callInfoOf 从归一化表达式构造 callInfo。
func callInfoOf(e *expr) *callInfo {
	if e == nil {
		return nil
	}
	return &callInfo{argc: e.argc, args: e.args, node: e.node}
}

// callInfoFromNode 从调用节点（或其后代）构造 callInfo。
func (r *SymbolResolver) callInfoFromNode(node coreast.Node) *callInfo {
	if node == nil {
		return nil
	}
	call := findAncestorOrSelf(node, "call_expression")
	if call == nil {
		return nil
	}
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return &callInfo{node: call}
	}
	return &callInfo{argc: args.NamedChildCount(), args: namedChildren(args), node: call}
}

// parseTypeSig 解析类型文本为签名。baseQN 为已解析的 base QN（可空）。
func parseTypeSig(raw, baseQN string) typeSig {
	raw = helper.NormalizeTypeText(raw)
	if raw == "" {
		return typeSig{unknown: true}
	}
	if raw == "..." {
		return typeSig{variadic: true}
	}
	sig := typeSig{
		ptr:     strings.Count(raw, "*"),
		ref:     strings.Contains(raw, "&"),
		cvConst: strings.Contains(raw, "const"),
		cvVol:   strings.Contains(raw, "volatile"),
		array:   strings.Contains(raw, "["),
	}
	sig.base = strings.TrimSpace(baseQN)
	if sig.base == "" {
		sig.base = helper.BaseTypeName(raw)
	}
	if sig.base == "" || sig.base == "?" {
		return typeSig{unknown: true}
	}
	return sig
}

// paramSigs 从函数元素的参数元数据提取形参签名。
// 未限定的 base（如 `string`）按调用点上下文再解析一次：声明所在头文件的
// 传递 include 中可能有 `using std::string;`，而该 using 不在本文件上下文里。
func (r *SymbolResolver) paramSigs(rc *resolveCtx, node coreast.Node, e *model.CodeElement) []typeSig {
	if e == nil || e.Extra == nil {
		return nil
	}
	raw, _ := e.Extra.Mores[constants.FunctionParameters].([]string)
	qn, _ := e.Extra.Mores[constants.FunctionParametersWithQN].([]string)
	candTP, _ := e.Extra.Mores[constants.TemplateParams].(string)
	candParams := helper.TemplateParamNames(candTP)
	out := make([]typeSig, len(raw))
	for i, p := range raw {
		typePart, _ := helper.SplitParam(p)
		baseQN := ""
		if i < len(qn) {
			if qp, _ := helper.SplitParam(qn[i]); qp != "" {
				baseQN = qp
			}
		}
		// 候选自身的模板类型参数（Blob<Dtype> 的 Dtype）不能按调用点上下文再解析，
		// 否则会被调用方同名的局部 typedef 污染。
		lookupName := strings.TrimPrefix(baseQN, helper.QNSep)
		if candParams[helper.BaseTypeName(lookupName)] {
			out[i] = parseTypeSig(typePart, baseQN)
			continue
		}
		// 去掉前导 `::` 后再判断是否为单段名：binder 在声明文件上下文无法解析
		// 的 `string` 会被锚成全局 `::string`，但调用点上下文可能通过 using 可见。
		if lookupName != "" && !strings.Contains(lookupName, helper.QNSep) {
			if t := r.lookupTypeAt(rc, node, helper.BaseTypeName(lookupName)); t != nil && t.QualifiedName != "" {
				baseQN = t.QualifiedName
			}
		}
		out[i] = parseTypeSig(typePart, baseQN)
	}
	return out
}

// fullDeclTypeText 返回变量/字段的完整声明类型（含 cv/指针/引用/数组）。
func fullDeclTypeText(v *model.CodeElement) string {
	if v == nil || v.Extra == nil {
		return ""
	}
	for _, k := range []string{constants.VariableDeclType, constants.FieldDeclType} {
		if t, ok := v.Extra.Mores[k].(string); ok && t != "" {
			return t
		}
	}
	return declaredTypeWithArgs(v)
}

// baseQNText 返回变量/字段的 base 类型 QN。
func baseQNText(v *model.CodeElement) string {
	if v == nil || v.Extra == nil {
		return ""
	}
	for _, k := range []string{constants.VariableTypeWithQN, constants.FieldTypeWithQN} {
		if t, ok := v.Extra.Mores[k].(string); ok && t != "" {
			return t
		}
	}
	return ""
}

// literalTypeSig 推断字面量的类型；非字面量返回 false。
func literalTypeSig(node coreast.Node, src []byte) (typeSig, bool) {
	switch node.Kind() {
	case "string_literal", "concatenated_string", "raw_string_literal":
		return typeSig{base: "char", ptr: 1, cvConst: true, array: true}, true
	case "char_literal":
		return typeSig{base: "char"}, true
	case "number_literal":
		text := strings.ToLower(strings.TrimSpace(node.Utf8Text(src)))
		base := "int"
		if !strings.HasPrefix(text, "0x") && (strings.Contains(text, ".") || strings.Contains(text, "e") || strings.HasSuffix(text, "f")) {
			base = "double"
		}
		return typeSig{base: base}, true
	case "true", "false":
		return typeSig{base: "bool"}, true
	case "nullptr":
		return typeSig{base: "nullptr_t", ptr: 1}, true
	}
	return typeSig{}, false
}

// typeSigOfArg 推断实参节点的静态类型。
func (r *SymbolResolver) typeSigOfArg(rc *resolveCtx, node coreast.Node, src []byte) typeSig {
	if node == nil {
		return typeSig{unknown: true}
	}
	key := rc.key("arg", node, "")
	if !rc.enter(key) {
		return typeSig{unknown: true}
	}
	defer rc.leave(key)
	// most vexing parse 的实参列表被解析为参数声明：取 type 字段继续推导。
	if node.Kind() == "parameter_declaration" {
		if t := node.ChildByFieldName("type"); t != nil {
			return r.typeSigOfArg(rc, t, src)
		}
		return typeSig{unknown: true}
	}
	if sig, ok := literalTypeSig(node, src); ok {
		return sig
	}
	// 取地址/解引用：normalize 会剥掉 `&`/`*` 以便解析底层变量，但类型推断
	// 必须保留指针层级，否则 `f(&local)` 的实参被当成值类型，与 `T*` 形参
	// 不兼容而退化到按个数兜底、选错重载。
	if node.Kind() == "pointer_expression" {
		op := ""
		if o := node.ChildByFieldName("operator"); o != nil {
			op = strings.TrimSpace(o.Utf8Text(src))
		}
		arg := node.ChildByFieldName("argument")
		sig := r.typeSigOfArg(rc, arg, src)
		if sig.unknown {
			return sig
		}
		switch op {
		case "&":
			sig.ptr++
			sig.ref = false
		case "*":
			if sig.ptr > 0 {
				sig.ptr--
			} else if sig.array {
				sig.array = false
			} else {
				return typeSig{unknown: true}
			}
		}
		return sig
	}
	e := r.normalize(node, src)
	if e == nil {
		return typeSig{unknown: true}
	}
	return r.typeSigOfExpr(rc, e, src)
}

// typeSigOfExpr 推断归一化表达式的静态类型。
func (r *SymbolResolver) typeSigOfExpr(rc *resolveCtx, e *expr, src []byte) typeSig {
	if e == nil {
		return typeSig{unknown: true}
	}
	key := rc.key("sig", e.node, e.name)
	if !rc.enter(key) {
		return typeSig{unknown: true}
	}
	defer rc.leave(key)
	switch e.form {
	case formIdent, formMember:
		v := r.resolveValue(rc, e)
		if v == nil {
			return typeSig{unknown: true}
		}
		if v.Kind == model.EnumConstant {
			base := helper.PkgOf(v.QualifiedName)
			if base == "" {
				return typeSig{unknown: true}
			}
			return typeSig{base: base}
		}
		return parseTypeSig(fullDeclTypeText(v), baseQNText(v))
	case formCall:
		fn := r.resolveFunc(rc, e)
		if fn == nil {
			return typeSig{unknown: true}
		}
		// 外部方法无源码元数据，查内置返回类型表恢复实参类型推断
		// （如 `f(s.c_str())` 按 `const char*` 选择重载，而非退化为个数兜底）。
		if fn.IsFormExternal {
			if text, ok := builtinExternalReturnTypes[fn.QualifiedName]; ok {
				return parseTypeSig(text, "")
			}
			return typeSig{unknown: true}
		}
		if fn.Extra == nil {
			return typeSig{unknown: true}
		}
		full, _ := fn.Extra.Mores[constants.FunctionReturnDeclType].(string)
		base, _ := fn.Extra.Mores[constants.FunctionReturnTypeWithQN].(string)
		return parseTypeSig(full, base)
	case formNew:
		if e.typeText == "" {
			return typeSig{unknown: true}
		}
		sig := parseTypeSig(e.typeText, "")
		sig.ptr++
		return sig
	case formCast:
		return parseTypeSig(e.typeText, "")
	case formSubscript:
		return r.containerElementSig(rc, e.recv, src)
	case formText:
		return parseTypeSig(e.text, "")
	}
	return typeSig{unknown: true}
}

// containerElementSig 返回下标表达式的元素类型签名（保留指针/引用修饰）。
func (r *SymbolResolver) containerElementSig(rc *resolveCtx, recv *expr, src []byte) typeSig {
	raw := r.rawTypeTextOf(rc, recv)
	if raw == "" {
		return typeSig{unknown: true}
	}
	args := helper.TemplateArgs(raw)
	if len(args) == 0 {
		sig := parseTypeSig(raw, "")
		if sig.ptr > 0 {
			sig.ptr--
			return sig
		}
		if sig.array {
			sig.array = false
			return sig
		}
		return typeSig{unknown: true}
	}
	idx := 0
	switch helper.BaseTypeName(raw) {
	case "std::map", "map", "std::unordered_map", "unordered_map",
		"std::multimap", "multimap", "std::unordered_multimap", "unordered_multimap":
		idx = 1
	}
	if idx >= len(args) {
		return typeSig{unknown: true}
	}
	return parseTypeSig(args[idx], "")
}

// scoreParam 比较单个形参与实参签名。unknown 记 neutral（不淘汰）。
func scoreParam(param, arg typeSig) (int, bool) {
	if param.variadic {
		return 1, true
	}
	if param.unknown || arg.unknown {
		return 0, true
	}
	if arg.base == "nullptr_t" {
		if param.ptr > 0 || param.base == "nullptr_t" {
			return 2, true
		}
		return 0, false
	}
	if param.base != arg.base {
		return 0, false
	}
	if param.ptr == arg.ptr && param.ref == arg.ref && param.cvConst == arg.cvConst {
		return 4, true
	}
	if param.ptr == arg.ptr && param.ref && !arg.ref && param.cvConst {
		return 3, true // T -> const T&
	}
	if param.ptr == arg.ptr && param.cvConst && !arg.cvConst {
		return 3, true // T* -> const T*
	}
	if param.ptr == arg.ptr && param.ref && arg.ref {
		return 3, true // T& -> const T&
	}
	if arg.array && param.ptr == 1 {
		return 3, true // T[N] -> T*
	}
	if param.ptr == arg.ptr {
		return 2, true // 仅 cv 差异
	}
	return 0, false
}

// scoreCandidate 计算候选重载的类型匹配总分；任一位置明确不兼容则淘汰。
func scoreCandidate(params []typeSig, sigs []typeSig, argc int) (int, bool) {
	if len(params) == 0 && argc == 0 {
		return 1, true
	}
	variadic := len(params) > 0 && params[len(params)-1].variadic
	// 允许实参少于形参：尾部形参可能带默认值（元数据不保留 `= default`）。
	// 合法代码中少传的尾部形参必有默认值；多传则明确不兼容。
	if !variadic && len(params) < argc {
		return 0, false
	}
	if variadic && argc < len(params)-1 {
		return 0, false
	}
	total := 0
	for i := 0; i < argc; i++ {
		if i >= len(params) {
			total++
			continue
		}
		s, ok := scoreParam(params[i], sigs[i])
		if !ok {
			return 0, false
		}
		total += s
	}
	return total, true
}

// callArgSigs 惰性计算并缓存实参类型签名。
func (r *SymbolResolver) callArgSigs(rc *resolveCtx, call *callInfo) []typeSig {
	if call.sigsReady {
		return call.sigs
	}
	src := rc.src
	call.sigs = make([]typeSig, len(call.args))
	for i, n := range call.args {
		call.sigs[i] = r.typeSigOfArg(rc, n, src)
	}
	call.sigsReady = true
	return call.sigs
}

// pickOverload 挑选重载：类型匹配优先，类型信息不足/并列时按实参个数兜底。
func (r *SymbolResolver) pickOverload(rc *resolveCtx, entries []*core.DefinitionEntry, call *callInfo) *core.DefinitionEntry {
	argc := 0
	if call != nil {
		argc = call.argc
	}
	if call != nil && len(call.args) > 0 {
		sigs := r.callArgSigs(rc, call)
		known := false
		for _, s := range sigs {
			if !s.unknown {
				known = true
				break
			}
		}
		if known {
			var best []*core.DefinitionEntry
			bestScore := -1
			for _, e := range sortedByQN(entries) {
				score, ok := scoreCandidate(r.paramSigs(rc, call.node, e.Element), sigs, argc)
				if !ok {
					continue
				}
				switch {
				case score > bestScore:
					best, bestScore = []*core.DefinitionEntry{e}, score
				case score == bestScore:
					best = append(best, e)
				}
			}
			if len(best) > 0 && bestScore > 0 {
				if len(best) == 1 {
					return best[0]
				}
				// 同一函数的声明与定义（QN 相同）并列时不算歧义，按定义优先。
				sameQN := true
				for _, e := range best[1:] {
					if e.Element.QualifiedName != best[0].Element.QualifiedName {
						sameQN = false
						break
					}
				}
				if sameQN {
					return pickOverloadByCount(best, argc)
				}
			}
		}
	}
	return pickOverloadByCount(entries, argc)
}

// pickOverloadByCount 按实参个数挑选重载（定义优先）。
func pickOverloadByCount(entries []*core.DefinitionEntry, argCount int) *core.DefinitionEntry {
	if len(entries) == 0 {
		return nil
	}
	var fallback *core.DefinitionEntry
	for _, e := range entries {
		params, _ := e.Element.Extra.Mores[constants.FunctionParameters].([]string)
		if len(params) == argCount {
			if !isDeclKind(e.Element.Kind) {
				return e
			}
			if fallback == nil {
				fallback = e
			}
		}
	}
	if fallback != nil {
		return fallback
	}
	// 无参数信息（或数量不匹配）：定义优先，否则首个。
	for _, e := range entries {
		if !isDeclKind(e.Element.Kind) {
			return e
		}
	}
	return entries[0]
}

// argCount 返回调用节点的实参个数。
func (r *SymbolResolver) argCount(node coreast.Node) int {
	call := findAncestorOrSelf(node, "call_expression", "new_expression")
	if call == nil {
		return 0
	}
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return 0
	}
	return args.NamedChildCount()
}

// namedChildren 返回节点的全部具名子节点。
func namedChildren(node coreast.Node) []coreast.Node {
	if node == nil {
		return nil
	}
	out := make([]coreast.Node, 0, node.NamedChildCount())
	for i := 0; i < node.NamedChildCount(); i++ {
		if ch := node.NamedChild(i); ch != nil {
			out = append(out, ch)
		}
	}
	return out
}

// =============================================================================
// 节点工具
// =============================================================================

// isCastKeyword 判断是否为 C++ 显式转换关键字。
func isCastKeyword(name string) bool {
	switch name {
	case "static_cast", "dynamic_cast", "const_cast", "reinterpret_cast":
		return true
	}
	return false
}

// castTemplateArg 取 template_function 的模板实参类型文本。
func castTemplateArg(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	if node.Kind() == "template_function" {
		if args := node.ChildByFieldName("arguments"); args != nil {
			for i := 0; i < args.NamedChildCount(); i++ {
				if name := typeNodeName(args.NamedChild(i), src); name != "" {
					return name
				}
			}
		}
	}
	return ""
}

// typeNodeName 提取类型节点的名称文本（template_type 取模板名）。
func typeNodeName(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	switch node.Kind() {
	case "type_descriptor":
		if t := node.ChildByFieldName("type"); t != nil {
			return typeNodeName(t, src)
		}
	case "template_type":
		if n := node.ChildByFieldName("name"); n != nil {
			return helper.GetNodeContent(n, src)
		}
	case "qualified_identifier", "type_identifier", "primitive_type", "sized_type_specifier":
		return helper.GetNodeContent(node, src)
	}
	return helper.GetNodeContent(node, src)
}

// findAncestorOrSelf 向上查找指定 kind 的节点。
func findAncestorOrSelf(node coreast.Node, kinds ...string) coreast.Node {
	for curr := node; curr != nil; curr = curr.Parent() {
		for _, k := range kinds {
			if curr.Kind() == k {
				return curr
			}
		}
		if strings.HasSuffix(curr.Kind(), "_statement") {
			return nil
		}
	}
	return nil
}

// isTypeKind 判定元素能否作为「类型或成员宿主」。
// 含 Namespace：限定名接收者（sub::func 的 sub）需要按 namespace 查找成员。
// 纯类型目标（ResolveTypeAt）另行排除 Namespace，见该函数。
func isTypeKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Struct, model.Enum, model.Type, model.Namespace, model.Interface:
		return true
	}
	return false
}

func isFunctionKind(k model.ElementKind) bool {
	switch k {
	case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
		return true
	}
	return false
}

func isDeclKind(k model.ElementKind) bool {
	return k == model.FunctionDecl || k == model.MethodDecl
}

// isControlFlowKind 判定语句是否引入控制流声明作用域（与 Collector 保持一致）。
func isControlFlowKind(kind string) bool {
	switch kind {
	case "if_statement", "for_statement", "while_statement", "do_statement",
		"switch_statement", "try_statement", "catch_clause", "for_range_loop":
		return true
	}
	return false
}

// primaryBodyNode 返回语句的主执行体节点（if 取 consequence，其余取 body）。
func primaryBodyNode(node coreast.Node) coreast.Node {
	if node.Kind() == "if_statement" {
		if b := node.ChildByFieldName("consequence"); b != nil {
			return b
		}
	} else if b := node.ChildByFieldName("body"); b != nil {
		return b
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		if ch := node.NamedChild(i); ch != nil && ch.Kind() == "compound_statement" {
			return ch
		}
	}
	return nil
}

// nodeInStatementHead 判定 node 是否位于语句的「头部」（条件/初始化/更新/参数），
// 而非主执行体、else 体或 catch 体。只有头部节点才需要补该语句的声明作用域块。
func nodeInStatementHead(node, stmt coreast.Node) bool {
	body := primaryBodyNode(stmt)
	for n := node; n != nil && !n.Equal(stmt); n = n.Parent() {
		if body != nil && n.Equal(body) {
			return false
		}
		switch n.Kind() {
		case "else_clause", "catch_clause":
			return false
		}
	}
	return true
}

// blockQNByRange 按字节区间查找 body 对应的 ScopeBlock QN。
// 用区间而非节点身份，兼容主树/原始树/回补树的不同节点实例。
func blockQNByRange(fc core.FileContext, body coreast.Node) string {
	s, e := body.StartByte(), body.EndByte()
	if sc, ok := fc.(cppctx.ScopeSpanAware); ok {
		return sc.BlockQNAt(s, e)
	}
	for _, entry := range fc.Definitions() {
		if entry.Element.Kind != model.ScopeBlock || entry.Node == nil {
			continue
		}
		if entry.Node.StartByte() == s && entry.Node.EndByte() == e {
			return entry.Element.QualifiedName
		}
	}
	return ""
}
