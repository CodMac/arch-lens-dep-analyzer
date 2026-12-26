package preproc

import (
	"bytes"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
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

func blankAttributeObjectMacros(d *Document, cat *Catalog) {
	pos := 0
	inDirective := false
	for pos < len(d.src) {
		eol := bytes.IndexByte(d.src[pos:], '\n')
		if eol < 0 {
			eol = len(d.src)
		} else {
			eol += pos
		}
		line := d.src[pos:eol]
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			// 预处理指令行及其续行（`\` 结尾）整体跳过，避免破坏宏体。
			inDirective = endsWithBackslash(line)
			pos = eol + 1
			continue
		}
		i := 0
		for i < len(line) {
			c := line[i]
			if c == '/' && i+1 < len(line) && line[i+1] == '/' {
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
			if isIdentChar(c) {
				s := i
				for i < len(line) && isIdentChar(line[i]) {
					i++
				}
				name := string(line[s:i])
				// 透传宏（展开体恰为 `__VA_ARGS__`，如
				// `#define OF_DEPRECATED_MSG(message, ...) __VA_ARGS__`）：
				// 宏本身不产生语法，只有可变实参（声明/表达式）进入代码。
				// 等长改写为「保留可变实参、置空宏名/括号/具名实参」；否则
				// 未展开的宏调用会让 tree-sitter 把整个类或函数体判为 ERROR，
				// 丢掉类元素与成员归属。
				if skip, semi, ok := cat.vaArgsPassthrough(name); ok {
					if open, end, ok := callSpanAcross(d.src, pos+i); ok {
						// 认领宏名 token，阻止行级规则（standalone/声明类型宏）
						// 再次把整段调用置空，吞掉已保留的可变实参。
						d.Claim(pos + s)
						keep := argStartAt(d.src, open, end, skip)
						d.Blank(pos+s, keep)
						d.Blank(end-1, end)
						// 展开体自带分号（`#define DECL(...) __VA_ARGS__;`）：
						// 调用点未写分号时把右括号位等长补成 `;`。
						if semi {
							d.Rewrite(end-1, end, ";")
						}
						i = end - pos
						continue
					}
				}
				// 行首守卫宏（展开体为 if）由行级规则等长改写为 `if (cond)`，
				// 不能在此按控制流调用整段置空，否则条件表达式丢失。
				// 非行首交给下方控制流调用分支改写，保持 `else` 配对。
				if cat.HasRole(name, RoleGuard) && indentOnlyBefore(d.src, pos+s) {
					continue
				}
				// 可见性/导出宏（API_AUI_CORE、AUI_EXPORT、ZEXPORT 等）不参与
				// 类型模型，任意位置置空均安全（`extern API_X Type v;`）。
				if isVisibilityMacro(name) {
					d.Blank(pos+s, pos+i)
					continue
				}
				// 展开体只由字符串字面量组成的对象式宏（`#define OS_STRING "Linux"`、
				// `#define MSG "a" "b"`、`#define WS L"x"`、原始字符串）：在拼接位置
				// 未展开时标识符夹在字符串之间会让 tree-sitter 判 ERROR。等长改写为
				// 同宽字符串字面量；宽度不足以容纳引号时，若相邻是字符串字面量就整体
				// 置空（相邻字符串仍拼接），右侧相邻字符串宏则合并为一段。
				if info, ok := cat.lookup(name); ok && info.Kind == MacroObject {
					body := strings.TrimSpace(info.Body)
					if prefix, raw, strOK := stringLiteralKind(body); strOK {
						width := i - s
						p := prefix
						if raw || len(p)+2 > width {
							p = ""
						}
						if width >= len(p)+2 {
							d.Blank(pos+s, pos+i)
							copy(d.out[pos+s:], p)
							d.out[pos+s+len(p)] = '"'
							d.out[pos+i-1] = '"'
							continue
						}
						if isStringEndBefore(d.src, pos+s) || isStringStartAt(d.src, pos+i) {
							d.Blank(pos+s, pos+i)
							continue
						}
						if _, end, ok2 := nextPureStringMacro(line, i, cat); ok2 {
							w := end - s
							p2 := p
							if len(p2)+2 > w {
								p2 = ""
							}
							if w >= len(p2)+2 {
								d.Blank(pos+s, pos+end)
								copy(d.out[pos+s:], p2)
								d.out[pos+s+len(p2)] = '"'
								d.out[pos+end-1] = '"'
								i = end
								continue
							}
						}
					}
					// 展开体恰为类型关键字（`#define PROPERTIES union`）：等长写回
					// 关键字。宏名宽度不足时保持原样（等长约束下的限制）。
					if body == "union" || body == "struct" || body == "class" || body == "enum" {
						if len(body) <= i-s {
							d.Blank(pos+s, pos+i)
							copy(d.out[pos+s:], body)
						}
						continue
					}
				}
				// Qt 兼容的 emit 标记（AUI 定义为 `(*this) ^`）：去掉后
				// `emit this->changed()` 恢复为普通调用表达式。
				if name == "emit" || name == "Q_EMIT" {
					// 仅作为调用前缀（`emit sig(...)`，后跟信号名）时置空；
					// 成员名（`obj.emit()`/`Cls::emit()`）、变量名
					// （`const auto emit = ...`）与同名函数（`void emit(...)`，
					// 后跟 `(`）必须保留。
					p := s - 1
					for p >= 0 && (line[p] == ' ' || line[p] == '\t') {
						p--
					}
					member := p >= 0 && (line[p] == '.' ||
						(line[p] == '>' && p-1 >= 0 && line[p-1] == '-') ||
						(line[p] == ':' && p-1 >= 0 && line[p-1] == ':'))
					j := i
					for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
						j++
					}
					if !member && j < len(line) && isIdentStartByte(line[j]) {
						d.Blank(pos+s, pos+i)
						continue
					}
				}
				// 访问说明符宏（`#define signals public`，`signals:`）：等长改写为
				// 其展开体，保持 `public:` 语法（纯置空会留下悬空 `:`）。
				if info, ok := cat.lookup(name); ok && info.Kind == MacroObject {
					switch body := strings.TrimSpace(info.Body); body {
					case "public", "private", "protected":
						j := i
						for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
							j++
						}
						if j < len(line) && line[j] == ':' {
							for off := 0; off < len(name); off++ {
								d.out[pos+s+off] = ' '
							}
							copy(d.out[pos+s:pos+i], body)
							i = j
							continue
						}
					}
				}
				if cat.HasRole(name, RoleAttributeObject) {
					// 属性对象宏被当作函数式宏使用（EABase 的 `EA_NOEXCEPT(expr)`，
					// config.h 中却是对象式空宏）：连同实参一并置空，否则残留的
					// `(expr)` 会被解析成参数列表，给函数 QN 追加伪形参。
					j := i
					for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
						j++
					}
					if open, end, ok := callSpan(line, i); ok && open == j {
						// 宏名若已被语言修正 normalizeControlKeywordMacros 置空，
						// 说明它是 if/while/switch/for/static_assert/catch/alignas 的
						// 操作数（实参是关键字的条件/表达式）。此时只能保留实参，
						// 整体置空会留下无条件的裸关键字，触发整段语法塌陷。
						// 该检查同时覆盖关键字与宏之间隔行注释/跨行块注释的情形。
						if isBlankBytes(d.out[pos+s : pos+i]) {
							i = end
							continue
						}
						d.Blank(pos+s, pos+end)
						i = end
						continue
					}
					d.Blank(pos+s, pos+i)
					continue
				}
				// 对象宏展开体恰为 lambda 捕获头（`#define delegate_ [&]`）：
				// 使用点 `delegate_{...}` / `delegate_(args){...}` 应改写为等价
				// `[&]{...}`。若仅置空宏名，`lhs += { ... }` 会被解析成复合字面量
				// 并让块内 `;` 判为 ERROR。等长把宏名改写为捕获头（补空格），
				// 其后的块/形参列表自然成为 lambda 体/形参。
				if info, ok := cat.lookup(name); ok && info.Kind == MacroObject {
					if lb := lambdaIntroducerBody(info.Body); lb != "" && len(lb) <= i-s &&
						(nextNonSpaceIs(d.src, pos+i, '{') || nextNonSpaceIs(d.src, pos+i, '(')) {
						d.Blank(pos+s, pos+i)
						copy(d.out[pos+s:], lb)
						continue
					}
				}
				// 基类子句宏（`#define static_ : xtd::static_object`）：出现在类头
				// 尾部（`class console final static_ {`）。未展开时 tree-sitter 把宏名
				// 当成声明符而报 ERROR。等长无法写出完整基类名，置空宏名恢复
				// `class console final {`（类元素保留；基类关系因宏不展开不建模）。
				if info, ok := cat.lookup(name); ok && info.Kind == MacroObject {
					if strings.HasPrefix(strings.TrimSpace(info.Body), ":") {
						// 后面还有 `, public Base2` 时不能只置空宏名（会留下前导逗号）。
						// 把宏名改写为 `:` 并置空紧随的逗号，使基类子句恢复为
						// `class X : public Base2`（首个基类因宏不展开不建模）。
						j := i
						for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
							j++
						}
						if j < len(line) && line[j] == ',' {
							d.Rewrite(pos+s, pos+s+1, ":")
							d.Blank(pos+s+1, pos+i)
							d.Blank(pos+j, pos+j+1)
							i = j + 1
						} else {
							d.Blank(pos+s, pos+i)
						}
						continue
					}
				}
				// 尾置返回宏（`#define async_ -> xtd::threading::tasks::task<>`）：
				// 出现在 `auto f(...) async_ {` 的声明后缀。仅在前一非空白是 `)`
				// 时置空宏名，避免误伤以 `->` 开头的表达式宏。
				if info, ok := cat.lookup(name); ok && info.Kind == MacroObject {
					if strings.HasPrefix(strings.TrimSpace(info.Body), "->") {
						p := s - 1
						for p >= 0 && (line[p] == ' ' || line[p] == '\t') {
							p--
						}
						if p >= 0 && line[p] == ')' {
							d.Blank(pos+s, pos+i)
							continue
						}
					}
				}
				// defer 宏（`#define AUI_DEFER ARaiiHelper name = [&]`）后接块：
				// 置空宏名后块成为普通复合语句，语法保持完整。
				if info, ok := cat.lookup(name); ok && info.Kind == MacroObject {
					b := strings.TrimSpace(info.Body)
					if (strings.HasSuffix(b, "[&]") || strings.HasSuffix(b, "[=]")) && nextNonSpaceIs(d.src, pos+i, '{') {
						d.Blank(pos+s, pos+i)
						continue
					}
				}
				// 表达式前缀宏（`#define AUI_THREADPOOL_X AThreadPool::global()*`、
				// `#define ASSERT_OK AssertOkHelper{} +`）：展开体以二元运算符
				// 结尾、且运算符前是调用/花括号，置空宏名后剩余部分仍是完整表达式。
				// 限定运算符前为 `)`/`}`，避免误伤 `#define PTR T*` 这类类型宏。
				if info, ok := cat.lookup(name); ok && info.Kind == MacroObject {
					b := strings.TrimSpace(info.Body)
					if n := len(b); n >= 2 && strings.ContainsRune("+-*/%&|^", rune(b[n-1])) {
						p := n - 2
						for p >= 0 && (b[p] == ' ' || b[p] == '\t') {
							p--
						}
						if p >= 0 && (b[p] == ')' || b[p] == '}') {
							d.Blank(pos+s, pos+i)
							continue
						}
					}
				}
				// 未被索引的注解宏位于语句起始处、其后是声明时（如类体内的
				// `MY_ATTR ~S();`、`MY_ATTR int x;`），按属性宏置空。
				if _, known := cat.lookup(name); !known && isMacroLikeName(name) &&
					atStatementStart(d.src, pos+s) {
					j := i
					for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
						j++
					}
					if (j >= len(line) || line[j] != '(') && !qualifiedDeclaratorAfter(line, i) &&
						looksLikeDeclarationAfter(line, i) {
						d.Blank(pos+s, pos+i)
						continue
					}
				}
				// 未知语句宏前缀（如 `ASSERT_OK obj->method()`）：本文件看不到
				// 定义时，全大写宏名后跟「标识符 + . / ->」视为语句标记，置空后
				// 成员链仍为合法表达式语句。
				if _, known := cat.lookup(name); !known && isMacroLikeName(name) {
					j := i
					for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
						j++
					}
					s2 := j
					for j < len(line) && isIdentChar(line[j]) {
						j++
					}
					if j > s2 {
						k := j
						for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
							k++
						}
						if k < len(line) && (line[k] == '.' || (line[k] == '-' && k+1 < len(line) && line[k+1] == '>')) {
							d.Blank(pos+s, pos+i)
							continue
						}
					}
				}
				// 控制流对象宏（`#define IF_DEBUG if (1)`、协程宏等）。语句起始处
				// 不能简单置空：若宏提供的是条件头，置空会留下裸块使 `else` 悬空。
				// 优先等长写回条件头（或等价 `if(1)`/`while(1)`），保留 `else` 配对。
				if cat.HasRole(name, RoleControlFlowObject) && atStatementStart(d.src, pos+s) {
					// 只处理对象式宏；函数式控制流宏（GUARD/ASSERT 等）由下方
					// RoleControlFlowCall 分支统一处理。
					if info, ok := cat.lookup(name); ok && info.Kind == MacroObject {
						userCond := nextNonSpaceIs(d.src, pos+i, '(')
						if repl, ok2 := controlFlowObjectReplacement(strings.TrimSpace(info.Body), i-s, userCond); ok2 {
							if repl != "" {
								writeToken(d.out, pos+s, i-s, repl)
							} else {
								d.Blank(pos+s, pos+i)
							}
							continue
						}
						if nextNonSpaceIs(d.src, pos+i, '{') {
							d.Blank(pos+s, pos+i)
							continue
						}
					}
				}
				// 名字拼接宏（如 VERSIONED_NAME(x) → prefix_##x）：
				// 保留内层标识符，置空包装宏名与括号（GAP-6）。
				if cat.HasRole(name, RolePaste) {
					if open, end, ok := callSpan(line, i); ok {
						inner := strings.TrimSpace(string(line[open+1 : end-1]))
						if isSimpleIdentifier(inner) {
							// 拼接宏生成函数名且调用后紧跟块（`TEST_CASE(x) { }`）：
							// 合成等长声明，把内层标识符对齐到原实参位置。
							ext := end
							for ext < len(line) && (line[ext] == ' ' || line[ext] == '\t') {
								ext++
							}
							if ext < len(line) && line[ext] == '{' {
								if repl := synthTestFuncDecl(name, inner, ext-s); repl != "" {
									d.Blank(pos+s, pos+ext)
									copy(d.out[pos+s:pos+ext], repl)
									i = len(line)
									continue
								}
							}
							d.Blank(pos+s, pos+open+1)
							d.Blank(pos+end-1, pos+end)
							i = end
						}
					} else if open, end, ok := callSpanAcross(d.src, pos+i); ok {
						// 跨行宏调用：`UPB_PRIVATE(\n  name)(...)`。逐物理行扫描
						// 找不到右括号，需在整段源码上配对。
						inner := strings.TrimSpace(string(d.src[open+1 : end-1]))
						if isSimpleIdentifier(inner) {
							d.Blank(pos+s, open+1)
							d.Blank(end-1, end)
							i = len(line)
						}
					}
					continue
				}
				// 声明式函数宏在类体/命名空间任意位置（不要求行首）且后接 `;`/`}`
				// 时整段置空：`class K { DECL_ATTR(f) };` 未展开会成为非法表达式。
				if cat.HasRole(name, RoleDeclLike) {
					if _, end, ok := callSpan(line, i); ok {
						if nextNonSpaceIs(d.src, pos+end, ';') || nextNonSpaceIs(d.src, pos+end, '}') {
							d.Blank(pos+s, pos+end)
							i = end
							continue
						}
					}
				}
				// 默认实参宏（如 DEFAULT_COMPLETION_TOKEN(e) → = typename ...::type()）：
				// 连同前导 `=` 一起置空，避免留下悬空默认值（GAP-12）。
				if cat.HasRole(name, RoleDefaultValue) {
					if _, end, ok := callSpan(line, i); ok {
						from := s
						k := s - 1
						for k >= 0 && (line[k] == ' ' || line[k] == '\t') {
							k--
						}
						if k >= 0 && line[k] == '=' {
							from = k
						}
						d.Blank(pos+from, pos+end)
						i = end
					}
					continue
				}
				// 类型宏作函数式转换 `TYPE(args)(expr)`（如 REBIND_ALLOC(...)(alloc)）：
				// 置空类型宏调用后剩 `(expr)`，仍是合法表达式。
				if cat.HasRole(name, RoleType) && !cat.HasRole(name, RoleLambdaTail) {
					if _, end, ok := callSpan(line, i); ok && nextNonSpaceIs(d.src, pos+end, '(') {
						d.Blank(pos+s, pos+end)
						i = end
					}
					continue
				}
				// 函数式属性宏（如 GUARDED_BY(x) → __attribute__((guarded_by(x)))）：
				// 整段调用展开后不产生语法，连同实参一并置空。
				// 控制流宏（协程宏等）同样整段置空，其后的块成为普通复合语句。
				// 展开体以 lambda 声明符结尾（`#define GENERATOR(T) ... + [=](auto&& yield)`）：
				// 调用后的 `{...}` 是 lambda 体。未展开时 tree-sitter 会把它当成
				// 函数定义/声明并吞掉后续 `}`，使外层测试函数一直延到文件尾。
				// 等长改写为 `[]()`，保留块及其内部语句。
				if cat.HasRole(name, RoleLambdaTail) {
					if _, end, ok := callSpan(line, i); ok && nextNonSpaceIs(d.src, pos+end, '{') {
						d.Blank(pos+s, pos+end)
						copy(d.out[pos+s:], "[]()")
						i = end
						continue
					}
				}
				attrCall := cat.HasRole(name, RoleAttributeCall)
				cfCall := cat.HasRole(name, RoleControlFlowCall)
				if attrCall || cfCall {
					j := i
					for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
						j++
					}
					if j < len(line) && line[j] == '(' {
						depth, end := 0, -1
						for k := j; k < len(line); k++ {
							if line[k] == '(' {
								depth++
							} else if line[k] == ')' {
								depth--
								if depth == 0 {
									end = k + 1
									break
								}
							}
						}
						// 条件控制宏（展开体为 if/while/switch）：把宏名等长改写为
						// 关键字，保留实参中的条件。整体置空会留下裸块并让后续
						// `else`/`else if` 失去配对，触发整段语法塌陷。
						if kw := cat.conditionKeyword(name); kw != "" && end > 0 &&
							strings.TrimSpace(string(line[j+1:end-1])) != "" &&
							atStatementStart(d.src, pos+s) {
							d.Blank(pos+s, pos+i)
							copy(d.out[pos+s:pos+i], kw)
							i = end
							continue
						}
						// 空展开的函数式宏既可能是属性宏，也可能是「编译掉调用」的
						// 占位宏（`#define setBinaryMode(X,Y)`）。若调用后直接跟块，
						// 它是同名函数定义（宏定义处于另一条件分支、当前位置未生效），
						// 不能置空，否则函数名与参数丢失、只剩无体名函数。
						followBlock := end > 0 && nextNonSpaceIs(d.src, pos+end, '{')
						// 后缀属性宏（`f(args) EA_NOEXCEPT_IF(pred) { body }`）：
						// 宏名前是函数参数列表的 `)`，说明它是声明后缀而非同名函数
						// 定义，即便后面跟块也应置空。
						p := s - 1
						for p >= 0 && (line[p] == ' ' || line[p] == '\t') {
							p--
						}
						suffixAttr := attrCall && p >= 0 && line[p] == ')'
						// 控制流宏分两类：
						//   - 展开体自带语句/块（`do{}while(0)`、`if(x){...}`、`{...}`
						//     块包装）是完整语句，仅在后面跟块（同名函数定义/块包装）
						//     时置空；
						//   - 仅提供控制流头、语句体由调用点提供（`block_scope_(init)
						//     stmt;`/`using_(init) stmt;`）的宏，无论后面跟块还是普通
						//     语句，整段调用都必须置空，否则残留宏调用被 tree-sitter
						//     判为 ERROR。
						cfNeedsStmt := cfCall && cat.controlFlowNeedsStatement(name)
						if end > 0 && ((attrCall && (!followBlock || suffixAttr)) || (cfCall && (followBlock || cfNeedsStmt))) {
							d.Blank(pos+s, pos+end)
							i = end
						} else if end < 0 && attrCall {
							// 跨行属性宏调用：`CASABLANCA_DEPRECATED("..." \n "...")`
							// 的右括号在后续物理行，逐行配对找不到结尾。按整段源码
							// 配平括号后整段置空，避免属性宏残留在类型/声明前劈裂
							// 语法（如整个 class 退化成 ERROR）。
							if _, aend, ok := callSpanAcross(d.src, pos+i); ok && !nextNonSpaceIs(d.src, aend, '{') {
								d.Blank(pos+s, aend)
								i = len(line)
							}
						}
					}
				}
				continue
			}
			i++
		}
		pos = eol + 1
	}
}

