package declarator

import (
	"regexp"
	"sort"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// elaboratedTypeRe 匹配参数签名中的 elaborated-type 关键字前缀（struct/enum/union/class）。
var elaboratedTypeRe = regexp.MustCompile(`\b(?:struct|class|enum|union)[ \t]+`)

// nonTypeSpecifierRe 匹配语义上不属于类型、但会被 tree-sitter 并入类型节点文本的
// 声明说明符。典型：`unsigned constexpr f()` 被解析为单个 sized_type_specifier
// "unsigned constexpr"（constexpr 被吸收进类型节点），若原样进入 return_type /
// return_decl_type，类型解析失败（return_type_with_qn 为空、RETURN 丢失）。
// constexpr/consteval/constinit 恒不是类型的一部分，任何位置都应剥离。
var nonTypeSpecifierRe = regexp.MustCompile(`\b(?:constexpr|consteval|constinit)\b`)

// typeQualifierRank 定义基类型 cv/原子限定符的规范化顺序（限定符整体前置）。
// 仅对基类型区（首个 * & [ 之前、且不含 < ( 的文本）生效。
var typeQualifierRank = map[string]int{"const": 0, "volatile": 1, "_Atomic": 2}

// typeSpecifierRank 定义内置类型说明符关键字的规范化顺序：符号性 → 长度 → 基础类型。
// C/C++ 允许同一类型有多种等价拼写（`long unsigned` / `unsigned long`、
// `int unsigned` / `unsigned int`），tree-sitter 按源码原样输出，
// 不规范化会得到不同的签名 QN（decl/def 不配对）。
var typeSpecifierRank = map[string]int{
	"signed": 10, "unsigned": 10,
	"short": 20, "long": 20,
	"char": 30, "int": 30, "float": 30, "double": 30, "bool": 30,
	"void": 30, "auto": 30, "wchar_t": 30,
	"char8_t": 30, "char16_t": 30, "char32_t": 30,
}

// NormalizeTypeText 归一化类型文本：去掉 * & 前空格，剥离被并入类型文本的
// 非类型声明说明符（constexpr/consteval/constinit），并把基类型区规范为
// 「限定符前置 + 内置说明符定序」（见 canonicalizeBaseQualifiers）。
//
// 用于记录「原文类型」的 Mores（raw type / underlying / 基类 / 返回类型 / 参数签名），
// 保留模板实参。cv 规范化的必要性：tree-sitter 把「内置类型 + 后置限定符」
// （`unsigned const`）并入单个 sized_type_specifier，若不规范化，`unsigned const`
// 与 `const unsigned` 会得到不同的签名 QN（decl/def 不配对、重载与返回类型解析失败）。
func NormalizeTypeText(s string) string {
	s = strings.TrimSpace(s)
	s = nonTypeSpecifierRe.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, " *", "*")
	s = strings.ReplaceAll(s, " &", "&")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, " [", "[")
	return canonicalizeBaseQualifiers(s)
}

// canonicalizeBaseQualifiers 把基类型区规范为与书写顺序无关的形式：
//   - const/volatile/_Atomic 移动到类型关键字之前（`unsigned const` → `const unsigned`、
//     `unsigned long const` → `const unsigned long`、`char const*` → `const char*`）；
//   - 内置说明符按「符号性 → 长度 → 基础类型」排序（`long unsigned` → `unsigned long`、
//     `int unsigned` → `unsigned int`、`long long unsigned` → `unsigned long long`）。
//
// 保护边界：
//   - 含 `<`（模板实参）或 `(`（函数类型 / decltype）时整串不动——限定符可能属于
//     模板实参或函数返回类型，移动会改变语义；
//   - 只在首个 `*`/`&`/`[` 之前的基类型区重排——`T* const` / `T& const` 是
//     「指针/引用自身的限定」，限定符在其后，不属于基类型，绝不能前置。
func canonicalizeBaseQualifiers(s string) string {
	if s == "" || strings.ContainsAny(s, "<(") {
		return s
	}
	cut := len(s)
	if i := strings.IndexAny(s, "*&["); i >= 0 {
		cut = i
	}
	base, rest := s[:cut], s[cut:]
	fields := strings.Fields(base)
	var quals, others []string
	for _, f := range fields {
		if _, ok := typeQualifierRank[f]; ok {
			quals = append(quals, f)
		} else {
			others = append(others, f)
		}
	}
	if len(quals) == 0 && !reorderableSpecifiers(others) {
		return s
	}
	sort.SliceStable(quals, func(i, j int) bool { return typeQualifierRank[quals[i]] < typeQualifierRank[quals[j]] })
	if reorderableSpecifiers(others) {
		sort.SliceStable(others, func(i, j int) bool { return typeSpecifierRank[others[i]] < typeSpecifierRank[others[j]] })
	}
	return strings.Join(append(quals, others...), " ") + rest
}

// reorderableSpecifiers 判断基类型区的非限定词是否全部为已知内置类型说明符。
// 只有全集命中才重排——含用户类型/elaborated 关键字（struct Foo、std::size_t）时
// 顺序无等价语义，保持原样，避免误动。
func reorderableSpecifiers(fields []string) bool {
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		if _, ok := typeSpecifierRank[f]; !ok {
			return false
		}
	}
	return true
}

// NormalizeParamType 归一化**参数签名**中的类型文本：
//   - 剥离模板实参并保留其后的指针/引用/数组后缀（Blob<Dtype>* → Blob*）；
//   - 压缩空白、去掉 * & 与 [ 前的空格（const char * → const char*）。
//
// 关键字间的空格（const char、unsigned int）按规范保留。
func NormalizeParamType(s string) string {
	s = helper.StripTemplateArgsKeepSuffix(s)
	s = NormalizeTypeText(s)
	// 依赖类型前缀 typename 不是签名的一部分（typename T::type -> T::type）；
	// const/volatile 是类型限定符，必须保留。
	s = strings.ReplaceAll(s, "typename ", "")
	// elaborated-type 关键字（struct/enum/union/class）不是类型名的一部分：
	// 声明侧 `struct SigPoint` 与定义侧 `SigPoint` 必须得到相同签名 QN（§8.3）。
	return elaboratedTypeRe.ReplaceAllString(s, "")
}
