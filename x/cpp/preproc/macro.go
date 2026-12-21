package preproc

import (
	"bytes"
	"regexp"
	"strings"
)

// 类型注解宏：位于 class/struct/enum/union 关键字与类型名之间（或类型名之后），
// 形如 `class GTEST_API_ Foo : public Bar {`。tree-sitter 会把这类声明解析成
// function_definition（宏被当作函数名），类型信息因此丢失，事后无法可靠修补。
// 这里在解析前把宏 token 按字节置空格（等长），使语法恢复为正常的类型声明。
//
// 只匹配行首的声明，且要求宏名全大写、后接 `:` 或 `{`，避免误伤普通代码。
// Go regexp 不支持 lookahead，故把结尾的 `:`/`{` 也捕获后原样输出。
var (
	// class <MACRO> Name [final] [: {]
	// 允许 `:`/`{` 出现在下一行（如 `class GTEST_API_ Foo\n    : public Bar {`），
	// 也允许类名后的 `final`/`sealed`（`class API_AUI_CORE Foo final {`）。
	typeMacroBeforeRe = regexp.MustCompile(`(?m)^([ \t]*(?:class|struct|enum|union)[ \t]+)([A-Z_][A-Z0-9_]*)([ \t]+)([A-Za-z_]\w*)([ \t]*(?:(?:final|sealed)[ \t]+)?(?:\r?\n[ \t]*)?)([:{])`)
	// class Name <MACRO> [: {]
	typeMacroAfterRe = regexp.MustCompile(`(?m)^([ \t]*(?:class|struct|enum|union)[ \t]+)([A-Za-z_]\w*)([ \t]+)([A-Z_][A-Z0-9_]*)([ \t]*(?:\r?\n[ \t]*)?)([:{])`)
	// 返回类型宏：`CJSON_PUBLIC(const char*) fn(...)`。
	// 宏实参本身就是返回类型，tree-sitter 会把它当函数声明而产出 ERROR。
	// 仅匹配「行首全大写宏 + 单实参 + 后接 函数名(」的形态，避免误伤 TEST_F(...) 等。
	protoMacroRe = regexp.MustCompile(`(?m)^([ \t]*)([A-Z_][A-Z0-9_]*)\(([^(),\n]*)\)([ \t]+)([A-Za-z_]\w*[ \t]*\()`)
	// 对象式宏定义：`#define NAME`（NAME 后不紧跟 `(`）。
	// 用于识别「独占一行的宏调用」（如 Unity 的 EXPECT_ABORT_BEGIN）。
	objectMacroDefRe = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*define[ \t]+([A-Za-z_]\w*)(\()?`)

	// C++/CX 扩展关键字：`ref class` / `value struct` / `interface class`。
	// tree-sitter-cpp 不识别，会把 `ref class App sealed` 误解析为函数定义；
	// 等长置空前缀关键字后恢复为标准 class/struct 声明。
	cxClassRe = regexp.MustCompile(`\b(ref|value|interface)[ \t]+(class|struct)\b`)
	// `class App sealed {` 的 sealed 是 C++/CX 上下文关键字，等长置空。
	cxSealedRe = regexp.MustCompile(`(\b(?:class|struct)[ \t]+[A-Za-z_]\w*)[ \t]+(sealed)\b`)
)

// NormalizeMacroComments 将 `#define` 多行宏定义体内的注释按字节置空（保留换行），
// 返回等长新切片。
//
// tree-sitter 的 preproc_arg 在宏体内遇到块注释后不再把后续续行视为宏体，
// 导致宏定义在注释处提前结束、剩余宏体被当作源码解析成幻影声明/变量
// （如 caffe math_functions.hpp 的 DEFINE_AND_INSTANTIATE_GPU_UNARY_FUNC）。
// 注释在语法上等价于空白，置空后宏体可被完整识别；Collector 仍从原始源码
// 按字节区间取宏体原文，不受影响。
func NormalizeMacroComments(src []byte) []byte {
	out := append([]byte(nil), src...)
	pos := 0
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		if eol < 0 {
			eol = len(src)
		} else {
			eol += pos
		}
		t := bytes.TrimLeft(src[pos:eol], " \t")
		if len(t) > 1 && t[0] == '#' {
			rest := bytes.TrimLeft(t[1:], " \t")
			if bytes.HasPrefix(rest, []byte("define")) {
				end := blankMacroComments(out, src, pos)
				if end < len(src) {
					end++
				}
				pos = end
				continue
			}
		}
		pos = eol + 1
	}
	return moveEmptyDefineEOL(out)
}

// moveEmptyDefineEOL 把「宏体只含空白」的 #define 行尾空白移到换行之后。
// tree-sitter-cpp 在宏体只剩空白时会把下一行（甚至下一条 #include/声明）
// 吞进 preproc_arg，导致 import 丢失、返回类型丢失。将「空白 + \n」旋转为
// 「\n + 空白」可让宏定义立即结束：字节总数、换行数量、宏名/参数坐标均不变，
// 后续行号不受影响，宏元素仍可正常提取。
func moveEmptyDefineEOL(out []byte) []byte {
	pos := 0
	for pos < len(out) {
		eol := bytes.IndexByte(out[pos:], '\n')
		if eol < 0 {
			eol = len(out)
		} else {
			eol += pos
		}
		t := bytes.TrimLeft(out[pos:eol], " \t")
		if eol < len(out) && bytes.HasPrefix(t, []byte("#define")) && (len(t) == 7 || !isIdentChar(t[7])) {
			i := pos + (eol - pos - len(t)) + len("#define")
			for i < eol && (out[i] == ' ' || out[i] == '\t') {
				i++
			}
			nameStart := i
			for i < eol && isIdentChar(out[i]) {
				i++
			}
			sigEnd := i
			if i > nameStart {
				j := i
				for j < eol && (out[j] == ' ' || out[j] == '\t') {
					j++
				}
				if j < eol && out[j] == '(' {
					depth := 0
					for ; j < eol; j++ {
						switch out[j] {
						case '(':
							depth++
						case ')':
							depth--
							if depth == 0 {
								sigEnd = j + 1
							}
						}
						if depth == 0 && sigEnd == j+1 {
							break
						}
					}
				}
			}
			body := out[sigEnd:eol]
			// 宏体只含空白（sigEnd 之后全是空白）且无续行：把行尾空白移到换行后。
			ws := eol
			for ws > sigEnd && (out[ws-1] == ' ' || out[ws-1] == '\t') {
				ws--
			}
			if i > nameStart && ws == sigEnd && ws < eol &&
				!bytes.ContainsRune(body, '\\') && isBlankBytes(body) {
				out[eol] = ' '
				out[ws] = '\n'
				for k := ws + 1; k < eol; k++ {
					out[k] = ' '
				}
			}
		}
		pos = eol + 1
	}
	return out
}

func isBlankBytes(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' {
			return false
		}
	}
	return true
}

// blankMacroComments 从 start（`#define` 行首）起扫描一个逻辑行，
// 置空其中的注释，返回逻辑行终止换行的下标（未找到则为 len(src)）。
func blankMacroComments(out, src []byte, start int) int {
	inBlock := false
	i := start
	for i < len(src) {
		c := src[i]
		if inBlock {
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				out[i], out[i+1] = '	', '	'
				inBlock = false
				i += 2
				continue
			}
			// 注释内的反斜杠可能是续行符（C 预处理在注释处理前先做续行拼接）。
			// 置空它会破坏后续 `endsWithBackslash` 对逻辑行的判定，宏体尾部会
			// 泄漏成源码。反斜杠本身可安全保留。
			if c != '\n' && c != '\\' {
				out[i] = '	'
			}
			i++
			continue
		}
		switch c {
		case '"', '\'':
			i = skipQuoted(src, i)
			continue
		case '/':
			if i+1 < len(src) && src[i+1] == '*' {
				out[i], out[i+1] = '	', '	'
				inBlock = true
				i += 2
				continue
			}
			if i+1 < len(src) && src[i+1] == '/' {
				for i < len(src) && src[i] != '\n' {
					// 同块注释：`// ... \` 的续行反斜杠必须保留。
					if src[i] != '\\' {
						out[i] = '	'
					}
					i++
				}
				continue
			}
		case '\n':
			j := i - 1
			for j >= 0 && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r') {
				j--
			}
			if j >= 0 && src[j] == '\\' {
				i++
				continue
			}
			return i
		}
		i++
	}
	return i
}

// skipQuoted 跳过从 i 起的字符串/字符字面量（含转义），返回字面量之后的下标。
func skipQuoted(src []byte, i int) int {
	quote := src[i]
	i++
	for i < len(src) {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		if src[i] == '\n' {
			return i
		}
		i++
	}
	return i
}

// NormalizeMacros 仅做类型注解宏归一化（不投影条件分支），返回等长新切片。
//
// 供「原始树」解析使用：原始树保留全部分支（preproc_* 节点），但若不做宏归一化，
// `struct GTEST_API_ Foo` 会被 tree-sitter 解析成函数定义，产生错误的元素与 QN。
// 与投影树的归一化口径一致，保证两棵树的字节坐标可比较。
func NormalizeMacros(src []byte) []byte {
	return NormalizeMacrosWith(src, nil, nil)
}

// NormalizeMacrosWith 与 NormalizeMacros 相同，额外使用翻译单元宏表与全局宏并集
// （跨文件预扫产物）识别宏 token。两者均为 nil 时退化为单文件启发式。
func NormalizeMacrosWith(src []byte, macros, global map[string]MacroInfo) []byte {
	out, _ := normalizeTypeMacros(src, macros, global)
	return out
}

