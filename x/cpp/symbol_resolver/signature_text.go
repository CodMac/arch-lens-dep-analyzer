package symbol_resolver

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// NormalizeVarSigType 归一化变量 ImplLink 签名中的类型文本：剥离 elaborated-type 关键字
// （struct/class/enum/union），使 `extern struct X v;` 与 `X v;` 可配对。
// 匿名类型（`struct { ... }`）不剥离，保留其原文用于区分。
func NormalizeVarSigType(raw string) string {
	s := strings.TrimSpace(raw)
	for {
		trimmed := s
		for _, kw := range []string{"struct ", "class ", "enum ", "union "} {
			if strings.HasPrefix(s, kw) {
				rest := s[len(kw):]
				if rest != "" && rest[0] != '{' {
					s = strings.TrimSpace(rest)
				}
				break
			}
		}
		if s == trimmed {
			return s
		}
	}
}

// CanonicalParamType 生成参数类型的规范化文本：
// 基类型取 WithQN（别名展开 / tag 剥离 / 指针引用数组剥离后的 QN），
// 限定符（const/volatile/指针/引用/数组）从原始文本补回，数组按指针退化。
func CanonicalParamType(raw, withQN string) string {
	rawType := canonicalParamTypeOnly(raw)
	base := ""
	if withQN != "" {
		base = canonicalParamTypeOnly(withQN)
	}
	if base == "" || strings.ContainsAny(base, "*&[]()") {
		base = helper.BaseTypeName(rawType)
	}
	if base == "" {
		return rawType
	}
	base = CanonicalPrimitive(base)
	ptrs := strings.Count(rawType, "*") + strings.Count(rawType, "[")
	refs := strings.Count(rawType, "&")
	var b strings.Builder
	if HasWord(rawType, "const") {
		b.WriteString("const ")
	}
	b.WriteString(base)
	b.WriteString(strings.Repeat("*", ptrs))
	b.WriteString(strings.Repeat("&", refs))
	if HasWord(rawType, "volatile") {
		b.WriteString(" volatile")
	}
	return b.String()
}

// canonicalParamTypeOnly 从 "int x" 提取 "int"（ImplLink 签名的历史口径）。
// 与 declarator.ParamTypeOnly 的差别：不保护多词内置类型末词，保持既有签名行为。
func canonicalParamTypeOnly(p string) string {
	p = helper.NormalizeTypeText(p)
	if i := strings.LastIndexAny(p, " \t"); i > 0 {
		candidate := strings.TrimSpace(p[i+1:])
		if candidate != "" && !strings.ContainsAny(candidate, "*&[]<>,()") {
			return strings.TrimSpace(p[:i])
		}
	}
	return p
}

// CanonicalPrimitive 归一化基本类型的等价拼写：
// `unsigned`→`unsigned int`、`signed`→`int`、`long`/`long int`→`long`、
// `unsigned long int`→`unsigned long`、`short int`→`short` 等。
func CanonicalPrimitive(s string) string {
	if !helper.IsPrimitive(s) {
		return s
	}
	fields := strings.Fields(s)
	has := func(w string) bool {
		for _, f := range fields {
			if f == w {
				return true
			}
		}
		return false
	}
	if len(fields) == 1 {
		switch fields[0] {
		case "unsigned":
			return "unsigned int"
		case "signed":
			return "int"
		}
		return s
	}
	if has("void") || has("float") || has("double") || has("bool") || has("wchar_t") {
		return s
	}
	longCount := 0
	for _, f := range fields {
		if f == "long" {
			longCount++
		}
	}
	var base string
	switch {
	case has("char"):
		base = "char"
	case has("short"):
		base = "short"
	case longCount >= 2:
		base = "long long"
	case longCount == 1:
		base = "long"
	default:
		base = "int"
	}
	if has("unsigned") {
		return "unsigned " + base
	}
	if has("signed") && base == "char" {
		return "signed char"
	}
	return base
}

// HasWord 判断类型文本中是否含指定关键字 token。
func HasWord(s, word string) bool {
	for _, f := range strings.Fields(s) {
		if f == word {
			return true
		}
	}
	return false
}

// StripParamList 去掉 QN 尾部的参数列表：`ns::C::f(int)` → `ns::C::f`，
// `C::operator()()` → `C::operator()`。非函数 QN 原样返回。
func StripParamList(qn string) string {
	if !strings.HasSuffix(qn, ")") {
		return qn
	}
	depth := 0
	for i := len(qn) - 1; i >= 0; i-- {
		switch qn[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				return qn[:i]
			}
		}
	}
	return qn
}

// SplitTrailingQualifier 把 QN 拆成「参数列表结尾部分」与「cv/ref 限定符后缀」：
// `C::f(int) const` → (`C::f(int)`, ` const`)。
func SplitTrailingQualifier(qn string) (string, string) {
	i := strings.LastIndex(qn, ")")
	if i < 0 || i == len(qn)-1 {
		return qn, ""
	}
	return qn[:i+1], qn[i+1:]
}

// ResolveBaseTypeQN 把基类名解析为全局类型 QN：先按当前 namespace 补全，再全局精确/短名。
func (r *SymbolResolver) ResolveBaseTypeQN(gc core.GlobalContext, ownerQN, base string) string {
	// 基类名用 BaseClassName：保留嵌套基类的 `::Inner` 段（`Outer<T>::Inner`）。
	base = helper.BaseClassName(base)
	if base == "" {
		return ""
	}
	// 相对名先按当前作用域补全（含相对限定名，如 `Holder<T>::Callback` → `st::Holder::Callback`），
	// 再回退全局精确 QN。只对非限定名补全会漏掉嵌套基类，导致 OVERRIDE 丢失。
	if ns := helper.PkgOf(ownerQN); ns != "" {
		if entry, ok := gc.FindByQualifiedName(helper.BuildQN(ns, base)); ok && isBaseTypeElem(entry.Element) {
			return entry.Element.QualifiedName
		}
	}
	if entry, ok := gc.FindByQualifiedName(base); ok && isBaseTypeElem(entry.Element) {
		return entry.Element.QualifiedName
	}
	if !strings.Contains(base, helper.QNSep) {
		var found string
		for _, def := range gc.FindByShortName(base) {
			if !isBaseTypeElem(def.Element) {
				continue
			}
			if found != "" && found != def.Element.QualifiedName {
				return "" // 歧义
			}
			found = def.Element.QualifiedName
		}
		return found
	}
	return ""
}

// isBaseTypeElem 判定元素是否可作为基类目标（类/结构体）。
func isBaseTypeElem(e *model.CodeElement) bool {
	switch e.Kind {
	case model.Class, model.Struct:
		return true
	}
	return false
}
