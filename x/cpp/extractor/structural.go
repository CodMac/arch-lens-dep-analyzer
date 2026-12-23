package extractor

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/symbol_resolver"
)

func (e *Extractor) extractStructural(fCtx core.FileContext, gc core.GlobalContext) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	// 条件编译两分支可对同一 QN+Kind 各注册一个定义条目（供动作区间索引把
	// 两个 AST 节点都映射到该元素）。结构性关系按元素身份产出，同 QN+Kind
	// 的重复条目只处理首个，避免签名/继承/类型依赖关系成倍重复。
	seenElem := make(map[string]bool)
	for _, entry := range fCtx.Definitions() {
		elem := entry.Element
		if elem.Extra == nil {
			continue
		}
		elemKey := elem.QualifiedName + "|" + string(elem.Kind)
		if seenElem[elemKey] {
			continue
		}
		seenElem[elemKey] = true
		mores := elem.Extra.Mores

		// 继承（C++ base_class_clause）
		if elem.Kind == model.Class || elem.Kind == model.Struct {
			if supers, ok := mores[constants.ClassSuperClass].([]string); ok {
				for _, s := range supers {
					// 嵌套基类 `Outer<T>::Inner` 需保留 `::Inner`，否则会被截断成外层 `Outer`。
					target := e.resolveTypeAt(gc, fCtx, entry.Node, helper.BaseClassName(s))
					if target == nil {
						continue
					}
					// 模板偏特化 `struct X : X<T,...>` 的基类与自身同 QN，跳过自环。
					if target.QualifiedName == elem.QualifiedName {
						continue
					}
					rels = append(rels, &model.DependencyRelation{
						Type: model.Extend, Source: elem, Target: target,
						Mores: map[string]interface{}{constants.RelRawText: s},
					})
				}
			}
		}

		// 友元（C++ friend 声明）
		if elem.Kind == model.Class || elem.Kind == model.Struct {
			rels = append(rels, e.extractFriendRels(fCtx, gc, elem, entry.Node)...)
		}

		// 函数签名（Parameter/Return）
		if isFunctionKind(elem.Kind) {
			rels = append(rels, e.extractSignatureRels(fCtx, gc, elem, entry.Node)...)
		}

		// 变量/字段类型（TypeArg + 类型 Use）
		rels = append(rels, e.extractTypeArgRels(fCtx, gc, elem, entry.Node)...)
	}
	return rels
}

// extractFriendRels 提取 C++ 友元关系：类 → 友元类型 / 友元函数。
func (e *Extractor) extractFriendRels(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node) []*model.DependencyRelation {
	if elem.Extra == nil {
		return nil
	}
	mores := elem.Extra.Mores
	var rels []*model.DependencyRelation

	if types, ok := mores[constants.ClassFriendTypes].([]string); ok {
		for _, t := range types {
			target := e.resolveTypeAt(gc, fCtx, node, t)
			if target == nil {
				continue
			}
			rels = append(rels, &model.DependencyRelation{
				Type: model.Friend, Source: elem, Target: target,
				Mores: map[string]interface{}{constants.RelRawText: t},
			})
		}
	}
	if funcs, ok := mores[constants.ClassFriendFunctions].([]string); ok {
		for _, f := range funcs {
			target := e.resolveFriendFunc(gc, fCtx, elem.QualifiedName, f)
			if target == nil {
				continue
			}
			rels = append(rels, &model.DependencyRelation{
				Type: model.Friend, Source: elem, Target: target,
				Mores: map[string]interface{}{constants.RelRawText: f},
			})
		}
	}
	return rels
}

// resolveFriendFunc 按 "名(签名)" 在类所在命名空间及上层作用域查找友元函数。
func (e *Extractor) resolveFriendFunc(gc core.GlobalContext, fCtx core.FileContext, classQN, text string) *model.CodeElement {
	for scope := helper.PkgOf(classQN); ; {
		if entry, ok := core.FindByQualifiedNameScoped(gc, fCtx, helper.BuildQN(scope, text)); ok {
			return entry.Element
		}
		next := helper.PkgOf(scope)
		if next == scope {
			break
		}
		scope = next
	}
	if entries, ok := fCtx.FindByShortName(text); ok {
		for _, entry := range entries {
			if isFunctionKind(entry.Element.Kind) {
				return entry.Element
			}
		}
	}
	return nil
}

// templateParamSet 返回元素模板参数名集合（Dtype/TypeParam/N 等）。
func templateParamSet(mores map[string]any) map[string]bool {
	raw, _ := mores[constants.TemplateParams].(string)
	return helper.TemplateParamNames(raw)
}

