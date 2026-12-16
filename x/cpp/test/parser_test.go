package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	cpp "github.com/CodMac/arch-lens-dep-analyzer/x/cpp"
)

// TestParseFileNormalizesCRLF 源码换行归一化：CRLF 与 LF 输入解析后内容一致，
// 避免不同机器的检出换行风格传导到 AST 文本与 e2e golden。
func TestParseFileNormalizesCRLF(t *testing.T) {
	dir := t.TempDir()
	crlf := filepath.Join(dir, "a.cpp")
	if err := os.WriteFile(crlf, []byte("int f() {\r\n  return 1;\r\n}\r\n"), 0644); err != nil {
		t.Fatal(err)
	}
	lf := filepath.Join(dir, "b.cpp")
	if err := os.WriteFile(lf, []byte("int f() {\n  return 1;\n}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	parser := (&cpp.CppParserFactory{}).NewParser()
	defer parser.Close()

	crlfFile, err := parser.ParseFile(crlf)
	if err != nil {
		t.Fatal(err)
	}
	lfFile, err := parser.ParseFile(lf)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(crlfFile.Content()), "\r") {
		t.Fatalf("CRLF source not normalized: %q", crlfFile.Content())
	}
	if string(crlfFile.Content()) != string(lfFile.Content()) {
		t.Fatalf("CRLF/LF content differ after normalization:\n%q\n%q", crlfFile.Content(), lfFile.Content())
	}
}

// TestParseFileRecoversShiftMacroCall 覆盖 tree-sitter C++ grammar 的歧义：
// `CHECK_LE(num_axes(), 4)\n    << "msg";` 会被误判为声明并整体丢弃。
// 解析层用等长括号归一化恢复该调用，且不得改变原始源码与行号。
func TestParseFileRecoversShiftMacroCall(t *testing.T) {
	src := "int num_axes();\n" +
		"void f(int x) {\n" +
		"  CHECK_LE(num_axes(), 4)\n" +
		"      << \"msg\";\n" +
		"}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "a.cpp")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}

	parser := (&cpp.CppParserFactory{}).NewParser()
	defer parser.Close()
	sf, err := parser.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(sf.Content()) != src {
		t.Fatalf("source content must stay unchanged, got %q", sf.Content())
	}

	calls := map[string]int{}
	var walk func(n coreast.Node)
	walk = func(n coreast.Node) {
		if n == nil {
			return
		}
		if n.Kind() == "call_expression" {
			if fn := n.ChildByFieldName("function"); fn != nil {
				calls[strings.TrimSpace(fn.Utf8Text(sf.Content()))] = int(n.StartPoint().Row) + 1
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(sf.Root())

	if line, ok := calls["CHECK_LE"]; !ok || line != 3 {
		t.Fatalf("CHECK_LE call not recovered on line 3: %v", calls)
	}
	if line, ok := calls["num_axes"]; !ok || line != 3 {
		t.Fatalf("inner num_axes() call not recovered on line 3: %v", calls)
	}
}

// TestParseFilePragmaInInitializerList 覆盖成员初始化列表中间夹 #pragma 的情形：
// tree-sitter 会因预处理指令劈裂语法结构，把构造函数体误判为 namespace 结束，
// 导致后续定义丢失外层 namespace 前缀。置空 #pragma 行后应恢复正确嵌套。
func TestParseFilePragmaInInitializerList(t *testing.T) {
	src := "namespace outer {\n" +
		"namespace inner {\n" +
		"struct S { S(); int a; };\n" +
		"S::S()\n" +
		"    : a(0)\n" +
		"#ifdef _MSC_VER\n" +
		"# pragma warning(push)\n" +
		"#endif\n" +
		"    {}\n" +
		"void later() {}\n" +
		"}\n" +
		"}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "a.cpp")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}

	parser := (&cpp.CppParserFactory{}).NewParser()
	defer parser.Close()
	sf, err := parser.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(sf.Content()) != src {
		t.Fatalf("source content must stay unchanged")
	}

	found := false
	var walk func(n coreast.Node)
	walk = func(n coreast.Node) {
		if n == nil {
			return
		}
		if n.Kind() == "function_definition" {
			if d := n.ChildByFieldName("declarator"); d != nil &&
				strings.Contains(d.Utf8Text(sf.Content()), "later") {
				found = true
				ns := ""
				for a := n.Parent(); a != nil; a = a.Parent() {
					if a.Kind() == "namespace_definition" {
						if nn := a.ChildByFieldName("name"); nn != nil {
							ns = nn.Utf8Text(sf.Content())
						}
						break
					}
				}
				if ns != "inner" {
					t.Fatalf("later() must stay in namespace inner, got ancestor %q", ns)
				}
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(sf.Root())
	if !found {
		t.Fatal("later() not parsed")
	}
}

// TestParseFileRecoversDtorTemplateArgs 覆盖类外析构定义带模板实参：
// `Foo<Dtype>::~Foo<Dtype>() {}` 会被 tree-sitter 判为 ERROR 而丢失整个定义。
// 解析层用等长归一化恢复为 function_definition，且不得改变原始源码。
func TestParseFileRecoversDtorTemplateArgs(t *testing.T) {
	src := "template <typename Dtype>\n" +
		"class Foo { public: ~Foo(); };\n" +
		"template <typename Dtype>\n" +
		"Foo<Dtype>::~Foo<Dtype>() {}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "a.cpp")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}

	parser := (&cpp.CppParserFactory{}).NewParser()
	defer parser.Close()
	sf, err := parser.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(sf.Content()) != src {
		t.Fatalf("source content must stay unchanged, got %q", sf.Content())
	}

	var defs, dtors int
	var walk func(n coreast.Node)
	walk = func(n coreast.Node) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case "function_definition":
			defs++
		case "destructor_name":
			dtors++
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i))
		}
	}
	walk(sf.Root())

	if defs != 1 {
		t.Fatalf("expected 1 function_definition (out-of-class dtor), got %d", defs)
	}
	if dtors != 2 {
		t.Fatalf("expected 2 destructor_name (decl + def), got %d", dtors)
	}
}
