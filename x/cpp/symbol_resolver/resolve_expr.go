package symbol_resolver

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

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
			if receiverIsScope(e) {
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
		// 但接收者是**源码类型**（Class/Struct/Type/Enum）且其类型链（含基类）上无外部
		// 类型时，该成员在源码类型上根本不存在（别名/依赖类型误指），合成
		// `源码类型::成员` 只会得到幻影外部函数，故不产关系。
		if e.recv != nil {
			// 接收者类型解析与 resolveFunc/resolveValue 保持同一规则：
			// 限定调用（A::f）看 scope，成员访问（obj.f / p->f）看值表达式。
			// 早期在此把「标识符接收者」也当 scope，导致 this->m / (*this).m
			// 这类值接收者被当成类型限定符，类型解析失败后臆造 `this::m`。
			scoped := receiverIsScope(e)
			var rt *model.CodeElement
			if scoped {
				rt = r.scopeReceiverType(rc, e.recv)
			} else {
				rt = r.memberReceiverType(rc, e)
			}
			// 命名空间接收者除外：`using std::set;` 中 std 可能是源码命名空间，
			// 而 set 是外部声明的符号，仍应按外部函数保留。
			if rt != nil && rt.Kind != model.Namespace && isTypeKind(rt.Kind) &&
				!rt.IsFormExternal && !r.typeChainHasExternal(gc, fc, rt) {
				return nil
			}
			// this / *this 是宿主对象而非类型/命名空间；成员真实宿主未知时不能
			// 把关键字 this 拼成外部限定名 `this::m`。
			if isThisReceiver(e.recv) {
				return nil
			}
			// 接收者是模板形参或其依赖别名（A::f / B::f / value_type::f）：
			// 实际宿主类型未知，不能把形参/别名拼成外部符号 `B::f`。
			if r.dependentAliasAt(fc, e.recv.node, e.recv.name) {
				return nil
			}
		}
		qn := e.name
		// 优先用归一化后的接收者（已剥离模板实参/typename）；表达式型接收者
		// （成员访问/调用/文本）仍退回原文并由 normalizeQualifiedReceiver 拒绝。
		recvText := receiverQNText(e.recv)
		if recvText == "" {
			recvText = exprText(e.recv, src)
		}
		if recv := normalizeQualifiedReceiver(recvText); recv != "" {
			qn = helper.BuildQN(recv, e.name)
		} else if e.recv != nil && !receiverIsScope(e) {
			// 成员访问的接收者是无法归一化的表达式（arr[0] / a.b.c / foo()）：
			// 真实宿主未知，外部自由函数语义不成立，不产裸名幻影 `m`。
			return nil
		}
		// 归一化失败的表达式节点会把整段源码写进 e.name；此类文本不是合法
		// 函数名，产外部符号会得到带换行/运算符的畸形 QN，应直接跳过。
		if !helper.IsValidQualifiedTypeName(e.name) && !strings.HasPrefix(e.name, "operator") {
			return nil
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
			// 模板类型参数（`throw Exception(...)` 中的 Exception）无源码类型目标，
			// 不产依赖，也不能退化为同名命名空间。
			if r.templateParamAtElem(fc, e.node, helper.BaseTypeName(e.name)) {
				return nil
			}
			// 命名空间不是类型，跳过以免 THROW 目标变成 NAMESPACE。
			if t := r.lookupTypeAt(rc, e.node, e.name); t != nil && t.Kind != model.Namespace {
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
			// typeOf 也会返回 Namespace（接收者/宿主语义）；但类型位置的目标必须
			// 是类型。`new Foo` 存在同名命名空间时，不能把 CREATE 目标标成 NAMESPACE。
			if t := r.typeOf(rc, e); t != nil && t.Kind != model.Namespace {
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
		if receiverIsScope(e) {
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
			// 外部接收者类型：产外部方法。但接收者若是**源码类型**且在类型链（含基类）
			// 上找不到该成员，说明它并非调用的真实宿主（多为别名/条件类型展开或依赖
			// 类型），此时合成 `源码类型::成员` 只会得到幻影外部方法（如把
			// `using A = Conditional<...>` 展开成 `detail::If::make`）。仅当接收者或
			// 其某基类确为外部类型（成员可能继承自外部基类）时才产外部方法。
			if recvType.IsFormExternal || r.typeChainHasExternal(gc, fc, recvType) {
				return helper.NewExternalElement(model.Method, e.name, helper.BuildQN(recvType.QualifiedName, e.name))
			}
			return nil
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
		if receiverIsScope(e) {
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
