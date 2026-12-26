package resolver

import (
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// ConstructorResolver 负责构造器相关解析：new 表达式目标类型的构造器查找、
// 显式构造器调用（super()/this()/TypeName()）的类型定位与重载消解。
// 独立于 ChainResolver 的链式编排，避免编排器同时承担构造语义。
type ConstructorResolver struct {
	cr *ChainResolver
}

// newConstructorResolver 基于所属 ChainResolver 创建构造器解析器（复用其 gc/fc
// 与类型定位能力）。
func newConstructorResolver(cr *ChainResolver) *ConstructorResolver {
	return &ConstructorResolver{cr: cr}
}

// resolveConstructor 在目标类型及其父类链上查找构造器元素（含重载消解）。
// 未命中时：
//   - Interface / Annotation 不可能有构造器（如匿名类实例化 `new Iface(){}`），返回 nil，
//     交由调用方兜底为外部符号（Balanced 下被降噪），避免产出悬空的 `Iface.Iface()`；
//   - Class / Enum 返回类型元素本身，交由 alignElementWithRelType 补构造器名段
//     （源码类但构造器未被收集时的旧语义兜底）。
func (ctor *ConstructorResolver) resolveConstructor(typeElem *model.CodeElement, argCount int, inferredTypes []string) *model.CodeElement {
	if typeElem == nil {
		return nil
	}
	mr := NewMemberResolver(ctor.cr.gc, ctor.cr.fc)
	if elem := ctor.resolveCtorOnType(mr, typeElem, typeElem.Name, argCount, inferredTypes); elem != nil {
		return elem
	}
	if typeElem.Kind == model.Interface || typeElem.Kind == model.KAnnotation {
		return nil
	}
	return typeElem
}

// resolveCtorInvoke 解析显式构造器调用（super() / this() / TypeName(...)）。
// 定位目标类型后，沿继承链查找同名构造器（含重载消解）。
func (ctor *ConstructorResolver) resolveCtorInvoke(head ExpressionHead, argCount int, inferredTypes []string) *model.CodeElement {
	ref := head.CtorRef
	if ref == "" {
		return nil
	}

	// 1. 定位目标类型元素。
	var targetType *model.CodeElement
	switch ref {
	case "super":
		// super() -> 当前类 -> 父类。
		cls := ctor.cr.currentClass(head.ASTNode)
		if cls == nil {
			return nil
		}
		if sc, ok := cls.Extra.Mores[constants.ClassSuperClass].(string); ok && sc != "" {
			if parents := helper.ResolveInheritanceParent(ctor.cr.gc, ctor.cr.fc, cls, helper.Clean(sc)); len(parents) > 0 {
				targetType = parents[0].Element
			}
		}
		if targetType == nil {
			return nil
		}
	case "this":
		// this() -> 当前类。
		targetType = ctor.cr.currentClass(head.ASTNode)
		if targetType == nil {
			return nil
		}
	default:
		// TypeName(...) -> 按类型名解析（可能是同文件/同包/import 类型）。
		targetType = ctor.cr.resolveTypeStrictAt(head.ASTNode, ref)
		if targetType == nil || !isTypeKind(targetType.Kind) {
			return nil
		}
	}

	// 2. 沿类型及其父类链查找构造器。
	mr := NewMemberResolver(ctor.cr.gc, ctor.cr.fc)
	ctorName := targetType.Name
	if elem := ctor.resolveCtorOnType(mr, targetType, ctorName, argCount, inferredTypes); elem != nil {
		return elem
	}

	// 3. 兜底：构造外部构造器符号（QN=类型QN.构造器名）。
	return model.NewExternalElement(model.Method, ctorName, ctor.cr.gc.BuildQualifiedName(targetType.QualifiedName, ctorName))
}

// resolveCtorOnType 在目标类型及其父类链上查找构造器。
func (ctor *ConstructorResolver) resolveCtorOnType(mr *MemberResolver, elem *model.CodeElement, ctorName string, argCount int, inferredTypes []string) *model.CodeElement {
	if elem == nil || elem.Extra == nil {
		return nil
	}

	// 当前类型查找构造器。
	if resolved := mr.ResolveMethod(elem, ctorName, argCount, inferredTypes, false); resolved != nil {
		return resolved
	}

	// 沿父类递归（构造器不继承，但 super() 需在父类链上找，此路径兜底覆盖显式父类构造器）。
	if sc, ok := elem.Extra.Mores[constants.ClassSuperClass].(string); ok && sc != "" {
		if parents := helper.ResolveInheritanceParent(ctor.cr.gc, ctor.cr.fc, elem, helper.Clean(sc)); len(parents) > 0 {
			if found := ctor.resolveCtorOnType(mr, parents[0].Element, ctorName, argCount, inferredTypes); found != nil {
				return found
			}
		}
	}
	return nil
}
