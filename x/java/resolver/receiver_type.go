package resolver

import (
	"slices"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

func (cr *ChainResolver) classLiteralContainer() *model.CodeElement {
	return model.NewExternalElement(model.Class, "Class", "java.lang.Class")
}

// methodReturnContainer 依据方法的返回类型解析接收者容器（类/接口/枚举）。
// 用于链式调用：方法段的后续段在返回类型上解析成员（如 new Builder().name().age()）。
// node 为后续段使用点（D-1 消歧用）：返回类型为同文件同名嵌套类型时按引用点外层类选择。
func (cr *ChainResolver) methodReturnContainer(elem *model.CodeElement, node coreast.Node) *model.CodeElement {
	if elem == nil || elem.Extra == nil {
		return nil
	}

	// 优先使用本次链解析中由接收者泛型实参具体化后的返回类型。
	retQN := cr.specializedType[elem]
	if retQN == "" {
		retQN, _ = elem.Extra.Mores[constants.MethodReturnTypeWithQN].(string)
	}
	if retQN == "" {
		retQN, _ = elem.Extra.Mores[constants.MethodReturnType].(string)
	}
	if retQN == "" || retQN == "void" {
		return nil
	}

	container := cr.resolveTypeStrictAt(node, retQN)
	if container == nil || !isTypeKind(container.Kind) {
		return nil
	}
	return container
}

// resolveTypeStrictAt 在类型位置解析类型名，只接受类型类命中。
// 与 resolveTypeFromNameAt 的区别：同名非类型定义（枚举常量/字段/变量遮蔽类型名，
// 如 `enum CacheType { ConcurrentHashMap }` 内的 `new ConcurrentHashMap<>()`）不得作为
// 类型结果返回，须按 import / 同包 / 全局 QN 重新解析，仍未命中则产外部类型符号。
func (cr *ChainResolver) resolveTypeStrictAt(node coreast.Node, name string) *model.CodeElement {
	// 已是完整 QN 的声明类型（如局部类参数 `...Test.method().Target`）直接命中：
	// helper.Clean 会把 QN 在首个 "(" 处截断（方法 QN 自带参数列表），
	// 先按原样精确查找可避免嵌套类的声明类型解析失败。
	if name != "" {
		if def, ok := core.FindByQualifiedNameScoped(cr.gc, cr.fc, name); ok && isTypeKind(def.Element.Kind) {
			return def.Element
		}
	}
	clean := helper.Clean(name)
	if clean == "" {
		return nil
	}

	// 统一作用域解析：文件内短名（按 node 消歧）→ 词法外层/继承成员类型 →
	// 单类型导入 → 同包/通配/静态导入 → 全局 QN。表达式层（字段/方法返回接收者、
	// cast/new/throws、点分嵌套）都走这一入口，避免各入口各缺一种作用域。
	if elem := helper.ResolveTypeNameAt(cr.gc, cr.fc, node, clean); elem != nil {
		return elem
	}
	// 单大写字母且未命中：视为泛型类型变量，不产外部类型依赖。
	if helper.IsTypeVariable(clean) {
		return nil
	}

	// 外部类型兜底：有 import 用 import 包前缀，否则归 <external>（与 ResolveType 口径一致）。
	qn, pkg := clean, "<external>"
	if imps, ok := cr.fc.Imports()[clean]; ok {
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) {
				continue
			}
			qn, pkg = imp.RawImportPath, helper.PkgOf(imp.RawImportPath)
			break
		}
	}
	return &model.CodeElement{Name: clean, QualifiedName: qn, NamespaceQN: pkg, Kind: model.Class, IsFormExternal: true}
}

// resolveTypeFromName 将类型名解析为类型元素。
func (cr *ChainResolver) resolveTypeFromName(name string) *model.CodeElement {
	name = helper.Clean(name)
	if name == "" {
		return nil
	}
	return cr.gc.Resolver().ResolveType(cr.gc, cr.fc, name, model.Class)
}

// resolveTypeFromNameAt 将类型名解析为类型元素，node 为引用点（D-1 消歧用）。
// 同一文件存在多个同名嵌套类型时（如 DataBufferUtils 的 Read/WriteCompletionHandler.Attachment），
// 依据引用点所在的外层类作用域优先选择，避免按文件收集顺序错配到先定义者。
func (cr *ChainResolver) resolveTypeFromNameAt(node coreast.Node, name string) *model.CodeElement {
	name = helper.Clean(name)
	if name == "" {
		return nil
	}
	if node != nil && !strings.Contains(name, ".") {
		if defs, ok := cr.fc.FindByShortName(name); ok {
			if scoped := helper.ResolveInScope(cr.gc, cr.fc, node, defs); len(scoped) > 0 {
				// 只接受类型类命中：同文件的枚举常量/字段/变量可能与被引用类型同名
				// （如 enum CacheType { ConcurrentHashMap } 内 `new ConcurrentHashMap<>()`），
				// 直接返回非类型会把类型引用错解析成同名成员。
				if isTypeKind(scoped[0].Element.Kind) {
					return scoped[0].Element
				}
			}
		}
	}
	return cr.gc.Resolver().ResolveType(cr.gc, cr.fc, name, model.Class)
}

