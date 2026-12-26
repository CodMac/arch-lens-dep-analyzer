package preproc_test

// 头文件定义的小写函数式宏是跨 TU 公共宏，不能被项目级并集的「实现文件局部
// 宏」去噪规则丢弃。否则 `BLOCK_SCOPE_` → `USING_` → `for` 的别名链在其它
// 翻译单元断链，控制流归一化失效并产生 tree-sitter ERROR。

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	testsupport "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treeSitterCpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
)

func TestHeaderDefinedMacroUnionRetained(t *testing.T) {
	dir := filepath.Join(testsupport.TestDataDir, "preproc", "header_macro_union")
	hdr := filepath.Join(dir, "macros.h")
	use := filepath.Join(dir, "use.cpp")
	src := testsupport.ReadBytes(t, "preproc/header_macro_union/use.cpp")

	// 只把 use.cpp 作为翻译单元文件，但宏索引需同时扫描头文件。
	idx := preproc.BuildMacroIndex(dir, []string{hdr, use})
	out := preproc.NormalizeMacrosWith(src, idx.ForFile(use), idx.Global())

	assertSameShape(t, src, out)

	parser := sitter.NewParser()
	if err := parser.SetLanguage(sitter.NewLanguage(treeSitterCpp.Language())); err != nil {
		t.Fatalf("set C++ language: %v", err)
	}
	tree := parser.Parse(out, nil)
	if nerr := countPreprocParseErrors(tree.RootNode()); nerr != 0 {
		t.Fatalf("normalized source still has %d parse errors:\n%s", nerr, out)
	}

	code := stripDefineLines(out)
	// 控制流头宏被置空，其后的语句保留为普通语句。
	if bytes.Contains(code, []byte("BLOCK_SCOPE_(")) {
		t.Errorf("header-defined control-flow macro not normalized:\n%s", out)
	}
	if !bytes.Contains(code, []byte("write_line(values);")) {
		t.Errorf("following statement of control-flow macro lost:\n%s", out)
	}
	// 完整语句宏（do{}while(0)）不应被置空。
	if !bytes.Contains(code, []byte("CHECK_(values == 0);")) {
		t.Errorf("complete statement macro should be preserved:\n%s", out)
	}
}
