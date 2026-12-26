package resolver

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// varGenericElem 从变量/字段的声明类型文本中提取泛型实参（C<X> 的 X）。
// 例：Supplier<SpringValidatorAdapter> -> SpringValidatorAdapter；List<Order> -> Order。
// 仅提取单个顶层泛型实参（嵌套泛型取最内层首个实参）；无泛型/类型为空返回空串。
// 用途（C-3 #95）：外部容器（如 java.util.function.Supplier）上的方法段（如 .get()）
// 解析为外部方法且无返回类型元数据时，用泛型实参 X 作为方法返回类型，使后续段
// （.getArgumentsForConstraint()）能在 X 上继续解析。仅依赖源码内类型文本，不建外部
// 类型签名映射表。
func (cr *ChainResolver) varGenericElem(elem *model.CodeElement) string {
	if elem == nil || elem.Extra == nil {
		return ""
	}
	typeText := cr.specializedType[elem]
	if typeText == "" {
		// 泛型实参只存在于原始类型文本：VariableTypeWithQN 已剥离泛型，
		// 优先读 VariableRawType/FieldRawType（与 memberTypeText 顺序一致）。
		typeText, _ = elem.Extra.Mores[constants.VariableRawType].(string)
	}
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.FieldRawType].(string)
	}
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	}
	if !strings.Contains(typeText, "<") {
		return ""
	}
	start, end := strings.Index(typeText, "<"), strings.LastIndex(typeText, ">")
	if start == -1 || end == -1 || start >= end {
		return ""
	}
	inner := typeText[start+1 : end]
	if strings.Contains(inner, "<") {
		inner = strings.Split(inner, ",")[0]
	}
	// 类型实参可能是数组（`Supplier<Box[]>`）：保留一维/多维后缀，
	// 否则 `.get()[0]` 会按元素类解析（或断链），数组元素的成员调用丢失。
	return helper.CleanPreserveArray(inner)
}

// singleTypeArg 判断变量/字段的声明类型是否为单类型参数容器（C<X>，无逗号分隔的多参数）。
// 例：Supplier<X>/List<X>/AtomicReference<X> -> true；Map<K,V>/ConverterFactory<S,T> -> false。
// 用途（C-3 #95 收窄）：多类型参数容器的 get 方法（如 ConverterFactory<S,T>.getConverter()）
// 返回类型不确定（非首个类型参数），不可用首实参做传播，否则后续段会错误解析到首实参上。
func (cr *ChainResolver) singleTypeArg(elem *model.CodeElement) bool {
	if elem == nil || elem.Extra == nil {
		return false
	}
	typeText := cr.specializedType[elem]
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.VariableRawType].(string)
	}
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.FieldRawType].(string)
	}
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	}
	if !strings.Contains(typeText, "<") {
		return false
	}
	start, end := strings.Index(typeText, "<"), strings.LastIndex(typeText, ">")
	if start == -1 || end == -1 || start >= end {
		return false
	}
	return !strings.Contains(typeText[start+1:end], ",")
}

// specializeResolvedMember 在成功解析成员（方法/字段）后，按接收者当前的具体类型实参
// 环境把成员类型文本中的类型参数替换为具体类型，记录到 specializedType（本次链解析内有效）。
//
// 覆盖：方法返回 T / T[] / Wrapper<T>；字段声明类型 T；接收者来源含变量、字段、
// 方法返回、new/cast、this；类型实参来源含直接声明、父类/接口（多级）实参。
func (cr *ChainResolver) specializeResolvedMember(receiver *model.CodeElement, node coreast.Node, member *model.CodeElement) {
	if member == nil || member.Extra == nil {
		return
	}
	raw := memberTypeText(member)
	if raw == "" {
		return
	}
	// 先清除旧值：同一元素可能被不同类型实参的接收者使用，本次无法具体化时必须回退声明类型。
	delete(cr.specializedType, member)
	env := cr.typeArgEnvForReceiver(receiver, node)
	if len(env) == 0 {
		return
	}
	ownerQN := member.EnclosingQN
	if ownerQN == "" && receiver != nil {
		ownerQN = receiver.QualifiedName
	}
	ownerEnv := env[ownerQN]
	if ownerEnv == nil {
		return
	}
	sp := specializeTypeText(raw, ownerEnv)
	if sp == "" {
		return
	}
	// 仅在「发生了类型参数替换」或「声明类型本身带泛型实参」时记录具体化文本：
	// - 前者是本次修复的目标；
	// - 后者把泛型实参带给后续链段（return_type_with_qn 会剥离泛型实参）。
	// 未替换且无泛型时保持为空，让下游继续使用带 QN 的 return_type_with_qn，
	// 避免用使用点无法解析的简单名替代已有 QN（如未 import 的返回类型）。
	if sp != raw || strings.Contains(raw, "<") {
		if qualified := cr.qualifySpecializedType(raw, sp, member, node); qualified != "" {
			cr.specializedType[member] = qualified
		}
	}
}