// typeKeywordLine 判断行首（跳过前导空白）是否为 class/struct/enum/union 关键字。
// 仅作锚定行首正则的廉价预筛：绝大多数行不含类型关键字，逐行的 O(行长) 判断
// 可避免对整文件反复跑 `(?m)^...` 正则（大文件归一化热点）。
func typeKeywordLine(line []byte) bool {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	t := line[i:]
	for _, kw := range [...]string{"class", "struct", "enum", "union"} {
		if len(t) <= len(kw) {
			continue
		}
		match := true
		for j := 0; j < len(kw); j++ {
			if t[j] != kw[j] {
				match = false
				break
			}
		}
		if match && (t[len(kw)] == ' ' || t[len(kw)] == '\t') {
			return true
		}
	}
	return false
}

// lineEnd 返回从 pos 开始的那一行结束后的位置（含换行符）。
func lineEnd(src []byte, pos int) int {
	if pos >= len(src) {
		return len(src)
	}
	if e := bytes.IndexByte(src[pos:], '\n'); e >= 0 {
		return pos + e + 1
	}
	return len(src)
}

// replaceTypeMacroLines 逐行扫描 src，仅对行首为类型关键字的候选行运行锚定正则 re，
// 并要求匹配锚定该行行首（loc[0]==0）。fn 返回与匹配等长的替换文本。
// 相比全文 ReplaceAllFunc，把「逐字节位置试匹配」限定到少量候选行。
func replaceTypeMacroLines(src []byte, re *regexp.Regexp, fn func(m []byte, sub [][]byte) []byte) []byte {
	out := append([]byte(nil), src...)
	pos := 0
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		if typeKeywordLine(src[pos:next]) {
			// 正则仅允许跨一行（group5 的 `(?:\r?\n[ \t]*)?`），
			// 切片限定到当前行 + 下一行，避免对剩余全文反复扫描（平方级）。
			limit := next
			if lim := lineEnd(src, next); lim > limit {
				limit = lim
			}
			loc := re.FindSubmatchIndex(src[pos:limit])
			if loc != nil && loc[0] == 0 {
				mEnd := pos + loc[1]
				m := src[pos:mEnd]
				sub := make([][]byte, 0, len(loc)/2)
				for i := 0; i < len(loc); i += 2 {
					sub = append(sub, src[pos+loc[i]:pos+loc[i+1]])
				}
				rep := fn(m, sub)
				if len(rep) == len(m) {
					copy(out[pos:mEnd], rep)
				}
				pos = mEnd
				continue
			}
		}
		pos = next
	}
	return out
}

// normalizeTypeMacros 置空类型注解宏，返回等长新切片与归一化记录。
func normalizeTypeMacros(src []byte, macros, global map[string]MacroInfo) ([]byte, []MacroAnn) {
	var anns []MacroAnn

	// `#define X /* nothing */` 的注释会让 tree-sitter 把后续若干行吞进
	// preproc_arg（宏体只含注释时尤其明显），连带丢掉下一条声明的返回类型。
	// 等长置空 #define 行上的注释，使宏体恢复为空。
	out := normalizeDefineComments(src)
	out = replaceTypeMacroLines(out, typeMacroBeforeRe, func(m []byte, sub [][]byte) []byte {
		anns = append(anns, MacroAnn{Macro: string(sub[2]), Type: string(sub[4])})
		return rebuildWithBlanked(m, sub, 2)
	})
	out = replaceTypeMacroLines(out, typeMacroAfterRe, func(m []byte, sub [][]byte) []byte {
		// `enum class E {` / `enum struct COLOR {` 会被该正则误判为
		// 「类型名 + 宏」：group2 是 `class`/`struct` 关键字，group4 才是枚举名。
		// 关键字不是类型名，枚举名也不是宏，必须跳过，否则全大写枚举名被置空。
		if isTypeKeyword(string(sub[2])) {
			return m
		}
		anns = append(anns, MacroAnn{Macro: string(sub[4]), Type: string(sub[2])})
		return rebuildWithBlanked(m, sub, 4)
	})
	out = normalizeProtoMacros(out)
	out = normalizeCXKeywords(out)
	out = normalizeTypeNameFunctionMacros(out)
	out = normalizeStatementMacros(out, macros, global)
	out = normalizeTestMacros(out, src)
	return out, anns
}

// typeNameFunctionMacroRe 匹配「函数式宏直接充当类型名」的声明：
// `class GTEST_1_TUPLE_(T) {`。tree-sitter 会把 `GTEST_1_TUPLE_(T)` 解析成
// 函数式调用，导致类型名丢失/类体失配。这里把实参 `(...)` 置空，保留宏名
// 作为类型名（`class GTEST_1_TUPLE_    {`），语法恢复为正常类型声明。
var typeNameFunctionMacroRe = regexp.MustCompile(`(?m)^([ \t]*(?:class|struct|union|enum)[ \t]+)([A-Z_][A-Z0-9_]*)\(`)

// normalizeDefineComments 等长置空预处理 `#define` 行上的注释。
// 宏体只含注释（`#define yyfreestack(data) /* nothing */`）时，tree-sitter
// 会把后续预处理行与下一个声明的一部分并入 preproc_arg，导致返回类型丢失、
// 被误判为构造器。注释不参与语义，置空安全。
func normalizeDefineComments(src []byte) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	inDefine := false
	inBlock := false
	inQuote := byte(0)
	for i := 0; i < len(out); i++ {
		c := out[i]
		if i == 0 || src[i-1] == '\n' {
			inDefine = false
			inQuote = 0
			j := i
			for j < len(out) && (out[j] == ' ' || out[j] == '\t') {
				j++
			}
			if j < len(out) && out[j] == '#' {
				k := j + 1
				for k < len(out) && (out[k] == ' ' || out[k] == '\t') {
					k++
				}
				if bytes.HasPrefix(out[k:], []byte("define")) &&
					(k+6 >= len(out) || !isIdentChar(out[k+6])) {
					inDefine = true
				}
			}
		}
		if !inDefine || c == '\n' {
			continue
		}
		if inQuote != 0 {
			if c == '\\' {
				if i+1 < len(out) && out[i+1] != '\n' {
					i++
				}
				continue
			}
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if inBlock {
			out[i] = '	'
			if c == '*' && i+1 < len(out) && out[i+1] == '/' {
				out[i+1] = ' '
				i++
				inBlock = false
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuote = c
			continue
		}
		if c == '/' && i+1 < len(out) {
			if out[i+1] == '*' {
				out[i], out[i+1] = '	', '	'
				i++
				inBlock = true
				continue
			}
			if out[i+1] == '/' {
				for ; i < len(out) && out[i] != '\n'; i++ {
					out[i] = '	'
				}
				continue
			}
		}
	}
	return moveEmptyDefineEOL(out)
}

// normalizeTypeNameFunctionMacros 置空「函数式宏作类型名」的实参。
func normalizeTypeNameFunctionMacros(src []byte) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	pos := 0
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		next := len(src)
		if eol >= 0 {
			next = pos + eol + 1
		}
		if !typeKeywordLine(src[pos:next]) {
			pos = next
			continue
		}
		// 该正则不跨行，切片限定到当前行，避免逐候选行扫描剩余全文。
		idx := typeNameFunctionMacroRe.FindSubmatchIndex(src[pos:next])
		if idx == nil || idx[0] != 0 || len(idx) < 6 {
			pos = next
			continue
		}
		// idx: [fullStart, fullEnd, g1s,g1e, g2s,g2e]；g2e 即 `(` 的位置。
		open := pos + idx[5]
		if open >= len(src) || src[open] != '(' {
			pos = next
			continue
		}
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
			pos = next
			continue
		}
		// 「注解式宏」：`class ANN_MACRO("msg") ClassName`。仅置空实参后，
		// tree-sitter 会把宏名当作类型名（ClassName 变成声明符），类体失配。
		// 判据：宏调用 `)` 之后（跨行）的下一个非空白 token 是标识符（真正的
		// 类名），而非 `{`/`:`/`;` 等类型声明的延续符——后者是 GTEST_1_TUPLE_
		// 这类「宏名即类名」的情形，必须保留宏名。
		nameStart := pos + idx[4]
		k := end
		for k < len(src) {
			c := src[k]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				k++
				continue
			}
			break
		}
		if k < len(src) && isIdentStartByte(src[k]) {
			blankRange(out, nameStart, end)
		} else {
			blankRange(out, open, end)
		}
		pos = next
	}
	return out
}

