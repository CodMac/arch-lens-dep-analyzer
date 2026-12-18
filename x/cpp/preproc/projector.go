// Package preproc 实现 C/C++ 源码的「条件编译投影」：
// 在交给语法分析器之前，把每组 #if/#ifdef/#ifndef/#elif/#else 中未被选中的分支
// 按字节替换为空格（保持文件长度与行列号不变），使 tree-sitter 只看到一条
// 语法完整的分支，避免「预处理分支劈裂语法结构」导致的 root-level ERROR。
//
// 设计要点：
//   - 投影结果与输入**等长**，因此 Location（行列号）无需任何映射；
//   - 指令行本身也置空格，避免 # token 进入 AST；
//   - 未选中分支中的 #include/#define/#undef/#pragma 默认保留（可关闭），
//     以保证 IMPORT 关系不因投影而丢失；
//   - #if 0 组整组丢弃（含全部 #elif/#else 与其中的 include）。
package preproc

import (
	"bytes"
	"regexp"
)

// Pass 指定分支选择策略。两遍投影（First + Last）可互补符号集。
type Pass int

const (
	// PassFirst 每组选第一个括号平衡的分支（默认）。
	PassFirst Pass = iota
	// PassLast 每组选最后一个括号平衡的分支（用于分支回补）。
	PassLast
)

// Options 控制投影行为。
type Options struct {
	// Pass 分支选择策略。
	Pass Pass
	// Branch 指定统一的「分支序号」（1 起）。>0 时优先于 Pass：
	// 每组尽量选第 Branch 个分支，组内分支不足时回退到 Pass 策略。
	// 用于分支回补：依次取 1,2,3,... 覆盖 #if/#elif/#else 全部分支。
	// 零值表示按 Pass 策略（保持 Options{} 字面量的既有语义）。
	Branch int
	// GroupStart / GroupBranch 逐组覆盖：仅对起始字节为 GroupStart 的组选第
	// GroupBranch 个分支，其余组仍按 Pass 策略。用于分支回补时逐组覆盖，
	// 避免统一 Branch 把外层组切到另一分支后遮蔽内层组的候选分支。
	GroupStart  int
	GroupBranch int
	// KeepIncludes 为 true 时保留未选中分支中的 #include/#define/#undef/#pragma 行。
	// 默认 true：保证 IMPORT 关系完整。
	KeepIncludes bool
	// Macros 是当前文件翻译单元可见的宏表（跨文件预扫产物）。
	// 为 nil 时仅使用单文件启发式识别宏。
	Macros map[string]MacroInfo
	// GlobalMacros 是项目级宏并集兜底：头文件作为片段被包含时，自身可能不
	// include 定义宏的头，单文件 TU 会漏掉这些宏。
	GlobalMacros map[string]MacroInfo
}

// DefaultOptions 返回默认选项：首分支 + 保留 include。
func DefaultOptions() Options {
	return Options{Pass: PassFirst, KeepIncludes: true}
}

// Region 描述一个「被选中」的条件分支体区间（半开区间 [Start, End)）。
// 用于给元素回填 cpp.condition：元素起始字节落在哪个 Region 内，就属于哪个分支。
type Region struct {
	Start int
	End   int
	Label string // 例如 "#ifdef _WIN32" / "#else" / "#elif defined(X)"
	Depth int    // 嵌套深度，0 为最外层
	// Dead 标记 #if 0 死区：该区间内的代码永远不会被编译。
	// Collector/Extractor 据此跳过死区内的元素与关系。
	Dead bool
}

// MacroAnn 记录一次「类型注解宏归一化」。
type MacroAnn struct {
	Macro string // 被置空的宏名，如 "GTEST_API_"
	Type  string // 类型名，如 "Test"
	Pos   int    // 宏 token 的起始字节
}

// Result 是投影产物。
type Result struct {
	// Source 投影后的源码，长度与输入完全一致。
	Source []byte
	// Regions 被选中的分支体区间（按 Start 升序）。
	Regions []Region
	// Dropped 被丢弃的分支体区间（用于诊断/分支回补）。
	Dropped []Region
	// Dead #if 0 死区区间（整组丢弃，永不参与编译）。
	Dead []Region
	// MacroAnns 类型注解宏归一化记录。
	MacroAnns []MacroAnn
}

