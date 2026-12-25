// Package extractor 实现 Java 语言 core.Extractor 接口：
// 从单个文件提取静态结构关系、动作关系（Call/Create/Assign/Use/Cast/Throw）
// 并基于动作关系推导 Capture 关系，最后统一做元数据增强。
package extractor

import (
	"fmt"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javast "github.com/CodMac/arch-lens-dep-analyzer/x/java/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/enricher/rel"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/extractor/derived"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/query"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/symbol_resolver"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treeSitterJava "github.com/tree-sitter/tree-sitter-java/bindings/go"
)

// Extractor 实现 core.Extractor。
type Extractor struct {
	resolver core.SymbolResolver
}

// New 创建 Java Extractor。
func New() *Extractor {
	return &Extractor{
		resolver: symbol_resolver.New(),
	}
}

// =============================================================================
// 主流水线 (Main Pipeline)
// =============================================================================

// Extract 提取指定文件（相对路径）的全部依赖关系。
func (e *Extractor) Extract(relPath string, gc core.GlobalContext) ([]*model.DependencyRelation, error) {
	fCtx, ok := gc.FileContext(relPath)
	if !ok {
		return nil, fmt.Errorf("file context not found: %s", relPath)
	}

	// 1. 静态结构 + 动作发现
	hierarchyRels := e.extractHierarchy(fCtx, gc)
	structuralRels := e.extractStructural(fCtx, gc)
	actionRels, err := e.discoverActionRelations(fCtx, gc)
	if err != nil {
		return nil, err
	}

	// 2. 元数据增强（写入 is_capture 标记）
	enhanceTargets := append(structuralRels, actionRels...)
	e.enrichRelMetadata(enhanceTargets, fCtx, gc)

	// 3. 派生关系（TypeArg + Capture）
	derivedRels := derived.ExtractAll(&derived.Context{
		GC: gc, FC: fCtx, Resolver: e.resolver, Deps: enhanceTargets,
	})

	// 4. 合并结果
	var allRels []*model.DependencyRelation
	allRels = append(allRels, hierarchyRels...)
	allRels = append(allRels, structuralRels...)
	allRels = append(allRels, actionRels...)
	allRels = append(allRels, derivedRels...)

	return allRels, nil
}

// extractHierarchy 提取 Import 与 Contain 关系。
func (e *Extractor) extractHierarchy(fCtx core.FileContext, gc core.GlobalContext) []*model.DependencyRelation {
	var rels []*model.DependencyRelation

	fileDef, ok := gc.FindByQualifiedName(fCtx.FilePath())
	if ok {
		fileSource := fileDef.Element
		for _, imports := range fCtx.Imports() {
			for _, imp := range imports {
				target := e.resolver.ResolveType(gc, fCtx, imp.RawImportPath, imp.Kind)
				rels = append(rels, &model.DependencyRelation{
					Type: model.Import, Source: fileSource, Target: target, Location: imp.Location,
				})
			}
		}
	}

	for _, entry := range fCtx.Definitions() {
		if entry.ParentQN != "" {
			// 父元素优先在本文件上下文查找：同一 QN 可能跨文件重复（示例工程副本、
			// 测试桩），全局索引只会返回其中一个，跨文件查父会把 A.java 的成员挂到
			// 另一份同名 A 之下，产出 Source/Target Path 不一致的 CONTAIN 边。
			parent, ok := fCtx.FindByQualifiedName(entry.ParentQN)
			if !ok {
				// 词法父级只能是本文件元素或包（包只在全局索引中，Path 为空）；
				// 全局兜底命中其它文件的同名类型时跳过。
				parent, ok = gc.FindByQualifiedName(entry.ParentQN)
				if ok && parent.Element.Path != "" && parent.Element.Path != fCtx.FilePath() {
					continue
				}
			}
			if ok {
				rels = append(rels, &model.DependencyRelation{Type: model.Contain, Source: parent.Element, Target: entry.Element})
			}
		}
	}
	return rels
}

