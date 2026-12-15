package preproc

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// writeFixture 在目录下写入文件并返回绝对路径。
func writeFixture(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return p
}

// TestMacroIndexIncludeClosure 验证宏表按翻译单元（文件 + 传递 include）构建：
// a.cpp -> b.h -> a.h，a.cpp 应看到 a.h/b.h 的全部宏，a.h 看不到 b.h 的宏。
func TestMacroIndexIncludeClosure(t *testing.T) {
	dir := t.TempDir()
	aH := writeFixture(t, dir, "a.h", "#define NS_BEGIN namespace mi {\n#define NS_END }\n")
	bH := writeFixture(t, dir, "b.h", "#include \"a.h\"\n#define EXTRA 1\n")
	aCpp := writeFixture(t, dir, "a.cpp", "#include \"b.h\"\nNS_BEGIN\nstruct S { int v; };\nNS_END\n")

	idx := BuildMacroIndex(dir, []string{aH, bH, aCpp})

	got := idx.ForFile(aCpp)
	for _, name := range []string{"NS_BEGIN", "NS_END", "EXTRA"} {
		if _, ok := got[name]; !ok {
			t.Errorf("a.cpp should see macro %s (TU closure)", name)
		}
	}
	if info := got["NS_BEGIN"]; info.Shape != ShapeNamespaceOpen || info.BraceDelta != 1 {
		t.Errorf("NS_BEGIN shape=%v delta=%d, want NamespaceOpen/+1", info.Shape, info.BraceDelta)
	}
	if info := got["NS_END"]; info.Shape != ShapeBraceClose || info.BraceDelta != -1 {
		t.Errorf("NS_END shape=%v delta=%d, want BraceClose/-1", info.Shape, info.BraceDelta)
	}

	if _, ok := idx.ForFile(aH)["EXTRA"]; ok {
		t.Errorf("a.h must not see EXTRA defined in b.h (not included by a.h)")
	}
}

// TestMacroIndexIncFragment 验证 `.inc` 宏片段即使不在扫描文件集中，
// 也会被预扫并参与 include 闭包：a.h -> attrs.inc 的宏应可见。
func TestMacroIndexIncFragment(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "attrs.inc", "#define ATTR_EMPTY\n")
	aH := writeFixture(t, dir, "a.h", "#include \"attrs.inc\"\nATTR_EMPTY void f();\n")

	idx := BuildMacroIndex(dir, []string{aH})

	if _, ok := idx.ForFile(aH)["ATTR_EMPTY"]; !ok {
		t.Errorf("a.h should see ATTR_EMPTY defined in included .inc fragment")
	}
}

// TestMacroIndexGlobalIncludesUndef 全局并集取「曾定义」并集（忽略 #undef）：
// 成对 def/undef 的宏在文件末尾被撤销，按最终状态会漏掉中途使用点。
// 单文件 ForFile 表仍严格尊重 #undef。
func TestMacroIndexGlobalIncludesUndef(t *testing.T) {
	dir := t.TempDir()
	aH := writeFixture(t, dir, "a.h", "#define LATE 1\n#undef LATE\n")
	idx := BuildMacroIndex(dir, []string{aH})

	if _, ok := idx.Global()["LATE"]; !ok {
		t.Errorf("global union should keep ever-defined macro LATE (ignore #undef)")
	}
	if _, ok := idx.ForFile(aH)["LATE"]; ok {
		t.Errorf("per-file table must respect #undef")
	}
}

// TestNormalizeMultilinePasteMacro 跨行的名字拼接宏调用也要置空包装宏与括号，
// 保留内层标识符；否则宏名会被解析成函数名、参数列表错位。
func TestNormalizeMultilinePasteMacro(t *testing.T) {
	dir := t.TempDir()
	h := writeFixture(t, dir, "ml.h", "#define PRIV(x) x##_dont_copy\n")
	cpp := writeFixture(t, dir, "ml.cpp", `#include "ml.h"
void PRIV(
    Foo)(int x) {}
`)
	idx := BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())
	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if bytes.Contains(out, []byte("PRIV")) {
		t.Errorf("multi-line paste macro wrapper should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("Foo")) {
		t.Errorf("paste macro inner identifier should be kept: %q", out)
	}
	if bytes.Count(out, []byte("(")) != bytes.Count(out, []byte(")")) {
		t.Errorf("paren imbalance: %q", out)
	}
}

// TestNormalizeWithMacroIndex 验证跨文件宏被识别并等长置空，且花括号保持平衡。
func TestNormalizeWithMacroIndex(t *testing.T) {
	dir := t.TempDir()
	aH := writeFixture(t, dir, "a.h", "#define NS_BEGIN namespace mi {\n#define NS_END }\n")
	aCpp := writeFixture(t, dir, "a.cpp", "#include \"a.h\"\nNS_BEGIN\nstruct S { int v; };\nNS_END\n")

	idx := BuildMacroIndex(dir, []string{aH, aCpp})
	src, err := os.ReadFile(aCpp)
	if err != nil {
		t.Fatal(err)
	}
	out := NormalizeMacrosWith(src, idx.ForFile(aCpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("NS_BEGIN")) || bytes.Contains(out, []byte("NS_END")) {
		t.Errorf("namespace macros should be blanked: %q", out)
	}
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance after normalization: %q", out)
	}
}

