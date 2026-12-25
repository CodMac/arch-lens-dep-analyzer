// Package extractor 实现 Java 语言 core.Extractor 接口：
// 从单个文件提取静态结构关系、动作关系（Call/Create/Assign/Use/Cast/Throw）
// 并基于动作关系推导 Capture 关系，最后统一做元数据增强。
package extractor

import (
	"fmt"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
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

// =============================================================================
// 辅助函数
// =============================================================================

// determinePreciseSource 向上定位关系发起者（方法/块/Lambda/字段/枚举常量/类型级注解宿主）。
func (e *Extractor) determinePreciseSource(n coreast.Node, fCtx core.FileContext, gc core.GlobalContext) *model.CodeElement {
	for curr := n.Parent(); curr != nil; curr = curr.Parent() {

		// 行号（仅作为节点区间匹配的兜底）
		line := int(curr.StartPoint().Row) + 1

		// 类型；matchNode 为与元素做区间匹配的锚点节点（默认取 curr，modifiers 分支取类型声明）
		var k model.ElementKind
		matchNode := curr
		switch curr.Kind() {
		case "method_declaration", "constructor_declaration", "annotation_type_element_declaration":
			k = model.Method
		case "static_initializer":
			k = model.ScopeBlock
		case "block":
			// 实例初始化块（父为 class_body）归为 ScopeBlock；
			// record 紧凑构造器体（父为 compact_constructor_declaration）同样归为
			// ScopeBlock（Collector 已将其注册为 `Record.block$N`）。若在此处 continue，
			// 会一路越过 record 的 class_body 返回 nil，导致紧凑构造器体内的赋值/调用
			// 等动作关系全部静默丢失。
			// 普通块（方法体/循环体等）继续向上定位到所属方法/静态块/Lambda。
			if p := curr.Parent(); p != nil && (p.Kind() == "class_body" || p.Kind() == "compact_constructor_declaration") {
				k = model.ScopeBlock
			} else {
				continue
			}
		case "lambda_expression":
			k = model.Lambda
		case "field_declaration":
			k = model.Field
		case "variable_declarator":
			if p := curr.Parent(); p != nil && p.Kind() == "field_declaration" {
				k = model.Field
			} else {
				continue
			}
		case "enum_constant":
			// 枚举常量：枚举构造器实参（DefectType.java: DATA_CLASS(..., InfusionList.class, ...)）
			// 归属到枚举常量元素，而非其所在枚举。
			k = model.EnumConstant
		case "modifiers":
			// 类型级注解（@MappedTypes/@FeignClient/@SpringBootApplication 等）：
			// class_literal 祖先链为 annotation -> modifiers -> 类型声明（不经 class_body）。
			// 归到所属类型元素（Class/Interface/Enum/注解类型）。
			td := curr.Parent()
			if td == nil {
				continue
			}
			switch td.Kind() {
			case "class_declaration", "record_declaration":
				k = model.Class
			case "interface_declaration":
				k = model.Interface
			case "enum_declaration":
				k = model.Enum
			case "annotation_type_declaration":
				k = model.KAnnotation
			default:
				continue
			}
			matchNode = td
		case "class_body", "interface_body", "program":
			return nil
		default:
			continue
		}

		// 首选：文件上下文提供字节区间索引时直接查询（与下方扫描同语义），
		// 避免每个动作都复制同类定义切片并线性匹配。
		if p, ok := fCtx.(interface {
			BestNodeContainer(coreast.Node, []model.ElementKind) *model.CodeElement
		}); ok {
			if el := p.BestNodeContainer(matchNode, []model.ElementKind{k}); el != nil {
				return el
			}
		}
		if defs, ok := fCtx.FindByKind(k); ok {
			// 首选：AST 节点区间包含匹配（最内层优先）。
			// 同一行多个同类元素（如 stream 链式 filter+forEach 的 lambda、同行枚举常量）
			// 行号撞车时精确区分归属，避免误归到行内第一个元素。
			if el := e.matchElementByNode(defs, k, matchNode); el != nil {
				return el
			}
			// 兜底：entry.Node 缺失时退回行号匹配（历史行为，无回归）。
			for _, entry := range defs {
				if entry.Element.Kind == k && entry.Element.Location.StartLine == line {
					return entry.Element
				}
			}
		}
	}
	return nil
}

// matchElementByNode 在 defs 中查找 AST 节点区间包含 target 的最内层元素（区间最小者）。
// 同一行多个同类元素（stream 链式 lambda/同行枚举常量）时，用节点区间精确区分归属。
func (e *Extractor) matchElementByNode(defs []*core.DefinitionEntry, k model.ElementKind,
	target coreast.Node) *model.CodeElement {
	tStart, tEnd := target.StartByte(), target.EndByte()
	tp := target.StartPoint()
	tRow, tCol := tp.Row+1, tp.Column
	var best *model.CodeElement
	var bestSpan int = -1
	var bestLocOK bool
	var bestLocSpan int = -1
	for _, entry := range defs {
		if entry.Element.Kind != k || entry.Node == nil {
			continue
		}
		s, en := entry.Node.StartByte(), entry.Node.EndByte()
		if s <= tStart && tEnd <= en {
			span := en - s
			// 多个字段/变量共享同一声明节点时（`String K1 = "a", K2 = "b";`），
			// 节点区间完全相同，无法区分归属。此时用元素自身（已按 declarator
			// 精确化）的源码区间是否包含 target 起点做并列裁决，避免初始化器
			// 动作全部错配到第一个字段。
			locOK, locSpan := 0, 0
			if l := entry.Element.Location; l != nil {
				if (l.StartLine < tRow || (l.StartLine == tRow && l.StartColumn <= tCol)) &&
					(tRow < l.EndLine || (tRow == l.EndLine && tCol <= l.EndColumn)) {
					locOK = 1
					locSpan = (l.EndLine-l.StartLine)*100000 + (l.EndColumn - l.StartColumn)
				}
			}
			better := false
			switch {
			case bestSpan < 0 || span < bestSpan:
				better = true
			case span == bestSpan:
				if locOK == 1 && !bestLocOK {
					better = true
				} else if locOK == 1 && bestLocOK && locSpan < bestLocSpan {
					better = true
				}
			}
			if better {
				bestSpan = span
				best = entry.Element
				bestLocOK = locOK == 1
				bestLocSpan = locSpan
			}
		}
	}
	return best
}

// ActionTarget 描述 mapAction 产出的一个动作目标。
type ActionTarget struct {
	RelType     model.DependencyType
	TargetNode  coreast.Node
	ContextNode coreast.Node
	Target      *model.CodeElement
}

// mapAction 依据捕获名将动作节点映射为关系目标。
func (e *Extractor) mapAction(capName string, node coreast.Node, fCtx core.FileContext, gc core.GlobalContext) []ActionTarget {
	var ctxNode coreast.Node

	switch capName {
	case "call_target", "ref_target":
		ctxNode = helper.FindNearestKind(node, "method_invocation", "method_reference", "explicit_constructor_invocation", "object_creation_expression")
		if ctxNode == nil {
			return nil
		}
		// C-8：方法引用 Type::method 的接收者类型标识符（非 name）不应被虚增为构造器 CALL。
		// tree-sitter 对 (method_reference (identifier) @ref_target) 会为 object 与 name 各产一条匹配：
		//   - object 匹配（如 A::sm 的 A）经 alignElementWithRelType 被校正为外部 Method "A()"（虚增构造器）；
		//   - name 匹配（sm）才产出真实的方法 CALL。
		// 仅在 "::method" 形态跳过 object；"::new" 构造引用（A::new）无 name 匹配，object 就是构造器目标，必须保留。
		if capName == "ref_target" && isMethodRefObjectIdent(node) {
			return nil
		}
		return []ActionTarget{{RelType: model.Call, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Call)}}

	case "create_target":
		ctxNode = helper.FindNearestKind(node, "object_creation_expression", "array_creation_expression")
		if ctxNode == nil {
			return nil
		}
		// 数组创建（new T[]{...} / new T[n]）无构造器调用语义：只产 CREATE，不产 CALL。
		// 若对 array 也走 Call 分支，ResolveAction 会从元素类型向上爬升误命中外层
		// method_invocation（如 List.of(new TaskEngineTypeEnum[]{...}) 误解析为 List.of()，BUG-B）。
		if ctxNode.Kind() == "array_creation_expression" {
			return []ActionTarget{{RelType: model.Create, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Create)}}
		}
		return []ActionTarget{
			{RelType: model.Create, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Create)},
			{RelType: model.Call, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Call)},
		}

	case "cast_target":
		ctxNode = helper.FindNearestKind(node, "cast_expression", "instanceof_expression")
		if ctxNode == nil {
			return nil
		}
		return []ActionTarget{{RelType: model.Cast, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Cast)}}

	case "assign_target":
		ctxNode = helper.FindNearestKind(node, "assignment_expression", "variable_declarator", "update_expression")
		if ctxNode == nil {
			return nil
		}
		return []ActionTarget{{RelType: model.Assign, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Assign)}}

	case "id_atom":
		// 注解实参的「元素名」不是值引用：`@A(name = value)` 中 name 是注解成员
		// 名（element_value_pair 的 name 字段），只有 value 才是被引用的符号。
		// 若把 name 当 id_atom 解析，会按词法作用域命中同名字段而产出虚假 USE
		// （如 @MagicConstant(flags = {...}) 命中本类字段 flags，形成自环 USE）。
		if isAnnotationElementName(node) {
			return nil
		}
		// 上下文白名单必须覆盖裸标识符可能出现的全部语句/声明位置。
		// FindNearestKind 遇到第一个 *_statement 或 class_body 即停止，因此漏列一种
		// 语句形态会让该形态下的变量/字段引用被静默丢弃（如字段初始化器、throw 实参、
		// super/this 实参、assert 条件、switch case 标签、注解/枚举常量实参）。
		ctxNode = helper.FindNearestKind(node,
			"expression_statement", "local_variable_declaration", "enhanced_for_statement",
			"binary_expression", "cast_expression", "array_access", "parenthesized_expression",
			"field_access", "lambda_expression", "assignment_expression", "return_statement",
			"throw_statement", "assert_statement", "yield_statement",
			"explicit_constructor_invocation", "field_declaration",
			"switch_label", "annotation_argument_list", "enum_constant",
			// try-with-resources 的资源初始化表达式（`try (A a = make(r))`）不在任何
			// 语句节点之下：identifier → argument_list → object_creation_expression →
			// resource。漏列 resource 会让资源初始化器里的变量引用被整体丢弃。
			"resource")
		if ctxNode == nil {
			return nil
		}
		target := e.resolver.ResolveAction(gc, fCtx, node, model.Use)
		if !e.isUseRel(node, target) {
			return nil
		}
		return []ActionTarget{{RelType: model.Use, TargetNode: node, ContextNode: ctxNode, Target: target}}

	case "field_atom":
		// 字段访问的字段名：枚举常量/外部静态字段访问（HttpStatus.NOT_FOUND）。
		// 该 identifier 是 field_access 的 field，NodeContextResolver 会爬升到 field_access 整体，
		// 由 ChainResolver 解析为 Field/EnumConstant（内部定义或外部符号）。
		ctxNode = helper.FindNearestKind(node, "expression_statement", "field_access", "binary_expression", "parenthesized_expression", "return_statement", "arguments")
		if ctxNode == nil {
			return nil
		}
		target := e.resolver.ResolveAction(gc, fCtx, node, model.Use)
		// 放行：内部枚举常量（EnumConstant）或外部字段/枚举常量（isUseRel 只收内部 Variable/Field）。
		if target != nil && target.Kind == model.EnumConstant && !target.IsFormExternal {
			return []ActionTarget{{RelType: model.Use, TargetNode: node, ContextNode: ctxNode, Target: target}}
		}
		if target != nil && target.IsFormExternal && (target.Kind == model.Field || target.Kind == model.EnumConstant) {
			return []ActionTarget{{RelType: model.Use, TargetNode: node, ContextNode: ctxNode, Target: target}}
		}
		return nil

	case "class_lit_atom":
		// 类字面量：Xxx.class 是类型引用，目标为类型元素（内部或外部）。
		// 覆盖场景：局部变量/字段初始化、方法调用实参（argument_list）、
		// 注解参数（element_value_pair/annotation_argument_list/element_value_array_initializer）。
		ctxNode = helper.FindNearestKind(node, "expression_statement", "local_variable_declaration", "method_invocation", "argument_list", "element_value_pair", "annotation_argument_list", "element_value_array_initializer", "annotation_type_element_declaration", "binary_expression", "return_statement", "field_access")
		if ctxNode == nil {
			return nil
		}
		target := e.resolver.ResolveAction(gc, fCtx, node, model.Use)
		if target != nil && (target.Kind == model.Class || target.Kind == model.Interface || target.Kind == model.Enum || target.Kind == model.KAnnotation) {
			return []ActionTarget{{RelType: model.Use, TargetNode: node, ContextNode: ctxNode, Target: target}}
		}
		return nil

	case "throw_target":
		ctxNode = helper.FindNearestKind(node, "throw_statement")
		if ctxNode == nil {
			return nil
		}
		return []ActionTarget{{RelType: model.Throw, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Throw)}}

	case "explicit_constructor_stmt":
		ctxNode = node
		if ctxNode == nil {
			return nil
		}
		return []ActionTarget{
			{RelType: model.Call, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Call)},
			{RelType: model.Create, TargetNode: node, ContextNode: ctxNode, Target: e.resolver.ResolveAction(gc, fCtx, node, model.Create)},
		}

	default:
		return nil
	}
}

