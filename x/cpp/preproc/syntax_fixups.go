package preproc

import (
	"bytes"
	"regexp"
)

var anonEnumBaseRe = regexp.MustCompile(`\benum[ \t\r\n]*:[ \t\r\n]*([A-Za-z_]\w*(?:::[A-Za-z_]\w*)*)`)

// normalizeAnonymousEnumBase 置空匿名枚举的「: TYPE」部分，消除 tree-sitter
// 对非内置底层类型的 ERROR（见 normalizeStatementMacros）。
func normalizeAnonymousEnumBase(out, src []byte) {
	for _, loc := range anonEnumBaseRe.FindAllSubmatchIndex(src, -1) {
		if builtinTypeWords[string(src[loc[2]:loc[3]])] {
			continue
		}
		colon := loc[0]
		for colon < len(src) && src[colon] != ':' {
			colon++
		}
		blankRange(out, colon, loc[3])
	}
}

// parenthesizedNameWords 是常被 Windows min/max 宏污染、因而用括号包裹函数名
// 规避的成员函数名（`result_type(min)() const`）。括号对 tree-sitter 而言是
// 「返回函数类型的函数声明」歧义，去掉括号语义不变。
var parenthesizedNameWords = map[string]bool{"min": true, "max": true, "lowest": true}