// directiveRe 匹配行首的条件编译指令。
var directiveRe = regexp.MustCompile(`^[ \t]*#[ \t]*(ifdef|ifndef|if|elif|else|endif)\b`)

// keepRe 匹配在未选中分支中仍保留的指令。
var keepRe = regexp.MustCompile(`^[ \t]*#[ \t]*(include|define|undef|pragma)\b`)

// ifZeroRe 匹配语义上恒假的 #if 条件。
var ifZeroRe = regexp.MustCompile(`^#[ 	]*if[ 	]+\(?[ 	]*0[ 	]*\)?[ 	]*(?://.*|/\*.*\*/)?[ 	]*$`)

// pragmaRe 匹配行首的 #pragma 指令行（含 `# pragma` 写法）。
var pragmaRe = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*pragma\b[^\n]*`)

// BlankPragmaLines 把 #pragma 指令行按字节置空格（保留换行），返回等长新切片。
// #pragma 不定义符号，但当它出现在函数参数列表/成员初始化列表等语法中间位置时，
// tree-sitter 会因预处理指令劈裂语法结构（如把构造函数体误判为 namespace 结束）。
// 置空后可让投影树正确解析，字节偏移与行列号不变。
func BlankPragmaLines(src []byte) []byte {
	return pragmaRe.ReplaceAllFunc(src, func(m []byte) []byte {
		out := make([]byte, len(m))
		for i := range out {
			out[i] = ' '
		}
		return out
	})
}

type branch struct {
	start  int // 分支体起始字节（指令行之后）
	end    int // 分支体结束字节（下一个指令行起始）
	label  string
	chosen bool
}

type group struct {
	start    int // 组起始字节（#if 行）
	label    string
	branches []branch
	depth    int
	dead     bool // #if 0：整组丢弃
}

// Project 使用默认选项投影。
func Project(src []byte) Result {
	return ProjectWithOptions(src, DefaultOptions())
}

// ProjectWithOptions 按指定选项投影源码。
func ProjectWithOptions(src []byte, opts Options) Result {
	groups := scanGroups(src)
	chosen := make(map[int]int, len(groups))
	for _, g := range groups {
		chosen[g.start] = chooseBranch(g, src, opts)
	}

	out := make([]byte, len(src))
	copy(out, src)

	var regions, dropped, dead []Region
	for _, g := range groups {
		ci := chosen[g.start]
		for i, b := range g.branches {
			r := Region{Start: b.start, End: b.end, Label: b.label, Depth: g.depth}
			if g.dead {
				// #if 0：仅 #if 分支恒死；#elif/#else 分支无法静态判定，
				// 按「多收」原则保留（记为 dropped，非死区），由原始树补元素。
				if i == 0 {
					r.Dead = true
					dead = append(dead, r)
				} else {
					dropped = append(dropped, r)
				}
				continue
			}
			if i == ci {
				regions = append(regions, r)
			} else {
				dropped = append(dropped, r)
			}
		}
	}

	blankUnselected(out, src, groups, chosen, opts)
	sortRegions(regions)
	sortRegions(dropped)
	sortRegions(dead)

	// `typeid(T)` 与成员指针访问 `a->*p` / `a.*p` 在 tree-sitter-cpp 中解析为
	// ERROR；等长改写为等价可解析形态（`sizeof(T)`、`a-> p`、`a.  p`）。
	normalizeTypeidKeyword(out)
	normalizeUsingConversionOperator(out)
	normalizeQualifiedOperatorCall(out)
	// `__pragma(...)` / `_Pragma(...)` 内联编译指令（常见于 MSVC 条件编译边界
	// 与类体内）会被 tree-sitter 当成声明并吞掉后续 `}`，导致类体提前闭合。
	blankInlinePragmaExpressions(out)
	// 成员函数指针类型的尾随 cv/noexcept 限定符（`R (C::*)(A...) const`）在
	// tree-sitter-cpp 中无法解析，会把模板偏特化退化成函数/变量声明并产生 ERROR。
	// 投影阶段等长置空这些限定符；语义信息仍由 Collector 从原始源码文本读取。
	blankFnPtrTypeQualifiers(out)

	// 必须在宏归一化之前：宏归一化会把行首 `operator=` 表达式改写为 `*this =`，
	// 若先执行会破坏「返回类型换行 + operator=」声明的识别。
	out = joinOperatorAssignLines(out)
	out, anns := normalizeTypeMacros(out, opts.Macros, opts.GlobalMacros)

	return Result{Source: out, Regions: regions, Dropped: dropped, Dead: dead, MacroAnns: anns}
}

// normalizeTypeidKeyword 把 `typeid(...)` 等长改写为 `sizeof(...)`。
// tree-sitter-cpp 不识别 typeid 表达式（把 `(T)` 当实参列表并报 ERROR），
// sizeof 与其等长且能解析类型/表达式操作数；语义信息仍取原始源码。
func normalizeTypeidKeyword(out []byte) {
	for i := 0; i+6 < len(out); i++ {
		if !bytes.HasPrefix(out[i:], []byte("typeid")) {
			continue
		}
		if i > 0 && isIdentByte(out[i-1]) {
			continue
		}
		j := skipSpaceForward(out, i+6)
		if j >= len(out) || out[j] != '(' {
			continue
		}
		copy(out[i:i+6], "sizeof")
		i = j
	}
}

// normalizeUsingConversionOperator 改写 using 声明中的转换运算符：
// `using super::operator bool;` → `using super::operator_bool;`
// （把 operator 与类型名之间的空白替换为下划线）。
// tree-sitter-cpp 不识别 using 声明里的 `operator TYPE`（会报 ERROR），
// 改写后成为普通 using-declaration；语义信息仍取原始源码。
func normalizeUsingConversionOperator(out []byte) {
	for i := 0; i+8 < len(out); i++ {
		if !bytes.HasPrefix(out[i:], []byte("operator")) {
			continue
		}
		if i > 0 && isIdentByte(out[i-1]) {
			continue
		}
		// 必须是 `::operator` 限定形式。
		p := i - 1
		for p >= 0 && (out[p] == ' ' || out[p] == '\t') {
			p--
		}
		if p < 1 || out[p] != ':' || out[p-1] != ':' {
			continue
		}
		j := skipSpaceForward(out, i+8)
		if j >= len(out) || !isIdentStartByte(out[j]) {
			continue
		}
		k := j
		for k < len(out) && isIdentByte(out[k]) {
			k++
		}
		e := skipSpaceForward(out, k)
		if e >= len(out) || out[e] != ';' {
			continue
		}
		// operator 与类型名之间的空白全部替换为 '_'（等长）。
		for x := i + 8; x < j; x++ {
			out[x] = '_'
		}
		i = k
	}
}

// normalizeQualifiedOperatorCall 等长置空「语句起始的显式基类运算符调用」：
// `Base::operator=(args);`。tree-sitter-cpp 会把 `X::operator=(...)` 误当函数
// 声明（实参被当作形参）并报 ERROR；该调用无法在不改变字节偏移的前提下改写为
// 可解析表达式，故整条语句置空（保留换行）。类外定义形式不受影响。
func normalizeQualifiedOperatorCall(out []byte) {
	for i := 0; i+9 < len(out); i++ {
		if !bytes.HasPrefix(out[i:], []byte("operator=")) {
			continue
		}
		// 排除 `operator==`。
		if i+9 < len(out) && out[i+9] == '=' {
			continue
		}
		// 必须是 `::operator=` 限定形式。
		p := i - 1
		for p >= 0 && (out[p] == ' ' || out[p] == '\t') {
			p--
		}
		if p < 1 || out[p] != ':' || out[p-1] != ':' {
			continue
		}
		j := skipSpaceForward(out, i+9)
		if j >= len(out) || out[j] != '(' {
			continue
		}
		// 仅处理「语句起始」的显式基类运算符调用：
		// `Base::operator=(args);`。前面是返回类型/修饰符时是定义，保持原样。
		start := p - 1
		for start >= 0 && (isIdentByte(out[start]) || out[start] == ':') {
			start--
		}
		start++
		q := start - 1
		for q >= 0 && (out[q] == ' ' || out[q] == '\t' || out[q] == '\r' || out[q] == '\n') {
			q--
		}
		if q >= 0 && out[q] != '{' && out[q] != ';' && out[q] != '}' {
			continue
		}
		c2 := matchParenForward(out, j)
		if c2 < 0 {
			continue
		}
		k := skipSpaceForward(out, c2+1)
		if k >= len(out) || out[k] != ';' {
			continue
		}
		blank(out, start, k+1)
		i = k
	}
}

// blankInlinePragmaExpressions 等长置空 `__pragma(...)` / `_Pragma(...)` 内联指令。
func blankInlinePragmaExpressions(out []byte) {
	for i := 0; i < len(out); i++ {
		n := wordAt(out, i, "__pragma")
		if n == 0 {
			if n = wordAt(out, i, "_Pragma"); n == 0 {
				continue
			}
		}
		j := skipSpaceForward(out, i+n)
		if j >= len(out) || out[j] != '(' {
			continue
		}
		c := matchParenForward(out, j)
		if c < 0 {
			continue
		}
		blank(out, i, c+1)
		i = c
	}
}

// blankFnPtrTypeQualifiers 等长置空「成员函数指针类型」参数列表之后的
// cv/noexcept 限定符：`R (C::*)(A...) const` / `volatile` / `const volatile` /
// `noexcept` / `noexcept(...)`。tree-sitter-cpp 不能解析这类抽象声明符，
// 会把整个模板偏特化退化成函数/变量声明（并产生 ERROR）；限定符本身对结构化
// 解析无作用，语义仍由 Collector 从原始源码文本读取。
func blankFnPtrTypeQualifiers(out []byte) {
	for i := 0; i+2 < len(out); i++ {
		if out[i] != ':' || out[i+1] != ':' || out[i+2] != '*' {
			continue
		}
		open := matchOpenParenBackward(out, i)
		if open < 0 {
			continue
		}
		closeDecl := matchParenForward(out, open)
		if closeDecl < 0 {
			continue
		}
		// 仅处理抽象声明符 `(C::*)`；具名声明符 `(C::*name)` 的尾随 const
		// tree-sitter 能正确解析，置空反而会退化成表达式。
		if !abstractMemberPtr(out[open+1 : closeDecl]) {
			continue
		}
		j := skipSpaceForward(out, closeDecl+1)
		if j >= len(out) || out[j] != '(' {
			continue
		}
		closeParams := matchParenForward(out, j)
		if closeParams < 0 {
			continue
		}
		j = closeParams + 1
		for {
			j = skipSpaceForward(out, j)
			if j >= len(out) {
				break
			}
			if n := wordAt(out, j, "noexcept"); n > 0 {
				blank(out, j, j+n)
				j += n
				if k := skipSpaceForward(out, j); k < len(out) && out[k] == '(' {
					if c := matchParenForward(out, k); c >= 0 {
						blank(out, k, c+1)
						j = c + 1
					}
				}
				continue
			}
			if n := wordAt(out, j, "const"); n > 0 {
				blank(out, j, j+n)
				j += n
				continue
			}
			if n := wordAt(out, j, "volatile"); n > 0 {
				blank(out, j, j+n)
				j += n
				continue
			}
			break
		}
		i = closeParams
	}
}

// abstractMemberPtr 判断成员指针声明符内容是否为抽象形式：
// 最后一个 '*' 之后只剩下空白（如 `C::*`），而非具名形式（如 `C::*name`）。
func abstractMemberPtr(content []byte) bool {
	idx := bytes.LastIndexByte(content, '*')
	if idx < 0 {
		return false
	}
	for _, c := range content[idx+1:] {
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			return false
		}
	}
	return true
}

// matchOpenParenBackward 返回 from 之前最近的未配对 '(' 下标（-1 表示无）。
func matchOpenParenBackward(b []byte, from int) int {
	depth := 0
	for j := from - 1; j >= 0; j-- {
		switch b[j] {
		case ')':
			depth++
		case '(':
			if depth == 0 {
				return j
			}
			depth--
		}
	}
	return -1
}

// matchParenForward 返回与 open 处 '(' 配对的 ')' 下标（-1 表示无）。
func matchParenForward(b []byte, open int) int {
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

// skipSpaceForward 跳过空白（含换行）并返回下标。
func skipSpaceForward(b []byte, pos int) int {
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

// wordAt 判断 pos 处是否为独立标识符 w，是则返回 w 长度，否则 0。
func wordAt(b []byte, pos int, w string) int {
	if pos < 0 || pos+len(w) > len(b) || string(b[pos:pos+len(w)]) != w {
		return 0
	}
	if pos > 0 && isIdentByte(b[pos-1]) {
		return 0
	}
	if pos+len(w) < len(b) && isIdentByte(b[pos+len(w)]) {
		return 0
	}
	return len(w)
}

func isIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// joinOperatorAssignLines 把「返回类型单独成行、下一行以 operator= 开头」的声明
// 合并到一行：tree-sitter-cpp 无法解析换行分隔的返回类型与 operator=，
// 会把 operator= 误解析为声明符，并提前闭合外围类，导致后续成员全部挂到
// 伪函数作用域下（如 shared_ptr 的整套成员）。
//
// 变换保持字节数与换行数量不变：把返回类型行首缩进的首字节改为换行（该行前
// 补出一个空行），把原分隔换行改为空格。返回类型行号后移一行，其余行号不变。
func joinOperatorAssignLines(out []byte) []byte {
	pos := 0
	for pos < len(out) {
		eol := bytes.IndexByte(out[pos:], '\n')
		if eol < 0 {
			break
		}
		eol += pos
		// 下一行（operator= 候选）及其缩进。
		ns := eol + 1
		j := ns
		for j < len(out) && (out[j] == ' ' || out[j] == '\t') {
			j++
		}
		if j > ns && bytes.HasPrefix(out[j:], []byte("operator=")) {
			// 当前行必须是缩进的、无语句分隔符的疑似返回类型。
			k := pos
			for k < eol && (out[k] == ' ' || out[k] == '\t') {
				k++
			}
			if k > pos && k < eol {
				line := out[k:eol]
				trimmed := bytes.TrimSpace(line)
				if len(trimmed) > 0 && !bytes.ContainsAny(line, ";{}=()") &&
					!bytes.HasPrefix(trimmed, []byte("//")) &&
					!bytes.HasPrefix(trimmed, []byte("*")) &&
					!bytes.HasPrefix(trimmed, []byte("#")) {
					out[pos] = '\n' // 返回类型行前补空行（保留换行数量）
					out[eol] = ' '  // 原分隔换行改为空格，合并到同一行
				}
			}
		}
		pos = eol + 1
	}
	return out
}

// MaxBranchCount 返回文件中单个条件组的最大分支数（无组时为 0）。
// 分支回补据此决定需要额外投影几遍。
func MaxBranchCount(src []byte) int {
	max := 0
	for _, g := range scanGroups(src) {
		if g.dead {
			continue
		}
		if n := len(g.branches); n > max {
			max = n
		}
	}
	return max
}

// GroupInfo 描述一个条件编译组的起始位置与分支数（供逐组分支回补）。
type GroupInfo struct {
	Start    int
	Branches int
	Depth    int
	Dead     bool
}

// Groups 返回文件中全部条件编译组的信息（按起始字节升序）。
func Groups(src []byte) []GroupInfo {
	groups := scanGroups(src)
	out := make([]GroupInfo, 0, len(groups))
	for _, g := range groups {
		out = append(out, GroupInfo{Start: g.start, Branches: len(g.branches), Depth: g.depth, Dead: g.dead})
	}
	return out
}

// scanGroups 扫描全部条件编译组（栈式配对）。
// hasDirectiveHash 快速判断行首（允许前导空白）是否为 '#'。
// 绝大多数代码行不含 '#', 先做 O(行长) 判断可避免对每行跑正则；
// 大文件的分支回补会重复投影数十次，正则是主要热点。
func hasDirectiveHash(line []byte) bool {
	for _, c := range line {
		if c == ' ' || c == '\t' {
			continue
		}
		return c == '#'
	}
	return false
}

func scanGroups(src []byte) []*group {
	var groups []*group
	var stack []*group
	pos := 0
	inBlockComment := false
	inRawString := false
	rawDelim := ""
	continued := false

	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		if eol < 0 {
			eol = len(src)
		} else {
			eol += pos
		}
		line := src[pos:eol]

		isDirective := false
		// 原始字符串字面量内部的行首 `#` 不是预处理指令（B2）。
		if !continued && !inBlockComment && !inRawString && hasDirectiveHash(line) {
			if m := directiveRe.FindSubmatch(line); m != nil {
				isDirective = true
				kw := string(m[1])
				label := string(bytes.TrimSpace(line))
				switch kw {
				case "ifdef", "ifndef", "if":
					g := &group{start: pos, label: label, depth: len(stack)}
					g.branches = append(g.branches, branch{start: eol + 1, end: eol + 1, label: label})
					groups = append(groups, g)
					stack = append(stack, g)
				case "elif", "else":
					if len(stack) > 0 {
						g := stack[len(stack)-1]
						g.branches[len(g.branches)-1].end = pos
						g.branches = append(g.branches, branch{start: eol + 1, end: eol + 1, label: label})
					}
				case "endif":
					if len(stack) > 0 {
						g := stack[len(stack)-1]
						g.branches[len(g.branches)-1].end = pos
						stack = stack[:len(stack)-1]
					}
				}
			}
		}

		// 更新块注释/原始字符串与续行状态（仅用于避免把注释/宏体/原始字符串内的 # 当指令）。
		if !isDirective {
			updateLexState(line, &inBlockComment, &inRawString, &rawDelim)
			continued = endsWithBackslash(line)
		} else {
			continued = false
		}

		pos = eol + 1
	}

	// 未闭合的组：最后一个分支延伸到文件末尾。
	for _, g := range stack {
		g.branches[len(g.branches)-1].end = len(src)
	}

	// 标记 #if 0 组。
	for _, g := range groups {
		if ifZeroRe.MatchString(g.label) {
			g.dead = true
		}
	}
	return groups
}

