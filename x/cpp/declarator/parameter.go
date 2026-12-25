package declarator

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// ParamSignature 返回函数参数类型签名 "(int,char*)"。
func ParamSignature(decl coreast.Node, src []byte) string {
	fd := FindFunctionDeclarator(decl)
	if fd == nil {
		return "()" + SignatureQualifier(decl, src)
	}
	pNode := fd.ChildByFieldName("parameters")
	if pNode == nil {
		return "()" + SignatureQualifier(decl, src)
	}
	var types []string
	for i := 0; i < pNode.NamedChildCount(); i++ {
		t := ParamTypeText(pNode.NamedChild(i), src, true)
		if t == "" {
			continue
		}
		types = append(types, t)
	}
	// C++ grammar 把可变参数的 `...` 作为匿名 token（非具名子节点），
	// 需单独补入签名；C grammar 的 variadic_parameter 已是具名节点。
	if HasVariadicToken(pNode) && (len(types) == 0 || types[len(types)-1] != "...") {
		types = append(types, "...")
	}
	// f(void) 等价于无参。
	if len(types) == 1 && types[0] == "void" {
		types = nil
	}
	return "(" + strings.Join(types, ",") + ")" + SignatureQualifier(decl, src)
}

// SignatureQualifier 返回成员函数的 cv/ref 限定符后缀（如 " const"、" const &"）。
// 限定符是 C++ 函数签名的一部分：`int& f(int)` 与 `const int& f(int) const`
// 是不同重载，若不计入 QN 会因 QN+Kind 相同被去重合并。
func SignatureQualifier(decl coreast.Node, src []byte) string {
	fd := FindSignatureCarrier(decl)
	if fd == nil {
		return ""
	}
	var parts []string
	for i := 0; i < fd.ChildCount(); i++ {
		ch := fd.Child(i)
		switch ch.Kind() {
		case "type_qualifier", "ref_qualifier":
			if t := strings.TrimSpace(ch.Utf8Text(src)); t != "" {
				parts = append(parts, t)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

// ParamTypeText 提取参数的类型文本（含 const/指针/引用/数组语义）。
// stripTpl 为 true 时剥离模板实参（用于 QN 签名）；为 false 时保留原文（用于展示）。
func ParamTypeText(p coreast.Node, src []byte, stripTpl bool) string {
	if p == nil {
		return ""
	}
	// 注释是具名节点，会出现在参数列表的 NamedChild 中，但不是参数。
	if p.Kind() == "comment" {
		return ""
	}
	if p.Kind() == "variadic_parameter" {
		return "..."
	}
	norm := NormalizeTypeText
	if stripTpl {
		norm = NormalizeParamType
	}
	// 参数包展开（template <typename... T> void f(T... v)）：
	// variadic_parameter_declaration 的 type 字段是包元素类型，声明器带 `...`。
	// 签名按「包元素类型 + ...」记（T...），与 C 的 `...` 区分。
	if p.Kind() == "variadic_parameter_declaration" {
		t := ""
		if tn := p.ChildByFieldName("type"); tn != nil {
			t = helper.GetNodeContent(tn, src)
		}
		if decl := p.ChildByFieldName("declarator"); decl != nil {
			t += TypeSuffix(decl)
		}
		return norm(t + "...")
	}
	// optional_parameter_declaration 是带默认实参的形参（int b = 2），
	// 与 parameter_declaration 结构一致，但默认值不能进入 QN 签名。
	if p.Kind() != "parameter_declaration" && p.Kind() != "optional_parameter_declaration" {
		return norm(helper.GetNodeContent(p, src))
	}
	var parts []string
	for i := 0; i < p.ChildCount(); i++ {
		ch := p.Child(i)
		if ch.Kind() == "type_qualifier" {
			parts = append(parts, helper.GetNodeContent(ch, src))
		}
	}
	if t := p.ChildByFieldName("type"); t != nil {
		parts = append(parts, helper.GetNodeContent(t, src))
	}
	decl := p.ChildByFieldName("declarator")
	if decl != nil {
		if FindFunctionDeclarator(decl) != nil {
			parts = append(parts, "(*)")
		} else {
			parts = append(parts, TypeSuffix(decl))
		}
	}
	return norm(strings.Join(parts, " "))
}

// TypeSuffix 返回声明器上的指针/引用/数组标记。
func TypeSuffix(decl coreast.Node) string {
	var sb strings.Builder
	for decl != nil {
		switch decl.Kind() {
		case "pointer_declarator", "abstract_pointer_declarator":
			sb.WriteString("*")
			decl = decl.ChildByFieldName("declarator")
		case "reference_declarator", "abstract_reference_declarator":
			// 右值引用（int&&）与左值引用（int&）在 QN 中必须区分。
			if CountChildToken(decl, "&&") > 0 {
				sb.WriteString("&&")
			} else {
				sb.WriteString("&")
			}
			decl = Inner(decl)
		case "array_declarator", "abstract_array_declarator":
			sb.WriteString("[]")
			decl = Inner(decl)
		default:
			return sb.String()
		}
	}
	return sb.String()
}

// HasVariadicToken 判断参数列表中是否出现 `...`。
// tree-sitter-cpp 把可变参数的 `...` 作为匿名 token 子节点（不是 variadic_parameter）。
func HasVariadicToken(params coreast.Node) bool {
	if params == nil {
		return false
	}
	for i := 0; i < params.ChildCount(); i++ {
		if params.Child(i).Kind() == "..." {
			return true
		}
	}
	return false
}

// CountChildToken 统计声明器直接子节点中指定运算符 token 的出现次数。
func CountChildToken(decl coreast.Node, token string) int {
	n := 0
	for i := 0; i < decl.ChildCount(); i++ {
		if decl.Child(i).Kind() == token {
			n++
		}
	}
	return n
}

// functionDeclaratorDeclaresType 判定 function_declarator 的声明符本身不是直接
// 的函数名，而是 `(*f())` 这类括号包裹的指针/函数声明器——即该参数表属于
// 「返回函数指针/函数类型」的内层函数类型，其形参名是类型的一部分。
func functionDeclaratorDeclaresType(fd coreast.Node) bool {
	d := fd.ChildByFieldName("declarator")
	if d == nil {
		return false
	}
	switch d.Kind() {
	case "identifier", "field_identifier", "qualified_identifier",
		"destructor_name", "operator_name", "template_function", "template_method":
		return false
	case "parenthesized_declarator":
		inner := d.NamedChild(0)
		if inner == nil {
			return false
		}
		switch inner.Kind() {
		case "pointer_declarator", "reference_declarator",
			"abstract_pointer_declarator", "abstract_reference_declarator",
			"function_declarator", "abstract_function_declarator":
			return true
		}
		return false
	default:
		// 声明符是指针/引用等包装：函数名在其内部（或无名字），参数表属于
		// 返回的函数类型。
		return true
	}
}

// IsFunctionPointerParameter 判定参数节点是否属于「函数指针类型」的形参列表，
// 而非被声明函数自身的形参。
//
// 例：`void (*fp)(size_t sz);` 的 `sz` 是 fp 的类型签名，不是变量；
// 而 `void g(void (*cb)(int sz));` 的 `cb` 是 g 的真实形参，`sz` 才是类型签名。
// 判据：找到包含该参数的 function_declarator，沿声明器包装上溯到首个
// 声明类节点；function_definition 说明是真实函数形参，field_declaration /
// declaration / parameter_declaration 说明是函数指针类型。
func IsFunctionPointerParameter(node coreast.Node) bool {
	var fd coreast.Node
	for n := node.Parent(); n != nil; n = n.Parent() {
		if n.Kind() == "function_declarator" || n.Kind() == "abstract_function_declarator" {
			fd = n
			break
		}
	}
	if fd == nil {
		return false
	}
	// 该函数声明器的声明符不是直接的函数名（而是 `(*f())` 之类的括号指针），
	// 说明这个参数表属于「返回函数指针/函数类型的函数」的内层函数类型
	// （`void (*f())(int n)` 的 n），是类型的一部分。
	if functionDeclaratorDeclaresType(fd) {
		return true
	}
	cur := fd
	for {
		p := cur.Parent()
		if p == nil {
			return false
		}
		switch p.Kind() {
		case "pointer_declarator", "reference_declarator", "parenthesized_declarator",
			"attributed_declarator", "init_declarator", "array_declarator",
			"abstract_pointer_declarator", "abstract_reference_declarator",
			// 函数类型嵌在类型表达式内部：模板实参、限定名、类型描述符。
			"function_declarator", "abstract_function_declarator",
			"template_type", "template_argument_list", "qualified_identifier",
			"type_descriptor", "sized_type_specifier":
			cur = p
		case "function_definition":
			return false
		case "field_declaration", "declaration", "parameter_declaration",
			"optional_parameter_declaration", "variadic_parameter_declaration",
			// 类型别名（`using X = std::function<void(int n)>` /
			// `typedef void (*F)(int n)`）里的函数类型形参名是类型的一部分，
			// 不是可引用变量。
			"type_definition", "alias_declaration", "using_declaration",
			// 表达式中的类型构造（强制转换 / sizeof / decltype / new）里函数类型的
			// 形参名同样是类型的一部分。
			"cast_expression", "sizeof_expression", "alignof_expression",
			"decltype", "typeof_expression", "new_expression":
			return true
		default:
			return false
		}
	}
}

// ParamName 提取参数名。
func ParamName(p coreast.Node, src []byte) string {
	if p == nil {
		return ""
	}
	switch p.Kind() {
	case "parameter_declaration", "optional_parameter_declaration", "variadic_parameter_declaration":
	default:
		return ""
	}
	name, _ := FullName(p.ChildByFieldName("declarator"), src)
	return name
}
