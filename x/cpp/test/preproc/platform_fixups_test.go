package preproc_test

import (
	"bytes"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treeSitterCpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
)

// TestPlatformSyntaxFixupsMatrix 穷举「宏不展开时仍须产出可解析源码」的跨平台
// 形态：命名可变参数宏、调用约定宏、内联汇编、语句前缀宏、类型实参宏、
// 属性宏、token-paste 类型宏、置空后遗留的前导逗号。
func TestPlatformSyntaxFixupsMatrix(t *testing.T) {
	fn := func(name, body string) preproc.MacroInfo {
		return preproc.MacroInfo{Name: name, Kind: preproc.MacroFunction, Body: body}
	}
	obj := func(name, body string) preproc.MacroInfo {
		return preproc.MacroInfo{Name: name, Kind: preproc.MacroObject, Body: body}
	}

	cases := []struct {
		name    string
		src     string
		macros  map[string]preproc.MacroInfo
		absent  []string
		present []string
	}{
		{
			name:    "命名可变参数-arg省略号",
			src:     "#define logf(x, fmt, arg...) do { f(x, fmt, ##arg); } while (0)\nvoid g(void);\n",
			absent:  []string{"arg..."},
			present: []string{"...", "void g(void);"},
		},
		{
			name:    "命名可变参数-首参arg省略号",
			src:     "#define allof(arg...) f(arg)\nvoid g(void);\n",
			absent:  []string{"arg..."},
			present: []string{"..."},
		},
		{
			name:    "负值-标准VA_ARGS保留",
			src:     "#define logf(fmt, ...) f(fmt, __VA_ARGS__)\nvoid g(void);\n",
			present: []string{"__VA_ARGS__"},
		},
		{
			name:    "调用约定-函数指针typedef",
			src:     "typedef int (WSAAPI* fp_t)(void);\n",
			absent:  []string{"WSAAPI"},
			present: []string{"typedef int (", "* fp_t)(void);"},
		},
		{
			name:    "调用约定-函数声明前",
			src:     "int WINAPI f(void);\n",
			absent:  []string{"WINAPI"},
			present: []string{"int ", " f(void);"},
		},
		{
			name:    "调用约定-宏定义为CC关键字",
			src:     "int __tb_cdecl__ f(void);\n",
			macros:  map[string]preproc.MacroInfo{"__tb_cdecl__": obj("__tb_cdecl__", "__cdecl")},
			absent:  []string{"__tb_cdecl__"},
			present: []string{"int ", " f(void);"},
		},
		{
			name:    "内联汇编-扩展操作数",
			src:     "void f(void) {\n    __asm__ __volatile__ (\"nop\\n\" : : \"r\"(x) : \"cc\");\n}\n",
			absent:  []string{"__asm__"},
			present: []string{"void f(void) {", "}"},
		},
		{
			name:   "内联汇编-asm语句",
			src:    "void f(void) {\n    asm volatile (\"nop\" : \"+r\"(v));\n}\n",
			absent: []string{"asm volatile"},
		},
		{
			name:    "负值-asm前缀函数名保留",
			src:     "void f(void) {\n    asmx(1);\n}\n",
			present: []string{"asmx(1);"},
		},
		{
			name:    "语句前缀宏-for包装",
			src:     "void f(void) {\n    LOOP(int, i, n) use(i);\n}\n",
			macros:  map[string]preproc.MacroInfo{"LOOP": fn("LOOP", "for (type i = 0; i < n; i++)")},
			absent:  []string{"LOOP(int, i, n)"},
			present: []string{"use(i);"},
		},
		{
			name:    "负值-普通表达式函数宏保留",
			src:     "void f(void) {\n    PLAIN(x) { int a = 1; }\n}\n",
			macros:  map[string]preproc.MacroInfo{"PLAIN": fn("PLAIN", "do_thing")},
			present: []string{"PLAIN(x)"},
		},
		{
			name:    "类型实参宏-va_arg指针类型",
			src:     "void f(void) {\n    int x = VA(a, int*);\n}\n",
			macros:  map[string]preproc.MacroInfo{"VA": fn("VA", "__builtin_va_arg(v,l)")},
			absent:  []string{"VA(a, int*)"},
			present: []string{"int x = 0"},
		},
		{
			name:    "类型实参宏-struct实参",
			src:     "void f(void) {\n    p = ALLOC(n, struct kevent);\n}\n",
			macros:  map[string]preproc.MacroInfo{"ALLOC": fn("ALLOC", "calloc(n, sizeof(t))")},
			absent:  []string{"ALLOC(n, struct kevent)"},
			present: []string{"p = 0"},
		},
		{
			name:    "负值-表达式实参宏保留",
			src:     "void f(void) {\n    x = MAX(a, b);\n}\n",
			macros:  map[string]preproc.MacroInfo{"MAX": fn("MAX", "((a)>(b)?(a):(b))")},
			present: []string{"MAX(a, b)"},
		},
		{
			name:    "属性宏-类型关键字前",
			src:     "typedef ATTR struct X { int a; } X;\n",
			macros:  map[string]preproc.MacroInfo{"ATTR": obj("ATTR", "__attribute__((aligned(8)))")},
			absent:  []string{"ATTR"},
			present: []string{"typedef ", " struct X { int a; } X;"},
		},
		{
			name:    "属性宏-结构体定义尾部",
			src:     "struct X { int a; } ATTR x;\n",
			macros:  map[string]preproc.MacroInfo{"ATTR": obj("ATTR", "__attribute__((aligned(8)))")},
			absent:  []string{"ATTR"},
			present: []string{"struct X { int a; } ", " x;"},
		},
		{
			name:    "token-paste类型宏-typedef恢复别名",
			src:     "typedef __tb_typeref__(pool);\n",
			macros:  map[string]preproc.MacroInfo{"__tb_typeref__": fn("__tb_typeref__", "struct __tb_##o##_t{int x;} const* tb_##o##_ref_t")},
			present: []string{"void tb_pool_ref_t"},
		},
		{
			name:    "负值-宏定义体内asm保留",
			src:     "#define SYS(code, r) do { __asm__ volatile(\"syscall\" : \"=a\"(r) : \"0\"(code)); } while (0)\nvoid g(void);\n",
			present: []string{"__asm__ volatile", "syscall"},
		},
		{
			name:    "负值-表达式内全大写下划线标识符保留",
			src:     "void f(void) {\n    if (m & TB_MODE_READONLY) g();\n}\n",
			present: []string{"TB_MODE_READONLY"},
		},
		{
			name:    "初始化器-置空后前导逗号",
			src:     "static X a[] =\n{\n    ITEM(a)\n,   ITEM(b)\n};\n",
			macros:  map[string]preproc.MacroInfo{"ITEM": fn("ITEM", "{ #name, x }")},
			present: []string{"ITEM(b)"},
		},
		{
			name:    "SAL对象标注-函数声明",
			src:     "int APIENTRY _tWinMain(_In_ HINSTANCE a, _In_opt_ HINSTANCE b, _In_ LPTSTR c, _In_ int d) { return 0; }\n",
			absent:  []string{"_In_", "_In_opt_"},
			present: []string{"_tWinMain(", "HINSTANCE a", "LPTSTR c", "int d"},
		},
		{
			name:    "SAL函数标注-带实参",
			src:     "void f(_In_reads_(n) const char* p, _Out_writes_(n) char* q, int n);\n",
			absent:  []string{"_In_reads_", "_Out_writes_"},
			present: []string{"const char* p", "char* q", "int n"},
		},
		{
			name:    "Emscripten-KEEPALIVE属性",
			src:     "extern \"C\" EMSCRIPTEN_KEEPALIVE void f(const char* t) { (void)t; }\n",
			absent:  []string{"EMSCRIPTEN_KEEPALIVE"},
			present: []string{"extern \"C\"", "void f(const char* t)"},
		},
		{
			name:    "Emscripten-EM_JS单行",
			src:     "EM_JS(void, canvas_free, (int id), { Module.wui.free(id); });\n",
			absent:  []string{"Module.wui", "EM_JS"},
			present: []string{"void canvas_free (int id) { }"},
		},
		{
			name:    "Emscripten-EM_JS多行",
			src:     "EM_JS(int, canvas_create, (int w, int h), {\n    return Module.wui.surface(w, h);\n});\nnamespace n { int g(); }\n",
			absent:  []string{"EM_JS", "Module.wui"},
			present: []string{"int canvas_create (int w, int h) { }", "namespace n"},
		},
		{
			name:    "Emscripten-EM_ASM语句",
			src:     "void f(void) {\n    EM_ASM({ Module.t = true; });\n}\n",
			absent:  []string{"EM_ASM", "Module.t"},
			present: []string{"0"},
		},
		{
			name:    "Emscripten-EM_ASM_INT表达式",
			src:     "int f(void) {\n    return EM_ASM_INT({ return 1 === 1; });\n}\n",
			absent:  []string{"EM_ASM_INT", "==="},
			present: []string{"return 0"},
		},
		{
			name:    "内建变参宏-va_arg类型实参",
			src:     "void f(void) {\n    out |= va_arg(valist, int32_t);\n}\n",
			absent:  []string{"int32_t"},
			present: []string{"va_arg(valist, 0"},
		},
		{
			name:    "负值-普通函数va_arg名保留",
			src:     "void f(void) {\n    my_va_arg(valist, x);\n}\n",
			present: []string{"my_va_arg(valist, x)"},
		},
		{
			name:    "内建类型实参宏-types_compatible_p",
			src:     "int f(void) {\n    return __builtin_types_compatible_p(int, float);\n}\n",
			absent:  []string{"__builtin_types_compatible_p", "float"},
			present: []string{"return 0"},
		},
		{
			name:    "内建offsetof",
			src:     "int f(void) {\n    return __builtin_offsetof(struct S, x);\n}\n",
			absent:  []string{"__builtin_offsetof"},
			present: []string{"return 0"},
		},
	}

	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			src := []byte(c.src)
			out := preproc.NormalizeMacrosWith(src, c.macros, nil)
			if len(out) != len(src) {
				t.Fatalf("length changed: %d -> %d\n%s", len(src), len(out), out)
			}
			for _, bad := range c.absent {
				if bytes.Contains(out, []byte(bad)) {
					t.Errorf("fragment %q should be blanked:\n%s", bad, out)
				}
			}
			for _, want := range c.present {
				if !bytes.Contains(out, []byte(want)) {
					t.Errorf("fragment %q lost:\n%s", want, out)
				}
			}
			parser := sitter.NewParser()
			parser.SetLanguage(sitter.NewLanguage(treeSitterCpp.Language()))
			tree := parser.Parse(out, nil)
			if nerr := countPreprocErrorNodes(tree.RootNode()); nerr != 0 {
				t.Fatalf("normalized source still has %d ERROR nodes:\n%s", nerr, out)
			}
		})
	}
}

