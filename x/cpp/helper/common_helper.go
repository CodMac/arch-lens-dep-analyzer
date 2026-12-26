// Package helper 提供 C/C++ 语言的通用工具函数（QN 拼接/切分、文本清理等）。
// 注意：C++ 的 QN 分隔符是 ::，不能复用 Java helper 的点号硬编码逻辑，独立实现。
package helper

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// QNSep C++ 的 QN 分隔符。
const QNSep = "::"

// BuildQN 用 :: 拼接父 QN 与子符号名称为完整 QN。
func BuildQN(parentQN, name string) string {
	if parentQN == "" || parentQN == "::" {
		return name
	}
	return parentQN + QNSep + name
}

// SplitQN 将 QN 按 :: 切分为片段（保留原始顺序）。
func SplitQN(qn string) []string {
	return strings.Split(qn, QNSep)
}

// NormalizePathSeparators 无条件把 Windows 反斜杠替换为 '/'。
// 与 filepath.ToSlash 不同，它在所有平台都把 `\` 视为分隔符，保证
// Windows 风格 include（`..\ofApp.h`）在非 Windows 上也按同一规范解析。
func NormalizePathSeparators(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}

// GetNodeContent 返回节点覆盖的源码文本。
func GetNodeContent(n coreast.Node, src []byte) string {
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.Utf8Text(src))
}

// ExtractLocation 从节点提取 Location。
func ExtractLocation(node coreast.Node, path string) *model.Location {
	if node == nil {
		return nil
	}
	sp, ep := node.StartPoint(), node.EndPoint()
	return &model.Location{
		FilePath:    path,
		StartLine:   int(sp.Row) + 1,
		EndLine:     int(ep.Row) + 1,
		StartColumn: int(sp.Column) + 1,
		EndColumn:   int(ep.Column) + 1,
	}
}

// primitiveTokens 是算术类型关键字的全集，用于识别多词基本类型
// （unsigned long long / long double / signed char / short int …）。
var primitiveTokens = map[string]bool{
	"void": true, "int": true, "long": true, "short": true, "char": true,
	"unsigned": true, "signed": true, "float": true, "double": true,
	"bool": true, "wchar_t": true, "char8_t": true, "char16_t": true, "char32_t": true,
	// MSVC 内置定宽整数拼写：unsigned __int64 / signed __int32 等。
	"__int8": true, "__int16": true, "__int32": true, "__int64": true,
}

// IsPrimitive 判断类型名是否为 C/C++ 基本类型。
func IsPrimitive(t string) bool {
	switch t {
	case "void", "int", "long", "short", "char", "unsigned", "signed",
		"float", "double", "bool", "wchar_t", "size_t", "ssize_t", "int8_t",
		"int16_t", "int32_t", "int64_t", "uint8_t", "uint16_t", "uint32_t", "uint64_t",
		// auto 是类型占位符（推导类型），不是真实类型依赖。
		"auto":
		return true
	}
	// 多词基本类型：全部 token 都是算术关键字（如 unsigned long long）。
	fields := strings.Fields(t)
	if len(fields) < 2 {
		return false
	}
	for _, f := range fields {
		if !primitiveTokens[f] {
			return false
		}
	}
	return true
}

// StripArraySuffix 去掉类型文本的数组后缀：Foo[N] -> Foo。
func StripArraySuffix(s string) string {
	if i := strings.Index(s, "["); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// StripTemplateArgs 去掉类型文本的模板实参：Foo<int> -> Foo。
func StripTemplateArgs(s string) string {
	start := strings.Index(s, "<")
	if start < 0 {
		return s
	}
	// 从后往前找匹配的 >，避免嵌套模板误截断
	depth := 0
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '<':
			depth++
		case '>':
			// `>=` 是比较运算符而非模板右括号（如 enable_if_t<(N >= 0)>）。
			if i+1 < len(s) && s[i+1] == '=' {
				continue
			}
			depth--
			if depth == 0 {
				return strings.TrimSpace(s[:start])
			}
		}
	}
	return strings.TrimSpace(s[:start])
}

