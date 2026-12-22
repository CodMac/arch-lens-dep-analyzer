package collector

import (
	"fmt"
	"strings"
	"testing"

	javast "github.com/CodMac/arch-lens-dep-analyzer/x/java/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/symbol_resolver"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treeSitterJava "github.com/tree-sitter/tree-sitter-java/bindings/go"
)

// parseJava 用 tree-sitter 解析内存 Java 源码（复刻 x/java 解析器，避免测试跨包引入聚合注册造成循环）。
func parseJava(t *testing.T, path, content string) *javast.SourceFile {
	t.Helper()
	parser := sitter.NewParser()
	defer parser.Close()
	lang := sitter.NewLanguage(treeSitterJava.Language())
	if err := parser.SetLanguage(lang); err != nil {
		t.Fatalf("set java language: %v", err)
	}
	tree := parser.Parse([]byte(content), nil)
	if tree == nil {
		t.Fatalf("tree-sitter failed to parse %s", path)
	}
	return javast.NewSourceFile(path, []byte(content), tree)
}

// TestCollectDefinitions_ShallowAST 回归：正常浅层源码完整收集类/方法/变量，深度预算不误伤。
func TestCollectDefinitions_ShallowAST(t *testing.T) {
	src := `class Shallow { void m() { int x = (((1))); } }`
	sf := parseJava(t, "Shallow.java", src)
	defer sf.Close()

	fc, err := New(symbol_resolver.New()).CollectDefinitions(sf)
	if err != nil {
		t.Fatalf("CollectDefinitions error: %v", err)
	}
	if fc == nil {
		t.Fatal("CollectDefinitions returned nil FileContext")
	}
	for _, qn := range []string{"Shallow", "Shallow.m()", "Shallow.m().x"} {
		if _, ok := fc.FindByQualifiedName(qn); !ok {
			t.Errorf("definition not found: %s", qn)
		}
	}
}

// TestCollectSingleSegmentPackage 回归：单段包名（`package p;`）在 tree-sitter-java
// 中是 identifier（非 scoped_identifier，也无 name 字段），必须被识别；
// 否则整个文件被误当作默认包，QN 丢失包前缀并与其他文件的同名类错误合并。
func TestCollectSingleSegmentPackage(t *testing.T) {
	src := `package p;
class CrossA {
    class Helper {}
}`
	sf := parseJava(t, "a/CrossA.java", src)
	defer sf.Close()

	fc, err := New(symbol_resolver.New()).CollectDefinitions(sf)
	if err != nil {
		t.Fatalf("CollectDefinitions error: %v", err)
	}
	if _, ok := fc.FindByQualifiedName("p.CrossA"); !ok {
		t.Errorf("expected package-qualified QN p.CrossA, not found")
	}
	if _, ok := fc.FindByQualifiedName("p.CrossA.Helper"); !ok {
		t.Errorf("expected nested QN p.CrossA.Helper, not found")
	}
	if _, ok := fc.FindByQualifiedName("CrossA"); ok {
		t.Errorf("unexpected default-package QN CrossA")
	}
}

// TestCollectDefinitions_DeepASTNoPanic 断言深度超过 maxASTDepth 的嵌套表达式
// 不会导致 panic/栈溢出，CollectDefinitions 正常返回且浅层类型仍被收集。
func TestCollectDefinitions_DeepASTNoPanic(t *testing.T) {
	if maxASTDepth != 512 {
		t.Errorf("maxASTDepth = %d, want 512", maxASTDepth)
	}

	const depth = 1200
	expr := strings.Repeat("(", depth) + "1" + strings.Repeat(")", depth)
	src := fmt.Sprintf("class Deep { void m() { int x = %s; } }", expr)

	sf := parseJava(t, "Deep.java", src)
	defer sf.Close()

	fc, err := New(symbol_resolver.New()).CollectDefinitions(sf)
	if err != nil {
		t.Fatalf("CollectDefinitions error on deep AST: %v", err)
	}
	if fc == nil {
		t.Fatal("CollectDefinitions returned nil FileContext on deep AST")
	}
	// 类声明位于浅层，必须在深度截断前被收集。
	if elem, ok := fc.FindByQualifiedName("Deep"); !ok {
		t.Errorf("deep AST: class Deep not collected")
	} else if string(elem.Element.Kind) != "CLASS" {
		t.Errorf("Deep kind = %s, want CLASS", elem.Element.Kind)
	}
}
