package symbol_resolver

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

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
		// 转换为模板形参（static_cast<Dtype>(p) / (Dtype*)p）后的成员链：
		// 目标类型未知，不能跨文件绑到同名真实类型。
		if r.lexicalTemplateParam(fc, e.node, e.typeText) {
			return nil
		}
		return r.expandAliasType(gc, fc, r.lookupTypeAt(rc, e.node, helper.BaseTypeName(e.typeText)))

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
			text := helper.BaseTypeName(helper.GetNodeContent(e.node, *fc.SourceBytes()))
			// 依赖限定名（A::type / Dtype::value_type）首段是模板形参：类型未知。
			if r.lexicalTemplateParam(fc, e.node, text) {
				return nil
			}
			if t := r.lookupTypeAt(rc, e.node, text); t != nil {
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
	if r.lexicalTemplateParam(fc, e.node, recv) {
		return nil
	}
	if t := r.lookupTypeAt(rc, e.node, helper.BaseTypeName(recv)); t != nil {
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
			// 返回类型是所属模板的形参（`Dtype get();`）：实际类型未知，
			// 不能跨文件绑到同名真实类型，链式成员调用应视为接收者未知。
			if templateParamInMores(fn, t) {
				continue
			}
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
	// 容器元素类型是模板形参（vector<Dtype>）：元素类型未知，不能臆造外部类型。
	if r.lexicalTemplateParam(fc, container.node, base) {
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
	// 声明类型是所属模板的形参（`Dtype d;` / `Dtype* p` / `Dtype& x`）：
	// 实际类型未知，不能跨文件绑到同名真实类型（declaredTypeOf 无原始节点，
	// 依赖元素上的 cpp.template.params 判定）。
	if templateParamInMores(v, raw) {
		return nil
	}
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
		// 包装类型的内层是依赖类型（shared_ptr<Dtype>）：内层未知，返回 nil
		// 表示接收者类型未知，不能臆造外部类型 Dtype。
		if templateParamInMores(v, inner) {
			return nil
		}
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
		// 若接收者本身是包装类型但内层无法解析（模板形参/依赖类型），
		// 则成员的真实宿主未知，返回 nil，不能退回包装类型（否则
		// shared_ptr<Dtype>->m() 会误产 std::shared_ptr::m 幻影）。
		if unwrapPointerWrapper(r.wrapperRawText(rc, e.recv)) != "" {
			return r.arrowUnwrapTypeOf(rc, e.recv)
		}
		return t
	}
	if w := r.wrapperTypeOf(rc, e.recv); w != nil {
		return w
	}
	return t
}

// wrapperRawText 返回接收者可能的包装类型原文（含模板实参）。
// 下标接收者（vec[i]）的静态类型是容器元素类型，故退回容器元素原文。
func (r *SymbolResolver) wrapperRawText(rc *resolveCtx, e *expr) string {
	if e == nil {
		return ""
	}
	raw := r.rawTypeTextOf(rc, e)
	if raw == "" && e.form == formSubscript {
		raw = r.containerElementText(rc, e.recv)
	}
	return raw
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
	fc := rc.fc
	inner := unwrapPointerWrapper(r.wrapperRawText(rc, e))
	if inner == "" {
		return nil
	}
	base := helper.BaseTypeName(inner)
	if base == "" || r.IsPrimitive(base) || helper.IsTypeVariable(base) {
		return nil
	}
	// 包装类型内层是模板形参（shared_ptr<Dtype>）：内层未知，不能臆造外部类型。
	if r.lexicalTemplateParam(fc, e.node, base) {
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
