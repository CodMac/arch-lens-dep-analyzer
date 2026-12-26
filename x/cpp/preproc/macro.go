// Package preproc 的宏归一化按「对象 + 规则」组织（等长改写，不展开宏）：
//
//	NormalizeMacrosWith
//	└─ normalizeTypeMacros              // 顶层管线
//	   ├─ normalizeDefineComments       // 宏定义行注释
//	   ├─ typeMacroBefore/AfterRe       // 类型注解宏（struct MACRO Name）
//	   ├─ normalizeProtoMacros / CX     // 返回类型宏、C++/CX 关键字
//	   ├─ normalizeTypeNameFunctionMacros
//	   ├─ normalizeStatementMacros
//	   │   ├─ 语言形态修正              // syntax_fixups.go（非宏）
//	   │   ├─ fileNormalizers           // rules_file.go：属性宏、独立行宏
//	   │   └─ lineNormalizers           // rules_line.go：逐行规则注册表
//	   └─ normalizeTestMacros
//
// 三个共享对象：
//   - Catalog（catalog.go）：宏名/种类/展开体角色判定，取代各规则各自维护的集合；
//   - Document（document.go）：src 只读、out 等长可写，规则统一经 Blank/Rewrite 写入；
//   - blankLineCtx：行级上下文，一次定位 pos/eol，规则按注册顺序执行。
//
// 规则顺序即语义：同一行可能被多条规则处理，注册表位置就是执行顺序。
package preproc

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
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
	out, _, _ := NormalizeMacrosWithAnns(src, macros, global)
	return out
}

// NormalizeMacrosWithAnns 与 NormalizeMacrosWith 相同，并返回归一化记录：
// 类型注解宏记录与合成标识符（后者在原文中不存在，Collector 需按 span 采用）。
func NormalizeMacrosWithAnns(src []byte, macros, global map[string]MacroInfo) ([]byte, []MacroAnn, []SyntheticIdent) {
	p := &normalizePipeline{src: src, macros: macros, global: global}
	out, anns := p.run()
	return out, anns, p.synthetic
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
	p := &normalizePipeline{src: src, macros: macros, global: global}
	return p.run()
}

// normalizePipeline 是归一化顶层管线对象：持有原始源码、宏表与归一化记录，
// 按固定阶段顺序推进。阶段顺序即语义，新增阶段只在此处登记。
type normalizePipeline struct {
	src       []byte
	macros    map[string]MacroInfo
	global    map[string]MacroInfo
	anns      []MacroAnn
	synthetic []SyntheticIdent
}

func (p *normalizePipeline) run() ([]byte, []MacroAnn) {
	// `#define X /* nothing */` 的注释会让 tree-sitter 把后续若干行吞进
	// preproc_arg（宏体只含注释时尤其明显），连带丢掉下一条声明的返回类型。
	// 等长置空 #define 行上的注释，使宏体恢复为空。
	out := normalizeInlineAsmStatements(p.src)
	out = normalizeEmscriptenMacros(out, p.src, func(id SyntheticIdent) {
		p.synthetic = append(p.synthetic, id)
	})
	// 类型表达式（typeof/__uuidof）与语句级内置语法（CUDA 启动、GNU case 范围）
	// 不是宏但 tree-sitter-cpp 不识别；先于属性置空处理，避免被属性区间覆盖。
	out = replaceBuiltinTypeExpressions(out, p.src)
	out = blankCudaKernelLaunch(out, p.src)
	out = normalizeCaseRanges(out, p.src)
	out = blankBuiltinAnnotations(out)
	out = blankDirectiveComments(out)
	out = blankMacroDefineVariadicParams(out)
	out = normalizeDefineComments(out)
	out = blankCallingConventionMacros(out, p.macros, p.global)
	out = blankResolvedAttributeMacros(out, p.macros, p.global)
	out = p.applyTypeMacros(out)
	out = normalizeProtoMacros(out, p.macros, p.global)
	out = normalizeCXKeywords(out)
	out = normalizeTypeNameFunctionMacros(out, p.macros, p.global)
	out = normalizeFunctionNamePlaceholderMacros(out, p.macros, p.global, func(id SyntheticIdent) {
		p.synthetic = append(p.synthetic, id)
	})
	out = normalizeDeclarationMacroDefs(out, p.src, p.macros, p.global, func(id SyntheticIdent) {
		p.synthetic = append(p.synthetic, id)
	})
	out = normalizeStatementMacros(out, p.macros, p.global)
	out = blankStatementMacroPrefixes(out, p.macros, p.global)
	out = blankAttributeMacroBeforeTypeKeyword(out, p.macros, p.global)
	out = replaceTypeArgMacroCalls(out, p.macros, p.global)
	out = repairTypedefMacroOnly(out, p.src, p.macros, p.global, func(id SyntheticIdent) {
		p.synthetic = append(p.synthetic, id)
	})
	out = normalizeTestMacros(out, p.src)
	out = removeDanglingInitializerCommas(out)
	return out, p.anns
}

