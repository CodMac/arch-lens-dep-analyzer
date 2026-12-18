package test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	_ "github.com/CodMac/arch-lens-dep-analyzer/x/cpp" // 注册 C/C++ 实现
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
)

// TestCollectorCppAttributeSpecifierParses 回归 D1：`__attribute__((unused))`
// 出现在函数声明之后或变量声明之后时，应被当作内置属性宏整段置空，语法可解析、
// 不产生 ERROR。
func TestCollectorCppAttributeSpecifierParses(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_attr.cpp": "void f(void) __attribute__((unused));\n" +
			"int x __attribute__((unused));\n",
	}, "case_attr.cpp")

	assertNoParseError(t, sf)
	if firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.FunctionDecl && def.Element.Name == "f"
	}) == nil {
		t.Errorf("FUNCTION_DECL f not collected after __attribute__ blanking")
	}
}

// TestCollectorCppPriFormatMacroParses 回归 D2：`printf("%" PRId64, x)` 中的
// PRI* 格式化串拼接宏置空后仍为合法字符串字面量，语法可解析、不产生 ERROR。
func TestCollectorCppPriFormatMacroParses(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_pri.cpp": "void h(long v) { printf(\"%\" PRId64, v); }\n",
	}, "case_pri.cpp")

	assertNoParseError(t, sf)
	if firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.Function && def.Element.Name == "h"
	}) == nil {
		t.Errorf("function h not collected after PRId64 blanking")
	}
}

// TestCollectorCppBeginEndDeclsParses 回归 D3：`__BEGIN_DECLS ... __END_DECLS`
// 包裹的声明成对置空后按普通声明解析，语法可解析、不产生 ERROR。
func TestCollectorCppBeginEndDeclsParses(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_decls.cpp": "__BEGIN_DECLS\nvoid g(void);\n__END_DECLS\n",
	}, "case_decls.cpp")

	assertNoParseError(t, sf)
	if firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.FunctionDecl && def.Element.Name == "g"
	}) == nil {
		t.Errorf("FUNCTION_DECL g not collected after __BEGIN_DECLS/__END_DECLS blanking")
	}
}

// collectFromSource 把给定的（多）文件写入临时目录，构建跨文件宏表后解析
// mainFile 并收集其定义，复刻引擎 Prepare → ParseFile → CollectDefinitions 路径。
// 用于以「真实源码 + 真实解析器」验证解析/收集层回归，避免依赖 testdata 目录。
func collectFromSource(t *testing.T, files map[string]string, mainFile string) (core.FileContext, coreast.SourceFile) {
	t.Helper()
	dir := t.TempDir()

	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	paths := make([]string, 0, len(names))
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte(files[n]), 0644); err != nil {
			t.Fatalf("write %s: %v", n, err)
		}
		paths = append(paths, p)
	}

	impl, err := core.Get(core.LangCPP)
	if err != nil {
		t.Fatalf("get cpp impl: %v", err)
	}
	preparer, ok := impl.Parser.(core.ParsePreparer)
	if !ok {
		t.Fatal("cpp parser does not implement core.ParsePreparer")
	}
	prep, err := preparer.Prepare(dir, paths)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}

	parser := impl.Parser.NewParser()
	if consumer, ok := parser.(core.ParsePreparationConsumer); ok {
		// 宏表必须在 ParseFile 之前注入。
		consumer.SetParsePreparation(prep)
	}
	sf, err := parser.ParseFile(filepath.Join(dir, mainFile))
	parser.Close()
	if err != nil {
		t.Fatalf("parse %s: %v", mainFile, err)
	}

	fc, err := impl.Collector.CollectDefinitions(sf)
	if err != nil {
		t.Fatalf("collect %s: %v", mainFile, err)
	}
	return fc, sf
}

