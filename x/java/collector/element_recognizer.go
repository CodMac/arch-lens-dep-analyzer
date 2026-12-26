package collector

import (
	"fmt"
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

func (c *Collector) identifyElements(node coreast.Node, fCtx core.FileContext, parentQN string) ([]*model.CodeElement, model.ElementKind) {
	var kind model.ElementKind
	var names []string
	kindStr := node.Kind()

	switch kindStr {
	case "class_declaration", "record_declaration":
		kind = model.Class
	case "interface_declaration":
		kind = model.Interface
	case "enum_declaration":
		kind = model.Enum
	case "enum_constant":
		kind = model.EnumConstant
	case "annotation_type_declaration":
		kind = model.KAnnotation
	case "annotation_type_element_declaration", "method_declaration", "constructor_declaration":
		kind = model.Method
	case "field_declaration", "constant_declaration":
		// constant_declaration 为接口常量（interface X { String PLAIN = "plain"; }），
		// 隐式 public static final，收集为 Field 供 Type.CONST 静态访问解析。
		kind = model.Field
		names = c.extractAllVariableNames(node, fCtx.SourceBytes())
	case "local_variable_declaration", "formal_parameter", "spread_parameter", "catch_formal_parameter":
		kind = model.Variable
		names = c.extractAllVariableNames(node, fCtx.SourceBytes())
	case "resource":
		// try-with-resources 有两种形态：
		//   1. 声明新变量 `try (BufferedReader br = ...)` -> variable_declarator；
		//   2. 复用既有变量 `try (in)` / `try (in; out)` -> 裸 identifier（无 declarator）。
		// 形态 2 若只取 variable_declarator 会得到空名字，产出 QN 以 "." 结尾的
		// 非法 VARIABLE 元素（多资源时还因全局索引去重而丢失）。此处直接取 identifier。
		kind = model.Variable
		names = c.extractAllVariableNames(node, fCtx.SourceBytes())
		if len(names) == 0 {
			if ident := helper.FindNamedChildOfType(node, "identifier"); ident != nil {
				names = []string{helper.GetNodeContent(ident, *fCtx.SourceBytes())}
			} else {
				// 字段访问形态（try (this.res)）不是声明，不产元素。
				kind = ""
			}
		}
	case "enhanced_for_statement", "instanceof_expression":
		if nameNode := node.ChildByFieldName("name"); nameNode != nil {
			kind = model.Variable
			names = []string{helper.GetNodeContent(nameNode, *fCtx.SourceBytes())}
		}
	case "type_pattern", "record_pattern_component":
		// switch 模式变量（`case RuntimeException e ->`、`case Point(int x, int y) ->`）：
		// 绑定名是节点的最后一个 identifier（类型在前、名字在后，字段未命名）。
		for i := node.NamedChildCount() - 1; i >= 0; i-- {
			if ch := node.NamedChild(i); ch != nil && ch.Kind() == "identifier" {
				kind = model.Variable
				names = []string{helper.GetNodeContent(ch, *fCtx.SourceBytes())}
				break
			}
		}
	case "lambda_expression":
		kind = model.Lambda
		names = []string{"lambda"}
	case "method_reference":
		kind = model.MethodRef
		names = []string{"method_ref"}
	case "static_initializer":
		kind = model.ScopeBlock
		names = []string{"$static"}
	case "identifier":
		if k, n := c.identifyLambdaParameter(node, fCtx); k != "" {
			kind = k
			names = []string{n}
		}
	case "block":
		kind, names = c.identifyBlockType(node)
	case "object_creation_expression":
		if helper.FindNamedChildOfType(node, "class_body") != nil {
			kind = model.AnonymousClass
			names = []string{"anonymousClass"}
		}
	}

	if kind != "" && names == nil {
		names = []string{c.resolveMissingName(node, kind, parentQN, fCtx.SourceBytes())}
	}
	if kind == "" || names == nil {
		return nil, ""
	}

	var elements []*model.CodeElement
	for _, name := range names {
		// 多声明符（`int a = 1, b = 2;` / `String K1 = "x", K2 = "y";`）共用一个
		// 声明节点，但每个字段/变量的位置应是各自的 variable_declarator 区间，
		// 否则按位置回溯 Source 时整段声明都归到第一个名字，初始化器动作被错配
		// 到第一个字段（例如 `LOG_LEVEL_KEY_ = "LOG_LEVEL"` 的 Source 误记为
		// `PREFERENCES_SET_KEY_`）。找不到对应 declarator 时回退整节点区间。
		loc := helper.ExtractLocation(node, fCtx.FilePath())
		if dLoc := c.declaratorLocationByName(node, name, fCtx); dLoc != nil {
			loc = dLoc
		}
		elements = append(elements, &model.CodeElement{
			Kind:         kind,
			Name:         name,
			Path:         fCtx.FilePath(),
			Location:     loc,
			IsFormSource: true,
		})
	}
	return elements, kind
}

// declaratorLocationByName 返回多声明符声明中某个名字对应的 variable_declarator
// 源码区间；节点不含匹配的 declarator 时返回 nil（调用方回退到整声明区间）。
func (c *Collector) declaratorLocationByName(node coreast.Node, name string, fCtx core.FileContext) *model.Location {
	src := *fCtx.SourceBytes()
	for i := 0; i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() != "variable_declarator" {
			continue
		}
		if n := child.ChildByFieldName("name"); n != nil && helper.GetNodeContent(n, src) == name {
			return helper.ExtractLocation(child, fCtx.FilePath())
		}
	}
	return nil
}

