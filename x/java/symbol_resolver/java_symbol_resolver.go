// Package symbol_resolver 实现 Java 语言的 core.SymbolResolver 接口。
// 职责：统一动作解析入口（三段式：Context -> Chain -> 合拍性校正 -> 兜底），
// 以及类型/变量/方法的基础解析（供 enricher/chain 内部共享）。
package symbol_resolver

import (
	"slices"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/resolver"
)

// SymbolResolver 实现 core.SymbolResolver。
type SymbolResolver struct{}

// New 创建 Java SymbolResolver。
func New() *SymbolResolver { return &SymbolResolver{} }

// =============================================================================
// core.SymbolResolver 接口实现
// =============================================================================

// BuildQualifiedName 拼接父符号 QN 与子符号名称为完整 QN。
func (r *SymbolResolver) BuildQualifiedName(parentQN, name string) string {
	if parentQN == "" || parentQN == "." {
		return name
	}
	return parentQN + "." + name
}

// IsPrimitive 判断类型名是否为 Java 基本类型。
func (r *SymbolResolver) IsPrimitive(typeName string) bool {
	switch typeName {
	case "int", "long", "short", "byte", "char", "boolean", "float", "double":
		return true
	}
	return false
}

// ResolveType 解析结构体符号，上下文未找到则返回指定 kind 的外部实体。
// 分类处理：基本类型产 PRIMITIVE 元素；泛型类型变量/通配符不产外部（非类型依赖）；
// 其余外部符号按 import 表分配 NamespaceQN（无 import 则归 <external>）。
func (r *SymbolResolver) ResolveType(gc core.GlobalContext, fc core.FileContext, symbol string, kind model.ElementKind) *model.CodeElement {
	symbol = helper.Clean(symbol)
	if symbol == "" || symbol == "?" {
		return nil
	}

	// ① 基本类型：产 PRIMITIVE 专用元素（保留类型语义，非外部类）。
	if r.IsPrimitive(symbol) {
		return &model.CodeElement{Name: symbol, QualifiedName: symbol, Kind: model.Primitive, IsFormExternal: true}
	}

	// 注意：此处不过滤非类型命中。resolveIdent 的方法引用兜底（this::foo / Type::foo）
	// 依赖 ResolveType 返回同名 Method；类型位置的同名遮蔽过滤放在调用方
	// （chain_resolver.resolveTypeFromNameAt / receiverContainer）。
	// 单大写字母符号可能是真实类型（如测试 Bean `A`/`B`，或 import 进来的 `X`），
	// 必须先尝试解析；只有解析不到时才当作泛型类型变量（T/E/S/K/V）。
	if entries := helper.PreciseResolve(gc, fc, symbol); len(entries) > 0 {
		return entries[0].Element
	}

	// ② 泛型类型变量（单大写字母 T/E/S/K/V）：不是真实类型依赖，不产外部。
	if helper.IsTypeVariable(symbol) {
		return nil
	}

	// ③ 外部兜底：分配包归属。有 import 用 import 包前缀，否则归 <external>。
	qualifiedName := symbol
	pkg := "<external>"
	if imps, ok := fc.Imports()[symbol]; ok && len(imps) > 0 {
		qualifiedName = imps[0].RawImportPath
		pkg = helper.PkgOf(qualifiedName)
	}
	return &model.CodeElement{Name: symbol, QualifiedName: qualifiedName, NamespaceQN: pkg, Kind: kind, IsFormExternal: true}
}

// ResolveVar 处理变量查找（本地作用域回溯 + 类成员继承查找）。
func (r *SymbolResolver) ResolveVar(gc core.GlobalContext, fc core.FileContext, node coreast.Node, receiver, symbol string) *model.CodeElement {
	receiver = helper.Clean(receiver)
	symbol = helper.Clean(symbol)

	isStatic := false

	if receiver != "" {
		// 场景 A: this / super。
		if receiver == "this" || receiver == "super" {
			container := helper.GetBestElement(fc, node, []model.ElementKind{model.Class, model.Interface, model.Enum, model.AnonymousClass})
			if container == nil {
				return nil
			}
			isStatic = slices.Contains(container.Extra.Modifiers, "static")
			if receiver == "super" {
				return r.resolveFromInheritance(gc, fc, container, symbol, isStatic, container)
			}
			return r.resolveInScopeHierarchy(gc, fc, node, container.QualifiedName, symbol, isStatic, container)
		}

		// 场景 B: 类名静态访问。
		if entries := helper.PreciseResolve(gc, fc, receiver); len(entries) > 0 {
			receiverEle := entries[0].Element
			if receiverEle.Kind == model.Class || receiverEle.Kind == model.Interface || receiverEle.Kind == model.Enum || receiverEle.Kind == model.AnonymousClass {
				return r.resolveInScopeHierarchy(gc, fc, node, receiverEle.QualifiedName, symbol, true, receiverEle)
			}
		}

		// 场景 C: 跨对象访问 (data.age)。
		receiverVar := r.ResolveVar(gc, fc, node, "", receiver)
		if receiverVar != nil && receiverVar.Extra != nil {
			if typeQN, ok := receiverVar.Extra.Mores[constants.VariableTypeWithQN].(string); ok {
				// 数组声明的 QN 保留 `[]`（重载签名需要），成员解析按元素类型进行。
				if entries := helper.PreciseResolve(gc, fc, helper.Clean(typeQN)); len(entries) > 0 {
					receiverType := entries[0].Element
					if receiverType.Kind == model.Class || receiverType.Kind == model.Interface || receiverType.Kind == model.Enum || receiverType.Kind == model.AnonymousClass {
						return r.resolveInScopeHierarchy(gc, fc, node, receiverType.QualifiedName, symbol, false, receiverVar)
					}
				}
			}
		}
	}

	// 无 receiver：先按当前 switch 分支查找模式变量。
	// 同一方法内多个分支可声明同名模式变量（`case A e ->` / `case B e ->`），
	// 元素按方法父级注册会得到 e/e$2…；按名字走普通作用域链只能命中第一个，
	// 因此优先取"所在 switch_rule 行区间内"的同名变量，保证每条分支解析到自身绑定。
	if ele := r.resolveSwitchPatternVar(fc, node, symbol); ele != nil {
		return ele
	}

	// 无 receiver：按作用域链查找。
	// 注意包含 Lambda：lambda 体内变量（如 () -> { int c = 5; } 的 c）的
	// ParentQN 是 lambda$N，其作用域链必须从 lambda 起始，否则 GetBestElement
	// 会退化为外层方法，跨过 lambda 层，导致 lambda 体内变量解析失败。
	// （此前依赖 resolveIdent 的类型名兜底 FindByShortName 兜住，Bug B 修复
	// 拒绝非类型短名后必须在此正确解析。）
	// AnonymousClass / Field 也是作用域容器：匿名类的字段初始化器
	// （`new X(){ private String visited = ""; }`）与类字段初始化器内没有
	// 方法容器，若不在 kinds 中会跳到外层方法，导致字段自身引用解析落空。
	container := helper.GetBestElement(fc, node, []model.ElementKind{
		model.Method, model.Class, model.ScopeBlock, model.Lambda,
		model.AnonymousClass, model.Field,
	})
	if container == nil {
		return nil
	}
	// 静态上下文判定：只依据方法/块/字段自身的 static 修饰符，绝不能用容器的
	// 类级 static（静态嵌套类 static class Nested 的 static 只说明类本身是静态
	// 成员，不代表其字段初始化器/方法体处于静态上下文）。
	isStatic = isStaticContext(fc, container, node)
	return r.resolveInScopeHierarchy(gc, fc, node, container.QualifiedName, symbol, isStatic, container)
}

