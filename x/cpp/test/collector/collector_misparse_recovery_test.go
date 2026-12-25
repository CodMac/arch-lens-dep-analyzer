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

// TestCollectorCppLeadingDecoratorBeforeDecl 回归：装饰行（裸宏调用/对象式宏/
// @指令）紧跟任意声明关键字、访问说明符、析构/运算符声明器时，tree-sitter 会把
// 关键字/说明符当成元素名、真实名塞进 ERROR、类体当函数体，甚至丢失析构函数。
// 归一化后应得到正确的 namespace/class/struct/union/enum/template/typedef/using/
// extern/static/constexpr/inline/thread_local/析构/运算符元素，且不产以关键字或
// 访问说明符命名的幻影元素。
func TestCollectorCppLeadingDecoratorBeforeDecl(t *testing.T) {
	fc, _ := collectFromSourceDir(t, "collector/cpp/leading_decorator_before_decl")

	want := []struct {
		qn   string
		kind model.ElementKind
	}{
		{"N0", model.Namespace}, {"N0::a", model.Variable},
		{"C1", model.Class}, {"C1::a", model.Field}, {"C1::f()", model.MethodDecl},
		{"S2", model.Struct}, {"S2::b", model.Field},
		{"U3", model.Struct}, {"U3::i", model.Field},
		{"E4", model.Enum}, {"E4::X", model.EnumConstant}, {"E4::Y", model.EnumConstant},
		{"tf(T)", model.Function},
		{"MyInt", model.Type}, {"AliasT", model.Type},
		{"cfun()", model.FunctionDecl},
		{"OcNs", model.Namespace}, {"OcNs::q", model.Variable},
		// 文件作用域其余声明关键字。
		{"static_var", model.Variable},
		{"constexpr_var", model.Variable},
		{"inline_fun()", model.Function},
		{"tls_var", model.Variable},
		// 类体内对象式宏紧跟 virtual（且 explicit 构造声明不被误清）。
		{"VC4", model.Class}, {"VC4::vf4()", model.MethodDecl}, {"VC4::VC4(int)", model.MethodDecl},
		// 装饰行紧跟访问说明符：Q_OBJECT 类宏被置空，成员正确归属。
		{"AC5", model.Class}, {"AC5::af5()", model.MethodDecl}, {"AC5::av5", model.Field},
		// 装饰行紧跟析构/运算符声明器：不置空会丢析构、运算符名退化。
		{"OP6", model.Class}, {"OP6::~OP6()", model.MethodDecl},
		{"OP6::operator=(const OP6&)", model.MethodDecl}, {"OP6::operator int() const", model.MethodDecl},
	}
	for _, w := range want {
		if findQN(fc, w.qn, w.kind) == nil {
			t.Errorf("%s %q missing", w.kind, w.qn)
		}
	}
	// 关键字不得被当作元素名（幻影）。
	reserved := map[string]bool{
		"namespace": true, "class": true, "struct": true, "union": true,
		"enum": true, "template": true, "typedef": true, "using": true,
		"extern": true, "static": true,
		// 访问说明符不得成为幻影字段名（`Q_OBJECT\npublic:` 误解析）。
		"public": true, "private": true, "protected": true,
	}
	for _, def := range fc.Definitions() {
		if def.Element != nil && reserved[def.Element.Name] {
			t.Errorf("phantom element named by keyword %q: %s %q",
				def.Element.Name, def.Element.Kind, def.Element.QualifiedName)
		}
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

// TestCollectorCppFunctionNamePlaceholderMacro 回归：函数名占位宏
// `auto TEST_METHOD_(with_continue) {` 归一化后把实参搬到宏名原位置（非空白
// 改写）。若 Collector 仍按 AST 字节区间从「原始源码」取文本，会读到宏调用片段
// （`TEST_METHOD_(with`）而非真实函数名。须借助合成区间覆盖原文，得到 `with_continue`。
func TestCollectorCppFunctionNamePlaceholderMacro(t *testing.T) {
	fc, _ := collectFromSourceDir(t, "preproc/macro_function_name_placeholder")

	if findQN(fc, "demo::with_continue()", model.Method) == nil {
		t.Errorf("METHOD demo::with_continue() missing (function-name placeholder misread from original source)")
	}
	if e := firstElement(fc, func(def *core.DefinitionEntry) bool {
		// 宏定义本身产出的 MACRO 元素名为 `TEST_METHOD_`（合法）；缺陷表现为
		// 引用点被读成 `TEST_METHOD_(...` 片段，故仅匹配带左括号的形态。
		return def.Element.Kind != model.Macro && containsSubstr(def.Element.Name, "TEST_METHOD_(")
	}); e != nil {
		t.Errorf("element named from raw macro call fragment: %q (%s)", e.Name, e.QualifiedName)
	}
}

func containsSubstr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func containsSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			return true
		}
	}
	return false
}