// qualifySpecializedType 把具体化后的类型文本转为 QN 文本（外层类型用 QN/已绑定 QN，
// 泛型实参逐项解析为 QN）。无法确定 QN 的实参（类型变量/通配符/未解析）会被丢弃，
// 保留外层类型 QN，避免用使用点不可见的简单名替代 return_type_with_qn。
func (cr *ChainResolver) qualifySpecializedType(raw, sp string, member *model.CodeElement, node coreast.Node) string {
	trim, suffix := splitArraySuffix(sp)
	outer := ""
	if sp != raw {
		if e := cr.resolveTypeStrictAt(node, trim); isSourceType(e) {
			outer = e.QualifiedName
		}
	}
	if outer == "" && member.Kind == model.Method && member.Extra != nil {
		if qn, _ := member.Extra.Mores[constants.MethodReturnTypeWithQN].(string); qn != "" && !strings.Contains(qn, "<") {
			outer = qn
		}
	}
	if outer == "" {
		rawTrim, _ := splitArraySuffix(raw)
		if e := cr.resolveTypeStrictAt(node, rawTrim); isSourceType(e) {
			outer = e.QualifiedName
		}
	}
	if outer == "" {
		return sp
	}
	args := topLevelTypeArgs(trim)
	if len(args) == 0 {
		return outer + suffix
	}
	qargs := make([]string, 0, len(args))
	for _, a := range args {
		// 泛型实参本身可能是数组（`Box<String[]>`）：数组维度属于实参类型身份，
		// 解析基类型后回拼，否则后续 `.get()` 的元素类型会丢掉一维。
		aBase, aSuffix := splitArraySuffix(a)
		ca := helper.Clean(aBase)
		if ca == "" || ca == "?" {
			return outer + suffix
		}
		// 实参允许是外部类型（如 String）；只要求能解析为类型元素。
		// 必须先解析再判类型变量：单大写字母也可能是真实类（如测试 Bean `A`），
		// 只有在符号表中确实解析不到时才当作类型变量丢弃（同 ResolveType 口径）。
		ae := cr.resolveTypeStrictAt(node, ca)
		if ae == nil || !isTypeKind(ae.Kind) {
			// 解析不到（真正的类型变量 T/E 已被 resolveTypeStrictAt 过滤）：
			// 丢弃泛型实参，仅保留外层类型，避免用不可见简单名污染 QN。
			return outer + suffix
		}
		qargs = append(qargs, ae.QualifiedName+aSuffix)
	}
	return outer + "<" + strings.Join(qargs, ",") + ">" + suffix
}

// splitArraySuffix 分离类型文本末尾的数组维度（`T[][]` -> `T`, `[][]`）。
func splitArraySuffix(s string) (string, string) {
	s = strings.TrimSpace(s)
	suffix := ""
	for strings.HasSuffix(s, "[]") {
		suffix += "[]"
		s = strings.TrimSpace(strings.TrimSuffix(s, "[]"))
	}
	return s, suffix
}

// memberTypeText 返回方法/字段/变量的声明类型文本（未具体化）。
func memberTypeText(elem *model.CodeElement) string {
	if elem == nil || elem.Extra == nil {
		return ""
	}
	if elem.Kind == model.Method {
		s, _ := elem.Extra.Mores[constants.MethodReturnType].(string)
		return s
	}
	if s, _ := elem.Extra.Mores[constants.VariableRawType].(string); s != "" {
		return s
	}
	if s, _ := elem.Extra.Mores[constants.FieldRawType].(string); s != "" {
		return s
	}
	s, _ := elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	return s
}

