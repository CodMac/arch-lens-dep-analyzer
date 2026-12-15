package collector_test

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