// resolveSwitchPatternVar 在引用点最近的 switch_rule 行区间内查找同名变量。
// 仅用于区分同一方法内多个分支声明的同名模式变量（e/e$2…）。
func (r *SymbolResolver) resolveSwitchPatternVar(fc core.FileContext, node coreast.Node, symbol string) *model.CodeElement {
	if node == nil || symbol == "" {
		return nil
	}
	var rule coreast.Node
	for p := node.Parent(); p != nil; p = p.Parent() {
		k := p.Kind()
		if k == "switch_rule" {
			rule = p
			break
		}
		if k == "method_declaration" || k == "constructor_declaration" ||
			k == "lambda_expression" || k == "class_declaration" {
			break
		}
	}
	if rule == nil {
		return nil
	}
	start, end := rule.StartPoint().Row+1, rule.EndPoint().Row+1
	defs, ok := fc.FindByShortName(symbol)
	if !ok {
		return nil
	}
	var best *model.CodeElement
	for _, d := range defs {
		if d.Element.Kind != model.Variable || d.Element.Location == nil {
			continue
		}
		l := d.Element.Location
		if l.StartLine >= start && l.EndLine <= end {
			if best == nil || l.StartLine > best.Location.StartLine {
				best = d.Element
			}
		}
	}
	return best
}

// ResolveFunc 处理方法查找：容器定位 -> 继承链搜索 -> 重载消解。
func (r *SymbolResolver) ResolveFunc(gc core.GlobalContext, fc core.FileContext, node coreast.Node, receiver, symbol string) *model.CodeElement {
	receiver = helper.Clean(receiver)
	symbol = helper.Clean(symbol)

	var container *model.CodeElement
	isStaticCall := false

	// 1. 确定搜索起始容器。
	if receiver != "" {
		// 静态调用接收者可能是裸类型名（`Inner.staticMethod()`），且 Inner 可能来自
		// 继承/词法外层/静态导入；按使用点作用域解析后再回退精确定位。
		if typeElem := helper.ResolveTypeNameAt(gc, fc, node, receiver); typeElem != nil {
			switch typeElem.Kind {
			case model.Class, model.Interface, model.Enum:
				container = typeElem
				isStaticCall = true
			}
		}
		if container == nil {
			if entries := helper.PreciseResolve(gc, fc, receiver); len(entries) > 0 {
				first := entries[0].Element
				switch first.Kind {
				case model.Class, model.Interface, model.Enum:
					container = first
					isStaticCall = true
				}
			}
		}

		// this/super。
		if container == nil && (receiver == "this" || receiver == "super") {
			container = helper.GetBestElement(fc, node, []model.ElementKind{model.Class, model.Interface, model.Enum, model.AnonymousClass})
			if receiver == "super" && container != nil {
				if sc, ok := container.Extra.Mores[constants.ClassSuperClass].(string); ok && sc != "" {
					if parents := helper.ResolveInheritanceParent(gc, fc, container, helper.Clean(sc)); len(parents) > 0 {
						container = parents[0].Element
					}
				}
			}
		}

		// 实例变量调用。
		if container == nil {
			if recvVar := r.ResolveVar(gc, fc, node, "", receiver); recvVar != nil {
				// 接收者声明类型不可知（lambda 推断形参 / var）：无法确定成员类型，
				// 不得退回「当前位置最近类」按同名方法推测（否则实参类型推断会选中
				// 外层类的同名方法，进而错配重载）。返回 nil 表示返回类型未知。
				if helper.IsUnknownDeclaredType(recvVar) {
					return nil
				}
				typeQN, _ := recvVar.Extra.Mores[constants.VariableTypeWithQN].(string)
				if typeQN == "" {
					typeQN, _ = recvVar.Extra.Mores[constants.VariableRawType].(string)
				}
				// 类成员字段不是 VARIABLE 元素，类型只记录在 FieldRawType 上
				// （如 `private Assignment assignment;` 的 `assignment.getType()`）。
				// 漏掉该键会使接收者类型为空，容器退化为「当前位置最近类」，
				// 在错误类型上找同名方法（或命中本类重写方法），方法返回类型推断随之错误。
				if typeQN == "" {
					typeQN, _ = recvVar.Extra.Mores[constants.FieldRawType].(string)
				}
				if typeQN != "" {
					if typeElem := helper.ResolveTypeNameAt(gc, fc, node, typeQN); typeElem != nil {
						container = typeElem
					} else if ents := helper.PreciseResolve(gc, fc, helper.Clean(typeQN)); len(ents) > 0 {
						container = ents[0].Element
					}
				}
			}
		}
	}

	// 无 receiver：从当前位置找最近类。
	if container == nil {
		container = helper.GetBestElement(fc, node, []model.ElementKind{model.Class, model.Interface, model.Enum, model.AnonymousClass})
	}
	if container == nil {
		// 无容器兜底：方法名裸符号，归 <external>（与 ResolveType 外部兜底一致）。
		return &model.CodeElement{Name: symbol, QualifiedName: symbol, NamespaceQN: "<external>", Kind: model.Method, IsFormExternal: true}
	}

	// 2. 实参信息（重载匹配）。
	argCount, inferredTypes := r.collectArgs(gc, node, fc)

	// 3. 沿继承链搜索。
	mr := resolver.NewMemberResolver(gc, fc)
	if result := mr.ResolveMethod(container, symbol, argCount, inferredTypes, isStaticCall); result != nil {
		return result
	}

	// 4. 兜底外部符号。
	return &model.CodeElement{
		Name:           symbol,
		QualifiedName:  gc.BuildQualifiedName(container.QualifiedName, symbol),
		Kind:           model.Method,
		IsFormExternal: true,
	}
}

