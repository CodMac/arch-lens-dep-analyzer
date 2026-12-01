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
