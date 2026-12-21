package declarator

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
)

// JoinReturnQualifiers 沿声明器链收集位于函数声明器之外的指针/引用限定符文本。
func JoinReturnQualifiers(base string, decl coreast.Node, src []byte) string {
	var prefix strings.Builder
	for cur := decl; cur != nil; {
		switch cur.Kind() {
		case "function_declarator", "abstract_function_declarator":
			cur = nil
		case "pointer_declarator", "reference_declarator",
			"abstract_pointer_declarator", "abstract_reference_declarator":
			inner := ReturnDeclaratorInner(cur)
			if inner == nil {
				cur = nil
				continue
			}
			prefix.WriteString(ReturnQualifierText(string(src[cur.StartByte():inner.StartByte()])))
			cur = inner
		case "operator_cast":
			cur = ReturnDeclaratorInner(cur)
		case "attributed_declarator", "init_declarator":
			cur = Inner(cur)
		default:
			cur = nil
		}
	}
	return NormalizeTypeText(base + prefix.String())
}

// ReturnQualifierText 从声明器间隙提取指针/引用与 cv 限定符。
// 归一化会把宏调用括号等字节置空，但 Collector 读的是原始源码，间隙里可能
// 残留 `)` 等非类型字符（如 `CJSON_PUBLIC(const char*)` 归一化后间隙为 `*) `）。
// 只保留语义 token（* / & / const / volatile），避免污染完整返回类型。
func ReturnQualifierText(s string) string {
	var toks []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '*' || c == '&':
			toks = append(toks, string(c))
			i++
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			j := i
			for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
				j++
			}
			if w := s[i:j]; w == "const" || w == "volatile" {
				toks = append(toks, w)
			}
			i = j
		default:
			i++
		}
	}
	return strings.Join(toks, " ")
}

// ReturnDeclaratorInner 取声明器的内层声明器，兼容 abstract_*_declarator 与 operator_cast。
func ReturnDeclaratorInner(d coreast.Node) coreast.Node {
	if d == nil {
		return nil
	}
	if x := d.ChildByFieldName("declarator"); x != nil {
		return x
	}
	for i := 0; i < d.NamedChildCount(); i++ {
		switch ch := d.NamedChild(i); ch.Kind() {
		case "function_declarator", "abstract_function_declarator",
			"pointer_declarator", "reference_declarator",
			"abstract_pointer_declarator", "abstract_reference_declarator",
			"parenthesized_declarator", "array_declarator", "attributed_declarator":
			return ch
		}
	}
	return nil
}