// assertNoParseError 遍历语法树，断言不存在 ERROR 节点（修复的回归判据）。
func assertNoParseError(t *testing.T, sf coreast.SourceFile) {
	t.Helper()
	var walk func(n coreast.Node)
	walk = func(n coreast.Node) {
		if n == nil {
			return
		}
		if n.IsError() {
			t.Errorf("unexpected parse ERROR at line %d: %q",
				n.StartPoint().Row+1, n.Utf8Text(sf.Content()))
			return
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(sf.Root())
}

// firstElement 返回首个满足谓词的元素。
func firstElement(fc core.FileContext, pred func(def *core.DefinitionEntry) bool) *model.CodeElement {
	for _, def := range fc.Definitions() {
		if def.Element != nil && pred(def) {
			return def.Element
		}
	}
	return nil
}

// hasTypeNamed 判断是否存在名为 name 的类型元素（CLASS / STRUCT）。
func hasTypeNamed(fc core.FileContext, name string) bool {
	return firstElement(fc, func(def *core.DefinitionEntry) bool {
		k := def.Element.Kind
		return (k == model.Class || k == model.Struct) && def.Element.Name == name
	}) != nil
}

// hasMemberNamed 判断 parentQN 下是否存在名为 name 的成员元素。
func hasMemberNamed(fc core.FileContext, parentQN, name string) bool {
	return firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.ParentQN == parentQN && def.Element.Name == name
	}) != nil
}

// findQN 返回指定 QualifiedName + Kind 的元素。
func findQN(fc core.FileContext, qn string, kind model.ElementKind) *model.CodeElement {
	return firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.QualifiedName == qn && def.Element.Kind == kind
	})
}

// TestCollectorCppDeprecatedAttributeMacroKeepsClasses 用例1：跨行函数式属性宏
// CASABLANCA_DEPRECATED("a " "b") 不得把 Derived 整体吞进 ERROR，方法 f 仍归属 Derived。
func TestCollectorCppDeprecatedAttributeMacroKeepsClasses(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"casablanca_attrs.h": "#pragma once\n#define CASABLANCA_DEPRECATED(x) __declspec(deprecated(x))\n",
		"case1.cpp": "#include \"casablanca_attrs.h\"\n" +
			"template<typename T> class Base {};\n" +
			"template<typename T> class Derived : public Base<T> { CASABLANCA_DEPRECATED(\"a \" \"b\") virtual void f(); };\n",
	}, "case1.cpp")

	assertNoParseError(t, sf)
	if !hasTypeNamed(fc, "Base") {
		t.Errorf("Base class missing (may be swallowed by ERROR)")
	}
	if !hasTypeNamed(fc, "Derived") {
		t.Errorf("Derived class missing (swallowed by ERROR)")
	}
	if !hasMemberNamed(fc, "Derived", "f") {
		t.Errorf("method f not attributed to Derived")
	}
}

// TestCollectorCppMacroNamedConstructorWithInitList 用例2：名字形似宏（全大写带下划线）
// 且行尾停在 `)` 的构造器，后接成员初始化列表，必须无 ERROR 且产出构造器与字段。
func TestCollectorCppMacroNamedConstructorWithInitList(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case2.cpp": "struct EXTENDED_OVERLAPPED { EXTENDED_OVERLAPPED(int f, void* cb)\n" +
			" : callback(cb), func(f) { } void* callback; int func; };\n",
	}, "case2.cpp")

	assertNoParseError(t, sf)
	if !hasMemberNamed(fc, "EXTENDED_OVERLAPPED", "EXTENDED_OVERLAPPED") {
		t.Errorf("constructor EXTENDED_OVERLAPPED not collected")
	}
	for _, field := range []string{"callback", "func"} {
		if !hasMemberNamed(fc, "EXTENDED_OVERLAPPED", field) {
			t.Errorf("field %s not collected (declarator blanked?)", field)
		}
	}
}

// TestCollectorCppBuiltinCallingConventionMacro 用例3：未定义的调用约定宏 CALLBACK
// 必须产 FUNCTION_DECL IoCallback(int)，返回类型 void，无 ERROR。
func TestCollectorCppBuiltinCallingConventionMacro(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case3.cpp": "void CALLBACK IoCallback(int code);\n",
	}, "case3.cpp")

	assertNoParseError(t, sf)
	fn := firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.FunctionDecl && def.Element.Name == "IoCallback"
	})
	if fn == nil {
		t.Fatal("FUNCTION_DECL IoCallback not collected")
	}
	if got := fn.GetMores()[constants.FunctionReturnType]; got != "void" {
		t.Errorf("IoCallback return_type = %v, want void", got)
	}
}