// builtinTypeWords 是可用于判定「宏后面跟的是类型」的内置类型关键字。
var testMacroNames = map[string]bool{
	"TEST": true, "TEST_F": true, "TEST_P": true,
	"TYPED_TEST": true, "TYPED_TEST_P": true,
	// Boost.Test：宏体来自外部 boost 头（不在项目文件集内），无法靠宏体合成，
	// 按已知测试宏名处理。首个实参是测试名/套件名。
	"BOOST_AUTO_TEST_CASE": true, "BOOST_AUTO_TEST_SUITE": true,
	"BOOST_FIXTURE_TEST_CASE": true,
}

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

// normalizeTestMacros 把 `TEST(args) {` 改写为等长的 `void <name>() {`，
// 使测试体恢复为普通函数定义（获得函数容器与可解析 QN）。
// `<name>` 由 args 消毒得到（非标识符字符转 `_`），超长时截断以保持等长。
// 宏调用的实参列表允许跨行（`TYPED_TEST(Suite,\n    Name) {`），括号在整个
// 源码中配对；改写保留原区间内的换行，避免投影合并行影响 `//` 注释与行结构。
func normalizeTestMacros(out, src []byte) []byte {
	pos := 0
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		if eol < 0 {
			eol = len(src)
		} else {
			eol += pos
		}
		line := src[pos:eol]
		i := 0
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		s := i
		for i < len(line) && isIdentChar(line[i]) {
			i++
		}
		name := string(line[s:i])
		if !testMacroNames[name] || i >= len(line) || line[i] != '(' {
			pos = eol + 1
			continue
		}
		open := pos + i
		depth := 0
		end := -1
		for k := open; k < len(src); k++ {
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
			pos = eol + 1
			continue
		}
		j := end
		for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r') {
			j++
		}
		hasBody := j < len(src) && src[j] == '{'
		if !hasBody && (j >= len(src) || src[j] == '\n') {
			// `{` 可能在下一行（doctest 风格）：向后跳过空白/换行再看一个字符。
			k := j
			for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
				k++
			}
			hasBody = k < len(src) && src[k] == '{'
		}
		if !hasBody {
			pos = eol + 1
			continue
		}
		start := pos + s
		// 同一行的 `)` 与 `{` 之间的空白也计入宽度：否则长宏名
		// （BOOST_AUTO_TEST_CASE）会把测试名截断（beta → bet）。
		spanEnd := end
		if j > end && j < len(src) && src[j] == '{' {
			spanEnd = j
		}
		repl := synthTestFuncDecl(name, string(src[open+1:end-1]), spanEnd-start)
		if repl == "" {
			pos = eol + 1
			continue
		}
		for k := start; k < spanEnd; k++ {
			if out[k] != '\n' {
				out[k] = ' '
			}
		}
		copy(out[start:spanEnd], repl)
		// 保留原区间内的换行（含落在合成声明内部的换行，移到声明之后），
		// 避免投影合并行影响 `//` 注释与行结构。
		declEnd := len(repl)
		for declEnd > 0 && repl[declEnd-1] == ' ' {
			declEnd--
		}
		insert := start + declEnd
		for k := start; k < spanEnd; k++ {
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
		pos = eol + 1
	}
	return out
}