// chooseBranch 返回选中的分支下标；-1 表示整组丢弃。
func chooseBranch(g *group, src []byte, opts Options) int {
	if g.dead {
		return -1
	}
	// 逐组覆盖：仅目标组选指定分支，其余组按 Pass 策略。
	if opts.GroupBranch > 0 && g.start == opts.GroupStart && opts.GroupBranch <= len(g.branches) {
		i := opts.GroupBranch - 1
		b := g.branches[i]
		if bracketBalance(src, b.start, b.end) == 0 {
			return i
		}
	}
	// 指定分支序号：组内存在该分支且括号平衡时优先选它。
	if opts.Branch > 0 && opts.Branch <= len(g.branches) {
		i := opts.Branch - 1
		b := g.branches[i]
		if bracketBalance(src, b.start, b.end) == 0 {
			return i
		}
	}
	idx := 0
	found := false
	for i, b := range g.branches {
		if bracketBalance(src, b.start, b.end) == 0 {
			idx = i
			found = true
			if opts.Pass == PassFirst {
				break
			}
		}
	}
	if !found {
		return 0
	}
	return idx
}

// blankUnselected 把未选中分支的行与指令行按字节置空格。
func blankUnselected(out, src []byte, groups []*group, chosen map[int]int, opts Options) {
	// 指令行起始字节 → 所属组（用于快速判定当前行是否为指令行）。
	groupAt := make(map[int]*group, len(groups))
	for _, g := range groups {
		groupAt[g.start] = g
	}

	pos := 0
	var stack []*group
	inBlockComment := false
	inRawString := false
	rawDelim := ""
	for pos < len(src) {
		eol := bytes.IndexByte(src[pos:], '\n')
		if eol < 0 {
			eol = len(src)
		} else {
			eol += pos
		}
		line := src[pos:eol]

		if !inBlockComment && !inRawString && hasDirectiveHash(line) {
			if m := directiveRe.FindSubmatch(line); m != nil {
				switch string(m[1]) {
				case "ifdef", "ifndef", "if":
					if g, ok := groupAt[pos]; ok {
						stack = append(stack, g)
					}
				case "endif":
					if len(stack) > 0 {
						stack = stack[:len(stack)-1]
					}
				}
				// 指令行整行置空；若为续行指令（如多行 #define/#if），其续行也必须
				// 一并置空，否则残留的宏体/条件片段会变成游离代码导致 syntax ERROR。
				blank(out, pos, eol)
				for endsWithBackslash(line) {
					pos = eol + 1
					if pos >= len(src) {
						break
					}
					eol = bytes.IndexByte(src[pos:], '\n')
					if eol < 0 {
						eol = len(src)
					} else {
						eol += pos
					}
					line = src[pos:eol]
					blank(out, pos, eol)
				}
				pos = eol + 1
				continue
			}
		}

		// 非指令行：更新块注释/原始字符串状态，供后续行判定指令。
		updateLexState(line, &inBlockComment, &inRawString, &rawDelim)

		active, inDead := true, false
		for _, g := range stack {
			if g.dead {
				// 只有 #if 分支是死区；#elif/#else 分支按未选中分支处理（非死区）。
				b0 := g.branches[0]
				if pos >= b0.start && pos < b0.end {
					active, inDead = false, true
				} else {
					active = false
				}
				break
			}
			ci := chosen[g.start]
			if ci < 0 {
				active, inDead = false, true
				break
			}
			b := g.branches[ci]
			if pos < b.start || pos >= b.end {
				active = false
				break
			}
		}

		if !active {
			keep := opts.KeepIncludes && !inDead && keepRe.Match(line)
			if !keep {
				blank(out, pos, eol)
			} else {
				// 保留的指令若是续行宏（行尾 `\`），其续行必须一并保留：
				// 否则悬挂的反斜杠会把后续行（乃至 #endif）吞进宏体，
				// 使条件组永不闭合，语法结构被破坏。
				for endsWithBackslash(line) {
					pos = eol + 1
					if pos >= len(src) {
						break
					}
					eol = bytes.IndexByte(src[pos:], '\n')
					if eol < 0 {
						eol = len(src)
					} else {
						eol += pos
					}
					line = src[pos:eol]
				}
			}
		}
		pos = eol + 1
	}
}