// isMethodRefObjectIdent 判断 identifier 是否为方法引用 Type::method 的接收者（object）部分，
// 而非方法名（name）部分。用于 C-8 修复：跳过 object 匹配，避免把类型名虚增为构造器 CALL。
// 判定规则：
//   - 直接父节点是 method_reference（object 为裸 identifier 时才有此形态，
//     field_access 等复杂 object 不会被 (method_reference (identifier) @ref_target) 捕获）；
//   - 该 identifier 不是 method_reference 的 name：name 是 :: 之后的第一个具名子节点；
//   - 排除构造引用 A::new（其 name 是未命名 token "new"，object 即构造器目标，须保留）。
//
// isAnnotationElementName 判断 identifier 是否为注解实参的元素名：
// `@A(name = value)` 中 name 是 element_value_pair 的键，不是值引用。
// tree-sitter-java 的 element_value_pair 键字段名随 grammar 版本可能是
// name/key，两者都尝试；再回退到「第一个具名子节点」。
func isAnnotationElementName(node coreast.Node) bool {
	p := node.Parent()
	if p == nil || p.Kind() != "element_value_pair" {
		return false
	}
	for _, field := range []string{"name", "key"} {
		if n := p.ChildByFieldName(field); n != nil {
			return n.Equal(node)
		}
	}
	return p.NamedChildCount() > 0 && p.NamedChild(0).Equal(node)
}

