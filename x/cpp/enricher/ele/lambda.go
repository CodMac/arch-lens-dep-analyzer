package ele

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (e *Enricher) enrichLambda(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	// 捕获列表：取 [ ... ] 内原文按逗号切分。
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch.Kind() != "lambda_capture_specifier" {
			continue
		}
		inner := strings.TrimSpace(helper.GetNodeContent(ch, src))
		inner = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(inner, "["), "]"))
		var caps []string
		for _, part := range strings.Split(inner, ",") {
			if p := strings.TrimSpace(part); p != "" {
				caps = append(caps, p)
			}
		}
		if len(caps) > 0 {
			mores[constants.LambdaCaptures] = caps
			for _, p := range caps {
				switch p {
				case "=":
					mores[constants.LambdaCaptureDefault] = "value"
				case "&":
					mores[constants.LambdaCaptureDefault] = "reference"
				}
			}
		}
		break
	}

	fd := findLambdaDeclarator(node)
	// 尾置返回类型（[](...) -> T）：供 auto 变量从 lambda 调用推导静态类型。
	if tr := declarator.TrailingReturnTypeOfDeclarator(fd, src); tr != "" {
		mores[constants.FunctionReturnType] = tr
	}
	if hasChildKindText(node, "type_qualifier", "mutable", src) ||
		hasChildKindText(fd, "type_qualifier", "mutable", src) {
		mores[constants.LambdaIsMutable] = true
	}
	if fd == nil {
		return
	}
	pNode := fd.ChildByFieldName("parameters")
	if pNode == nil {
		return
	}
	generic, variadic := false, declarator.HasVariadicToken(pNode)
	for i := 0; i < pNode.NamedChildCount(); i++ {
		p := pNode.NamedChild(i)
		if p.Kind() == "variadic_parameter_declaration" {
			variadic = true
		}
		if strings.HasPrefix(declarator.ParamTypeText(p, src, false), "auto") {
			generic = true
		}
	}
	if generic {
		mores[constants.LambdaIsGeneric] = true
	}
	if variadic {
		mores[constants.LambdaIsVariadic] = true
	}
}

// findLambdaDeclarator 返回 lambda 的函数声明符（abstract_function_declarator 或 function_declarator）。
func findLambdaDeclarator(node coreast.Node) coreast.Node {
	if node == nil {
		return nil
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		switch ch := node.NamedChild(i); ch.Kind() {
		case "abstract_function_declarator", "function_declarator":
			return ch
		}
	}
	return nil
}

// hasChildKindText 判定节点的直接子节点中是否存在指定 kind 且文本匹配的节点。
func hasChildKindText(node coreast.Node, kind, want string, src []byte) bool {
	if node == nil {
		return false
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() == kind && strings.TrimSpace(helper.GetNodeContent(ch, src)) == want {
			return true
		}
	}
	return false
}

// linkLambdaInitializer 记录「变量初始化为 lambda」的关联 Lambda QN，
// 使 `auto f = [](){...}; f();` 的调用能解析到 Lambda 元素。
func (e *Enricher) linkLambdaInitializer(elem *model.CodeElement, entry *core.DefinitionEntry, fCtx core.FileContext, src []byte) {
	node := entry.Node
	if node == nil {
		return
	}
	var lam coreast.Node
	switch node.Kind() {
	case "declaration":
		// 定位该变量对应的声明器，取其 value 是否为 lambda_expression。
		for _, d := range declarator.Declarators(node) {
			name, _ := declarator.FullName(d, src)
			if name != elem.Name {
				continue
			}
			if d.Kind() == "init_declarator" {
				if v := d.ChildByFieldName("value"); v != nil && v.Kind() == "lambda_expression" {
					lam = v
				}
			}
			break
		}
	case "field_declaration":
		for _, d := range declarator.Declarators(node) {
			name, _ := declarator.FullName(d, src)
			if name != elem.Name {
				continue
			}
			if v := node.ChildByFieldName("default_value"); v != nil && v.Kind() == "lambda_expression" {
				lam = v
			}
			if lam == nil {
				for i := 0; i < node.NamedChildCount(); i++ {
					if ch := node.NamedChild(i); ch.Kind() == "lambda_expression" {
						lam = ch
						break
					}
				}
			}
			break
		}
	}
	if lam == nil {
		return
	}
	key := constants.VariableLambdaQN
	if elem.Kind == model.Field {
		key = constants.FieldLambdaQN
	}
	// 在已收集定义中找位置匹配的 Lambda 元素。
	for _, def := range fCtx.Definitions() {
		if def.Element.Kind != model.Lambda || def.Node == nil {
			continue
		}
		if def.Node.StartByte() == lam.StartByte() && def.Node.EndByte() == lam.EndByte() {
			elem.GetMores()[key] = def.Element.QualifiedName
			return
		}
	}
}

// markTemplateMeta 记录模板特化/实例化元数据：
//   - cpp.template.specializations：主模板元素上聚合其全部特化声明原文
//     （Box 记 ["Box<int>", "Box<T*>"]）
//   - cpp.template.is_specialization：特化声明及其成员标记为来自特化
//   - cpp.template.specialization_args：特化成员的所属特化实参
//     （Box<int> 的成员记 ["int"]、Box<T*> 记 ["T*"]）
//
// QN 仍剥离实参（特化并入主模板元素），故特化声明元素本身会被同 QN 去重；
// 其元数据聚合到已存在的主模板元素上，成员元数据随 specArgs 向下传递。