// receiverTypeText 返回当前接收者的类型文本（含泛型实参）。
func (cr *ChainResolver) receiverTypeText(receiver *model.CodeElement, node coreast.Node) string {
	if receiver == nil {
		return ""
	}
	if t := cr.specializedType[receiver]; t != "" {
		return t
	}
	switch receiver.Kind {
	case model.Variable, model.Field:
		raw := memberTypeText(receiver)
		if raw == "" {
			return ""
		}
		// 裸类型参数（如继承自泛型父类的 T value）：在当前位置按声明类的继承层级具体化。
		if receiver.EnclosingQN != "" && cr.resolveTypeStrictAt(node, helper.Clean(raw)) == nil {
			if cls := cr.currentClass(node); cls != nil {
				if env := cr.typeArgEnv(cls.QualifiedName, node); env != nil {
					if m := env[receiver.EnclosingQN]; len(m) > 0 {
						return specializeTypeText(raw, m)
					}
				}
			}
		}
		return raw
	case model.Method:
		// 未记录具体化结果时回退声明返回类型。
		return memberTypeText(receiver)
	default:
		// 类型接收者：new/cast 的原始类型文本，否则用元素自身 QN（沿其继承层级取实参）。
		if cr.headTypeText != "" {
			return cr.headTypeText
		}
		return receiver.QualifiedName
	}
}

// typeArgEnvForReceiver 建立接收者类型及其全部父类/接口的具体类型实参环境。
func (cr *ChainResolver) typeArgEnvForReceiver(receiver *model.CodeElement, node coreast.Node) map[string]map[string]string {
	return cr.typeArgEnv(cr.receiverTypeText(receiver, node), node)
}

// typeArgEnv 从声明类型 text 出发，沿父类/接口继承链构建环境：
// key 为类型 QN，value 为该类型参数名 -> 具体类型文本。
// 父类型文本中的类型参数会用当前类型的环境递归具体化（支持多级继承）。
func (cr *ChainResolver) typeArgEnv(text string, node coreast.Node) map[string]map[string]string {
	env := make(map[string]map[string]string)
	if text == "" {
		return env
	}
	start := cr.resolveTypeStrictAt(node, text)
	if start == nil {
		return env
	}
	type item struct {
		elem    *model.CodeElement
		mapping map[string]string
	}
	queue := []item{{start, bindTypeParams(start, topLevelTypeArgs(text))}}
	visited := make(map[string]bool)
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		qn := it.elem.QualifiedName
		if qn == "" || visited[qn] {
			continue
		}
		visited[qn] = true
		env[qn] = it.mapping
		for _, sup := range supertypeTexts(it.elem) {
			sp := specializeTypeText(sup, it.mapping)
			clean := helper.Clean(sp)
			if clean == "" {
				continue
			}
			parent := cr.resolveTypeStrictAt(node, clean)
			if parent == nil || !isTypeKind(parent.Kind) {
				continue
			}
			queue = append(queue, item{parent, bindTypeParams(parent, topLevelTypeArgs(sp))})
		}
	}
	return env
}

// bindTypeParams 把类型实参按位置绑定到类型声明的类型参数名。
func bindTypeParams(elem *model.CodeElement, args []string) map[string]string {
	m := make(map[string]string)
	names := typeParameterNames(elem)
	for i := 0; i < len(names) && i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		if a == "" || a == "?" {
			continue
		}
		m[names[i]] = a
	}
	return m
}

// supertypeTexts 返回类型的父类/接口声明文本（含泛型实参）。
// 三个继承键统一由 helper.InheritanceSupertypes 读取，避免按 Kind 二选一
// 丢失 enum implements / interface extends。
func supertypeTexts(elem *model.CodeElement) []string {
	return helper.InheritanceSupertypes(elem)
}

// topLevelTypeArgs 返回类型文本的顶层泛型实参（保留原始类型文本，不解析）。
func topLevelTypeArgs(text string) []string {
	start := strings.Index(text, "<")
	if start < 0 {
		return nil
	}
	depth := 0
	end := -1
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end <= start {
		return nil
	}
	return splitTopLevelTypeText(text[start+1 : end])
}