func isMethodRefObjectIdent(node coreast.Node) bool {
	p := node.Parent()
	if p == nil || p.Kind() != "method_reference" {
		return false
	}
	cc := p.ChildCount()
	// 若该方法引用是构造引用（含未命名 "new" token），object 是构造器目标，不跳过。
	for i := 0; i < cc; i++ {
		if p.Child(i).Kind() == "new" {
			return false
		}
	}
	// 定位 :: 之后第一个具名 identifier 子节点（即 name）。
	// 注意跳过 type_arguments/type_identifier 等泛型前缀节点：
	// this::<String>genericMethod 的 :: 后是 type_arguments(<String>) 再 identifier(genericMethod)，
	// 若把 type_arguments 误当 name，会把真正的 name 标识符也判定为 object 而误拦截（回归）。
	for i := 0; i < cc; i++ {
		if p.Child(i).Kind() == "::" {
			for j := i + 1; j < cc; j++ {
				c := p.Child(j)
				if c.Kind() == "type_arguments" || c.Kind() == "type_identifier" || c.Kind() == "scoped_type_identifier" {
					continue
				}
				if c.IsNamed() {
					return !c.Equal(node)
				}
			}
		}
	}
	return false
}

// isUseRel 判定 Use 关系是否成立（排除定义点与调用/引用名称位置）。
func (e *Extractor) isUseRel(node coreast.Node, target *model.CodeElement) bool {
	// 1. 快速定位符号：如果不是变量或字段，直接 pass。
	// 枚举常量也算值引用：`case RED:` / `case RED ->` 与静态导入的裸常量名
	// 解析为 EnumConstant，此前被这里整体丢弃，导致枚举常量依赖边缺失。
	if target == nil || (target.Kind != model.Variable && target.Kind != model.Field && target.Kind != model.EnumConstant) {
		return false
	}

	// 2. 排除定义点：通过父节点的 FieldName 判断
	// 如果当前 identifier 是其父节点的 "name" 字段，说明它是声明，不是使用
	parent := node.Parent()
	if nameNode := parent.ChildByFieldName("name"); nameNode != nil && nameNode.Equal(node) {
		return false
	}

	// 3. 排除特定语法噪声
	switch parent.Kind() {
	case "method_invocation", "method_reference":
		// 如果是方法调用/引用的名称部分，由 call_target 处理
		if nameNode := parent.ChildByFieldName("name"); nameNode != nil && nameNode.Equal(node) {
			return false
		}
	case "field_access":
		// 字段访问的字段名：外部字段/枚举常量由 field_atom 处理，此处排除避免重复；
		// 内部普通字段（CONSTANT 等）仍走 id_atom（field_atom 只放行 EnumConstant/外部符号）。
		if f := parent.ChildByFieldName("field"); f != nil && f.Equal(node) {
			if target.IsFormExternal || target.Kind == model.EnumConstant {
				return false
			}
		}
	case "scoped_identifier", "package_declaration", "import_declaration":
		return false
	case "lambda_expression":
		// 排除 lambda 参数声明：(request) -> request.getPath()
		// 参数声明位置不产 USE，仅接收者使用处产出。
		// 单参数 lambda 的 parameters 字段即 identifier 本身。
		if params := parent.ChildByFieldName("parameters"); params != nil && params.Equal(node) {
			return false
		}
	case "inferred_parameters":
		// 多参数无类型 lambda 的声明：(a, b) -> ...
		// inferred_parameters 仅出现在 lambda 中，其内 identifier 全是参数声明。
		return false
	}

	return true
}