// synthTestFuncDecl 生成等长的 `MACRO <name>()` 声明。
// width 是原 `MACRO(args)` 的字节长度；无法容纳时返回 ""。
//
// 关键约束：Collector 从**原始源码**按 AST 节点字节区间取文本（投影等长特性），
// 因此每个会被读取的节点都必须压在原文的真实字面上：
//   - 函数名节点对齐到原始 args 首个标识符处（跳过前导空白），Collector 才能
//     读到正确名字（否则 TEST_F 会读成 `F(FooSui`）；
//   - 返回类型位置保留宏名本身，作为可识别的合成标记（语义为 void，由 Collector
//     识别还原），避免读到错位的宏名前缀。
//
// name 取 args 的首个标识符（通常是测试套件名）。args 不以标识符开头
// （如字符串实参的 TEST_CASE）时返回 ""（跳过改写）。
func synthTestFuncDecl(macroName, args string, width int) string {
	i := 0
	for i < len(args) && (args[i] == ' ' || args[i] == '\t' || args[i] == '\r' || args[i] == '\n') {
		i++
	}
	s := i
	if i >= len(args) || !isIdentChar(args[i]) || (args[i] >= '0' && args[i] <= '9') {
		return ""
	}
	for i < len(args) && isIdentChar(args[i]) {
		i++
	}
	name := args[s:i]

	// 前缀 = 宏名 + (1+前导空白) 个空格：名字恰好落在 argsStart+s。
	prefixLen := len(macroName) + 1 + s
	const suffix = "()"
	if prefixLen+len(suffix)+1 > width {
		return ""
	}
	if max := width - prefixLen - len(suffix); len(name) > max {
		name = name[:max] // 截断后仍读原文该标识符的前缀，合法
	}
	repl := make([]byte, width)
	for j := range repl {
		repl[j] = ' '
	}
	copy(repl, macroName)
	copy(repl[prefixLen:], name)
	copy(repl[prefixLen+len(name):], suffix)
	return string(repl)
}