// TestCollectorCppChainedObjectAttributeMacro 用例4：对象式属性宏递归链
// （SAFEINT_CPP_THROW → SAFEINT_NOTHROW → throw()）必须按属性置空、解析无 ERROR。
func TestCollectorCppChainedObjectAttributeMacro(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case4.cpp": "#define SAFEINT_NOTHROW throw()\n" +
			"#define SAFEINT_CPP_THROW SAFEINT_NOTHROW\n" +
			"inline void f() SAFEINT_CPP_THROW { }\n",
	}, "case4.cpp")

	assertNoParseError(t, sf)
	if firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.Function && def.Element.Name == "f"
	}) == nil {
		t.Errorf("function f not collected (attribute macro broke parse)")
	}
}

// TestCollectorCppTypeObjectMacroKeptAsReturnType 用例5：已知非属性对象式宏
// （`#define __int64 long long`）在行首必须保留为返回类型，不得被当作可见性宏置空。
func TestCollectorCppTypeObjectMacroKeptAsReturnType(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case5.cpp": "#define __int64 long long\n" +
			"class Timer { public: long long GetTime() const; };\n" +
			"__int64 Timer::GetTime() const { return 0; }\n",
	}, "case5.cpp")

	assertNoParseError(t, sf)
	m := firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.Method && def.Element.Name == "GetTime"
	})
	if m == nil {
		t.Fatal("METHOD Timer::GetTime not collected")
	}
	if got := m.GetMores()[constants.FunctionReturnType]; got != "__int64" {
		t.Errorf("GetTime return_type = %v, want __int64", got)
	}
	if v, ok := m.GetMores()[constants.FunctionIsConstructor].(bool); ok && v {
		t.Errorf("GetTime wrongly marked is_constructor")
	}
}

// TestCollectorCppAnonEnumTypedefUnderlying 用例6：匿名 enum 以 typedef 为底层类型时，
// 不得产出以 interval_type 结尾的 ENUM；枚举常量挂到宿主结构体 S 下。
func TestCollectorCppAnonEnumTypedefUnderlying(t *testing.T) {
	fc, _ := collectFromSource(t, map[string]string{
		"case6.cpp": "struct S { typedef long interval_type; enum : interval_type { utc_timestamp_invalid = -1 }; };\n",
	}, "case6.cpp")

	for _, def := range fc.Definitions() {
		if def.Element.Kind == model.Enum &&
			strings.HasSuffix(def.Element.QualifiedName, "interval_type") {
			t.Errorf("spurious ENUM %q (underlying type misread as enum name)", def.Element.QualifiedName)
		}
	}
	if findQN(fc, "S::utc_timestamp_invalid", model.EnumConstant) == nil {
		t.Errorf("ENUM_CONSTANT S::utc_timestamp_invalid missing")
	}
}

// TestCollectorCppMutableSizeAssignmentNotPseudoFunction 回归：函数体内
// `mutable_size() = 0;` 被 tree-sitter 误解析为「无体、无类型 + pure_virtual_clause」
// 的 function_definition 时，collector 必须整节点跳过，不得产出
// `clear()::mutable_size()` 这类伪 FUNCTION/METHOD；外层 clear 仍正常收集。
func TestCollectorCppMutableSizeAssignmentNotPseudoFunction(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_mutable.cpp": "struct Container {\n" +
			"  void clear() {\n" +
			"    mutable_size() = 0;\n" +
			"  }\n" +
			"};\n",
	}, "case_mutable.cpp")

	assertNoParseError(t, sf)

	// 外层方法 clear 必须仍被收集。
	if !hasMemberNamed(fc, "Container", "clear") {
		t.Errorf("method Container::clear missing")
	}
	// 不得出现任何以 mutable_size 命名的伪函数元素。
	for _, def := range fc.Definitions() {
		el := def.Element
		if el == nil {
			continue
		}
		if strings.Contains(el.Name, "mutable_size") {
			t.Errorf("spurious function element for `mutable_size() = 0;`: QN=%q kind=%v",
				el.QualifiedName, el.Kind)
		}
	}
}

