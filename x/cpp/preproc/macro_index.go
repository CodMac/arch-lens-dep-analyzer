package preproc

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// MacroKind 宏种类。
type MacroKind int

const (
	// MacroObject 对象式宏（NAME）。
	MacroObject MacroKind = iota
	// MacroFunction 函数式宏（NAME(...)）。
	MacroFunction
)

// MacroShape 宏展开体的语法形状。
// 仅用于选择「等长置换」策略，不做真正展开。
type MacroShape int

const (
	// ShapeOther 未归类的展开体（保持现状，交由结构启发式处理）。
	ShapeOther MacroShape = iota
	// ShapeEmpty 空展开体。
	ShapeEmpty
	// ShapeAttribute 纯属性/限定符（inline/static/extern/...）。
	ShapeAttribute
	// ShapeNamespaceOpen 命名空间开宏（`inline namespace X {`）。
	ShapeNamespaceOpen
	// ShapeBraceOpen 普通块开宏（`{`）。
	ShapeBraceOpen
	// ShapeBraceClose 块闭宏（`}`）。
	ShapeBraceClose
)

// MacroInfo 描述一个宏定义。
type MacroInfo struct {
	Name       string
	Kind       MacroKind
	Body       string // 去续行/注释后的展开体，仅用于形状判定
	Shape      MacroShape
	BraceDelta int // Body 中 `{` 数 - `}` 数
	DefFile    string
	// FixedParams 是函数式宏在 `...` 之前的具名参数个数（无 `...` 时为全部
	// 参数个数）。仅展开体恰为 `__VA_ARGS__` 的透传宏会用到它：归一化时
	// 丢弃这些具名实参，保留可变实参（即宏真正展开出的声明/表达式）。
	FixedParams int
}

// MacroIndex 是跨文件预扫产物：每个文件在自身翻译单元（含传递 include）内可见的宏表。
// 构建后只读，可被多个 Parser 并发查询。
//
// 另提供全局宏表：头文件常作为片段被包含进某个 TU，自身并不 include 定义宏的
// 头（如 asio 的 impl/*.hpp 依赖外层 TU 已 include config.hpp）。按单文件 TU
// 计算会漏掉这类宏，故以「全局并集」作为兜底（宏名在项目内具有唯一性，
// 过近似只会多置空宏 token，不会误伤真实标识符）。
//
// 全局并集取「曾定义」并集（忽略 #undef）：归一化只关心某名字是否曾为宏，
// 成对的 def.inc/undef.inc 会在末尾撤销宏，按最终状态会漏掉中途使用点。
// 单文件 byFile 表仍严格按文本顺序处理 #undef。
type MacroIndex struct {
	byFile map[string]map[string]MacroInfo
	global map[string]MacroInfo
}

// ForFile 返回指定文件可见的宏表（只读）。path 可为绝对或相对路径。
func (idx *MacroIndex) ForFile(p string) map[string]MacroInfo {
	if idx == nil {
		return nil
	}
	return idx.byFile[normalizeMacroPath(p)]
}

// Global 返回项目级宏并集（兜底头文件片段场景）。
func (idx *MacroIndex) Global() map[string]MacroInfo {
	if idx == nil {
		return nil
	}
	return idx.global
}

// =============================================================================
// 构建
// =============================================================================

type macroEventKind int

const (
	evDefine macroEventKind = iota
	evUndef
	evInclude
)

type macroEvent struct {
	kind   macroEventKind
	name   string
	info   MacroInfo
	target string // 已解析的 include 目标（绝对路径）
}