// ResolveAction 统一动作解析入口：三段式 + 合拍性校正 + 兜底。
func (r *SymbolResolver) ResolveAction(gc core.GlobalContext, fc core.FileContext, node coreast.Node, relType model.DependencyType) *model.CodeElement {
	if node == nil {
		return nil
	}

	// switch 分支标签里的裸枚举常量（`case RED:`）在 Java 中省略了枚举类型前缀，
	// 通用作用域查找会把它当成外部字段。按选择器表达式的静态枚举类型补全为
	// `EnumType.RED`，避免依赖边指向不存在的裸名外部符号。
	if relType == model.Use {
		if enumConst := r.resolveSwitchLabelEnumConstant(gc, fc, node); enumConst != nil {
			return enumConst
		}
	}

	// ① NodeContextResolver 提取双轨上下文。
	ctxResolver := resolver.NewNodeContextResolver()
	ctx := ctxResolver.Resolve(node, relType)
	if ctx.ExpressNode == nil {
		return nil
	}

	// ② ExpressionSegmenter 拉平符号链。
	seg := resolver.NewExpressionSegmenter(*fc.SourceBytes())
	chain := seg.Segment(ctx.ExpressNode, relType)
	if chain == nil {
		return nil
	}

	// ③ ChainResolver 沿链推导。
	// 仅调用/创建需要实参类型参与重载消歧；Use/Assign/Throw/Cast 的目标是
	// 变量/字段/类型，不经过重载选择，跳过可避免对每个标识符做无用的
	// 实参类型推断（该文件内热路径占 extractor CPU 约 16%）。
	var argCount int
	var inferredTypes []string
	if relType == model.Call || relType == model.Create {
		argCount, inferredTypes = r.collectArgs(gc, ctx.ExpressNode, fc)
	}
	chainResolver := resolver.NewChainResolver(gc, fc)
	elem := chainResolver.ResolveChain(chain, relType, argCount, inferredTypes)
	if elem == nil {
		return adjustSwitchLabelTarget(node, r.generateContextualFallback(gc, fc, chain, relType))
	}

	// ④ 合拍性校正。
	aligned := r.alignElementWithRelType(gc, fc, ctx.ExpressNode, elem, relType)
	if aligned != nil {
		return adjustSwitchLabelTarget(node, aligned)
	}

	// ⑤ 兜底。
	return adjustSwitchLabelTarget(node, r.generateContextualFallback(gc, fc, chain, relType))
}

// =============================================================================
// 作用域链与继承查找
// =============================================================================

// resolveInScopeHierarchy 递归向上查找容器及继承链。refNode 为引用点，
// 用于判定候选变量是否在引用点已进入作用域（见 variableNotYetInScope）。
func (r *SymbolResolver) resolveInScopeHierarchy(gc core.GlobalContext, fc core.FileContext, refNode coreast.Node, previousQN, symbol string, isStatic bool, container *model.CodeElement) *model.CodeElement {
	return r.resolveInScopeHierarchyGuarded(gc, fc, refNode, previousQN, symbol, isStatic, container,
		resolver.NewVisitGuard(resolver.MaxScopeChainDepth))
}

// resolveInScopeHierarchyGuarded 是作用域链回溯的实现：
// 用 previousQN 作为身份，环重入或超过深度预算时停止回溯（返回 nil）。
// ParentQN 正常是树；跨文件同名 QN 或 collector 重挂变量可能形成自环/互环。
func (r *SymbolResolver) resolveInScopeHierarchyGuarded(gc core.GlobalContext, fc core.FileContext, refNode coreast.Node, previousQN, symbol string, isStatic bool, container *model.CodeElement, guard *resolver.VisitGuard) *model.CodeElement {
	if previousQN == "" {
		return nil
	}
	if !guard.Enter(previousQN) {
		return nil
	}
	defer guard.Leave(previousQN)

	// 1. 当前层级直接匹配。值位置只接受变量/字段/枚举常量：同容器内可能有同名
	// 类型（javac 允许类型名与变量名分属不同命名空间），其 QN 不带 `$N`，
	// 字段/变量则被 `applyUniqueQN` 追加了 `$N`，必须再按 Name 回查，否则
	// 字段引用会错命中同名的类型元素。
	// 同名的值成员优先（字段/变量可能带 `$N`），但仍保留类型命中：作用域链
	// 也承担「继承的嵌套类型」查找（`Sub` 内引用 `Inner` 指向 `Base.Inner`）。
	targetQN := r.BuildQualifiedName(previousQN, symbol)
	entry, ok := core.FindByQualifiedNameScoped(gc, fc, targetQN)
	if !ok || !isValueMember(entry.Element.Kind) {
		if valueEntry := helper.FindMemberByDisplayName(gc, fc, previousQN, symbol,
			model.Variable, model.Field, model.EnumConstant); valueEntry != nil {
			entry, ok = valueEntry, true
		} else {
			ok = entry != nil
		}
	}
	if ok && !variableNotYetInScope(fc, refNode, entry) {
		if r.checkVisibility(gc, fc, container, entry) {
			isIllegalStatic := isStatic && entry.Element.Kind == model.Field && !slices.Contains(entry.Element.Extra.Modifiers, "static")
			if !isIllegalStatic {
				return entry.Element
			}
		}
	}

	previousEntry, ok := core.FindByQualifiedNameScoped(gc, fc, previousQN)
	if !ok {
		return nil
	}

	// 2. 类/接口：递归继承链。
	if previousEntry.Element.Kind == model.Class || previousEntry.Element.Kind == model.Interface || previousEntry.Element.Kind == model.Enum || previousEntry.Element.Kind == model.AnonymousClass {
		if inherited := r.resolveFromInheritance(gc, fc, previousEntry.Element, symbol, isStatic, container); inherited != nil {
			return inherited
		}
	}

	// 3. 递归上一级 Lexical Scope。
	return r.resolveInScopeHierarchyGuarded(gc, fc, refNode, previousEntry.ParentQN, symbol, isStatic, container, guard)
}

// variableNotYetInScope 判断候选变量在引用点是否尚未进入作用域。语句头变量的
// 回退块 Location 会前移到语句头以覆盖初始化/条件，但这只是行区间近似：
//   - 引用出现在变量声明之前（`if (e > 0 && x instanceof T e)` 的左操作数、
//     try 中后声明的资源被更早资源初始化器引用）时，JLS 规定尚不可见，应继续
//     向外层作用域查找，不能被近似覆盖的块「提前遮蔽」外层同名变量。
//   - enhanced-for 的循环变量不作用于 iterable 表达式（`for (String s : s)`）。
func variableNotYetInScope(fc core.FileContext, refNode coreast.Node, entry *core.DefinitionEntry) bool {
	if refNode == nil || entry == nil || entry.Element == nil {
		return false
	}
	el := entry.Element
	if el.Kind != model.Variable || el.Location == nil {
		return false
	}

	// enhanced-for：引用位于 iterable（value）表达式内时，循环变量未绑定。
	if entry.Node != nil && entry.Node.Kind() == "enhanced_for_statement" {
		if value := entry.Node.ChildByFieldName("value"); value != nil &&
			refNode.StartByte() >= value.StartByte() && refNode.EndByte() <= value.EndByte() {
			return true
		}
	}

	if el.Path != "" && !core.SameFilePath(el.Path, fc.FilePath()) {
		return false
	}
	p := refNode.StartPoint()
	row, col := int(p.Row)+1, int(p.Column)
	if row < el.Location.StartLine {
		return true
	}
	return row == el.Location.StartLine && col < el.Location.StartColumn
}

