// Package declarator 是 C/C++ 声明器链的纯语法模型：
// 从 AST 声明节点提取名称、种类、参数、后缀与类型拼写，不做任何符号解析。
//
// 本包不依赖全局上下文/文件上下文，可被 Collector、Enricher、Resolver、
// Extractor、Linker 共同使用；名称到符号的解析属于 symbol_resolver。
package declarator

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// Declarators 返回声明节点中的全部声明器（跳过类型/存储类/限定符/初始化器）。
func Declarators(node coreast.Node) []coreast.Node {
	typeNode := node.ChildByFieldName("type")
	var out []coreast.Node
	// `field_declaration` 的 `= 初始化表达式` 是直接子节点（不像 `declaration`
	// 包在 init_declarator 内），且多个声明器平铺在同一层：
	// `float a = 1, b = 2, *c;` → [a, =, 1, ,, b, =, 2, ,, *c]。
	// 必须在每个 `=` 后跳过初始化表达式，直到顶层 `,`/`;`，再继续收集后续
	// 声明器；否则要么把初始化器当声明器（幻影字段），要么丢掉逗号后的字段。
	if node.Kind() == "field_declaration" {
		expectDecl := true
		for i := 0; i < node.ChildCount(); i++ {
			ch := node.Child(i)
			if ch == nil {
				continue
			}
			if !ch.IsNamed() {
				switch ch.Kind() {
				case "=":
					expectDecl = false
				case ",", ";":
					expectDecl = true
				}
				continue
			}
			if !expectDecl {
				continue
			}
			if typeNode != nil && ch.Equal(typeNode) {
				continue
			}
			switch ch.Kind() {
			case "storage_class_specifier", "type_qualifier", "attribute_declaration",
				"attribute_specifier", "virtual_specifier", "alignas_qualifier", "ms_declspec_modifier":
				continue
			}
			out = append(out, ch)
			expectDecl = false
		}
		return out
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch == nil {
			continue
		}
		if !ch.IsNamed() {
			continue
		}
		if typeNode != nil && ch.Equal(typeNode) {
			continue
		}
		switch ch.Kind() {
		case "storage_class_specifier", "type_qualifier", "attribute_declaration",
			"attribute_specifier", "virtual_specifier", "alignas_qualifier", "ms_declspec_modifier":
			continue
		}
		out = append(out, ch)
	}
	return out
}

// Classify 判定声明器是否为函数形态。
// 函数指针变量（int (*fp)(int)）的 function_declarator 内层为 parenthesized_declarator
// 且括号内无函数声明器，不视为函数；
// 返回函数指针/数组指针的函数（int (*rfp(int))(int) / int (*rap(void))[5]）括号内有
// 函数声明器，仍视为函数。
func Classify(decl coreast.Node, src []byte) (bool, string) {
	if decl == nil {
		return false, ""
	}
	switch decl.Kind() {
	case "function_declarator":
		// `T v(static_cast<U&&>(x));` 中 tree-sitter 会把转换表达式当成参数类型，
		// 解析为函数声明。转换表达式不是合法类型，该声明实为变量构造。
		if HasCastExpressionParameter(decl, src) {
			return false, ""
		}
		inner := decl.ChildByFieldName("declarator")
		if inner != nil && inner.Kind() == "parenthesized_declarator" {
			if FindFunctionDeclaratorInParens(inner) == nil {
				return false, ""
			}
		}
		name, _ := FullName(inner, src)
		return true, name
	case "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator":
		return Classify(Inner(decl), src)
	case "parenthesized_declarator":
		if FindFunctionDeclaratorInParens(decl) == nil {
			return false, ""
		}
		name, _ := FullName(decl, src)
		return true, name
	case "operator_cast":
		// 转换运算符（operator bool / operator int）本身即函数形态。
		name, _ := FullName(decl, src)
		return true, name
	}
	return false, ""
}

// HasCastExpressionParameter 判断函数声明器的参数列表是否含类型转换表达式。
// 形态：parameter_declaration 的类型为 `static_cast<...>` 等（不是合法类型），
// 说明该声明实为 `T v(static_cast<U&&>(x));` 形式的变量构造。
func HasCastExpressionParameter(fd coreast.Node, src []byte) bool {
	pl := fd.ChildByFieldName("parameters")
	if pl == nil {
		return false
	}
	for i := 0; i < pl.NamedChildCount(); i++ {
		p := pl.NamedChild(i)
		if p.Kind() != "parameter_declaration" {
			continue
		}
		t := p.ChildByFieldName("type")
		if t == nil {
			continue
		}
		text := strings.TrimSpace(t.Utf8Text(src))
		for _, kw := range []string{"static_cast", "reinterpret_cast", "const_cast", "dynamic_cast"} {
			if strings.HasPrefix(text, kw) {
				return true
			}
		}
	}
	return false
}