// BuildMacroIndex 预扫文件集，构建「文件 → 翻译单元可见宏表」。
//
// 语义对齐 C/C++ 预处理：
//   - 宏跟随翻译单元（文件 + 传递 include），不受 namespace 作用域约束；
//   - 按文本顺序生效（#define 覆盖、#undef 撤销、#include 在该点合并）；
//   - 条件编译分支按「多收」处理（所有分支的 #define/#include 都纳入），
//     与投影阶段一致，宁可多置空也不漏。
//
// include 解析：引号形式先查同目录，再按路径后缀匹配已知文件集；
// 尖括号形式仅做后缀匹配（项目内头文件），系统头不在文件集内则忽略。
func BuildMacroIndex(root string, files []string) *MacroIndex {
	// `.inc` 宏片段（如 protobuf 的 port_def.inc）不在语言的扫描扩展名内，
	// 但常被头文件 include 并定义属性/可见性宏。纳入预扫集合，仅用于宏表
	// 构建（不参与元素收集），否则这些宏被当作标识符，劈裂类型/声明语法。
	files = appendIncMacroFiles(root, files)
	norm := make([]string, 0, len(files))
	fileSet := make(map[string]bool, len(files))
	byBase := make(map[string][]string)
	for _, f := range files {
		n := normalizeMacroPath(f)
		if fileSet[n] {
			continue
		}
		fileSet[n] = true
		norm = append(norm, n)
		base := n
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		byBase[base] = append(byBase[base], n)
	}
	for b := range byBase {
		sort.Strings(byBase[b])
	}

	events := make(map[string][]macroEvent, len(norm))
	for _, f := range norm {
		content, err := profile.ReadFile(f)
		if err != nil {
			continue
		}
		// 与 Parser 读取源码时相同的换行归一化：宏体/MacroInfo 不随检出环境的
		// CRLF/LF 变化，避免不同机器归一化结果与 e2e golden 出现差异。
		content = core.NormalizeEOL(content)
		events[f] = scanMacroEvents(f, content, fileSet, byBase)
	}

	sort.Strings(norm)

	b := &macroBuilder{events: events, memo: make(map[string]map[string]MacroInfo, len(norm))}
	idx := &MacroIndex{
		byFile: make(map[string]map[string]MacroInfo, len(norm)),
		global: make(map[string]MacroInfo),
	}
	for _, f := range norm {
		idx.byFile[f] = b.macrosFor(f, make(map[string]bool))
	}
	// 全局并集取「曾定义」并集（忽略 #undef），按文件排序顺序合并保证确定性。
	// 归一化需要的是「某名字在 TU 内曾是宏」：成对出现的 def.inc/undef.inc
	// （如 upb 的 UPB_PRIVATE、protobuf 的 PROTOBUF_*）在文件末尾被 #undef，
	// 按最终状态会漏掉中途使用点的宏，导致宏名被当作标识符劈裂语法。
	// 仅用于归一化兜底，byFile 仍严格按文本顺序尊重 #undef。
	for _, f := range norm {
		for _, ev := range events[f] {
			if ev.kind == evDefine {
				idx.global[ev.name] = ev.info
			}
		}
	}
	return idx
}

// appendIncMacroFiles 递归收集 root 下的 `.inc` 宏片段，追加到预扫文件集。
// 仅用于宏表构建：这些文件不会被语言 Collector 当作翻译单元分析。
func appendIncMacroFiles(root string, files []string) []string {
	if root == "" {
		return files
	}
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		seen[normalizeMacroPath(f)] = true
	}
	var extras []string
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			// 跳过隐藏目录（.git 等），避免无谓遍历。
			if p != root && strings.HasPrefix(info.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(p), ".inc") {
			return nil
		}
		n := normalizeMacroPath(p)
		if !seen[n] {
			seen[n] = true
			extras = append(extras, p)
		}
		return nil
	})
	return append(files, extras...)
}

type macroBuilder struct {
	events map[string][]macroEvent
	memo   map[string]map[string]MacroInfo
}

// macrosFor 返回文件在翻译单元内可见的宏表（含传递 include）。
// 按事件顺序合并；环通过 visiting 截断。结果按文件记忆化（只读共享）。
func (b *macroBuilder) macrosFor(file string, visiting map[string]bool) map[string]MacroInfo {
	if m, ok := b.memo[file]; ok {
		return m
	}
	if visiting[file] {
		return nil
	}
	visiting[file] = true

	out := make(map[string]MacroInfo)
	for _, ev := range b.events[file] {
		switch ev.kind {
		case evDefine:
			out[ev.name] = ev.info
		case evUndef:
			delete(out, ev.name)
		case evInclude:
			if ev.target == "" {
				continue
			}
			for name, info := range b.macrosFor(ev.target, visiting) {
				out[name] = info
			}
		}
	}

	delete(visiting, file)
	b.memo[file] = out
	return out
}

// =============================================================================
// 单文件扫描
// =============================================================================

var (
	defineLineRe  = regexp.MustCompile(`^#[ \t]*define[ \t]+([A-Za-z_]\w*)(\([^)]*\))?[ \t]*(.*)$`)
	undefLineRe   = regexp.MustCompile(`^#[ \t]*undef[ \t]+([A-Za-z_]\w*)`)
	includeLineRe = regexp.MustCompile(`^#[ \t]*include[ \t]*[<"]([^>"]+)[>"]`)
)

