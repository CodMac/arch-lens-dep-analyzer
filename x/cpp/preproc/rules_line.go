package preproc

import (
	"bytes"
	"strings"
)

func (c *blankLineCtx) blankLeadingObjectMacros() {
	i := c.pos
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	if i >= c.eol || c.src[i] == '#' {
		return
	}
	var spans [][2]int
	for {
		j := i
		for j < c.eol && (c.src[j] == ' ' || c.src[j] == '\t') {
			j++
		}
		s := j
		for j < c.eol && isIdentChar(c.src[j]) {
			j++
		}
		if j == s {
			break
		}
		name := string(c.src[s:j])
		// 宏可能定义在其它头文件（如 gtest-port.h），本文件看不到 #define，
		// 故对「全大写且含下划线」的宏名同样接受。
		if !c.cat.isObject(name) {
			break
		}
		// 已知且展开体非空/非属性的对象宏是真实类型/值宏（如
		// `#define __int64 long long`），不能当作行首可见性宏置空，
		// 否则返回类型被抹掉（`__int64 Timer::GetTime()` → 缺 return_type）。
		if _, known := c.cat.lookup(name); known && !c.cat.HasRole(name, RoleAttributeObject) {
			break
		}
		spans = append(spans, [2]int{s, j})
		i = j
	}
	if len(spans) == 0 {
		return
	}
	j := i
	for j < c.eol && (c.src[j] == ' ' || c.src[j] == '\t') {
		j++
	}
	s := j
	for j < c.eol && isIdentChar(c.src[j]) {
		j++
	}
	qualified := j+1 < c.eol && c.src[j] == ':' && c.src[j+1] == ':'
	// 宏后立即是 `A::B(`（限定声明符，且没有额外类型 token）：更可能是
	// 「未知返回类型 + 类外定义」——`ULONG_PTR WinIoCompletionPort::nextKey()`，
	// 而不是属性宏。置空会把它误判成构造器定义并丢失返回类型。
	if qualified {
		k := j + 2
		for k < c.eol && (c.src[k] == ' ' || c.src[k] == '\t') {
			k++
		}
		s2 := k
		for k < c.eol && isIdentChar(c.src[k]) {
			k++
		}
		k2 := k
		for k2 < c.eol && (c.src[k2] == ' ' || c.src[k2] == '\t') {
			k2++
		}
		if k > s2 && k2 < c.eol && c.src[k2] == '(' {
			return
		}
	}
	// 自定义类型返回类型/变量声明：`GTEST_API_ AssertionResult f(...)`、
	// `PUGI__FN xml_attribute x;`、`MY_ATTR const int g = 0;`。
	// 判据：宏之后是「声明起始形态」（类型/限定词/声明关键字 + 声明符）。
	if !qualified && !looksLikeDeclarationAfter(c.src[:c.eol], s) {
		return
	}
	for _, sp := range spans {
		c.blank(sp[0], sp[1])
	}
}

// looksLikeDeclarator 判定 line[from:] 是否形如「类型 + 声明符(」。
// 用于识别行首注解宏之后的真实函数声明（宏 + 自定义类型 + 函数名）。
// 只扫描到第一个 `(` / `=` / `;`，避免把 `MACRO Type var = f();` 误判为声明。
func looksLikeDeclarator(line []byte, from int) bool {
	i := from
	idents := 0
	qualified := false
	for i < len(line) {
		c := line[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == ':' && i+1 < len(line) && line[i+1] == ':':
			qualified = true
			i += 2
		case c == '*' || c == '&':
			i++
		case c == '<':
			depth := 0
			for i < len(line) {
				if line[i] == '<' {
					depth++
				} else if line[i] == '>' {
					depth--
					if depth == 0 {
						i++
						break
					}
				}
				i++
			}
		case isIdentChar(c):
			for i < len(line) && isIdentChar(line[i]) {
				i++
			}
			idents++
		case c == '(':
			return qualified || idents >= 2
		default:
			return false
		}
	}
	return false
}