// normalizeSyntaxKeywords 等长处理 tree-sitter-cpp 不接受、但可从语法中安全
// 剔除的少量语言形态：
//   - `extern template ...`（显式实例化声明）：置空 `extern`；
//   - `using typename Base::x;`：置空 `typename`（置空后仍是合法 using 声明）；
//   - GCC 的 `__restrict` / `__restrict__` 限定符：直接置空；
//   - `(min)()` / `(max)()` / `(lowest)()`：去掉名字两侧括号（调用表达式等价）；
//   - 形参默认值 `= {}`：改写为 `= 0 `（语法等价，避免被解析成变量声明）。
func normalizeSyntaxKeywords(out, src []byte) {
	pos := 0
	inDirective := false
	inBlock := false
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		if eol < 0 {
			eol = len(src)
		} else {
			eol += pos
		}
		line := src[pos:eol]
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			inDirective = endsWithBackslash(line)
			pos = eol + 1
			continue
		}
		i := 0
		if inBlock {
			if j := bytes.Index(line, []byte("*/")); j >= 0 {
				inBlock = false
				i = j + 2
			} else {
				pos = eol + 1
				continue
			}
		}
		for i < len(line) {
			c := line[i]
			if c == '/' && i+1 < len(line) && line[i+1] == '/' {
				break
			}
			if c == '/' && i+1 < len(line) && line[i+1] == '*' {
				if j := bytes.Index(line[i+2:], []byte("*/")); j >= 0 {
					i = i + 2 + j + 2
					continue
				}
				inBlock = true
				break
			}
			if c == '"' || c == '\'' {
				quote := c
				i++
				for i < len(line) {
					if line[i] == '\\' {
						i += 2
						continue
					}
					if line[i] == quote {
						i++
						break
					}
					i++
				}
				continue
			}
			if c == '[' && i+1 < len(line) && line[i+1] == '[' {
				// 标准属性 [[...]]：语义上可忽略，tree-sitter 在类头、形参名
				// 之后等位置未必接受（`class [[nodiscard]] X`、`Args... a
				// [[maybe_unused]]`），整段等长置空最稳。
				if rel := bytes.Index(line[i+2:], []byte("]]")); rel >= 0 {
					blankRange(out, pos+i, pos+i+2+rel+2)
					i = i + 2 + rel + 2
					continue
				}
				i++
				continue
			}
			if c == '(' {
				j := i + 1
				s := j
				for j < len(line) && isIdentChar(line[j]) {
					j++
				}
				name := string(line[s:j])
				if parenthesizedNameWords[name] && j < len(line) && line[j] == ')' {
					k := j + 1
					for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
						k++
					}
					if k < len(line) && line[k] == '(' {
						blankRange(out, pos+i, pos+i+1)
						blankRange(out, pos+j, pos+j+1)
						i = k
						continue
					}
				}
				i++
				continue
			}
			if c == '*' {
				// 无名指针形参的默认值 `X<...>* = nullptr`：tree-sitter 在
				// `Type<...>*` 后接 `=` 时把 `*` 解析成 ERROR，置空后语法等价。
				j := i + 1
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				if j > i+1 && j < len(line) && line[j] == '=' {
					blankRange(out, pos+i, pos+i+1)
					i = j
					continue
				}
				i++
				continue
			}
			if c == '=' {
				j := i + 1
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				if j+1 < len(line) && line[j] == '{' && line[j+1] == '}' {
					k := j + 2
					for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
						k++
					}
					if k < len(line) && (line[k] == ',' || line[k] == ')') {
						blankRange(out, pos+j, pos+j+2)
						out[pos+j] = '0'
						i = k
						continue
					}
				}
				i++
				continue
			}
			if c == ',' {
				// 预处理允许宏调用末参为空（`nop_return_if(x, )`），但语法
				// 不接受调用实参表尾逗号；置空逗号等价为省略空实参。
				// 空实参后可能跟块注释（`, /* nothing */)`），一并跳过。
				j := i + 1
				for {
					for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
						j++
					}
					if j+1 < len(line) && line[j] == '/' && line[j+1] == '*' {
						if rel := bytes.Index(line[j+2:], []byte("*/")); rel >= 0 {
							j = j + 2 + rel + 2
							continue
						}
					}
					break
				}
				if j < len(line) && line[j] == ')' {
					blankRange(out, pos+i, pos+i+1)
					i = j
					continue
				}
				i++
				continue
			}
			if !isIdentChar(c) {
				i++
				continue
			}
			s := i
			for i < len(line) && isIdentChar(line[i]) {
				i++
			}
			switch string(line[s:i]) {
			case "operator":
				// 语句首的无限定运算符调用 `operator=(rhs);`：tree-sitter 不接受
				// 表达式中的裸 operator 名。等长改写为 `*this   =`（成员 operator=
				// 即作用于 *this，语义等价）；仅限行首，避免误伤声明
				// `S& operator=(S&& rhs) {`。
				if s == firstNonSpace(line) && i+1 < len(line) && line[i] == '=' && i+2 < len(line) && line[i+1] == '(' {
					// 返回类型写在上一行（模板声明后的 `operator=(const char* value) {`）
					// 时，`operator=` 也会落在行首。若括号配平后紧跟 `{`（函数定义）
					// 或参数列表跨行，说明是声明/定义而非表达式调用，不能改写。
					depth, close := 0, -1
					for k := i + 1; k < len(line); k++ {
						if line[k] == '(' {
							depth++
						} else if line[k] == ')' {
							depth--
							if depth == 0 {
								close = k
								break
							}
						}
					}
					definition := close < 0
					if close >= 0 {
						definition = operatorAssignLooksDecl(line, i+1, close)
					}
					if !definition {
						copy(out[pos+s:pos+s+len("operator=")], []byte("*this   ="))
						i++
						continue
					}
				}
				// 表达式中的转换运算符调用 `!operator bool()`：置空 `operator` 后
				// 得到 `!      bool()`，tree-sitter 按函数式转换/调用解析。仅当
				// 前一非空白字符是运算符/分隔符（排除返回类型 + `operator bool()`
				// 声明形态），且后接内置类型关键字与 `(` 时处理。
				p := s - 1
				for p >= 0 && (line[p] == ' ' || line[p] == '\t') {
					p--
				}
				// 行首 `operator bool() const` 是转换运算符声明，不能置空。
				exprCtx := s != firstNonSpace(line) && (p < 0 || line[p] == '!' || line[p] == '(' ||
					line[p] == '=' || line[p] == ',' || line[p] == ';' || line[p] == '{')
				j := i
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				k := j
				for k < len(line) && isIdentChar(line[k]) {
					k++
				}
				if exprCtx && k > j && builtinTypeWords[string(line[j:k])] {
					for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
						k++
					}
					if k < len(line) && line[k] == '(' {
						blankRange(out, pos+s, pos+i)
					}
				}
			case "__FILE__", "__DATE__", "__TIME__", "__TIMESTAMP__",
				"__func__", "__FUNCTION__":
				// 这些预定义宏在语法树里是标识符，但标准语义是字符串字面量。
				// BDE 测试驱动惯用 `cout << "Error " __FILE__ "(" ...`：相邻的
				// 字符串字面量与标识符并列，tree-sitter-cpp 判为 ERROR 并可能
				// 级联吞掉后续定义。等长改写为空字符串字面量（`""` + 空格），
				// 既可用于拼接也可作为普通表达式；预定义宏不产生 MACRO 元素，
				// 不会丢失宏 USE 关系，Mores 仍取原始源码。
				blankRange(out, pos+s, pos+i)
				out[pos+s] = '"'
				out[pos+s+1] = '"'
			case "__LINE__", "__COLUMN__":
				// 数值型预定义宏，等长改写为 `0` 以参与字符串拼接/表达式。
				blankRange(out, pos+s, pos+i)
				out[pos+s] = '0'
			case "_Complex", "_Imaginary":
				// C 复数类型说明符，tree-sitter-cpp 不识别；置空后退化为
				// 底层实浮点类型（`float _Complex` → `float`），元素不再丢失。
				blankRange(out, pos+s, pos+i)
			case "__restrict", "__restrict__",
				"__stdcall", "__cdecl", "__fastcall", "__thiscall", "__vectorcall",
				"_stdcall", "_cdecl", "_fastcall":
				// 小写调用约定关键字（MSVC/mingw），与 __restrict 一样不参与
				// 类型模型，任意位置置空。
				blankRange(out, pos+s, pos+i)
			case "using":
				if j, k := nextWord(line, i); string(line[j:k]) == "typename" {
					blankRange(out, pos+j, pos+k)
				}
			}
		}
		pos = eol + 1
	}
}