// resolveFromInheritance 沿继承树查找字段/常量。
func (r *SymbolResolver) resolveFromInheritance(gc core.GlobalContext, fc core.FileContext, elem *model.CodeElement, symbol string, isStatic bool, source *model.CodeElement) *model.CodeElement {
	return r.resolveFromInheritanceGuarded(gc, fc, elem, symbol, isStatic, source,
		resolver.NewVisitGuard(resolver.MaxInheritanceDepth))
}

// resolveFromInheritanceGuarded 是继承链回溯的实现。
// 用类型 QN 作为身份，环重入或超过深度预算时停止（避免循环继承无限递归）。
func (r *SymbolResolver) resolveFromInheritanceGuarded(gc core.GlobalContext, fc core.FileContext, elem *model.CodeElement, symbol string, isStatic bool, source *model.CodeElement, guard *resolver.VisitGuard) *model.CodeElement {
	if elem == nil || elem.Extra == nil {
		return nil
	}
	if !guard.Enter(elem.QualifiedName) {
		return nil
	}
	defer guard.Leave(elem.QualifiedName)

	// 统一读取父类/class.implements/interface(枚举).interfaces；Clean 剥离泛型实参与注解。
	for _, rawSuper := range helper.InheritanceSupertypes(elem) {
		if parents := helper.ResolveInheritanceParent(gc, fc, elem, helper.Clean(rawSuper)); len(parents) > 0 {
			parent := parents[0].Element
			targetQN := r.BuildQualifiedName(parent.QualifiedName, symbol)
			entry, ok := core.FindByQualifiedNameScoped(gc, fc, targetQN)
			if !ok || !isValueMember(entry.Element.Kind) {
				if valueEntry := helper.FindMemberByDisplayName(gc, fc, parent.QualifiedName, symbol,
					model.Variable, model.Field, model.EnumConstant); valueEntry != nil {
					entry, ok = valueEntry, true
				} else {
					ok = entry != nil
				}
			}
			if ok {
				if r.checkVisibility(gc, fc, source, entry) {
					if !isStatic || slices.Contains(entry.Element.Extra.Modifiers, "static") {
						return entry.Element
					}
				}
			}
			if found := r.resolveFromInheritanceGuarded(gc, fc, parent, symbol, isStatic, source, guard); found != nil {
				return found
			}
		}
	}
	return nil
}

// isValueMember 判断元素是否属于「值命名空间」（变量/字段/枚举常量）。
// 类型命名空间（Class/Interface/Enum/Annotation）与之可同名；值位置引用只应
// 命中前者。
func isValueMember(k model.ElementKind) bool {
	return k == model.Variable || k == model.Field || k == model.EnumConstant
}

// checkVisibility 可见性检查。
func (r *SymbolResolver) checkVisibility(gc core.GlobalContext, fc core.FileContext, container *model.CodeElement, target *core.DefinitionEntry) bool {
	if target.Element.Kind == model.Variable {
		return true
	}

	containerOuter := helper.GetOutermostClassQN(container.QualifiedName)
	targetOuter := helper.GetOutermostClassQN(target.Element.QualifiedName)
	if containerOuter != "" && containerOuter == targetOuter {
		return true
	}

	if target.Element.Extra == nil || target.Element.Extra.Modifiers == nil {
		return false
	}
	mods := target.Element.Extra.Modifiers
	if slices.Contains(mods, "public") {
		return true
	}

	targetPkg := helper.GetRealPackage(gc, target.Element)
	if targetPkg == helper.PackageNameOf(fc) {
		return true
	}

	if slices.Contains(mods, "protected") {
		sourceClass := helper.GetOwnerClassQNScoped(gc, fc, container)
		return helper.IsSubClassOf(gc, fc, sourceClass, target.ParentQN)
	}

	return false
}

// isStaticContext 判定代码位置是否处于静态上下文。
// 容器为类元素时一律视为实例上下文：类自身的 static 修饰符只表示该类是
// 静态嵌套成员（static class Nested），其字段初始化器/实例方法体仍属实例
// 上下文，不能把类级 static 当作静态上下文。
// 方法/静态块依据自身修饰符判定（Method 的 static 在 Modifiers 中；
// ScopeBlock 的静态性存于 Mores[BlockIsStatic]）。
func isStaticContext(fc core.FileContext, container *model.CodeElement, node coreast.Node) bool {
	if container == nil || container.Extra == nil {
		return false
	}
	switch container.Kind {
	case model.Method, model.Field:
		return slices.Contains(container.Extra.Modifiers, "static")
	case model.ScopeBlock:
		if isStatic, ok := container.Extra.Mores[constants.BlockIsStatic].(bool); ok {
			return isStatic
		}
		return false
	}
	// Class/Interface/Enum/AnonymousClass/Lambda 等容器：实例上下文。
	// Lambda 的静态性由其所处方法决定，作用域链会先回溯到方法容器，
	// 因此 Lambda 容器自身按实例处理（其捕获的字段以实例上下文解析）。
	return false
}

// =============================================================================
// 实参收集与重载推断
// =============================================================================

// collectArgs 从调用节点收集实参数量与推断类型。
func (r *SymbolResolver) collectArgs(gc core.GlobalContext, node coreast.Node, fc core.FileContext) (int, []string) {
	if node == nil {
		return 0, nil
	}
	invNode := r.findInvocationNode(node)
	if invNode == nil {
		return 0, nil
	}
	args := invNode.ChildByFieldName("arguments")
	if args == nil {
		return 0, nil
	}
	argCount := args.NamedChildCount()
	types := make([]string, 0, argCount)
	for i := 0; i < argCount; i++ {
		types = append(types, r.inferArgType(gc, args.NamedChild(i), fc))
	}
	return argCount, types
}

