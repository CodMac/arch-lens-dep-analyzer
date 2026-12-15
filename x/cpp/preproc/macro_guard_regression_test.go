package preproc

import (
	"bytes"
	"testing"
)

// TestBlankQualifiedFunctionMacroSkipsMixedCaseConstructor 回归 A：与构造器同名的
// 混合大小写守卫宏（`#define MutexLockGuard(x) error "..."`，通常定义在类之后，
// 经项目级宏并集在构造函数处可见）不得被 blankQualifiedFunctionMacro 当作返回
// 类型宏置空。`explicit MutexLockGuard(...)` 的构造器声明符必须原样保留。
func TestBlankQualifiedFunctionMacroSkipsMixedCaseConstructor(t *testing.T) {
	// 模拟跨文件宏并集：MutexLockGuard 作为函数式宏进入宏表。
	macros := map[string]MacroInfo{
		"MutexLockGuard": {
			Name:  "MutexLockGuard",
			Kind:  MacroFunction,
			Body:  `error "guard macro"`,
			Shape: ShapeOther,
		},
	}
	src := []byte("class MutexLockGuard {\n" +
		" public:\n" +
		"  explicit MutexLockGuard(MutexLock& mutex) ACQUIRE(mutex) : mutex_(mutex) {}\n" +
		"};\n" +
		"#define MutexLockGuard(x) error \"guard macro\"\n")

	out := NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 构造器声明符（含类型名与形参）必须完整保留。
	if !bytes.Contains(out, []byte("explicit MutexLockGuard(MutexLock& mutex)")) {
		t.Errorf("constructor declarator was blanked: %q", out)
	}
	// 类声明本身也必须保留。
	if !bytes.Contains(out, []byte("class MutexLockGuard")) {
		t.Errorf("class declaration lost: %q", out)
	}
}

// TestBlankQualifiedFunctionMacroStillBlanksAllCaps 回归 B：全大写返回类型宏
// （GTEST_ADD_REF_ 等）保持原有行为——限定符后的宏名与实参仍被整段置空，
// 紧随其后的正常声明得以解析。
func TestBlankQualifiedFunctionMacroStillBlanksAllCaps(t *testing.T) {
	macros := map[string]MacroInfo{
		"GTEST_ADD_REF_": {
			Name:  "GTEST_ADD_REF_",
			Kind:  MacroFunction,
			Body:  "int", // 非类型宏、非属性宏，走通用置空路径
			Shape: ShapeOther,
		},
	}
	src := []byte("static GTEST_ADD_REF_(int)\n  Field() { return 0; }\n")

	out := NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 全大写宏名（含实参）应被置空。
	if bytes.Contains(out, []byte("GTEST_ADD_REF_")) {
		t.Errorf("all-caps qualified function macro should be blanked: %q", out)
	}
	// 限定符与后续函数声明必须保留。
	if !bytes.Contains(out, []byte("static ")) || !bytes.Contains(out, []byte("Field() { return 0; }")) {
		t.Errorf("qualifier and following declaration must remain: %q", out)
	}
}

// TestBlankDeclLikeTypeKeywordMacro 回归 C：展开体以内置类型关键字（bool）开头的
// 声明式宏（STRINGPIECE_BINARY_PREDICATE → `bool operator<(...)`），在独占一行
// 且带分号时应被置空，避免 `operator` 等 token 残留劈裂语法。
func TestBlankDeclLikeTypeKeywordMacro(t *testing.T) {
	macros := map[string]MacroInfo{
		"STRINGPIECE_BINARY_PREDICATE": {
			Name:  "STRINGPIECE_BINARY_PREDICATE",
			Kind:  MacroFunction,
			Body:  "bool operator< (const StringPiece& lhs, const StringPiece& rhs) const { return false; }",
			Shape: ShapeOther,
		},
	}
	src := []byte("void f() {\n" +
		"  STRINGPIECE_BINARY_PREDICATE(<, <);\n" +
		"}\n")

	out := NormalizeMacrosWith(src, macros, nil)

	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	// 宏名与实参整段置空。
	if bytes.Contains(out, []byte("STRINGPIECE_BINARY_PREDICATE")) {
		t.Errorf("decl-like type-keyword macro should be blanked: %q", out)
	}
	// operator 等展开体 token 不得泄漏进源码。
	if bytes.Contains(out, []byte("operator")) {
		t.Errorf("operator token must not leak: %q", out)
	}
	// 分号保留，语句退化为合法空语句。
	if !bytes.Contains(out, []byte(";")) {
		t.Errorf("semicolon must be preserved: %q", out)
	}
	// 花括号仍平衡。
	if bytes.Count(out, []byte("{")) != bytes.Count(out, []byte("}")) {
		t.Errorf("brace imbalance: %q", out)
	}
}