func (c *Collector) identifyLambdaParameter(node coreast.Node, fCtx core.FileContext) (model.ElementKind, string) {
	parent := node.Parent()
	if parent == nil {
		return "", ""
	}

	pKind := parent.Kind()
	if pKind == "inferred_parameters" || pKind == "lambda_expression" {
		// 如果是单参数 Lambda (s -> ...)，确保 identifier 是参数位置而非 Body 位置
		if pKind == "lambda_expression" {
			firstChild := parent.NamedChild(0)
			if firstChild == nil || helper.GetNodeContent(firstChild, *fCtx.SourceBytes()) != helper.GetNodeContent(node, *fCtx.SourceBytes()) {
				return "", ""
			}
		}

		return model.Variable, helper.GetNodeContent(node, *fCtx.SourceBytes())
	}
	return "", ""
}

func (c *Collector) identifyBlockType(node coreast.Node) (model.ElementKind, []string) {
	parent := node.Parent()
	if parent == nil {
		return "", nil
	}

	pKind := parent.Kind()
	if pKind == "class_body" {
		return model.ScopeBlock, []string{"$instance"}
	}

	// 排除已经拥有作用域名称的块，防止 QN 冗余
	if pKind == "method_declaration" ||
		pKind == "constructor_declaration" ||
		pKind == "static_initializer" ||
		pKind == "lambda_expression" ||
		pKind == "method_reference" {
		return "", nil
	}

	return model.ScopeBlock, []string{"block"}
}

func (c *Collector) applyUniqueQN(elem *model.CodeElement, node coreast.Node, parentQN string, occurrences map[string]int, src *[]byte) {
	identity := elem.Name
	params := ""
	if elem.Kind == model.Method && (node.Kind() == "method_declaration" || node.Kind() == "constructor_declaration" || node.Kind() == "annotation_type_element_declaration") {
		params = c.extractParameterTypesOnly(node, src)
		identity += params
	}

	if elem.Kind == model.AnonymousClass || elem.Kind == model.Lambda || elem.Kind == model.ScopeBlock || elem.Kind == model.MethodRef {
		occurrences[elem.Name]++
		identity = fmt.Sprintf("%s$%d", elem.Name, occurrences[elem.Name])
	} else {
		occurrences[identity]++
		if occurrences[identity] > 1 {
			// 序号必须插在参数列表之前：`名$N(参数)`。
			// 若拼在末尾（`名(参数)$N`）会破坏 QN 契约「括号是参数签名、QN 以 ) 结尾」，
			// 并被 CallEnricher 误判为「缺参数列表」再补一个 `()`（`名(参数)$N()`）。
			identity = fmt.Sprintf("%s$%d%s", elem.Name, occurrences[identity], params)
		}
	}
	elem.QualifiedName = c.resolver.BuildQualifiedName(parentQN, identity)
}