// Inner 返回声明器的内层声明器。
// tree-sitter-cpp 中 pointer_declarator/init_declarator/array_declarator 用 declarator 字段，
// 但 reference_declarator（`D& f()` / `operator=`）没有该字段，内层声明器直接作为命名子节点。
func Inner(decl coreast.Node) coreast.Node {
	if decl == nil {
		return nil
	}
	if d := decl.ChildByFieldName("declarator"); d != nil {
		return d
	}
	for i := 0; i < decl.NamedChildCount(); i++ {
		ch := decl.NamedChild(i)
		switch ch.Kind() {
		case "function_declarator", "pointer_declarator", "reference_declarator",
			"array_declarator", "parenthesized_declarator", "qualified_identifier",
			"identifier", "type_identifier", "field_identifier", "operator_name",
			"destructor_name", "template_function", "attributed_declarator",
			"variadic_declarator":
			return ch
		}
	}
	return nil
}

// FullName 提取声明器的名称（剥指针/引用/数组/函数外层）。
// 第二个返回值为 true 表示名称为限定名（含 ::）。
func FullName(decl coreast.Node, src []byte) (string, bool) {
	if decl == nil {
		return "", false
	}
	switch decl.Kind() {
	case "pointer_declarator", "reference_declarator", "init_declarator",
		"array_declarator", "attributed_declarator", "variadic_declarator",
		"pointer_type_declarator":
		return FullName(Inner(decl), src)
	case "function_declarator":
		return FullName(Inner(decl), src)
	case "parenthesized_declarator":
		for i := 0; i < decl.NamedChildCount(); i++ {
			if n, ok := FullName(decl.NamedChild(i), src); n != "" {
				return n, ok
			}
		}
		return "", false
	case "structured_binding_declarator":
		// 结构化绑定（auto [a, b] = ...）：无单一名称，由 identifyDeclaration 展开。
		return "", false
	case "qualified_identifier":
		// 类外运算符（Holder::operator Target / Holder::operator delete）的 name
		// 是 operator_cast / operator_name，其文本含空格；整体 NormalizeQualified
		// 会去空白拼成 operatorTarget()const / operatordelete，破坏运算符身份。
		// 按 scope/name 结构化拼接，名称部分交给对应分支归一化。
		if name := decl.ChildByFieldName("name"); name != nil &&
			(name.Kind() == "operator_cast" || name.Kind() == "operator_name") {
			n, _ := FullName(name, src)
			if scope := decl.ChildByFieldName("scope"); scope != nil {
				s, _ := FullName(scope, src)
				if s == "" {
					s = NormalizeQualified(helper.GetNodeContent(scope, src))
				}
				return s + helper.QNSep + n, true
			}
			return n, true
		}
		// 成员函数指针（int (Svc::*pm)(void)）的 qualified_identifier 形态为
		// `Svc::*pm`：scope=Svc、name=pointer_type_declarator(*pm)。`*` 是指针语义
		// 而非作用域分隔，被声明实体名是 `pm`，需递归取内层名称，不能整体当限定名。
		if name := decl.ChildByFieldName("name"); name != nil && name.Kind() == "pointer_type_declarator" {
			return FullName(name, src)
		}
		return NormalizeQualified(decl.Utf8Text(src)), true
	case "template_function":
		// 函数模板显式特化（template <> void f<int>(...)）的名称节点：
		// 取 name 字段（f），剥离模板实参。
		return FullName(decl.ChildByFieldName("name"), src)
	case "operator_cast":
		// 转换运算符（operator bool / operator int）：名称由 operator + 目标类型组成。
		// 目标类型若是模板（operator ParamGenerator<T>），按 QN 契约剥离实参。
		// 目标类型后的指针/引用限定符（operator S& / operator S*）也属于运算符身份，
		// 否则二者 QN 相同会被 QN|Kind|Path 去重合并。
		t := ""
		if tn := decl.ChildByFieldName("type"); tn != nil {
			t = NormalizeParamType(helper.GetNodeContent(tn, src))
		}
		t = JoinReturnQualifiers(t, decl, src)
		return NormalizeTypeText("operator " + t), false
	case "operator_name":
		return CanonicalOperator(decl.Utf8Text(src)), false
	case "destructor_name", "field_identifier", "identifier", "type_identifier":
		return strings.TrimSpace(decl.Utf8Text(src)), false
	}
	return "", false
}