// blank 把 [from, to) 区间内的字节替换为空格（保留换行符）。
func blank(b []byte, from, to int) {
	if from < 0 {
		from = 0
	}
	if to > len(b) {
		to = len(b)
	}
	for i := from; i < to; i++ {
		if b[i] != '\n' {
			b[i] = ' '
		}
	}
}

// bracketBalance 返回区间内 ()[]{} 的净差值绝对值。
// 跳过行注释、块注释、字符串与字符字面量。
func bracketBalance(src []byte, from, to int) int {
	depth := 0
	i := from
	for i < to && i < len(src) {
		c := src[i]
		switch c {
		case '/':
			if i+1 < to && src[i+1] == '/' {
				for i < to && src[i] != '\n' {
					i++
				}
				continue
			}
			if i+1 < to && src[i+1] == '*' {
				i += 2
				for i+1 < to && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i += 2
				continue
			}
		case '"', '\'':
			quote := c
			i++
			for i < to && src[i] != quote {
				if src[i] == '\\' {
					i++
				}
				i++
			}
			i++
			continue
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		}
		i++
	}
	if depth < 0 {
		return -depth
	}
	return depth
}

// updateLexState 跟踪块注释与原始字符串字面量状态。
// 原始字符串 R"delim( ... )delim" 可跨行，其内部的 `#if 0` 等行首文本不是指令（B2）。
func updateLexState(line []byte, inBlock *bool, inRaw *bool, rawDelim *string) {
	i := 0
	for i < len(line) {
		if *inRaw {
			end := []byte(")" + *rawDelim + "\"")
			if j := bytes.Index(line[i:], end); j >= 0 {
				i += j + len(end)
				*inRaw = false
				*rawDelim = ""
				continue
			}
			return
		}
		if *inBlock {
			j := bytes.Index(line[i:], []byte("*/"))
			if j < 0 {
				return
			}
			i += j + 2
			*inBlock = false
			continue
		}
		if i+1 < len(line) && line[i] == '/' && line[i+1] == '/' {
			return
		}
		if i+1 < len(line) && line[i] == '/' && line[i+1] == '*' {
			*inBlock = true
			i += 2
			continue
		}
		// 普通字符串/字符字面量：整体跳过，避免把其中的 R"( 误判为原始字符串起点。
		if line[i] == '"' || line[i] == '\'' {
			quote := line[i]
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
		// 原始字符串起点：R"delim(（允许 u8/u/U/L 前缀，前缀不影响识别）。
		if line[i] == 'R' && i+1 < len(line) && line[i+1] == '"' {
			j := i + 2
			for j < len(line) && line[j] != '(' && line[j] != '"' && j-i-2 <= 16 {
				j++
			}
			if j < len(line) && line[j] == '(' {
				*inRaw = true
				*rawDelim = string(line[i+2 : j])
				i = j + 1
				continue
			}
		}
		i++
	}
}

// endsWithBackslash 判断行尾是否为宏续行。
func endsWithBackslash(line []byte) bool {
	t := bytes.TrimRight(line, " \t\r")
	return len(t) > 0 && t[len(t)-1] == '\\'
}

// sortRegions 按 Start 升序排序（插入排序，区间数量级为千，足够）。
func sortRegions(rs []Region) {
	for i := 1; i < len(rs); i++ {
		for j := i; j > 0 && rs[j].Start < rs[j-1].Start; j-- {
			rs[j], rs[j-1] = rs[j-1], rs[j]
		}
	}
}