// normalizeStatementMacros 置空「独占一行的对象式宏调用」。
//
// 典型场景（Unity 测试）：
//
//	#define EXPECT_ABORT_BEGIN \
//	    ... {
//	void f(void) {
//	    EXPECT_ABORT_BEGIN
//	    TEST_ASSERT_EQUAL_STRING_LEN(NULL, "bar", 1);
//	    VERIFY_FAILS_END
//	}
//
// 宏未展开时，C 语法把 `EXPECT_ABORT_BEGIN TEST_ASSERT_...(...)` 解析成
// 「类型 + 函数声明器」，后续整段代码被吞进 QN（含 `;`/`}`/换行）。
// 把独占一行的宏名置空后，语句恢复为普通表达式/空语句，真实函数得以正确解析。
//
// 仅处理「整行只有宏名（可带注释）」的形态，不触碰 `MACRO x;` 等同行用法。
func normalizeStatementMacros(src []byte, macros, global map[string]MacroInfo) []byte {
	table := newMacroTable(src, macros, global)
	// 即便本文件没有 #define，注解宏也可能定义在被包含的头文件中，
	// 故仍需逐行做「宏名形态」兜底（见 isMacroLikeName）。
	out := make([]byte, len(src))
	copy(out, src)

	// 匿名枚举 + 非内置底层类型（`enum : interval_type { ... }`）：
	// tree-sitter-cpp 只接受内置类型作底层类型，否则把 `:` 解析成 ERROR。
	// 该形态的底层类型当前不会被单独建模（匿名枚举常量挂当前容器），
	// 置空 `: T` 保留 `enum { ... }`，既消除 ERROR 又不丢结构。
	normalizeAnonymousEnumBase(out, src)

	// 语言层面的少量关键字/声明形态，tree-sitter-cpp 不接受但语义上可从语法
	// 中安全剔除（等长置空或等价改写），避免整段声明退化为 ERROR。
	normalizeSyntaxKeywords(out, src)
	normalizeTemplateParamSyntax(out, src)

	// 0) 已知「空展开/纯属性」对象式宏：展开后不产生任何语法，直接置空最安全，
	//    与出现位置无关。覆盖行首可见性宏、行中属性宏、参数尾注解宏等全部形态。
	blankAttributeObjectMacros(out, src, table)

	// 1) 整行只有对象式宏名：语句宏 / 命名空间开关宏。
	// 依据宏体括号增量配对开/闭，保证置空后花括号仍然平衡。
	blankStandaloneMacros(out, src, table)

	pos := 0
	inDirective := false
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		if eol < 0 {
			eol = len(src)
		} else {
			eol += pos
		}
		line := src[pos:eol]
		// 预处理指令行及其续行整体跳过，避免把宏体当作代码置空。
		if inDirective || bytes.HasPrefix(bytes.TrimSpace(line), []byte("#")) {
			inDirective = endsWithBackslash(line)
			pos = eol + 1
			continue
		}
		// 2) 行首对象式宏序列 + 内置/限定类型：可见性/属性宏（GTEST_NO_INLINE_）。
		blankLeadingObjectMacros(out, src, pos, eol, table)
		// 3) 限定符 + 函数式宏（返回类型宏，GTEST_ADD_REF_(...)）。
		blankQualifiedFunctionMacro(out, src, pos, eol, table)
		// 4) 语句位置的守卫宏（`dbg_ifb (cond) return;` / `dbg_ifb (cond) {`）：
		//    展开体以 if 开头时等长改写为 if，保留条件表达式。必须先于
		//    「整行只有一个函数式宏调用」处理，否则条件会被当作独立语句宏置空。
		rewriteGuardMacroToIf(out, src, pos, eol, table)
		// 5) 整行只有一个函数式宏调用：语句宏（GTEST_DISABLE_MSC_WARNINGS_PUSH_(4180)）。
		blankStandaloneFunctionMacro(out, src, pos, eol, table)
		// 6) 紧邻 operator 之前的对象式宏（PUGIXML_FUNCTION operator&&）。
		blankObjectMacroBeforeOperator(out, src, pos, eol, table)
		// 7) 函数声明符之后的尾随宏（`f(...) PUGIXML_NOEXCEPT {`）。
		blankTrailingMacroAfterParen(out, src, pos, eol, table)
		// 7) 声明位置的类型宏（`CK_LIST_ENTRY(T) field;` / `typedef HEAD(...) name;`）：
		//    置空宏实参、保留宏名作类型，避免把宏首参当成元素名。
		blankDeclarationTypeMacroArgs(out, src, pos, eol, table)
		// 8) 声明符尾部的对象式属性宏（`uint32_t seqno CK_CC_CACHELINE;`）。
		blankTrailingAttributeMacro(out, src, pos, eol, table)
		// 9) 初始化器中的对象构造宏（`static T v = LIST_HEAD_INIT(v);`）。
		blankInitializerMacroCall(out, src, pos, eol, table)
		pos = eol + 1
	}
	return out
}

// anonEnumBaseRe 匹配匿名枚举的底层类型：`enum : TYPE` / `enum : ns::TYPE`。
// 仅当 `enum` 后直接是 `:`（中间只有空白）时才是匿名枚举；`enum class E : T`
// 的名字在冒号之前，不会命中。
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
					copy(out[pos+s:pos+s+len("operator=")], []byte("*this   ="))
					i++
					continue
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
			case "extern":
				if j, k := nextWord(line, i); string(line[j:k]) == "template" {
					blankRange(out, pos+s, pos+i)
				}
			case "using":
				if j, k := nextWord(line, i); string(line[j:k]) == "typename" {
					blankRange(out, pos+j, pos+k)
				}
			case "typename":
				// 表达式中的 `typename T::size_type{0}`：tree-sitter 不接受
				// 带 typename 的花括号初始化，去掉 typename 后按普通限定名解析。
				// 只有限定名后直接跟 `{`（其间无 `(`/`;`/`,`）时才处理。
				j := i
				for j < len(line) {
					c := line[j]
					if isIdentChar(c) || c == ':' || c == '<' || c == '>' || c == ' ' || c == '\t' {
						j++
						continue
					}
					if c == '{' || c == '(' {
						blankRange(out, pos+s, pos+i)
					}
					break
				}
			}
		}
		pos = eol + 1
	}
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
		// C++20 概念约束形参 `convertible Return` / `convertible... Args`：
		// tree-sitter-cpp 不接受，等长改写概念名为 `typename`。仅处理小写开头、
		// 非关键字的形态，避免误改真实类型名。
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
				copy(out[a:], "typename")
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
func hasWordAt(src []byte, i int, word string) bool {
	if i < 0 || i+len(word) > len(src) || string(src[i:i+len(word)]) != word {
		return false
	}
	return i+len(word) == len(src) || !isIdentChar(src[i+len(word)])
}

// firstNonSpace 返回行内第一个非空白字符下标。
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

// macroTable 汇总「单文件启发式 + 翻译单元宏表 + 项目级并集」，供各处归一化
// 统一查询宏名、种类与展开体形状，避免各归一化函数各自维护 name-only 集合。
type macroTable struct {
	obj      map[string]bool
	fn       map[string]bool
	info     map[string]MacroInfo
	declMemo map[string]bool
}

// builtinAttributeCalls 是未在项目内定义、但可判定为纯属性的函数式宏：
// GNU/MSVC 的属性说明符 `__attribute__((...))` / `__declspec(...)`。
// 它们出现在声明符之后或类型之前，整段置空不改变语法。
var builtinAttributeCalls = map[string]bool{
	"__attribute__": true, "__attribute": true, "__declspec": true,
	// EABase（EASTL 依赖，通常不在待分析仓库内）的声明说明符宏：
	// `EA_CONSTEXPR`/`EA_NOEXCEPT_IF(...)`/`EA_PREFIX_ALIGN(...)` 等。
	// 不置空会让 tree-sitter 把它们当成返回类型/命名空间段。
	"EA_PREFIX_ALIGN": true, "EA_NOEXCEPT_IF": true, "EA_NOEXCEPT_EXPR": true,
	"EA_DISABLE_GCC_WARNING": true, "EA_DISABLE_CLANG_WARNING": true,
	"EA_DISABLE_VC_WARNING": true, "EA_RESTORE_GCC_WARNING": true,
	"EA_RESTORE_CLANG_WARNING": true, "EA_RESTORE_VC_WARNING": true,
}

// builtinAttributeMacros 是常见平台 SDK 中未在本项目头文件集内定义的
// 「纯属性/调用约定」对象式宏。它们出现在返回类型与声明符之间
// （`void CALLBACK f(...)`），不置空会让 tree-sitter 把宏名当成类型后的
// 标识符而报 ERROR。按已知属性对象宏处理（任意位置置空均安全）。
var builtinAttributeMacros = map[string]bool{
	"CALLBACK": true, "WINAPI": true, "WINAPIV": true, "APIENTRY": true,
	"STDAPICALLTYPE": true, "STDMETHODCALLTYPE": true, "CDECL": true,
	"NTAPI": true, "PASCAL": true, "FAR": true, "NEAR": true,
	// glibc 的 extern "C" 开闭括号宏：成对置空后括号平衡，声明按普通
	// C++ 声明解析。
	"__BEGIN_DECLS": true, "__END_DECLS": true,
	// Windows SDK 的 SAL 注解宏：位于类型之前（`IN HANDLE h`），项目内
	// 通常看不到定义。不置空会被 tree-sitter 当成类型，导致 HANDLE 等
	// 真实类型被误当作声明符（幻影 VARIABLE）。
	"IN": true, "OUT": true, "OPTIONAL": true, "INOUT": true,
	"IN_OPT": true, "OUT_OPT": true, "INOUT_OPT": true,
	"_In_": true, "_Out_": true, "_Inout_": true,
	"_In_opt_": true, "_Out_opt_": true, "_Inout_opt_": true,
	"_In_z_": true, "_Out_z_": true, "_Inout_z_": true,
	"_Reserved_": true, "_Check_return_": true, "_Success_": true,
	"_Post_": true, "_Pre_": true,
	// EABase 的 constexpr/inline 说明符：`inline EA_CONSTEXPR T f()`。
	// 项目内通常不可见，按纯属性置空；保留真实返回类型 `T`。
	"EA_CONSTEXPR": true, "EA_CONSTEXPR_OR_CONST": true,
	"EA_CPP14_CONSTEXPR": true, "EA_CPP17_CONSTEXPR": true, "EA_CPP20_CONSTEXPR": true,
	"EA_FORCE_INLINE": true, "EA_NO_INLINE": true,
	// <inttypes.h> 的格式化串拼接宏（`"%" PRId64`）：置空后为合法字符串。
	"PRId8": true, "PRId16": true, "PRId32": true, "PRId64": true, "PRIdMAX": true,
	"PRIi8": true, "PRIi16": true, "PRIi32": true, "PRIi64": true, "PRIiMAX": true,
	"PRIo8": true, "PRIo16": true, "PRIo32": true, "PRIo64": true, "PRIoMAX": true,
	"PRIu8": true, "PRIu16": true, "PRIu32": true, "PRIu64": true, "PRIuMAX": true,
	"PRIx8": true, "PRIx16": true, "PRIx32": true, "PRIx64": true, "PRIxMAX": true,
	"PRIX8": true, "PRIX16": true, "PRIX32": true, "PRIX64": true, "PRIXMAX": true,
}