// scanMacroEvents 逐逻辑行扫描 #define/#undef/#include，保持文本顺序。
func scanMacroEvents(file string, content []byte, fileSet map[string]bool, byBase map[string][]string) []macroEvent {
	var evs []macroEvent
	for _, ll := range logicalLines(content) {
		if !strings.HasPrefix(ll.text, "#") {
			continue
		}
		if m := defineLineRe.FindStringSubmatch(ll.text); m != nil {
			name := m[1]
			params := m[2]
			body := stripMacroComments(m[3])
			shape, delta := classifyMacroBody(body)
			kind := MacroObject
			if params != "" {
				kind = MacroFunction
			}
			evs = append(evs, macroEvent{
				kind: evDefine,
				name: name,
				info: MacroInfo{
					Name: name, Kind: kind, Body: body,
					Shape: shape, BraceDelta: delta, DefFile: file,
					FixedParams: fixedParamCount(params),
				},
			})
			continue
		}
		if m := undefLineRe.FindStringSubmatch(ll.text); m != nil {
			evs = append(evs, macroEvent{kind: evUndef, name: m[1]})
			continue
		}
		if m := includeLineRe.FindStringSubmatch(ll.text); m != nil {
			evs = append(evs, macroEvent{
				kind:   evInclude,
				target: resolveIncludePath(file, m[1], fileSet, byBase),
			})
		}
	}
	return evs
}