// applyTypeMacros 处理两种声明位置：`struct MACRO Name` / `struct Name MACRO`。
// 命中的宏记录到 MacroAnns，供 Collector 还原真实类型名。
func (p *normalizePipeline) applyTypeMacros(out []byte) []byte {
	out = replaceTypeMacroLines(out, typeMacroBeforeRe, func(m []byte, sub [][]byte) []byte {
		p.anns = append(p.anns, MacroAnn{Macro: string(sub[2]), Type: string(sub[4])})
		return rebuildWithBlanked(m, sub, 2)
	})
	out = replaceTypeMacroLines(out, typeMacroAfterRe, func(m []byte, sub [][]byte) []byte {
		// `enum class E {` / `enum struct COLOR {` 会被该正则误判为
		// 「类型名 + 宏」：group2 是 `class`/`struct` 关键字，group4 才是枚举名。
		// 关键字不是类型名，枚举名也不是宏，必须跳过，否则全大写枚举名被置空。
		if helper.IsTypeKeyword(string(sub[2])) {
			return m
		}
		p.anns = append(p.anns, MacroAnn{Macro: string(sub[4]), Type: string(sub[2])})
		return rebuildWithBlanked(m, sub, 4)
	})
	return out
}

// typeNameFunctionMacroRe 匹配「函数式宏直接充当类型名」的声明：
// `class GTEST_1_TUPLE_(T) {`。tree-sitter 会把 `GTEST_1_TUPLE_(T)` 解析成
// 函数式调用，导致类型名丢失/类体失配。
//
// 宏名允许小写：`class test_class_(foo)` 的类名由实参提供（展开体含
// `class <参数>`），而 `class GTEST_1_TUPLE_(T)` 的宏名本身就是类名
// （展开体不含类型关键字头），两者按展开体形态区分。
var typeNameFunctionMacroRe = regexp.MustCompile(`(?m)^([ \t]*(?:class|struct|union|enum)[ \t]+)([A-Za-z_][A-Za-z0-9_]*)\(`)

// functionPlaceholderRe 识别「展开体自带函数声明」的宏（`test_method_(name)`
// 展开为属性定义 + `void name()`）。此类宏用在函数声明符位置时，宏名与实参
// 一起承担真正的函数名，未展开会让 tree-sitter 把宏调用当成函数名而报 ERROR。
var functionPlaceholderRe = regexp.MustCompile(`\bvoid[ \t]+[A-Za-z_][A-Za-z0-9_]*[ \t]*\([^)]*\)`)

// paramPackSpaceRe 匹配 `typename ...args` / `args_t&& ... args` 中
// 类型与 `...` 之间的空白。tree-sitter-cpp 只接受紧邻形态（`typename...args`、
// `args_t&&... args`），中间有空格会把整条声明判为 ERROR。
var paramPackSpaceRe = regexp.MustCompile(`(?:typename|&&|\*|&)([ \t]+)(\.\.\.)`)

// lambdaBareMutableRe 匹配省略参数列表的 lambda：`[x] mutable { ... }`。
// tree-sitter-cpp 需要显式 `()`，改为 `[x] ()       { ... }`（等长，语义不变）。
var lambdaBareMutableRe = regexp.MustCompile(`(\][ \t]+)(mutable)([ \t]*\{)`)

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
func normalizeTypeNameFunctionMacros(src []byte, macros, global map[string]MacroInfo) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	cat := newCatalog(src, macros, global)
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
		// 类名占位宏：`class TEST_CLASS(foo)` 的展开体含 `class <参数>`，
		// 类名由实参提供。保留实参标识符、置空宏名与括号，恢复为 `class foo`。
		// 与「宏名即类名」的 GTEST_1_TUPLE_（展开体无类型关键字头）区分。
		macroName := string(src[nameStart:open])
		arg := strings.TrimSpace(string(src[open+1 : end-1]))
		if info, ok := cat.lookup(macroName); ok && info.Kind == MacroFunction &&
			isSimpleIdentifier(arg) && bodyHasTypeKeywordPlaceholder(info.Body) {
			blankRange(out, nameStart, open+1)
			blankRange(out, end-1, end)
		} else if k < len(src) && isIdentStartByte(src[k]) {
			blankRange(out, nameStart, end)
		} else {
			blankRange(out, open, end)
		}
		pos = next
	}
	return out
}

