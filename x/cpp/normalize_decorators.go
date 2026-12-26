package cpp

import (
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/scan"
)

// 本文件消除 tree-sitter-cpp 的一类结构性误解析：
//
//	<裸宏调用/@指令行>
//	namespace N { ... }     →  function_definition（宏名作返回类型、`namespace` 作函数名）
//	class C { ... }         →  function_definition（`class` 作函数名、类名进 ERROR、类体当函数体）
//	enum E { ... }          →  declaration（`enum` 作变量名、枚举名进 ERROR）
//	typedef/using/extern…   →  declaration/ERROR（关键字作名字、真实声明进 ERROR）
//
// 根因是 tree-sitter 把「前一个独立的宏调用/@指令」粘连到随后的声明关键字上。
// 只要把这类「装饰行」等长置空格（保持字节偏移、行号、换行不变），紧随其后的
// 真实声明就能被语法正确解析（namespace_definition / class_specifier /
// enum_specifier / template_declaration…），从根上消除幻影元素与作用域塌陷，
// 而不是在解析结果上逐关键字打补丁。

// declStartKeyword 判断词是否为「一条声明可能以之开头」的保留关键字。
// 仅收录关键字（不收具体类型名）：裸调用后跟类型名（`M(x)\nint g;`）语法仍能
// 恢复到正确的声明名，危害小；而跟随这些关键字时关键字会被误当成元素名，
// 产生 `namespace()`/`class()` 幻影或丢失真实类型/别名。
func declStartKeyword(w string) bool {
	switch w {
	case "namespace", "class", "struct", "union", "enum",
		"template", "using", "typedef", "extern", "static",
		"constexpr", "consteval", "constinit", "inline",
		"friend", "export", "thread_local", "virtual", "explicit":
		return true
	}
	return false
}

// accessSpecifier 判断词是否为类体访问说明符（`public:` / `private:` / `protected:`）。
// 装饰行（如 Qt 的 `Q_OBJECT`）紧跟访问说明符时同样会粘连误解析：
// `Q_OBJECT\npublic:\n void f();` 会被解析成把 `Q_OBJECT` 当类型的字段声明、
// `public` 当字段名、`: void f()` 当位域——方法丢失且产生幻影字段。
func accessSpecifier(w string) bool {
	switch w {
	case "public", "private", "protected":
		return true
	}
	return false
}

// declTriggerWord 判断真实 token 是否「承接前置装饰行」：声明起始关键字，
// 或类体访问说明符。命中则把待处理的装饰行整段等长置空。
func declTriggerWord(w string) bool {
	return declStartKeyword(w) || accessSpecifier(w)
}

// declTriggerAt 判断位置 j（skipTrivia 后的首个真实 token）是否承接前置装饰行。
// 除声明关键字/访问说明符外，还覆盖恢复能力差的声明器起始：
//   - `~` 析构函数（`MACRO\n~D();` 若不置空，析构函数整条丢失）；
//   - `operator` 运算符/转换运算符（`MACRO\noperator bool()` 若不置空，
//     `operator` 被吞、名称退化为 `bool`）。
//
// 普通类型名/构造名不作触发（tree-sitter 能恢复到正确声明名，且块作用域内
// 裸调用后跟标识符可能是合法的语句式宏，置空反而会丢语句）。
func declTriggerAt(src []byte, j int) bool {
	if j >= len(src) {
		return false
	}
	if src[j] == '~' {
		return true
	}
	w := readWord(src, j)
	return declTriggerWord(w) || w == "operator"
}

// notDecoratorWord 判断词是否不应被当作「装饰宏名」：控制流/访问修饰等关键字。
func notDecoratorWord(w string) bool {
	if declStartKeyword(w) {
		return true
	}
	switch w {
	case "if", "for", "while", "switch", "case", "default", "return", "else",
		"do", "break", "continue", "goto", "throw", "new", "delete", "sizeof",
		"operator", "this", "public", "private", "protected", "using", "catch", "try":
		return true
	}
	return false
}