// inferArgType 推断单个实参的大致类型。
// 支持字面量/对象创建/数组创建/强转（已有），以及标识符/字段访问/方法调用（C-6 新增），
// 使 pickBestOverload 能区分双重重载（如 hasPlainJavaAnnotationsOnly(Object)/(Class<?>)）。
func (r *SymbolResolver) inferArgType(gc core.GlobalContext, arg coreast.Node, fc core.FileContext) string {
	if arg == nil {
		return "unknown"
	}
	src := *fc.SourceBytes()
	switch arg.Kind() {
	case "string_literal":
		return "String"
	case "character_literal":
		return "char"
	case "decimal_integer_literal", "hex_integer_literal", "binary_integer_literal", "octal_integer_literal":
		// 整数字面量的 long 后缀决定类型：`1L` 不能被当成 int（否则
		// `f(int)/f(long)` 会按声明顺序或加宽误选 int 重载）。
		return integerLiteralType(arg.Utf8Text(src))
	case "decimal_floating_point_literal", "hex_floating_point_literal":
		return floatingLiteralType(arg.Utf8Text(src))
	case "true", "false":
		return "boolean"
	case "null_literal":
		return "null"
	case "class_literal":
		// `X.class` 的静态类型恒为 java.lang.Class。
		return "java.lang.Class"
	case "binary_expression":
		return r.inferBinaryType(gc, fc, arg)
	case "unary_expression":
		return r.inferUnaryType(gc, fc, arg)
	case "ternary_expression":
		return r.inferTernaryType(gc, fc, arg)
	case "switch_expression":
		return r.inferSwitchExpressionType(gc, fc, arg)
	case "instanceof_expression":
		return "boolean"
	case "object_creation_expression", "cast_expression":
		if t := arg.ChildByFieldName("type"); t != nil {
			// 按声明点作用域解析为 QN：`new Model()` 可能同时存在单类型导入的同名外部
			// 类型与同包同名类型，只返回裸名会让重载消歧把两者视为等价并选中先声明的
			// 重载（如 this(new Model()) 误回指当前构造器）。
			// cast 可能是数组类型 `(byte[]) x`，数组维度参与重载签名，需保留。
			base, arraySuffix := helper.SplitArraySuffix(t.Utf8Text(src))
			raw := helper.Clean(base)
			if elem := helper.ResolveTypeNameAt(gc, fc, arg, raw); elem != nil {
				return elem.QualifiedName + arraySuffix
			}
			return raw + arraySuffix
		}
		return "unknown"
	case "array_creation_expression":
		if t := arg.ChildByFieldName("type"); t != nil {
			raw := helper.Clean(t.Utf8Text(src))
			// 维度个数由 dimensions/dimensions_expr 子节点决定：`new int[2][3]`
			// 的 type 字段只是 `int`，固定拼一个 "[]" 会把二维数组压成一维。
			dims := 0
			for i := 0; i < arg.NamedChildCount(); i++ {
				switch arg.NamedChild(i).Kind() {
				case "dimensions", "dimensions_expr":
					dims++
				}
			}
			if dims == 0 {
				dims = 1
			}
			suffix := strings.Repeat("[]", dims)
			if elem := helper.ResolveTypeNameAt(gc, fc, arg, raw); elem != nil {
				return elem.QualifiedName + suffix
			}
			return raw + suffix
		}
		return "unknown"
	case "array_access":
		// 数组下标：元素类型 = 被索引表达式的类型去掉一维数组。
		// 支持变量/字段/方法返回/嵌套下标（matrix[0] -> int[]）。
		if arr := arg.ChildByFieldName("array"); arr != nil {
			if t := r.inferArgType(gc, arr, fc); t != "" && t != "unknown" {
				base, suffix := helper.SplitArraySuffix(t)
				if suffix != "" {
					return base + suffix[2:]
				}
			}
		}
		return "unknown"
	case "parenthesized_expression":
		if n := arg.NamedChild(0); n != nil {
			return r.inferArgType(gc, n, fc)
		}
		return "unknown"
	case "this", "super":
		// `this`/`super` 是独立节点类型，不是变量；按所在类型/父类型推断。
		// `f(this)` 若退化为 unknown，会在同元数重载间按声明顺序误选。
		if container := helper.GetBestElement(fc, arg, []model.ElementKind{
			model.Class, model.Interface, model.Enum, model.AnonymousClass,
		}); container != nil {
			if arg.Kind() == "this" {
				return container.QualifiedName
			}
			for _, rawSuper := range helper.InheritanceSupertypes(container) {
				if parents := helper.ResolveInheritanceParent(gc, fc, container, helper.Clean(rawSuper)); len(parents) > 0 {
					return parents[0].Element.QualifiedName
				}
			}
		}
		return "unknown"
	case "identifier":
		// 变量/参数/类成员字段：按声明类型推断。
		sym := arg.Utf8Text(src)
		if t := r.inferTypeFromVar(gc, fc, arg, sym); t != "" {
			return t
		}
		return "unknown"
	case "field_access":
		// obj.field / Type.CONST：按字段声明类型推断。
		if t := r.inferTypeFromFieldAccess(gc, fc, arg); t != "" {
			return t
		}
		return "unknown"
	case "method_invocation":
		// fn()：按方法返回类型推断。
		if t := r.inferTypeFromMethodCall(gc, fc, arg); t != "" {
			return t
		}
		return "unknown"
	default:
		return "unknown"
	}
}

// inferTypeFromVar 依据变量/参数/类成员字段的声明类型推断实参类型。
// 复用 ResolveVar：局部变量/参数命中 VariableTypeWithQN（回退 VariableRawType），
// 类成员字段经 resolveInScopeHierarchy 命中 Field 的 FieldRawType。
func (r *SymbolResolver) inferTypeFromVar(gc core.GlobalContext, fc core.FileContext, node coreast.Node, symbol string) string {
	if varElem := r.ResolveVar(gc, fc, node, "", symbol); varElem != nil && varElem.Extra != nil {
		// 枚举常量没有字段类型 Mores，其静态类型就是声明它的枚举。
		if varElem.Kind == model.EnumConstant {
			return varElem.EnclosingQN
		}
		if t, ok := varElem.Extra.Mores[constants.VariableTypeWithQN].(string); ok && t != "" {
			return helper.CleanPreserveArray(t)
		}
		if t, ok := varElem.Extra.Mores[constants.VariableRawType].(string); ok && t != "" {
			return helper.CleanPreserveArray(t)
		}
		if t, ok := varElem.Extra.Mores[constants.FieldRawType].(string); ok && t != "" {
			return helper.CleanPreserveArray(t)
		}
	}
	return ""
}