// bodyHasTypeKeywordPlaceholder 判断宏展开体是否包含「类型关键字 + 标识符」
// 的类头形态（`class class_name : public base_class`）。这是「类名占位宏」
// 的特征；`GTEST_1_TUPLE_` 这类「宏名即类名」的展开体（`tuple<T##0>`）不含此形态。
func bodyHasTypeKeywordPlaceholder(body string) bool {
	b := body
	for i := 0; i < len(b); i++ {
		if !isIdentStartByte(b[i]) {
			continue
		}
		s := i
		for i < len(b) && isIdentChar(b[i]) {
			i++
		}
		switch b[s:i] {
		case "class", "struct", "enum", "union":
			j := i
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
				j++
			}
			if j < len(b) && isIdentStartByte(b[j]) {
				return true
			}
		}
	}
	return false
}

// normalizeParamPackSpacing 置空参数包 `...` 前的空白，使
// `typename ...args_t` / `args_t&& ... args` 成为 tree-sitter-cpp 接受的紧邻形态。
func normalizeParamPackSpacing(src []byte) []byte {
	out := append([]byte(nil), src...)
	for _, loc := range paramPackSpaceRe.FindAllSubmatchIndex(src, -1) {
		// 等长把 ` ...` 左移为 `... `：tree-sitter 不接受类型与 `...` 之间的
		// 空白，但接受 `...` 之后的空白。
		blankRange(out, loc[2], loc[5])
		copy(out[loc[2]:], "...")
	}
	return out
}

// normalizeBareMutableLambda 把省略参数列表的 lambda `[x] mutable {`
// 等长改写为 `[x] ()        {`（补 `()`，`mutable` 置空）。
func normalizeBareMutableLambda(src []byte) []byte {
	out := append([]byte(nil), src...)
	for _, loc := range lambdaBareMutableRe.FindAllSubmatchIndex(src, -1) {
		if loc[4] < 0 {
			continue
		}
		blankRange(out, loc[4], loc[5])
		copy(out[loc[4]:], "()")
	}
	return out
}

