package preproc

import (
	"bytes"
	"testing"
)

// TestControlFlowBlockWrapperFunctionMacro 回归：函数式宏（带参）展开体以 `{`
// 开头（形如 BSLMA_TESTALLOCATOR_EXCEPTION_TEST_BEGIN(alloc) { ... }）时，
// 整段宏调用（宏名 + 括号实参）等长置空，仅保留用户块，使其成为普通复合语句。
func TestControlFlowBlockWrapperFunctionMacro(t *testing.T) {
	macros := map[string]MacroInfo{
		"WRAP_EXCEPTION_BEGIN": {
			Name:  "WRAP_EXCEPTION_BEGIN",
			Kind:  MacroFunction,
			Body:  "{ for (;;) {",
			Shape: ShapeOther,
		},
	}
	src := []byte("WRAP_EXCEPTION_BEGIN(x) { int a = 1; }\n")
	out := NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("WRAP_EXCEPTION_BEGIN")) {
		t.Errorf("block-wrapper function macro name should be blanked: %q", out)
	}
	if bytes.Contains(out, []byte("(x)")) {
		t.Errorf("macro argument list `(x)` should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int a = 1; }")) {
		t.Errorf("user block must remain after blanking macro call: %q", out)
	}
}

// TestControlFlowBlockWrapperGlobalObjectKindMismatch 回归：项目级宏并集中同名宏
// 为对象式（Kind=MacroObject）且展开体以 `{` 开头，但源码以带实参形态
// `MACRO(x) { ... }` 使用。控制流判定不校验宏种类，仍应整段置空，避免因
// Kind 不一致而漏判（宏名残留在块前导致块被解析成无返回类型伪函数）。
func TestControlFlowBlockWrapperGlobalObjectKindMismatch(t *testing.T) {
	global := map[string]MacroInfo{
		"WRAP_EXCEPTION_BEGIN": {
			Name:  "WRAP_EXCEPTION_BEGIN",
			Kind:  MacroObject,
			Body:  "{ int guard = 0; (void)guard;",
			Shape: ShapeOther,
		},
	}
	src := []byte("WRAP_EXCEPTION_BEGIN(oa) { int a = 1; }\n")
	out := NormalizeMacrosWith(src, nil, global)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("WRAP_EXCEPTION_BEGIN")) {
		t.Errorf("object-kind block macro used with args should still be blanked: %q", out)
	}
	if bytes.Contains(out, []byte("(oa)")) {
		t.Errorf("macro argument list `(oa)` should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int a = 1; }")) {
		t.Errorf("user block must remain: %q", out)
	}
}

// TestControlFlowBlockWrapperObjectMacroNoArgs 回归：对象式宏（无参）展开体以
// `{` 开头，源码 `MACRO { ... }` 无实参。宏名置空、用户块保留为普通复合语句。
func TestControlFlowBlockWrapperObjectMacroNoArgs(t *testing.T) {
	macros := map[string]MacroInfo{
		"WRAP_SCOPE_BEGIN": {
			Name:  "WRAP_SCOPE_BEGIN",
			Kind:  MacroObject,
			Body:  "{ int guard = 0; (void)guard;",
			Shape: ShapeOther,
		},
	}
	src := []byte("WRAP_SCOPE_BEGIN { int a = 1; }\n")
	out := NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if bytes.Contains(out, []byte("WRAP_SCOPE_BEGIN")) {
		t.Errorf("block-wrapper object macro name should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int a = 1; }")) {
		t.Errorf("user block must remain after blanking macro name: %q", out)
	}
}

// TestControlFlowBlockWrapperNonControlKept 对照：普通函数式宏（展开体是普通
// 表达式，不以 `{` 或控制流关键字开头）后接块时不得整段置空，避免过度归一化
// 误伤真实函数式宏调用。
func TestControlFlowBlockWrapperNonControlKept(t *testing.T) {
	macros := map[string]MacroInfo{
		"PLAIN_CALL": {
			Name:  "PLAIN_CALL",
			Kind:  MacroFunction,
			Body:  "do_thing",
			Shape: ShapeOther,
		},
	}
	src := []byte("PLAIN_CALL(x) { int a = 1; }\n")
	out := NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("PLAIN_CALL(x)")) {
		t.Errorf("non-control function macro must not be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("{ int a = 1; }")) {
		t.Errorf("block must remain: %q", out)
	}
}

// TestControlFlowBlockWrapperPreservesLengthAndNewlines 回归：块包装宏整段置空
// 为等长改写——整体长度不变，且换行位置逐一保持（函数式与对象式两种形态）。
func TestControlFlowBlockWrapperPreservesLengthAndNewlines(t *testing.T) {
	macros := map[string]MacroInfo{
		"WRAP_BEGIN": {
			Name:  "WRAP_BEGIN",
			Kind:  MacroFunction,
			Body:  "{ for (;;) {",
			Shape: ShapeOther,
		},
		"WRAP_SCOPE": {
			Name:  "WRAP_SCOPE",
			Kind:  MacroObject,
			Body:  "{ int guard = 0; (void)guard;",
			Shape: ShapeOther,
		},
	}
	src := []byte("WRAP_BEGIN(a) {\n    int a = 1;\n}\n" +
		"WRAP_SCOPE {\n    int b = 2;\n}\n")
	out := NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	for _, bad := range []string{"WRAP_BEGIN", "WRAP_SCOPE", "(a)"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("token %q should be blanked: %q", bad, out)
		}
	}
	for _, want := range []string{"int a = 1;", "int b = 2;"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("block content %q must remain: %q", want, out)
		}
	}
	if got, want := bytes.Count(out, []byte("\n")), bytes.Count(src, []byte("\n")); got != want {
		t.Fatalf("newline count changed: %d -> %d", want, got)
	}
	for i := 0; i < len(src); i++ {
		if (src[i] == '\n') != (out[i] == '\n') {
			t.Fatalf("newline position diverged at byte %d", i)
		}
	}
}
