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

// NewExternalElement 构造 C/C++ 外部符号（IsFormExternal=true）。
// NamespaceQN 按 :: 拆分取前缀；无 :: 归 <external>。
// 不复用 model.NewExternalElement（其按点号拆分，C++ QN 会拆错）。
func NewExternalElement(kind model.ElementKind, name, qualifiedName string) *model.CodeElement {
	pkg := "<external>"
	if i := strings.LastIndex(qualifiedName, QNSep); i > 0 {
		pkg = qualifiedName[:i]
	}
	return &model.CodeElement{
		Kind:           kind,
		Name:           name,
		QualifiedName:  qualifiedName,
		NamespaceQN:    pkg,
		IsFormExternal: true,
	}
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

// BaseTypeName 从类型文本提取可解析的类型名：
// 剥指针/引用/const/数组后缀/模板实参，保留 :: 限定。
// 例：const std::vector<int>& -> std::vector；Foo*[10] -> Foo
func BaseTypeName(s string) string {
	s = NormalizeTypeText(s)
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
	// 函数类型 / 成员函数指针类型（void (...)、void (*)(int)、int ()）没有
	// 可解析的具名类型，返回空避免把整段类型语法当成外部类型 QN。
	// 但函数作用域前缀的 QN（localInLocal()::OuterLocal）是具名类型，需保留：
	// 仅当括号之后没有顶层 `::` 时才判定为函数类型。
	if strings.Contains(s, "(") && !hasTopLevelScopeAfterParen(s) {
		return ""
	}
	return s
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