// qualifiedDeclaratorAfter 判断 line[from:] 是否为「一个标识符 + :: + 标识符 + (」
// 形态（`ULONG_PTR W::nextKey(`）——即未知返回类型后直接跟类外定义。此时前一个
// 宏更可能是返回类型而非注解宏，不能置空。
func qualifiedDeclaratorAfter(line []byte, from int) bool {
	i := from
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	s := i
	for i < len(line) && isIdentChar(line[i]) {
		i++
	}
	if i == s || i+1 >= len(line) || line[i] != ':' || line[i+1] != ':' {
		return false
	}
	i += 2
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	s = i
	for i < len(line) && isIdentChar(line[i]) {
		i++
	}
	if i == s {
		return false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i < len(line) && line[i] == '('
}

// declStarterWords 是声明开头可能出现的类型/声明关键字。命中即说明行首
// 未知宏之后确实是声明，可按属性宏置空。
var declStarterWords = func() map[string]bool {
	m := map[string]bool{
		"struct": true, "class": true, "union": true, "enum": true,
		"typedef": true, "using": true, "template": true, "namespace": true,
		"friend": true, "typename": true, "decltype": true, "mutable": true,
		"register": true, "thread_local": true, "alignas": true,
	}
	for w := range builtinTypeWords {
		m[w] = true
	}
	for w := range declQualifierWords {
		m[w] = true
	}
	return m
}()

// looksLikeDeclarationAfter 判断 line[from:] 是否形如声明（而非表达式/语句）。
// 既接受 `Type f(`（有声明符），也接受 `const int x;`、`MyType v = ...;`、
// `int a[3];`、`enum E {` 等无 `(` 的声明。
func looksLikeDeclarationAfter(line []byte, from int) bool {
	i := from
	idents := 0
	sawStart := false
	destructor := false
	for i < len(line) {
		c := line[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == ':' && i+1 < len(line) && line[i+1] == ':':
			i += 2
		case c == '~':
			destructor = true
			i++
		case c == '*' || c == '&':
			i++
		case c == '<':
			depth := 0
			for i < len(line) {
				if line[i] == '<' {
					depth++
				} else if line[i] == '>' {
					depth--
					if depth == 0 {
						i++
						break
					}
				}
				i++
			}
		case isIdentChar(c):
			s := i
			for i < len(line) && isIdentChar(line[i]) {
				i++
			}
			if declStarterWords[string(line[s:i])] {
				sawStart = true
			}
			idents++
		case c == '(':
			return destructor || sawStart || idents >= 2 || looksLikeDeclarator(line, from)
		case c == ';' || c == ',' || c == '=' || c == '[' || c == '{':
			// 只有一个标识符时更可能是「未知类型宏 + 变量名」
			// （`CGRAPH_UNIQUE_LOCK lock;`），不能当注解宏置空。
			return sawStart || idents >= 2
		default:
			return false
		}
	}
	return false
}

// blankTrailingMacroAfterParen 置空函数声明符 `)` 之后的尾随对象式宏。
//
// 例：`PUGI__FN void f() PUGIXML_NOEXCEPT {` → 置空 PUGIXML_NOEXCEPT。
// 未展开时 tree-sitter 会把尾随宏当作声明符的一部分，导致整个函数定义失配。
// 仅当宏后紧跟 `{` / `;` / 行尾时处理。
func (c *blankLineCtx) blankTrailingMacroAfterParen() {
	line := c.src[c.pos:c.eol]
	// 逐个 `)` 尝试：声明符后缀可能不在行尾（`void f() ATTR { g(); }` 的
	// 最后一个 `)` 属于函数体里的调用），也可能包含多个后缀宏/限定符
	// （`void f() const & ATTR1 ATTR2;`、`void f() noexcept(...) ATTR {`）。
	depth := 0
	for close := 0; close < len(line); close++ {
		switch line[close] {
		case '(':
			depth++
			continue
		case ')':
			depth--
		default:
			continue
		}
		// 只有关闭整行最外层括号的 `)` 才可能是声明符结束；嵌套调用
		// （`MACRO(a, b) & X)` 中 `MACRO(...)` 的 `)`）属于表达式。
		if depth != 0 {
			continue
		}
		// 顶层赋值号说明 `)` 属于表达式（cast/调用），不是声明符结束。
		if hasTopLevelAssign(line, 0, close) {
			continue
		}
		spans, ok := c.suffixMacroSpans(line, close+1)
		if !ok || len(spans) == 0 {
			continue
		}
		for _, sp := range spans {
			c.blank(c.pos+sp[0], c.pos+sp[1])
		}
		return
	}
}

// suffixKeyword 是声明符 `)` 之后允许出现的非宏说明符/限定符。
var suffixKeyword = map[string]bool{
	"const": true, "volatile": true, "noexcept": true, "throw": true,
	"override": true, "final": true, "mutable": true, "constexpr": true,
	"consteval": true, "constinit": true, "__restrict": true, "__restrict__": true,
}

// suffixMacroSpans 从 from 起扫描声明符后缀，返回需置空的对象/函数式属性宏区间。
// 只有整个后缀都由「说明符 + 属性宏」组成、并以 `{`/`;`/`=`/`,`/`:`/`)`/行尾
// 结束时才接受；夹杂其它 token（表达式、返回类型箭头等）时返回 false。
func (c *blankLineCtx) suffixMacroSpans(line []byte, from int) ([][2]int, bool) {
	var spans [][2]int
	j := from
	for {
		for j < len(line) && (line[j] == ' ' || line[j] == '\t' || line[j] == '\r') {
			j++
		}
		if j >= len(line) {
			return spans, true
		}
		switch ch := line[j]; ch {
		case '{', ';', '=', ',', ':', ')':
			return spans, true
		case '&', '*':
			j++
			continue
		case '[':
			if j+1 < len(line) && line[j+1] == '[' {
				if rel := bytes.Index(line[j+2:], []byte("]]")); rel >= 0 {
					j = j + 2 + rel + 2
					continue
				}
			}
			return spans, false
		}
		if !isIdentStartByte(line[j]) {
			return spans, false
		}
		s := j
		for j < len(line) && isIdentChar(line[j]) {
			j++
		}
		word := string(line[s:j])
		if suffixKeyword[word] {
			j = skipOptionalParens(line, j)
			continue
		}
		if word == "__attribute__" || word == "__declspec" || word == "_Pragma" {
			if k, ok := balancedCallEnd(line, j); ok {
				j = k
				continue
			}
			return spans, false
		}
		if !c.cat.isObject(word) {
			return spans, false
		}
		if _, known := c.cat.lookup(word); known && !c.cat.HasRole(word, RoleAttributeObject) && !isAllCapsName(word) {
			// 已定义且非属性的对象宏是真实类型/值，不能当后缀属性置空。
			return spans, false
		}
		end := j
		if k, ok := balancedCallEnd(line, j); ok {
			end = k
		}
		spans = append(spans, [2]int{s, end})
		j = end
	}
}

// skipOptionalParens 跳过紧随其后的括号组（`noexcept(...)`/`throw(...)`）。
func skipOptionalParens(line []byte, from int) int {
	j := from
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j < len(line) && line[j] == '(' {
		if end, ok := balancedCallEnd(line, j); ok {
			return end
		}
	}
	return from
}

// balancedCallEnd 从 '(' 起配平括号，返回右括号后一位。
func balancedCallEnd(line []byte, from int) (int, bool) {
	j := from
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j >= len(line) || line[j] != '(' {
		return from, false
	}
	depth := 0
	for k := j; k < len(line); k++ {
		switch line[k] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return k + 1, true
			}
		}
	}
	return from, false
}

