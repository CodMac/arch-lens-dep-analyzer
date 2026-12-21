package preproc_test

import (
	"bytes"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// guardMacros 构造只含函数式守卫宏的宏表，供行首守卫分派测试使用。
func guardMacros(defs map[string]string) map[string]preproc.MacroInfo {
	out := make(map[string]preproc.MacroInfo, len(defs))
	for name, body := range defs {
		out[name] = preproc.MacroInfo{Name: name, Kind: preproc.MacroFunction, Body: body}
	}
	return out
}

func normalizeWithGuards(t *testing.T, src string, defs map[string]string) []byte {
	t.Helper()
	in := []byte(src)
	out := preproc.NormalizeMacrosWith(in, guardMacros(defs), nil)
	if len(out) != len(in) {
		t.Fatalf("length changed: %d -> %d", len(in), len(out))
	}
	if bytes.Count(out, []byte("\n")) != bytes.Count(in, []byte("\n")) {
		t.Fatalf("newline count changed:\n%s", out)
	}
	return out
}

// TestPrefixGuardRewrittenToIf：展开体只提供条件头的守卫宏改写为 if，保留实参。
func TestPrefixGuardRewrittenToIf(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  GUARD(y) z = 1;\n}\n", map[string]string{
		"GUARD": "if ((expr))",
	})
	if bytes.Contains(out, []byte("GUARD")) {
		t.Fatalf("prefix guard should be rewritten: %q", out)
	}
	for _, want := range []string{"if", "(y)", "z = 1;"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestStatementGuardBlankedBeforeNextStatement：自带语句块的守卫宏整体置空，
// 后续语句不得成为其 if 体。
func TestStatementGuardBlankedBeforeNextStatement(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  CHECK(ready) int x = 1;\n  use(x);\n}\n", map[string]string{
		"CHECK": "if (!(ready)) { return; }",
	})
	if bytes.Contains(out, []byte("CHECK")) || bytes.Contains(out, []byte("if (!(ready))")) {
		t.Fatalf("statement guard should be blanked: %q", out)
	}
	for _, want := range []string{"int x = 1;", "use(x);"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestStatementGuardBlankedBeforeBrace：自带语句块的守卫宏位于块尾时整体置空，
// 不能让后续 `}` 成为悬空 if 体。
func TestStatementGuardBlankedBeforeBrace(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  if (a) {\n    CHECK(ready)\n  }\n  int x = 1;\n}\n", map[string]string{
		"CHECK": "if (!(ready)) { return; }",
	})
	if bytes.Contains(out, []byte("CHECK")) || bytes.Contains(out, []byte("if (!(ready))")) {
		t.Fatalf("statement guard should be blanked: %q", out)
	}
	if !bytes.Contains(out, []byte("int x = 1;")) {
		t.Errorf("following statement lost: %q", out)
	}
}

// TestMultilineStatementGuardKeepsArgs：跨行实参的自带语句守卫宏改写为
// `if (args)`，实参表达式保留（USE/CALL 可继续提取），且不残留宏名。
func TestMultilineStatementGuardKeepsArgs(t *testing.T) {
	src := "void f() {\n  CHECK(alpha,\n        beta)\n  x = 1;\n}\n"
	out := normalizeWithGuards(t, src, map[string]string{
		"CHECK": "if (!(alpha)) { return; }",
	})
	if bytes.Contains(out, []byte("CHECK")) {
		t.Fatalf("statement guard name should be rewritten: %q", out)
	}
	for _, want := range []string{"if", "(alpha,", "beta)", "x = 1;"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestConstexprPrefixGuardRewritten：`if constexpr (...)` 只提供条件头、语句体由
// 调用点提供，同样按前缀守卫改写并保留实参。
func TestConstexprPrefixGuardRewritten(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  ScopeGuard(x) use(x);\n}\n", map[string]string{
		"ScopeGuard": "if constexpr ( true )",
	})
	if bytes.Contains(out, []byte("ScopeGuard")) {
		t.Fatalf("constexpr prefix guard should be rewritten: %q", out)
	}
	for _, want := range []string{"if", "use(x);"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestStatementGuardBeforeSemicolonKeepsArgs：自带语句块的守卫宏以 `;` 收尾时
// 改写为 `if (args);`（空语句体），实参表达式仍需保留以便提取 USE/调用。
func TestStatementGuardBeforeSemicolonKeepsArgs(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  CHECK(ready, obj.count());\n}\n", map[string]string{
		"CHECK": "if (!(ready)) { return; }",
	})
	if bytes.Contains(out, []byte("CHECK")) {
		t.Fatalf("guard name should be rewritten: %q", out)
	}
	for _, want := range []string{"if", "(ready, obj.count());"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestGuardArgsWithStringLiteralParen：实参含 `")"` 字面量时，括号配平不得
// 被字符串内的 `)` 提前闭合；`CHECK(...);` 仍应保留完整实参。
func TestGuardArgsWithStringLiteralParen(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  CHECK(Consume(\")\"));\n}\n", map[string]string{
		"CHECK": "if (!(x)) { return; }",
	})
	if bytes.Contains(out, []byte("CHECK")) {
		t.Fatalf("guard name should be rewritten: %q", out)
	}
	if !bytes.Contains(out, []byte(`Consume(")")`)) {
		t.Errorf("string literal argument lost: %q", out)
	}
}

// TestStatementGuardExpressionContinuation：自带语句块的守卫宏后接表达式链
// （`LOG(tag) << x;`）时保留实参，避免丢失条件中的 USE/CALL。
func TestStatementGuardExpressionContinuation(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  LOG(tag) << obj.getName();\n}\n", map[string]string{
		"LOG": "if (enabled(tag)) sink(tag)",
	})
	if bytes.Contains(out, []byte("LOG")) {
		t.Fatalf("guard name should be rewritten: %q", out)
	}
	for _, want := range []string{"if", "(tag)", "<< obj.getName();"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestPlaceholderPrefixGuard：展开体在条件头后只留占位标识符（AUI_NULLSAFE
// 的 `if(...)_tmp`），调用点继续补 `->f()`，应按前缀守卫改写并保留实参。
func TestPlaceholderPrefixGuard(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  NullSafe(obj)->run();\n}\n", map[string]string{
		"NullSafe": "if(decltype(auto) _tmp = (obj))_tmp",
	})
	if bytes.Contains(out, []byte("NullSafe")) {
		t.Fatalf("placeholder prefix guard should be rewritten: %q", out)
	}
	for _, want := range []string{"if", "(obj)->run();"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}

// TestChainedGuardEndingWithOpenBody：展开体以 for 头结尾（语句体由调用点块提供）
// 时仍视为前缀守卫，改写为 if 并保留块。
func TestChainedGuardEndingWithOpenBody(t *testing.T) {
	out := normalizeWithGuards(t, "void f() {\n  LOCK(a, b) { use(a); }\n}\n", map[string]string{
		"LOCK": "if (bool s = false) {} else for (auto p = acquire(a, b); !s; s = true)",
	})
	if bytes.Contains(out, []byte("LOCK")) {
		t.Fatalf("chained prefix guard should be rewritten: %q", out)
	}
	for _, want := range []string{"if", "(a, b)", "{ use(a); }"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("fragment %q lost: %q", want, out)
		}
	}
}