// TestCollectorCppParenthesizedNameMethod 回归：成员函数名被括号包裹
// （`result_type (min)() const`，规避 Windows min/max 宏）时，collector 收集到
// 的方法名为 min/max，返回类型为 result_type，而非 `result_type$2()` 之类伪方法。
func TestCollectorCppParenthesizedNameMethod(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_paren_name.cpp": "struct Range {\n" +
			"  result_type (min)() const;\n" +
			"  result_type (max)() const;\n" +
			"};\n",
	}, "case_paren_name.cpp")

	assertNoParseError(t, sf)

	for _, want := range []string{"min", "max"} {
		el := firstElement(fc, func(def *core.DefinitionEntry) bool {
			k := def.Element.Kind
			return (k == model.Method || k == model.MethodDecl) && def.Element.Name == want
		})
		if el == nil {
			t.Errorf("method %q not collected (parentheses not stripped?)", want)
			continue
		}
		if got := el.GetMores()[constants.FunctionReturnType]; got != "result_type" {
			t.Errorf("method %q return_type = %v, want result_type", want, got)
		}
	}

	// 不得出现以 result_type 开头并带括号的伪方法，方法名也不应包含括号。
	for _, def := range fc.Definitions() {
		el := def.Element
		if el == nil {
			continue
		}
		if strings.Contains(el.Name, "(") {
			t.Errorf("element name contains parenthesis (pseudo method): QN=%q", el.QualifiedName)
		}
		if strings.HasPrefix(el.Name, "result_type$") {
			t.Errorf("spurious pseudo method: QN=%q", el.QualifiedName)
		}
	}
}

// TestCollectorCppAlignasAttributeMacro 回归：`struct alignas(N) Foo` 与
// 「属性宏展开为 alignas(...)」的 `struct ATTR Foo` 都应建模为 CLASS/STRUCT，
// 而不是被对齐说明符误判成函数（isAttributeBody 的 alignas 归一化）。
func TestCollectorCppAlignasAttributeMacro(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"align.cpp": "#define ATTR alignas(16)\n" +
			"struct alignas(8) Bar { int y; };\n" +
			"struct ATTR Foo { int x; };\n",
	}, "align.cpp")

	assertNoParseError(t, sf)

	for _, name := range []string{"Bar", "Foo"} {
		if !hasTypeNamed(fc, name) {
			t.Errorf("struct %s should be modeled as CLASS/STRUCT (alignas attribute)", name)
		}
		if firstElement(fc, func(def *core.DefinitionEntry) bool {
			return def.Element.Kind == model.Function && def.Element.Name == name
		}) != nil {
			t.Errorf("struct %s must not be misparsed into a FUNCTION", name)
		}
	}
}

// TestCollectorCppSALMacrosNoPhantomVariable 回归：Windows SAL 宏 IN/OUT/OPTIONAL
// 被置空后，`IN HANDLE h` 的真实类型 HANDLE 不再被误当作声明符，
// 不产生名为 HANDLE/IN 的幻影 VARIABLE，形参按真实类型建模。
func TestCollectorCppSALMacrosNoPhantomVariable(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"sal.cpp": "typedef void* HANDLE;\n" +
			"void winfunc(IN HANDLE h, OUT int* p, OPTIONAL int q) { (void)h; (void)p; (void)q; }\n",
	}, "sal.cpp")

	assertNoParseError(t, sf)

	var paramH *model.CodeElement
	var phantom []string
	for _, def := range fc.Definitions() {
		el := def.Element
		if el == nil || el.Kind != model.Variable {
			continue
		}
		switch el.Name {
		case "h":
			paramH = el
		case "IN", "OUT", "OPTIONAL", "HANDLE":
			phantom = append(phantom, el.QualifiedName)
		}
	}
	if len(phantom) > 0 {
		t.Errorf("SAL-blanked declaration produced phantom VARIABLE: %v", phantom)
	}
	if paramH == nil {
		t.Fatalf("parameter h not collected as VARIABLE")
	}
	if got := paramH.GetMores()[constants.VariableRawType]; got != "HANDLE" {
		t.Errorf("h raw_type = %v, want HANDLE", got)
	}
}

// TestCollectorCppOperatorAssignSplitReturnTypeKeepsMembers 回归：类内「返回类型
// 单独成行 + 下一行以 operator= 开头」的声明（EASTL shared_ptr 形态）合并后，
// operator= 成为类成员，类体不被提前闭合，后续字段仍归属该类。
func TestCollectorCppOperatorAssignSplitReturnTypeKeepsMembers(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_opassign.cpp": "struct S {\n" +
			"    int value;\n" +
			"    S &\n" +
			"    operator=(const S &other) { return *this; }\n" +
			"    int tail;\n" +
			"};\n",
	}, "case_opassign.cpp")

	assertNoParseError(t, sf)

	if findQN(fc, "S::operator=(const S&)", model.Method) == nil {
		t.Errorf("operator= should be collected as member METHOD of S")
	}
	if !hasMemberNamed(fc, "S", "value") {
		t.Errorf("field value should belong to S")
	}
	if !hasMemberNamed(fc, "S", "tail") {
		t.Errorf("field tail should belong to S (class must not be closed early by operator=)")
	}
}