// hasTopLevelAssign 判断 [from,to) 内括号深度 0 处是否有赋值号。
func hasTopLevelAssign(line []byte, from, to int) bool {
	depth := 0
	for i := from; i < to; i++ {
		switch line[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case '=':
			if depth != 0 {
				continue
			}
			if i+1 < len(line) && line[i+1] == '=' {
				continue
			}
			if i > from && strings.ContainsRune("=!<>+-*/%&|^", rune(line[i-1])) {
				continue
			}
			return true
		}
	}
	return false
}

// blankObjectMacroBeforeOperator 置空紧邻 operator 之前的对象式宏。
//
// 例：`bool PUGIXML_FUNCTION operator&&(...)` → `bool              operator&&(...)`。
// 未展开时 tree-sitter 会把 `PUGIXML_FUNCTIONoperator&&` 当作函数名。
func (c *blankLineCtx) blankObjectMacroBeforeOperator() {
	line := c.src[c.pos:c.eol]
	idx := bytes.Index(line, []byte("operator"))
	if idx < 0 {
		return
	}
	j := idx
	for j > 0 && (line[j-1] == ' ' || line[j-1] == '\t') {
		j--
	}
	end := j
	for j > 0 && isIdentChar(line[j-1]) {
		j--
	}
	if j == end {
		return
	}
	name := string(line[j:end])
	if !c.cat.isObject(name) {
		return
	}
	// 项目级宏并集里可能存在真实类型/值宏（如 sqlite3.c 的
	// `#define float sqlite_int64`），它们不是属性宏，不能置空——
	// 否则 `float operator()(...)` 的返回类型被抹掉。
	if _, known := c.cat.lookup(name); known && !c.cat.HasRole(name, RoleAttributeObject) {
		return
	}
	c.blank(c.pos+j, c.pos+end)
}

// blankQualifiedFunctionMacro 置空「限定符 + 函数式宏」的返回类型宏。
//
// 例：`static GTEST_ADD_REF_(GTEST_TUPLE_ELEMENT_(0, Tuple))`
//
//	→ `static`（宏及其实参置空），下一行的 `Field(...)` 恢复正常解析。
//
// leadingIdent 返回行首（跳过空白）标识符的起止位置；预处理指令行返回 false。
func (c *blankLineCtx) leadingIdent() (s, e int, ok bool) {
	i := c.pos
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	if i >= c.eol || c.src[i] == '#' {
		return 0, 0, false
	}
	s = i
	for i < c.eol && isIdentChar(c.src[i]) {
		i++
	}
	return s, i, true
}

// blankLeadingMacros 是行首宏的统一入口：一次读取首 token，按「限定符 +
// 返回类型宏 → 守卫宏 → 独立语句宏」的优先级分派。三者以首 token 互斥
// （前两条路径只作用于特定单词），合并后保持原有执行顺序并避免重复扫描。
func (c *blankLineCtx) blankLeadingMacros() {
	s, e, ok := c.leadingIdent()
	if !ok {
		return
	}
	word := string(c.src[s:e])
	if declQualifierWords[word] && c.qualifierFollowedByMacro(e) {
		c.blankQualifiedFunctionMacro(s, e)
		return
	}
	if c.cat.HasRole(word, RoleGuard) {
		c.rewriteGuardMacroToIf(s, e)
		if !c.IsClaimed(s) {
			return
		}
		// 前缀守卫的语句体由调用点提供，保留改写后的 `if (args)`。自带语句/块的
		// 守卫宏：跨行调用或后接 `;` 时保留实参表达式（`if (args)` / `if (args);`
		// 语法合法，可继续提取 USE/CALL）；单行且后面没有 `;` 时改写结果会形成
		// 悬空 if 吞掉后续语句/`}`，整段置空。
		if c.cat.isPrefixGuard(word) {
			return
		}
		if multiline, semi, comment, exprCont := c.guardCallShape(e); semi || exprCont || (multiline && !comment) {
			return
		}
		c.blankGuardMacroCall(s, e)
		return
	}
	c.blankStandaloneFunctionMacro(s, e)
}

// blankGuardMacroCall 整体置空自带语句/块的守卫宏调用（允许实参跨行）。
// 保留换行，保证字节偏移与行号不变。
func (c *blankLineCtx) blankGuardMacroCall(s, e int) {
	i := e
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	if i >= c.eol || c.src[i] != '(' {
		c.blank(s, e)
		return
	}
	if close := matchGuardParen(c.src, i); close >= 0 {
		c.blank(s, close+1)
		return
	}
	c.blank(s, e)
}

