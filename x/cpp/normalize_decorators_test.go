package cpp

import (
	"bytes"
	"strings"
	"testing"
)

// TestNormalizeDeclarationDecorators 覆盖「装饰行（裸宏调用/@指令）紧跟声明」的
// 全部声明关键字，以及连续装饰行、对象式宏、负例（不应误置空）。
func TestNormalizeDeclarationDecorators(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		wantB string // 期望被置空的装饰 token（不出现）
		keep  string // 必须保留的声明关键字
	}{
		{"namespace-call", "DECL(x)\nnamespace N { int a; }\n", "DECL", "namespace"},
		{"class-call", "DECL(x)\nclass C { int a; };\n", "DECL", "class"},
		{"struct-call", "DECL(x)\nstruct S { int b; };\n", "DECL", "struct"},
		{"union-call", "DECL(x)\nunion U { int i; };\n", "DECL", "union"},
		{"enum-call", "DECL(x)\nenum E { A, B };\n", "DECL", "enum"},
		{"template-call", "DECL(x)\ntemplate <class T> T f(T v) { return v; }\n", "DECL", "template"},
		{"typedef-call", "DECL(x)\ntypedef int MyInt;\n", "DECL", "typedef"},
		{"using-call", "DECL(x)\nusing AliasT = int;\n", "DECL", "using"},
		{"extern-call", "DECL(x)\nextern \"C\" { int cfun(); }\n", "DECL", "extern"},
		{"static-call", "DECL(x)\nstatic int g;\n", "DECL", "static"},
		{"constexpr-call", "DECL(x)\nconstexpr int k = 0;\n", "DECL", "constexpr"},
		{"consteval-call", "DECL(x)\nconsteval int f() { return 0; }\n", "DECL", "consteval"},
		{"constinit-call", "DECL(x)\nconstinit int g = 0;\n", "DECL", "constinit"},
		{"inline-call", "DECL(x)\ninline int f() { return 0; }\n", "DECL", "inline"},
		{"export-call", "DECL(x)\nexport module M;\n", "DECL", "export"},
		{"threadlocal-call", "DECL(x)\nthread_local int t = 0;\n", "DECL", "thread_local"},
		{"virtual-call", "DECL(x)\nvirtual void f();\n", "DECL", "virtual"},
		{"explicit-call", "DECL(x)\nexplicit Widget(int v);\n", "DECL", "explicit"},
		{"friend-call", "DECL(x)\nfriend void f();\n", "DECL", "friend"},
		// 装饰行紧跟析构/运算符声明器（恢复能力差，必须置空）。
		{"objlike-before-dtor", "M\n~D();\n", "M", "~D()"},
		{"call-before-operator", "DECL(x)\noperator bool() const;\n", "DECL", "operator"},
		// 装饰行紧跟类体访问说明符：Q_OBJECT 等宏被置空，public/private 原样保留。
		{"objlike-before-public", "Q_OBJECT\npublic:\n  void f();\n", "Q_OBJECT", "public"},
		{"call-before-private", "DECL(x)\nprivate:\n  int a;\n", "DECL", "private"},
		{"objlike-before-protected", "M\nprotected:\n  int b;\n", "M", "protected"},
		{"objlike-namespace", "QT_BEGIN_NAMESPACE\nnamespace N { int a; }\n", "QT_BEGIN_NAMESPACE", "namespace"},
		{"objlike-static", "QT_EXPORT\nstatic int g;\n", "QT_EXPORT", "static"},
		{"at-directive", "@end\nnamespace N { int a; }\n", "@end", "namespace"},
		{"consecutive-calls", "A(x)\nB(y)\n\nnamespace N { int a; }\n", "A", "namespace"},
		{"call-then-objlike", "A(x)\nOBJ\nnamespace N { int a; }\n", "OBJ", "namespace"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := normalizeDeclarationDecorators([]byte(tc.in))
			if len(out) != len(tc.in) {
				t.Fatalf("length changed: %d -> %d (must stay equal for byte offsets)", len(tc.in), len(out))
			}
			if got := strings.Count(string(out), "\n"); got != strings.Count(tc.in, "\n") {
				t.Fatalf("newline count changed: want %d got %d", strings.Count(tc.in, "\n"), got)
			}
			if bytes.Contains(out, []byte(tc.wantB+"(")) || bytes.Contains(out, []byte(tc.wantB+"\n")) {
				t.Errorf("decorator %q not blanked: %q", tc.wantB, string(out))
			}
			// 声明关键字必须原样保留；被置空处只变空格，不残留装饰 token。
			if !bytes.Contains(out, []byte(tc.keep)) {
				t.Errorf("declaration keyword %q lost: %q", tc.keep, string(out))
			}
		})
	}
}

// TestNormalizeDeclarationDecoratorsNegatives 负例：不得误置空合法语句。
func TestNormalizeDeclarationDecoratorsNegatives(t *testing.T) {
	unchanged := []string{
		// 裸调用后跟具体类型/表达式，不是声明关键字：保持原样。
		"foo();\nint x = 0;\n",
		"LOG(msg)\nreturn value;\n",
		// 调用后同一行仍有代码：不是「独立装饰行」。
		"DECL(x) int y;\n",
		// 类体内连续以分号收尾的构造函数/成员函数声明是合法 C++ 声明，即便后面
		// 紧跟 `explicit` 等声明关键字，也不得被当作装饰宏行置空。
		"class Widget {\npublic:\n  Widget();\n  Widget(int v);\n  explicit Widget(const char* n);\n};\n",
		"void f();\nclass C { int a; };\n",
		// 裸调用后跟普通标识符（类型名/构造名）不置空：可能块作用域内的语句式宏，
		// tree-sitter 亦能恢复到正确声明名。
		"CALL(x)\nFoo y;\n",
		// 访问说明符本身不是装饰行（`public:` / `private:` 保持原样）。
		"public:\n  void f();\n",
		"private:\n  int a;\n",
		// #define 续行体不得被当作装饰行。
		"#define FOO \\\n  BAR\nclass C { int a; };\n",
	}
	for i, in := range unchanged {
		out := normalizeDeclarationDecorators([]byte(in))
		if string(out) != in {
			t.Errorf("case %d unexpectedly modified:\n in=%q\nout=%q", i, in, string(out))
		}
	}
}