// specializeTypeText 将类型文本中的类型参数名替换为具体类型文本（递归至稳定）。
// 例：env{T:Dest} 下 `Wrapper<T>` -> `Wrapper<Dest>`、`T[]` -> `Dest[]`。
func specializeTypeText(text string, env map[string]string) string {
	if text == "" || len(env) == 0 {
		return text
	}
	cur := text
	for pass := 0; pass < 8; pass++ {
		next := substituteTypeTokens(cur, env)
		if next == cur {
			break
		}
		cur = next
	}
	return cur
}

func substituteTypeTokens(text string, env map[string]string) string {
	var b strings.Builder
	i := 0
	for i < len(text) {
		c := text[i]
		if isTypeIdentStart(c) {
			j := i + 1
			for j < len(text) && isTypeIdentPart(text[j]) {
				j++
			}
			tok := text[i:j]
			if v, ok := env[tok]; ok {
				b.WriteString(v)
			} else {
				b.WriteString(tok)
			}
			i = j
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func isTypeIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isTypeIdentPart(c byte) bool {
	return isTypeIdentStart(c) || (c >= '0' && c <= '9')
}

// typeParameterNames 解析类型元素声明的类型参数名（`<S, D>` -> [S, D]）。
func typeParameterNames(container *model.CodeElement) []string {
	if container == nil || container.Extra == nil {
		return nil
	}
	decl, _ := container.Extra.Mores[constants.ClassTypeParameters].(string)
	decl = strings.TrimSpace(decl)
	if !strings.HasPrefix(decl, "<") {
		return nil
	}
	decl = strings.TrimSuffix(strings.TrimPrefix(decl, "<"), ">")
	var names []string
	for _, part := range splitTopLevelTypeText(decl) {
		fields := strings.Fields(part)
		if len(fields) > 0 {
			names = append(names, fields[0])
		}
	}
	return names
}

// splitTopLevelTypeText 按顶层逗号切分泛型文本，忽略嵌套 <> 内的逗号。
func splitTopLevelTypeText(s string) []string {
	var out []string
	depth := 0
	cur := strings.Builder{}
	for _, r := range s {
		switch r {
		case '<':
			depth++
			cur.WriteRune(r)
		case '>':
			depth--
			cur.WriteRune(r)
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(cur.String()))
				cur.Reset()
			} else {
				cur.WriteRune(r)
			}
		default:
			cur.WriteRune(r)
		}
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

// classLiteralContainer 返回 java.lang.Class 外部元素，作为 Xxx.class 带段链的接收者容器。
// 成员方法（getCanonicalName/getName/getSimpleName 等）均为 JDK 方法，解析为外部符号。

func (cr *ChainResolver) propagateGenericElement(method *model.CodeElement) {
	if method.Extra == nil {
		return
	}
	rt := cr.specializedType[method]
	if rt == "" {
		rt, _ = method.Extra.Mores[constants.MethodReturnType].(string)
	}
	if !strings.Contains(rt, "<") {
		return
	}
	start, end := strings.Index(rt, "<"), strings.LastIndex(rt, ">")
	if start == -1 || end == -1 || start >= end {
		return
	}
	inner := rt[start+1 : end]
	if strings.Contains(inner, "<") {
		// 嵌套泛型取最内层？这里取首个顶层实参即可。
		inner = strings.Split(inner, ",")[0]
	}
	inner = helper.CleanPreserveArray(inner)
	if inner == "" {
		return
	}
	// 仅当该元素类型在符号库中命中才传播（避免传播未知类型）。
	// 用 PreciseResolve 支持短名（同文件/同包/嵌套类）解析，而非仅限精确 QN。
	// 数组实参（`Box[]`）按组件类型判断是否可解析，但传播保留完整数组后缀。
	innerBase, _ := helper.SplitArraySuffix(inner)
	if len(helper.PreciseResolve(cr.gc, cr.fc, innerBase)) > 0 || helper.IsBoxedPrimitive(innerBase) {
		cr.genericElem[method.QualifiedName] = inner
	}
}