// CanonicalOperator 归一化运算符名称的空白：
// `operator ()` → `operator()`、`operator =` → `operator=`。
// C++ 允许 operator 与运算符符号之间任意空白，两种写法是同一个运算符；
// 若 QN 保留原文空白，声明与定义的签名会不一致，导致 ImplLink 丢失。
// 字面运算符（operator new / operator delete）必须保留一个分隔空格，
// 否则会拼成 `operatornew`。
func CanonicalOperator(text string) string {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "operator") {
		return s
	}
	rest := strings.TrimSpace(s[len("operator"):])
	if rest == "" {
		return s
	}
	if c := rest[0]; (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
		return "operator " + rest
	}
	return "operator" + rest
}

// NormalizeDeclaredTypeName 归一化类型定义的名称节点：剥离模板实参。
// 模板特化（template <> struct Box<int>）的 name 是 template_type，其文本含实参；
// QN 契约要求剥离（Box<int> → Box），与类外定义 Box<int>::run 的归一化一致。
func NormalizeDeclaredTypeName(nameNode coreast.Node, src []byte) string {
	if nameNode == nil {
		return ""
	}
	text := helper.GetNodeContent(nameNode, src)
	if nameNode.Kind() == "template_type" {
		if n := nameNode.ChildByFieldName("name"); n != nil {
			text = helper.GetNodeContent(n, src)
		}
	}
	// 类外/跨行定义的嵌套类型名可能跨行（`Outer<T>::\n    Inner`），
	// 先去掉空白再剥离模板实参，否则 QN 段会带换行/缩进，并传染其全部成员。
	for _, sep := range [...]string{" ", "\t", "\n", "\r"} {
		text = strings.ReplaceAll(text, sep, "")
	}
	// 用 KeepSuffix 而非 StripTemplateArgs：后者遇到首个 `<` 即截断，
	// 会把类外定义的模板嵌套类 `Outer<T>::Inner` 截成 `Outer`，丢失 `::Inner`
	// 后缀，导致嵌套类 QN 错误、其成员被挂到外层类。
	return helper.StripTemplateArgsKeepSuffix(text)
}

// NormalizeQualified 归一化限定名文本：去掉空白与各段的模板实参。
// 例：app::Box<int>::run -> app::Box::run
//
// 必须先整体剥离模板实参再按 :: 切分：模板实参内部可能含 ::（如
// Matcher<const std::string&>），先切分会把实参劈成两段，剥离失效。
func NormalizeQualified(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\t", "")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = helper.StripTemplateArgsKeepSuffix(s)
	// 全局作用域限定符 `::Foo` 不是 QN 的一部分（QN 用相对/绝对命名空间前缀表达），
	// 生成代码（protobuf .pb.cc）大量使用 `::ns::Type`，前导 `::` 会产出空首段。
	s = strings.TrimPrefix(s, helper.QNSep)
	return s
}

// IsMethodContext 判定函数是否属于类/结构体方法。
func IsMethodContext(node, decl coreast.Node, src []byte) bool {
	if decl != nil {
		if full, ok := FullName(decl, src); ok && strings.Contains(full, helper.QNSep) {
			return true
		}
	}
	for curr := node.Parent(); curr != nil; curr = curr.Parent() {
		switch curr.Kind() {
		case "friend_declaration":
			// 友元函数是命名空间级函数，不是类成员。
			return false
		case "field_declaration_list":
			p := curr.Parent()
			if p != nil && (p.Kind() == "class_specifier" || p.Kind() == "struct_specifier" || p.Kind() == "union_specifier") {
				return true
			}
		case "function_definition", "translation_unit":
			return false
		}
	}
	return false
}

