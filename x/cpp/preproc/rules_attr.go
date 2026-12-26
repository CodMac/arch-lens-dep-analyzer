package preproc

import (
	"bytes"
	"strings"
)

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
