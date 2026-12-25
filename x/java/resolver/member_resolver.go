package resolver

import (
	"slices"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// MemberResolver 提供方法/字段成员解析：候选收集（含继承回溯）-> 重载打分。
type MemberResolver struct {
	gc core.GlobalContext
	fc core.FileContext
}

// NewMemberResolver 创建成员解析器。
func NewMemberResolver(gc core.GlobalContext, fc core.FileContext) *MemberResolver {
	return &MemberResolver{gc: gc, fc: fc}
}

// ResolveMethod 解析容器上的方法成员。
// container 为当前符号（类/接口/枚举），symbol 为方法名，argCount/argTypes 用于重载消解。
func (mr *MemberResolver) ResolveMethod(container *model.CodeElement, symbol string, argCount int, inferredTypes []string, isStaticCall bool) *model.CodeElement {
	if container == nil {
		return nil
	}

	// 收集候选（当前容器 + 继承链回溯）。
	candidates := mr.collectMethodCandidates(container, symbol, isStaticCall)
	if len(candidates) == 0 {
		return nil
	}

	return mr.pickBestOverload(candidates, argCount, inferredTypes)
}

// collectMethodCandidates 收集容器内同名方法候选（沿继承链回溯去重）。
func (mr *MemberResolver) collectMethodCandidates(container *model.CodeElement, symbol string, isStaticCall bool) []*core.DefinitionEntry {
	var out []*core.DefinitionEntry
	seen := make(map[string]bool)
	// guard 以容器 QN 为身份断环：循环继承（A extends B、B extends A）或
	// 重复 QN 指向自身时，沿父类/接口的递归会无限展开。
	guard := NewVisitGuard(MaxInheritanceDepth)

	var visit func(elem *model.CodeElement)
	visit = func(elem *model.CodeElement) {
		if elem == nil || elem.Extra == nil {
			return
		}
		if !guard.Enter(elem.QualifiedName) {
			return
		}
		defer guard.Leave(elem.QualifiedName)

		// 在当前容器查找同名方法。
		prefix := mr.gc.BuildQualifiedName(elem.QualifiedName, symbol)
		if entries, ok := core.FindOverloadCandidatesScoped(mr.gc, mr.fc, prefix); ok {
			for _, e := range entries {
				if e.Element.Kind != model.Method {
					continue
				}
				if isStaticCall && !slices.Contains(e.Element.Extra.Modifiers, "static") && !mr.isImplicitEnumMethod(e.Element) {
					continue
				}
				if !seen[e.Element.QualifiedName] {
					seen[e.Element.QualifiedName] = true
					out = append(out, e)
				}
			}
		}

		// 递归全部直接父类型（父类 + class.implements + interface/枚举父接口）。
		// 三个键必须统一读取：enum implements、interface extends 分别落在不同键上，
		// 按 Kind 二选一会静默丢失其中一类父类型。
		for _, superName := range helper.InheritanceSupertypes(elem) {
			if parents := helper.ResolveInheritanceParent(mr.gc, mr.fc, elem, helper.Clean(superName)); len(parents) > 0 {
				visit(parents[0].Element)
			}
		}
	}

	visit(container)
	return out
}

// ResolveField 解析容器上的字段/枚举常量成员（含继承回溯、静态上下文校验）。
func (mr *MemberResolver) ResolveField(container *model.CodeElement, symbol string, isStatic bool) *model.CodeElement {
	if container == nil {
		return nil
	}

	// 直接命中。字段可能因同容器内存在同名类型而被 `applyUniqueQN` 追加 `$N`
	// （`容器QN.名$2`），精确 QN 会命中同名类型或落空，需按 Name 回查字段。
	targetQN := mr.gc.BuildQualifiedName(container.QualifiedName, symbol)
	// 同名值成员（可能带 `$N`）优先；没有时保留原命中（可能是嵌套类型，
	// 供 `Outer.Inner.staticMethod()` 这类以类型作为接收者的链继续解析）。
	entry, ok := core.FindByQualifiedNameScoped(mr.gc, mr.fc, targetQN)
	if valueEntry := helper.FindMemberByDisplayName(mr.gc, mr.fc, container.QualifiedName, symbol,
		model.Field, model.EnumConstant); valueEntry != nil {
		entry, ok = valueEntry, true
	}
	if ok {
		if mr.checkVisibility(container, entry) {
			isIllegalStatic := isStatic && entry.Element.Kind == model.Field && !slices.Contains(entry.Element.Extra.Modifiers, "static")
			if !isIllegalStatic {
				return entry.Element
			}
		}
	}

	// 继承回溯。
	return mr.resolveFromInheritance(container, symbol, isStatic)
}

// resolveFromInheritance 沿继承树查找字段。
func (mr *MemberResolver) resolveFromInheritance(elem *model.CodeElement, symbol string, isStatic bool) *model.CodeElement {
	return mr.resolveFromInheritanceGuarded(elem, symbol, isStatic, NewVisitGuard(MaxInheritanceDepth))
}

// resolveFromInheritanceGuarded 是字段继承回溯的实现；环重入或超深时停止。
func (mr *MemberResolver) resolveFromInheritanceGuarded(elem *model.CodeElement, symbol string, isStatic bool, guard *VisitGuard) *model.CodeElement {
	if elem == nil || elem.Extra == nil {
		return nil
	}
	if !guard.Enter(elem.QualifiedName) {
		return nil
	}
	defer guard.Leave(elem.QualifiedName)

	// 统一的父类型集合（父类 + 两个接口键）；Clean 负责剥离泛型实参与 type-use 注解。
	for _, rawSuper := range helper.InheritanceSupertypes(elem) {
		if parents := helper.ResolveInheritanceParent(mr.gc, mr.fc, elem, helper.Clean(rawSuper)); len(parents) > 0 {
			parent := parents[0].Element
			targetQN := mr.gc.BuildQualifiedName(parent.QualifiedName, symbol)
			entry, ok := core.FindByQualifiedNameScoped(mr.gc, mr.fc, targetQN)
			if valueEntry := helper.FindMemberByDisplayName(mr.gc, mr.fc, parent.QualifiedName, symbol,
				model.Field, model.EnumConstant); valueEntry != nil {
				entry, ok = valueEntry, true
			}
			if ok {
				if mr.checkVisibility(elem, entry) {
					if !isStatic || slices.Contains(entry.Element.Extra.Modifiers, "static") {
						return entry.Element
					}
				}
			}
			if found := mr.resolveFromInheritanceGuarded(parent, symbol, isStatic, guard); found != nil {
				return found
			}
		}
	}
	return nil
}

// isImplicitEnumMethod 判断是否为编译器为枚举生成的隐式方法（values/valueOf）。
// 此类方法由 DesugarEnumMethods 合成（IsFormSugar:true, MethodIsImplicit:true），
// 在符号表中不带 static 修饰符，但语义上等价静态调用，静态调用过滤须放行。
func (mr *MemberResolver) isImplicitEnumMethod(elem *model.CodeElement) bool {
	if elem == nil || elem.Extra == nil {
		return false
	}
	implicit, _ := elem.Extra.Mores[constants.MethodIsImplicit].(bool)
	return implicit
}

// pickBestOverload 重载打分：参数数量 -> 类型精确匹配 -> 子类/接口 -> 装箱。
func (mr *MemberResolver) pickBestOverload(entries []*core.DefinitionEntry, argCount int, inferredTypes []string) *model.CodeElement {
	var best *model.CodeElement
	maxScore := -1
	maxTypeMatches := -1

	for _, entry := range entries {
		elem := entry.Element
		currentScore := 0
		params, _ := elem.Extra.Mores[constants.MethodParametersWithQN].([]string)
		definedCount := len(params)

		// 变长参数：最后一个形参以 ... 结尾（MethodParametersWithQN 保留原始文本；
		// 不能对 Clean 后的值判断，Clean 会剥掉尾部 "..."）。
		isVarargs := definedCount > 0 && strings.HasSuffix(params[definedCount-1], "...")

		// 1. 参数数量匹配：
		//    - 数量相等：强匹配
		//    - 变长参数且实参数 >= 固定部分：可接受（须先于「恰好多 1」判断：
		//      `f(Param...)` 以 0 个实参调用时 definedCount==argCount+1，但它比
		//      「多声明一个参数」的普通重载更适用）
		//    - 恰好多 1：弱匹配（可能是缺省/近似）
		//    - 实参过多且非变长：不适用，跳过（避免单参重载抢走变长调用）。
		switch {
		// 变长参数先判：varargs 只有在固定元数候选都不可用时才适用（JLS 15.12.2
		// 第三阶段），因此无论实参数是否等于声明数都只给较弱分。若先判
		// definedCount==argCount，`k(int...)` 以 1 个 int 调用会拿到强匹配分，
		// 反压过同样适用且加宽更精确的 `k(long)`。
		case isVarargs && argCount >= definedCount-1:
			currentScore += 60
		case definedCount == argCount:
			currentScore += 100
		case definedCount == argCount+1:
			currentScore += 50
		default:
			continue
		}

		// 2. 类型精确匹配。typeMatches 作为同分时的决胜：同名重载中
		// 「形参个数恰好但类型全不匹配」不应优于「变长/近似的类型可赋值」候选。
		typeMatches := 0
		for i := 0; i < argCount && i < definedCount; i++ {
			if inferredTypes == nil || i >= len(inferredTypes) {
				break
			}
			definedType := helper.CleanPreserveArray(params[i])
			// 变长形参的适用性按 JLS 15.12.2 区分两种调用形态：
			//   - 实参数 == 形参数且实参是数组：按固定元数调用，形参等价于 `组件类型[]`
			//     （`CompositeAgent(Agent...)` 以 `Agent[]` 调用，精确匹配数组）；
			//   - 其余情况每个实际实参按元素类型匹配，不再把 `...` 当作类型文本比较。
			if isVarargs && i == definedCount-1 {
				component := strings.TrimSuffix(definedType, "...")
				fixedArray := component + "[]"
				// 实参数 == 形参数时存在两种可能：数组整体按固定元数传入
				// （`va(Agent...)` 以 Agent[] 调用）或数组作为单个元素传入
				// （`va(String[]...)` 以 String[] 调用）。只有实参可赋值给
				// 「组件类型[]」时才是数组整体传入，否则按元素类型匹配。
				if argCount == definedCount && i < len(inferredTypes) &&
					mr.isAssignable(fixedArray, inferredTypes[i]) {
					definedType = fixedArray
				} else {
					definedType = component
				}
			}
			inferred := inferredTypes[i]
			if inferred == "unknown" || inferred == "null" {
				currentScore += 10
				continue
			}
			// 维度一致优先：`Object[]` 与 `String[]` 基类型不同（协变）、`Object` 与
			// `Object[]` 都能接收数组，但维度匹配的形参才是更精确的重载。
			_, defDim := helper.SplitArraySuffix(definedType)
			_, infDim := helper.SplitArraySuffix(inferred)
			if defDim != "" && defDim == infDim {
				currentScore += 15
			}
			if definedType == inferred || strings.HasSuffix(definedType, "."+inferred) ||
				qualifiedVsSimpleMatch(definedType, inferred) {
				currentScore += 50
				typeMatches++
			} else if mr.isAssignable(definedType, inferred) {
				currentScore += 40
				typeMatches++
			} else if dist := wideningDistance(definedType, inferred); dist > 0 {
				// 基本类型加宽（JLS 5.1.2）属第一阶段，优先于装箱；同一阶段内
				// 加宽距离越近越精确（int→long 优于 int→double）。分值区间 (30,40)
				// 保证不越过引用可赋值/精确匹配，且始终高于装箱。
				currentScore += 36 - dist
				typeMatches++
			} else if mr.isBoxingMatch(definedType, inferred) {
				currentScore += 30
				typeMatches++
			}
		}

		// 同分时按 JLS §15.12.2.5「最具体方法」选择，而不是声明顺序先到先得：
		// `pick(Object)` 与 `pick(String)` 对 String 实参同分，必须选 String。
		if best == nil || currentScore > maxScore ||
			(currentScore == maxScore && typeMatches > maxTypeMatches) ||
			(currentScore == maxScore && typeMatches == maxTypeMatches && mr.moreSpecific(elem, best, argCount)) {
			maxScore = currentScore
			maxTypeMatches = typeMatches
			best = elem
		}
	}

	if best != nil {
		return best
	}
	return entries[0].Element
}

// moreSpecific 判断 a 是否比 b 更具体（JLS §15.12.2.5）：a 的每个形参类型都是
// b 对应形参类型的子类型（或相同），且至少一个严格更窄。只有两者形参数一致时
// 才能两两比较；变长/元数不同的情形保持既有打分结果。
func (mr *MemberResolver) moreSpecific(a, b *model.CodeElement, argCount int) bool {
	pa := methodParamTypes(a)
	pb := methodParamTypes(b)
	if len(pa) == 0 || len(pa) != len(pb) {
		return false
	}
	strict := false
	for i := range pa {
		if i >= argCount && !strings.HasSuffix(pa[i], "...") {
			break
		}
		x := strings.TrimSuffix(helper.CleanPreserveArray(pa[i]), "...")
		y := strings.TrimSuffix(helper.CleanPreserveArray(pb[i]), "...")
		if !mr.typeAtLeastAsSpecific(x, y) {
			return false
		}
		if !mr.typeAtLeastAsSpecific(y, x) {
			strict = true
		}
	}
	return strict
}

// methodParamTypes 取方法的形参类型列表（与 pickBestOverload 的打分同源）。
func methodParamTypes(elem *model.CodeElement) []string {
	if elem == nil || elem.Extra == nil {
		return nil
	}
	params, _ := elem.Extra.Mores[constants.MethodParametersWithQN].([]string)
	return params
}

// typeAtLeastAsSpecific 判断 x 是否等于 y 或是 y 的子类型。
func (mr *MemberResolver) typeAtLeastAsSpecific(x, y string) bool {
	if x == y || qualifiedVsSimpleMatch(x, y) {
		return true
	}
	return mr.isSubtype(x, y)
}

// isSubtype 判断 sub 是否为 sup 的子类型（含数组协变与基本类型加宽）。
func (mr *MemberResolver) isSubtype(sub, sup string) bool {
	subBase, subSuf := helper.SplitArraySuffix(helper.CleanPreserveArray(sub))
	supBase, supSuf := helper.SplitArraySuffix(helper.CleanPreserveArray(sup))

	if subSuf != "" || supSuf != "" {
		if supSuf == "" {
			return isJavaLangObject(supBase) && !helper.IsPrimitiveType(subBase)
		}
		if subSuf != supSuf {
			return false
		}
		return mr.isSubtype(subBase, supBase)
	}

	if subBase == supBase || qualifiedVsSimpleMatch(subBase, supBase) {
		return true
	}
	if helper.IsPrimitiveType(subBase) || helper.IsPrimitiveType(supBase) {
		return helper.IsPrimitiveType(subBase) && helper.IsPrimitiveType(supBase) &&
			wideningDistance(supBase, subBase) > 0
	}
	if isJavaLangObject(supBase) {
		return true
	}
	supDefs, ok := core.FindByQualifiedNameScoped(mr.gc, mr.fc, supBase)
	if !ok {
		return false
	}
	return helper.IsSubClassOf(mr.gc, mr.fc, subBase, supDefs.Element.QualifiedName)
}

// qualifiedVsSimpleMatch 判断两个类型文本是否为「一个全限定、一个简单名」的同一类型。
// 方法形参 QN 可能保留 `Class`（外部类型未解析），而实参推断得到
// `java.lang.Class`（标准库知识表），二者应视为精确匹配；仅当一侧带包名、
// 另一侧不带包名时比较简单名，避免不同包的同名类型被误判相同。
func qualifiedVsSimpleMatch(a, b string) bool {
	ab, aSuffix := helper.SplitArraySuffix(a)
	bb, bSuffix := helper.SplitArraySuffix(b)
	// 数组维度参与类型身份：`Box` 与 `Box[]` 不是同一类型。
	if aSuffix != bSuffix || ab == bb {
		return false
	}
	aQualified := strings.Contains(ab, ".")
	bQualified := strings.Contains(bb, ".")
	if aQualified == bQualified {
		return false
	}
	if aQualified {
		return ab[strings.LastIndex(ab, ".")+1:] == bb
	}
	return bb[strings.LastIndex(bb, ".")+1:] == ab
}

// isAssignable 判断 inferred 是否为 defined 的子类/实现类。
// 数组按 Java 规则单独判断：数组只与同维度数组协变；任何引用数组也是 Object。
func (mr *MemberResolver) isAssignable(definedType, inferred string) bool {
	defBase, defSuffix := helper.SplitArraySuffix(definedType)
	infBase, infSuffix := helper.SplitArraySuffix(inferred)

	if defSuffix != "" || infSuffix != "" {
		// 非数组形参：仅 Object 能接收引用数组（int[] 也是 Object，但 int[] 不能给 Object[]）。
		if defSuffix == "" {
			return isJavaLangObject(defBase) && infSuffix != "" && !helper.IsPrimitiveType(infBase)
		}
		// 数组形参：实参必须是同维度数组（数组协变不跨维度），且组件类型可赋值。
		if infSuffix == "" || len(defSuffix) != len(infSuffix) {
			return false
		}
		if isJavaLangObject(defBase) {
			return !helper.IsPrimitiveType(infBase)
		}
		return mr.isAssignable(defBase, infBase)
	}

	// java.lang.Object 通常不在源码索引中，但它能接收任意引用类型（含数组，
	// 数组分支已处理），必须显式认定，否则 accept(Object) 对 String 实参
	// 拿不到「可赋值」分，会被更窄的无关重载按最具体规则反超。
	if isJavaLangObject(defBase) {
		return !helper.IsPrimitiveType(infBase)
	}

	if defs, ok := core.FindByQualifiedNameScoped(mr.gc, mr.fc, definedType); ok {
		// 方向性判断：只有「实参类型是形参类型的子类型」才可赋值。反向判断会把
		// 「传入父类型实参」误当成可赋给子类型形参，使 f(Sub)/f(Super) 对父类型
		// 实参同分，最终按声明顺序选择。
		return helper.IsSubClassOf(mr.gc, mr.fc, inferred, defs.Element.QualifiedName)
	}
	return false
}

// isJavaLangObject 判断类型文本是否为 java.lang.Object（含裸名）。
func isJavaLangObject(t string) bool {
	return t == "Object" || t == "java.lang.Object"
}

// wideningChain 基本类型可加宽的目标序列（按加宽距离由近到远，JLS 5.1.2）。
var wideningChain = map[string][]string{
	"byte":  {"short", "int", "long", "float", "double"},
	"short": {"int", "long", "float", "double"},
	"char":  {"int", "long", "float", "double"},
	"int":   {"long", "float", "double"},
	"long":  {"float", "double"},
	"float": {"double"},
}

// wideningDistance 计算 definedType 是否能由 inferred 基本类型加宽得到；
// 返回加宽步数（1 起），不可加宽（含数组、非基本类型）返回 0。
func wideningDistance(definedType, inferred string) int {
	defBase, defSuffix := helper.SplitArraySuffix(definedType)
	infBase, infSuffix := helper.SplitArraySuffix(inferred)
	if defSuffix != "" || infSuffix != "" {
		return 0
	}
	chain, ok := wideningChain[infBase]
	if !ok {
		return 0
	}
	for i, t := range chain {
		if t == defBase {
			return i + 1
		}
	}
	return 0
}

// isBoxingMatch 基本类型装箱匹配（int<->Integer 等）。
func (mr *MemberResolver) isBoxingMatch(definedType, inferred string) bool {
	boxed := map[string]string{
		"int": "Integer", "long": "Long", "double": "Double",
		"float": "Float", "boolean": "Boolean", "char": "Character",
		"byte": "Byte", "short": "Short",
	}
	if b, ok := boxed[definedType]; ok {
		return b == inferred || strings.HasSuffix(inferred, "."+b)
	}
	for dt, b := range boxed {
		if b == definedType || strings.HasSuffix(definedType, "."+b) {
			return dt == inferred
		}
	}
	return false
}

// checkVisibility 可见性检查（同顶层类 / public / 同包 / protected 子类）。
func (mr *MemberResolver) checkVisibility(container *model.CodeElement, target *core.DefinitionEntry) bool {
	// 局部变量/形参无限制。
	if target.Element.Kind == model.Variable {
		return true
	}

	// 同顶层类。
	containerOuter := helper.GetOutermostClassQN(container.QualifiedName)
	targetOuter := helper.GetOutermostClassQN(target.Element.QualifiedName)
	if containerOuter != "" && containerOuter == targetOuter {
		return true
	}

	if target.Element.Extra == nil {
		return false
	}
	mods := target.Element.Extra.Modifiers
	if slices.Contains(mods, "public") {
		return true
	}

	// 同包。
	targetPkg := helper.GetRealPackage(mr.gc, target.Element)
	if targetPkg == helper.PackageNameOf(mr.fc) {
		return true
	}

	// protected 子类。
	if slices.Contains(mods, "protected") {
		sourceClass := helper.GetOwnerClassQNScoped(mr.gc, mr.fc, container)
		return helper.IsSubClassOf(mr.gc, mr.fc, sourceClass, target.ParentQN)
	}

	return false
}