// TestTypedefTokenPasteSyntheticIdent 验证 token-paste 类型宏归一化会通过
// SyntheticIdent 上报「非空白改写区间」及其中合成的别名：该名字不在原文中，
// Parser 据此把改写文本覆盖到解析内容上，Collector/Enricher 才能取到真实值。
func TestTypedefTokenPasteSyntheticIdent(t *testing.T) {
	src := []byte("typedef __tb_typeref__(pool);\n")
	macros := map[string]preproc.MacroInfo{
		"__tb_typeref__": {
			Name: "__tb_typeref__", Kind: preproc.MacroFunction,
			Body: "struct __tb_##object##_dummy_t{int x;} const* tb_##object##_ref_t",
		},
	}
	out, _, synth := preproc.NormalizeMacrosWithAnns(src, macros, nil)
	if len(out) != len(src) {
		t.Fatalf("length changed: %d -> %d", len(src), len(out))
	}
	if len(synth) != 1 {
		t.Fatalf("want 1 synthetic ident, got %d: %+v", len(synth), synth)
	}
	id := synth[0]
	if id.Name != "tb_pool_ref_t" {
		t.Errorf("synthetic name = %q, want tb_pool_ref_t", id.Name)
	}
	if id.Start < 0 || id.End > len(src) {
		t.Fatalf("synthetic span out of range: [%d,%d)", id.Start, id.End)
	}
	region := out[id.Start:id.End]
	if !bytes.Contains(region, []byte(id.Name)) {
		t.Errorf("synthetic span [%d,%d) = %q does not contain %q", id.Start, id.End, region, id.Name)
	}
}
