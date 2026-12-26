package preproc

import (
	"bytes"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// normalizeDeclarationMacroDefs 处理「宏生成函数声明/定义」的通用形态：
//
//	define_method(ret, name, (params)) { body }      // 定义
//	declare_method(ret, name, (params));             // 声明
//	declare_static_method(ret, name, (params));      // 类内声明
//
// 这类宏（yomm2、各类 method/registration DSL）不在本文件展开，tree-sitter 会把
// `MACRO(args) {` 误解析成名为 `MACRO` 的伪函数（实参被当成形参），或对无体的
// `MACRO(args);` 报 ERROR 并级联污染其后的真实声明（如 `int main(`），进而
// 产生文件作用域的孤儿 `block$N`。此处按**语法形态**而非宏名识别并等长改写为
// `void <name>(<params>)`：
//   - 行首（可带 `template<...>` 前缀）的已知函数式宏调用；
//   - 实参中存在「紧跟合法声明符名之后」的整体括号元组（方法形参表）；
//   - 调用后是 `{`（定义）、`;`（声明），或二者之间的声明符后缀
//     （const/noexcept/override/final/尾置返回/构造函数初始化列表/=0/=default/=delete/try）；
//   - 调用点位于声明作用域（命名空间/类），不在函数体内（避免把断言类表达式
//     语句宏误改成伪函数）。
//
// 名字取「形参元组紧邻的前一个实参」（须是合法声明符名：限定名/模板方法/
// operator/析构），形参取该元组内容。返回类型无法在不展开宏的前提下确定，统一
// 写 `void`（返回类型不进 QN；析构名不带返回类型）。改写为非空白改写，通过
// onSynth 上报区间供解析层覆盖原文，否则 Collector 回原文取名会读到
// `define_method(...)` 片段。等长放不下时**跳过**而非截断名字/丢形参：宁可保持
// 原样（已知限制），也不产出错误 QN。
func normalizeDeclarationMacroDefs(out, src []byte, macros, global map[string]MacroInfo, onSynth func(SyntheticIdent)) []byte {
	cat := newCatalog(src, macros, global)
	skipRoles := RoleAttributeObject | RoleAttributeCall | RoleType | RoleGuard |
		RoleControlFlowObject | RoleControlFlowCall | RoleLambdaTail | RoleDefaultValue | RolePaste
	scopes := scanBraceScopes(src)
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
		inDirective = false
		i := 0
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		// 行首可带模板头：`template <...> MACRO(...) {`。
		if k, ok := skipTemplateHeader(line, i); ok {
			i = k
		}
		s := i
		for i < len(line) && isIdentChar(line[i]) {
			i++
		}
		name := string(line[s:i])
		if name == "" || i >= len(line) || line[i] != '(' {
			pos = next
			continue
		}
		if _, ok := cat.lookup(name); !ok || cat.Role(name)&skipRoles != 0 {
			pos = next
			continue
		}
		start := pos + s
		// 只处理声明作用域：函数体内的同形表达式语句宏（断言/检查）不是声明。
		if !inDeclarationScope(scopes, start) {
			pos = next
			continue
		}
		open, end, ok := callSpanAcross(src, pos+i)
		if !ok {
			pos = next
			continue
		}
		args := splitTopLevelArgs(src[open+1 : end-1])
		fname, params, ok := pickDeclMacroDecl(args)
		if !ok {
			pos = next
			continue
		}
		ok, trailingRet := declTerminatorAhead(src, end)
		if !ok {
			pos = next
			continue
		}
		repl := synthDeclMacroFunction(fname, params, trailingRet)
		width := end - start
		if repl == "" || len(repl) > width {
			// 等长约束下放不下：保持原样，不产出被截断的名字或丢失形参。
			pos = next
			continue
		}
		writeEqualDecl(out, src, start, end, repl)
		if onSynth != nil {
			onSynth(SyntheticIdent{Start: start, End: end, Name: lastQNSegment(fname)})
		}
		pos = next
	}
	return out
}

// skipTemplateHeader 跳过行首的 `template <...>` 头，返回其后第一个非空白下标。
// 无模板头或括号未闭合时返回 false，保持原下标。
func skipTemplateHeader(line []byte, i int) (int, bool) {
	const kw = "template"
	if i+len(kw) > len(line) || string(line[i:i+len(kw)]) != kw {
		return i, false
	}
	j := i + len(kw)
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j >= len(line) || line[j] != '<' {
		return i, false
	}
	depth := 0
	for ; j < len(line); j++ {
		switch line[j] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				j++
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				return j, true
			}
		}
	}
	return i, false
}

