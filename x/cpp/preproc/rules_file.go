package preproc

import (
	"strings"
)

// stringLiteralKind 判断展开体是否只由一个或多个字符串字面量组成
// （`"x"`、`"a" "b"`、`L"x"`、`R"(x)"`）。返回编码前缀（可能为空）与是否
// 原始字符串。调用点据此等长改写为同宽字符串字面量，恢复字符串拼接语法。
func stringLiteralKind(body string) (prefix string, raw, ok bool) {
	b := strings.TrimSpace(body)
	if b == "" {
		return "", false, false
	}
	first := true
	for {
		b = strings.TrimSpace(b)
		if b == "" {
			break
		}
		p := ""
		i := 0
		for i < len(b) && i < 3 {
			c := b[i]
			if c == 'u' || c == 'U' || c == 'L' || c == 'R' {
				p += string(c)
				i++
				continue
			}
			if c == '8' && p == "u" {
				p += "8"
				i++
				continue
			}
			break
		}
		isRaw := strings.HasSuffix(p, "R")
		if isRaw {
			p = strings.TrimSuffix(p, "R")
		}
		if i >= len(b) || b[i] != '"' {
			return "", false, false
		}
		if first {
			prefix = p
			raw = isRaw
			first = false
		} else if p != prefix || isRaw != raw {
			prefix, raw = "", false
		}
		i++
		if isRaw {
			delimStart := i
			for i < len(b) && b[i] != '(' {
				i++
			}
			if i >= len(b) {
				return "", false, false
			}
			delim := b[delimStart:i]
			i++
			close := strings.Index(b[i:], ")"+delim+`"`)
			if close < 0 {
				return "", false, false
			}
			i += close + len(")"+delim+`"`)
		} else {
			closed := false
			for i < len(b) {
				if b[i] == '\\' {
					i += 2
					continue
				}
				if b[i] == '"' {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return "", false, false
			}
		}
		b = b[i:]
	}
	return prefix, raw, true
}

// controlFlowObjectReplacement 给出控制流对象宏在语句起始处的等长改写：
//   - 关键字-only（`if`/`if constexpr`）：调用点提供 `(cond)` 时改写为关键字；
//   - 自带条件头（`if (1)`）：优先写回宏体，宽度不足时写 `if(1)` 等价形态；
//   - `for`：写回宏体或 `for(;;)`；`do`：返回空串表示置空（块后 `while` 仍合法）。
//
// ok=false 表示当前宽度无法安全改写，交由调用方回退。
func controlFlowObjectReplacement(body string, width int, userCond bool) (string, bool) {
	if body == "" {
		return "", false
	}
	i := 0
	for i < len(body) && isIdentChar(body[i]) {
		i++
	}
	kw := body[:i]
	rest := strings.TrimSpace(body[i:])
	switch kw {
	case "if", "while", "switch":
		if rest == "" || rest == "constexpr" {
			if userCond {
				return kw, true
			}
			return "", false
		}
		r := rest
		if strings.HasPrefix(r, "constexpr") {
			r = strings.TrimSpace(strings.TrimPrefix(r, "constexpr"))
		}
		if !headerOnlyParen(r) {
			return "", false
		}
		if userCond {
			return kw, true
		}
		if len(body) <= width {
			return body, true
		}
		synth := kw + "(1)"
		if len(synth) <= width {
			return synth, true
		}
		return "", false
	case "for":
		if len(body) <= width {
			return body, true
		}
		if len("for(;;)") <= width {
			return "for(;;)", true
		}
		return "", false
	case "do":
		return "", true
	}
	return "", false
}

// nextPureStringMacro 判断 line[i:] 跳过空白后是否为另一个「展开体为字符串
// 字面量」的对象式宏，是则返回该宏的起止（行内下标）。
func nextPureStringMacro(line []byte, i int, cat *Catalog) (int, int, bool) {
	j := i
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	start := j
	for j < len(line) && isIdentChar(line[j]) {
		j++
	}
	if j == start {
		return 0, 0, false
	}
	info, ok := cat.lookup(string(line[start:j]))
	if !ok || info.Kind != MacroObject {
		return 0, 0, false
	}
	if _, _, ok := stringLiteralKind(strings.TrimSpace(info.Body)); !ok {
		return 0, 0, false
	}
	return start, j, true
}

// isStringStartAt 判断 src[i:] 是否以字符串字面量开头（可带编码前缀）。
func isStringStartAt(src []byte, i int) bool {
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= len(src) {
		return false
	}
	if src[i] == '"' {
		return true
	}
	for k := 0; k < 3 && i < len(src); k++ {
		c := src[i]
		if c == 'u' || c == 'U' || c == 'L' || c == 'R' || (c == '8' && k > 0) {
			i++
			continue
		}
		break
	}
	return i < len(src) && src[i] == '"'
}

// isStringEndBefore 判断 src[:i] 是否以字符串字面量结尾（右引号）。
func isStringEndBefore(src []byte, i int) bool {
	j := i - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
		j--
	}
	return j >= 0 && src[j] == '"'
}

// indentOnlyBefore 判断 pos 之前到行首是否只有空白（即 token 是物理行首 token）。
func indentOnlyBefore(src []byte, pos int) bool {
	for i := pos - 1; i >= 0; i-- {
		if src[i] == '\n' {
			return true
		}
		if src[i] != ' ' && src[i] != '\t' && src[i] != '\r' {
			return false
		}
	}
	return true
}

// atStatementStart 判断 pos 处 token 是否位于语句起始位置：行首或紧跟在
// `{ } ; : )` 之后（`else` 也视为语句起始）。用于避免把表达式位置的控制流宏
// 改写成 `if/while`。
func atStatementStart(src []byte, pos int) bool {
	i := pos - 1
	for i >= 0 && (src[i] == ' ' || src[i] == '\t') {
		i--
	}
	if i < 0 || src[i] == '\n' {
		return true
	}
	switch src[i] {
	case '{', '}', ';', ':', ')':
		return true
	}
	j := i
	for j >= 0 && isIdentChar(src[j]) {
		j--
	}
	return string(src[j+1:i+1]) == "else"
}