// TestCollectorCppDeductionGuideNoPhantomVariable 回归：C++17 类模板推导指引
// （`function(Args...) -> function<...>;`，无 type 字段 + 尾置返回类型）不应产生
// 与类同名的幻影 VARIABLE。
func TestCollectorCppDeductionGuideNoPhantomVariable(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_deduce.cpp": "template <typename... Args>\n" +
			"struct function {};\n" +
			"template <typename... Args>\n" +
			"function(Args...) -> function<Args...>;\n",
	}, "case_deduce.cpp")

	assertNoParseError(t, sf)

	if !hasTypeNamed(fc, "function") {
		t.Errorf("class template function should be collected")
	}
	if findQN(fc, "function", model.Variable) != nil {
		t.Errorf("deduction guide must not produce phantom VARIABLE named function")
	}
}

// TestCollectorCppObjectMacroCallNoPhantomParam 回归：属性对象宏被函数式使用
// （`f(int x) EA_NOEXCEPT(true)`，config.h 中定义为空对象宏）连同实参置空后，
// 函数 QN 不追加伪形参，形参仍只有 x。
func TestCollectorCppObjectMacroCallNoPhantomParam(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"eabase.h": "#pragma once\n#define EA_NOEXCEPT\n",
		"case_nx.cpp": "#include \"eabase.h\"\n" +
			"int f(int x) EA_NOEXCEPT(true) { return x; }\n",
	}, "case_nx.cpp")

	assertNoParseError(t, sf)

	if findQN(fc, "f(int)", model.Function) == nil {
		t.Errorf("f should have exactly one int parameter (no phantom from EA_NOEXCEPT args)")
	}
	if firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.Variable && def.Element.Name == "true"
	}) != nil {
		t.Errorf("EA_NOEXCEPT(true) leaked a phantom VARIABLE named true")
	}
}

// TestCollectorCppConditionalControlMacroElseChain 回归 ffead-cpp：对象式宏展开体
// 仅为 `if` / `if constexpr` 时，`MC_IF (c) { } else if (d) { }` 经等长改写为
// 关键字后，tree-sitter 必须无 ERROR，且 `else if` / `else` 正确归属（各分支内
// 的局部变量被收集，证明块结构未被孤立 `else` 打散）。
func TestCollectorCppConditionalControlMacroElseChain(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_condif.cpp": "#define MC_IF if\n" +
			"#define MC_CONSTEXPR_IF if constexpr\n" +
			"void f(int c, int d) {\n" +
			"  MC_IF (c) { int a = 1; } else if (d) { int b = 2; }\n" +
			"  MC_CONSTEXPR_IF (c) { int e = 3; } else { int g = 4; }\n" +
			"}\n",
	}, "case_condif.cpp")

	assertNoParseError(t, sf)

	if findQN(fc, "f(int,int)", model.Function) == nil {
		t.Fatalf("function f(int,int) not collected (conditional macro broke parse)")
	}
	// 四个分支体内的局部变量都被收集，说明 if/else-if/else 链配对正确。
	for _, name := range []string{"a", "b", "e", "g"} {
		if firstElement(fc, func(def *core.DefinitionEntry) bool {
			return def.Element.Kind == model.Variable && def.Element.Name == name
		}) == nil {
			t.Errorf("branch-local variable %q not collected (else-chain mis-paired)", name)
		}
	}
}