// IsTestMacroName 报告 name 是否为 normalizeTestMacros 改写的测试框架宏名。
// 合成函数的返回类型位保留该宏名作为标记，供 Collector 还原为 void。
func IsTestMacroName(name string) bool { return testMacroNames[name] }

// IsTypedTestMacroName 报告 name 是否为类型参数化测试宏（TYPED_TEST/TYPED_TEST_P）。
// 这类宏的测试体里 `TypeParam` 是 fixture 的类型参数，不是外部函数/类型。
func IsTypedTestMacroName(name string) bool {
	return name == "TYPED_TEST" || name == "TYPED_TEST_P"
}

// standaloneMacroOcc 是「独占一行的对象式宏」出现点。
type standaloneMacroOcc struct {
	pos   int // 宏名起始字节
	name  string
	shape MacroShape
	delta int
}

// blankStandaloneMacros 处理独占一行的对象式宏。
//
// 约束：Collector 按 AST 节点区间读**原始源码**取文本，宏展开体（如
// `namespace mi {`）在原始源码对应位置并不存在，直接写出会让节点读到错位文本。
// 因此这里只做「等长置空 + 括号平衡修复」，不写出宏体：
//   - 普通宏（空/属性/语句体）：置空；
//   - 开/闭宏按出现顺序配对：成对则一起置空（丢弃包装层）；
//   - 未配对的开宏改写为 `namespace{`/`{`，未配对的闭宏改写为 `}`，
//     保证花括号平衡、语法不因置空而破坏。
//
// 代价：宏打开的命名空间层级不建模（属于「宏导致的信息缺失」，可接受）。
func blankStandaloneMacros(d *Document, cat *Catalog) {
	var occs []standaloneMacroOcc
	pos := 0
	inDirective := false
	for pos < len(d.src) {
		eol := bytes.IndexByte(d.src[pos:], '\n')
		if eol < 0 {
			eol = len(d.src)
		} else {
			eol += pos
		}
		line := d.src[pos:eol]
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			inDirective = endsWithBackslash(line)
			pos = eol + 1
			continue
		}
		if name := standaloneMacroName(line); name != "" && (cat.obj[name] || cat.fn[name]) {
			info, ok := cat.lookup(name)
			if ok && info.Kind == MacroFunction {
				pos = eol + 1
				continue
			}
			// 展开体是类型关键字（`#define PROPERTIES union`）：由属性规则等长
			// 写回 `union`，此处不能整行置空，否则匿名 union 声明丢失。
			if ok {
				switch strings.TrimSpace(info.Body) {
				case "union", "struct", "class", "enum":
					pos = eol + 1
					continue
				}
			}
			i := bytes.Index(line, []byte(name))
			if i >= 0 {
				shape, delta := ShapeEmpty, 0
				if ok {
					shape, delta = info.Shape, info.BraceDelta
				}
				occs = append(occs, standaloneMacroOcc{pos: pos + i, name: name, shape: shape, delta: delta})
			}
		}
		pos = eol + 1
	}
	if len(occs) == 0 {
		return
	}

	paired := make([]bool, len(occs))
	replace := make(map[int]MacroShape)
	var stack []int
	for i, o := range occs {
		switch {
		case o.delta > 0:
			stack = append(stack, i)
		case o.delta < 0:
			if len(stack) > 0 {
				j := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				paired[i], paired[j] = true, true
			} else {
				replace[i] = ShapeBraceClose
			}
		default:
			paired[i] = true
		}
	}
	for _, j := range stack {
		replace[j] = occs[j].shape
	}

	for i, o := range occs {
		if paired[i] {
			d.Blank(o.pos, o.pos+len(o.name))
			continue
		}
		switch replace[i] {
		case ShapeNamespaceOpen:
			// 未配对的开宏必须补回一个块，否则字面 `}` 会悬空。
			if len(o.name) >= len("namespace{") {
				writeToken(d.out, o.pos, len(o.name), "namespace{")
			} else {
				writeToken(d.out, o.pos, len(o.name), "{")
			}
		case ShapeBraceOpen:
			writeToken(d.out, o.pos, len(o.name), "{")
		case ShapeBraceClose:
			writeToken(d.out, o.pos, len(o.name), "}")
		default:
			d.Blank(o.pos, o.pos+len(o.name))
		}
	}
}

// lambdaIntroducerBody 返回对象宏展开体「恰为一个 lambda 捕获头」时的捕获头
// （`[&]`/`[=]`/`[]`/`[&, this]`）。这类宏（如 xtd 的 `delegate_`）在调用点
// 直接提供 lambda 的捕获列表，其后紧跟形参列表与函数体；未展开时会被解析成
// 「标识符 + 复合字面量/块」，产生 ERROR。归一化把宏名等长改写为捕获头即可。
func lambdaIntroducerBody(body string) string {
	b := strings.TrimSpace(body)
	if len(b) < 2 || b[0] != '[' || b[len(b)-1] != ']' {
		return ""
	}
	// 捕获头内部不应出现块/括号/分号（排除 `[&] { ... }` 这类带体的展开）。
	inner := b[1 : len(b)-1]
	if strings.ContainsAny(inner, "{}();") {
		return ""
	}
	return b
}
