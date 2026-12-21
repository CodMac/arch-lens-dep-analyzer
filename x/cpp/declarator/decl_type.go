package declarator

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func DeclTypeText(node coreast.Node, name string, src []byte) string {
	base := DeclaredBaseType(node, src)
	d := FindDeclaratorByName(node, name, src)
	if d == nil {
		return base
	}
	// 带初始化器的声明器（int x = 0）文本含 "= 0"，只取真正的声明器部分。
	if d.Kind() == "init_declarator" {
		if inner := d.ChildByFieldName("declarator"); inner != nil {
			d = inner
		}
	}
	// most vexing parse（T x(Y(a));）：声明器是函数形态，但实为变量构造，
	// 完整声明类型只取基类型，不含 "(Y(a))" 初始化器文本。
	if _, _, vexing := helper.VexingInit(d, src); vexing {
		return base
	}
	nn := NameNode(d)
	if nn == nil {
		return base
	}
	start, end := d.StartByte(), d.EndByte()
	if start < 0 || end < start || end > len(src) {
		return base
	}
	ns, ne := nn.StartByte(), nn.EndByte()
	if ns < start || ne > end || ns > ne {
		return base
	}
	// 类外定义 `T S::x = ...` 的声明器含限定作用域 `S::`，它不是类型的一部分：
	// 只保留限定名之前的指针/引用限定符与名称之后的数组/参数列表。
	prefixEnd := ns
	if q := QualifiedDeclaratorNode(d, nn); q != nil {
		qs, qe := q.StartByte(), q.EndByte()
		// 限定名节点必须落在声明器内，且不晚于名称；否则忽略（多树遍历下
		// 节点可能来自不同语法树，父链回溯会命中无关节点）。
		if qs >= start && qe <= end && qs <= ns {
			prefixEnd = qs
		}
	}
	if prefixEnd < start || prefixEnd > end {
		return base
	}
	// 去掉声明器中的变量名，保留指针/引用/数组/参数列表等限定符。
	cleaned := strings.TrimSpace(string(src[start:prefixEnd]) + string(src[ne:end]))
	if cleaned == "" {
		return base
	}
	if strings.HasPrefix(cleaned, "(") {
		// 函数指针：`void` + `(*)(int)`。
		return strings.TrimSpace(base + " " + cleaned)
	}
	return strings.TrimSpace(base + cleaned)
}

// QualifiedDeclaratorNode 返回声明器内包裹被声明名的 qualified_identifier 节点
// （`S::x` / `Box<int>::x`），用于在完整声明类型中剔除限定作用域。
func QualifiedDeclaratorNode(d, nameNode coreast.Node) coreast.Node {
	if d != nil && d.Kind() == "qualified_identifier" && !IsMemberPointerQualified(d) {
		return d
	}
	for n := nameNode.Parent(); n != nil && !n.Equal(d); n = n.Parent() {
		if n.Kind() == "qualified_identifier" && !IsMemberPointerQualified(n) {
			// 只接受声明器内部的限定名；父链回溯若越过 d（多树节点身份不一致）
			// 可能命中声明器之外的节点，必须丢弃。
			if d != nil && (n.StartByte() < d.StartByte() || n.EndByte() > d.EndByte()) {
				return nil
			}
			return n
		}
	}
	return nil
}

// IsMemberPointerQualified 判定 qualified_identifier 是否为成员指针形态
// （`Svc::*pm`：name 是 pointer_type_declarator）。此时 `Svc::` 属于类型
// （`int (Svc::*)(void)`），不是被声明名的限定作用域，不能从 decl_type 中剔除。
func IsMemberPointerQualified(q coreast.Node) bool {
	n := q.ChildByFieldName("name")
	return n != nil && n.Kind() == "pointer_type_declarator"
}

// ReturnDeclTypeText 构造函数/方法的完整返回类型：基类型 + 声明器中位于函数名之外的
// 指针/引用限定符（含 cv）。例：`Operated& operator+=` -> "Operated&"、
// `const char* f()` -> "const char*"、`S&& f()` -> "S&&"。
// 转换运算符无 type 字段，目标类型与限定符在 operator_cast 内。
func ReturnDeclTypeText(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	decl := node.ChildByFieldName("declarator")
	// 尾置返回类型（auto f() -> T）：语义返回类型是 `->` 后的类型，而非占位符 auto。
	if tr := TrailingReturnTypeText(decl, src); tr != "" {
		return tr
	}
	if oc := FindOperatorCast(decl); oc != nil {
		base := ""
		if t := oc.ChildByFieldName("type"); t != nil {
			base = NormalizeTypeText(helper.GetNodeContent(t, src))
		}
		return JoinReturnQualifiers(base, oc, src)
	}
	return JoinReturnQualifiers(DeclaredBaseType(node, src), decl, src)
}

