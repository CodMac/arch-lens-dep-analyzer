package collector_test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestCollectorCppMisparsedNamespace 回归：裸函数式宏调用语句紧跟 `namespace X {`
// 时，tree-sitter 会把整段误解析成 function_definition（宏名作返回类型、
// `namespace` 关键字作函数名、真实命名空间名落进 ERROR）。`namespace` 是保留
// 关键字，不可能作函数名，必须还原为命名空间元素，其成员归属正确 QN。
func TestCollectorCppMisparsedNamespace(t *testing.T) {
	fc, _ := collectFromSourceDir(t, "collector/cpp/misparsed_namespace")

	// 命名命名空间 + 成员。
	if findQN(fc, "Http2", model.Namespace) == nil {
		t.Errorf("NAMESPACE Http2 missing (misparsed macro+namespace not recovered)")
	}
	if findQN(fc, "Http2::value", model.Variable) == nil {
		t.Errorf("VARIABLE Http2::value missing")
	}
	// 匿名命名空间。
	if findQN(fc, "$anon", model.Namespace) == nil {
		t.Errorf("anonymous NAMESPACE missing")
	}
	if findQN(fc, "$anon::anon_value", model.Variable) == nil {
		t.Errorf("VARIABLE $anon::anon_value missing")
	}
	// 命名空间体内的宏+namespace：inner 应归属 outer。
	if findQN(fc, "outer", model.Namespace) == nil {
		t.Errorf("NAMESPACE outer missing")
	}
	if findQN(fc, "outer::inner", model.Namespace) == nil {
		t.Errorf("NAMESPACE outer::inner missing (nested macro+namespace not recovered)")
	}
	if findQN(fc, "outer::inner::deep", model.Variable) == nil {
		t.Errorf("VARIABLE outer::inner::deep missing")
	}
	// 不得再产出伪函数元素 `namespace()`。
	if e := firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.Function && def.Element.Name == "namespace"
	}); e != nil {
		t.Errorf("phantom FUNCTION named `namespace` still produced: %s", e.QualifiedName)
	}
}

// TestCollectorCppNestedInlineNamespace 回归：C++20 `namespace A::inline B`
// 中的 `inline` 是修饰关键字，不能进入名字段，否则产出含空格的非法 QN。
func TestCollectorCppNestedInlineNamespace(t *testing.T) {
	fc, _ := collectFromSourceDir(t, "collector/cpp/nested_inline_namespace")

	for _, qn := range []string{"Qt_", "Qt_::A", "Qt_::A::B", "Qt_::A::B::C"} {
		if findQN(fc, qn, model.Namespace) == nil {
			t.Errorf("NAMESPACE %q missing", qn)
		}
	}
	if e := firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.Namespace && containsSpace(def.Element.QualifiedName)
	}); e != nil {
		t.Errorf("namespace QN contains space: %q", e.QualifiedName)
	}
}

func containsSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			return true
		}
	}
	return false
}
