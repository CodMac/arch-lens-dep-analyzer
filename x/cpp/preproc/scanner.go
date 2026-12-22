package preproc

import (
	"bytes"
	"strings"
)

func firstNonSpace(line []byte) int {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '\r') {
		i++
	}
	return i
}

// nextWord 返回 i 处起跳过空白后的下一个标识符区间；无标识符时返回 i,i。
func nextWord(line []byte, i int) (int, int) {
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	s := i
	for i < len(line) && isIdentChar(line[i]) {
		i++
	}
	return s, i
}

// isDeclLike 判定函数式宏的展开体是否为声明（而非语句/表达式），
// 用于决定带分号的独立宏调用是否可置空。按宏体传递解析。
func matchBraceForward(b []byte, open int) int {
	depth := 0
	for j := open; j < len(b); j++ {
		switch b[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// macroSkipSpace 跳过空白（含换行）并返回下标。
func macroSkipSpace(b []byte, pos int) int {
	for pos < len(b) {
		switch b[pos] {
		case ' ', '\t', '\r', '\n':
			pos++
		default:
			return pos
		}
	}
	return pos
}

// macroWordAt 判断 pos 处是否为独立标识符 w，是则返回 w 长度，否则 0。
func macroWordAt(b []byte, pos int, w string) int {
	if pos < 0 || pos+len(w) > len(b) || string(b[pos:pos+len(w)]) != w {
		return 0
	}
	if pos > 0 && isIdentChar(b[pos-1]) {
		return 0
	}
	if pos+len(w) < len(b) && isIdentChar(b[pos+len(w)]) {
		return 0
	}
	return len(w)
}

// macroMatchParen 返回与 open 处 '(' 配对的 ')' 下标（-1 表示无）。
func macroMatchParen(b []byte, open int) int {
	depth := 0
	for j := open; j < len(b); j++ {
		switch b[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// testMacroNames 是「宏调用后紧跟函数体 `{`」的测试框架宏。
// 未展开时 `TEST(a,b) { ... }` 的 body 会成为文件级 compound_statement，
// 内部 lambda/局部变量失去容器（QN 退化为裸 lambda$N / block$N）。
func writeToken(out []byte, pos, width int, tok string) {
	blankRange(out, pos, pos+width)
	if len(tok) > width {
		tok = tok[:width]
	}
	copy(out[pos:], tok)
}

// callSpan 在单行内匹配 from 起的宏调用括号，返回左括号下标与右括号后一位。
func callSpan(line []byte, from int) (open, end int, ok bool) {
	j := from
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j >= len(line) || line[j] != '(' {
		return 0, 0, false
	}
	depth := 0
	for k := j; k < len(line); k++ {
		if line[k] == '(' {
			depth++
		} else if line[k] == ')' {
			depth--
			if depth == 0 {
				return j, k + 1, true
			}
		}
	}
	return 0, 0, false
}

// callSpanAcross 在整段源码上从 from 起配对函数式宏调用的括号（可跨行、跳过
// 字符串/字符字面量），返回绝对下标 [open, end)（open 指向 '('，end 指向 ')' 之后）。
func callSpanAcross(src []byte, from int) (open, end int, ok bool) {
	j := from
	for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n' || src[j] == '\r') {
		j++
	}
	if j >= len(src) || src[j] != '(' {
		return 0, 0, false
	}
	depth := 0
	for k := j; k < len(src); k++ {
		c := src[k]
		if c == '"' || c == '\'' {
			quote := c
			k++
			for k < len(src) {
				if src[k] == '\\' {
					k += 2
					continue
				}
				if src[k] == quote {
					break
				}
				k++
			}
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				return j, k + 1, true
			}
		}
	}
	return 0, 0, false
}

// argStartAt 返回实参列表中第 skip 个实参的起始字节下标。
// open 指向 '('，end 指向配对 ')' 之后；skip 为需跳过的顶层逗号数量。
// 实参不足 skip 个时返回 end-1（即保留空内容）。顶层逗号判定计入
// ()/[]/{} 嵌套深度并跳过字符串/字符字面量。
func argStartAt(src []byte, open, end, skip int) int {
	if open < 0 || end-1 <= open || skip <= 0 {
		return open + 1
	}
	depth := 0
	seen := 0
	for k := open + 1; k < end-1; k++ {
		c := src[k]
		if c == '"' || c == '\'' {
			quote := c
			k++
			for k < end-1 {
				if src[k] == '\\' {
					k += 2
					continue
				}
				if src[k] == quote {
					break
				}
				k++
			}
			continue
		}
		switch c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				seen++
				if seen == skip {
					return k + 1
				}
			}
		}
	}
	return end - 1
}

// nextNonSpaceIs 判断 from 起跳过空白（含换行）后的首个字节是否为 c。
func nextNonSpaceIs(src []byte, from int, c byte) bool {
	for from < len(src) {
		switch src[from] {
		case ' ', '\t', '\r', '\n':
			from++
			continue
		}
		return src[from] == c
	}
	return false
}

// blankRange 把 [from, to) 置为空格（保留换行）。
func blankRange(b []byte, from, to int) {
	for i := from; i < to && i < len(b); i++ {
		if b[i] != '\n' && b[i] != '\r' {
			b[i] = ' '
		}
	}
}

// isMacroLikeName 判定标识符是否形如宏名：全大写/数字/下划线，且含至少一个下划线。
// 用于识别定义在其它头文件、本文件看不到 #define 的注解宏。
// isTypeKeyword 判断是否为类型声明关键字（enum class / enum struct 的中间关键字）。
func isTypeKeyword(s string) bool {
	switch s {
	case "class", "struct", "union", "enum":
		return true
	}
	return false
}

// isAllCapsName 判定是否全大写标识符（允许无下划线，如 HEAD/API）。
// 用于「声明位置的类型宏」等上下文：这些名字几乎只可能是宏。
func isAllCapsName(s string) bool {
	if len(s) < 2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func isMacroLikeName(s string) bool {
	if len(s) < 3 || !bytes.ContainsRune([]byte(s), '_') {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// hasLowerLetter 判断标识符是否含小写字母（即普通标识符形态，
// 而非 `SWAP`/`REQUIRE` 这类全大写宏名形态）。
func hasLowerLetter(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'a' && s[i] <= 'z' {
			return true
		}
	}
	return false
}

// isVisibilityMacro 判定宏名是否形如可见性/导出/调用约定宏：
// `API_AUI_CORE`、`AUI_EXPORT`、`ZEXPORT`、`MY_IMPORT` 等。它们只影响链接
// 属性，从语法中剔除是安全的。
func isVisibilityMacro(s string) bool {
	// 允许无下划线的短名（`ZEXPORT`），但必须是全大写标识符。
	if len(s) < 3 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	// 枚举常量等恰好名为 IMPORT/EXPORT 的标识符不是可见性宏，置空会破坏
	// enum 定义与成员引用。
	if s == "IMPORT" || s == "EXPORT" {
		return false
	}
	if strings.HasPrefix(s, "API_") || strings.HasSuffix(s, "_API") {
		return true
	}
	// 常见调用约定/桥接宏（`JNIEXPORT void JNICALL Java_...`）。
	switch s {
	case "JNICALL", "STDCALL", "CDECL", "FASTCALL", "WINAPI":
		return true
	}
	return strings.HasSuffix(s, "EXPORT") || strings.HasSuffix(s, "IMPORT") ||
		strings.Contains(s, "_EXPORT_") || strings.Contains(s, "_IMPORT_")
}

func isIdentChar(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// isIdentStartByte 判断 c 能否作为标识符首字符。
func isIdentStartByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// objectMacroNames 收集文件内定义的对象式宏名（NAME 后不紧跟 `(`）。
func objectMacroNames(src []byte) map[string]bool {
	names := make(map[string]bool)
	for _, m := range objectMacroDefRe.FindAllSubmatch(src, -1) {
		if len(m[2]) != 0 { // 函数式宏
			continue
		}
		names[string(m[1])] = true
	}
	return names
}

// functionMacroNames 收集文件内定义的函数式宏名（NAME 后紧跟 `(`）。
func functionMacroNames(src []byte) map[string]bool {
	names := make(map[string]bool)
	for _, m := range objectMacroDefRe.FindAllSubmatch(src, -1) {
		if len(m[2]) == 0 {
			continue
		}
		names[string(m[1])] = true
	}
	return names
}

// standaloneMacroName 返回「整行只有宏名（可带行/块注释）」时的宏名，否则返回 ""。
func standaloneMacroName(line []byte) string {
	t := bytes.TrimSpace(line)
	if len(t) == 0 || t[0] == '#' {
		return ""
	}
	if i := bytes.Index(t, []byte("//")); i >= 0 {
		t = bytes.TrimSpace(t[:i])
	}
	if i := bytes.Index(t, []byte("/*")); i >= 0 {
		t = bytes.TrimSpace(t[:i])
	}
	if len(t) == 0 {
		return ""
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return ""
		}
	}
	return string(t)
}

// normalizeCXKeywords 等长置空 C++/CX 扩展关键字前缀（ref/value/interface class|struct）
// 与类名后的 sealed，使 tree-sitter-cpp 按标准 class/struct 解析。

// isMacroLikeName 判定标识符是否形如宏名：全大写/数字/下划线，且含至少一个下划线。
// 用于识别定义在其它头文件、本文件看不到 #define 的注解宏。
// isTypeKeyword 判断是否为类型声明关键字（enum class / enum struct 的中间关键字）。
