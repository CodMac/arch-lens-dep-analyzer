package ele

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (e *Enricher) enrichStruct(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	if node.Kind() == "union_specifier" {
		mores[constants.StructIsUnion] = true
	}
	if node.ChildByFieldName("body") == nil {
		mores[constants.StructIsDeclaration] = true
		mores[constants.IsDeclaration] = true
	}
	// struct 同样可继承（struct D : public B），基类记录规则与 class 一致。
	supers, specs := collectBaseClasses(node, src)
	if len(supers) > 0 {
		mores[constants.ClassSuperClass] = supers
	}
	if len(specs) > 0 {
		mores[constants.ClassBaseSpec] = specs
	}
	if hasVirtualSpecifier(node, src, "final") {
		mores[constants.ClassIsFinal] = true
	}
}

func (e *Enricher) enrichClass(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	if node.ChildByFieldName("body") == nil {
		mores[constants.ClassIsDeclaration] = true
		mores[constants.IsDeclaration] = true
	}
	supers, specs := collectBaseClasses(node, src)
	if len(supers) > 0 {
		mores[constants.ClassSuperClass] = supers
	}
	if len(specs) > 0 {
		mores[constants.ClassBaseSpec] = specs
	}
	if hasVirtualSpecifier(node, src, "final") {
		mores[constants.ClassIsFinal] = true
	}
}

// collectBaseClasses 提取 base_class_clause 中的基类名与基类声明原文。
// 基类名保留原文（可能相对当前命名空间），由 Extractor 结合全局上下文解析；
// 基类声明原文按逗号分隔，保留 access/virtual（如 "virtual public BaseA"）。
func collectBaseClasses(node coreast.Node, src []byte) (names, specs []string) {
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch.Kind() != "base_class_clause" {
			continue
		}
		var parts []string
		flush := func() {
			if len(parts) == 0 {
				return
			}
			if spec := declarator.NormalizeTypeText(strings.Join(parts, " ")); spec != "" {
				specs = append(specs, spec)
			}
			parts = nil
		}
		for j := 0; j < ch.ChildCount(); j++ {
			b := ch.Child(j)
			switch b.Kind() {
			case ",":
				flush()
			case ":":
				// 冒号不是基类声明的一部分。
			case "qualified_identifier", "type_identifier", "template_type":
				names = append(names, declarator.NormalizeTypeText(helper.GetNodeContent(b, src)))
				parts = append(parts, strings.TrimSpace(helper.GetNodeContent(b, src)))
			default:
				parts = append(parts, strings.TrimSpace(helper.GetNodeContent(b, src)))
			}
		}
		flush()
	}
	return names, specs
}

// hasVirtualSpecifier 判定类声明是否带指定 virtual_specifier（如类级 final）。
func hasVirtualSpecifier(node coreast.Node, src []byte, want string) bool {
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() == "virtual_specifier" && strings.TrimSpace(helper.GetNodeContent(ch, src)) == want {
			return true
		}
	}
	return false
}

func (e *Enricher) enrichType(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	switch node.Kind() {
	case "type_definition":
		if t := node.ChildByFieldName("type"); t != nil {
			underlying := declarator.NormalizeTypeText(helper.GetNodeContent(t, src))
			// 多声明器时各别名的指针/数组修饰不同：typedef int TI, *PTI;
			for _, d := range declarator.Declarators(node) {
				name, _ := declarator.FullName(d, src)
				if name != elem.Name {
					continue
				}
				// 函数指针别名需要保留完整形态：typedef void (*cb_t)(int)
				// 的底层是 `void (*)(int)`，不能退化为 `void`。
				if declarator.FindFunctionDeclarator(d) != nil {
					underlying = declarator.DeclTypeText(node, elem.Name, src)
				} else {
					underlying += declarator.TypeSuffix(d)
				}
				break
			}
			mores[constants.TypeUnderlying] = underlying
		}
	case "alias_declaration":
		if t := node.ChildByFieldName("type"); t != nil {
			raw := helper.GetNodeContent(t, src)
			// type_descriptor 的文本含内部类型，直接使用即可。
			mores[constants.TypeUnderlying] = declarator.NormalizeTypeText(raw)
		}
	case "concept_definition":
		// 约束表达式（`= ` 之后到 `;` 之前）记入 underlying，供展示/审计。
		if v := node.ChildByFieldName("value"); v != nil {
			mores[constants.TypeUnderlying] = declarator.NormalizeTypeText(helper.GetNodeContent(v, src))
		} else {
			for i := 0; i < node.NamedChildCount(); i++ {
				ch := node.NamedChild(i)
				if ch == nil || ch.Kind() == "identifier" {
					continue
				}
				mores[constants.TypeUnderlying] = declarator.NormalizeTypeText(helper.GetNodeContent(ch, src))
				break
			}
		}
	}
}

func (e *Enricher) enrichEnum(elem *model.CodeElement, node coreast.Node, src []byte) {
	text := node.Utf8Text(src)
	if strings.Contains(text, "enum class") || strings.Contains(text, "enum struct") {
		elem.GetMores()[constants.EnumIsScoped] = true
	}
	// 底层类型（enum E : int）：`:` 之后的类型说明符。
	if u := enumUnderlyingType(node, src); u != "" {
		elem.GetMores()[constants.EnumUnderlying] = u
	}
	// 前向声明（enum Tagged;）无 body，无枚举常量。
	if node.ChildByFieldName("body") == nil {
		elem.GetMores()[constants.IsDeclaration] = true
		elem.GetMores()[constants.EnumIsDeclaration] = true
	}
}

// enumUnderlyingType 提取 enum_specifier 中 `:` 之后的底层类型文本（无则空）。
func enumUnderlyingType(node coreast.Node, src []byte) string {
	seenColon := false
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() == ":" {
			seenColon = true
			continue
		}
		if !seenColon {
			continue
		}
		switch ch.Kind() {
		case "sized_type_specifier", "primitive_type", "type_identifier", "qualified_identifier":
			return declarator.NormalizeTypeText(helper.GetNodeContent(ch, src))
		case "enumerator_list":
			return ""
		}
	}
	return ""
}

// enumConstantValue 提取枚举常量的显式值表达式原文（`=` 之后，无则空）。
func enumConstantValue(node coreast.Node, src []byte) string {
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() != "=" {
			continue
		}
		start, end := ch.EndByte(), node.EndByte()
		if start < 0 || end > len(src) || start >= end {
			return ""
		}
		return strings.TrimSpace(string(src[start:end]))
	}
	return ""
}

// countEffectiveLOC 计算有效代码行数（排除空行与纯注释行）。
// 简化处理：不处理块注释内的代码行，与 Java 版语义对齐（Java 版移除块注释后再统计）。