// normalizeDeclarationDecorators 把「独立的宏调用/@指令行」在紧随其后的真实
// 声明以保留关键字开头时等长置空格。返回可能与输入同一底层数组（未改动时）。
func normalizeDeclarationDecorators(src []byte) []byte {
	n := len(src)
	var out []byte
	blank := func(from, to int) {
		if from >= to {
			return
		}
		if out == nil {
			out = append([]byte(nil), src...)
		}
		for k := from; k < to; k++ {
			if out[k] != '\n' {
				out[k] = ' '
			}
		}
	}
	// pending 累积连续的装饰行区间；遇到第一个真实 token 时按其为声明关键字
	// 决定是否整段置空（连续多个宏调用需要一起置空，否则剩余调用仍会粘连）。
	var pending [][2]int
	i := 0
	for i < n {
		j := skipTrivia(src, i)
		if j >= n {
			break
		}
		if helper.AtLineStart(src, j) {
			if start, end, next, ok := decoratorSpan(src, j); ok {
				pending = append(pending, [2]int{start, end})
				i = next
				continue
			}
		}
		if len(pending) > 0 {
			if declTriggerAt(src, j) {
				for _, sp := range pending {
					blank(sp[0], sp[1])
				}
			}
			pending = pending[:0]
		}
		i = nextLineStart(src, j)
	}
	if out == nil {
		return src
	}
	return out
}

// decoratorSpan 判断 p（行首首个非空白位置）是否是一条完整的装饰行：
//   - Objective-C 指令行（`@end`、`@optional` 等），整行；
//   - 函数式宏调用 `IDENT(...)` 且其后本行仅有空白/行注释（不带分号——带分号
//     的是合法声明/语句，见下方说明）；
//   - 对象式宏 `IDENT` 独占一行。
//
// 返回需置空的区间 [start,end) 以及下一扫描位置 next（下一行行首）。
func decoratorSpan(src []byte, p int) (start, end, next int, ok bool) {
	n := len(src)
	if src[p] == '@' {
		e := lineEnd(src, p)
		return p, e, nextLineStart(src, p), true
	}
	if !isIdentStart(src[p]) {
		return 0, 0, 0, false
	}
	name := readWord(src, p)
	if name == "" || notDecoratorWord(name) {
		return 0, 0, 0, false
	}
	q := p + len(name)
	for q < n && (src[q] == ' ' || src[q] == '\t') {
		q++
	}
	if q < n && src[q] == '(' {
		close := matchParen(src, q)
		if close < 0 {
			return 0, 0, 0, false
		}
		k := close + 1
		for k < n && (src[k] == ' ' || src[k] == '\t') {
			k++
		}
		// 以分号收尾的 `IDENT(...);` 是合法的 C++ 声明/表达式语句（类体内尤其常见：
		// 构造函数声明 `Widget();`、成员函数声明 `void f();`）。分号是硬终止符，
		// tree-sitter 不会把它与后续声明粘连，绝不能当装饰宏行置空，否则会误清类内
		// 构造/成员函数声明。真正的「裸宏调用粘连」只发生在无分号的裸调用行。
		if k < n && src[k] == ';' {
			return 0, 0, 0, false
		}
		if k >= n || src[k] == '\n' || (src[k] == '/' && k+1 < n && src[k+1] == '/') {
			return p, close + 1, nextLineStart(src, close), true
		}
		return 0, 0, 0, false
	}
	// 对象式宏：裸标识符独占一行。
	if q >= n || src[q] == '\n' || (src[q] == '/' && q+1 < n && src[q+1] == '/') {
		return p, p + len(name), nextLineStart(src, p), true
	}
	return 0, 0, 0, false
}

// skipTrivia 跳过空白、注释与预处理逻辑行（含反斜杠续行），返回下一个真实
// token 的位置。字符串/字符字面量视为真实 token，不在此跳过。
func skipTrivia(src []byte, pos int) int {
	n := len(src)
	i := pos
	for i < n {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '/' && i+1 < n && src[i+1] == '/':
			i = skipLine(src, i)
		case c == '/' && i+1 < n && src[i+1] == '*':
			i = skipBlockComment(src, i)
		case c == '#' && helper.AtLineStart(src, i):
			// 预处理指令（含 #define 的续行体）整体跳过，避免把宏体误当装饰行。
			i = skipLine(src, i)
		default:
			return i
		}
	}
	return n
}

// readWord 读取 p 处的标识符文本（非标识符返回空串）。
func readWord(src []byte, p int) string {
	n := len(src)
	if p >= n || !isIdentStart(src[p]) {
		return ""
	}
	j := p + 1
	for j < n && isIdentPart(src[j]) {
		j++
	}
	return string(src[p:j])
}

// lineEnd 返回 p 所在行的行尾位置（不含 '\n'）。
func lineEnd(src []byte, p int) int {
	return scan.LineEnd(src, p, false)
}

// nextLineStart 返回 p 所在行之后的行首位置。
func nextLineStart(src []byte, p int) int {
	e := lineEnd(src, p)
	if e < len(src) {
		return e + 1
	}
	return e
}