// TestCollectorCppForceInlineAttributeMacroReturnType 回归 ffead-cpp：
// `#define FORCE_INLINE inline __attribute__((always_inline))` 为纯属性宏组合，
// `FORCE_INLINE uint32_t f(int)` 归一化后 FORCE_INLINE 置空，返回类型保持
// `uint32_t`（而非被当成返回类型），函数名与 QN 正常。
func TestCollectorCppForceInlineAttributeMacroReturnType(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_forceinline.cpp": "#define FORCE_INLINE inline __attribute__((always_inline))\n" +
			"FORCE_INLINE uint32_t f(int x) { return (uint32_t)x; }\n",
	}, "case_forceinline.cpp")

	assertNoParseError(t, sf)

	fn := firstElement(fc, func(def *core.DefinitionEntry) bool {
		return def.Element.Kind == model.Function && def.Element.Name == "f"
	})
	if fn == nil {
		t.Fatalf("function f not collected (FORCE_INLINE attribute macro broke parse)")
	}
	if got := fn.GetMores()[constants.FunctionReturnType]; got != "uint32_t" {
		t.Errorf("f return_type = %v, want uint32_t (FORCE_INLINE must be blanked, not treated as return type)", got)
	}
	if fn.QualifiedName != "f(int)" {
		t.Errorf("f QN = %q, want f(int)", fn.QualifiedName)
	}
}

// TestCollectorCppInlinePragmaInClassBody 回归：类体内 `#if` 选中分支中的
// `__pragma(warning(push))` 后接 `#endif` 与 `};`，投影阶段必须把 `__pragma(...)`
// 等长置空——否则 tree-sitter 会把它当成声明并吞掉类体的 `}`，导致类提前闭合、
// 后续成员函数丢失命名空间/类前缀。判据：类外成员函数定义 QN 为 `ns::cls::m()`，
// 且不产生 `warning`/`push` 之类的伪函数/方法元素。
func TestCollectorCppInlinePragmaInClassBody(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_inline_pragma.cpp": "namespace ns {\n" +
			"class cls {\n" +
			"#if defined(_MSC_VER)\n" +
			"__pragma(warning(push))\n" +
			"#endif\n" +
			"  void m();\n" +
			"};\n" +
			"void cls::m() { }\n" +
			"}\n",
	}, "case_inline_pragma.cpp")

	assertNoParseError(t, sf)

	// 类内声明与类外定义都应带完整 namespace/class 前缀，且参数列表正确。
	if findQN(fc, "ns::cls::m()", model.MethodDecl) == nil {
		t.Errorf("METHOD_DECL ns::cls::m() missing (class closed early by __pragma?)")
	}
	if findQN(fc, "ns::cls::m()", model.Method) == nil {
		t.Errorf("METHOD ns::cls::m() missing (class closed early by __pragma?)")
	}
	// 不得把 `warning(push)` 解析成函数/方法元素。
	for _, def := range fc.Definitions() {
		el := def.Element
		if el == nil {
			continue
		}
		switch el.Kind {
		case model.Function, model.FunctionDecl, model.Method, model.MethodDecl:
			if el.Name == "warning" || el.Name == "push" {
				t.Errorf("spurious element from `__pragma(warning(push))`: QN=%q kind=%v",
					el.QualifiedName, el.Kind)
			}
		}
	}
}

// TestCollectorCppControlFlowMacroFirstArgKeepsScope 回归：函数式宏首个实参是带块
// 控制流语句（gtest 形态 `EXPECT_THROW(for (...) { ... }, E)`）时，未展开会让
// tree-sitter 把 `for` 误当声明并吞掉外层 TEST 函数体的 `}`，使其一直延到文件尾。
// 归一化后：两个 TEST 合成函数各自独立（BetaSuite 不嵌在 AlphaSuite 下）、
// 首个 body 的局部变量归属 AlphaSuite、后续 namespace 函数正常收集。
func TestCollectorCppControlFlowMacroFirstArgKeepsScope(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_cf_firstarg.cpp": "TEST(AlphaSuite, First) {\n" +
			"  EXPECT_THROW(for (int i = 0; i < 3; ++i) { (void)i; }, std::length_error);\n" +
			"  int after = 1;\n" +
			"}\n" +
			"TEST(BetaSuite, Second) {\n" +
			"  int second = 2;\n" +
			"}\n" +
			"namespace ns { void tail() {} }\n",
	}, "case_cf_firstarg.cpp")

	assertNoParseError(t, sf)

	if findQN(fc, "AlphaSuite()", model.Function) == nil {
		t.Fatalf("synthetic test function AlphaSuite() missing")
	}
	if findQN(fc, "BetaSuite()", model.Function) == nil {
		t.Fatalf("synthetic test function BetaSuite() missing (swallowed by previous TEST body?)")
	}
	// BetaSuite 必须是顶层函数，而非被吞进 AlphaSuite 的函数体。
	for _, def := range fc.Definitions() {
		el := def.Element
		if el != nil && el.Kind == model.Function && el.QualifiedName == "BetaSuite()" && def.ParentQN != "" {
			t.Errorf("BetaSuite() nested under %q (previous TEST body did not close at its `}`)", def.ParentQN)
		}
	}
	// 首个 body 的局部变量归属 AlphaSuite，证明其 `}` 处正确闭合。
	if findQN(fc, "AlphaSuite()::after", model.Variable) == nil {
		t.Errorf("AlphaSuite()::after missing (control-flow first arg broke function body)")
	}
	// 后续 namespace 与函数未被吞进测试体，可正常解析出完整 QN。
	if findQN(fc, "ns::tail()", model.Function) == nil {
		t.Errorf("ns::tail() missing (scope collapsed to end of file)")
	}
}

