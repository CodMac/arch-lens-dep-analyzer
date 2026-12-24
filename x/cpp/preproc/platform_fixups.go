package preproc

import (
	"bytes"
	"strings"
)

// 本文件集中处理「宏无法展开时，等长归一化仍必须产出可解析 C/C++」的跨平台形态：
//   - 调用约定宏（WSAAPI/WINAPI/__stdcall ...）出现在声明符/函数名前；
//   - GNU 命名可变参数宏（`#define f(a, arg...)`）；
//   - 语句位置的 GNU 扩展内联汇编（`asm volatile ("..." : ...)`）；
//   - 「控制/语句前缀宏」调用后紧跟语句（`MACRO(type, item, x) stmt;`）；
//   - 声明关键字前的属性宏（`typedef ATTR struct X`）；
//   - 归一化置空后遗留的非法 `typedef ;` 与初始化列表前导逗号。
//
// 这些形态的共同点是：不展开宏就无法按原样解析，但都可以通过「只改动宏
// 相关 token、保持字节长度」恢复为等价可解析结构，不引入任何 tbox 专用名字。

// callingConventionMacros 是常见调用约定修饰符。它们在 tree-sitter 中不是
// 关键字，未被本项目 include 的 Windows 头文件定义，因而会残留在声明符里
// 产生 ERROR；置空后 `T (      *fp)(...)` / `T       f(...)` 仍是合法声明。
var callingConventionMacros = map[string]bool{
	"WSAAPI": true, "WINAPI": true, "WINAPIV": true, "CALLBACK": true,
	"APIENTRY": true, "NTAPI": true, "PASCAL": true, "STDCALL": true,
	"STDMETHODCALLTYPE": true, "STDAPICALLTYPE": true,
	"__stdcall": true, "__cdecl": true, "__fastcall": true, "__thiscall": true,
	"__vectorcall": true, "__pascal": true, "_stdcall": true, "_cdecl": true,
	"_fastcall": true,
}

// normalizeInlineAsmStatements 置空语句位置的内联汇编整体（含操作数）。
// tree-sitter-c/cpp 只接受基础 `asm("...")`，GCC 扩展的冒号操作数
// （`: "=r"(x) : "r"(y) : "cc"`）会级联成大量 ERROR 并吞掉后续语句。
// 判据：标识符名含 "asm"（asm/__asm/__asm__/__tb_asm__ 等），位于语句起始，
// 到下一个 `(` 之间只允许标识符/空白/注释，然后按字符串感知的括号配对置空。
func normalizeInlineAsmStatements(src []byte) []byte {
	out := append([]byte(nil), src...)
	i := 0
	for i < len(src) {
		if !isIdentStartByte(src[i]) {
			i++
			continue
		}
		s := i
		for i < len(src) && isIdentChar(src[i]) {
			i++
		}
		name := string(src[s:i])
		if !containsAsm(name) || !atStatementStart(src, s) || inDirectiveAt(src, s) {
			continue
		}
		j := i
		ok := true
		for {
			j = skipInlineSpaceComments(src, j)
			if j >= len(src) {
				ok = false
				break
			}
			if src[j] == '(' {
				break
			}
			if !isIdentStartByte(src[j]) {
				ok = false
				break
			}
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
		}
		if !ok {
			continue
		}
		close := matchParenStringAware(src, j)
		if close < 0 {
			continue
		}
		blankRange(out, s, close+1)
		i = close + 1
	}
	return out
}

func containsAsm(name string) bool {
	// asm / __asm / __asm__ / __tb_asm__ 等：去掉前置/后缀下划线后为 "asm" 或
	// 以 "_asm" 结尾（tbox 的 `__tb_asm__`）。asmx() 这类真实函数不受影响。
	t := strings.Trim(strings.ToLower(name), "_")
	return t == "asm" || strings.HasSuffix(t, "_asm")
}

// inDirectiveAt 判断 pos 所在逻辑行是否属于预处理指令（含 `\` 续行）。
// 对指令行内的 token 做等长置空会连行尾 `\` 一起抹掉，破坏逻辑行连续性。
func inDirectiveAt(src []byte, pos int) bool {
	if pos <= 0 || pos > len(src) {
		return false
	}
	start := 0
	for i := pos - 1; i >= 0; i-- {
		if src[i] == '\n' {
			start = i + 1
			break
		}
	}
	for start > 0 {
		prevEnd := start - 1 // '\n'
		prevStart := 0
		for i := prevEnd - 1; i >= 0; i-- {
			if src[i] == '\n' {
				prevStart = i + 1
				break
			}
		}
		k := prevEnd - 1
		for k >= prevStart && (src[k] == '\r' || src[k] == ' ' || src[k] == '\t') {
			k--
		}
		if k >= prevStart && src[k] == '\\' {
			start = prevStart
			continue
		}
		break
	}
	j := start
	for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	return j < len(src) && src[j] == '#'
}

