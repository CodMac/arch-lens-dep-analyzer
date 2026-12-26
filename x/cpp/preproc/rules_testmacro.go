package preproc

import (
	"bytes"
	"strings"
)

// testMacroNames 是「宏调用后紧跟函数体 {」的测试框架宏。
// 未展开时 TEST(a,b) { ... } 的 body 会成为文件级 compound_statement，
// 内部 lambda/局部变量失去容器（QN 退化为裸 lambda$N / block$N）。
var testMacroNames = map[string]bool{
	"TEST": true, "TEST_F": true, "TEST_P": true,
	"TYPED_TEST": true, "TYPED_TEST_P": true,
	// Boost.Test：宏体来自外部 boost 头（不在项目文件集内），无法靠宏体合成，
	// 按已知测试宏名处理。首个实参是测试名/套件名。
	"BOOST_AUTO_TEST_CASE": true, "BOOST_AUTO_TEST_SUITE": true,
	"BOOST_FIXTURE_TEST_CASE": true,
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