// TestCollectorCppLambdaTailMacroCallBecomesLambda 回归：宏展开体以 lambda 声明符
// 结尾（folly GENERATOR 形态 `... + [=](auto&& yield)`）且调用后紧跟 `{` 时，
// 调用应等长改写为 `[]()`，使该块成为 lambda 体。判据是结构性的：GENERATOR
// 调用后的块内变量挂到 lambda 容器下（QN 为 <func>::lambda$N::var），且后续函数
// 不被吞进同一作用域。
func TestCollectorCppLambdaTailMacroCallBecomesLambda(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_generator.cpp": "#define GENERATOR(TYPE) folly::Generator<TYPE>() + [=](auto&& yield)\n" +
			"void drive() {\n" +
			"  auto gen = GENERATOR(int) {\n" +
			"    int inner = 1;\n" +
			"    (void)inner;\n" +
			"  };\n" +
			"}\n" +
			"void afterDrive() {}\n",
	}, "case_generator.cpp")

	assertNoParseError(t, sf)

	if findQN(fc, "drive()", model.Function) == nil {
		t.Fatalf("function drive() missing")
	}
	gen := findQN(fc, "drive()::gen", model.Variable)
	if gen == nil {
		t.Fatalf("variable drive()::gen missing")
	}
	lambdaQN, _ := gen.GetMores()[constants.VariableLambdaQN].(string)
	if lambdaQN == "" {
		t.Fatalf("drive()::gen has no lambda_qn; block after GENERATOR was not modeled as a lambda body")
	}
	if findQN(fc, lambdaQN, model.Lambda) == nil {
		t.Errorf("lambda %q not collected", lambdaQN)
	}
	// lambda 体内的变量挂到 lambda 容器下（正确的 lambda 体，而非文件级裸块）。
	if findQN(fc, lambdaQN+"::inner", model.Variable) == nil {
		t.Errorf("lambda-body variable %s::inner missing (block not attached to lambda)", lambdaQN)
	}
	// 后续函数未被吞进 drive 的作用域。
	if findQN(fc, "afterDrive()", model.Function) == nil {
		t.Errorf("afterDrive() missing (scope collapsed past drive body)")
	}
}

// TestCollectorCppConstexprKeywordMacroAfterIf 端到端回归：`#define CONSTEXPR constexpr`
// 后 `if CONSTEXPR(true) { }` 只置空宏名并保留 `(true)`，因此 if 语句完整、
// 不产生裸 `if` + 块，其后的 `struct S` 仍归属命名空间作用域。
// 判据：存在 STRUCT `ns::S`，且不存在被错误嵌套的 `ns::f()::S`。
func TestCollectorCppConstexprKeywordMacroAfterIf(t *testing.T) {
	fc, sf := collectFromSource(t, map[string]string{
		"case_constexpr_if.cpp": "#define CONSTEXPR constexpr\n" +
			"namespace ns {\n" +
			"void f(){ if CONSTEXPR(true) { } }\n" +
			"struct S { int x; };\n" +
			"}\n",
	}, "case_constexpr_if.cpp")

	assertNoParseError(t, sf)

	if findQN(fc, "ns::S", model.Struct) == nil {
		t.Fatalf("struct ns::S not collected at namespace scope (bare `if` collapsed scope)")
	}
	if findQN(fc, "ns::f()::S", model.Struct) != nil {
		t.Errorf("struct S wrongly nested under ns::f() (if-block scope collapse)")
	}
}