// skipInlineSpaceComments 跳过空白与注释（不跳过预处理指令）。
func skipInlineSpaceComments(src []byte, i int) int {
	for i < len(src) {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n':
			i++
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return len(src)
			}
			i = i + 2 + end + 2
		default:
			return i
		}
	}
	return i
}

// matchParenStringAware 返回与 open 处 `(` 配对的 `)`，跳过字符串/字符字面量与注释。
func matchParenStringAware(src []byte, open int) int {
	depth := 0
	for j := open; j < len(src); j++ {
		switch src[j] {
		case '"', '\'':
			quote := src[j]
			j++
			for j < len(src) {
				if src[j] == '\\' {
					j++
					continue
				}
				if src[j] == quote {
					break
				}
				j++
			}
		case '/':
			if j+1 < len(src) && src[j+1] == '/' {
				for j < len(src) && src[j] != '\n' {
					j++
				}
			} else if j+1 < len(src) && src[j+1] == '*' {
				end := bytes.Index(src[j+2:], []byte("*/"))
				if end < 0 {
					return -1
				}
				j = j + 2 + end + 1
			}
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

// blankDirectiveComments 置空预处理指令（含 `\` 续行的逻辑行）中的注释。
// 预处理指令里的注释不参与语义，但 tree-sitter 对跨行 `/* ... */`（尤其注释
// 内含续行反斜杠，如 `#elif 0/*...\`）处理不稳，会把注释尾部当成代码。
func blankDirectiveComments(src []byte) []byte {
	out := append([]byte(nil), src...)
	pos := 0
	cont := false
	inBlock := false
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		line := src[pos:next]
		isDir := cont || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#"))
		if isDir {
			inQuote := byte(0)
			for i := pos; i < next; i++ {
				c := src[i]
				if c == '\n' {
					continue
				}
				if inBlock {
					out[i] = ' '
					if c == '*' && i+1 < next && src[i+1] == '/' {
						out[i+1] = ' '
						i++
						inBlock = false
					}
					continue
				}
				if inQuote != 0 {
					if c == '\\' {
						i++
						continue
					}
					if c == inQuote {
						inQuote = 0
					}
					continue
				}
				if c == '"' || c == '\'' {
					inQuote = c
					continue
				}
				if c == '*' && i+1 < next && src[i+1] == '/' && !inBlock {
					// 投影可能已把起始 `/*` 所在分支置空，留下孤立 `*/`。
					out[i], out[i+1] = ' ', ' '
					i++
					continue
				}
				if c == '/' && i+1 < next && src[i+1] == '*' {
					out[i], out[i+1] = ' ', ' '
					i++
					inBlock = true
					continue
				}
				if c == '/' && i+1 < next && src[i+1] == '/' {
					for ; i < next && src[i] != '\n'; i++ {
						out[i] = ' '
					}
				}
			}
		}
		cont = endsWithBackslash(line)
		pos = next
	}
	return out
}

// blankResolvedAttributeMacros 置空「展开链可解析为属性说明符」的宏出现处。
// `__tb_pool_data_aligned__`（→ `__tb_cpu_aligned__` → `__attribute__((aligned))`）
// 这类宏出现在 `typedef ATTR struct` / `} ATTR name` 等位置，未展开时会劈裂声明。
func blankResolvedAttributeMacros(src []byte, macros, global map[string]MacroInfo) []byte {
	out := append([]byte(nil), src...)
	pos := 0
	inDirective := false
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		line := src[pos:next]
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			inDirective = endsWithBackslash(line)
			pos = next
			continue
		}
		i := 0
		for i < len(line) {
			if !isIdentStartByte(line[i]) {
				i++
				continue
			}
			s := i
			for i < len(line) && isIdentChar(line[i]) {
				i++
			}
			if isResolvedAttributeMacro(string(line[s:i]), macros, global) {
				blankRange(out, pos+s, pos+i)
			}
		}
		pos = next
	}
	return out
}

