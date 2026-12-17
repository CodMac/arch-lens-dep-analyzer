package helper

import "strings"

// IsFunctionPointerDeclType 判断完整声明类型是否为函数指针形态。
// 覆盖 `void (*)(int)`、带调用约定的 `void (CJSON_CDECL *)(size_t)`、
// 成员函数指针 `int (Svc::*)(void)`；排除数组指针 `int (*)[4]`。
func IsFunctionPointerDeclType(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '*' || s[i+1] != ')' {
			continue
		}
		j := i + 2
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j < len(s) && s[j] == '(' {
			return true
		}
	}
	return false
}

// FunctionPointerSignature 从完整声明类型提取函数指针签名（返回类型 + 参数类型）。
// 例：`void*(CJSON_CDECL *)(size_t size)` → `void*(size_t)`；
// `void (*)(int)` → `void(int)`。无法解析时返回空串。
func FunctionPointerSignature(declType string) string {
	ret, params, ok := splitFunctionPointerDecl(declType)
	if !ok {
		return ""
	}
	return ret + "(" + strings.Join(params, ",") + ")"
}

// FunctionPointerParamSig 返回函数指针签名的参数列表（含括号），用于方法 QN。
// 例：`void (*)(int, char*)` → `(int,char*)`。
func FunctionPointerParamSig(declType string) string {
	_, params, ok := splitFunctionPointerDecl(declType)
	if !ok {
		return ""
	}
	return "(" + strings.Join(params, ",") + ")"
}

// splitFunctionPointerDecl 拆分函数指针声明类型为返回类型与参数类型列表。
func splitFunctionPointerDecl(declType string) (string, []string, bool) {
	declType = strings.TrimSpace(declType)
	star := -1
	for i := 0; i+1 < len(declType); i++ {
		if declType[i] == '*' && declType[i+1] == ')' {
			j := i + 2
			for j < len(declType) && (declType[j] == ' ' || declType[j] == '\t') {
				j++
			}
			if j < len(declType) && declType[j] == '(' {
				star = i
				break
			}
		}
	}
	if star < 0 {
		return "", nil, false
	}
	// 回溯到包裹指针声明器的 '('。
	open := -1
	depth := 0
	for i := star + 1; i >= 0; i-- {
		switch declType[i] {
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
		return "", nil, false
	}
	ret := strings.TrimSpace(declType[:open])

	// 指针声明器组之后紧跟参数列表 '('。
	pOpen := -1
	for i := star + 2; i < len(declType); i++ {
		if declType[i] == '(' {
			pOpen = i
			break
		}
	}
	if pOpen < 0 {
		return ret, nil, true
	}
	depth = 0
	pClose := -1
	for i := pOpen; i < len(declType); i++ {
		switch declType[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				pClose = i
			}
		}
		if pClose >= 0 {
			break
		}
	}
	if pClose < 0 {
		return ret, nil, true
	}
	params := splitTopLevelParams(declType[pOpen+1 : pClose])
	out := make([]string, 0, len(params))
	for _, p := range params {
		// 参数列表中的注释（`(*fn_)( // 说明\n const T&, ...)`）不是类型文本，
		// 必须先剥离，否则会原样进入槽方法 QN 与 field.signature。
		if typ := stripFunctionPointerParamName(stripFunctionPointerComments(p)); typ != "" {
			out = append(out, typ)
		}
	}
	return ret, out, true
}

// stripFunctionPointerComments 去掉 `//` 行注释与 `/* ... */` 块注释，保留其余文本。
func stripFunctionPointerComments(s string) string {
	if !strings.Contains(s, "//") && !strings.Contains(s, "/*") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '/' && i+1 < len(s) && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			if i < len(s) {
				b.WriteByte(' ')
			}
			continue
		}
		if s[i] == '/' && i+1 < len(s) && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			i++ // 跳过 '/'
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// stripFunctionPointerParamName 去掉函数指针签名中的形参名，只保留类型。
// 注意不能先 NormalizeTypeText（它会把 "void *pointer" 压成 "void*pointer"，
// 使形参名与类型粘连），必须先按空白切掉末尾标识符再归一化。
func stripFunctionPointerParamName(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "void" {
		return ""
	}
	if strings.Contains(p, "(*") {
		// 形参本身是函数指针：名称在 (*name) 内，保留完整类型形态。
		return StripTemplateArgsKeepSuffix(NormalizeTypeText(p))
	}
	// 末尾标识符即形参名；其前可以是空白或 * / &（void *pointer / char **argv）。
	end := len(p)
	for end > 0 && (p[end-1] == ' ' || p[end-1] == '\t') {
		end--
	}
	start := end
	for start > 0 && isIdentChar(p[start-1]) {
		start--
	}
	if start > 0 && start < end {
		cand := p[start:end]
		prev := p[start-1]
		if (prev == ' ' || prev == '\t' || prev == '*' || prev == '&') && !isTypeKeyword(cand) {
			return StripTemplateArgsKeepSuffix(NormalizeTypeText(p[:start]))
		}
	}
	return StripTemplateArgsKeepSuffix(NormalizeTypeText(p))
}

func isIdentChar(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// splitTopLevelParams 按顶层逗号切分参数列表（忽略括号/尖括号内的逗号）。
func splitTopLevelParams(s string) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '<':
			depth++
		case ')', ']', '>':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	if start <= len(s) {
		out = append(out, s[start:])
	}
	return out
}