// normalizeConstevalIf 等长改写 C++23 的 `if consteval` / `if !consteval`。
// tree-sitter-cpp 尚不支持该语句，会产生大范围 ERROR 与幻影函数。两者只
// 选择常量求值分支，对结构分析而言等价于普通 if：把 9 字节关键字
// `consteval` 替换为 `(1)      `，得到 `if (1)      {`；`!` 形态的 10 字节
// `!consteval` 替换为 `(!(1))    `，得到 `if (!(1))    {`（条件必须带括号）。
// 跳过注释、字符串与预处理指令行。
// skipNonCode 若 i 处开始的是注释、字符串/字符字面量或预处理指令（含反斜杠续行），
// 返回其后的代码位置；否则返回 -1。整缓冲区归一化统一经此跳过非代码文本，
// 避免各规则各自维护一套（且各自漏掉某个形态）。
func skipNonCode(src []byte, i int) int {
	if i < 0 || i >= len(src) {
		return -1
	}
	switch src[i] {
	case '/':
		if i+1 < len(src) && src[i+1] == '/' {
			j := i + 2
			for j < len(src) && src[j] != '\n' {
				j++
			}
			return j
		}
		if i+1 < len(src) && src[i+1] == '*' {
			j := i + 2
			for j+1 < len(src) && !(src[j] == '*' && src[j+1] == '/') {
				j++
			}
			if j+1 < len(src) {
				return j + 2
			}
			return len(src)
		}
	case '"', '\'':
		quote := src[i]
		j := i + 1
		for j < len(src) {
			if src[j] == '\\' {
				j += 2
				continue
			}
			if src[j] == quote {
				return j + 1
			}
			j++
		}
		return len(src)
	case '#':
		if atLineStart(src, i) {
			j := i
			for j < len(src) {
				eol := bytes.IndexByte(src[j:], '\n')
				if eol < 0 {
					return len(src)
				}
				eol += j
				k := eol - 1
				for k >= j && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r') {
					k--
				}
				if k >= j && src[k] == '\\' {
					j = eol + 1
					continue
				}
				return eol + 1
			}
		}
	}
	return -1
}

// normalizeExternTemplate 等长置空 `extern` 显式模板实例化声明中的 `extern`
// （`extern template class X<int>;`），使其按普通 template_instantiation 解析。
// 关键字与 `template` 之间允许空白、注释与换行；tree-sitter 对跨行形态会报 ERROR
// 并级联吞掉实例化声明。逐行规则无法覆盖跨行，故统一在整缓冲区上处理。
func normalizeExternTemplate(out, src []byte) {
	const kw = "extern"
	for i := 0; i+len(kw) <= len(src); i++ {
		if n := skipNonCode(src, i); n >= 0 {
			i = n - 1
			continue
		}
		if !hasWordAt(src, i, kw) || (i > 0 && isIdentChar(src[i-1])) {
			continue
		}
		if j := skipSpaceCommentsWhole(src, i+len(kw)); hasWordAt(src, j, "template") {
			blankRange(out, i, i+len(kw))
			i += len(kw) - 1
		}
	}
}

func normalizeConstevalIf(out, src []byte) {
	const kw = "consteval"
	for i := 0; i+2 <= len(src); i++ {
		if n := skipNonCode(src, i); n >= 0 {
			i = n - 1
			continue
		}
		if !hasWordAt(src, i, "if") {
			continue
		}
		// 关键字与操作数之间允许空白、注释与换行：`if\nconsteval`、
		// `if /* c */ !\nconsteval` 都是合法 C++23 写法。
		j := skipSpaceCommentsWhole(src, i+2)
		bang := -1
		if j < len(src) && src[j] == '!' {
			bang = j
			j = skipSpaceCommentsWhole(src, j+1)
		}
		if !hasWordAt(src, j, kw) {
			continue
		}
		end := j + len(kw)
		if bang >= 0 {
			// `!consteval`（含中间空白/注释）至少 10 字节；从 `!` 起覆盖
			// 整个区间为 10 字节的 `(!(1))    `，多余字节置空格保持等长。
			copy(out[bang:bang+len("(!(1))    ")], "(!(1))    ")
			for k := bang + len("(!(1))    "); k < end; k++ {
				out[k] = ' '
			}
		} else {
			copy(out[j:j+len("(1)      ")], "(1)      ")
		}
		i = end - 1
	}
}

// controlParenKeywords 是「关键字后必须紧跟 `(条件/表达式)`」的语言关键字。
// 宏出现在关键字与 `(` 之间时（`while SC_M(x)`），只能置空宏名、保留括号实参，
// 否则留下无条件的裸关键字，tree-sitter 会级联 ERROR 吞掉后续作用域。
// 长的关键字排在前面，便于同一位置优先匹配。
var controlParenKeywords = []string{"static_assert", "alignas", "while", "switch", "catch", "for", "if"}

// controlKeywordAt 判断 line[i:] 是否以某个 controlParenKeywords 开头（词边界），
// 返回关键字与长度；否则 n=0。
func controlKeywordAt(line []byte, i int) (string, int) {
	if i > 0 && isIdentByte(line[i-1]) {
		return "", 0
	}
	for _, kw := range controlParenKeywords {
		if i+len(kw) > len(line) || string(line[i:i+len(kw)]) != kw {
			continue
		}
		if i+len(kw) < len(line) && isIdentByte(line[i+len(kw)]) {
			continue
		}
		return kw, len(kw)
	}
	return "", 0
}

// skipSpaceComments 跳过行内空白与块注释，返回下一个有效字节下标，
// 以及是否停在未闭合块注释处（调用方需据此进入跨行块注释状态）。
// 行注释意味着本行之后不再是代码，返回 len(line), false。
func skipSpaceComments(line []byte, i int) (int, bool) {
	for i < len(line) {
		switch {
		case line[i] == ' ' || line[i] == '\t':
			i++
		case line[i] == '/' && i+1 < len(line) && line[i+1] == '*':
			j := bytes.Index(line[i+2:], []byte("*/"))
			if j < 0 {
				return len(line), true
			}
			i = i + 2 + j + 2
		case line[i] == '/' && i+1 < len(line) && line[i+1] == '/':
			return len(line), false
		default:
			return i, false
		}
	}
	return i, false
}