// TrailingReturnTypeText 提取尾置返回类型（`auto f() -> T` 中的 T）。
// 无尾置返回类型时返回空串。
func TrailingReturnTypeText(decl coreast.Node, src []byte) string {
	return TrailingReturnTypeOfDeclarator(FindFunctionDeclarator(decl), src)
}

// TrailingReturnTypeOfDeclarator 从函数声明符提取尾置返回类型。
func TrailingReturnTypeOfDeclarator(fd coreast.Node, src []byte) string {
	if fd == nil {
		return ""
	}
	for i := 0; i < fd.NamedChildCount(); i++ {
		ch := fd.NamedChild(i)
		if ch.Kind() != "trailing_return_type" {
			continue
		}
		if td := ch.ChildByFieldName("type"); td != nil {
			return NormalizeTypeText(helper.GetNodeContent(td, src))
		}
		for j := 0; j < ch.NamedChildCount(); j++ {
			if td := ch.NamedChild(j); td.Kind() == "type_descriptor" {
				return NormalizeTypeText(helper.GetNodeContent(td, src))
			}
		}
	}
	return ""
}

// DeclaredBaseType 返回声明节点的类型说明符文本，前置 cv 限定符（const/volatile）。
func DeclaredBaseType(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	base := ""
	if t := node.ChildByFieldName("type"); t != nil {
		base = NormalizeTypeText(helper.GetNodeContent(t, src))
	}
	var quals []string
	for i := 0; i < node.ChildCount(); i++ {
		if ch := node.Child(i); ch.Kind() == "type_qualifier" {
			q := strings.TrimSpace(ch.Utf8Text(src))
			// constexpr/consteval/constinit 是声明说明符而非类型限定符，
			// tree-sitter 将其归入 type_qualifier，不能进入类型文本。
			if q == "" || IsNonTypeQualifier(q) {
				continue
			}
			quals = append(quals, q)
		}
	}
	if len(quals) > 0 {
		base = strings.Join(quals, " ") + " " + base
	}
	return strings.TrimSpace(base)
}

// IsNonTypeQualifier 判定 tree-sitter 归入 type_qualifier 但语义上不属于类型的说明符。
func IsNonTypeQualifier(q string) bool {
	switch q {
	case "constexpr", "consteval", "constinit":
		return true
	}
	return false
}

// FindDeclaratorByName 在声明节点中查找名称匹配的声明器（多声明器场景）。
func FindDeclaratorByName(node coreast.Node, name string, src []byte) coreast.Node {
	for _, d := range Declarators(node) {
		if nn := NameNode(d); nn != nil &&
			strings.TrimSpace(nn.Utf8Text(src)) == name {
			return d
		}
	}
	return nil
}

// NameNode 沿声明器链找到被声明实体自身的名称节点。
func NameNode(d coreast.Node) coreast.Node {
	for d != nil {
		switch d.Kind() {
		case "identifier", "field_identifier", "operator_name", "destructor_name", "type_identifier":
			return d
		case "qualified_identifier":
			d = d.ChildByFieldName("name")
		case "function_declarator":
			d = d.ChildByFieldName("declarator")
		case "pointer_declarator", "reference_declarator", "init_declarator",
			"array_declarator", "attributed_declarator", "pointer_type_declarator":
			d = Inner(d)
		case "parenthesized_declarator":
			if d.NamedChildCount() == 0 {
				return nil
			}
			d = d.NamedChild(0)
		case "variadic_declarator":
			if d.NamedChildCount() == 0 {
				return nil
			}
			d = d.NamedChild(0)
		default:
			return nil
		}
	}
	return nil
}

// HasInitializer 判断声明节点是否含初始化器（`int x = 0;`）。
func HasInitializer(node coreast.Node) bool {
	for _, d := range Declarators(node) {
		if d.Kind() == "init_declarator" {
			return true
		}
	}
	return false
}