// declTerminatorAhead 判断宏调用 end 之后是否进入函数声明符的「终止形态」：
// 直接 `{`/`;`，或经过声明符后缀（cv/ref/noexcept/override/final/尾置返回/
// `= 0|default|delete`/try）。第二个返回值表示存在尾置返回类型（`-> Ret`），
// 此时合成返回类型须用 `auto` 而非 `void`，否则 `void f() -> Ret` 非法。
//
// 构造函数初始化列表（`:`）不在此识别：合成 `void Ctor(...) : base(...)` 非法，
// 无法在不确认「名字等于宿主类名」的前提下生成合法构造器，故保持原样（既定边界）。
func declTerminatorAhead(src []byte, end int) (ok, trailingReturn bool) {
	j := end
	for {
		for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
			j++
		}
		if j >= len(src) {
			return false, trailingReturn
		}
		switch src[j] {
		case '{', ';':
			return true, trailingReturn
		case '&':
			j++
			if j < len(src) && src[j] == '&' {
				j++
			}
		case '=':
			return scanToDeclEnd(src, j+1), trailingReturn
		case '-':
			if j+1 < len(src) && src[j+1] == '>' {
				return scanToDeclEnd(src, j+2), true
			}
			return false, trailingReturn
		default:
			if !isIdentChar(src[j]) {
				return false, trailingReturn
			}
			wordStart := j
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
			switch string(src[wordStart:j]) {
			case "const", "volatile", "override", "final", "mutable", "try", "noexcept":
				// noexcept 可能带 `(expr)`。
				if string(src[wordStart:j]) == "noexcept" {
					k := j
					for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
						k++
					}
					if k < len(src) && src[k] == '(' {
						if _, ae, ok := callSpanAcross(src, k); ok {
							j = ae
						}
					}
				}
			case "throw":
				k := j
				for k < len(src) && (src[k] == ' ' || src[k] == '\t') {
					k++
				}
				if k < len(src) && src[k] == '(' {
					if _, ae, ok := callSpanAcross(src, k); ok {
						j = ae
					}
				}
			case "requires":
				return scanToDeclEnd(src, j), trailingReturn
			default:
				return false, trailingReturn
			}
		}
	}
}