// normalizeControlKeywordMacros 等长置空「控制/断言关键字 + <MACRO> + (…)」中的宏名。
//
// 典型：`#define SC_LANGUAGE_IF_CONSTEXPR constexpr`，调用点
//
//	if SC_LANGUAGE_IF_CONSTEXPR (cond) { ... }   // 实际展开为 if constexpr (cond)
//
// 宏不展开时 tree-sitter 无法解析 `if <标识符> (cond)`，会级联 ERROR：
// 外层类模板的 `{` 被吞，整段命名空间/类型变成某个后续函数（或其 return_type）
// 的子树，产生作用域塌陷与伪函数元素（如 `X()::NS::Type`）。
//
// 同一形态对 while/switch/for/static_assert/catch/alignas 同样成立：这些关键字
// 后只允许直接跟 `(`，中间出现的标识符必为宏。`if` 是唯一允许 `constexpr` /
// `consteval` 的位置，这两个真实关键字保留；其余标识符置空后得到 `if (cond)`，
// 结构等价（条件分支仍全保留，与全分支口径一致）。
// 关键字与宏之间允许空白与块注释；跳过注释、字符串与预处理指令行。
func normalizeControlKeywordMacros(out, src []byte) {
	pos := 0
	inDirective := false
	inBlock := false
	// pending 记录「关键字与操作数之间隔着行注释/跨行块注释」的情形：
	// 操作数（宏名）出现在后续行，仍需置空宏名、保留括号实参。
	pending := ""
	// operandMacro 处理「关键字之后、`(` 之前的标识符」：非 constexpr/consteval
	// 且其后紧跟 `(` 时置空该标识符，返回标识符结束下标。
	operandMacro := func(line []byte, base, j, k int, kw string) {
		ident := string(line[j:k])
		if kw == "if" && (ident == "constexpr" || ident == "consteval") {
			return
		}
		if m, _ := skipSpaceComments(line, k); m < len(line) && line[m] == '(' {
			blankRange(out, base+j, base+k)
		}
	}
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		if eol < 0 {
			eol = len(src)
		} else {
			eol += pos
		}
		line := src[pos:eol]
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			inDirective = endsWithBackslash(line)
			pending = ""
			pos = eol + 1
			continue
		}
		i := 0
		if inBlock {
			if j := bytes.Index(line, []byte("*/")); j >= 0 {
				inBlock = false
				i = j + 2
			} else {
				pos = eol + 1
				continue
			}
		}
		// 上一行的关键字操作数落在本行（行注释/跨行块注释/空行之后）。
		// pending 必须保留到真正见到操作数为止：`if` 与宏之间可以有任意多行
		// 注释或空行，单次清空会让后续宏名残留，产生 `if M (cond)` 级联 ERROR。
		if pending != "" {
			kw := pending
			j, openBlock := skipSpaceComments(line, i)
			if openBlock {
				inBlock = true
			}
			if j >= len(line) {
				pos = eol + 1
				continue
			}
			if isIdentStartByte(line[j]) {
				k := j
				for k < len(line) && isIdentByte(line[k]) {
					k++
				}
				operandMacro(line, pos, j, k, kw)
				pending = ""
				i = k
			} else {
				// 关键字后直接是 `(`/`{` 等非宏形态，结束等待。
				pending = ""
				i = j
			}
		}
		for i < len(line) {
			c := line[i]
			if c == '/' && i+1 < len(line) && line[i+1] == '/' {
				break
			}
			if c == '/' && i+1 < len(line) && line[i+1] == '*' {
				if j := bytes.Index(line[i+2:], []byte("*/")); j >= 0 {
					i = i + 2 + j + 2
					continue
				}
				inBlock = true
				break
			}
			if c == '"' || c == '\'' {
				quote := c
				i++
				for i < len(line) {
					if line[i] == '\\' {
						i += 2
						continue
					}
					if line[i] == quote {
						i++
						break
					}
					i++
				}
				continue
			}
			kw, n := controlKeywordAt(line, i)
			if n == 0 {
				i++
				continue
			}
			// 关键字与 `(` 之间允许空白与（跨行）注释，跳过后再看标识符。
			j, openBlock := skipSpaceComments(line, i+n)
			if openBlock {
				inBlock = true
			}
			if j >= len(line) {
				// 操作数在后续行（行注释或跨行块注释）。
				pending = kw
				break
			}
			if isIdentStartByte(line[j]) {
				k := j
				for k < len(line) && isIdentByte(line[k]) {
					k++
				}
				operandMacro(line, pos, j, k, kw)
				i = k
				continue
			}
			// 关键字后直接是 `(`（正常语法或 `while (`），从括号继续扫描。
			i = j
		}
		pos = eol + 1
	}
}