// inferTypeFromFieldAccess 依据字段访问（obj.field / Type.CONST）的字段声明类型推断实参类型。
func (r *SymbolResolver) inferTypeFromFieldAccess(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	obj := node.ChildByFieldName("object")
	fieldNode := node.ChildByFieldName("field")
	if obj == nil || fieldNode == nil {
		return ""
	}
	src := *fc.SourceBytes()
	fieldName := fieldNode.Utf8Text(src)

	// 场景 A：类型静态常量访问（Type.CONST）——receiver 是类型名。
	if obj.Kind() == "identifier" || obj.Kind() == "scoped_type_identifier" {
		objName := helper.Clean(obj.Utf8Text(src))
		if ents := helper.PreciseResolve(gc, fc, objName); len(ents) > 0 {
			recv := ents[0].Element
			if recv.Kind == model.Class || recv.Kind == model.Interface || recv.Kind == model.Enum {
				// 枚举常量按完整 QN 直接判定：它们不是普通 Field，成员解析路径
				// 可能不返回，静态类型应为其枚举自身。
				if e, ok := core.FindByQualifiedNameScoped(gc, fc, gc.BuildQualifiedName(recv.QualifiedName, fieldName)); ok &&
					e.Element.Kind == model.EnumConstant {
					return recv.QualifiedName
				}
				if field := r.resolveInScopeHierarchy(gc, fc, nil, recv.QualifiedName, fieldName, true, recv); field != nil {
					// `EnumType.CONST` 的静态类型是枚举自身，而不是字段类型。
					if field.Kind == model.EnumConstant {
						return recv.QualifiedName
					}
					if field.Extra != nil {
						if t, ok := field.Extra.Mores[constants.FieldRawType].(string); ok && t != "" {
							return helper.CleanPreserveArray(t)
						}
					}
				}
			}
		}
	}

	// 场景 B：实例字段访问（obj.field）——先解析 obj 类型。
	// 走 inferArgType 而非仅 inferTypeFromVar：`this.field` / `super.field`
	// 的 object 不是变量，只有统一入口能给出接收者类型。
	t := r.inferArgType(gc, obj, fc)
	if t == "unknown" || t == "" {
		t = r.inferTypeFromVar(gc, fc, obj, obj.Utf8Text(src))
	}
	if t != "" && t != "unknown" {
		if ents := helper.PreciseResolve(gc, fc, t); len(ents) > 0 {
			recv := ents[0].Element
			if recv.Kind == model.Class || recv.Kind == model.Interface || recv.Kind == model.Enum {
				if field := r.resolveInScopeHierarchy(gc, fc, nil, recv.QualifiedName, fieldName, false, recv); field != nil && field.Extra != nil {
					if ft, ok := field.Extra.Mores[constants.FieldRawType].(string); ok && ft != "" {
						return helper.CleanPreserveArray(ft)
					}
				}
			}
		}
	}
	return ""
}

// inferTypeFromMethodCall 依据方法返回类型推断实参类型（fn() / obj.fn()）。
func (r *SymbolResolver) inferTypeFromMethodCall(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	src := *fc.SourceBytes()

	// 提取调用目标（含 receiver 的完整形态，如 obj.fn 或 fn）。
	var recv string
	var name string
	if obj := node.ChildByFieldName("object"); obj != nil {
		recv = helper.Clean(obj.Utf8Text(src))
	}
	if n := node.ChildByFieldName("name"); n != nil {
		name = n.Utf8Text(src)
	} else {
		// 泛型方法调用形态：name 可能为 type_arguments，跳过取后续具名 identifier。
		for i := 0; i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			if child.Kind() == "identifier" {
				name = child.Utf8Text(src)
				break
			}
		}
	}
	if name == "" {
		return ""
	}

	// 方法返回类型：优先 MethodReturnTypeWithQN，回退 MethodReturnType。
	retQN := ""
	if method := r.ResolveFunc(gc, fc, node, recv, name); method != nil && method.Extra != nil {
		if qn, ok := method.Extra.Mores[constants.MethodReturnTypeWithQN].(string); ok && qn != "" {
			retQN = qn
		} else if raw, ok := method.Extra.Mores[constants.MethodReturnType].(string); ok && raw != "" {
			retQN = raw
		}
	}
	if retQN == "" || retQN == "void" {
		// 外部方法（JDK 等）内部没有 MethodReturnType Mores，按下述顺序补推断，
		// 避免实参类型退化为 unknown 后由声明顺序决胜（同元数重载易选到调用者自身）：
		//   1. `Collection.toArray(T[])` 的返回类型 = 传入的数组实参类型（泛型契约）；
		//   2. 标准库最小知识表（包装拆箱、Object/Throwable/String/集合常用方法）。
		if name == "toArray" {
			if args := node.ChildByFieldName("arguments"); args != nil && args.NamedChildCount() == 1 {
				if t := r.inferArgType(gc, args.NamedChild(0), fc); strings.HasSuffix(t, "[]") {
					return t
				}
			}
		}
		recvType := ""
		if obj := node.ChildByFieldName("object"); obj != nil {
			recvType = r.inferArgType(gc, obj, fc)
			if recvType == "" || recvType == "unknown" {
				// 静态调用 `Integer.parseInt(...)` 的 object 是类型名，按变量推断
				// 得不到结果，退回源码类型文本交给标准库知识表。
				recvType = helper.Clean(obj.Utf8Text(src))
			}
		}
		if t, ok := helper.KnownJdkReturnType(recvType, name); ok {
			return t
		}
		return ""
	}
	return helper.CleanPreserveArray(retQN)
}

// integerLiteralType 按 long 后缀区分整数字面量（十进制/十六/二进制/八进制
// 共用同一规则）：`1` -> int，`1L` -> long。
func integerLiteralType(text string) string {
	if strings.HasSuffix(text, "L") || strings.HasSuffix(text, "l") {
		return "long"
	}
	return "int"
}

// floatingLiteralType 按 float 后缀区分浮点字面量：`1.0` -> double，`1.0f` -> float。
func floatingLiteralType(text string) string {
	if strings.HasSuffix(text, "f") || strings.HasSuffix(text, "F") {
		return "float"
	}
	return "double"
}

// inferBinaryType 推断二元表达式的静态类型（JLS §15.17–15.18 / §15.21–15.24）：
// 比较/相等/逻辑运算 -> boolean；`+` 含字符串操作数 -> String；其余按数值提升。
func (r *SymbolResolver) inferBinaryType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	src := *fc.SourceBytes()
	op := ""
	if n := node.ChildByFieldName("operator"); n != nil {
		op = n.Utf8Text(src)
	}
	if op == "" {
		return "unknown"
	}
	left := node.ChildByFieldName("left")
	right := node.ChildByFieldName("right")
	lt := r.inferArgType(gc, left, fc)
	rt := r.inferArgType(gc, right, fc)

	switch op {
	case "&&", "||", "==", "!=", "<", ">", "<=", ">=":
		return "boolean"
	case "+":
		// 任一操作数为 String（含字符串字面量）即字符串拼接。
		if isStringType(lt) || isStringType(rt) || isStringLiteralNode(left) || isStringLiteralNode(right) {
			return "String"
		}
		return numericPromote(lt, rt)
	case "-", "*", "/", "%":
		return numericPromote(lt, rt)
	case "&", "|", "^":
		if lt == "boolean" || rt == "boolean" {
			return "boolean"
		}
		return numericPromote(lt, rt)
	case "<<", ">>", ">>>":
		return unaryNumericPromote(lt)
	}
	return "unknown"
}

// inferUnaryType 推断一元表达式类型：`!` -> boolean，`+`/`-`/`~` 走一元数值提升。
func (r *SymbolResolver) inferUnaryType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	src := *fc.SourceBytes()
	op := ""
	if n := node.ChildByFieldName("operator"); n != nil {
		op = n.Utf8Text(src)
	}
	operand := node.ChildByFieldName("operand")
	if op == "!" {
		return "boolean"
	}
	if op == "+" || op == "-" || op == "~" {
		return unaryNumericPromote(r.inferArgType(gc, operand, fc))
	}
	return "unknown"
}