// dependentTypeName 判断类型名是否依赖模板形参（不可解析）。
// 除整体名外还检查限定名首段：`Dtype::type` / `A::value_type` 的首段是形参，
// 整体不可作为真实类型依赖（否则会产外部 `Dtype::type` 幻影 TYPE_ARG）。
// 单大写字母类型变量由调用方既有的 IsTypeVariable 逻辑处理（同文件真实类型
// T 仍应保留依赖），此处不重复纳入。
func dependentTypeName(tparams map[string]bool, name string) bool {
	base := helper.BaseTypeName(name)
	if base == "" {
		return false
	}
	if tparams[base] {
		return true
	}
	if i := strings.Index(base, helper.QNSep); i > 0 {
		return tparams[strings.TrimSpace(base[:i])]
	}
	return false
}

// extractSignatureRels 提取 Parameter / Return 关系。
func (e *Extractor) extractSignatureRels(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	mores := elem.Extra.Mores
	tparams := templateParamSet(mores)

	if params, ok := mores[constants.FunctionParameters].([]string); ok {
		qnParams, _ := mores[constants.FunctionParametersWithQN].([]string)
		for i, p := range params {
			if p == "..." {
				continue
			}
			// 模板类型参数不是真实类型依赖，不产 PARAMETER 关系。
			if dependentTypeName(tparams, declarator.ParamTypeOnly(p)) {
				continue
			}
			var target *model.CodeElement
			if i < len(qnParams) {
				// WithQN 元素形如 "QN name"（命名参数），查找前剥离末尾参数名。
				if t := symbol_resolver.LookupTypeQN(gc, fCtx, declarator.ParamTypeOnly(qnParams[i]), tparams); t != nil {
					target = t
				}
			}
			if target == nil {
				typePart := declarator.ParamTypeOnly(p)
				target = e.resolveTypeAt(gc, fCtx, node, typePart)
			}
			// 参数类型不应是 namespace（如 `strm(sock, session)` 的 most-vexing-parse）。
			if target == nil || target.Kind == model.Namespace {
				continue
			}
			rels = append(rels, &model.DependencyRelation{
				Type: model.Parameter, Source: elem, Target: target,
				Mores: map[string]interface{}{constants.RelRawText: p},
			})
		}
	}

	if rt, ok := mores[constants.FunctionReturnType].(string); ok && rt != "" && rt != "void" {
		var target *model.CodeElement
		if dependentTypeName(tparams, rt) {
			return rels
		}
		if qn, ok := mores[constants.FunctionReturnTypeWithQN].(string); ok && qn != "" {
			target = symbol_resolver.LookupTypeQN(gc, fCtx, qn, tparams)
		}
		if target == nil {
			target = e.resolveTypeAt(gc, fCtx, node, rt)
		}
		if target != nil && target.Kind != model.Namespace {
			rels = append(rels, &model.DependencyRelation{
				Type: model.Return, Source: elem, Target: target,
				Mores: map[string]interface{}{constants.RelRawText: rt},
			})
		}
	}
	return rels
}

// isTypeDependencyTarget 判断 TYPE_ARG 目标是否为类型实体。
// 宏语句（CGRAPH_FUNCTION_BEGIN）、枚举常量（Enum::LAZY）等非类型符号可能被
// tree-sitter 当成类型名解析；它们不是类型依赖，不能产 TYPE_ARG。
func isTypeDependencyTarget(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Struct, model.Enum, model.Type,
		model.Interface, model.Trait, model.AnonymousClass, model.AnonymousStruct:
		return true
	}
	return false
}