// normalizeClassRequiresClauses 置空「类模板的 requires 子句」：
//
//	template<typename T> requires(...) class X {};
//
// tree-sitter-cpp 支持函数上的 requires 子句，但不接受类模板的
// （`requires` 后跟 `class/struct/union` 时整段为 ERROR，类体失配）。
// 约束只影响重载选择，不参与结构建模，等长置空安全。只处理
// 「requires(...) 之后的下一个 token 是 class/struct/union」的形态，
// 概念定义 `concept X = requires(...) {...}` 与函数 requires 不受影响。
func normalizeClassRequiresClauses(out, src []byte) {
	const kw = "requires"
	for i := 0; i+len(kw) <= len(src); i++ {
		if src[i] == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				for i < len(src) && src[i] != '\n' {
					i++
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}
		if src[i] == '"' || src[i] == '\'' {
			quote := src[i]
			i++
			for i < len(src) {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == quote {
					break
				}
				i++
			}
			continue
		}
		if !hasWordAt(src, i, kw) || (i > 0 && isIdentChar(src[i-1])) {
			continue
		}
		j := i + len(kw)
		for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
			j++
		}
		if j >= len(src) || src[j] != '(' {
			continue
		}
		depth := 0
		end := -1
		for k := j; k < len(src); k++ {
			switch src[k] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					end = k + 1
				}
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			continue
		}
		k := end
		for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
			k++
		}
		for _, t := range [...]string{"class", "struct", "union"} {
			if hasWordAt(src, k, t) && (k == 0 || !isIdentChar(src[k-1])) {
				blankRange(out, i, end)
				i = end - 1
				break
			}
		}
	}
}

// normalizeTypenameFunctionalCast 等长置空「表达式位置依赖类型初始化」中的 `typename`。
//
// generic 库常见写法（依赖类型值初始化，含跨行）：
//
//	typename Parent::value_type(x);                 // 函数式构造
//	typename T::size_type{0};                       // 花括号初始化
//	priv(other, typename sfl::dtl::conjunction<     // 跨行、嵌套模板实参
//	    typename std::is_nothrow_copy_assignable<K>, ...>());
//
// tree-sitter-cpp 不接受 `typename` 出现在表达式/函数实参位置，尤其跨行的
// `typename NAME<...>(...)` 会把**整个调用表达式**判成 ERROR，使该函数体内全部
// CALL/USE 静默丢失。`typename` 只是类型消歧关键字，从解析副本中置空不影响语义与
// 字节偏移。仅当 `typename` 后是「(限定名)(<模板实参>)?」且紧跟 `(` 或 `{` 时才处理，
// 避免误伤声明中的 `typename X::Y v;`、基类说明符、模板形参、返回类型等（这些由
// tree-sitter 正常解析，无需改写）。本函数取代原 normalizeSyntaxKeywords 中
// 逐行的 `typename` 处理，统一支持单行与跨行形态。
func normalizeTypenameFunctionalCast(out, src []byte) {
	const kw = "typename"
	for i := 0; i+len(kw) <= len(src); i++ {
		if n := skipNonCode(src, i); n >= 0 {
			i = n - 1
			continue
		}
		if !hasWordAt(src, i, kw) || (i > 0 && isIdentChar(src[i-1])) {
			continue
		}
		if _, ok := matchTypenameCast(src, i+len(kw)); ok {
			blankRange(out, i, i+len(kw))
			i += len(kw) - 1
		}
	}
}

// matchTypenameCast 判断 from（`typename` 之后的字节位置）是否为「限定名(+模板实参)
// 紧跟 `(` 或 `{`」的表达式初始化形态；成立时返回开括号之后的下标。
func matchTypenameCast(src []byte, from int) (int, bool) {
	j := skipSpaceCommentsWhole(src, from)
	if j < len(src) && src[j] == ':' {
		// 允许前导 `::`（全局限定）。
		if j+1 >= len(src) || src[j+1] != ':' {
			return 0, false
		}
		j = skipSpaceCommentsWhole(src, j+2)
	}
	if j >= len(src) || !isIdentStartByte(src[j]) {
		return 0, false
	}
	// 限定名的每一段都可以带模板实参：
	// `std::iterator_traits<InputIt>::iterator_category`。
	j = skipTypeAtom(src, j)
	for {
		k := skipSpaceCommentsWhole(src, j)
		if k+1 >= len(src) || src[k] != ':' || src[k+1] != ':' {
			break
		}
		k = skipSpaceCommentsWhole(src, k+2)
		if hasWordAt(src, k, "template") {
			k = skipSpaceCommentsWhole(src, k+len("template"))
		}
		if k >= len(src) || !isIdentStartByte(src[k]) {
			return 0, false
		}
		j = skipTypeAtom(src, k)
	}
	k := skipSpaceCommentsWhole(src, j)
	if k < len(src) && (src[k] == '(' || src[k] == '{') {
		return k + 1, true
	}
	return 0, false
}

// atLineStart 判断 i 是否位于逻辑行首（其前仅有空白或位于文件/换行之后）。
func atLineStart(src []byte, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch src[j] {
		case '\n':
			return true
		case ' ', '\t', '\r':
			continue
		default:
			return false
		}
	}
	return true
}

// skipTypeAtom 解析限定名的一段：标识符 + 可选模板实参，返回段尾下标。
// 模板实参不配平时返回 from（调用方随后会因为后续字符不匹配而判否）。
func skipTypeAtom(src []byte, from int) int {
	j := skipIdent(src, from)
	k := skipSpaceCommentsWhole(src, j)
	if k < len(src) && src[k] == '<' {
		if end, ok := matchAngleClose(src, k); ok {
			return end
		}
	}
	return j
}

// skipIdent 返回标识符结束下标（from 必须是标识符起始）。
func skipIdent(src []byte, from int) int {
	i := from + 1
	for i < len(src) && isIdentChar(src[i]) {
		i++
	}
	return i
}