// StripTemplateArgsKeepSuffix 剥离类型文本中的模板实参，保留其后的后缀。
// 与 StripTemplateArgs 的区别：后者遇到首个 `<` 即截断，会丢掉 `*`/`&`/`[]`
// 等后缀；本函数只删除配对的 `<...>` 片段。
// 例：Blob<Dtype>* -> Blob*；const vector<Datum>& -> const vector&；
//
//	std::map<int,std::vector<float>> -> std::map。
func StripTemplateArgsKeepSuffix(s string) string {
	if !strings.Contains(s, "<") || !strings.Contains(s, ">") {
		return s
	}
	var sb strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			depth++
		case '>':
			// `>=` 是比较运算符而非模板右括号（如 enable_if_t<(N >= 0)>）。
			if i+1 < len(s) && s[i+1] == '=' {
				if depth == 0 {
					sb.WriteByte(s[i])
				}
				continue
			}
			if depth > 0 {
				depth--
			} else {
				sb.WriteByte(s[i])
			}
		default:
			if depth == 0 {
				sb.WriteByte(s[i])
			}
		}
	}
	// 尖括号不配平（如 operator<、a < b）：不是模板实参，原样返回。
	if depth != 0 {
		return s
	}
	return strings.TrimSpace(sb.String())
}

// TemplateArgs 提取类型文本首个配平模板实参列表的各实参（已 TrimSpace）。
// 例：std::map<int,std::vector<float>> -> ["int", "std::vector<float>"]。
// 无模板实参或尖括号不配平时返回 nil。
func TemplateArgs(raw string) []string {
	start := strings.Index(raw, "<")
	if start < 0 {
		return nil
	}
	var depth bracketDepth
	end := -1
	for i := start; i < len(raw); i++ {
		depth.step(raw[i])
		if raw[i] == '>' && depth.angle == 0 {
			end = i
			break
		}
	}
	if end < 0 {
		return nil
	}
	inner := raw[start+1 : end]
	var out []string
	depth = bracketDepth{}
	last := 0
	for i := 0; i < len(inner); i++ {
		depth.step(inner[i])
		if inner[i] == ',' && depth.topLevel() {
			out = append(out, strings.TrimSpace(inner[last:i]))
			last = i + 1
		}
	}
	if last < len(inner) {
		out = append(out, strings.TrimSpace(inner[last:]))
	}
	return out
}

// IsDependentTemplateType 判断类型文本是否为依赖模板类型
// （`Context::template partial` / `template X<T>::type`）。这类类型在模板
// 定义中没有具体 QN，不能作为外部类型符号。
func IsDependentTemplateType(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "template ") || strings.Contains(s, "::template ")
}

// IsNonTypeTemplateArg 判断模板实参是否为非类型表达式（`N - 1`、`1`、
// `true`、`sizeof(T)` 等）。非类型实参不是类型依赖，不应产 TYPE_ARG。
func IsNonTypeTemplateArg(arg string) bool {
	s := strings.TrimSpace(arg)
	if s == "" {
		return true
	}
	if s[0] >= '0' && s[0] <= '9' {
		return true
	}
	switch s {
	case "true", "false", "nullptr":
		return true
	}
	// 顶层二元运算符表明是表达式而非类型名；* / & 可能是指针/引用类型，
	// 只有带空白的写法才视为乘除（`N * 2`）。
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(', '[', '{':
			depth++
		case '>', ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case '+', '/', '%', '^', '|', '~', '!', '?':
			if depth == 0 {
				return true
			}
		case '-':
			if depth == 0 {
				return true
			}
		case '*':
			if depth == 0 && i > 0 && i+1 < len(s) && s[i-1] == ' ' && s[i+1] == ' ' {
				return true
			}
		}
	}
	return false
}

// bracketDepth 跟踪类型文本中各类括号的嵌套深度。
// 切分模板实参时，函数类型 `void(A, B)` 内的逗号不属于实参分隔符，
// 必须同时考虑 ()/[]/{} 深度（GAP-3）。
type bracketDepth struct {
	angle, paren, bracket, brace int
}

func (d *bracketDepth) step(c byte) {
	switch c {
	case '(':
		d.paren++
	case ')':
		if d.paren > 0 {
			d.paren--
		}
	case '[':
		d.bracket++
	case ']':
		if d.bracket > 0 {
			d.bracket--
		}
	case '{':
		d.brace++
	case '}':
		if d.brace > 0 {
			d.brace--
		}
	case '<':
		// 括号内的 < 是表达式比较符，不计入模板尖括号深度。
		if d.paren == 0 && d.bracket == 0 && d.brace == 0 {
			d.angle++
		}
	case '>':
		if d.paren == 0 && d.bracket == 0 && d.brace == 0 && d.angle > 0 {
			d.angle--
		}
	}
}

func (d *bracketDepth) topLevel() bool {
	return d.angle <= 0 && d.paren <= 0 && d.bracket <= 0 && d.brace <= 0
}

// AtLineStart 判断 src[i] 是否位于逻辑行首（其前仅有空白或位于文件/换行之后）。
// 行首判定在解析器与预处理规则中多处使用，'\r' 视为空白以兼容 CRLF。
func AtLineStart(src []byte, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch src[j] {
		case '\n':
			return true
		case ' ', '\t', '\r':
			continue
		default:
			return false
		}
	}
	return true
}

