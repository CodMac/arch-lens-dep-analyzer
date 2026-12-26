package preproc_test

// 本文件为两处 C++ 预处理宏缺陷修复的回归单元测试，刻意独立成文件，
// 避免与并行重构中的既有 preproc_macro_test.go 产生混合改动。
//
// 修复点 1：blankStandaloneFunctionMacro 允许宏名与左括号之间存在空白。
//   `JUCE_DECLARE_NON_COPYABLE_WITH_LEAK_DETECTOR (Foo)` 独占一行且无分号时，
//   旧实现因中间空白找不到 `(`，不置空该行，tree-sitter 把它当声明并吞掉类体
//   结尾的 `};`，导致整个类作用域塌陷。修复后该行应被等长置空。
//
// 修复点 2：newMacroTable 的全局并集（skipKeywords=true）不再合并
//   「小写普通标识符 + 声明限定符/属性/内置类型宏体」（如 zlib 的
//   `#define local static`）；但翻译单元宏表（Options.Macros）仍照常生效。

import (
	"bytes"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	testsupport "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
)

// TestBlankStandaloneFunctionMacroWithSpaceBeforeParen 覆盖修复点 1：
// 宏名与左括号间有空白、独占一行且无分号时，投影结果中该宏调用区间被等长
// 置空为空格，类体闭合 `};` 与其后的 `void after();` 保持完整。
func TestBlankStandaloneFunctionMacroWithSpaceBeforeParen(t *testing.T) {
	src := []byte(
		"class Foo {\n" +
			"    void before();\n" +
			"    JUCE_DECLARE_NON_COPYABLE_WITH_LEAK_DETECTOR (Foo)\n" +
			"};\n" +
			"void after();\n")
	out := preproc.Project(src).Source

	// 等长投影：长度必须不变。
	if len(out) != len(src) {
		t.Fatalf("投影长度变化: %d -> %d", len(src), len(out))
	}
	// 宏名与调用整体被置空。
	if bytes.Contains(out, []byte("JUCE_DECLARE_NON_COPYABLE_WITH_LEAK_DETECTOR")) {
		t.Fatalf("独占一行的函数式宏应被置空，实际仍存在: %q", out)
	}

	// 逐行校验：原宏所在行现在应全部为空格（等长置空，保留换行）。
	srcLines := strings.Split(string(src), "\n")
	outLines := strings.Split(string(out), "\n")
	if len(srcLines) != len(outLines) {
		t.Fatalf("行数变化: %d -> %d", len(srcLines), len(outLines))
	}
	foundMacroLine := false
	for i, sLine := range srcLines {
		if strings.Contains(sLine, "JUCE_DECLARE_NON_COPYABLE_WITH_LEAK_DETECTOR") {
			foundMacroLine = true
			oLine := outLines[i]
			if strings.TrimSpace(oLine) != "" {
				t.Fatalf("第 %d 行应被置空为空格，实际为 %q", i+1, oLine)
			}
			if len(oLine) != len(sLine) {
				t.Fatalf("第 %d 行置空后长度应不变: %d -> %d", i+1, len(sLine), len(oLine))
			}
		}
	}
	if !foundMacroLine {
		t.Fatalf("测试用例源码中未找到目标宏行，用例设计失效")
	}

	// 类体闭合与其后声明必须保持，证明类作用域未塌陷。
	if !bytes.Contains(out, []byte("};\nvoid after();")) {
		t.Fatalf("类体闭合 `};` 与后续声明丢失，作用域塌陷: %q", out)
	}
	if !bytes.Contains(out, []byte("void before();")) {
		t.Fatalf("类体内既有成员 `void before();` 丢失: %q", out)
	}
}

// TestGlobalMacroTableSkipsKeywordBodyObjectMacro 覆盖修复点 2 的「跳过」分支：
// 当「小写普通标识符 → 声明限定符」（local -> static）的宏只存在于项目级
// GlobalMacros 并集中时，不应被合并进宏表，同名变量 local 必须原样保留。
func TestGlobalMacroTableSkipsKeywordBodyObjectMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/local_keyword_macro.cpp")
	opts := preproc.Options{
		Pass:         preproc.PassFirst,
		KeepIncludes: true,
		GlobalMacros: map[string]preproc.MacroInfo{
			// Shape 取 ShapeAttribute，模拟真实宏索引对 `static` 宏体的分类；
			// 若被错误合并，blankAttributeObjectMacros 会把每个 local 置空。
			"local": {Name: "local", Kind: preproc.MacroObject, Body: "static", Shape: preproc.ShapeAttribute},
		},
	}
	out := preproc.ProjectWithOptions(src, opts).Source

	if len(out) != len(src) {
		t.Fatalf("投影长度变化: %d -> %d", len(src), len(out))
	}
	if !bytes.Contains(out, []byte("int local = 1")) {
		t.Fatalf("全局并集不应置空同名变量声明 `int local = 1`，实际: %q", out)
	}
	if !bytes.Contains(out, []byte("use (local)")) {
		t.Fatalf("全局并集不应置空同名变量使用 `use (local)`，实际: %q", out)
	}
}

// TestTranslationUnitMacroTableStillAppliesKeywordBodyObjectMacro 覆盖修复点 2 的
// 「仍然生效」分支：同一 `local -> static` 宏放在翻译单元宏表 Options.Macros 时，
// 仍按对象式属性宏处理，其同名标识符被等长置空。
func TestTranslationUnitMacroTableStillAppliesKeywordBodyObjectMacro(t *testing.T) {
	src := testsupport.ReadBytes(t, "preproc/local_keyword_macro.cpp")
	opts := preproc.Options{
		Pass:         preproc.PassFirst,
		KeepIncludes: true,
		Macros: map[string]preproc.MacroInfo{
			"local": {Name: "local", Kind: preproc.MacroObject, Body: "static", Shape: preproc.ShapeAttribute},
		},
	}
	out := preproc.ProjectWithOptions(src, opts).Source

	if len(out) != len(src) {
		t.Fatalf("投影长度变化: %d -> %d", len(src), len(out))
	}
	// 翻译单元宏表中的 local 仍生效：声明与使用处的 local 均被置空。
	if bytes.Contains(out, []byte("int local = 1")) {
		t.Fatalf("翻译单元宏表应置空 local，实际声明仍在: %q", out)
	}
	if bytes.Contains(out, []byte("use (local)")) {
		t.Fatalf("翻译单元宏表应置空 local，实际使用仍在: %q", out)
	}
	if bytes.Equal(out, src) {
		t.Fatalf("翻译单元宏表应改变投影结果，实际与原文完全一致: %q", out)
	}
}