// skipSpaceCommentsWhole 跳过空白与 // 行注释、/* */ 块注释（可跨行）。
func skipSpaceCommentsWhole(src []byte, i int) int {
	for i < len(src) {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i += 2
				continue
			}
		}
		break
	}
	return i
}

// matchAngleClose 从 `<' 处匹配配对的 `>`，返回 `>` 之后下标。
// 处理嵌套 `<...>` 与 `>>`（逐个关闭）、字符串；忽略 `->` 中的 `>`。
// 括号/方括号内的 `<`/`>` 不参与配平：非类型模板实参常写成 `X<(N > 0)>`、
// `X<decltype(a > b)>`，其中 `>` 是关系运算符而非模板右界；若按裸字符配平会
// 提前闭合，导致 matchTypenameCast 判否、原表达式继续 ERROR。
func matchAngleClose(src []byte, start int) (int, bool) {
	depth, paren, bracket := 0, 0, 0
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '"', '\'':
			quote := src[i]
			i++
			for i < len(src) {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == quote {
					break
				}
				i++
			}
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '<':
			if paren == 0 && bracket == 0 {
				depth++
			}
		case '>':
			if paren > 0 || bracket > 0 {
				continue
			}
			if i > 0 && src[i-1] == '-' {
				continue
			}
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

// normalizeTemplateParamSyntax 等长处理 tree-sitter-cpp 在模板形参上不接受、
// 但只影响形参默认值/指针写法的形态：
//   - 非类型形参的指针写法 `EnableIf<...>* = nullptr`：置空 `*`；
//   - 类型形参默认值为指针 `class P = std::remove_pointer_t<T>*`：置空末尾 `*`；
//   - 类型形参默认值为函数类型 `typename C = void()`：置空 `()`。
//
// 模板形参不进入 QN，Mores 从原始源码按字节区间取文本，因此这里只改解析用
// 副本，不影响产出。
func normalizeTemplateParamSyntax(out, src []byte) {
	for i := 0; i < len(src); {
		switch {
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i += 2
			if i > len(src) {
				i = len(src)
			}
		case src[i] == '"' || src[i] == '\'':
			quote := src[i]
			i++
			for i < len(src) {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == quote {
					i++
					break
				}
				i++
			}
		case src[i] == '#' && (i == 0 || src[i-1] == '\n'):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case src[i] == 't' && hasWordAt(src, i, "template") && (i == 0 || !isIdentChar(src[i-1])):
			j := i + len("template")
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
				j++
			}
			if j < len(src) && src[j] == '<' {
				if end, ok := angleListEnd(src, j); ok {
					normalizeTemplateSegments(out, src, j+1, end-1)
					i = end
					continue
				}
			}
			i = j
		default:
			i++
		}
	}
}

// angleListEnd 返回从 `<` 开始配平的右括号后一位；括号/方括号内的 `<`/`>` 不计。
func angleListEnd(src []byte, open int) (int, bool) {
	depth, paren, bracket := 0, 0, 0
	for i := open; i < len(src); i++ {
		switch src[i] {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '<':
			if paren == 0 && bracket == 0 {
				depth++
			}
		case '>':
			if paren == 0 && bracket == 0 {
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
		}
	}
	return 0, false
}

// normalizeTemplateSegments 对逗号分隔的模板形参逐个应用默认值/指针改写。
func normalizeTemplateSegments(out, src []byte, lo, hi int) {
	depth, paren, start := 0, 0, lo
	apply := func(a, b int) {
		for a < b && (src[a] == ' ' || src[a] == '\t' || src[a] == '\r' || src[a] == '\n') {
			a++
		}
		for b > a && (src[b-1] == ' ' || src[b-1] == '\t' || src[b-1] == '\r' || src[b-1] == '\n') {
			b--
		}
		eq := -1
		d, p := 0, 0
		for i := a; i < b; i++ {
			switch src[i] {
			case '<':
				if p == 0 {
					d++
				}
			case '>':
				if p == 0 {
					d--
				}
			case '(':
				p++
			case ')':
				if p > 0 {
					p--
				}
			case '=':
				if d == 0 && p == 0 {
					eq = i
				}
			}
		}
		// C++20 概念约束形参 `convertible Return` / `convertible... Args`，以及
		// tree-sitter-cpp 不接受的非类型形参写法 `usize M`：两者在语法上都是
		// 「小写标识符 + 形参名」。等长改写为类型形参关键字，使形参名/包展开
		// 保留、tree-sitter 按类型形参解析（模板形参不进 QN）。
		// 关键字必须不越过该标识符：概念名可能短于 `typename`（如 5 字节的
		// `usize`），写 8 字节会覆盖后续形参名与 `>`，劈裂整段模板声明。
		// 因此按名字长度选 `typename`(8)/`class`(5)，更短则只置空。
		w := a
		for w < b && isIdentChar(src[w]) {
			w++
		}
		if w > a && src[a] >= 'a' && src[a] <= 'z' {
			word := string(src[a:w])
			conceptOK := !builtinTypeWords[word]
			switch word {
			case "class", "typename", "template", "const", "volatile", "auto":
				conceptOK = false
			}
			k := w
			for k < b && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
				k++
			}
			if conceptOK && k < b && (isIdentChar(src[k]) ||
				(src[k] == '.' && k+2 < b && src[k+1] == '.' && src[k+2] == '.')) {
				blankRange(out, a, w)
				n := w - a
				asClass := false
				switch {
				case n >= len("typename"):
					copy(out[a:], "typename")
				case n >= len("class"):
					copy(out[a:], "class")
					asClass = true
				case k+2 < b && src[k] == '.' && src[k+1] == '.' && src[k+2] == '.':
					// 名字短于 `class` 且是包展开（`u16... Indices`）：
					// 置空类型名与其后的 `...`，退化为普通类型形参，避免
					// 残留裸 `...` 让整段模板声明成为 ERROR。
					blankRange(out, k, k+3)
				}
				// 按 `class`（非类型形参）改写后，值型默认值（`class N = 64`）
				// 不再合法，一并置空。`typename` 形态的默认值是类型，保留。
				if asClass && eq >= 0 {
					blankRange(out, eq, b)
				}
			}
		}
		if eq < 0 {
			return
		}
		// `Type* = ...`：非类型形参的指针写法。
		k := eq - 1
		for k >= a && (src[k] == ' ' || src[k] == '\t') {
			k--
		}
		if k >= a && src[k] == '*' {
			blankRange(out, k, k+1)
		}
		// `= Type*` 与 `= void()`：默认值末尾的指针/函数类型。
		j := eq + 1
		for j < b && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		for _, kw := range []string{"const", "volatile"} {
			if hasWordAt(src, j, kw) {
				blankRange(out, j, j+len(kw))
				j += len(kw)
				for j < b && (src[j] == ' ' || src[j] == '\t') {
					j++
				}
				break
			}
		}
		e := b
		if e > j && src[e-1] == '*' {
			blankRange(out, e-1, e)
		} else if e-j >= len("void()") && hasWordAt(src[e-len("void()"):e], 0, "void()") {
			blankRange(out, e-2, e)
		}
	}
	for i := lo; i < hi; i++ {
		switch src[i] {
		case '<':
			if paren == 0 {
				depth++
			}
		case '>':
			if paren == 0 {
				depth--
			}
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case ',':
			if depth == 0 && paren == 0 {
				apply(start, i)
				start = i + 1
			}
		}
	}
	apply(start, hi)
}