// hasExplicitReceiver 判断该标识符是否作为字段/方法访问的接收者目标（x.name / x.name()）。
// 若 identifier 是 field_access / method_invocation 的 name 字段，则属于链式访问，
// 不做静态上下文拦截（receiver 是新对象/变量，非静态 this）。
func (cr *ChainResolver) hasExplicitReceiver(node coreast.Node) bool {
	if node == nil {
		return false
	}
	p := node.Parent()
	if p == nil {
		return false
	}
	switch p.Kind() {
	case "field_access", "method_invocation", "method_reference":
		nameNode := p.ChildByFieldName("name")
		if nameNode != nil && nameNode.Equal(node) {
			return true
		}
	}
	return false
}

// resolveStaticImportedMethod 解析裸名调用的静态导入方法，同时覆盖
// 显式导入（`import static a.b.C.foo;`）与通配导入（`import static a.b.C.*;`）。
// import 路径不含参数列表，而方法 QN 含 `(参数)`，精确查找会 miss，故用「去参 QN」
// 的重载候选索引命中；仅在存在对应静态导入时生效，避免把无导入的裸名误解析到
// 同包/全局的同名方法。
func (cr *ChainResolver) resolveStaticImportedMethod(symbol string) *model.CodeElement {
	for _, qn := range helper.StaticImportMemberQNs(cr.fc, symbol) {
		if cands, ok := cr.gc.FindOverloadCandidates(qn); ok && len(cands) > 0 {
			return cands[0].Element
		}
	}
	return nil
}

// isStaticImportTarget 判断 symbol 是否通过 `import static` 导入了 elem
// （显式导入或通配导入）。
// 值位置上的裸名字段/常量引用（如 `import static a.b.Document.URL;` 后的 URL，
// 或 `import static a.b.Document.*;` 后的 URL）依赖此判定：类型兜底经
// PreciseResolve 命中该字段后，需确认它确实由静态导入引入，才允许作为合法
// 字段使用返回，避免误放行无关的同名跨类字段。
func (cr *ChainResolver) isStaticImportTarget(symbol string, elem *model.CodeElement) bool {
	if elem == nil || elem.QualifiedName == "" {
		return false
	}
	for _, qn := range helper.StaticImportMemberQNs(cr.fc, symbol) {
		if qn == elem.QualifiedName {
			return true
		}
	}
	return false
}

// isFieldOfCurrentClass 判断字段是否属于当前代码所在类。
func (cr *ChainResolver) isFieldOfCurrentClass(node coreast.Node, field *model.CodeElement) bool {
	cls := cr.currentClass(node)
	if cls == nil || field == nil {
		return false
	}
	owner := helper.GetOwnerClassQNScoped(cr.gc, cr.fc, field)
	return owner != "" && owner == cls.QualifiedName
}

// isInStaticContext 判断当前代码是否位于静态上下文（静态方法/静态块/静态字段初始化）。
func (cr *ChainResolver) isInStaticContext(node coreast.Node) bool {
	container := helper.GetBestElement(cr.fc, node, []model.ElementKind{model.Method, model.ScopeBlock, model.Field})
	if container != nil && container.Extra != nil {
		return slices.Contains(container.Extra.Modifiers, "static")
	}
	// 兜底：无静态容器则视为非静态上下文（保守返回 false）。
	return false
}

// currentClass 定位当前代码所在的类。
func (cr *ChainResolver) currentClass(node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	return helper.GetBestElement(cr.fc, node, []model.ElementKind{model.Class, model.Interface, model.AnonymousClass, model.Enum})
}

// currentAnonClass 定位 new 表达式对应的匿名类元素。
func (cr *ChainResolver) currentAnonClass(node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	return helper.GetBestElement(cr.fc, node, []model.ElementKind{model.AnonymousClass})
}

// hasClassBodyNode 判断 object_creation_expression 是否携带 class_body（匿名类）。
func hasClassBodyNode(node coreast.Node) bool {
	if node == nil || node.Kind() != "object_creation_expression" {
		return false
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		if node.NamedChild(i).Kind() == "class_body" {
			return true
		}
	}
	return false
}

// outerClassOf 依据元素在符号库中的父级关系回溯词法外层类。
// 匿名类/局部类的 ParentQN 指向其声明所在的外层方法/类，逐级上溯直到类元素。
func (cr *ChainResolver) outerClassOf(elem *model.CodeElement) *model.CodeElement {
	if elem == nil || elem.QualifiedName == "" {
		return nil
	}
	entry, ok := core.FindByQualifiedNameScoped(cr.gc, cr.fc, elem.QualifiedName)
	if !ok {
		return nil
	}
	prevQN := entry.ParentQN
	for prevQN != "" {
		if parent, ok := core.FindByQualifiedNameScoped(cr.gc, cr.fc, prevQN); ok {
			if isTypeKind(parent.Element.Kind) {
				return parent.Element
			}
			prevQN = parent.ParentQN
			continue
		}
		break
	}
	return nil
}

// propagateGenericElement 从方法返回类型提取泛型元素类型并缓存到 genericElem。
// 形如 List<Order> getOrders() -> genericElem[methodQN] = Order。

// contextualQN 依据 import 表拼装外部符号 QN。
func (cr *ChainResolver) contextualQN(symbol string) string {
	if imps, ok := cr.fc.Imports()[symbol]; ok && len(imps) > 0 {
		return imps[0].RawImportPath
	}
	return symbol
}