// inferTernaryType 推断三元表达式类型：两分支同型取该类型；`null` 分支取另一
// 分支类型；数值分支按二元数值提升。无法确定时保持 unknown，不猜。
func (r *SymbolResolver) inferTernaryType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	cons := r.inferArgType(gc, node.ChildByFieldName("consequence"), fc)
	alt := r.inferArgType(gc, node.ChildByFieldName("alternative"), fc)
	if cons == alt {
		return cons
	}
	if cons == "null" {
		return alt
	}
	if alt == "null" {
		return cons
	}
	if t := numericPromote(cons, alt); t != "" {
		return t
	}
	return "unknown"
}

// inferSwitchExpressionType 推断 switch 表达式类型：取第一条以表达式形式产出
// 结果的 switch_rule 的类型（`case 1 -> 1;`）。分支体是 block 时取块内首条
// 表达式语句。混合/无法确定的形态保持 unknown。
func (r *SymbolResolver) inferSwitchExpressionType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	body := node.ChildByFieldName("body")
	if body == nil {
		return "unknown"
	}
	for i := 0; i < body.NamedChildCount(); i++ {
		rule := body.NamedChild(i)
		if rule.Kind() != "switch_rule" {
			continue
		}
		for j := 0; j < rule.NamedChildCount(); j++ {
			child := rule.NamedChild(j)
			switch child.Kind() {
			case "expression_statement":
				if n := child.NamedChild(0); n != nil {
					return r.inferArgType(gc, n, fc)
				}
			case "block":
				for k := 0; k < child.NamedChildCount(); k++ {
					if stmt := child.NamedChild(k); stmt.Kind() == "expression_statement" {
						if n := stmt.NamedChild(0); n != nil {
							return r.inferArgType(gc, n, fc)
						}
					}
				}
			}
		}
	}
	return "unknown"
}

// isStringType 判断类型文本是否为 String。
func isStringType(t string) bool {
	base, _ := helper.SplitArraySuffix(helper.Clean(t))
	return base == "String" || base == "java.lang.String"
}

// isStringLiteralNode 判断节点是否字符串字面量（含文本块）。
func isStringLiteralNode(n coreast.Node) bool {
	return n != nil && n.Kind() == "string_literal"
}

// numericRank 数值类型提升序（byte/short/char 先提升为 int）。
var numericRank = map[string]int{"int": 1, "long": 2, "float": 3, "double": 4}

// numericPromote 计算二元数值运算结果类型；任一操作数非数值/未知时返回 ""。
func numericPromote(a, b string) string {
	a = numericBase(a)
	b = numericBase(b)
	ra, okA := numericRank[a]
	rb, okB := numericRank[b]
	if !okA || !okB {
		return ""
	}
	if ra >= rb {
		return a
	}
	return b
}

// unaryNumericPromote 一元数值提升：byte/short/char -> int，其余保持。
func unaryNumericPromote(t string) string {
	switch numericBase(t) {
	case "byte", "short", "char":
		return "int"
	case "int", "long", "float", "double":
		return numericBase(t)
	}
	return ""
}

// numericBase 把 byte/short/char 归一到 int，其余原样返回。
func numericBase(t string) string {
	base, _ := helper.SplitArraySuffix(helper.Clean(t))
	switch base {
	case "byte", "short", "char":
		return "int"
	}
	return base
}

// findInvocationNode 向上查找调用节点。
func (r *SymbolResolver) findInvocationNode(n coreast.Node) coreast.Node {
	for curr := n; curr != nil; curr = curr.Parent() {
		k := curr.Kind()
		if k == "method_invocation" || k == "object_creation_expression" || k == "explicit_constructor_invocation" {
			return curr
		}
		if strings.HasSuffix(k, "_statement") {
			break
		}
	}
	return nil
}

// isSwitchLabelIdentifier 判断标识符是否为 switch 分支标签中的裸常量
// （`case RED:` / `case RED, GREEN:` / `case RED ->`）。这类标识符在 Java 中
// 只能是常量引用（枚举常量或常量变量），不是类型名。
func isSwitchLabelIdentifier(node coreast.Node) bool {
	if node == nil || node.Kind() != "identifier" {
		return false
	}
	parent := node.Parent()
	return parent != nil && parent.Kind() == "switch_label"
}

// switchLabelSelector 返回包含该 switch_label 的选择器表达式（去括号）。
func switchLabelSelector(node coreast.Node) coreast.Node {
	parent := node.Parent()
	if parent == nil {
		return nil
	}
	var switchExpr coreast.Node
	for curr := parent.Parent(); curr != nil; curr = curr.Parent() {
		if curr.Kind() == "switch_expression" {
			switchExpr = curr
			break
		}
		if curr.Kind() == "class_body" || curr.Kind() == "program" {
			return nil
		}
	}
	if switchExpr == nil {
		return nil
	}
	cond := switchExpr.ChildByFieldName("condition")
	if cond == nil {
		return nil
	}
	if cond.NamedChildCount() > 0 {
		return cond.NamedChild(0)
	}
	return coreast.Node(cond)
}

// resolveSwitchLabelEnumConstant 解析 switch 分支标签中的裸枚举常量。
// 统一复用表达式类型推断（inferArgType）取得选择器静态类型：变量走
// type_with_qn（可处理单字母类名，避免被误判为泛型参数）、字段走声明类型、
// 方法调用走返回类型（`switch (event.getType())`），再按短名取枚举常量。
func (r *SymbolResolver) resolveSwitchLabelEnumConstant(gc core.GlobalContext, fc core.FileContext, node coreast.Node) *model.CodeElement {
	if !isSwitchLabelIdentifier(node) {
		return nil
	}
	selector := switchLabelSelector(node)
	if selector == nil {
		return nil
	}
	typeText := r.inferArgType(gc, selector, fc)
	if typeText == "" || typeText == "unknown" {
		return nil
	}
	// 选择器类型可能是裸名（字段 raw_type / cast / new），需按使用点作用域解析：
	// 继承的成员枚举（`switch (kind)` 中 Kind 声明在父类）、词法外层嵌套枚举等。
	enumType := helper.ResolveTypeNameAt(gc, fc, selector, typeText)
	if enumType == nil {
		enumType = r.ResolveType(gc, fc, typeText, model.Class)
	}
	if enumType == nil || enumType.Kind != model.Enum {
		return nil
	}
	name := strings.TrimSpace(node.Utf8Text(*fc.SourceBytes()))
	if name == "" {
		return nil
	}
	entry, ok := core.FindByQualifiedNameScoped(gc, fc, enumType.QualifiedName+"."+name)
	if !ok || entry.Element.Kind != model.EnumConstant {
		return nil
	}
	return entry.Element
}

