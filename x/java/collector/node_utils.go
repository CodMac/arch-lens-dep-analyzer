package collector

import (
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
	"strings"
)

// statementBodyBlockNode 返回语句容器中承载「语句体」的 block 节点：
// if 的 consequence，其余（for/enhanced-for/while/do/try/catch）的 body。
// 返回 nil 表示语句体不是 block（单条语句），调用方据此决定是否回退。
func statementBodyBlockNode(container coreast.Node) coreast.Node {
	if container == nil {
		return nil
	}
	field := "body"
	if container.Kind() == "if_statement" {
		field = "consequence"
	}
	n := container.ChildByFieldName(field)
	if n != nil && n.Kind() == "block" {
		return n
	}
	return nil
}

func (c *Collector) findNearestBlockParent(node coreast.Node) coreast.Node {
	// for(String s : list)
	if node.Kind() == "enhanced_for_statement" {
		return node
	}

	// 往上查找
	curr := node.Parent()
	for curr != nil {
		k := curr.Kind()
		if k == "for_statement" || k == "enhanced_for_statement" || k == "try_with_resources_statement" ||
			k == "catch_clause" || k == "if_statement" || k == "while_statement" || k == "do_statement" {
			return curr
		}
		// 作用域容器是边界：变量/形参不得越过 lambda、方法引用、方法/构造器/类型声明
		// 被重定位到外层 if/for 块。否则 lambda 形参会从 `lambda$N.param` 被错误
		// 改写为外层 `block$M.param`，多个同名 lambda 形参坍缩成同一 QN。
		if k == "lambda_expression" || k == "method_reference" ||
			k == "method_declaration" || k == "constructor_declaration" ||
			k == "class_declaration" || k == "interface_declaration" ||
			k == "enum_declaration" || k == "record_declaration" ||
			k == "annotation_type_declaration" {
			break
		}
		curr = curr.Parent()
	}
	return nil
}

// =============================================================================
// 辅助工具逻辑 (Helper Utilities)
// =============================================================================

func (c *Collector) extractTypeString(node coreast.Node, src *[]byte) string {
	if node.Kind() == "identifier" {
		return "inferred"
	}
	if tNode := node.ChildByFieldName("type"); tNode != nil {
		// 剥离 type-use 注解：`byte @Nullable []` -> `byte[]`、
		// `com.x.@Nullable Y` -> `com.x.Y`（E1）。
		return helper.NormalizeTypeText(helper.GetNodeContent(tNode, *src))
	}
	if node.Kind() == "spread_parameter" {
		for i := 0; i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			if strings.Contains(child.Kind(), "type") {
				return helper.NormalizeTypeText(helper.GetNodeContent(child, *src)) + "..."
			}
		}
	}
	return "unknown"
}

func (c *Collector) extractParameterTypesOnly(node coreast.Node, src *[]byte) string {
	pNode := node.ChildByFieldName("parameters")
	if pNode == nil {
		return "()"
	}
	var types []string
	for i := 0; i < pNode.NamedChildCount(); i++ {
		child := pNode.NamedChild(i)
		// 跳过注释（tree-sitter 注释作为具名 extra 混入参数列表，否则会被
		// 当成一个参数并让参数 QN 多出 `unknown`）。
		if helper.IsCommentKind(child.Kind()) {
			continue
		}
		// 剥泛型实参但保留数组/变长后缀：`Class<?>[]` -> `Class[]`、`Class<?>...` -> `Class...`。
		// 用 Split("<")[0] 会丢掉 `>` 之后的 `[]`/`...`，把重载压成同一个 QN。
		tStr := helper.StripGenericArgs(c.extractTypeString(child, src))
		types = append(types, strings.TrimSpace(tStr))
	}
	return "(" + strings.Join(types, ",") + ")"
}

func (c *Collector) extractAllVariableNames(node coreast.Node, src *[]byte) []string {
	var names []string
	for i := 0; i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() == "variable_declarator" {
			if nNode := child.ChildByFieldName("name"); nNode != nil {
				names = append(names, helper.GetNodeContent(nNode, *src))
			}
		}
	}
	return names
}

func (c *Collector) resolveMissingName(node coreast.Node, kind model.ElementKind, parentQN string, src *[]byte) string {
	if nNode := node.ChildByFieldName("name"); nNode != nil {
		return helper.GetNodeContent(nNode, *src)
	}
	if kind == model.Method {
		parts := strings.Split(parentQN, ".")
		return parts[len(parts)-1]
	}
	return ""
}