func isResolvedAttributeMacro(name string, macros, global map[string]MacroInfo) bool {
	cur := name
	for depth := 0; depth < 5; depth++ {
		m, ok := lookupMacro(macros, global, cur)
		if !ok || m.Kind != MacroObject {
			return false
		}
		body := strings.TrimSpace(m.Body)
		if body == "" {
			return false
		}
		low := strings.ToLower(body)
		if strings.Contains(low, "attribute") || strings.Contains(low, "aligned") || strings.Contains(low, "declspec") {
			return true
		}
		if isIdentOnly(body) {
			cur = body
			continue
		}
		return false
	}
	return false
}

func isIdentOnly(s string) bool {
	if s == "" || !isIdentStartByte(s[0]) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isIdentChar(s[i]) {
			return false
		}
	}
	return true
}

// replaceTypeArgMacroCalls 把「实参含类型语法」的函数式宏调用替换为 `0`。
// tree-sitter 无法把 `tb_va_arg(args, T const*)` / `nalloc_type(n, struct kevent)`
// 当作合法表达式；这类宏只在类型层面成立，用等长 `0` 占位即可保持后续语法。
func replaceTypeArgMacroCalls(src []byte, macros, global map[string]MacroInfo) []byte {
	out := append([]byte(nil), src...)
	i := 0
	for i < len(src) {
		if !isIdentStartByte(src[i]) {
			i++
			continue
		}
		s := i
		for i < len(src) && isIdentChar(src[i]) {
			i++
		}
		name := string(src[s:i])
		m, ok := lookupMacro(macros, global, name)
		if !ok || m.Kind != MacroFunction {
			continue
		}
		j := skipInlineSpaceComments(src, i)
		if j >= len(src) || src[j] != '(' {
			continue
		}
		close := matchParenStringAware(src, j)
		if close < 0 {
			continue
		}
		if inDirectiveAt(src, s) || !argsContainTypeSyntax(src[j+1:close]) {
			continue
		}
		blankRange(out, s, close+1)
		out[s] = '0'
		i = close + 1
	}
	return out
}

func argsContainTypeSyntax(args []byte) bool {
	for _, w := range []string{"const", "volatile", "struct", "union", "enum", "typename", "class"} {
		for k := 0; k+len(w) <= len(args); k++ {
			if hasWordAt(args, k, w) {
				return true
			}
		}
	}
	if bytes.Contains(args, []byte("::")) {
		return true
	}
	// 实参整体是「类型名 + 指针」：`tb_va_arg(args, tb_size_t*)`。
	for _, arg := range splitTopLevelArgs(args) {
		if argIsPointerType(arg) {
			return true
		}
	}
	return false
}

func isBuiltinTypeName(s string) bool {
	for _, w := range strings.Fields(s) {
		switch w {
		case "void", "bool", "char", "short", "int", "long", "float", "double",
			"unsigned", "signed", "wchar_t", "char8_t", "char16_t", "char32_t",
			"size_t", "ssize_t", "ptrdiff_t", "intptr_t", "uintptr_t":
		default:
			return false
		}
	}
	return true
}

func splitTopLevelArgs(args []byte) [][]byte {
	var out [][]byte
	start := 0
	depth := 0
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case '(', '[', '<', '{':
			depth++
		case ')', ']', '>', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, args[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, args[start:])
	return out
}

// argIsPointerType 判断单个宏实参是否仅为「类型名 + 指针/引用」。
func argIsPointerType(arg []byte) bool {
	s := strings.TrimSpace(string(arg))
	if s == "" || !strings.ContainsAny(s, "*&") {
		return false
	}
	// 去掉 const/volatile 与指针/引用符号。
	for {
		changed := false
		for _, q := range []string{"const", "volatile", "struct", "union", "enum"} {
			if strings.HasPrefix(s, q+" ") {
				s = strings.TrimSpace(s[len(q):])
				changed = true
			}
		}
		if changed {
			continue
		}
		break
	}
	s = strings.TrimRight(s, "*&")
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if !strings.ContainsAny(s, "_") && !strings.Contains(s, "::") && !isBuiltinTypeName(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(isIdentChar(c) || c == ':' || c == '<' || c == '>' || c == ' ' || c == ',') {
			return false
		}
	}
	return true
}