// scanToDeclEnd 从 from 起寻找顶层 `{` 或 `;`（跳过括号/字符串），遇到顶层 `}`
// 或 EOF 视为失败。用于尾置返回类型、`= default`/`= delete`/`= 0` 等后缀。
func scanToDeclEnd(src []byte, from int) bool {
	depth := 0
	for k := from; k < len(src); k++ {
		switch src[k] {
		case '"', '\'':
			quote := src[k]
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
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case '{':
			if depth == 0 {
				return true
			}
			depth++
		case '}':
			if depth == 0 {
				return false
			}
			depth--
		case ';':
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

// braceScope 描述一个大括号块：open/close 为 `{`/`}` 的字节下标，decl 表示该块
// 是否是命名空间/类/枚举等「声明作用域」（而非函数体/控制流块）。
type braceScope struct {
	open, close int
	decl        bool
}

// scanBraceScopes 单遍扫描源码，跳过注释/字符串/预处理指令，收集所有大括号块的
// 作用域类别。块头（`{` 之前到上一个 `;`/`{`/`}` 之间的文本）含 `)` 视为函数/
// 控制流块，否则含 namespace/class/struct/union/enum/extern 视为声明作用域。
//
// 分类在「去注释/字符串/指令」的副本 `code` 上进行：否则块头里的注释
// （`// Copyright (c) 2021`）或 `#define X(...)` 的括号会被误判为函数参数表，
// 把整个命名空间块降级为非声明作用域，导致其中的声明宏被跳过。
func scanBraceScopes(src []byte) []braceScope {
	code := append([]byte(nil), src...)
	var out []braceScope
	var stack []int
	i := 0
	for i < len(src) {
		c := src[i]
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				start := i
				for i < len(src) && src[i] != '\n' {
					i++
				}
				blankBytes(code, start, i)
				continue
			}
			if src[i+1] == '*' {
				start := i
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				if i+1 < len(src) {
					i += 2
				}
				blankBytes(code, start, i)
				continue
			}
		}
		if c == '"' || c == '\'' {
			start := i
			quote := c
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
			blankBytes(code, start, i)
			continue
		}
		if c == '#' && helper.AtLineStart(src, i) {
			start := i
			for i < len(src) && src[i] != '\n' {
				if src[i] == '\\' && i+1 < len(src) && src[i+1] == '\n' {
					i += 2
					continue
				}
				i++
			}
			blankBytes(code, start, i)
			continue
		}
		switch c {
		case '{':
			stack = append(stack, i)
		case '}':
			if n := len(stack); n > 0 {
				open := stack[n-1]
				stack = stack[:n-1]
				out = append(out, braceScope{open: open, close: i, decl: isDeclScopeHeader(code, open)})
			}
		}
		i++
	}
	return out
}

// blankBytes 把 code[from:to) 的可见字符置为空格，保留换行以维持行结构。
func blankBytes(code []byte, from, to int) {
	for k := from; k < to && k < len(code); k++ {
		if code[k] != '\n' {
			code[k] = ' '
		}
	}
}

// isDeclScopeHeader 判定 open 处 `{` 所开启的块是否声明作用域。src 须是已去除
// 注释/字符串/预处理指令的副本。
func isDeclScopeHeader(src []byte, open int) bool {
	// 向前取块头，最多 512 字节，遇到上一个顶层边界停止。
	start := open
	limit := 512
	for k := open - 1; k >= 0 && limit > 0; k-- {
		switch src[k] {
		case ';', '{', '}':
			start = k + 1
			limit = 0
		case '\n':
			// 换行不算边界（头可跨行），但计入预算。
			start = k + 1
			limit--
		default:
			start = k
			limit--
		}
	}
	header := src[start:open]
	if bytes.ContainsRune(header, ')') {
		return false
	}
	for _, w := range []string{"namespace", "class", "struct", "union", "enum", "extern"} {
		if containsWord(header, w) {
			return true
		}
	}
	return false
}

// containsWord 报告 text 中是否以「标识符边界」出现 word。
func containsWord(text []byte, word string) bool {
	for i := 0; i+len(word) <= len(text); i++ {
		if string(text[i:i+len(word)]) != word {
			continue
		}
		if i > 0 && isIdentChar(text[i-1]) {
			continue
		}
		if j := i + len(word); j < len(text) && isIdentChar(text[j]) {
			continue
		}
		return true
	}
	return false
}

// inDeclarationScope 报告 pos 是否位于声明作用域（所有外层块都是命名空间/类）。
// pos 在文件作用域（无外层块）时也为真。
func inDeclarationScope(scopes []braceScope, pos int) bool {
	for _, s := range scopes {
		if s.open < pos && pos < s.close && !s.decl {
			return false
		}
	}
	return true
}

// pickDeclMacroDecl 找到「紧跟合法声明符名之后」的第一个形参元组，返回方法名与
// 形参文本。元组前必须是合法声明符名（限定名/模板方法/operator/析构），避免把
// 返回类型或后置属性实参误当名字/形参。
func pickDeclMacroDecl(args [][]byte) (name, params string, ok bool) {
	for ti := 1; ti < len(args); ti++ {
		inner, isTuple := parenWrappedTypeTuple(args[ti])
		if !isTuple {
			continue
		}
		nm := strings.TrimSpace(string(args[ti-1]))
		if validDeclaratorName(nm) {
			return nm, strings.TrimSpace(inner), true
		}
	}
	return "", "", false
}

// validDeclaratorName 判定是否为合法的函数声明符名：`[::]seg(::seg)*`，每段是
// 简单标识符 / 模板方法 `f<...>` / `operatorX` / 析构 `~T`。末段不得是类型关键字。
func validDeclaratorName(s string) bool {
	s = strings.TrimPrefix(s, "::")
	if s == "" {
		return false
	}
	segs := splitQNSegments(s)
	for _, seg := range segs {
		if !validDeclaratorSegment(strings.TrimSpace(seg)) {
			return false
		}
	}
	return !isTypeishKeyword(lastQNSegment(s))
}

// splitQNSegments 按顶层 `::` 切分限定名（忽略模板实参内的 `::`）。
func splitQNSegments(s string) []string {
	var segs []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(', '[':
			depth++
		case '>', ')', ']':
			if depth > 0 {
				depth--
			}
		}
		if depth == 0 && s[i] == ':' && i+1 < len(s) && s[i+1] == ':' {
			segs = append(segs, s[start:i])
			i++
			start = i + 1
		}
	}
	return append(segs, s[start:])
}

// validDeclaratorSegment 判定单个声明符名段。
func validDeclaratorSegment(seg string) bool {
	if seg == "" {
		return false
	}
	if strings.HasPrefix(seg, "operator") {
		rest := seg[len("operator"):]
		// 转换运算符 `operator T` / `operator new` 等：带空格前缀。
		if strings.HasPrefix(rest, " ") {
			return strings.TrimSpace(rest) != ""
		}
		if rest == "" {
			return false
		}
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case '=', '+', '-', '*', '/', '%', '<', '>', '!', '&', '|', '^', '~', '[', ']', '(', ')', ',':
				continue
			default:
				return false
			}
		}
		return true
	}
	if strings.HasPrefix(seg, "~") {
		return isSimpleIdentifier(seg[1:])
	}
	// 模板方法 `f<...>`：剥离末尾实参列表后再校验。
	if lt := strings.IndexByte(seg, '<'); lt > 0 && strings.HasSuffix(seg, ">") {
		return isSimpleIdentifier(seg[:lt])
	}
	return isSimpleIdentifier(seg)
}

