package declarator

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// builtinTypeWord 是可能出现在多词类型末尾的内置类型关键字。
var builtinTypeWord = map[string]bool{
	"void": true, "bool": true, "char": true, "short": true, "int": true,
	"long": true, "float": true, "double": true, "signed": true, "unsigned": true,
	"wchar_t": true, "char8_t": true, "char16_t": true, "char32_t": true,
	"size_t": true, "ssize_t": true, "auto": true,
}

// ParamTypeOnly 从 "int x" 提取 "int"。
func ParamTypeOnly(p string) string {
	p = helper.NormalizeTypeText(p)
	if i := strings.LastIndexAny(p, " \t"); i > 0 {
		candidate := strings.TrimSpace(p[i+1:])
		if candidate != "" && !strings.ContainsAny(candidate, "*&[]<>,()") {
			// 多词内置/限定类型（`const int`、`unsigned long`、`long long`）的
			// 末词是类型本身而非参数名，不能剥离，否则类型退化成 `const`。
			if builtinTypeWord[candidate] || candidate == "const" || candidate == "volatile" {
				return p
			}
			return strings.TrimSpace(p[:i])
		}
	}
	return p
}

// IsAnonymousTypeText 判断类型文本是否为匿名 struct/union/class/enum 定义
// （typedef struct { ... } Point; 的底层文本）。
func IsAnonymousTypeText(s string) bool {
	s = strings.TrimSpace(s)
	for _, kw := range []string{"struct", "union", "class", "enum"} {
		if !strings.HasPrefix(s, kw) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(s, kw))
		return strings.HasPrefix(rest, "{") || strings.HasPrefix(rest, ":")
	}
	return false
}