// blankCallingConventionMacros 置空调用约定修饰符（非预处理行）。
func blankCallingConventionMacros(src []byte, macros, global map[string]MacroInfo) []byte {
	out := append([]byte(nil), src...)
	isCC := func(name string) bool {
		if callingConventionMacros[name] {
			return true
		}
		if m, ok := lookupMacro(macros, global, name); ok && m.Kind == MacroObject {
			return callingConventionMacros[strings.TrimSpace(m.Body)]
		}
		return false
	}
	pos := 0
	inDirective := false
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		line := src[pos:next]
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			inDirective = endsWithBackslash(line)
			pos = next
			continue
		}
		i := 0
		for i < len(line) {
			if !isIdentStartByte(line[i]) {
				i++
				continue
			}
			s := i
			for i < len(line) && isIdentChar(line[i]) {
				i++
			}
			if isCC(string(line[s:i])) {
				blankRange(out, pos+s, pos+i)
			}
		}
		pos = next
	}
	return out
}

func lookupMacro(macros, global map[string]MacroInfo, name string) (MacroInfo, bool) {
	if m, ok := macros[name]; ok {
		return m, true
	}
	m, ok := global[name]
	return m, ok
}

// blankMacroDefineVariadicParams 处理 GNU 命名可变参数宏：`#define f(a, arg...)`。
// tree-sitter 不接受形参名后直接跟 `...`，会在 `...` 处产生 ERROR，导致整条
// #define 及后续宏体解析异常。把 `IDENT...` 中的 IDENT 等长置空为纯 `...`
// 即恢复标准可变参数形态（宏体内对 IDENT 的引用在语法上仍是普通标识符）。
func blankMacroDefineVariadicParams(src []byte) []byte {
	out := append([]byte(nil), src...)
	pos := 0
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		line := src[pos:next]
		t := bytes.TrimLeft(line, " \t")
		if bytes.HasPrefix(t, []byte("#")) {
			k := 1
			for k < len(t) && (t[k] == ' ' || t[k] == '\t') {
				k++
			}
			if bytes.HasPrefix(t[k:], []byte("define")) {
				// 解析宏名后的形参列表（允许反斜杠续行）。
				p := pos + len(line) - len(t) + k + len("define")
				p = skipMacroParamsStart(src, p)
				if p >= 0 && p < len(src) && src[p] == '(' {
					close := macroMatchParen(src, p)
					if close > p {
						blankVariadicParamNames(out, src, p+1, close)
					}
				}
			}
		}
		pos = next
	}
	return out
}

// skipMacroParamsStart 从 define 之后跳到宏名结束处。
func skipMacroParamsStart(src []byte, p int) int {
	for p < len(src) && (src[p] == ' ' || src[p] == '\t') {
		p++
	}
	for p < len(src) && isIdentChar(src[p]) {
		p++
	}
	for p < len(src) && (src[p] == ' ' || src[p] == '\t') {
		p++
	}
	return p
}

// blankVariadicParamNames 在形参区间内把 `IDENT...` 的 IDENT 置空。
func blankVariadicParamNames(out, src []byte, from, to int) {
	i := from
	for i < to {
		if !isIdentStartByte(src[i]) {
			i++
			continue
		}
		s := i
		for i < to && isIdentChar(src[i]) {
			i++
		}
		j := i
		for j < to && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
			j++
		}
		if j+3 <= to && src[j] == '.' && src[j+1] == '.' && src[j+2] == '.' {
			blankRange(out, s, i)
			i = j
		}
	}
}

// blankStatementMacroPrefixes 置空「语句前缀宏」的调用：`MACRO(args) stmt`。
// 这类宏展开为 for/if 或一条/多条声明语句（如 tbox 的 tb_for_all），未展开时
// 调用实参（含逗号与类型）与后续语句无法按调用语法解析。判据：已知函数式宏
// 位于语句起始，`)` 之后的下一个有效 token 是语句起始（标识符/`(`/`{`），
// 而非 `;`/`,`/`)` 等表达式延续符。
func blankStatementMacroPrefixes(src []byte, macros, global map[string]MacroInfo) []byte {
	out := append([]byte(nil), src...)
	i := 0
	for i < len(src) {
		if !isIdentStartByte(src[i]) {
			i++
			continue
		}
		s := i
		for i < len(src) && isIdentChar(src[i]) {
			i++
		}
		name := string(src[s:i])
		m, ok := lookupMacro(macros, global, name)
		if !ok || m.Kind != MacroFunction || !atStatementStart(src, s) || inDirectiveAt(src, s) {
			continue
		}
		if !macroBodyIsStatementLike(m.Body) {
			continue
		}
		j := skipInlineSpaceComments(src, i)
		if j >= len(src) || src[j] != '(' {
			continue
		}
		close := matchParenStringAware(src, j)
		if close < 0 {
			continue
		}
		k := skipInlineSpaceComments(src, close+1)
		if k >= len(src) {
			continue
		}
		if !isIdentStartByte(src[k]) && src[k] != '(' && src[k] != '{' {
			continue
		}
		blankRange(out, s, close+1)
		i = close + 1
	}
	return out
}