// EnumNameIsUnderlyingType 判定 enum_specifier 的 name 字段是否其实是
// 「匿名枚举 `enum : T`」的底层类型 T（tree-sitter 对非内置底层类型解析出错时
// 会把 T 填进 name）。依据：enum 关键字到 name 之间出现 `:`。
func EnumNameIsUnderlyingType(node, nameNode coreast.Node, src []byte) bool {
	start, end := node.StartByte(), nameNode.StartByte()
	if end <= start || end > len(src) {
		return false
	}
	for i := start; i < end; i++ {
		if src[i] == ':' {
			return true
		}
	}
	return false
}

// IsTypeReference 判定 struct/class/enum 说明符是否为「类型引用」而非定义。
// 无 body 且父节点为声明/字段/参数/typedef 时是引用（struct Node n; / struct Fwd; 除外）。
func IsTypeReference(node coreast.Node) bool {
	if node.ChildByFieldName("body") != nil {
		return false
	}
	p := node.Parent()
	if p == nil {
		return false
	}
	switch p.Kind() {
	case "translation_unit", "declaration_list":
		// 顶层/命名空间内的前向声明：保留为元素（记 is_declaration）。
		return false
	case "template_declaration":
		// 模板前向声明（template <typename T> class Foo;）：保留为元素。
		// 有 body 的模板定义已在函数开头返回 false。
		return false
	case "field_declaration":
		// 类内 `class Foo;`（无 declarator）是嵌套前向声明，保留为元素；
		// `struct Foo bar;`（有 declarator）才是类型引用。
		if p.ChildByFieldName("declarator") == nil {
			return false
		}
	}
	return true
}

// FindOperatorCast 在声明器链中查找转换运算符节点（operator_cast）。
func FindOperatorCast(decl coreast.Node) coreast.Node {
	for decl != nil {
		switch decl.Kind() {
		case "operator_cast":
			return decl
		case "qualified_identifier":
			decl = decl.ChildByFieldName("name")
		case "function_declarator":
			decl = decl.ChildByFieldName("declarator")
		case "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator":
			decl = Inner(decl)
		default:
			return nil
		}
	}
	return nil
}

// FindSignatureCarrier 定位承载 cv/ref 限定符的声明器节点：
// 普通函数是 function_declarator；转换运算符是 operator_cast 内的
// abstract_function_declarator（类外定义外面还包一层 qualified_identifier）。
func FindSignatureCarrier(decl coreast.Node) coreast.Node {
	for decl != nil {
		switch decl.Kind() {
		case "function_declarator", "abstract_function_declarator":
			return decl
		case "operator_cast":
			decl = decl.ChildByFieldName("declarator")
		case "qualified_identifier":
			decl = decl.ChildByFieldName("name")
		case "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator":
			decl = Inner(decl)
		case "parenthesized_declarator":
			return FindFunctionDeclaratorInParens(decl)
		default:
			return nil
		}
	}
	return nil
}

// FindFunctionDeclarator 沿声明器链找到「被声明实体自身」的 function_declarator。
// 返回函数指针的函数（int (*rfp(int))(int)）外层 function_declarator 描述的是返回类型，
// 需穿透 parenthesized_declarator 找到内层 rfp 的 function_declarator。
func FindFunctionDeclarator(decl coreast.Node) coreast.Node {
	for decl != nil {
		switch decl.Kind() {
		case "function_declarator":
			inner := decl.ChildByFieldName("declarator")
			if inner != nil && inner.Kind() == "parenthesized_declarator" {
				if fd := FindFunctionDeclaratorInParens(inner); fd != nil {
					return fd
				}
			}
			return decl
		case "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator":
			decl = Inner(decl)
		case "parenthesized_declarator":
			return FindFunctionDeclaratorInParens(decl)
		default:
			return nil
		}
	}
	return nil
}

// HasTrailingReturnType 判断声明器链上的函数声明器是否带尾置返回类型。
func HasTrailingReturnType(decl coreast.Node) bool {
	fd := FindFunctionDeclarator(decl)
	if fd == nil {
		return false
	}
	for i := 0; i < fd.NamedChildCount(); i++ {
		if fd.NamedChild(i).Kind() == "trailing_return_type" {
			return true
		}
	}
	return false
}

// FindFunctionDeclaratorInParens 在括号声明器内查找函数声明器（穿透指针/引用/数组）。
func FindFunctionDeclaratorInParens(paren coreast.Node) coreast.Node {
	if paren == nil {
		return nil
	}
	for i := 0; i < paren.NamedChildCount(); i++ {
		if fd := FindFunctionDeclarator(paren.NamedChild(i)); fd != nil {
			return fd
		}
	}
	return nil
}