// resolveTypeForElement 解析类型名，优先使用 Binder 已消解的作用域 QN（MethodReturnTypeWithQN），
// 避免短名（如嵌套 Builder）经 FindByShortName 命中错误的同名外层类。
func (e *Extractor) resolveTypeForElement(gc core.GlobalContext, fCtx core.FileContext, elem *model.CodeElement, raw string) *model.CodeElement {
	if elem != nil && elem.Extra != nil {
		if qn, ok := elem.Extra.Mores[constants.MethodReturnTypeWithQN].(string); ok && qn != "" {
			if entry, found := core.FindByQualifiedNameScoped(gc, fCtx, qn); found {
				return entry.Element
			}
		}
	}
	ownerQN := ""
	if elem != nil {
		ownerQN = elem.QualifiedName
	}
	return helper.ResolveTypeNameScoped(gc, fCtx, ownerQN, raw)
}

// extractTypeFromParam 从参数原始文本中提取类型部分（PARAMETER 关系用）。
// 参数名恒为最后一个 token，类型为其前全部内容（含泛型/修饰符），再剥离 final/@ 前缀。
// 修复 BUG-A：StateMachine<A, B> stateMachine 此前取倒数第二个 token 错位成 B>。
func (e *Extractor) extractTypeFromParam(p string) string {
	return helper.ExtractParamType(p)
}