// blankAttributeMacroBeforeTypeKeyword 置空 `typedef ATTR struct X` /
// `ATTR class X` 中位于类型关键字前的属性宏。
func blankAttributeMacroBeforeTypeKeyword(src []byte, macros, global map[string]MacroInfo) []byte {
	out := append([]byte(nil), src...)
	pos := 0
	inDirective := false
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		line := src[pos:next]
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			inDirective = endsWithBackslash(line)
			pos = next
			continue
		}
		i := 0
		for i < len(line) {
			if !isIdentStartByte(line[i]) {
				i++
				continue
			}
			s := i
			for i < len(line) && isIdentChar(line[i]) {
				i++
			}
			name := string(line[s:i])
			if !isAttributeLike(name, macros, global) {
				continue
			}
			j := skipInlineSpaceComments(src, pos+i)
			if j >= len(src) {
				continue
			}
			typeKw := ""
			for _, w := range []string{"struct", "class", "union", "enum"} {
				if hasWordAt(src, j, w) {
					typeKw = w
					break
				}
			}
			if typeKw == "" {
				continue
			}
			blankRange(out, pos+s, pos+i)
		}
		pos = next
	}
	return out
}

func macroBodyIsStatementLike(body string) bool {
	b := []byte(body)
	for _, w := range []string{"for", "while", "if", "switch", "do", "else"} {
		for k := 0; k+len(w) <= len(b); k++ {
			if hasWordAt(b, k, w) {
				return true
			}
		}
	}
	return strings.ContainsAny(body, ";{}")
}

func isAttributeLike(name string, macros, global map[string]MacroInfo) bool {
	if _, ok := lookupMacro(macros, global, name); ok {
		return true
	}
	if strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__") {
		return true
	}
	return isAllCapsName(name) && strings.Contains(name, "_")
}

// SyntheticIdent 描述归一化阶段对一段源码做的「非空白改写」。
// 改写后的文本（含合成标识符 Name）在原始源码中并不存在，因此 Collector /
// Enricher 按字节区间取文本时，必须使用改写后的内容，而不是原文。
// Start/End 是改写区间（含类型关键字与前导空格），Name 是其中合成出的标识符。
type SyntheticIdent struct {
	Start int
	End   int
	Name  string
}

// repairTypedefMacroOnly 修复归一化置空后遗留的 `typedef ;`。
// 原形态通常是 token-paste 类型宏 `typedef TYPE_OF(x);`（如 tbox 的
// `typedef __tb_typeref__(pool);`），宏名与实参被整体置空后 `typedef ;`
// 成为 ERROR 并丢失别名。这里用原源码恢复别名：优先按宏体末尾的
// `A##P##B` token-paste 合成 `A<arg>B`，否则退回实参名，写成 `void <alias>`。
//
// 合成的别名不来自原文，故通过 onSynth 回调上报其字节区间，供 Collector
// 在读取声明符名字时优先采用（原文该区间是宏调用的一部分，直接取会得到垃圾）。
func repairTypedefMacroOnly(out, src []byte, macros, global map[string]MacroInfo, onSynth func(SyntheticIdent)) []byte {
	pos := 0
	for pos < len(out) {
		eol := bytes.IndexByte(out[pos:], '\n')
		next := len(out)
		if eol >= 0 {
			next = pos + eol + 1
		}
		line := out[pos:next]
		t := bytes.TrimLeft(line, " \t")
		if inDirectiveAt(out, pos) {
			pos = next
			continue
		}
		if bytes.HasPrefix(t, []byte("typedef")) && (len(t) == 7 || !isIdentChar(t[7])) {
			afterTd := pos + len(line) - len(t) + len("typedef")
			semi := bytes.IndexByte(out[afterTd:next], ';')
			if semi >= 0 {
				semi += afterTd
			}
			if semi > afterTd {
				onlySpace := true
				for k := afterTd; k < semi; k++ {
					if out[k] != ' ' && out[k] != '\t' && out[k] != '\r' && out[k] != '\n' {
						onlySpace = false
						break
					}
				}
				if onlySpace {
					region := semi - afterTd
					for _, rep := range synthesizeTypedef(src[afterTd:semi], macros, global) {
						if rep != "" && len(rep) <= region {
							copy(out[afterTd:], rep)
							if onSynth != nil {
								if name := typedefAliasName(rep); name != "" {
									onSynth(SyntheticIdent{
										Start: afterTd,
										End:   afterTd + len(rep),
										Name:  name,
									})
								}
							}
							break
						}
					}
				}
			}
		}
		pos = next
	}
	return out
}