// extractStructural 提取 Extend/Implement/Annotation/Parameter/Return/Throw/TypeArg。
func (e *Extractor) extractStructural(fCtx core.FileContext, gc core.GlobalContext) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	for _, entry := range fCtx.Definitions() {
		elem := entry.Element
		if elem.Extra == nil {
			continue
		}

		// --- 1. 处理 Class (Extend/Implement) ---
		if elem.Kind == model.Class {
			if sc, ok := elem.Extra.Mores[constants.ClassSuperClass].(string); ok && sc != "" {
				target := helper.ResolveTypeStrictScoped(gc, fCtx, entry.ParentQN, sc)
				if target != nil {
					rels = append(rels, &model.DependencyRelation{Type: model.Extend, Source: elem, Target: target})
				}
			}
			if impls, ok := elem.Extra.Mores[constants.ClassImplementedInterfaces].([]string); ok {
				for _, implName := range impls {
					target := helper.ResolveTypeStrictScoped(gc, fCtx, entry.ParentQN, implName)
					if target != nil {
						rels = append(rels, &model.DependencyRelation{Type: model.Implement, Source: elem, Target: target})
					}
				}
			}
		}
		if elem.Kind == model.AnonymousClass {
			if ac, ok := elem.Extra.Mores[constants.AnonymousClassType].(string); ok && ac != "" {
				target := helper.ResolveTypeStrictScoped(gc, fCtx, entry.ParentQN, ac)
				if target == nil {
					continue
				}
				// 匿名类目标类型：内部 Class -> 继承（EXTEND）；接口或外部类型 -> 实现（IMPLEMENT）。
				// 外部类型（未 import，如 Runnable/Comparable）PreciseResolve 未命中，
				// ResolveType 兜底返回外部 Class（IsFormExternal=true），语义上属实现接口。
				retype := model.Extend
				if target.IsFormExternal || target.Kind != model.Class {
					retype = model.Implement
				}
				rels = append(rels, &model.DependencyRelation{Type: retype, Source: elem, Target: target})
			}
		}

		// --- 2. 处理 Interface (Extend) ---
		if elem.Kind == model.Interface {
			if impls, ok := elem.Extra.Mores[constants.InterfaceImplementedInterfaces].([]string); ok {
				for _, implName := range impls {
					target := helper.ResolveTypeStrictScoped(gc, fCtx, entry.ParentQN, implName)
					if target != nil {
						rels = append(rels, &model.DependencyRelation{Type: model.Extend, Source: elem, Target: target})
					}
				}
			}
		}

		// --- 3. 处理 Enum (Implement)：枚举的 implements 落在 interface 键 ---
		if elem.Kind == model.Enum {
			if impls, ok := elem.Extra.Mores[constants.InterfaceImplementedInterfaces].([]string); ok {
				for _, implName := range impls {
					target := helper.ResolveTypeStrictScoped(gc, fCtx, entry.ParentQN, implName)
					if target != nil {
						rels = append(rels, &model.DependencyRelation{Type: model.Implement, Source: elem, Target: target})
					}
				}
			}
		}

		// --- 3. 处理注解 (Annotation) ---
		for _, anno := range elem.Extra.Annotations {
			target := helper.ResolveAnnotationTarget(gc, fCtx, anno)
			if target != nil {
				rels = append(rels, &model.DependencyRelation{
					Type: model.Annotation, Source: elem, Target: target,
					Mores: map[string]interface{}{constants.RelRawText: anno},
				})
			}
		}

		// --- 4. 处理方法签名 (Parameter/Return/Throw) ---
		if elem.Kind == model.Method {
			if pts, ok := elem.Extra.Mores[constants.MethodParameters].([]string); ok {
				// 与 RETURN 对称：优先用 Binder 已消解的作用域 QN（MethodParametersWithQN），
				// 避免参数类型为同文件同名嵌套类型时按文件顺序错配（D-1）。
				qnParams, _ := elem.Extra.Mores[constants.MethodParametersWithQN].([]string)
				for i, p := range pts {
					typePart := e.extractTypeFromParam(p)
					var target *model.CodeElement
					if i < len(qnParams) && qnParams[i] != "" {
						if entry, found := core.FindByQualifiedNameScoped(gc, fCtx, qnParams[i]); found {
							target = entry.Element
						}
					}
					if target == nil {
						target = helper.ResolveTypeNameScoped(gc, fCtx, elem.QualifiedName, typePart)
					}
					// 泛型变量参数（T data）解析为 nil，不产关系。
					if target == nil {
						continue
					}
					rels = append(rels, &model.DependencyRelation{
						Type: model.Parameter, Source: elem, Target: target,
						Mores: map[string]interface{}{constants.RelRawText: p},
					})
				}
			}
			if rt, ok := elem.Extra.Mores[constants.MethodReturnType].(string); ok && rt != "void" && rt != "" {
				target := e.resolveTypeForElement(gc, fCtx, elem, helper.Clean(rt))
				if target == nil {
					goto afterReturn
				}
				rels = append(rels, &model.DependencyRelation{
					Type: model.Return, Source: elem, Target: target,
					Mores: map[string]interface{}{constants.RelRawText: rt},
				})
			}
		afterReturn:
			// 构造器隐式返回自身类型：为构造器补一条指向宿主类的 RETURN。
			// 构造器无返回类型字段（MethodReturnType 缺失），但 Java 语义上构造调用即产出该类实例。
			if isCtor, ok := elem.Extra.Mores[constants.MethodIsConstructor].(bool); ok && isCtor {
				if host, found := core.FindByQualifiedNameScoped(gc, fCtx, entry.ParentQN); found {
					rels = append(rels, &model.DependencyRelation{
						Type: model.Return, Source: elem, Target: host.Element,
						Mores: map[string]interface{}{constants.RelRawText: entry.ParentQN},
					})
				}
			}
			if ths, ok := elem.Extra.Mores[constants.MethodThrowsTypes].([]string); ok {
				qnThrows, _ := elem.Extra.Mores[constants.MethodThrowsTypesWithQN].([]string)
				for i, ex := range ths {
					// 与 PARAMETER/RETURN 对称：优先用 Binder 已消解的作用域 QN
					// （throws 继承嵌套异常、同文件同名嵌套类型等）。
					var target *model.CodeElement
					if i < len(qnThrows) && qnThrows[i] != "" {
						if entry, found := core.FindByQualifiedNameScoped(gc, fCtx, qnThrows[i]); found {
							target = entry.Element
						}
					}
					if target == nil {
						target = helper.ResolveTypeNameScoped(gc, fCtx, elem.QualifiedName, ex)
					}
					if target == nil {
						continue
					}
					rels = append(rels, &model.DependencyRelation{
						Type: model.Throw, Source: elem, Target: target,
						Mores: map[string]interface{}{constants.RelRawText: ex},
					})
				}
			}
		}

	}
	return rels
}