// matchGuardParen 是跳过字符串/字符字面量与注释的括号配平。
// 守卫宏实参常含 `Consume(")")` 这类字面量，裸计数会提前闭合。
func matchGuardParen(src []byte, open int) int {
	depth := 0
	for j := open; j < len(src); j++ {
		switch src[j] {
		case '"', '\'':
			q := src[j]
			for j++; j < len(src); j++ {
				if src[j] == '\\' {
					j++
				} else if src[j] == q {
					break
				}
			}
		case '/':
			if j+1 < len(src) && src[j+1] == '/' {
				for j < len(src) && src[j] != '\n' {
					j++
				}
			} else if j+1 < len(src) && src[j+1] == '*' {
				j += 2
				for j+1 < len(src) && !(src[j] == '*' && src[j+1] == '/') {
					j++
				}
				j++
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

// qualifierFollowedByMacro 判断限定符之后（跳过空白）是否为宏名形态的标识符。
func (c *blankLineCtx) qualifierFollowedByMacro(from int) bool {
	i := from
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	s := i
	for i < c.eol && isIdentChar(c.src[i]) {
		i++
	}
	return isMacroLikeName(string(c.src[s:i]))
}

func (c *blankLineCtx) blankQualifiedFunctionMacro(s0, e0 int) {
	// 首 token 已由 blankLeadingMacros 读取并确认是限定符。
	i := e0
	if !declQualifierWords[string(c.src[s0:e0])] {
		return
	}
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	s := i
	for i < c.eol && isIdentChar(c.src[i]) {
		i++
	}
	name := string(c.src[s:i])
	// 只接受形如返回类型宏的全大写名（GTEST_ADD_REF_ 等）。混合大小写的
	// 函数式宏可能是与构造函数同名的守卫宏（如 `#define MutexLockGuard(x)`，
	// 定义在类之后，但项目级宏并集会让它在构造函数处可见），把
	// `explicit MutexLockGuard(...)` 误当返回类型宏会抹掉构造函数声明符。
	if !isMacroLikeName(name) {
		return
	}
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	if i >= c.eol || c.src[i] != '(' {
		return
	}
	// 匹配实参右括号，允许跨行（返回类型宏的实参常折行）。
	depth := 0
	end := -1
	for k := i; k < len(c.src) && k-i <= 4096; k++ {
		switch c.src[k] {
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
		return
	}
	// 返回类型/类型宏：保留宏名作类型，仅置空实参，使后续声明符正常解析。
	// 未登记的全大写宏也按此处理（如 `static CK_LIST_HEAD(a,b)` 紧跟变量名），
	// 否则宏名连同实参被置空会使声明丢失类型、变量退化为 ERROR。
	_, knownMacro := c.cat.lookup(name)
	if c.cat.HasRole(name, RoleType) || (!knownMacro && isAllCapsName(name)) {
		k := end
		for k < len(c.src) && (c.src[k] == ' ' || c.src[k] == '\t' || c.src[k] == '\r' || c.src[k] == '\n') {
			k++
		}
		if k < len(c.src) && isIdentChar(c.src[k]) {
			// 跨行且实参含类型标签（`static CK_STACK_CONTAINER(struct T, ...)`）：
			// 展开后是独立声明，保留宏名会与后续返回类型粘连，整段置空。
			if end > c.eol && macroArgsContainTypeTag(c.src, i+1, end-1) {
				c.blank(s, end)
				return
			}
			c.blank(i, end)
			return
		}
	}
	if end > c.eol {
		return
	}
	c.blank(s, end)
}

// blankStandaloneFunctionMacro 置空「整行只有一个函数式宏调用」的宏名与实参。
//
// 例（类体内）：
//
//	GTEST_DISABLE_MSC_WARNINGS_PUSH_(4180)
//
// 未展开时 tree-sitter 会把该调用当错误声明，导致类体大括号失配、后续成员
// 被吞进类内。置空后仅剩空行，语法恢复。分号与行尾注释保留。
func (c *blankLineCtx) blankStandaloneFunctionMacro(s, e int) {
	i := e
	name := string(c.src[s:e])
	if c.IsClaimed(s) {
		// 守卫宏已在 blankLeadingMacros 中按展开体形态处理，不能再置空整行。
		return
	}
	if !c.cat.isFunction(name) && !isMacroLikeName(name) {
		return
	}
	// 宏名与左括号之间允许空白（`JUCE_DECLARE_NON_COPYABLE_WITH_LEAK_DETECTOR (X)`）。
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	if i >= c.eol || c.src[i] != '(' {
		return
	}
	// 匹配实参右括号，允许跨行（宏实参常折行）。限制扫描长度避免病态输入。
	depth := 0
	end := -1
	for k := i; k < len(c.src) && k-i <= 4096; k++ {
		switch c.src[k] {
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
		return
	}
	multiline := end > c.eol
	// 首个实参是控制流语句（`EXPECT_THROW(for (...) {...}, E)`）：未展开时
	// tree-sitter 会把 for 误当声明并吞掉后续 `}`，使外层函数体一直延到文件尾。
	// 置空宏名/左括号与首实参之后的剩余实参，保留控制流语句本身。
	if blankControlFlowMacroFirstArg(c.out, s, i, end) {
		return
	}
	// 返回类型宏（如 BOOST_ASIO_INITFN_AUTO_RESULT_TYPE(...) 后跟函数名）：
	// 保留宏名作返回类型，仅置空实参，使下一行的函数名正常解析（GAP-5）。
	if c.cat.HasRole(name, RoleType) {
		k := end
		for k < len(c.src) && (c.src[k] == ' ' || c.src[k] == '\t' || c.src[k] == '\r' || c.src[k] == '\n') {
			k++
		}
		if k < len(c.src) && isIdentChar(c.src[k]) {
			c.blank(i, end)
			return
		}
	}
	// 实参之后（以右括号所在行为界）：
	//   - 行尾/注释：属性/告警注解宏，置空；
	//   - 分号：声明式宏（展开为 struct/typedef/静态常量等）置空并保留分号；
	//     语句式宏（如 TEST_ASSERT_*(...)）保留，以维持调用关系。
	restEOL := bytes.IndexByte(c.src[end:], '\n')
	if restEOL < 0 {
		restEOL = len(c.src)
	} else {
		restEOL += end
	}
	j := end
	for j < restEOL && (c.src[j] == ' ' || c.src[j] == '\t' || c.src[j] == '\r') {
		j++
	}
	if j < restEOL {
		isComment := c.src[j] == '/' && j+1 < restEOL && (c.src[j+1] == '/' || c.src[j+1] == '*')
		if !isComment && !(c.src[j] == ';' && c.cat.HasRole(name, RoleDeclLike)) {
			return
		}
	} else if multiline && !c.cat.HasRole(name, RoleDeclLike) {
		// 跨行且非声明式：多为返回类型宏（如 BOOST_ASIO_INITFN_AUTO_RESULT_TYPE），
		// 置空会丢失返回类型，保留。但实参里出现 struct/class/union/enum 类型标签
		// 时（`CK_STACK_CONTAINER(struct X, st, cb)`），tree-sitter 会把类型标签
		// 当作声明并吞掉后续返回类型，使下一个函数名退化为 `void`；这类宏展开后
		// 是独立声明，整段置空。
		if !macroArgsContainTypeTag(c.src, i+1, end-1) {
			return
		}
	}
	// 形如 `NAME(...)` 且行尾结束，但下一非空白字符是 `:`（构造器成员初始化
	// 列表）时，它是声明符而非独立宏调用——名称恰好全大写含下划线
	// （如 EXTENDED_OVERLAPPED）也不能置空，否则声明符被抹掉，后续 `:` 成为
	// 悬空 ERROR。只认 `:`：紧跟 `{` 的独立宏调用（如 TEST(...) 后接块）仍需
	// 置空以保留块结构。
	if j >= restEOL {
		k := end
		for k < len(c.src) && (c.src[k] == ' ' || c.src[k] == '\t' || c.src[k] == '\r' || c.src[k] == '\n') {
			k++
		}
		if k < len(c.src) && c.src[k] == ':' {
			return
		}
	}
	// 宏调用后接成员访问（`ABSL_FLAG(...)\n    .OnUpdate(...)`）：它是表达式
	// 链的一部分，不是独立声明式宏语句，置空会让 `.OnUpdate` 成为悬空 ERROR。
	k := end
	for k < len(c.src) && (c.src[k] == ' ' || c.src[k] == '\t' || c.src[k] == '\r' || c.src[k] == '\n') {
		k++
	}
	if k < len(c.src) && (c.src[k] == '.' || (c.src[k] == '-' && k+1 < len(c.src) && c.src[k+1] == '>')) {
		return
	}
	c.blank(s, end)
}

// guardCallShape 返回守卫宏调用的形态：实参是否跨行、右括号后（同行）是否紧跟
// `;`、是否只跟行注释、是否继续表达式链。跨行、带 `;` 或后接表达式运算符的调用
// 改写为 `if (args)` / `if (args);` 不构成悬空语句体，可保留实参（继续提取
// USE/CALL）；同行只剩注释时若保留会被下一行声明当作 if 体。
func (c *blankLineCtx) guardCallShape(e int) (multiline, semi, comment, exprCont bool) {
	i := e
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	if i >= c.eol || c.src[i] != '(' {
		return false, false, false, false
	}
	close := matchGuardParen(c.src, i)
	if close < 0 {
		return false, false, false, false
	}
	multiline = close > c.eol
	lineEnd := close + 1
	if n := bytes.IndexByte(c.src[close+1:], '\n'); n >= 0 {
		lineEnd = close + 1 + n
	} else {
		lineEnd = len(c.src)
	}
	j := close + 1
	for j < lineEnd && (c.src[j] == ' ' || c.src[j] == '\t' || c.src[j] == '\r') {
		j++
	}
	if j >= lineEnd {
		return multiline, false, false, false
	}
	if c.src[j] == ';' {
		return multiline, true, false, false
	}
	if c.src[j] == '/' && j+1 < lineEnd && (c.src[j+1] == '/' || c.src[j+1] == '*') {
		return multiline, false, true, false
	}
	// 表达式链延续（如 `ALOG_TRACE(tag) << x;`）：改写后的 `if (args)` 后不是
	// 独立语句/块，不会把后续声明当作 if 体，保留实参以提取 USE/CALL。
	switch c.src[j] {
	case '<', '>', '.', ',', '?', ':', '+', '-', '*', '/', '%', '&', '|', '^', '[', '(':
		return multiline, false, false, true
	}
	return multiline, false, false, false
}

// macroArgsContainTypeTag 判断宏实参区间内是否出现 struct/class/union/enum 类型标签。
func macroArgsContainTypeTag(src []byte, start, end int) bool {
	if start < 0 {
		start = 0
	}
	if end > len(src) {
		end = len(src)
	}
	for i := start; i < end; {
		if !isIdentStartByte(src[i]) {
			i++
			continue
		}
		s := i
		for i < end && isIdentChar(src[i]) {
			i++
		}
		switch string(src[s:i]) {
		case "struct", "class", "union", "enum":
			return true
		}
	}
	return false
}

// blankDeclarationTypeMacroArgs 置空「声明位置的类型宏」实参，保留宏名作类型。
//
// 例：
//
//	CK_LIST_ENTRY(ph_thread) pool_ent;            → CK_LIST_ENTRY            pool_ent;
//	typedef PH_STAILQ_HEAD(a, b)                  → typedef PH_STAILQ_HEAD
//	  affine_list_t;                                   affine_list_t;
//
// 未展开时 tree-sitter 会把宏实参里的首个标识符当成声明符名（字段名错成
// `ph_thread`），或把整个 typedef 退化为 ERROR 导致别名元素丢失。
// 仅当宏调用后（可跨行）紧跟「标识符 + `; , [ ) =`」时处理，避免误伤
// 表达式中的普通函数调用。
// rewriteGuardMacroToIf 把行首、展开体以 `if` 开头的已知函数式宏等长改写为 `if`。
//
// 例：`dbg_ifb (cond) return;` → `if      (cond) return;`
// 这类守卫宏被当作语句前缀使用；保留条件表达式与后续语句，避免调用语法错误。
func (c *blankLineCtx) rewriteGuardMacroToIf(s, e int) {
	if !c.cat.HasRole(string(c.src[s:e]), RoleGuard) {
		return
	}
	i := e
	j := i
	for j < c.eol && (c.src[j] == ' ' || c.src[j] == '\t') {
		j++
	}
	if j >= c.eol || c.src[j] != '(' {
		return
	}
	if !c.Claim(s) {
		return
	}
	c.blank(s, i)
	copy(c.out[s:], []byte("if"))
}

// functionDeclaratorSuffix 判断 k 处（已跳过空白）是否是函数声明符后缀，
// 用于区分「全大写函数名 NAME(...)」与「类型产出宏 NAME(...) 声明符」。
// 仅看 `)` 之后的 token，不依赖宏是否在 Catalog 中可见。
func functionDeclaratorSuffix(src []byte, k int, cat *Catalog) bool {
	skipWS := func(p int) int {
		for p < len(src) && (src[p] == ' ' || src[p] == '\t' || src[p] == '\r' || src[p] == '\n') {
			p++
		}
		return p
	}
	for {
		k = skipWS(k)
		if k >= len(src) {
			return true
		}
		// cv/mutable 限定可能与类型宏后的声明符同名（`LIST_HEAD(a,b) const *p;`），
		// 只有其后仍是函数后缀时才按函数处理；否则继续按类型宏路径判定。
		matched := false
		for _, w := range []string{"const", "volatile", "mutable"} {
			if hasWordAt(src, k, w) {
				k = skipWS(k + len(w))
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		break
	}
	if k >= len(src) {
		return true
	}
	switch src[k] {
	case ';', '{', '=':
		return true
	case '-':
		return k+1 < len(src) && src[k+1] == '>'
	case '&':
		j := skipWS(k + 1)
		if j < len(src) && src[j] == '&' {
			j = skipWS(j + 1)
		}
		if j >= len(src) {
			return true
		}
		switch src[j] {
		case ';', '{', '=':
			return true
		}
		for _, w := range []string{"noexcept", "const", "volatile", "override", "final", "requires"} {
			if hasWordAt(src, j, w) {
				return true
			}
		}
		return false
	}
	for _, w := range []string{"noexcept", "override", "final", "requires", "throw"} {
		if hasWordAt(src, k, w) {
			return true
		}
	}
	// GCC/MSVC 属性说明符与「展开为函数后缀」的对象宏：
	// `int C() __attribute__((noreturn));`、`int D() API_NOEXCEPT;`。
	if hasWordAt(src, k, "__attribute__") || hasWordAt(src, k, "__declspec") ||
		hasWordAt(src, k, "alignas") || hasWordAt(src, k, "asm") {
		return true
	}
	if cat != nil && isIdentStartByte(src[k]) {
		s := k
		for k < len(src) && isIdentChar(src[k]) {
			k++
		}
		if cat.isFunctionSuffixMacro(string(src[s:k])) {
			return true
		}
	}
	return false
}

func (c *blankLineCtx) blankDeclarationTypeMacroArgs() {
	for i := c.pos; i < c.eol; {
		if !isIdentStartByte(c.src[i]) {
			i++
			continue
		}
		s := i
		for i < c.eol && isIdentChar(c.src[i]) {
			i++
		}
		name := string(c.src[s:i])
		// 已被守卫宏规则改写为 `if` 的 token 不再是声明类型宏，跳过，
		// 否则其条件实参会被当作类型宏实参置空（`if (cond) stmt` → `if       stmt`）。
		if c.IsClaimed(s) {
			continue
		}
		// 类型产出宏（`#define vec_of(T) std::vector<T>`、`map_type(m,t)`）：
		// 全大写名，或 Catalog 判定的类型宏角色（typename/decltype/限定名/模板名）。
		if !isAllCapsName(name) && !c.cat.HasRole(name, RoleType) {
			continue
		}
		// 前一个非空白字符为 `=`/`.`/`->` 时是初始化器或成员调用，不是声明类型。
		p := s - 1
		for p >= c.pos && (c.src[p] == ' ' || c.src[p] == '\t') {
			p--
		}
		aliasType := p >= c.pos && c.src[p] == '=' && bytes.Contains(c.src[c.pos:s], []byte("using"))
		if !aliasType && p >= c.pos && (c.src[p] == '=' || c.src[p] == '.' || c.src[p] == '>') {
			continue
		}
		j := i
		for j < c.eol && (c.src[j] == ' ' || c.src[j] == '\t') {
			j++
		}
		if j >= c.eol || c.src[j] != '(' {
			continue
		}
		close := macroMatchParen(c.src, j)
		if close < 0 {
			continue
		}
		k := close + 1
		skipWS := func() {
			for k < len(c.src) && (c.src[k] == ' ' || c.src[k] == '\t' || c.src[k] == '\r' || c.src[k] == '\n') {
				k++
			}
		}
		skipWS()
		// 全大写函数名与类型产出宏的区分：`NAME(...)` 后直接进入函数声明符
		// 后缀（`;`/`{`/`noexcept`/`const`/`override`/`->`/`=`/引用限定）时，
		// NAME 是函数名而非类型宏。否则 `int32 FPS() noexcept;` 的 `()` 会被
		// 当作类型宏实参置空，函数退化为缺失元素。
		if !c.cat.HasRole(name, RoleType) && functionDeclaratorSuffix(c.src, k, c.cat) {
			continue
		}
		// 嵌套限定名（`TYPE_OF(Foo)::bar v;`）与模板续接（`vec_of(T)<U>`）。
		for k+1 < len(c.src) && c.src[k] == ':' && c.src[k+1] == ':' {
			k += 2
			skipWS()
			if k >= len(c.src) || !isIdentStartByte(c.src[k]) {
				break
			}
			for k < len(c.src) && isIdentChar(c.src[k]) {
				k++
			}
			skipWS()
			if k < len(c.src) && c.src[k] == '<' {
				if end, ok := angleListEnd(c.src, k); ok {
					k = end
					skipWS()
				}
			}
		}
		skipCV := func() {
			for {
				switch {
				case hasWordAt(c.src, k, "const"):
					k += len("const")
				case hasWordAt(c.src, k, "volatile"):
					k += len("volatile")
				default:
					return
				}
				skipWS()
			}
		}
		skipCV()
		// 指针/引用声明符：`LIST_HEAD(a, b) *hmap;`、`TYPE_OF(x) &ref;`。
		for k < len(c.src) && (c.src[k] == '*' || (c.src[k] == '&' && !(k+1 < len(c.src) && c.src[k+1] == '&'))) {
			k++
			skipWS()
			skipCV()
		}
		// 类型用作模板实参 / using 别名 / 无声明符位置（`std::vector<vec_of(int)>`、
		// `using A = vec_of(int);`）：置空实参即可。
		typeRole := c.cat.HasRole(name, RoleType)
		if k < len(c.src) && (c.src[k] == '>' || (c.src[k] == ';' && typeRole) ||
			(c.src[k] == '&' && k+1 < len(c.src) && c.src[k+1] == '&')) {
			c.blank(j, close+1)
			continue
		}
		// 括号声明符（函数指针/成员指针变量）：`TYPE_OF(X) (*fp)(int);`。
		if k < len(c.src) && c.src[k] == '(' {
			q := k + 1
			for q < len(c.src) && (c.src[q] == ' ' || c.src[q] == '\t') {
				q++
			}
			if q < len(c.src) && (c.src[q] == '*' || c.src[q] == '&') {
				c.blank(j, close+1)
				continue
			}
		}
		if k >= len(c.src) || !isIdentStartByte(c.src[k]) {
			continue
		}
		for k < len(c.src) && isIdentChar(c.src[k]) {
			k++
		}
		for k < len(c.src) && (c.src[k] == ' ' || c.src[k] == '\t') {
			k++
		}
		if k >= len(c.src) {
			continue
		}
		switch c.src[k] {
		case ';', ',', '[', ')', '=', '(':
			c.blank(j, close+1)
		}
	}
}

// blankTrailingAttributeMacro 置空声明符末尾的对象式属性宏。
//
// 例：`uint32_t seqno CK_CC_CACHELINE;` → `uint32_t seqno               ;`
// 未展开时 tree-sitter 会把尾随宏解析成声明的一部分并使整个成员退化为 ERROR，
// Collector 因而丢失该字段/变量。
func (c *blankLineCtx) blankTrailingAttributeMacro() {
	// typedef 行尾的标识符是别名（`typedef LIST_HEAD(...) TD;` 的 TD），
	// 不是属性宏；跳过以免别名被抹掉、typedef 退化为 MISSING type_identifier。
	i := c.pos
	for i < c.eol && (c.src[i] == ' ' || c.src[i] == '\t') {
		i++
	}
	if i+7 <= c.eol && string(c.src[i:i+7]) == "typedef" {
		return
	}
	end := c.eol
	for end > c.pos && (c.src[end-1] == ' ' || c.src[end-1] == '\t' || c.src[end-1] == '\r') {
		end--
	}
	for end > c.pos && (c.src[end-1] == ';' || c.src[end-1] == ',') {
		e := end - 2
		for e > c.pos && (c.src[e] == ' ' || c.src[e] == '\t') {
			e--
		}
		idEnd := e + 1
		for e >= c.pos && isIdentChar(c.src[e]) {
			e--
		}
		idStart := e + 1
		if idStart >= idEnd {
			return
		}
		name := string(c.src[idStart:idEnd])
		if !isAllCapsName(name) {
			return
		}
		if _, known := c.cat.lookup(name); known && !c.cat.HasRole(name, RoleAttributeObject) {
			return
		}
		p := idStart - 1
		for p >= c.pos && (c.src[p] == ' ' || c.src[p] == '\t') {
			p--
		}
		// 前一个 token 必须是已完成的声明符（标识符 / 数组 `]` / 函数 `)`）。
		// 不能接受 `*`：`typedef int *PTI3;` 里的全大写别名不是属性宏。
		if p < c.pos || !(isIdentChar(c.src[p]) || c.src[p] == ']' || c.src[p] == ')') {
			return
		}
		// `return __FUNCTION__;` 这类语句尾不是声明，前一个词是语句关键字。
		q := p
		for q >= c.pos && isIdentChar(c.src[q]) {
			q--
		}
		if statementKeyword[string(c.src[q+1:p+1])] {
			return
		}
		// 前一个 token 是 `)` 时，若它闭合的是全大写宏调用，紧随其后的标识符
		// 是声明名/别名（`typedef LIST_HEAD(, T) TD;` 的 TD），不是属性宏。
		if c.src[p] == ')' {
			depth := 0
			r := p
			for ; r >= c.pos; r-- {
				if c.src[r] == ')' {
					depth++
				} else if c.src[r] == '(' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			if r > c.pos {
				e := r - 1
				for e >= c.pos && (c.src[e] == ' ' || c.src[e] == '\t') {
					e--
				}
				w := e + 1
				for e >= c.pos && isIdentChar(c.src[e]) {
					e--
				}
				if w > e+1 && isAllCapsName(string(c.src[e+1:w])) {
					return
				}
			}
		}
		c.blank(idStart, idEnd)
		end = idStart
	}
}

// statementKeyword 是语句前导关键字：其后的全大写标识符是表达式（如
// `return __FUNCTION__`），不是声明符尾部的属性宏。
var statementKeyword = map[string]bool{
	"return": true, "case": true, "sizeof": true, "goto": true,
	"throw": true, "co_return": true, "co_yield": true, "co_await": true,
	"delete": true, "new": true, "else": true, "do": true,
	"if": true, "while": true, "switch": true, "for": true,
}

// blankInitializerMacroCall 把初始化器中的全大写对象构造宏替换为 `0`。
//
// 例：`static HEAD(...) v = CK_LIST_HEAD_INITIALIZER(v);`
// tree-sitter 把宏调用当成声明符，导致真实变量丢失、宏名被误注册为函数。
// 置为 `= 0` 只影响解析，宏展开语义本就不建模。
func (c *blankLineCtx) blankInitializerMacroCall() {
	for i := c.pos; i < c.eol; i++ {
		if c.src[i] != '=' {
			continue
		}
		j := i + 1
		for j < c.eol && (c.src[j] == ' ' || c.src[j] == '\t') {
			j++
		}
		s := j
		for j < c.eol && isIdentChar(c.src[j]) {
			j++
		}
		name := string(c.src[s:j])
		if !isAllCapsName(name) {
			continue
		}
		if _, known := c.cat.lookup(name); known && !c.cat.HasRole(name, RoleAttributeObject) {
			continue
		}
		k := j
		for k < c.eol && (c.src[k] == ' ' || c.src[k] == '\t') {
			k++
		}
		if k >= c.eol || c.src[k] != '(' {
			continue
		}
		close := macroMatchParen(c.src, k)
		if close < 0 {
			continue
		}
		t := close + 1
		for t < len(c.src) && (c.src[t] == ' ' || c.src[t] == '\t' || c.src[t] == '\r') {
			t++
		}
		if t < len(c.src) && c.src[t] != '\n' && c.src[t] != ';' && c.src[t] != ',' {
			continue
		}
		c.blank(s, close+1)
		c.out[s] = '0'
		i = close
	}
}

// blankControlFlowMacroFirstArg 处理「首个实参是控制流语句」的独立宏调用。
//
// 典型来源是 gtest 的 `EXPECT_THROW(for (...) { ... }, std::length_error);`：
// 宏不展开时 tree-sitter 会把 `for` 当声明符解析，错误恢复会让外层函数体
// 越过本应闭合的 `}` 一直吞到文件尾，后续 TEST/namespace 全部错挂其下。
// 该形态无法在未展开的前提下按原样解析，这里退化为保留控制流语句本身：
// 置空宏名及左括号（`MACRO(`）与首实参之后的剩余实参，得到合法的
// `for (...) { ... };`。仅处理首实参确为带块控制流语句的形态，其余不动。
func blankControlFlowMacroFirstArg(out []byte, nameStart, open, end int) bool {
	a := macroSkipSpace(out, open+1)
	kw := ""
	for _, w := range []string{"for", "while", "switch", "if", "try", "do"} {
		if macroWordAt(out, a, w) != 0 {
			kw = w
			break
		}
	}
	if kw == "" {
		return false
	}
	p := macroSkipSpace(out, a+len(kw))
	if kw == "do" || kw == "try" {
		if p >= len(out) || out[p] != '{' {
			return false
		}
	} else {
		if p >= len(out) || out[p] != '(' {
			return false
		}
		closeParen := macroMatchParen(out, p)
		if closeParen < 0 {
			return false
		}
		p = macroSkipSpace(out, closeParen+1)
		if p >= len(out) || out[p] != '{' {
			return false
		}
	}
	closeBrace := matchBraceForward(out, p)
	if closeBrace < 0 || closeBrace >= end {
		return false
	}
	// if 的 else 块仍属首实参，一并保留。
	if kw == "if" {
		if t := macroSkipSpace(out, closeBrace+1); macroWordAt(out, t, "else") != 0 {
			t = macroSkipSpace(out, t+len("else"))
			if t < len(out) && out[t] == '{' {
				if c := matchBraceForward(out, t); c >= 0 {
					closeBrace = c
				}
			}
		}
	}
	t := macroSkipSpace(out, closeBrace+1)
	if t >= end || (out[t] != ',' && out[t] != ')') {
		return false
	}
	blankRange(out, nameStart, a)
	blankRange(out, closeBrace+1, end)
	return true
}

// matchBraceForward 返回与 open 处 '{' 配对的 '}' 下标（-1 表示无）。