// adjustSwitchLabelTarget 校正 switch 分支标签的解析结果：
// 标签标识符是常量引用，但通用链解析在短名找不到时会按“类型名”兜底，
// 产出外部 Class（随后被 USE 的 Kind 过滤静默丢弃）。此处把无法定位类型
// 的外部 Class 纠正为外部 EnumConstant，保留引用语义并避免错误 Kind。
func adjustSwitchLabelTarget(node coreast.Node, elem *model.CodeElement) *model.CodeElement {
	if !isSwitchLabelIdentifier(node) || elem == nil {
		return elem
	}
	if elem.Kind == model.Class && elem.IsFormExternal {
		return model.NewExternalElement(model.EnumConstant, elem.Name, elem.QualifiedName)
	}
	return elem
}

// =============================================================================
// 合拍性校正与兜底
// =============================================================================

// alignElementWithRelType 校验推导结果是否符合关系类型预期，必要时语义修正。
func (r *SymbolResolver) alignElementWithRelType(gc core.GlobalContext, fc core.FileContext, node coreast.Node, elem *model.CodeElement, relType model.DependencyType) *model.CodeElement {
	if elem == nil {
		return nil
	}

	switch relType {
	case model.Call:
		// Call 期望 Method。若得 Class/Interface -> 未注册构造的实例化，构建外部 Method。
		switch elem.Kind {
		case model.Method, model.MethodRef, model.Lambda:
			return elem
		case model.Class, model.Interface, model.AnonymousClass, model.Enum:
			// 未注册构造的实例化：类型元素校正为 Method 时保留包归属（外部符号 NamespaceQN 不可丢）。
			// 源码类型的 QN 补上构造器名段（类QN.类名），与 collector 产出的构造器元素对齐；
			// 外部类型保持裸类 QN（其构造器不在符号表内，且 Balanced 下会被降噪）。
			qn := elem.QualifiedName
			if !elem.IsFormExternal {
				qn = gc.BuildQualifiedName(qn, elem.Name)
			}
			return &model.CodeElement{
				Name:           elem.Name,
				QualifiedName:  qn,
				NamespaceQN:    elem.NamespaceQN,
				Kind:           model.Method,
				IsFormExternal: elem.IsFormExternal,
			}
		case model.Variable, model.Field, model.EnumConstant:
			// 链在方法段前断裂（接收者类型未知，如 lambda 形参 / var 局部变量），
			// 回退 lastGood 得到的是接收者变量本身，不是被调用的方法。
			// 返回 nil 交由 generateContextualFallback 构造外部方法符号，
			// 避免产出 target 为 VARIABLE/FIELD/ENUM_CONSTANT 的伪 CALL。
			return nil
		}

	case model.Use, model.Assign:
		// 期望 Field / Variable / EnumConstant。
		switch elem.Kind {
		case model.Field, model.Variable, model.EnumConstant:
			return elem
		}

	case model.Cast, model.Create, model.Throw, model.Return, model.Parameter:
		// 期望类型。若得 Field/Variable -> 提取声明类型；Method -> 提取返回值。
		switch elem.Kind {
		case model.Class, model.Interface, model.AnonymousClass, model.Enum, model.KAnnotation:
			return elem
		case model.Field, model.Variable:
			if elem.Extra != nil {
				// 声明的 raw 类型可能只在使用点作用域可见（继承/词法外层嵌套类型），
				// 必须按 node 作用域解析，不能直接走无上下文的 ResolveType。
				if raw, ok := elem.Extra.Mores[constants.FieldRawType].(string); ok {
					if t := helper.ResolveTypeNameAt(gc, fc, node, raw); t != nil {
						return t
					}
					return r.ResolveType(gc, fc, raw, model.Class)
				}
				if raw, ok := elem.Extra.Mores[constants.VariableRawType].(string); ok {
					if t := helper.ResolveTypeNameAt(gc, fc, node, raw); t != nil {
						return t
					}
					return r.ResolveType(gc, fc, raw, model.Class)
				}
			}
		case model.Method:
			if elem.Extra != nil {
				if raw, ok := elem.Extra.Mores[constants.MethodReturnType].(string); ok {
					if t := helper.ResolveTypeNameAt(gc, fc, node, raw); t != nil {
						return t
					}
					return r.ResolveType(gc, fc, raw, model.Class)
				}
			}
		}
	}

	return elem
}

// generateContextualFallback 依据拉平链拼装最吻合的外部符号 QN。
func (r *SymbolResolver) generateContextualFallback(gc core.GlobalContext, fc core.FileContext, chain *resolver.ExpressionChain, relType model.DependencyType) *model.CodeElement {
	if chain == nil {
		return nil
	}

	// 头部基底。
	base := chain.Head.Name
	if chain.Head.Type == resolver.HeadCastExpr && chain.Head.CastType != "" {
		base = chain.Head.CastType
	}
	if chain.Head.Type == resolver.HeadNewExpr && chain.Head.Name != "" {
		base = chain.Head.Name
	}
	if base == "" {
		return nil
	}
	base = helper.Clean(base)

	// Call 关系的兜底不得据「类型不可知」的接收者构造外部伪符号：
	//   - 标识符变量/字段声明类型为 inferred / var / 空（如 lambda 形参 `x.getName()`）：
	//     链在方法段前断裂，回退到接收者变量，按 head 名拼出 `x.getName()` 是伪依赖；
	//   - 头部类型是无法解析的单大写字母类型变量（如 `((T) o).foo()`）：同理。
	// 源码内解析得到的正常接收者不受影响（其类型已确定，走 receiverContainer 分支）。
	if relType == model.Call {
		if chain.Head.Type == resolver.HeadIdent && chain.Head.ASTNode != nil {
			if v := r.ResolveVar(gc, fc, chain.Head.ASTNode, "", base); helper.IsUnknownDeclaredType(v) {
				return nil
			}
		}
		if helper.IsTypeVariable(base) && len(helper.PreciseResolve(gc, fc, base)) == 0 {
			return nil
		}
	}

	// 查 import 表升级为完整 QN 并分配包归属。
	qualified := base
	pkg := "<external>"
	if imps, ok := fc.Imports()[base]; ok && len(imps) > 0 {
		qualified = imps[0].RawImportPath
		pkg = helper.PkgOf(qualified)
	}

	// 累加 Segments。按关系类型决定期望的元素种类。
	kind := model.Class
	switch relType {
	case model.Call:
		kind = model.Method
	case model.Use, model.Assign:
		kind = model.Field
	}

	for _, seg := range chain.Segments {
		if seg.Kind == resolver.SegmentClass {
			qualified += "$" + seg.Name
		} else if seg.Kind == resolver.SegmentMethod && kind == model.Method {
			qualified = gc.BuildQualifiedName(qualified, seg.Name)
		} else if seg.Kind == resolver.SegmentField && kind == model.Field {
			qualified = gc.BuildQualifiedName(qualified, seg.Name)
		}
	}

	return &model.CodeElement{
		Name:           base,
		QualifiedName:  qualified,
		NamespaceQN:    pkg,
		Kind:           kind,
		IsFormExternal: true,
	}
}