// normalizeFunctionNamePlaceholderMacros 处理「函数声明符位置的宏名占位」：
// `auto test_method_(foo) {` 的宏展开体自带 `void foo()`，宏调用整体是函数名。
// 等长改写为 `foo()`（保留其前的返回类型），使函数体恢复为普通函数定义。
// 仅接受「已索引函数宏 + 单简单标识符实参 + 调用后紧跟 `{`」。
//
// 该改写把实参搬到宏名原位置，属于「非空白改写」：AST 中函数名节点的字节区间
// 在原文里对应宏调用片段（如 `test_method_(test`），Collector 按区间取文本会得到
// 垃圾。故通过 onSynth 上报改写区间，由解析层用归一化文本覆盖原文对应区间。
func normalizeFunctionNamePlaceholderMacros(src []byte, macros, global map[string]MacroInfo, onSynth func(SyntheticIdent)) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	cat := newCatalog(src, macros, global)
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
			info, ok := cat.lookup(name)
			if !ok || info.Kind != MacroFunction || !functionPlaceholderRe.MatchString(info.Body) {
				continue
			}
			j := i
			for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			if j >= len(line) || line[j] != '(' {
				continue
			}
			depth, close := 0, -1
			for t := j; t < len(line); t++ {
				switch line[t] {
				case '(':
					depth++
				case ')':
					depth--
					if depth == 0 {
						close = t
					}
				}
				if close >= 0 {
					break
				}
			}
			if close < 0 {
				continue
			}
			arg := strings.TrimSpace(string(line[j+1 : close]))
			if !isSimpleIdentifier(arg) {
				continue
			}
			k := close + 1
			for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
				k++
			}
			if k >= len(line) || line[k] != '{' {
				continue
			}
			// 等长改写：[宏名( 实参 )] → [实参 ( )    ...]。
			for t := pos + s; t < pos+close+1; t++ {
				out[t] = ' '
			}
			copy(out[pos+s:], arg+"()")
			if onSynth != nil {
				onSynth(SyntheticIdent{Start: pos + s, End: pos + close + 1, Name: arg})
			}
			i = close + 1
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
	cat := newCatalog(src, macros, global)
	// 即便本文件没有 #define，注解宏也可能定义在被包含的头文件中，
	// 故仍需逐行做「宏名形态」兜底（见 isMacroLikeName）。
	doc := newDocument(src)

	// 语言形态修正（与宏无关）：匿名枚举底层类型、tree-sitter 不接受的
	// 关键字/声明形态、模板形参语法。保持在这些规则之前执行。
	normalizeAnonymousEnumBase(doc.out, doc.src)
	normalizeSyntaxKeywords(doc.out, doc.src)
	normalizeExternTemplate(doc.out, doc.src)
	normalizeConstevalIf(doc.out, doc.src)
	normalizeControlKeywordMacros(doc.out, doc.src)
	normalizeTypenameFunctionalCast(doc.out, doc.src)
	normalizeClassRequiresClauses(doc.out, doc.src)
	normalizeTemplateParamSyntax(doc.out, doc.src)
	doc.out = normalizeParamPackSpacing(doc.out)
	doc.out = normalizeBareMutableLambda(doc.out)

	// 文件级规则：按注册顺序执行（属性宏 → 独立行宏）。
	for _, r := range fileNormalizers {
		r.run(doc, cat)
	}

	// 行级规则：每行构造一个上下文，规则按注册顺序执行。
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
		ctx := &blankLineCtx{Document: doc, pos: pos, eol: eol, cat: cat}
		for _, r := range lineNormalizers {
			r.run(ctx)
		}
		pos = eol + 1
	}
	return doc.out
}

// fileRule 是文件级归一化规则对象。Name 仅用于调试/文档；run 共享同一
// Document（src/out）与 Catalog。
type fileRule struct {
	name string
	run  func(*Document, *Catalog)
}

// lineRule 是行级归一化规则对象。规则只能看到当前行上下文，
// 但共享整文件 Document 与 Catalog。
type lineRule struct {
	name string
	run  func(*blankLineCtx)
}

// fileNormalizers 的文件级规则顺序即语义：属性宏必须先于独立行宏，
// 否则后者可能把已被属性规则处理过的行再次当作宏语句。
var fileNormalizers = []fileRule{
	{"attribute-object", blankAttributeObjectMacros},
	{"standalone-macros", blankStandaloneMacros},
}

// lineNormalizers 的行内规则顺序即语义：
// 行首属性 → 行首宏分派（限定符返回类型 → 守卫宏 → 独立语句宏）→
// operator 前缀 → 声明符尾随宏 → 声明类型宏 → 声明符属性 → 初始化器构造宏。
// 行首三条规则以首 token 互斥，合并为一次扫描并按优先级分派。
var lineNormalizers = []lineRule{
	{"leading-object", (*blankLineCtx).blankLeadingObjectMacros},
	{"leading-macros", (*blankLineCtx).blankLeadingMacros},
	{"operator-prefix", (*blankLineCtx).blankObjectMacroBeforeOperator},
	{"trailing-after-paren", (*blankLineCtx).blankTrailingMacroAfterParen},
	{"declaration-type", (*blankLineCtx).blankDeclarationTypeMacroArgs},
	{"trailing-attribute", (*blankLineCtx).blankTrailingAttributeMacro},
	{"initializer-call", (*blankLineCtx).blankInitializerMacroCall},
}

// anonEnumBaseRe 匹配匿名枚举的底层类型：`enum : TYPE` / `enum : ns::TYPE`。
// 仅当 `enum` 后直接是 `:`（中间只有空白）时才是匿名枚举；`enum class E : T`
// 的名字在冒号之前，不会命中。
func hasWordAt(src []byte, i int, word string) bool {
	if i < 0 || i+len(word) > len(src) || string(src[i:i+len(word)]) != word {
		return false
	}
	return i+len(word) == len(src) || !isIdentChar(src[i+len(word)])
}

// firstNonSpace 返回行内第一个非空白字符下标。
