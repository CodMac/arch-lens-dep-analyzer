package preproc_test

// 本文件是宏归一化的「场景矩阵」回归测试：按缺陷类别（分类 / 应用位置 /
// 等长改写策略）穷举同类形态，统一断言
//  1) 归一化保持等长与换行数；
//  2) 归一化后的代码可被 tree-sitter-cpp 解析且无 ERROR/MISSING；
//  3) 关键宏 token 被消除、关键语义 token 被保留。
//
// testdata 位于 x/cpp/testdata/preproc/{case}/input.cpp。
// 唯一已知限制是「宏名短于目标类型关键字」的类型关键字对象宏（U → union），
// 等长约束下无法写出完整关键字，只断言不产生截断关键字。

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	testsupport "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/test"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treeSitterCpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
)

type macroScenario struct {
	caseName    string
	wantErrFree bool
	contains    []string
	notContains []string
}

func TestMacroNormalizationScenarioMatrix(t *testing.T) {
	cases := []macroScenario{
		{
			// 声明符后缀属性：const / & / noexcept(...) / override / 多宏 /
			// = default / = delete / 体内含后续调用 / [[...]] / __attribute__。
			caseName:    "macro_suffix_attributes",
			wantErrFree: true,
			contains:    []string{"void e(", "= default", "= delete", "g();"},
			notContains: []string{"MY_NOEXCEPT", "MY_ATTR", "__attribute__((noinline))"},
		},
		{
			// 行首/语句起始的未索引注解宏：后接 const/struct/自定义类型/数组/
			// static/class/enum/union/typedef/using/extern/template/析构函数。
			// 同时回归「未知返回类型 + 类外限定定义」必须保留。
			caseName:    "macro_leading_attrs",
			wantErrFree: true,
			contains:    []string{"ULONG_PTR W::nextKey()", "MYINT f();", "struct Foo", "~Q();"},
			notContains: []string{"MY_ATTR"},
		},
		{
			// 类型产出宏：decltype / 限定名 std:: / 嵌套 :: / 引用与 const 指针
			// 声明符 / 模板实参位置。
			caseName:    "macro_type_macros",
			wantErrFree: true,
			contains:    []string{"f1()", "TYPE_OF", "LIST_HEAD", "tv;"},
			notContains: []string{"ret_of(", "vec_of(", "TYPE_OF(", "LIST_HEAD("},
		},
		{
			// 字符串字面量对象宏：短名、相邻字面量拼接、宽字符、原始字符串、
			// 两个字符串宏相邻、作为独立表达式。
			caseName:    "macro_string_literals",
			wantErrFree: true,
			contains:    []string{`"a"`, "p6 ="},
			notContains: []string{"MSG", " RAW", " WS "},
		},
		{
			// 控制流宏：对象式自带条件头 + else 链、关键字-only、if constexpr、
			// 函数式守卫在非行首语句、for/while 块宏、else 对象宏、嵌套在 if 内。
			caseName:    "macro_control_flow",
			wantErrFree: true,
			contains:    []string{"else", "break;"},
			notContains: []string{"IF_DEBUG", "IF_X", "IF_CONST", "GUARD(", "LOOP", "FOREVER", "OTHERWISE"},
		},
		{
			// 名字拼接宏生成函数定义：TEST_CASE / BOOST_AUTO_TEST_CASE /
			// SCENARIO，以及普通拼接宏的类型位与表达式位用法。
			caseName:    "macro_paste_blocks",
			wantErrFree: true,
			contains:    []string{"alpha()", "beta()", "gamma()", "= 1;"},
			notContains: []string{"TEST_CASE(", "BOOST_AUTO_TEST_CASE(", "SCENARIO(", "VERSIONED_NAME("},
		},
		{
			// 声明式属性宏：前导 [[...]]、类体内无分号收尾、_Pragma 前缀、
			// 长名类型关键字对象宏；语句宏 ASSERT_EQ 必须保留。
			caseName:    "macro_decllike_attrs",
			wantErrFree: true,
			contains:    []string{"ASSERT_EQ", "union", "struct", "class K"},
			notContains: []string{"DECL_ATTR(", "PROPERTIES", "WRAP_STRUCT"},
		},
		{
			// 已知限制：宏名短于 keyword（U → union），等长约束下无法写出
			// 完整关键字，保持原 token（不得产生 "u"/"uni" 截断关键字）。
			caseName:    "macro_type_keyword_short",
			wantErrFree: false,
			contains:    []string{"U {"},
			notContains: []string{"u {", "uni ", "unio "},
		},
		{
			// 既有行为回归：可见性/属性对象宏、operator 前宏、已知类型宏、
			// emit 调用前缀。
			caseName:    "macro_regressions_existing",
			wantErrFree: true,
			contains:    []string{"operator&&", "MYINT f3();", "changed()"},
			notContains: []string{"PUGIXML_FUNCTION", "emit changed"},
		},
		{
			// 对象式宏展开为纯 lambda 捕获头：宏名等长改写为 `[&]`，
			// 调用点后的 `{...}` 成为 lambda 体。
			caseName:    "macro_lambda_introducer",
			wantErrFree: true,
			contains:    []string{"[&]", "sig +="},
			notContains: []string{"CAPTURE {"},
		},
		{
			// 类名占位函数宏：`class TEST_CLASS(name)` 保留类名、置空宏名与括号。
			caseName:    "macro_type_keyword_placeholder",
			wantErrFree: true,
			contains:    []string{"assert_that_demo"},
			notContains: []string{"TEST_CLASS(assert_that_demo)"},
		},
		{
			// 控制流头宏后跟普通语句（非块）：整段置空，保留其后的语句。
			caseName:    "macro_cf_header_only_for",
			wantErrFree: true,
			contains:    []string{"use(v);"},
			notContains: []string{"SCOPE_("},
		},
		{
			// 参数包 `...` 紧邻化 + 省略参数列表的 lambda 补 `()`。
			caseName:    "macro_param_pack_lambda_mutable",
			wantErrFree: true,
			contains:    []string{"typename... args_t", "sprintf_like"},
			notContains: []string{"typename ...args_t", "&& ... args"},
		},
		{
			// 函数名占位宏：`auto TEST_METHOD_(foo) {` 改写为 `foo()`。
			caseName:    "macro_function_name_placeholder",
			wantErrFree: true,
			contains:    []string{"with_continue()"},
			notContains: []string{"TEST_METHOD_("},
		},
		{
			// 类头尾部对象宏：基类子句宏（`: base`）与尾置返回宏（`-> ret`）。
			// 置空宏名后恢复普通类声明/函数定义。
			caseName:    "macro_class_head_suffix",
			wantErrFree: true,
			contains:    []string{"class console final", "auto make()", "class impl :", "public other"},
			notContains: []string{"STATIC_", "ASYNC_", "INTERFACE_"},
		},
		{
			// 宏生成函数声明/定义：`MACRO(ret, name, (params)) { }` / `... ;`。
			// 宏体不可展开时按调用点形态改写为普通函数（名字取形参元组前的标识符，
			// 形参取括号元组），恢复函数元素并消除 `define_method` 伪函数与级联 ERROR。
			caseName:    "macro_declaration_defs",
			wantErrFree: true,
			contains:    []string{"void speak(", "void static_speak(", " sc()"},
			notContains: []string{"DEFINE_METHOD(", "DECLARE_METHOD("},
		},
		{
			// 声明宏调用点高维形态：声明符后缀（const/&/noexcept/override/final/
			// =0/=default/=delete/尾置返回/函数 try 块）、元组后置属性实参、
			// 元组后的返回类型实参、operator/析构/模板方法名、template 前缀、
			// 函数体内同形表达式语句宏（不得改写）。
			caseName:    "macro_declaration_defs_matrix",
			wantErrFree: true,
			contains: []string{
				"void get(int i)", "void ref(int i)", "void nx(int i)",
				"void ov(int i)", "void fnl(int i)",
				"void pure(int i)", "void defd(int i)", "void deld(int i)",
				"auto tr(int i)", "auto trdef(int i)", "void ftry(int i)",
				"const;", "noexcept;", "override;", "final;",
				"= 0", "= default", "= delete", "-> int", " try {",
				"void with_attr(int a)", "void f(int a)",
				"void operator==", "~ops()", "void get<int>(int i)",
				"template <class T> void tmpl_method(T v)",
			},
			notContains: []string{"DEFINE_METHOD(", "DECLARE_METHOD(", "void x(y)"},
		},
	}

	parser := sitter.NewParser()
	if err := parser.SetLanguage(sitter.NewLanguage(treeSitterCpp.Language())); err != nil {
		t.Fatalf("set C++ language: %v", err)
	}

	for _, c := range cases {
		c := c
		t.Run(c.caseName, func(t *testing.T) {
			src := testsupport.ReadBytes(t, "preproc/"+c.caseName+"/input.cpp")
			file := filepath.Join(testsupport.TestDataDir, "preproc", c.caseName, "input.cpp")
			idx := preproc.BuildMacroIndex(filepath.Dir(file), []string{file})
			out := preproc.NormalizeMacrosWith(src, idx.ForFile(file), idx.Global())

			assertSameShape(t, src, out)

			tree := parser.Parse(out, nil)
			nerr := countPreprocParseErrors(tree.RootNode())
			if c.wantErrFree && nerr != 0 {
				t.Fatalf("normalized source still has %d parse errors:\n%s", nerr, out)
			}
			if !c.wantErrFree && nerr == 0 {
				t.Fatalf("expected known-limitation case to keep parse errors, got none:\n%s", out)
			}
			// 宏定义行本身不参与归一化（#define 体保持原样），断言只针对引用点。
			code := stripDefineLines(out)
			for _, want := range c.contains {
				if !bytes.Contains(code, []byte(want)) {
					t.Errorf("normalized output missing %q:\n%s", want, out)
				}
			}
			for _, bad := range c.notContains {
				if bytes.Contains(code, []byte(bad)) {
					t.Errorf("normalized output still contains %q:\n%s", bad, out)
				}
			}
		})
	}
}

func countPreprocParseErrors(n *sitter.Node) int {
	if n == nil {
		return 0
	}
	count := 0
	if n.IsError() || n.Kind() == "ERROR" || n.IsMissing() {
		count++
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		count += countPreprocParseErrors(n.Child(i))
	}
	return count
}

// stripDefineLines 去掉 #define 行，仅保留引用点，供 token 断言使用。
func stripDefineLines(b []byte) []byte {
	var out bytes.Buffer
	start := 0
	for start < len(b) {
		end := bytes.IndexByte(b[start:], 10)
		if end < 0 {
			end = len(b)
		} else {
			end += start
		}
		line := b[start:end]
		if !bytes.HasPrefix(bytes.TrimSpace(line), []byte("#define")) {
			out.Write(line)
			out.WriteByte(10)
		}
		start = end + 1
	}
	return out.Bytes()
}