// synthDeclMacroFunction 合成等长替换文本。析构名不带返回类型（`~T(...)`）；
// 有尾置返回类型时返回类型位置用 `auto`；其余统一 `void <name>(<params>)`。
func synthDeclMacroFunction(name, params string, trailingReturn bool) string {
	if strings.HasPrefix(lastQNSegment(name), "~") {
		return name + "(" + params + ")"
	}
	ret := "void "
	if trailingReturn {
		ret = "auto "
	}
	return ret + name + "(" + params + ")"
}

// writeEqualDecl 把 repl 连续写到 [start,end)（覆盖换行），再把该区间原有的换行
// 移到合成声明之后，保持总行数/字节偏移不变（与 normalizeTestMacros 一致）。
func writeEqualDecl(out, src []byte, start, end int, repl string) {
	for k := start; k < end; k++ {
		if out[k] != '\n' {
			out[k] = ' '
		}
	}
	copy(out[start:end], repl)
	declEnd := len(repl)
	for declEnd > 0 && repl[declEnd-1] == ' ' {
		declEnd--
	}
	insert := start + declEnd
	for k := start; k < end; k++ {
		if src[k] != '\n' {
			continue
		}
		if k >= insert {
			out[k] = '\n'
			insert = k + 1
		} else {
			out[insert] = '\n'
			insert++
		}
	}
}

// parenWrappedTypeTuple 判断实参 a 是否整体被括号包裹（方法形参元组），是则返回
// 内层文本。
func parenWrappedTypeTuple(arg []byte) (string, bool) {
	a := strings.TrimSpace(string(arg))
	if len(a) < 2 || a[0] != '(' || a[len(a)-1] != ')' {
		return "", false
	}
	depth := 0
	for i := 0; i < len(a); i++ {
		switch a[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i != len(a)-1 {
				return "", false // 外层括号提前闭合，不是一个包裹元组
			}
		}
	}
	return a[1 : len(a)-1], depth == 0
}

func lastQNSegment(s string) string {
	if i := strings.LastIndex(s, "::"); i >= 0 {
		return s[i+2:]
	}
	return s
}

// isTypeishKeyword 判断标识符是否为 C++ 关键字或内建类型名（不应作为函数名）。
func isTypeishKeyword(s string) bool {
	switch s {
	case "void", "bool", "char", "short", "int", "long", "float", "double",
		"signed", "unsigned", "auto", "const", "volatile", "static", "inline",
		"virtual", "explicit", "constexpr", "consteval", "constinit", "mutable",
		"struct", "class", "union", "enum", "typename", "template", "using",
		"typedef", "namespace", "public", "private", "protected", "friend",
		"operator", "return", "new", "delete", "this", "nullptr", "true", "false",
		"wchar_t", "char8_t", "char16_t", "char32_t", "size_t", "auto&",
		"decltype", "noexcept", "override", "final":
		return true
	}
	return false
}