func newMacroTable(src []byte, macros, global map[string]MacroInfo) *macroTable {
	t := &macroTable{
		obj:      make(map[string]bool),
		fn:       make(map[string]bool),
		info:     make(map[string]MacroInfo),
		declMemo: make(map[string]bool),
	}
	for name := range objectMacroNames(src) {
		t.obj[name] = true
	}
	for name := range functionMacroNames(src) {
		t.fn[name] = true
	}
	// 翻译单元宏表优先于单文件启发式；项目级并集兜底头文件片段场景。
	merge := func(m map[string]MacroInfo, skipKeywords bool) {
		for name, info := range m {
			// 项目级并集包含所有文件的宏定义。某个 .cpp 里的
			// `#define inline __inline` 若泄漏到其它文件，会把 C++ 关键字
			// `inline` 当作属性宏整体置空，破坏无关文件的声明。关键字形态
			// 的宏只在真正可见它的翻译单元（macros）中生效。
			if skipKeywords && (declQualifierWords[name] || attributeWords[name] || builtinTypeWords[name]) {
				continue
			}
			// 项目级并集还会把「普通小写标识符 → 关键字」的宏（如 zlib 的
			// `#define local static`）套到无关文件，把该文件里的同名变量改写掉。
			// 这类宏只在真正可见它的翻译单元（macros）中生效。
			if skipKeywords && !isMacroLikeName(name) {
				body := strings.TrimSpace(info.Body)
				if declQualifierWords[body] || attributeWords[body] || builtinTypeWords[body] {
					continue
				}
			}
			if info.Kind == MacroFunction {
				t.fn[name] = true
				delete(t.obj, name)
			} else {
				t.obj[name] = true
				delete(t.fn, name)
			}
			t.info[name] = info
		}
	}
	merge(macros, false)
	merge(global, true)
	// 平台调用约定宏兜底：项目未定义（系统 SDK 提供）时也按属性对象处理。
	for name := range builtinAttributeMacros {
		if _, ok := t.info[name]; ok {
			continue
		}
		t.obj[name] = true
		t.info[name] = MacroInfo{Name: name, Kind: MacroObject, Shape: ShapeAttribute}
	}
	for name := range builtinAttributeCalls {
		if _, ok := t.info[name]; ok {
			continue
		}
		t.fn[name] = true
		delete(t.obj, name)
		t.info[name] = MacroInfo{Name: name, Kind: MacroFunction, Shape: ShapeAttribute}
	}
	return t
}

func (t *macroTable) isFunction(name string) bool { return t.fn[name] }

// isObject 判定 name 是否按对象式宏处理：已知对象宏，或未知但形如宏名。
// 已知函数式宏一律返回 false。
func (t *macroTable) isObject(name string) bool {
	if t.fn[name] {
		return false
	}
	return t.obj[name] || isMacroLikeName(name)
}

func (t *macroTable) lookup(name string) (MacroInfo, bool) {
	info, ok := t.info[name]
	return info, ok
}

// isAttributeObject 判定 name 是否为「空展开/纯属性」的对象式宏。
// 这类宏展开后不产生任何语法，任意位置置空都不改变语义。
func (t *macroTable) isAttributeObject(name string) bool {
	return t.attributeObject(name, make(map[string]bool))
}

// isConstexprKeywordMacro 判断对象式宏展开体是否恰为 `constexpr`
// （如 `#define ITLIB_RAND_DIST_CONSTEXPR constexpr`）。
func (t *macroTable) isConstexprKeywordMacro(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroObject {
		return false
	}
	return strings.TrimSpace(info.Body) == "constexpr"
}

// precededByIfKeyword 判断 from 之前的首个非空白 token 是否为 `if`。
func precededByIfKeyword(line []byte, from int) bool {
	p := from - 1
	for p >= 0 && (line[p] == ' ' || line[p] == '\t') {
		p--
	}
	if p < 1 || line[p] != 'f' || line[p-1] != 'i' {
		return false
	}
	return p-1 == 0 || !isIdentChar(line[p-2])
}

// attributeObject 递归判定对象式宏的展开体是否为空/纯属性，或仅由另一个
// 空/属性对象宏名构成（`#define A` / `#define B A` / `#define C B` 这类
// 多级别名在条件编译下会产生非空 Body，直接看 Shape 会漏判）。
func (t *macroTable) attributeObject(name string, visiting map[string]bool) bool {
	if visiting[name] {
		return false
	}
	info, ok := t.info[name]
	if !ok || info.Kind != MacroObject {
		return false
	}
	if info.Shape == ShapeEmpty || info.Shape == ShapeAttribute {
		return true
	}
	b := strings.TrimSpace(info.Body)
	if isSimpleIdentifier(b) {
		visiting[name] = true
		defer delete(visiting, name)
		return t.attributeObject(b, visiting)
	}
	// 多个属性限定符/属性宏的组合（`GLM_CUDA_FUNC_DEF GLM_INLINE`）：
	// 每个 token 都是属性词或属性对象宏时整体视为纯属性。
	if len(strings.Fields(b)) > 1 {
		visiting[name] = true
		defer delete(visiting, name)
		for _, tok := range strings.Fields(b) {
			if attributeWords[tok] {
				continue
			}
			// `inline __attribute__((always_inline))` 这类组合：GCC/MSVC 属性
			// 说明符本身也是纯属性（MurmurHash3 的 FORCE_INLINE）。
			if strings.HasPrefix(tok, "__attribute__") || strings.HasPrefix(tok, "__declspec") {
				continue
			}
			if isSimpleIdentifier(tok) && t.attributeObject(tok, visiting) {
				continue
			}
			return false
		}
		return true
	}
	return false
}

// isAttributeCall 判定函数式宏的展开体（传递解析）是否为空/纯属性。
// 这类宏调用展开后不产生语法，整段置空是安全的。
func (t *macroTable) isAttributeCall(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	return t.attrBody(name, make(map[string]bool))
}

func (t *macroTable) attrBody(name string, visiting map[string]bool) bool {
	if visiting[name] {
		return false
	}
	info, ok := t.info[name]
	if !ok {
		return false
	}
	visiting[name] = true
	defer delete(visiting, name)
	b := strings.TrimSpace(info.Body)
	// 展开体以标准属性 `[[...]]` 开头（如 ABSL_DEPRECATE_AND_INLINE →
	// `[[deprecated]] ABSL_REFACTOR_INLINE`）：剥掉属性块后，剩余若是
	// 属性对象宏别名（ABSL_REFACTOR_INLINE → inline）也视为纯属性。
	if b != "" && !isAttributeBody(b) {
		for strings.HasPrefix(b, "[[") {
			j := strings.Index(b, "]]")
			if j < 0 {
				break
			}
			b = strings.TrimSpace(b[j+2:])
		}
		if b == "" {
			return true
		}
		if isSimpleIdentifier(b) && t.attributeObject(b, visiting) {
			return true
		}
	}
	if b == "" || isAttributeBody(b) {
		return true
	}
	// 展开体是另一个函数式宏调用：递归到其展开体。
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	first := b[s:i]
	if first != "" && t.fn[first] {
		j := i
		for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
			j++
		}
		if j < len(b) && b[j] == '(' {
			return t.attrBody(first, visiting)
		}
	}
	return false
}

// isControlFlowObject 判定对象式宏展开后是否为控制流语句（if/for/while/...）。
// 典型如协程宏 BOOST_ASIO_CORO_YIELD（展开为 for/if）。置空宏名后，
// 其后的块成为普通复合语句，语法保持完好。
// conditionKeyword 返回控制流宏展开体前导的「条件关键字」（if/while/switch）。
// 这类宏必须等长改写为关键字而不是整体置空：置空后 `else`/`else if` 会
// 失去配对的 `if`，tree-sitter 将其解析为孤立 `else`，导致整段语法塌陷
// （concurrentqueue.h 的 MOODYCAMEL_CONSTEXPR_IF + else if 链）。
// for/do/else 不在此列：其宏实参形态与关键字参数列表不一定对应。
func (t *macroTable) conditionKeyword(name string) string {
	info, ok := t.info[name]
	if !ok {
		return ""
	}
	return t.conditionKeywordBody(info.Body, make(map[string]bool))
}

func (t *macroTable) conditionKeywordBody(body string, visiting map[string]bool) string {
	b := strings.TrimSpace(body)
	if b == "" {
		return ""
	}
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	first := b[s:i]
	// 只接受「展开体仅有关键字本身」的形态：宏只提供 `if`/`if constexpr`
	// （条件与块由调用点提供），改写为关键字可保持 else 链配对。
	// 展开体自带语句/块（`#define CHECK() if (...) { ... }`）时不能改写：
	// 调用点没有对应的块，改写后语义与语法都不完整，应整体置空。
	rest := strings.TrimSpace(b[i:])
	switch first {
	case "if":
		if rest == "" || rest == "constexpr" {
			return "if"
		}
	case "while", "switch":
		if rest == "" {
			return first
		}
	}
	if first != "" && !visiting[first] {
		if info, ok := t.info[first]; ok {
			visiting[first] = true
			defer delete(visiting, first)
			return t.conditionKeywordBody(info.Body, visiting)
		}
	}
	return ""
}