// hasWordAt 判断 src[i:] 是否以 word 开头且后接非标识符字符。
func normalizeCXKeywords(src []byte) []byte {
	out := cxClassRe.ReplaceAllFunc(src, func(m []byte) []byte {
		sub := cxClassRe.FindSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		return blankSubmatch(m, sub[1])
	})
	out = cxSealedRe.ReplaceAllFunc(out, func(m []byte) []byte {
		sub := cxSealedRe.FindSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		return blankSubmatch(m, sub[2])
	})
	return out
}

// blankSubmatch 在匹配文本 m 中把 part 首次出现处替换为等长空格。
func blankSubmatch(m, part []byte) []byte {
	if len(part) == 0 {
		return m
	}
	out := append([]byte(nil), m...)
	if i := bytes.Index(out, part); i >= 0 {
		for j := i; j < i+len(part); j++ {
			out[j] = ' '
		}
	}
	return out
}

// normalizeProtoMacros 把「返回类型宏」调用 `MACRO(type)` 原位改写为 `type` + 等长空格。
//
// 例：`CJSON_PUBLIC(const char*) cJSON_Version(void);`
//
//	→ `              const char* cJSON_Version(void);`
//
// 改写后语法恢复为普通函数声明，Collector 可正常产出 FUNCTION_DECL。
// 输出与输入等长，Location 无需映射。
func normalizeProtoMacros(src []byte, macros, global map[string]MacroInfo) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	cat := newCatalog(src, macros, global)
	for _, idx := range findProtoMacroIndices(src) {
		// idx: [fullStart, fullEnd, g1s,g1e, g2s,g2e, g3s,g3e, g4s,g4e, g5s,g5e]
		if len(idx) < 12 {
			continue
		}
		g2s, g3s, g3e := idx[4], idx[6], idx[7]
		// 控制流头宏（`SCOPE_(init) stmt;`）的实参是语句体初始化而非返回类型；
		// 按 proto 宏保留实参会残留 `int v = 42 use(v);` 这类非法语法。
		if cat.controlFlowNeedsStatement(string(src[idx[4]:idx[5]])) {
			continue
		}
		if g3e <= g3s {
			continue
		}
		// 实参（返回类型）必须留在原字节位置：Collector 从原始源码按 AST 节点
		// 区间取文本，若把实参前移到宏名处，读到的会是宏名前缀（如 `CJSO`）。
		// 只置空宏名 + `(` 与 `)`，实参原地保留：
		//   `CJSON_PUBLIC(const char*) f()` → `            const char* f()`
		blankRange(out, g2s, g3s)
		blankRange(out, g3e, g3e+1)
	}
	return out
}

// findProtoMacroIndices 逐行预筛后返回 protoMacroRe 的匹配下标。
// 仅「行首（跳过空白）为全大写宏名且本行含 (」的候选行才尝试正则，
// 避免对整文件反复跑锚定行首的 protoMacroRe。
func findProtoMacroIndices(src []byte) [][]int {
	var out [][]int
	pos := 0
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		line := src[pos:next]
		i := 0
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i < len(line) && (line[i] == '_' || (line[i] >= 'A' && line[i] <= 'Z')) && bytes.IndexByte(line[i:], '(') >= 0 {
			// 该正则不跨行，仅对当前行切片试匹配。
			if loc := protoMacroRe.FindSubmatchIndex(line); loc != nil && loc[0] == 0 {
				for j := range loc {
					loc[j] += pos
				}
				out = append(out, loc)
			}
		}
		pos = next
	}
	return out
}

