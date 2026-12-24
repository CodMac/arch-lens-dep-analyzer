package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/engine"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	_ "github.com/CodMac/arch-lens-dep-analyzer/x/cpp"
	_ "github.com/CodMac/arch-lens-dep-analyzer/x/java"
)

// runLangPipeline 写临时文件并跑完整流水线（Collect 含路径相对化与跨文件归一化）。
func runLangPipeline(t *testing.T, lang core.Language, files map[string]string) *engine.EngineContext {
	t.Helper()
	dir := t.TempDir()
	paths := make([]string, 0, len(files))
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	impl, err := core.Get(lang)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := engine.RunDefault(engine.Config{
		Language:    lang,
		RootPath:    dir,
		FilePaths:   paths,
		Concurrency: 4,
		FilterLevel: core.LevelRaw,
	}, func() (core.Parser, error) {
		return impl.Parser.NewParser(), nil
	})
	if err != nil {
		t.Fatalf("run pipeline: %v", err)
	}
	return ec
}

// TestFileIndexRebuiltAfterPathNormalization 引擎在把 File 元素 QN 从绝对路径改为
// 相对路径后，必须重建该文件的派生索引；否则文件内 FindByQualifiedName(相对路径)
// 仍按旧绝对路径命中失败，与 Definitions() 脱节。
func TestFileIndexRebuiltAfterPathNormalization(t *testing.T) {
	ec := runLangPipeline(t, core.LangJava, map[string]string{
		"a.java": "package p; class A { void f() {} }\n",
	})

	fc, ok := ec.GC.FileContext("a.java")
	if !ok {
		t.Fatal("file context a.java not registered")
	}
	entry, ok := fc.FindByQualifiedName("a.java")
	if !ok {
		t.Fatal("文件内索引未按相对路径重建：FindByQualifiedName(a.java) 未命中")
	}
	if entry.Element.Kind != model.File {
		t.Fatalf("File 元素 Kind=%s", entry.Element.Kind)
	}
	// 旧绝对路径键不应残留（索引必须与最终 Definitions 一致）。
	for _, d := range fc.Definitions() {
		if d.Element.Kind != model.File {
			continue
		}
		if strings.ContainsAny(d.Element.QualifiedName, "\\") || filepath.IsAbs(d.Element.QualifiedName) {
			t.Fatalf("File QN 未相对化: %q", d.Element.QualifiedName)
		}
	}
}

// TestCppFileIndexRebuiltAfterKindNormalization 跨文件归一化把 namespace 作用域外的
// 限定名函数从 Method 归正为 Function 后，文件 kindMap 必须同步；否则文件内
// FindByKind(Function) 查不到该函数，而全局索引能查到，二者不一致。
func TestCppFileIndexRebuiltAfterKindNormalization(t *testing.T) {
	ec := runLangPipeline(t, core.LangCPP, map[string]string{
		"ns.hpp": "namespace ns { int g(); }\n",
		"c.cpp":  "void ns::f() {}\n",
	})

	fc, ok := ec.GC.FileContext("c.cpp")
	if !ok {
		t.Fatal("file context c.cpp not registered")
	}
	var found *model.CodeElement
	if defs, ok := fc.FindByKind(model.Function); ok {
		for _, d := range defs {
			if d.Element.Name == "f" {
				found = d.Element
			}
		}
	}
	if found == nil {
		t.Fatal("归一化后文件 kindMap 未重建：FindByKind(Function) 查不到 ns::f")
	}
	if defs, ok := fc.FindByKind(model.Method); ok {
		for _, d := range defs {
			if d.Element.Name == "f" && strings.HasPrefix(d.Element.QualifiedName, "ns::") {
				t.Fatalf("归一化后 ns::f 仍留在 Method 桶: %q", d.Element.QualifiedName)
			}
		}
	}
	// 全局索引必须与文件索引一致。
	if g, ok := ec.GC.FindByQualifiedName(found.QualifiedName); !ok || g.Element.Kind != model.Function {
		t.Fatalf("全局索引 Kind=%v ok=%v, want Function", g, ok)
	}
}

// TestCppFileIndexRebuiltAfterPrefixCompletion 类外定义裸首段被补全为完整类型 QN 后，
// 文件 qualifiedNameMap 必须用新 QN 建键；否则文件内查找失败会回退全局主索引，
// 跨翻译单元同名时可能串到别的文件。
func TestCppFileIndexRebuiltAfterPrefixCompletion(t *testing.T) {
	ec := runLangPipeline(t, core.LangCPP, map[string]string{
		"a.hpp": "namespace muduo { namespace net { struct Buffer { static const char kCRLF; }; } }\n",
		"b.cpp": "const char Buffer::kCRLF = '\\n';\n",
	})

	fc, ok := ec.GC.FileContext("b.cpp")
	if !ok {
		t.Fatal("file context b.cpp not registered")
	}
	entry, ok := fc.FindByQualifiedName("muduo::net::Buffer::kCRLF")
	if !ok {
		t.Fatalf("补全前缀后文件 qualifiedNameMap 未重建：新 QN 未命中；现有=%v", fileQNs(fc))
	}
	if entry.Element.Path != "b.cpp" {
		t.Fatalf("命中元素 Path=%q, want b.cpp", entry.Element.Path)
	}
	// 补全前的裸首段键不应再命中（索引需与最终 Definitions 一致）。
	if _, ok := fc.FindByQualifiedName("Buffer::kCRLF"); ok {
		t.Fatal("补全后旧 QN Buffer::kCRLF 仍在文件索引中")
	}
}

func fileQNs(fc core.FileContext) []string {
	var out []string
	for _, d := range fc.Definitions() {
		out = append(out, d.Element.QualifiedName)
	}
	return out
}