// synthesizeTypedef 依据原声明片段（如 ` __tb_typeref__(pool)`）构造候选
// 替换文本，按优先级返回（token-paste 别名优先，实参名兜底）。
func synthesizeTypedef(orig []byte, macros, global map[string]MacroInfo) []string {
	open := bytes.IndexByte(orig, '(')
	if open < 0 {
		return nil
	}
	close := macroMatchParen(orig, open)
	if close < 0 {
		return nil
	}
	arg := lastIdent(orig[open+1 : close])
	if arg == "" {
		return nil
	}
	var cands []string
	if name := macroNameBefore(orig, open); name != "" {
		if m, ok := lookupMacro(macros, global, name); ok {
			if alias := tokenPasteAlias(m.Body, arg); alias != "" {
				cands = append(cands, " void "+alias)
			}
		}
	}
	cands = append(cands, " void "+arg)
	return cands
}

// typedefAliasName 返回合成 typedef 文本末尾的别名（` void tb_pool_ref_t` -> `tb_pool_ref_t`）。
func typedefAliasName(rep string) string {
	return lastIdent([]byte(rep))
}

// macroNameBefore 返回 open 之前紧邻的标识符（跳过一个 `(` 前的空白）。
func macroNameBefore(orig []byte, open int) string {
	k := open - 1
	for k >= 0 && (orig[k] == ' ' || orig[k] == '\t') {
		k--
	}
	e := k + 1
	for k >= 0 && isIdentChar(orig[k]) {
		k--
	}
	return string(orig[k+1 : e])
}

func lastIdent(b []byte) string {
	end := len(b)
	for end > 0 && !isIdentChar(b[end-1]) {
		end--
	}
	start := end
	for start > 0 && isIdentChar(b[start-1]) {
		start--
	}
	return string(b[start:end])
}

// tokenPasteAlias 从宏体末尾的 `A##P##B` 合成别名 `A<arg>B`。
func tokenPasteAlias(body, arg string) string {
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return ""
	}
	last := strings.TrimRight(fields[len(fields)-1], ";,)")
	if !strings.Contains(last, "##") {
		return ""
	}
	parts := strings.Split(last, "##")
	if len(parts) < 2 {
		return ""
	}
	alias := parts[0] + arg + parts[len(parts)-1]
	if alias == "" {
		return ""
	}
	for i := 0; i < len(alias); i++ {
		if !isIdentChar(alias[i]) {
			return ""
		}
	}
	return alias
}

// removeDanglingInitializerCommas 置空初始化列表中的前导/重复逗号。
// 宏被整体置空后（如 `{\n MACRO(x)\n, MACRO(y) }` 或 `{\n tb_null\n, f }`）
// 会留下 `{,` / `{ ,` / `,,`，在 C 中是 ERROR；逗号本身不承载元素，置空安全。
func removeDanglingInitializerCommas(src []byte) []byte {
	out := append([]byte(nil), src...)
	depth := 0
	prev := byte(0) // 上一个有效 token 的结束字符
	pos := 0
	inDirective := false
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		line := src[pos:next]
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			inDirective = endsWithBackslash(line)
			pos = next
			continue
		}
		for i := 0; i < len(line); {
			c := line[i]
			switch {
			case c == '"' || c == '\'':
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
				prev = quote
			case c == '/' && i+1 < len(line) && line[i+1] == '/':
				i = len(line)
			case c == '/' && i+1 < len(line) && line[i+1] == '*':
				end := bytes.Index(line[i+2:], []byte("*/"))
				if end < 0 {
					i = len(line)
				} else {
					i = i + 2 + end + 2
				}
			case c == ' ' || c == '\t' || c == '\r' || c == '\n':
				i++
			case c == '{':
				depth++
				prev = c
				i++
			case c == '}':
				if depth > 0 {
					depth--
				}
				prev = c
				i++
			case c == ',':
				if prev == '{' || prev == ',' {
					if depth > 0 {
						out[pos+i] = ' '
					}
					i++
					continue
				}
				prev = c
				i++
			default:
				prev = c
				i++
			}
		}
		pos = next
	}
	return out
}
