package preproc_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// TestNormalizeMacrosEOLPipelineInvariant 断言「先归一化换行再归一化宏」这一步
// 与检出环境的换行风格无关：同一份源码以 LF / CRLF 读入，产出完全相同的归一化
// 文本、合成区间与宏标注。Parser 在调用宏归一化前会先做 core.NormalizeEOL，本用例
// 复刻该顺序，防止不同机器刷新 golden 时出现 CRLF/LF 差异。
func TestNormalizeMacrosEOLPipelineInvariant(t *testing.T) {
	src := []byte(
		"#define DECL_ATTR(x) __attribute__((x))\n" +
			"#define LOG(fmt, arg...) do { log(fmt, ##arg); } while (0)\n" +
			"DECL_ATTR(unused) int f(int a, int b);\n" +
			"typedef __tb_typeref__(pool);\n" +
			"void g(void) {\n" +
			"    LOG(\"x\", a);\n" +
			"    typeof(a) y;\n" +
			"}\n")
	macros := map[string]preproc.MacroInfo{
		"DECL_ATTR":      {Name: "DECL_ATTR", Kind: preproc.MacroFunction, Body: "__attribute__((x))"},
		"LOG":            {Name: "LOG", Kind: preproc.MacroFunction, Body: "do { log(fmt, ##arg); } while (0)"},
		"__tb_typeref__": {Name: "__tb_typeref__", Kind: preproc.MacroFunction, Body: "struct __tb_##object##_dummy_t{int x;} const* tb_##object##_ref_t"},
	}
	crlf := bytes.ReplaceAll(src, []byte("\n"), []byte("\r\n"))

	run := func(raw []byte) ([]byte, []preproc.MacroAnn, []preproc.SyntheticIdent) {
		lf := core.NormalizeEOL(raw)
		return preproc.NormalizeMacrosWithAnns(lf, macros, nil)
	}
	lfOut, lfAnns, lfSynth := run(src)
	crlfOut, crlfAnns, crlfSynth := run(crlf)

	if !bytes.Equal(lfOut, crlfOut) {
		t.Fatalf("normalized output differs by EOL:\nLF  : %q\nCRLF: %q", lfOut, crlfOut)
	}
	if !reflect.DeepEqual(lfAnns, crlfAnns) {
		t.Fatalf("macro annotations differ by EOL:\nLF  : %+v\nCRLF: %+v", lfAnns, crlfAnns)
	}
	if !reflect.DeepEqual(lfSynth, crlfSynth) {
		t.Fatalf("synthetic idents differ by EOL:\nLF  : %+v\nCRLF: %+v", lfSynth, crlfSynth)
	}
}

// TestBuildMacroIndexEOLInvariant 断言宏预扫对 CRLF/LF 检出等价：同源文件以
// 两种换行风格落盘，构建出的全局宏表与按文件宏表完全一致（宏体不含 \r）。
func TestBuildMacroIndexEOLInvariant(t *testing.T) {
	const header = "#define DECL_ATTR(x) __attribute__((x))\n#define LOG(fmt, arg...) do { log(fmt, ##arg); } while (0)\n"
	const source = "DECL_ATTR(unused) int f(void);\nvoid g(void) { LOG(\"x\", 1); }\n"

	build := func(toCRLF bool) (*preproc.MacroIndex, string) {
		t.Helper()
		dir := t.TempDir()
		conv := func(s string) []byte {
			b := []byte(s)
			if toCRLF {
				return bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
			}
			return b
		}
		h := filepath.Join(dir, "defs.h")
		c := filepath.Join(dir, "use.cpp")
		if err := os.WriteFile(h, conv(header), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(c, conv(source), 0644); err != nil {
			t.Fatal(err)
		}
		return preproc.BuildMacroIndex(dir, []string{h, c}), c
	}

	idxLF, useLF := build(false)
	idxCRLF, useCRLF := build(true)

	// DefFile 是绝对路径，两个临时目录不同；比较宏语义时置空。
	blankDefFile := func(m map[string]preproc.MacroInfo) map[string]preproc.MacroInfo {
		out := make(map[string]preproc.MacroInfo, len(m))
		for k, v := range m {
			v.DefFile = ""
			out[k] = v
		}
		return out
	}
	if !reflect.DeepEqual(blankDefFile(idxLF.Global()), blankDefFile(idxCRLF.Global())) {
		t.Fatalf("global macro table differs by EOL:\nLF  : %+v\nCRLF: %+v",
			idxLF.Global(), idxCRLF.Global())
	}
	if !reflect.DeepEqual(blankDefFile(idxLF.ForFile(useLF)), blankDefFile(idxCRLF.ForFile(useCRLF))) {
		t.Fatalf("per-file macro table differs by EOL:\nLF  : %+v\nCRLF: %+v",
			idxLF.ForFile(useLF), idxCRLF.ForFile(useCRLF))
	}
	// 宏体不得残留 \r。
	for _, m := range idxCRLF.Global() {
		if bytes.ContainsRune([]byte(m.Body), '\r') {
			t.Fatalf("macro %q body contains CR after CRLF scan: %q", m.Name, m.Body)
		}
	}
}