// PkgOf 返回 QN 的命名空间前缀（按 :: 切分，去掉最后一段）。
// 全局符号（无 ::）返回空。
func PkgOf(qn string) string {
	if i := strings.LastIndex(qn, QNSep); i > 0 {
		return qn[:i]
	}
	return ""
}

// IsTypeVariable 判断类型名是否为模板类型变量（单大写字母，如 T/E/S/K/V/U）。
// 这类符号不是真实类型依赖，解析时应跳过。
func IsTypeVariable(name string) bool {
	if len(name) != 1 {
		return false
	}
	c := name[0]
	return c >= 'A' && c <= 'Z'
}

// IsPackExpansion 判断类型名是否为参数包展开（Args... / T... / Signatures...）。
// 包展开不是可解析的具名类型，解析时应跳过。
func IsPackExpansion(name string) bool {
	return strings.HasSuffix(strings.TrimSpace(name), "...")
}

// TemplateParamNames 解析 `cpp.template.params` 文本（如 "<typename Dtype>"、
// "<typename K, typename V = int, int N = 8>"）中的模板参数名集合。
// 模板类型参数（Dtype/TypeParam/N）不是真实类型依赖，解析时应跳过，
// 不能因为其它文件存在同名 typedef 就绑定过去。
func TemplateParamNames(params string) map[string]bool {
	params = strings.TrimSpace(params)
	if params == "" || params == "<>" {
		return nil
	}
	params = strings.TrimSuffix(strings.TrimPrefix(params, "<"), ">")
	out := make(map[string]bool)
	for _, part := range splitTopLevel(params, ',') {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		// 去掉默认实参（顶层 '='）。
		if i := indexTopLevel(part, '='); i >= 0 {
			part = strings.TrimSpace(part[:i])
		}
		if name := lastIdentifier(part); name != "" {
			out[name] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// splitTopLevel 按顶层分隔符切分，忽略 <> () [] {} 内部的分隔符。
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(', '[', '{':
			depth++
		case '>', ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case sep:
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

// indexTopLevel 返回顶层字符 c 的位置，找不到返回 -1。
func indexTopLevel(s string, c byte) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(', '[', '{':
			depth++
		case '>', ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case c:
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// lastIdentifier 返回文本中最后一个标识符（模板参数名）。
func lastIdentifier(s string) string {
	last := ""
	cur := ""
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			cur += string(c)
			continue
		}
		if cur != "" {
			last = cur
			cur = ""
		}
	}
	if cur != "" {
		last = cur
	}
	return last
}

// NewExternalElement 构造 C/C++ 外部符号（IsFormExternal=true）。
// NamespaceQN 按 :: 拆分取前缀；无 :: 归 <external>。
func NewExternalElement(kind model.ElementKind, name, qualifiedName string) *model.CodeElement {
	return model.NewExternalElementSep(kind, name, qualifiedName, QNSep)
}

// isExpressionTypeText 判断类型文本是否为无法静态解析的表达式型类型。
func isExpressionTypeText(s string) bool {
	s = strings.TrimSpace(s)
	for _, kw := range []string{"typename ", "const ", "volatile "} {
		s = strings.TrimPrefix(s, kw)
	}
	for _, p := range []string{"decltype", "declval", "typeof", "__typeof__", "__typeof"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// NormalizeTypeText 归一化类型文本（去多余空白、* & 前空格）。
func NormalizeTypeText(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " *", "*")
	s = strings.ReplaceAll(s, " &", "&")
	return strings.Join(strings.Fields(s), " ")
}

// IsValidQualifiedTypeName 判断类型名是否为 `::` 分隔的合法标识符（允许 `$anon`）。
// 宏归一化后按原始字节取文本时，节点区间可能混入被置空的宏包裹符号
// （如 `UPB_PRIVATE(X)` 的 cast 类型读到 `X)`），这不是真实类型名，应拒绝。
func IsValidQualifiedTypeName(s string) bool {
	if s == "" {
		return false
	}
	for _, seg := range strings.Split(s, "::") {
		if seg == "" {
			return false
		}
		for i, r := range seg {
			if r == '_' || r == '$' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				continue
			}
			if i > 0 && r >= '0' && r <= '9' {
				continue
			}
			return false
		}
	}
	return true
}

// BaseTypeName 从类型文本提取可解析的类型名：
// 剥指针/引用/const/数组后缀/模板实参，保留 :: 限定。
// 例：const std::vector<int>& -> std::vector；Foo*[10] -> Foo
func BaseTypeName(s string) string {
	s = NormalizeTypeText(s)
	// 前导 `::` 表示全局作用域，不是类型名的一部分：统一剥除，避免同一外部
	// 类型出现 `::std::string` 与 `std::string` 两种 QN。
	s = strings.TrimPrefix(s, "::")
	// 表达式型类型文本（decltype/declval/typeof）没有可解析的类型名，
	// 直接返回空，避免把表达式原文当作外部类型 QN（GAP-2）。
	if isExpressionTypeText(s) {
		return ""
	}
	// 去掉类型关键字前缀：typename T::type / struct Node / enum Color / union U / class C
	// 与 const/volatile 前缀可任意顺序组合（const typename T::type），循环剥净。
	for {
		before := s
		for _, kw := range []string{"typename ", "struct ", "class ", "enum ", "union ", "const ", "volatile "} {
			s = strings.TrimPrefix(s, kw)
		}
		if s == before {
			break
		}
	}
	// const/typename 等前缀之后仍可能带前导 `::`（const ::std::string&）。
	s = strings.TrimPrefix(s, "::")
	s = StripArraySuffix(s)
	s = strings.ReplaceAll(s, "*", "")
	s = strings.ReplaceAll(s, "&", "")
	s = strings.TrimSpace(s)
	for _, q := range []string{"const", "volatile"} {
		s = strings.TrimSuffix(s, " "+q)
	}
	s = strings.TrimSpace(s)
	s = StripTemplateArgs(s)
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "::")
	// 依赖模板类型（typename Context::template partial<N-1>）在模板定义中
	// 没有具体类型，返回空，避免把 `Context::template partial` 当作外部类型。
	if IsDependentTemplateType(s) {
		return ""
	}
	// 函数类型 / 成员函数指针类型（void (...)、void (*)(int)、int ()）没有
	// 可解析的具名类型，返回空避免把整段类型语法当成外部类型 QN。
	// 但函数作用域前缀的 QN（localInLocal()::OuterLocal）是具名类型，需保留：
	// 仅当括号之后没有顶层 `::` 时才判定为函数类型。
	if strings.Contains(s, "(") && !hasTopLevelScopeAfterParen(s) {
		return ""
	}
	return s
}

// BaseClassName 归一化 C++ 基类名：剥离模板实参但保留其后的 :: 限定段。
// 与 BaseTypeName 不同，嵌套基类 `Outer<T>::Inner` 必须保留为 `Outer::Inner`，
// 否则会被截断成外层 `Outer`，导致 EXTEND 目标错误、OVERRIDE 丢失。
// 基类名不含指针/引用/cv，故只需处理模板实参与空白。
func BaseClassName(s string) string {
	return strings.TrimSpace(StripTemplateArgsKeepSuffix(NormalizeTypeText(s)))
}

// SplitParam 将 "int x" / "const char* s" / "std::vector<int> v" 拆为类型与名称。
// 名称恒为最后一个 token（若最后一个 token 是合法标识符且前面还有内容）。
func SplitParam(p string) (typePart, namePart string) {
	p = NormalizeTypeText(p)
	if p == "" {
		return "", ""
	}
	// 函数指针参数：int (*cb)(int) —— 名称在 (*name) 内。
	if i := strings.Index(p, "(*"); i >= 0 {
		rest := p[i+2:]
		if j := strings.Index(rest, ")"); j > 0 {
			return p[:i] + "(*)", rest[:j]
		}
	}
	// struct/union/class/enum + 单个标签名（如无名形参 `struct S`）：
	// 标签是类型的一部分，不是参数名。
	if f := strings.Fields(p); len(f) == 2 && IsTypeKeyword(f[0]) && isIdentifier(f[1]) {
		return p, ""
	}
	idx := strings.LastIndexAny(p, " \t")
	if idx < 0 {
		return p, ""
	}
	candidate := strings.TrimSpace(p[idx+1:])
	if candidate == "" || !isIdentifier(candidate) {
		return p, ""
	}
	return strings.TrimSpace(p[:idx]), candidate
}

// IsTypeKeyword 判断是否为 C/C++ 类型关键字。
func IsTypeKeyword(s string) bool {
	switch s {
	case "struct", "union", "class", "enum":
		return true
	}
	return false
}

// isIdentifier 判断是否为合法 C/C++ 标识符。
func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			continue
		}
		if i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}

// VexingInit 识别 most vexing parse 的变量构造声明器：
// `T x(Y(a, b));` 被 tree-sitter 解析为函数声明（唯一参数是「返回 Y、接收 a,b 的函数类型」），
// 但 `Y(a, b)` 实为构造实参，`x` 是变量。返回参数类型节点（Y）与实参列表节点（(a, b)）。
//
// 仅当参数类型是具名类型（非基本类型）且实参非空时成立：真正的函数类型参数
// （void f(int g(int)); / void f(int (int));）返回类型为基本类型，不受影响；
// 空实参（T x(Y());）是经典的函数声明，也不在此列。
func VexingInit(fd coreast.Node, src []byte) (typeNode, args coreast.Node, ok bool) {
	if fd == nil || fd.Kind() != "function_declarator" {
		return nil, nil, false
	}
	pl := fd.ChildByFieldName("parameters")
	if pl == nil || pl.NamedChildCount() == 0 {
		return nil, nil, false
	}
	// 单参数转换表达式形态：T x(Y(a)); —— 参数是「返回 Y、接收 a」的函数类型。
	// 不匹配时继续走下方「裸标识符参数」分支（T x(a); 在块作用域实为变量构造）。
	if pl.NamedChildCount() == 1 {
		p := pl.NamedChild(0)
		if p != nil && p.Kind() == "parameter_declaration" {
			t := p.ChildByFieldName("type")
			if t != nil {
				switch t.Kind() {
				case "type_identifier", "qualified_identifier", "template_type":
					var afd coreast.Node
					for i := 0; i < p.NamedChildCount(); i++ {
						if ch := p.NamedChild(i); ch != nil && ch.Kind() == "abstract_function_declarator" {
							afd = ch
							break
						}
					}
					if afd != nil {
						apl := afd.ChildByFieldName("parameters")
						if apl != nil && apl.NamedChildCount() > 0 {
							return t, apl, true
						}
					}
				}
			}
		}
	}
	// 裸标识符/函数调用参数形态：T x(a); / T x(a, b, c); / T x(f(), y); ——
	// tree-sitter 把「裸标识符 + 函数调用」实参解析成无名参数列表
	// （裸标识符是 type_identifier，调用是 type_identifier/template_type +
	// abstract_function_declarator）。该形态在块作用域实为变量构造；
	// 文件/类作用域的同形写法是函数原型，不重分类。
	decl := fd.Parent()
	if decl == nil || decl.Kind() != "declaration" || !inBlockScope(decl) {
		return nil, nil, false
	}
	base := decl.ChildByFieldName("type")
	if base == nil {
		return nil, nil, false
	}
	switch base.Kind() {
	case "type_identifier", "qualified_identifier", "template_type":
	default:
		return nil, nil, false
	}
	for i := 0; i < pl.NamedChildCount(); i++ {
		p := pl.NamedChild(i)
		if p == nil || p.Kind() != "parameter_declaration" || !isVexingValueArg(p, src) {
			return nil, nil, false
		}
	}
	return base, pl, true
}

// isVexingValueArg 判断参数声明是否是块作用域变量构造中的「值实参」形态：
//   - 裸名实参：`T x(a);` 的 a 解析为 type_identifier，`T x(E::NUM);` 的
//     E::NUM 解析为 qualified_identifier（值可为枚举常量/静态成员等）；
//   - 函数调用实参：`T x(f(), y);` 的 `f()` 被 tree-sitter 解析为
//     「返回 f、无参」的函数类型参数（type_identifier + abstract_function_declarator），
//     `f(a)` 同理。调用表达式不可能是参数类型，故按值处理；
//   - 下标实参：`T x(a[i]);` 的 `a[i]` 被解析为 type_identifier + abstract_array_declarator，
//     语义是下标表达式而非数组类型参数，按值处理。
func isVexingValueArg(p coreast.Node, src []byte) bool {
	switch p.NamedChildCount() {
	case 1:
		ch := p.NamedChild(0)
		return ch != nil && (ch.Kind() == "type_identifier" || ch.Kind() == "qualified_identifier")
	case 2:
		t := p.ChildByFieldName("type")
		if t == nil {
			return false
		}
		switch t.Kind() {
		case "type_identifier", "qualified_identifier", "template_type":
		default:
			return false
		}
		for i := 0; i < p.NamedChildCount(); i++ {
			if ch := p.NamedChild(i); ch != nil &&
				(ch.Kind() == "abstract_function_declarator" || ch.Kind() == "abstract_array_declarator") {
				return true
			}
		}
		// `new T` / `delete p` 表达式实参：tree-sitter 把关键字 new/delete
		// 当作参数类型（type_identifier），后跟一个 identifier 作为参数名。
		// 关键字不可能是类型名，故该参数是值实参而非函数原型形参。
		if t.Kind() == "type_identifier" {
			switch strings.TrimSpace(t.Utf8Text(src)) {
			case "new", "delete":
				return true
			}
		}
	}
	return false
}

// IsExpressionInitializedDecl 识别块作用域中「括号初始化器被解析成函数声明」
// 的变量声明：`const T& x(cond ? a : b);` / `T x(*this);`。
// 参数列表含表达式运算符（三元、this）时不是合法的参数类型。
func IsExpressionInitializedDecl(d coreast.Node, src []byte) bool {
	if d == nil {
		return false
	}
	// 声明器可能被引用/指针/括号声明器包裹，向下找到函数声明器。
	// reference_declarator 没有 declarator 字段，需按子节点类型查找内层声明器。
	fd := d
	for fd != nil && fd.Kind() != "function_declarator" {
		switch fd.Kind() {
		case "reference_declarator", "pointer_declarator", "init_declarator",
			"parenthesized_declarator":
			fd = innerDeclaratorNode(fd)
		default:
			return false
		}
	}
	if fd == nil || !inBlockScope(fd) {
		return false
	}
	pl := fd.ChildByFieldName("parameters")
	if pl == nil {
		return false
	}
	txt := GetNodeContent(pl, src)
	return (strings.Contains(txt, "?") && strings.Contains(txt, ":")) ||
		strings.Contains(txt, "this")
}

// innerDeclaratorNode 返回声明器节点包裹的内层声明器。
// 优先取 declarator 字段；reference_declarator 等无该字段时按子节点类型查找。
func innerDeclaratorNode(n coreast.Node) coreast.Node {
	if n == nil {
		return nil
	}
	if d := n.ChildByFieldName("declarator"); d != nil {
		return d
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "function_declarator", "reference_declarator", "pointer_declarator",
			"init_declarator", "parenthesized_declarator", "identifier":
			return ch
		}
	}
	return nil
}

// ThisOperatorCall 识别 tree-sitter 解析失败的显式运算符成员调用
// `this->operator!=(x)` / `this->operator*()`。
// 语法树把 function 字段退化为 `this`，运算符名落在 `->operatorX` 的 ERROR
// 子节点中。返回运算符名（如 "operator!="）与 ok。
func ThisOperatorCall(node coreast.Node, src []byte) (string, bool) {
	if node == nil || node.Kind() != "call_expression" {
		return "", false
	}
	fn := node.ChildByFieldName("function")
	if fn == nil || fn.Kind() != "this" {
		return "", false
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch == nil || ch.Kind() != "ERROR" {
			continue
		}
		for j := 0; j < ch.NamedChildCount(); j++ {
			op := ch.NamedChild(j)
			if op == nil || op.Kind() != "operator_name" {
				continue
			}
			if name := strings.TrimSpace(op.Utf8Text(src)); name != "" {
				return name, true
			}
		}
	}
	return "", false
}

// inBlockScope 判断声明节点是否位于函数体等块作用域内（而非文件/类作用域）。
// 用于区分多参数 most vexing parse（块作用域变量构造）与函数原型。
func inBlockScope(decl coreast.Node) bool {
	for cur := decl.Parent(); cur != nil; cur = cur.Parent() {
		switch cur.Kind() {
		case "compound_statement":
			return true
		case "class_specifier", "struct_specifier", "union_specifier",
			"translation_unit", "field_declaration", "namespace_definition":
			return false
		}
	}
	return false
}

// hasTopLevelScopeAfterParen 判断字符串在出现 `(` 之后是否还有括号深度为 0 的 `::`。
// 用于区分函数类型文本（`void (int)`）与函数作用域前缀的限定名（`f()::T`）。
func hasTopLevelScopeAfterParen(s string) bool {
	depth, sawParen := 0, false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
			sawParen = true
		case ')':
			depth--
		case ':':
			if sawParen && depth == 0 && i+1 < len(s) && s[i+1] == ':' {
				return true
			}
		}
	}
	return false
}