// discoverActionRelations 执行动作查询，映射为动作关系。
func (e *Extractor) discoverActionRelations(fCtx core.FileContext, gc core.GlobalContext) ([]*model.DependencyRelation, error) {
	lang := sitter.NewLanguage(treeSitterJava.Language())
	q, qErr := sitter.NewQuery(lang, query.JavaActionQuery)
	if qErr != nil {
		return nil, fmt.Errorf("compile java action query: %s", qErr.Message)
	}
	defer q.Close()

	var rels []*model.DependencyRelation
	qc := sitter.NewQueryCursor()
	root := javast.Unwrap(fCtx.Root())
	matches := qc.Matches(q, root, *fCtx.SourceBytes())

	for {
		match := matches.Next()
		if match == nil {
			break
		}

		// 首个捕获用于确定 Source（@xxx_stmt 或首个 target）。
		if len(match.Captures) == 0 {
			continue
		}
		firstNode := javast.Wrap(&match.Captures[0].Node)
		sourceElem := e.determinePreciseSource(firstNode, fCtx, gc)
		if sourceElem == nil {
			continue
		}

		for _, cap := range match.Captures {
			capName := q.CaptureNames()[cap.Index]
			if !strings.HasSuffix(capName, "_target") && capName != "explicit_constructor_stmt" && capName != "id_atom" && capName != "field_atom" && capName != "class_lit_atom" {
				continue
			}

			capNode := javast.Wrap(&cap.Node)

			// 1. 调用 mapAction 获取动作定义
			actionTargets := e.mapAction(capName, capNode, fCtx, gc)
			for _, at := range actionTargets {
				if at.RelType == "" || at.Target == nil {
					continue
				}
				// 字段初始化器写入自身（`serialVersionUID = 1L`、`LOGGER = ...`）：
				// Source 与 Target 是同一字段元素，作为依赖边是纯噪声（R6）。
				// 语义上「字段初始化写入自身」成立，但不构成元素间依赖，不产出。
				if at.RelType == model.Assign && sourceElem.QualifiedName == at.Target.QualifiedName {
					continue
				}

				relObj := &model.DependencyRelation{
					Type:     at.RelType,
					Source:   sourceElem,
					Target:   at.Target, // 使用 mapAction resolve 好的对象
					Location: helper.ExtractLocation(at.TargetNode, fCtx.FilePath()),
				}
				// 私有临时字段传递 AST 节点（enricher 阶段消费，流水线末尾清理）。
				relObj.SetTmpNode(at.TargetNode)
				relObj.SetTmpCtx(at.ContextNode)
				rels = append(rels, relObj)
			}
		}
	}
	return rels, nil
}

// enrichRelMetadata 对动作/结构关系做类型级元数据增强。
func (e *Extractor) enrichRelMetadata(enhanceTargets []*model.DependencyRelation, fCtx core.FileContext, gc core.GlobalContext) {
	enricher := rel.NewEnricher(e.resolver, fCtx, gc)

	for _, relObj := range enhanceTargets {
		enricher.EnrichCoreMetadata(relObj)
	}
}
