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
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/symbol_builder"
)

// SymbolResolver 实现 core.SymbolResolver。
// 符号构建能力（QN 拼接/基本类型判定）复用 symbol_builder，避免两份同义实现；
// 表达式类型推断下沉到独立的 TypeInferencer，避免解析入口与推断逻辑混杂。
type SymbolResolver struct {
	*symbol_builder.SymbolBuilder
	*TypeInferencer
}

// New 创建 Java SymbolResolver。
func New() *SymbolResolver {
	r := &SymbolResolver{SymbolBuilder: symbol_builder.New()}
	r.TypeInferencer = &TypeInferencer{resolver: r}
	return r
}

// =============================================================================
// core.SymbolResolver 接口实现
// =============================================================================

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
		return model.NewExternalElement(model.Method, symbol, symbol)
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
	q := &resolver.InheritedMemberQuery{
		GC: gc, FC: fc, Symbol: symbol, IsStatic: isStatic,
		LookupOnParent: func(parent *model.CodeElement) *core.DefinitionEntry {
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
			if !ok {
				return nil
			}
			return entry
		},
		Visible: func(_ *model.CodeElement, entry *core.DefinitionEntry) bool {
			return r.checkVisibility(gc, fc, source, entry)
		},
	}
	return q.FindGuarded(elem, guard)
}

// isValueMember 判断元素是否属于「值命名空间」（变量/字段/枚举常量）。
// 类型命名空间（Class/Interface/Enum/Annotation）与之可同名；值位置引用只应
// 命中前者。
func isValueMember(k model.ElementKind) bool {
	return k == model.Variable || k == model.Field || k == model.EnumConstant
}

// checkVisibility 可见性检查。
func (r *SymbolResolver) checkVisibility(gc core.GlobalContext, fc core.FileContext, container *model.CodeElement, target *core.DefinitionEntry) bool {
	return resolver.IsMemberVisible(gc, fc, container, target)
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