// rebuildWithBlanked 按捕获组重建匹配文本，把第 blankIdx 组替换为等长空格。
// 其余捕获组原样拼接，保证输出长度与输入一致。
func rebuildWithBlanked(m []byte, sub [][]byte, blankIdx int) []byte {
	out := make([]byte, 0, len(m))
	for i := 1; i < len(sub); i++ {
		if i == blankIdx {
			out = append(out, make([]byte, len(sub[i]))...)
			for j := len(out) - len(sub[i]); j < len(out); j++ {
				out[j] = ' '
			}
			continue
		}
		out = append(out, sub[i]...)
	}
	// 长度兜底：若拼接长度异常，回退为原始匹配（不破坏等长约束）。
	if len(out) != len(m) {
		copy(out, m)
		return out[:len(m)]
	}
	return out
}

// operatorAssignLooksDecl 判定行首 `operator=(...)` 是声明/定义而非表达式调用。
// open 指向 '('，close 指向匹配的 ')”。返回类型写在上一行时该形态才会落在
// 行首；此处结合括号后的限定符与实参形态区分：
//   - `) {` / `) noexcept(...) {` / `) const {` → 定义；
//   - `) = delete|default|0` / `) -> T` → 声明；
//   - `) ;` → 实参像形参列表时视为声明，否则是调用 `operator=(rhs);`。
func operatorAssignLooksDecl(line []byte, open, close int) bool {
	j := close + 1
	for j < len(line) {
		for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
			j++
		}
		if j >= len(line) {
			return true // 限定符/函数体在下一行
		}
		if w, n := identWordAt(line, j); n > 0 {
			switch w {
			case "const", "volatile", "override", "final", "mutable":
				j += n
				continue
			case "noexcept", "throw":
				j += n
				k := j
				for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
					k++
				}
				if k < len(line) && line[k] == '(' {
					depth := 0
					for ; k < len(line); k++ {
						if line[k] == '(' {
							depth++
						} else if line[k] == ')' {
							depth--
							if depth == 0 {
								k++
								break
							}
						}
					}
					j = k
				}
				continue
			}
		}
		if line[j] == '&' {
			j++
			if j < len(line) && line[j] == '&' {
				j++
			}
			continue
		}
		break
	}
	if j >= len(line) {
		return true
	}
	switch {
	case line[j] == '{':
		return true
	case line[j] == ';':
		return operatorAssignArgsAreParams(line, open, close)
	case line[j] == '=':
		k := j + 1
		for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
			k++
		}
		if k < len(line) && (line[k] == '0' || line[k] == 'd') {
			return true
		}
	case line[j] == '-' && j+1 < len(line) && line[j+1] == '>':
		return true
	}
	return false
}

// operatorAssignArgsAreParams 粗判实参列表是否为形参声明列表。
// 形参的典型信号：内置类型/限定符关键字、限定名 `::`、或「首字母大写的
// 类型名 + 另一个标识符」。普通表达式实参（`rhs`、`a * b`）不含这些信号。
func operatorAssignArgsAreParams(line []byte, open, close int) bool {
	args := line[open+1 : close]
	start, depth := 0, 0
	for k := 0; k <= len(args); k++ {
		atEnd := k == len(args)
		if !atEnd {
			switch args[k] {
			case '(', '[', '{', '<':
				depth++
				continue
			case ')', ']', '}', '>':
				if depth > 0 {
					depth--
				}
				continue
			}
		}
		if !atEnd && !(args[k] == ',' && depth == 0) {
			continue
		}
		if argLooksParam(args[start:k]) {
			return true
		}
		start = k + 1
	}
	return false
}

func argLooksParam(arg []byte) bool {
	var idents []string
	for i := 0; i < len(arg); {
		if arg[i] == ':' && i+1 < len(arg) && arg[i+1] == ':' {
			return true
		}
		if !isIdentStartByte(arg[i]) {
			i++
			continue
		}
		s := i
		for i < len(arg) && isIdentChar(arg[i]) {
			i++
		}
		tok := string(arg[s:i])
		if builtinTypeWords[tok] || declQualifierWords[tok] ||
			tok == "const" || tok == "volatile" ||
			tok == "struct" || tok == "class" || tok == "typename" ||
			tok == "unsigned" || tok == "signed" || tok == "long" || tok == "short" {
			return true
		}
		idents = append(idents, tok)
	}
	if len(idents) == 0 {
		return false
	}
	if len(idents[0]) > 0 && idents[0][0] >= 'A' && idents[0][0] <= 'Z' && len(idents) >= 2 {
		return true
	}
	return false
}

// wordAt 读取 pos 起的标识符，返回原文与长度（非标识符返回长度 0）。
func identWordAt(b []byte, pos int) (string, int) {
	if pos >= len(b) || !isIdentStartByte(b[pos]) {
		return "", 0
	}
	s := pos
	for pos < len(b) && isIdentChar(b[pos]) {
		pos++
	}
	return string(b[s:pos]), pos - s
}
