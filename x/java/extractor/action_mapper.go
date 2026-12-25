package extractor

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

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
