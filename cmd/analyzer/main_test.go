package main

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestResolveOutRoot(t *testing.T) {
	dir := t.TempDir()
	abs, _ := filepath.Abs(dir)

	root, out := resolveOutRoot(dir, "")
	if root != abs {
		t.Errorf("root = %q, want %q", root, abs)
	}
	if want := filepath.Join(abs, ".archlen"); out != want {
		t.Errorf("default out = %q, want %q", out, want)
	}

	explicit := filepath.Join(dir, "custom-out")
	_, out = resolveOutRoot(dir, explicit)
	want, _ := filepath.Abs(explicit)
	if out != want {
		t.Errorf("explicit out = %q, want %q", out, want)
	}
}

func TestScanFilesExcludesOutput(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.cpp"), []byte("int a;\n"), 0644); err != nil {
		t.Fatal(err)
	}
	outRoot := filepath.Join(dir, ".archlen")
	if err := os.MkdirAll(filepath.Join(outRoot, "result"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outRoot, "result", "leak.cpp"), []byte("int leak;\n"), 0644); err != nil {
		t.Fatal(err)
	}

	files, _, _, err := scanFiles(dir, `.*\.cpp$`, "", "cpp", outRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "a.cpp" {
		t.Fatalf("files = %v, want only a.cpp", files)
	}

	// 输出根等于源码根时不得排除全部文件。
	files, _, _, err = scanFiles(dir, `.*\.cpp$`, "", "cpp", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("files = %v, want a.cpp + leak.cpp", files)
	}
}

func TestLangExtensionsCpp(t *testing.T) {
	// C++ 语言族按超集扫描：纯 C 源、常用头文件变体以及模板实现文件
	// （.inl/.ipp/.tpp）都必须被默认扩展名覆盖，否则会丢失整个编译单元
	// 或模板定义。
	exts, ok := langExtensions["cpp"]
	if !ok {
		t.Fatal("langExtensions[\"cpp\"] not registered")
	}

	want := []string{".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".hh", ".hxx", ".inl", ".ipp", ".tpp"}
	sort.Strings(want)

	got := append([]string(nil), exts...)
	sort.Strings(got)

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("langExtensions[\"cpp\"] = %v, want %v", got, want)
	}
}

func TestScanFilesExcludeRegex(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"a.cpp", "src/gtest/gtest.h", "src/caffe/net.cpp"} {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("int x;\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	files, _, _, err := scanFiles(dir, `.*\.(cpp|h)$`, `src/gtest/`, "cpp", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("files = %v, want a.cpp + net.cpp", files)
	}
	for _, f := range files {
		if filepath.Base(f) == "gtest.h" {
			t.Fatalf("gtest.h should be excluded: %v", files)
		}
	}
}
