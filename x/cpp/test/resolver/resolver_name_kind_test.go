package resolver_test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestResolverCppTypeKindOverNamespace 回归：存在与真实类型同名的全局命名空间时，
// 类型位置的解析不得退化为 NAMESPACE。
//   - `new Foo` 的 CREATE 目标必须是类型（CLASS），不能是同名 namespace Foo；
//   - 模板参数位置 `throw Exception()` 中的 Exception 是模板变量，不产依赖（nil），
//     不能退化为 Catch::Matchers::Exception 命名空间。
func TestResolverCppTypeKindOverNamespace(t *testing.T) {
	gc, path := cppResolveGroup(t, "resolver/cpp/name_kind_precedence", "foo.cpp")
	fc := cppFileContext(t, gc, path)
	root, content := cppParse(t, fc)

	// new Foo：取 new_expression 的 type 子节点（handleNew 的解析入口）。
	newNode := cppFindNodeKind(t, root, content, "new_expression", "new Foo")
	create := gc.Resolver().ResolveAction(gc, fc, newNode.ChildByFieldName("type"), model.Create)
	if create == nil {
		t.Fatalf("ResolveAction(Create) for `new Foo` returned nil")
	}
	if create.Kind == model.Namespace {
		t.Errorf("CREATE target for `new Foo` resolved to NAMESPACE %q, want a type", create.QualifiedName)
	}
	if create.Kind != model.Class {
		t.Errorf("CREATE target kind = %s, want CLASS (QN=%q)", create.Kind, create.QualifiedName)
	}

	// throw Exception()：Exception 是模板参数，应返回 nil（不产依赖）。
	throwCall := cppFindNodeKind(t, root, content, "call_expression", "Exception()")
	if target := gc.Resolver().ResolveAction(gc, fc, throwCall, model.Throw); target != nil {
		t.Errorf("THROW target for template-param `Exception()` = %q (kind=%s), want nil",
			target.QualifiedName, target.Kind)
	}
}