// extractTypeArgRels 提取变量/字段的类型依赖（TypeArg）与模板实参。
func (e *Extractor) extractTypeArgRels(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	mores := elem.Extra.Mores
	tparams := templateParamSet(mores)

	var raw, qn string
	switch elem.Kind {
	case model.Variable:
		raw, _ = mores[constants.VariableRawType].(string)
		qn, _ = mores[constants.VariableTypeWithQN].(string)
	case model.Field:
		raw, _ = mores[constants.FieldRawType].(string)
		qn, _ = mores[constants.FieldTypeWithQN].(string)
	case model.Type:
		// typedef/using 底层类型也是类型依赖；concept 的 underlying 是约束
		// 表达式，匿名 struct 承载的底层不是可解析类型名，均跳过。
		if v, _ := mores[constants.TypeIsConcept].(bool); v {
			return nil
		}
		raw, _ = mores[constants.TypeUnderlying].(string)
		qn, _ = mores[constants.TypeUnderlyingWithQN].(string)
		if declarator.IsAnonymousTypeText(raw) {
			return nil
		}
	default:
		return nil
	}
	if raw == "" {
		return nil
	}
	// 匿名内联类型（struct {..} / union {..} / enum {..}）：无 QN，不产类型依赖，
	// 否则回退解析会把定义体原文当成外部类型名（如 `{ int m1; int m2; }`）。
	if qn == "" && declarator.IsAnonymousTypeText(raw) {
		return nil
	}
	// 模板类型参数不是真实类型依赖。raw 与 qn 都要检查：局部 typedef
	// （`typedef TypeParam Dtype;`）展开后 qn 才是模板参数名；限定依赖名
	// （`typename Dtype::type`）首段是形参，整体同样不可解析。
	if dependentTypeName(tparams, raw) || dependentTypeName(tparams, qn) {
		return nil
	}
	// 类型位实为项目内非类型符号（如宏语句 `defer(...)` 被误解析成变量类型，
	// 或 Windows 注解宏残留）：不产类型依赖。
	if sym := symbol_resolver.LookupAnySymbol(gc, fCtx, helper.BaseTypeName(raw)); sym != nil && !isTypeDependencyTarget(sym.Kind) {
		return nil
	}

	target := symbol_resolver.LookupTypeQN(gc, fCtx, qn, tparams)
	if target == nil {
		// typedef 展开为基本类型（`typedef int cJSON_bool;` 的 cJSON_bool）时，
		// qn 是 int 而 raw 仍是别名。此时回退按 raw 解析可命中别名元素，
		// 不能把基本类型当外部符号产 TYPE_ARG（会丢失对别名的依赖并产生噪音）。
		primitiveQN := qn != "" && e.resolver.IsPrimitive(helper.BaseTypeName(qn))
		// Binder 已解析出 QN 但源码集内无定义（外部符号，如 caffe.pb.h 不在源码集）：
		// 保留该 QN 作为外部符号，不能用原始短名重新解析（会丢掉命名空间）。
		// qn==raw 时说明未做归一化（基本类型/未解析短名），仍走原文解析。
		if qn != "" && qn != raw && !strings.Contains(qn, " ") && !primitiveQN {
			target = helper.NewExternalElement(model.Class, helper.BaseTypeName(qn), qn)
		} else {
			target = e.resolveTypeAt(gc, fCtx, node, raw)
		}
	}
	if target == nil || !isTypeDependencyTarget(target.Kind) {
		return nil
	}
	// 自引用（typedef struct X X;）不产关系。
	if target.QualifiedName == elem.QualifiedName {
		return nil
	}
	rels = append(rels, &model.DependencyRelation{
		Type: model.TypeArg, Source: elem, Target: target,
		Mores: map[string]interface{}{constants.RelRawText: raw},
	})

	// 模板实参：Foo<Bar, Baz> 的每个实参，含嵌套模板实参（vector<shared_ptr<X>> 的 X）。
	rels = append(rels, e.extractTemplateArgRels(fCtx, gc, elem, node, raw, tparams)...)
	return rels
}

// extractTemplateArgRels 递归提取模板实参依赖。
// 顶层实参各产一条 TYPE_ARG，并继续展开实参自身的模板实参，避免
// `vector<shared_ptr<Batch<Dtype>>>` 只命中 shared_ptr 而丢失内层 Batch。
func (e *Extractor) extractTemplateArgRels(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node, raw string, tparams map[string]bool) []*model.DependencyRelation {
	return e.extractTemplateArgRelsSeen(fCtx, gc, elem, node, raw, tparams, make(map[string]bool))
}

// extractTemplateArgRelsSeen 在递归展开中按 (目标 QN, 原文) 去重：
// `pair<list<X>::iterator, list<X>::iterator>` 的两个实参相同，内层 X 会被
// 展开两次，产出内容完全相同的 TYPE_ARG（无 Location 可区分出现次数）。
func (e *Extractor) extractTemplateArgRelsSeen(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node, raw string, tparams map[string]bool, seen map[string]bool) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	for _, arg := range helper.TemplateArgs(raw) {
		// 非类型实参（N - 1 / 1 / true / sizeof(T)）不是类型依赖。
		if helper.IsNonTypeTemplateArg(arg) {
			continue
		}
		if dependentTypeName(tparams, arg) {
			continue
		}
		// 精确 QN 命中非类型元素（如枚举常量 Enum::LAZY）：不是类型依赖。
		// resolveTypeAt 对未知限定名会退化成外部 CLASS，需先用符号表判定。
		if sym := symbol_resolver.LookupAnySymbol(gc, fCtx, helper.BaseTypeName(arg)); sym != nil && !isTypeDependencyTarget(sym.Kind) {
			continue
		}
		at := e.resolveTypeAt(gc, fCtx, node, arg)
		if at != nil && isTypeDependencyTarget(at.Kind) {
			key := at.QualifiedName + "\x00" + arg
			if !seen[key] {
				seen[key] = true
				rels = append(rels, &model.DependencyRelation{
					Type: model.TypeArg, Source: elem, Target: at,
					Mores: map[string]interface{}{constants.RelRawText: arg},
				})
			}
		}
		rels = append(rels, e.extractTemplateArgRelsSeen(fCtx, gc, elem, node, arg, tparams, seen)...)
	}
	return rels
}

// =============================================================================
// 动作关系
// =============================================================================

// maxASTDepth 是 AST 遍历的架构级深度上限。语法树深度由源码嵌套决定，
// 正常代码远低于该值；超限说明遇到了异常/畸形树，直接停止下钻以避免栈溢出。