func (t *macroTable) isControlFlowObject(name string) bool {
	info, ok := t.info[name]
	if !ok {
		return false
	}
	return t.controlFlowBody(info.Body, make(map[string]bool))
}

// isControlFlowCall 判定函数式宏展开后是否为控制流语句。
//
// 不校验宏种类：项目级宏并集里同名宏可能在不同文件被定义为对象式/函数式
// （BDE 的 `BSLMA_TESTALLOCATOR_EXCEPTION_TEST_BEGIN` 在多数头文件带参、
// 在某测试文件里定义为无参对象宏）。调用点是否带实参由源码形态决定，
// 因此这里只按展开体判定，避免并集取到另一形态时漏判。
func (t *macroTable) isControlFlowCall(name string) bool {
	info, ok := t.info[name]
	if !ok {
		return false
	}
	return t.controlFlowBody(info.Body, make(map[string]bool))
}

// isLambdaTailCall 判定函数式宏的展开体是否以 lambda 声明符结尾，
// 即 `... + [=](auto&& yield)` 这类「调用后紧跟的块就是 lambda 体」的宏。
// 典型为 folly 的 GENERATOR(T)（展开为 GeneratorBuilder<T>() + [=](auto&& yield)）。
func (t *macroTable) isLambdaTailCall(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	b := strings.TrimSpace(info.Body)
	if b == "" || b[len(b)-1] != ')' {
		return false
	}
	// 从结尾回溯出 lambda 声明符 `](...)`：结尾是 ')'，向前找配对的 '('，
	// 再向前跳过空白，期望是 ']'。
	depth := 0
	open := -1
	for i := len(b) - 1; i >= 0; i-- {
		switch b[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				open = i
			}
		}
		if open >= 0 {
			break
		}
	}
	if open < 0 {
		return false
	}
	j := open - 1
	for j >= 0 && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
		j--
	}
	return j >= 0 && b[j] == ']'
}

// controlFlowWords 是展开体前导出现即说明其为控制流语句的关键字。
var controlFlowWords = map[string]bool{
	"if": true, "else": true, "while": true, "for": true, "do": true,
	"switch": true, "goto": true, "return": true, "break": true, "continue": true,
	"yield": true, "co_yield": true, "co_await": true, "co_return": true,
}

func (t *macroTable) controlFlowBody(body string, visiting map[string]bool) bool {
	b := strings.TrimSpace(body)
	if b == "" {
		return false
	}
	// 展开体直接以块开头（`#define TRY_BLOCK(...) { ... }`）：宏调用后紧跟
	// `{` 时它只是「块包装」，置空后用户块成为普通复合语句。BDE 的
	// `BSLMA_TESTALLOCATOR_EXCEPTION_TEST_BEGIN(alloc) { ... }` 即此形态，
	// 不置空会被树解析成无返回类型的伪函数（并污染其内部块 QN 前缀）。
	if b[0] == '{' {
		return true
	}
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	first := b[s:i]
	if controlFlowWords[first] {
		return true
	}
	// 展开体是另一个宏调用：递归到其展开体。
	if first != "" && !visiting[first] {
		if info, ok := t.info[first]; ok {
			visiting[first] = true
			defer delete(visiting, first)
			return t.controlFlowBody(info.Body, visiting)
		}
	}
	return false
}

// isTypeMacro 判定函数式宏展开后是否为类型（返回类型宏，如
// BOOST_ASIO_INITFN_AUTO_RESULT_TYPE → ... → typename async_result<...>::return_type）。
// expandsToIf 判定函数式宏的展开体是否以 `if` 语句开头（守卫宏）。
func (t *macroTable) expandsToIf(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	b := strings.TrimSpace(info.Body)
	if !strings.HasPrefix(b, "if") {
		return false
	}
	return len(b) == 2 || !isIdentChar(b[2])
}

func (t *macroTable) isTypeMacro(name string) bool {
	return t.typeMacroBody(name, make(map[string]bool))
}

func (t *macroTable) typeMacroBody(name string, visiting map[string]bool) bool {
	if visiting[name] {
		return false
	}
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	visiting[name] = true
	defer delete(visiting, name)
	b := strings.TrimSpace(info.Body)
	for _, p := range []string{"typename", "decltype", "declval", "auto", "struct ", "class ", "enum ", "union "} {
		if strings.HasPrefix(b, p) {
			return true
		}
	}
	// 展开体是另一个宏调用：递归到其展开体。
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	first := b[s:i]
	if first != "" && t.fn[first] {
		j := i
		for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
			j++
		}
		if j < len(b) && b[j] == '(' {
			return t.typeMacroBody(first, visiting)
		}
	}
	return false
}

// isPasteMacro 判定函数式宏是否为「名字拼接宏」（展开体含 ##）。
// 这类宏用于生成带前缀/后缀的标识符，等长置换时保留内层标识符即可。
func (t *macroTable) isPasteMacro(name string) bool {
	info, ok := t.info[name]
	return ok && info.Kind == MacroFunction && strings.Contains(info.Body, "##")
}

// isDefaultValueMacro 判定函数式宏是否为「默认实参宏」（展开体以 = 开头）。
func (t *macroTable) isDefaultValueMacro(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(info.Body), "=")
}

// isSimpleIdentifier 判断文本是否为单个合法标识符。
func isSimpleIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !ok && !(i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// isDeclLike 判定函数式宏的展开体是否为声明（而非语句/表达式），
// 用于决定带分号的独立宏调用是否可置空。按宏体传递解析。
func (t *macroTable) isDeclLike(name string) bool {
	return t.declLike(name, make(map[string]bool))
}

func (t *macroTable) declLike(name string, visiting map[string]bool) bool {
	if v, ok := t.declMemo[name]; ok {
		return v
	}
	if visiting[name] {
		return false
	}
	info, ok := t.info[name]
	if !ok {
		return false
	}
	visiting[name] = true
	v := declLikeBody(info.Body, t, visiting)
	delete(visiting, name)
	t.declMemo[name] = v
	return v
}

// declBodyKeywords 是展开体**前导**出现即说明其为声明的关键字。
// 只看前导 token：语句宏体（表达式）即使内部出现 const 等词也不应误判。
var declBodyKeywords = map[string]bool{
	"struct": true, "class": true, "union": true, "enum": true,
	"typedef": true, "using": true, "template": true, "namespace": true,
	"friend": true, "static": true, "const": true, "constexpr": true,
	"extern": true,
	// 展开体以类型关键字开头的声明（如 STRINGPIECE_BINARY_PREDICATE →
	// `bool operator<(...) const { ... }`）。按声明式宏整行置空，避免
	// 未展开的宏调用在类体内成为语法错误。
	"void": true, "bool": true, "char": true, "short": true, "int": true,
	"long": true, "float": true, "double": true, "signed": true, "unsigned": true,
	"auto": true, "size_t": true, "ssize_t": true, "wchar_t": true,
	// 访问说明符只可能出现在类声明体内（DISABLE_COPY_AND_ASSIGN 等）。
	"private": true, "public": true, "protected": true,
}

// declLikeBody 判定宏展开体是否以声明开头；展开体若是另一个宏调用则递归判定。
func declLikeBody(body string, t *macroTable, visiting map[string]bool) bool {
	b := strings.TrimSpace(body)
	if b == "" || strings.HasPrefix(b, "[[") {
		return false
	}
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	if i == s {
		return false
	}
	tok := b[s:i]
	if declBodyKeywords[tok] {
		return true
	}
	// 形如 `TypeName(args); ...`：展开体是构造器/成员函数声明
	// （如 DISABLE_COPY_AND_ASSIGN → `TypeName(const TypeName&); void operator=(...)`）。
	// 首个 token 后紧跟 `(` 且体内含顶层 `;`，与表达式语句宏（do/if/assert）区分。
	if i < len(b) && b[i] == '(' && hasTopLevelSemicolon(b) {
		return true
	}
	// 展开体是另一个宏调用：递归到其展开体。
	if t.fn[tok] {
		j := i
		for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
			j++
		}
		if j < len(b) && b[j] == '(' {
			return t.declLike(tok, visiting)
		}
	}
	return false
}