// fixedParamCount 统计函数式宏形参列表中 `...` 之前的具名参数个数。
// params 形如 `(a, b, ...)`（含括号），对象式宏为空串。
func fixedParamCount(params string) int {
	params = strings.TrimSpace(params)
	if params == "" {
		return 0
	}
	params = strings.TrimSuffix(strings.TrimPrefix(params, "("), ")")
	if strings.TrimSpace(params) == "" {
		return 0
	}
	n := 0
	depth := 0
	start := 0
	parts := make([]string, 0, 4)
	for i := 0; i < len(params); i++ {
		switch params[i] {
		case '<', '[', '(':
			depth++
		case '>', ']', ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, params[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, params[start:])
	for _, p := range parts {
		if strings.TrimSpace(p) == "..." {
			break
		}
		if strings.TrimSpace(p) != "" {
			n++
		}
	}
	return n
}

// logicalLine 是合并续行后的逻辑行（起始字节偏移 + 文本）。
type logicalLine struct {
	start int
	text  string
}

// logicalLines 按行切分并合并 `\` 续行，跳过块注释。
// 仅用于宏/指令扫描，不追求完整词法正确性。
func logicalLines(content []byte) []logicalLine {
	var out []logicalLine
	pos := 0
	inBlock := false
	for pos < len(content) {
		eol := bytes.IndexByte(content[pos:], '\n')
		if eol < 0 {
			eol = len(content)
		} else {
			eol += pos
		}
		raw := content[pos:eol]

		if inBlock {
			if j := bytes.Index(raw, []byte("*/")); j >= 0 {
				inBlock = false
				raw = raw[j+2:]
			} else {
				pos = eol + 1
				continue
			}
		}
		t := bytes.TrimSpace(raw)
		if bytes.HasPrefix(t, []byte("/*")) {
			if j := bytes.Index(t, []byte("*/")); j >= 0 {
				t = bytes.TrimSpace(t[j+2:])
			} else {
				inBlock = true
				pos = eol + 1
				continue
			}
		}

		start := pos
		text := string(t)
		for strings.HasSuffix(strings.TrimRight(text, " \t\r"), "\\") && eol < len(content) {
			text = strings.TrimRight(text, " \t\r")
			text = text[:len(text)-1]
			pos = eol + 1
			eol = bytes.IndexByte(content[pos:], '\n')
			if eol < 0 {
				eol = len(content)
			} else {
				eol += pos
			}
			text += " " + string(bytes.TrimSpace(content[pos:eol]))
		}
		out = append(out, logicalLine{start: start, text: text})
		pos = eol + 1
	}
	return out
}

// stripMacroComments 去掉宏体中的行注释与块注释（块注释跨行部分按已合并文本处理）。
func stripMacroComments(body string) string {
	for {
		i := strings.Index(body, "/*")
		if i < 0 {
			break
		}
		j := strings.Index(body[i+2:], "*/")
		if j < 0 {
			body = body[:i]
			break
		}
		body = body[:i] + " " + body[i+2+j+2:]
	}
	if i := strings.Index(body, "//"); i >= 0 {
		body = body[:i]
	}
	return strings.TrimSpace(body)
}

// classifyMacroBody 归类展开体形状并计算括号净增量。
func classifyMacroBody(body string) (MacroShape, int) {
	b := strings.TrimSpace(body)
	delta := strings.Count(b, "{") - strings.Count(b, "}")
	if b == "" {
		return ShapeEmpty, 0
	}
	if strings.Contains(b, "namespace") && strings.HasSuffix(b, "{") {
		return ShapeNamespaceOpen, delta
	}
	if strings.HasSuffix(b, "{") {
		return ShapeBraceOpen, delta
	}
	if strings.HasPrefix(b, "}") {
		return ShapeBraceClose, delta
	}
	if isAttributeBody(b) {
		return ShapeAttribute, delta
	}
	return ShapeOther, delta
}

// attributeWords 是纯属性/限定符宏体允许出现的词。
var attributeWords = map[string]bool{
	"inline": true, "static": true, "extern": true, "constexpr": true,
	"consteval": true, "constinit": true, "virtual": true, "explicit": true,
	"friend": true, "const": true, "volatile": true, "noexcept": true,
	// 动态异常规范 `throw()` / `throw(E)` 与 noexcept 同为声明后置说明符，
	// 由属性宏承载时（如 SAFEINT_NOTHROW）按纯属性置空。
	"throw":         true,
	"__attribute__": true, "__declspec": true,
	"__stdcall": true, "__cdecl": true, "__fastcall": true, "__thiscall": true,
	"__vectorcall": true, "__forceinline": true, "__inline": true,
	"__restrict": true, "__restrict__": true, "__w64": true, "__ptr64": true,
}

// isAttributeBody 判断展开体是否只由属性/限定符组成。
func isAttributeBody(b string) bool {
	// 标准属性 `[[...]]`、GCC `__attribute__((...))`、MSVC `__declspec(...)`。
	if strings.HasPrefix(b, "[[") && strings.HasSuffix(b, "]]") {
		return true
	}
	if strings.HasPrefix(b, "__attribute__") || strings.HasPrefix(b, "__declspec") {
		return true
	}
	// 标准对齐说明符 `alignas(...)` / `_Alignas(...)`：可多个连续出现，
	// `struct alignas(64) Foo` 中它位于 struct 与类型名之间。展开体只含
	// 对齐说明符时按纯属性置空，否则 tree-sitter 会把它当成类名。
	rest := b
	consumed := false
	for {
		rest = strings.TrimSpace(rest)
		n, ok := alignasSpecLen(rest)
		if !ok {
			break
		}
		rest = rest[n:]
		consumed = true
	}
	if consumed {
		b = strings.TrimSpace(rest)
		if b == "" {
			return true
		}
	}
	for _, tok := range strings.Fields(b) {
		tok = strings.Trim(tok, "()")
		if tok == "" {
			continue
		}
		if !attributeWords[tok] {
			return false
		}
	}
	return true
}

// alignasSpecLen 匹配开头的 `alignas(...)` / `_Alignas(...)`，返回其长度。
// 括号内允许嵌套括号（如 `alignas(alignof(T))`）。
func alignasSpecLen(s string) (int, bool) {
	for _, kw := range []string{"alignas", "_Alignas"} {
		if !strings.HasPrefix(s, kw) {
			continue
		}
		i := len(kw)
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) || s[i] != '(' {
			continue
		}
		depth := 0
		for j := i; j < len(s); j++ {
			switch s[j] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					return j + 1, true
				}
			}
		}
	}
	return 0, false
}

// resolveIncludePath 解析 include 目标为已知文件集中的绝对路径。
func resolveIncludePath(from, raw string, fileSet map[string]bool, byBase map[string][]string) string {
	raw = helper.NormalizePathSeparators(raw)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// 引号形式先查包含文件所在目录（这里不区分引号/尖括号，同目录优先无害）。
	if !strings.HasPrefix(raw, "/") {
		cand := path.Clean(path.Join(path.Dir(from), raw))
		if fileSet[cand] {
			return cand
		}
	}
	base := raw
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	for _, cand := range byBase[base] {
		if cand == raw || strings.HasSuffix(cand, "/"+raw) {
			return cand
		}
	}
	return ""
}

// normalizeMacroPath 统一为绝对、'/' 分隔路径。
func normalizeMacroPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return helper.NormalizePathSeparators(p)
}
