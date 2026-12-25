package extractor

import (
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
)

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