// TestNormalizeAttributeObjectMacro 验证「空/纯属性」对象式宏在任意位置置空：
// 行首构造器、表达式语句、声明符尾部。展开后不产生语法，置空不改变语义。
func TestNormalizeAttributeObjectMacro(t *testing.T) {
	dir := t.TempDir()
	h := writeFixture(t, dir, "attr.h", "#define API\n#define ATTR\n#define ATTR_CALL(x) __attribute__((x))\n")
	cpp := writeFixture(t, dir, "attr.cpp", `#include "attr.h"
#define WRAP \
  API int wrapped
class C {
  API C() noexcept;
  API C& operator=(const C&);
  int* next_ ATTR;
  int guarded ATTR_CALL(unused);
  void f() { API static_cast<int>(x); }
};
`)
	idx := BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 代码中的 API/ATTR 置空，但 #define 续行内的 API 必须保留（不得破坏宏体）。
	if bytes.Contains(out, []byte("  API C()")) || bytes.Contains(out, []byte("next_ ATTR")) || bytes.Contains(out, []byte("ATTR_CALL")) {
		t.Errorf("attribute object macros in code should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("API int wrapped")) {
		t.Errorf("macro-definition continuation must not be touched: %q", out)
	}
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance: %q", out)
	}
}

// TestNormalizeDeclLikeFunctionMacro 验证「声明式」函数宏的独立调用（带分号）被置空，
// 而「语句式」函数宏（如断言）保留，以维持调用关系。
func TestNormalizeDeclLikeFunctionMacro(t *testing.T) {
	dir := t.TempDir()
	h := writeFixture(t, dir, "decl.h", "#define DECLARE_PTR(op) struct ptr_##op { op* p; }\n#define DECLARE_CONST(t, n, v) static const t n = v\n#define DISABLE_COPY_AND_ASSIGN(classname) \\\n private: \\\n  classname(const classname&); \\\n  classname& operator=(const classname&)\n#define ASSERT_EQ(a, b) do { } while (0)\n")
	cpp := writeFixture(t, dir, "decl.cpp", `#include "decl.h"
class C {
  DECLARE_PTR(Foo);
  DECLARE_CONST(int,
      foo = 1);
  DISABLE_COPY_AND_ASSIGN(C);
  void f() { ASSERT_EQ(1, 2); }
};
`)
	idx := BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if bytes.Contains(out, []byte("DECLARE_PTR")) || bytes.Contains(out, []byte("DECLARE_CONST")) || bytes.Contains(out, []byte("DISABLE_COPY_AND_ASSIGN")) {
		t.Errorf("declaration macros (incl. multi-line) should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("ASSERT_EQ")) {
		t.Errorf("statement macro must be preserved: %q", out)
	}
}

// TestNormalizeControlFlowMacro 验证控制流宏（后接块）置空、返回类型宏保留宏名。
func TestNormalizeControlFlowMacro(t *testing.T) {
	dir := t.TempDir()
	h := writeFixture(t, dir, "cf.h", "#define CF if (x) {} else\n#define RET_TYPE(t) typename t::type\n#define WRAP(t) RET_TYPE(t)\n")
	cpp := writeFixture(t, dir, "cf.cpp", `#include "cf.h"
void f() {
  CF {
    g();
  }
}
RET_TYPE(X)
foo();
WRAP(Y)
bar();
`)
	idx := BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if bytes.Contains(out, []byte("CF {")) {
		t.Errorf("control-flow macro should be blanked: %q", out)
	}
	// 返回类型宏（含嵌套宏调用）保留宏名，仅置空实参。
	if !bytes.Contains(out, []byte("RET_TYPE")) || !bytes.Contains(out, []byte("WRAP")) {
		t.Errorf("return-type macro name should be kept: %q", out)
	}
	if bytes.Contains(out, []byte("(X)")) || bytes.Contains(out, []byte("(Y)")) {
		t.Errorf("return-type macro args should be blanked: %q", out)
	}
}

// TestNormalizePasteAndDefaultMacro 验证名字拼接宏保留内层标识符、默认实参宏置空。
func TestNormalizePasteAndDefaultMacro(t *testing.T) {
	dir := t.TempDir()
	h := writeFixture(t, dir, "pd.h", "#define VNAME(x) prefix_ ## x\n#define DEFVAL(e) = typename e::type()\n#define REBIND(a, t) typename std::allocator_traits<a>::template rebind_alloc<t>\n")
	cpp := writeFixture(t, dir, "pd.cpp", `#include "pd.h"
void* VNAME(fn)(void* arg);
template <typename T> void f(T t = DEFVAL(T));
auto p = REBIND(A, int)(alloc);
`)
	idx := BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if bytes.Contains(out, []byte("VNAME")) || bytes.Contains(out, []byte("DEFVAL")) || bytes.Contains(out, []byte("REBIND")) {
		t.Errorf("paste/default/type-cast macros should be rewritten: %q", out)
	}
	if !bytes.Contains(out, []byte("fn")) {
		t.Errorf("paste macro inner identifier should be kept: %q", out)
	}
}

// TestNormalizeUnpairedNamespaceOpen 未配对的开宏改写为等长匿名 namespace，保持平衡。
func TestNormalizeUnpairedNamespaceOpen(t *testing.T) {
	dir := t.TempDir()
	h := writeFixture(t, dir, "open.h", "#define OPEN_NAMESPACE_BEGIN namespace mi {\n")
	cpp := writeFixture(t, dir, "open.cpp", "#include \"open.h\"\nOPEN_NAMESPACE_BEGIN\nstruct S { int v; };\n}\n")

	idx := BuildMacroIndex(dir, []string{h, cpp})
	src, _ := os.ReadFile(cpp)
	out := NormalizeMacrosWith(src, idx.ForFile(cpp), idx.Global())

	if len(out) != len(src) {
		t.Fatalf("length changed")
	}
	if !bytes.Contains(out, []byte("namespace{")) {
		t.Errorf("unpaired namespace-open should become namespace{: %q", out)
	}
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance: %q", out)
	}
}