// hasTopLevelSemicolon 判断文本是否含括号/花括号/方括号深度为 0 的 `;`。
func hasTopLevelSemicolon(s string) bool {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

// blankAttributeObjectMacros 置空已知「空展开/纯属性」对象式宏的全部出现。
// 跳过预处理指令行（避免破坏 #define 宏体）。
func blankAttributeObjectMacros(out, src []byte, table *macroTable) {
	pos := 0
	inDirective := false
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		if eol < 0 {
			eol = len(src)
		} else {
			eol += pos
		}
		line := src[pos:eol]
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
				// 可见性/导出宏（API_AUI_CORE、AUI_EXPORT、ZEXPORT 等）不参与
				// 类型模型，任意位置置空均安全（`extern API_X Type v;`）。
				if isVisibilityMacro(name) {
					blankRange(out, pos+s, pos+i)
					continue
				}
				// Qt 兼容的 emit 标记（AUI 定义为 `(*this) ^`）：去掉后
				// `emit this->changed()` 恢复为普通调用表达式。
				if name == "emit" || name == "Q_EMIT" {
					// 仅作为调用前缀（`emit sig(...)`）时置空；成员名
					// （`obj.emit()`/`Cls::emit()`）必须保留。
					p := s - 1
					for p >= 0 && (line[p] == ' ' || line[p] == '\t') {
						p--
					}
					member := p >= 0 && (line[p] == '.' ||
						(line[p] == '>' && p-1 >= 0 && line[p-1] == '-') ||
						(line[p] == ':' && p-1 >= 0 && line[p-1] == ':'))
					if !member {
						blankRange(out, pos+s, pos+i)
						continue
					}
				}
				// 访问说明符宏（`#define signals public`，`signals:`）：等长改写为
				// 其展开体，保持 `public:` 语法（纯置空会留下悬空 `:`）。
				if info, ok := table.lookup(name); ok && info.Kind == MacroObject {
					switch body := strings.TrimSpace(info.Body); body {
					case "public", "private", "protected":
						j := i
						for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
							j++
						}
						if j < len(line) && line[j] == ':' {
							for off := 0; off < len(name); off++ {
								out[pos+s+off] = ' '
							}
							copy(out[pos+s:pos+i], body)
							i = j
							continue
						}
					}
				}
				if table.isAttributeObject(name) {
					// 属性对象宏被当作函数式宏使用（EABase 的 `EA_NOEXCEPT(expr)`，
					// config.h 中却是对象式空宏）：连同实参一并置空，否则残留的
					// `(expr)` 会被解析成参数列表，给函数 QN 追加伪形参。
					j := i
					for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
						j++
					}
					if open, end, ok := callSpan(line, i); ok && open == j {
						// `if MACRO(cond)` 且 MACRO 展开为 `constexpr`：
						// 实参是 `if constexpr` 的条件，只置空宏名，保留 `(cond)`。
						// 整体置空会留下没有条件的裸 `if` 与块，触发整段语法塌陷。
						if table.isConstexprKeywordMacro(name) && precededByIfKeyword(line, s) {
							blankRange(out, pos+s, pos+i)
							i = end
							continue
						}
						blankRange(out, pos+s, pos+end)
						i = end
						continue
					}
					blankRange(out, pos+s, pos+i)
					continue
				}
				// defer 宏（`#define AUI_DEFER ARaiiHelper name = [&]`）后接块：
				// 置空宏名后块成为普通复合语句，语法保持完整。
				if info, ok := table.lookup(name); ok && info.Kind == MacroObject {
					b := strings.TrimSpace(info.Body)
					if (strings.HasSuffix(b, "[&]") || strings.HasSuffix(b, "[=]")) && nextNonSpaceIs(src, pos+i, '{') {
						blankRange(out, pos+s, pos+i)
						continue
					}
				}
				// 表达式前缀宏（`#define AUI_THREADPOOL_X AThreadPool::global()*`、
				// `#define ASSERT_OK AssertOkHelper{} +`）：展开体以二元运算符
				// 结尾、且运算符前是调用/花括号，置空宏名后剩余部分仍是完整表达式。
				// 限定运算符前为 `)`/`}`，避免误伤 `#define PTR T*` 这类类型宏。
				if info, ok := table.lookup(name); ok && info.Kind == MacroObject {
					b := strings.TrimSpace(info.Body)
					if n := len(b); n >= 2 && strings.ContainsRune("+-*/%&|^", rune(b[n-1])) {
						p := n - 2
						for p >= 0 && (b[p] == ' ' || b[p] == '\t') {
							p--
						}
						if p >= 0 && (b[p] == ')' || b[p] == '}') {
							blankRange(out, pos+s, pos+i)
							continue
						}
					}
				}
				// 未知语句宏前缀（如 `ASSERT_OK obj->method()`）：本文件看不到
				// 定义时，全大写宏名后跟「标识符 + . / ->」视为语句标记，置空后
				// 成员链仍为合法表达式语句。
				if _, known := table.lookup(name); !known && isMacroLikeName(name) {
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
							blankRange(out, pos+s, pos+i)
							continue
						}
					}
				}
				// 控制流对象宏（协程宏等）仅当其后紧跟块 `{` 时置空：
				// 置空后块成为普通复合语句；若后接 `;` 则是语句宏，保留调用关系。
				if table.isControlFlowObject(name) && nextNonSpaceIs(src, pos+i, '{') {
					blankRange(out, pos+s, pos+i)
					continue
				}
				// 名字拼接宏（如 VERSIONED_NAME(x) → prefix_##x）：
				// 保留内层标识符，置空包装宏名与括号（GAP-6）。
				if table.isPasteMacro(name) {
					if open, end, ok := callSpan(line, i); ok {
						inner := strings.TrimSpace(string(line[open+1 : end-1]))
						if isSimpleIdentifier(inner) {
							blankRange(out, pos+s, pos+open+1)
							blankRange(out, pos+end-1, pos+end)
							i = end
						}
					} else if open, end, ok := callSpanAcross(src, pos+i); ok {
						// 跨行宏调用：`UPB_PRIVATE(\n  name)(...)`。逐物理行扫描
						// 找不到右括号，需在整段源码上配对。
						inner := strings.TrimSpace(string(src[open+1 : end-1]))
						if isSimpleIdentifier(inner) {
							blankRange(out, pos+s, open+1)
							blankRange(out, end-1, end)
							i = len(line)
						}
					}
					continue
				}
				// 默认实参宏（如 DEFAULT_COMPLETION_TOKEN(e) → = typename ...::type()）：
				// 连同前导 `=` 一起置空，避免留下悬空默认值（GAP-12）。
				if table.isDefaultValueMacro(name) {
					if _, end, ok := callSpan(line, i); ok {
						from := s
						k := s - 1
						for k >= 0 && (line[k] == ' ' || line[k] == '\t') {
							k--
						}
						if k >= 0 && line[k] == '=' {
							from = k
						}
						blankRange(out, pos+from, pos+end)
						i = end
					}
					continue
				}
				// 类型宏作函数式转换 `TYPE(args)(expr)`（如 REBIND_ALLOC(...)(alloc)）：
				// 置空类型宏调用后剩 `(expr)`，仍是合法表达式。
				if table.isTypeMacro(name) {
					if _, end, ok := callSpan(line, i); ok && nextNonSpaceIs(src, pos+end, '(') {
						blankRange(out, pos+s, pos+end)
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
				if table.isLambdaTailCall(name) {
					if _, end, ok := callSpan(line, i); ok && nextNonSpaceIs(src, pos+end, '{') {
						blankRange(out, pos+s, pos+end)
						copy(out[pos+s:], "[]()")
						i = end
						continue
					}
				}
				attrCall := table.isAttributeCall(name)
				cfCall := table.isControlFlowCall(name)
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
						if kw := table.conditionKeyword(name); kw != "" && end > 0 &&
							strings.TrimSpace(string(line[j+1:end-1])) != "" {
							blankRange(out, pos+s, pos+i)
							copy(out[pos+s:pos+i], kw)
							i = end
							continue
						}
						// 空展开的函数式宏既可能是属性宏，也可能是「编译掉调用」的
						// 占位宏（`#define setBinaryMode(X,Y)`）。若调用后直接跟块，
						// 它是同名函数定义（宏定义处于另一条件分支、当前位置未生效），
						// 不能置空，否则函数名与参数丢失、只剩无体名函数。
						followBlock := end > 0 && nextNonSpaceIs(src, pos+end, '{')
						// 后缀属性宏（`f(args) EA_NOEXCEPT_IF(pred) { body }`）：
						// 宏名前是函数参数列表的 `)`，说明它是声明后缀而非同名函数
						// 定义，即便后面跟块也应置空。
						p := s - 1
						for p >= 0 && (line[p] == ' ' || line[p] == '\t') {
							p--
						}
						suffixAttr := attrCall && p >= 0 && line[p] == ')'
						if end > 0 && ((attrCall && (!followBlock || suffixAttr)) || (cfCall && followBlock)) {
							blankRange(out, pos+s, pos+end)
							i = end
						} else if end < 0 && attrCall {
							// 跨行属性宏调用：`CASABLANCA_DEPRECATED("..." \n "...")`
							// 的右括号在后续物理行，逐行配对找不到结尾。按整段源码
							// 配平括号后整段置空，避免属性宏残留在类型/声明前劈裂
							// 语法（如整个 class 退化成 ERROR）。
							if _, aend, ok := callSpanAcross(src, pos+i); ok && !nextNonSpaceIs(src, aend, '{') {
								blankRange(out, pos+s, aend)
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
var builtinTypeWords = map[string]bool{
	"void": true, "bool": true, "char": true, "short": true, "int": true,
	"long": true, "float": true, "double": true, "signed": true, "unsigned": true,
	"wchar_t": true, "char8_t": true, "char16_t": true, "char32_t": true,
	"size_t": true, "ssize_t": true, "auto": true,
}

// declQualifierWords 是函数声明前的限定符关键字。
var declQualifierWords = map[string]bool{
	"static": true, "inline": true, "virtual": true, "constexpr": true,
	"explicit": true, "friend": true, "extern": true, "consteval": true,
	"constinit": true,
}

// blankLeadingObjectMacros 置空行首连续的对象式宏，前提是其后紧跟
// 内置类型关键字或 `X::` 限定类型（说明这些宏是可见性/属性注解）。
//
// 例：`GTEST_NO_INLINE_ GTEST_NO_TAIL_CALL_ std::string` → 两个宏置空。
func blankLeadingObjectMacros(out, src []byte, pos, eol int, table *macroTable) {
	i := pos
	for i < eol && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= eol || src[i] == '#' {
		return
	}
	var spans [][2]int
	for {
		j := i
		for j < eol && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		s := j
		for j < eol && isIdentChar(src[j]) {
			j++
		}
		if j == s {
			break
		}
		name := string(src[s:j])
		// 宏可能定义在其它头文件（如 gtest-port.h），本文件看不到 #define，
		// 故对「全大写且含下划线」的宏名同样接受。
		if !table.isObject(name) {
			break
		}
		// 已知且展开体非空/非属性的对象宏是真实类型/值宏（如
		// `#define __int64 long long`），不能当作行首可见性宏置空，
		// 否则返回类型被抹掉（`__int64 Timer::GetTime()` → 缺 return_type）。
		if _, known := table.lookup(name); known && !table.isAttributeObject(name) {
			break
		}
		spans = append(spans, [2]int{s, j})
		i = j
	}
	if len(spans) == 0 {
		return
	}
	j := i
	for j < eol && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	s := j
	for j < eol && isIdentChar(src[j]) {
		j++
	}
	next := string(src[s:j])
	qualified := j+1 < eol && src[j] == ':' && src[j+1] == ':'
	// 宏后立即是 `A::B(`（限定声明符，且没有额外类型 token）：更可能是
	// 「未知返回类型 + 类外定义」——`ULONG_PTR WinIoCompletionPort::nextKey()`，
	// 而不是属性宏。置空会把它误判成构造器定义并丢失返回类型。
	if qualified {
		k := j + 2
		for k < eol && (src[k] == ' ' || src[k] == '\t') {
			k++
		}
		s2 := k
		for k < eol && isIdentChar(src[k]) {
			k++
		}
		k2 := k
		for k2 < eol && (src[k2] == ' ' || src[k2] == '\t') {
			k2++
		}
		if k > s2 && k2 < eol && src[k2] == '(' {
			return
		}
	}
	// 自定义类型返回类型：`GTEST_API_ AssertionResult AssertionSuccess(...)`、
	// `PUGI__FN xml_memory_page* compact_get_page(...)`、
	// `PUGI__FN xml_attribute xml_node::append_attribute(...)`。
	// 判据：宏之后形如「类型 + 声明符(」。
	if !builtinTypeWords[next] && !qualified && !looksLikeDeclarator(src[:eol], s) {
		return
	}
	for _, sp := range spans {
		blankRange(out, sp[0], sp[1])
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

// blankTrailingMacroAfterParen 置空函数声明符 `)` 之后的尾随对象式宏。
//
// 例：`PUGI__FN void f() PUGIXML_NOEXCEPT {` → 置空 PUGIXML_NOEXCEPT。
// 未展开时 tree-sitter 会把尾随宏当作声明符的一部分，导致整个函数定义失配。
// 仅当宏后紧跟 `{` / `;` / 行尾时处理。
func blankTrailingMacroAfterParen(out, src []byte, pos, eol int, table *macroTable) {
	line := src[pos:eol]
	// 找到最后一个 `)`（声明符结束），其后只允许空白 + 宏 + 空白 + `{`/`;`/行尾。
	close := bytes.LastIndexByte(line, ')')
	if close < 0 {
		return
	}
	i := close + 1
	for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '\r') {
		i++
	}
	s := i
	for i < len(line) && isIdentChar(line[i]) {
		i++
	}
	if i == s {
		return
	}
	name := string(line[s:i])
	if !table.isObject(name) {
		return
	}
	j := i
	for j < len(line) && (line[j] == ' ' || line[j] == '\t' || line[j] == '\r') {
		j++
	}
	if j < len(line) && line[j] != '{' && line[j] != ';' {
		return
	}
	// `size_t pg = (size_t) u_vm_page_sz;`：`)` 之前有顶层赋值号说明这是
	// 表达式（cast 后接宏），不是声明符尾部，不能把宏当属性置空。
	if hasTopLevelAssign(line, 0, close) {
		return
	}
	blankRange(out, pos+s, pos+i)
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
func blankObjectMacroBeforeOperator(out, src []byte, pos, eol int, table *macroTable) {
	line := src[pos:eol]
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
	if !table.isObject(name) {
		return
	}
	// 项目级宏并集里可能存在真实类型/值宏（如 sqlite3.c 的
	// `#define float sqlite_int64`），它们不是属性宏，不能置空——
	// 否则 `float operator()(...)` 的返回类型被抹掉。
	if _, known := table.lookup(name); known && !table.isAttributeObject(name) {
		return
	}
	blankRange(out, pos+j, pos+end)
}

// blankQualifiedFunctionMacro 置空「限定符 + 函数式宏」的返回类型宏。
//
// 例：`static GTEST_ADD_REF_(GTEST_TUPLE_ELEMENT_(0, Tuple))`
//
//	→ `static`（宏及其实参置空），下一行的 `Field(...)` 恢复正常解析。
func blankQualifiedFunctionMacro(out, src []byte, pos, eol int, table *macroTable) {
	i := pos
	for i < eol && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= eol || src[i] == '#' {
		return
	}
	s := i
	for i < eol && isIdentChar(src[i]) {
		i++
	}
	if !declQualifierWords[string(src[s:i])] {
		return
	}
	for i < eol && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	s = i
	for i < eol && isIdentChar(src[i]) {
		i++
	}
	name := string(src[s:i])
	// 只接受形如返回类型宏的全大写名（GTEST_ADD_REF_ 等）。混合大小写的
	// 函数式宏可能是与构造函数同名的守卫宏（如 `#define MutexLockGuard(x)`，
	// 定义在类之后，但项目级宏并集会让它在构造函数处可见），把
	// `explicit MutexLockGuard(...)` 误当返回类型宏会抹掉构造函数声明符。
	if !isMacroLikeName(name) {
		return
	}
	for i < eol && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= eol || src[i] != '(' {
		return
	}
	// 匹配实参右括号，允许跨行（返回类型宏的实参常折行）。
	depth := 0
	end := -1
	for k := i; k < len(src) && k-i <= 4096; k++ {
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
		return
	}
	// 返回类型/类型宏：保留宏名作类型，仅置空实参，使后续声明符正常解析。
	// 未登记的全大写宏也按此处理（如 `static CK_LIST_HEAD(a,b)` 紧跟变量名），
	// 否则宏名连同实参被置空会使声明丢失类型、变量退化为 ERROR。
	_, knownMacro := table.lookup(name)
	if table.isTypeMacro(name) || (!knownMacro && isAllCapsName(name)) {
		k := end
		for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
			k++
		}
		if k < len(src) && isIdentChar(src[k]) {
			// 跨行且实参含类型标签（`static CK_STACK_CONTAINER(struct T, ...)`）：
			// 展开后是独立声明，保留宏名会与后续返回类型粘连，整段置空。
			if end > eol && macroArgsContainTypeTag(src, i+1, end-1) {
				blankRange(out, s, end)
				return
			}
			blankRange(out, i, end)
			return
		}
	}
	if end > eol {
		return
	}
	blankRange(out, s, end)
}

// blankStandaloneFunctionMacro 置空「整行只有一个函数式宏调用」的宏名与实参。
//
// 例（类体内）：
//
//	GTEST_DISABLE_MSC_WARNINGS_PUSH_(4180)
//
// 未展开时 tree-sitter 会把该调用当错误声明，导致类体大括号失配、后续成员
// 被吞进类内。置空后仅剩空行，语法恢复。分号与行尾注释保留。
func blankStandaloneFunctionMacro(out, src []byte, pos, eol int, table *macroTable) {
	i := pos
	for i < eol && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= eol || src[i] == '#' {
		return
	}
	s := i
	for i < eol && isIdentChar(src[i]) {
		i++
	}
	name := string(src[s:i])
	if !table.isFunction(name) && !isMacroLikeName(name) {
		return
	}
	// 宏名与左括号之间允许空白（`JUCE_DECLARE_NON_COPYABLE_WITH_LEAK_DETECTOR (X)`）。
	for i < eol && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= eol || src[i] != '(' {
		return
	}
	// 匹配实参右括号，允许跨行（宏实参常折行）。限制扫描长度避免病态输入。
	depth := 0
	end := -1
	for k := i; k < len(src) && k-i <= 4096; k++ {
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
		return
	}
	multiline := end > eol
	// 首个实参是控制流语句（`EXPECT_THROW(for (...) {...}, E)`）：未展开时
	// tree-sitter 会把 for 误当声明并吞掉后续 `}`，使外层函数体一直延到文件尾。
	// 置空宏名/左括号与首实参之后的剩余实参，保留控制流语句本身。
	if blankControlFlowMacroFirstArg(out, s, i, end) {
		return
	}
	// 返回类型宏（如 BOOST_ASIO_INITFN_AUTO_RESULT_TYPE(...) 后跟函数名）：
	// 保留宏名作返回类型，仅置空实参，使下一行的函数名正常解析（GAP-5）。
	if table.isTypeMacro(name) {
		k := end
		for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
			k++
		}
		if k < len(src) && isIdentChar(src[k]) {
			blankRange(out, i, end)
			return
		}
	}
	// 实参之后（以右括号所在行为界）：
	//   - 行尾/注释：属性/告警注解宏，置空；
	//   - 分号：声明式宏（展开为 struct/typedef/静态常量等）置空并保留分号；
	//     语句式宏（如 TEST_ASSERT_*(...)）保留，以维持调用关系。
	restEOL := bytes.IndexByte(src[end:], '\n')
	if restEOL < 0 {
		restEOL = len(src)
	} else {
		restEOL += end
	}
	j := end
	for j < restEOL && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r') {
		j++
	}
	if j < restEOL {
		isComment := src[j] == '/' && j+1 < restEOL && (src[j+1] == '/' || src[j+1] == '*')
		if !isComment && !(src[j] == ';' && table.isDeclLike(name)) {
			return
		}
	} else if multiline && !table.isDeclLike(name) {
		// 跨行且非声明式：多为返回类型宏（如 BOOST_ASIO_INITFN_AUTO_RESULT_TYPE），
		// 置空会丢失返回类型，保留。但实参里出现 struct/class/union/enum 类型标签
		// 时（`CK_STACK_CONTAINER(struct X, st, cb)`），tree-sitter 会把类型标签
		// 当作声明并吞掉后续返回类型，使下一个函数名退化为 `void`；这类宏展开后
		// 是独立声明，整段置空。
		if !macroArgsContainTypeTag(src, i+1, end-1) {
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
		for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
			k++
		}
		if k < len(src) && src[k] == ':' {
			return
		}
	}
	// 宏调用后接成员访问（`ABSL_FLAG(...)\n    .OnUpdate(...)`）：它是表达式
	// 链的一部分，不是独立声明式宏语句，置空会让 `.OnUpdate` 成为悬空 ERROR。
	k := end
	for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
		k++
	}
	if k < len(src) && (src[k] == '.' || (src[k] == '-' && k+1 < len(src) && src[k+1] == '>')) {
		return
	}
	blankRange(out, s, end)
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
func rewriteGuardMacroToIf(out, src []byte, pos, eol int, table *macroTable) {
	i := pos
	for i < eol && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= eol || src[i] == '#' {
		return
	}
	s := i
	for i < eol && isIdentChar(src[i]) {
		i++
	}
	if !table.expandsToIf(string(src[s:i])) {
		return
	}
	j := i
	for j < eol && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	if j >= eol || src[j] != '(' {
		return
	}
	blankRange(out, s, i)
	copy(out[s:], []byte("if"))
}

func blankDeclarationTypeMacroArgs(out, src []byte, pos, eol int, table *macroTable) {
	for i := pos; i < eol; {
		if !isIdentStartByte(src[i]) {
			i++
			continue
		}
		s := i
		for i < eol && isIdentChar(src[i]) {
			i++
		}
		name := string(src[s:i])
		if !isAllCapsName(name) {
			continue
		}
		// 前一个非空白字符为 `=`/`.`/`->` 时是初始化器或成员调用，不是声明类型。
		p := s - 1
		for p >= pos && (src[p] == ' ' || src[p] == '\t') {
			p--
		}
		if p >= pos && (src[p] == '=' || src[p] == '.' || src[p] == '>') {
			continue
		}
		j := i
		for j < eol && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		if j >= eol || src[j] != '(' {
			continue
		}
		close := macroMatchParen(src, j)
		if close < 0 {
			continue
		}
		k := close + 1
		for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
			k++
		}
		// 指针声明符：`LIST_HEAD(a, b) *hmap;`（宏名即类型，`*` 属于声明符）。
		if k < len(src) && src[k] == '*' {
			k++
			for k < len(src) && (src[k] == ' ' || src[k] == '\t') {
				k++
			}
		}
		if k >= len(src) || !isIdentStartByte(src[k]) {
			continue
		}
		for k < len(src) && isIdentChar(src[k]) {
			k++
		}
		for k < len(src) && (src[k] == ' ' || src[k] == '\t') {
			k++
		}
		if k >= len(src) {
			continue
		}
		switch src[k] {
		case ';', ',', '[', ')', '=':
			blankRange(out, j, close+1)
		}
	}
}

// blankTrailingAttributeMacro 置空声明符末尾的对象式属性宏。
//
// 例：`uint32_t seqno CK_CC_CACHELINE;` → `uint32_t seqno               ;`
// 未展开时 tree-sitter 会把尾随宏解析成声明的一部分并使整个成员退化为 ERROR，
// Collector 因而丢失该字段/变量。
func blankTrailingAttributeMacro(out, src []byte, pos, eol int, table *macroTable) {
	// typedef 行尾的标识符是别名（`typedef LIST_HEAD(...) TD;` 的 TD），
	// 不是属性宏；跳过以免别名被抹掉、typedef 退化为 MISSING type_identifier。
	i := pos
	for i < eol && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i+7 <= eol && string(src[i:i+7]) == "typedef" {
		return
	}
	end := eol
	for end > pos && (src[end-1] == ' ' || src[end-1] == '\t' || src[end-1] == '\r') {
		end--
	}
	for end > pos && (src[end-1] == ';' || src[end-1] == ',') {
		e := end - 2
		for e > pos && (src[e] == ' ' || src[e] == '\t') {
			e--
		}
		idEnd := e + 1
		for e >= pos && isIdentChar(src[e]) {
			e--
		}
		idStart := e + 1
		if idStart >= idEnd {
			return
		}
		name := string(src[idStart:idEnd])
		if !isAllCapsName(name) {
			return
		}
		if _, known := table.lookup(name); known && !table.isAttributeObject(name) {
			return
		}
		p := idStart - 1
		for p >= pos && (src[p] == ' ' || src[p] == '\t') {
			p--
		}
		// 前一个 token 必须是已完成的声明符（标识符 / 数组 `]` / 函数 `)`）。
		// 不能接受 `*`：`typedef int *PTI3;` 里的全大写别名不是属性宏。
		if p < pos || !(isIdentChar(src[p]) || src[p] == ']' || src[p] == ')') {
			return
		}
		// `return __FUNCTION__;` 这类语句尾不是声明，前一个词是语句关键字。
		q := p
		for q >= pos && isIdentChar(src[q]) {
			q--
		}
		if statementKeyword[string(src[q+1:p+1])] {
			return
		}
		// 前一个 token 是 `)` 时，若它闭合的是全大写宏调用，紧随其后的标识符
		// 是声明名/别名（`typedef LIST_HEAD(, T) TD;` 的 TD），不是属性宏。
		if src[p] == ')' {
			depth := 0
			r := p
			for ; r >= pos; r-- {
				if src[r] == ')' {
					depth++
				} else if src[r] == '(' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			if r > pos {
				e := r - 1
				for e >= pos && (src[e] == ' ' || src[e] == '\t') {
					e--
				}
				w := e + 1
				for e >= pos && isIdentChar(src[e]) {
					e--
				}
				if w > e+1 && isAllCapsName(string(src[e+1:w])) {
					return
				}
			}
		}
		blankRange(out, idStart, idEnd)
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
func blankInitializerMacroCall(out, src []byte, pos, eol int, table *macroTable) {
	for i := pos; i < eol; i++ {
		if src[i] != '=' {
			continue
		}
		j := i + 1
		for j < eol && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		s := j
		for j < eol && isIdentChar(src[j]) {
			j++
		}
		name := string(src[s:j])
		if !isAllCapsName(name) {
			continue
		}
		if _, known := table.lookup(name); known && !table.isAttributeObject(name) {
			continue
		}
		k := j
		for k < eol && (src[k] == ' ' || src[k] == '\t') {
			k++
		}
		if k >= eol || src[k] != '(' {
			continue
		}
		close := macroMatchParen(src, k)
		if close < 0 {
			continue
		}
		t := close + 1
		for t < len(src) && (src[t] == ' ' || src[t] == '\t' || src[t] == '\r') {
			t++
		}
		if t < len(src) && src[t] != '\n' && src[t] != ';' && src[t] != ',' {
			continue
		}
		blankRange(out, s, close+1)
		out[s] = '0'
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
var testMacroNames = map[string]bool{
	"TEST": true, "TEST_F": true, "TEST_P": true,
	"TYPED_TEST": true, "TYPED_TEST_P": true,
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
		repl := synthTestFuncDecl(name, string(src[open+1:end-1]), end-start)
		if repl == "" {
			pos = eol + 1
			continue
		}
		copy(out[start:end], repl)
		// 保留原区间内的换行（含落在合成声明内部的换行，移到声明之后），
		// 避免投影合并行影响 `//` 注释与行结构。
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
func blankStandaloneMacros(out, src []byte, table *macroTable) {
	var occs []standaloneMacroOcc
	pos := 0
	inDirective := false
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
		if name := standaloneMacroName(line); name != "" && (table.obj[name] || table.fn[name]) {
			info, ok := table.lookup(name)
			if ok && info.Kind == MacroFunction {
				pos = eol + 1
				continue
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
			blankRange(out, o.pos, o.pos+len(o.name))
			continue
		}
		switch replace[i] {
		case ShapeNamespaceOpen:
			// 未配对的开宏必须补回一个块，否则字面 `}` 会悬空。
			if len(o.name) >= len("namespace{") {
				writeToken(out, o.pos, len(o.name), "namespace{")
			} else {
				writeToken(out, o.pos, len(o.name), "{")
			}
		case ShapeBraceOpen:
			writeToken(out, o.pos, len(o.name), "{")
		case ShapeBraceClose:
			writeToken(out, o.pos, len(o.name), "}")
		default:
			blankRange(out, o.pos, o.pos+len(o.name))
		}
	}
}

// writeToken 在 [pos, pos+width) 内写入等长 token（先置空，再复制，超出截断）。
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
func normalizeProtoMacros(src []byte) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	for _, idx := range findProtoMacroIndices(src) {
		// idx: [fullStart, fullEnd, g1s,g1e, g2s,g2e, g3s,g3e, g4s,g4e, g5s,g5e]
		if len(idx) < 12 {
			continue
		}
		g2s, g3s, g3e := idx[4], idx[6], idx[7]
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
