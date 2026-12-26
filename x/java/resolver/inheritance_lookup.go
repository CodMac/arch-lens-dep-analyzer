package resolver

import (
	"slices"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// IsMemberVisible 判定成员 target 对 container 所在位置是否可见：
// 局部变量无条件可见；同顶层类、public、同包、protected 子类依次放行。
//
// container 的语义由调用方决定（当前搜索层类型或原始使用点容器），
// 两种调用点在 protected 的子类判定上会产生不同结果，故通过参数传入。
func IsMemberVisible(gc core.GlobalContext, fc core.FileContext, container *model.CodeElement, target *core.DefinitionEntry) bool {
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
	targetPkg := helper.GetRealPackage(gc, target.Element)
	if targetPkg == helper.PackageNameOf(fc) {
		return true
	}

	// protected 子类。
	if slices.Contains(mods, "protected") {
		sourceClass := helper.GetOwnerClassQNScoped(gc, fc, container)
		return helper.IsSubClassOf(gc, fc, sourceClass, target.ParentQN)
	}

	return false
}

// InheritedMemberQuery 描述一次「沿继承链查找成员」的语言差异接入点。
//
// 遍历骨架（父类型集合、环检测/深度预算、逐层递归、static 过滤）由本类型实现；
// 语言实现只提供两件事：
//   - LookupOnParent：在某个父类型上查找名为 Symbol 的成员（值/类型命名空间规则）；
//   - Visible：该成员对本次查找是否可见（container 为当前搜索层类型，实现可忽略）。
type InheritedMemberQuery struct {
	GC       core.GlobalContext
	FC       core.FileContext
	Symbol   string
	IsStatic bool

	LookupOnParent func(parent *model.CodeElement) *core.DefinitionEntry
	Visible        func(current *model.CodeElement, entry *core.DefinitionEntry) bool
}

// Find 以默认深度预算执行继承链查找。
func (q *InheritedMemberQuery) Find(elem *model.CodeElement) *model.CodeElement {
	return q.FindGuarded(elem, NewVisitGuard(MaxInheritanceDepth))
}

// FindGuarded 是继承链查找实现；环重入或超过深度预算时停止。
func (q *InheritedMemberQuery) FindGuarded(elem *model.CodeElement, guard *VisitGuard) *model.CodeElement {
	if elem == nil || elem.Extra == nil {
		return nil
	}
	if !guard.Enter(elem.QualifiedName) {
		return nil
	}
	defer guard.Leave(elem.QualifiedName)

	// 统一读取父类/class.implements/interface(枚举).interfaces；Clean 剥离泛型实参与注解。
	for _, rawSuper := range helper.InheritanceSupertypes(elem) {
		parents := helper.ResolveInheritanceParent(q.GC, q.FC, elem, helper.Clean(rawSuper))
		if len(parents) == 0 {
			continue
		}
		parent := parents[0].Element
		if entry := q.LookupOnParent(parent); entry != nil {
			if q.Visible != nil && q.Visible(elem, entry) {
				if !q.IsStatic || slices.Contains(entry.Element.Extra.Modifiers, "static") {
					return entry.Element
				}
			}
		}
		if found := q.FindGuarded(parent, guard); found != nil {
			return found
		}
	}
	return nil
}
