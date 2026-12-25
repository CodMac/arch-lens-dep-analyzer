// Package helper 提供 Java 语言的通用解析辅助能力。
package helper

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javactx "github.com/CodMac/arch-lens-dep-analyzer/x/java/context"
)

// GetNodeContent 返回 AST 节点的源码文本（nil 安全）。
func GetNodeContent(n coreast.Node, src []byte) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(src)
}

// IsCommentKind 判断节点是否为注释（line_comment / block_comment）。
// tree-sitter 把注释作为具名「extra」节点插入语法树，遍历 formal_parameters、
// class_body 等的 NamedChild 时若不过滤，会把注释误当成声明（如参数列表内
// 的行注释被当成一个参数）。
func IsCommentKind(kind string) bool {
	return kind == "line_comment" || kind == "block_comment"
}

// FindNearestKind 自 n 起向上查找第一个匹配 kind 的祖先节点（含自身），
// 遇到语句边界或 class_body 即停。
func FindNearestKind(n coreast.Node, kinds ...string) coreast.Node {
	for curr := n; curr != nil; curr = curr.Parent() {
		for _, k := range kinds {
			if curr.Kind() == k {
				return curr
			}
		}
		if strings.HasSuffix(curr.Kind(), "_statement") || curr.Kind() == "class_body" {
			break
		}
	}
	return nil
}

// MatchLocation 判断 AST 节点位置是否与元素位置一致。
func MatchLocation(n coreast.Node, ele *model.CodeElement) bool {
	if n == nil || ele == nil || ele.Location == nil {
		return false
	}
	sp := n.StartPoint()
	ep := n.EndPoint()
	return (sp.Row+1 == ele.Location.StartLine) &&
		(ep.Row+1 == ele.Location.EndLine) &&
		(sp.Column == ele.Location.StartColumn) &&
		(ep.Column == ele.Location.EndColumn)
}

// IsPotentialClassName 判断字符串是否可能是类名（首字母大写且非 this/super）。
func IsPotentialClassName(s string) bool {
	if s == "" || s == "this" || s == "super" {
		return false
	}
	if strings.Contains(s, "(") {
		return false
	}
	parts := strings.Split(s, ".")
	last := parts[len(parts)-1]
	if len(last) > 0 && last[0] >= 'A' && last[0] <= 'Z' {
		return true
	}
	return false
}

// Contains 判断字符串切片是否包含目标。
func Contains(s []string, str string) bool {
	for _, v := range s {
		if v == str {
			return true
		}
	}
	return false
}

// ExtractParamType 从参数原始文本中提取类型部分。
// 参数形态多样：类型+名字（"String name"）、带泛型（"StateMachine<A, B> stateMachine"）、
// 带修饰符（"@Deprecated final String path"）、可变参数（"Object... args"）。
// 算法：参数名恒为最后一个 token，类型为其前全部内容；再剥离 final 与 @ 注解前缀
// （保留泛型与 "..."，由调用方 Clean 处理）。
func ExtractParamType(p string) string {
	parts := strings.Fields(p)
	if len(parts) < 2 {
		return p
	}
	// 参数名 = 最后一个 token（可能带 "..."，如 "Object... args" 的 "args"）。
	typePart := strings.Join(parts[:len(parts)-1], " ")

	var kept []string
	for _, tok := range strings.Fields(typePart) {
		if tok == "final" {
			continue
		}
		kept = append(kept, tok)
	}
	// 剥离 type-use 注解（`byte @Nullable []` -> `byte[]`、
	// `com.x.@Nullable Y` -> `com.x.Y`），避免泄漏进参数类型/QN（E1）。
	return StripTypeUseAnnotations(strings.Join(kept, " "))
}

// StripTypeUseAnnotations 剥离类型文本中的 type-use 注解，保留底层类型与数组/变长后缀。
//   - byte @Nullable []                  -> byte[]
//   - com.google.protobuf.@Nullable X    -> com.google.protobuf.X
//   - E @Nullable []                     -> E[]
//   - @Nullable String                   -> String
//
// 注解可能出现在类型限定名中间（`com.google.protobuf.@Nullable MessageOrBuilder`）、
// 数组维度上（`byte @Nullable []`）或类型前（`@Nullable String`），三种位置都要剥离，
// 否则会泄漏进方法参数 QN（E1），破坏重载解析。
func StripTypeUseAnnotations(t string) string {
	var b strings.Builder
	stripped := false
	for i := 0; i < len(t); {
		if t[i] != '@' {
			b.WriteByte(t[i])
			i++
			continue
		}
		stripped = true
		// 跳过 @ 与注解限定名（含点分）。
		i++
		for i < len(t) && (isIdentChar(t[i]) || t[i] == '.') {
			i++
		}
		// 跳过注解实参（如 @JsonSubTypes({...})），按括号配对。
		if i < len(t) && t[i] == '(' {
			depth := 0
			for ; i < len(t); i++ {
				if t[i] == '(' {
					depth++
				} else if t[i] == ')' {
					depth--
					if depth == 0 {
						i++
						break
					}
				}
			}
		}
	}
	// 无注解时仍要归一化数组维度的空白：源码 `byte []` / `int [ ]` 必须
	// 产出规范 QN `byte[]` / `int[]`（docs/qn-format.md）。其余空白（如泛型
	// 实参逗号后的空格）保持原样，避免无谓改写既有 raw_type 文本。
	if !stripped {
		return normalizeArrayBrackets(t)
	}
	return normalizeTypeSpacing(b.String())
}

// normalizeArrayBrackets 删除数组维度周围的空白：
// `byte []` -> `byte[]`、`int [ ] [ ]` -> `int[][]`、`List<byte []>` -> `List<byte[]>`。
// 只在文本含 `[` 时生效；不含数组维度时原样返回，保留其它空白契约。
func normalizeArrayBrackets(t string) string {
	if !strings.Contains(t, "[") {
		return t
	}
	var b strings.Builder
	for i := 0; i < len(t); i++ {
		c := t[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			j := i
			for j < len(t) && (t[j] == ' ' || t[j] == '\t' || t[j] == '\n' || t[j] == '\r') {
				j++
			}
			var prev, next byte
			if b.Len() > 0 {
				s := b.String()
				prev = s[len(s)-1]
			}
			if j < len(t) {
				next = t[j]
			}
			if prev == '[' || next == '[' {
				// 数组维度内部/之前的空白删除：`byte []`->`byte[]`、`[ ]`->`[]`。
				// 注意 `]` 之后的参数名分隔空格必须保留（`String[] keys`）。
				i = j - 1
				continue
			}
			b.WriteByte(' ')
			i = j - 1
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// isIdentChar 判断是否为 Java 标识符字符。
func isIdentChar(c byte) bool {
	return c == '_' || c == '$' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// normalizeTypeSpacing 归一化类型文本中的空白：`byte []` -> `byte[]`、
// `a . b` -> `a.b`、`Map ,List` -> `Map,List`，并压缩连续空格。
func normalizeTypeSpacing(t string) string {
	var b strings.Builder
	pendingSpace := false
	last := byte(0)
	prevLast := byte(0)
	for i := 0; i < len(t); i++ {
		c := t[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			pendingSpace = true
			continue
		}
		if pendingSpace && b.Len() > 0 {
			switch {
			case c == '[' || c == ']' || c == '.' || c == ',' || c == ')':
				// 紧贴前一个字符，不写空格。
			case last == '.' && prevLast != '.':
				// 注解被剥离后残留的空格（`com.x.@A Y` -> `com.x. Y`）紧贴。
				// 排除变长参数省略号（`Object... rest` 的第二个/第三个点）。
			case last == '<' || last == '(':
				// 泛型/括号后残留的空格同样紧贴。
			default:
				b.WriteByte(' ')
			}
		}
		pendingSpace = false
		b.WriteByte(c)
		prevLast, last = last, c
	}
	return strings.TrimSpace(b.String())
}

// StripGenericArgs 剥离类型文本中的泛型实参，保留其后的数组/变长后缀。
//   - List<String>            -> List
//   - Class<?>[]              -> Class[]
//   - Class<?>...             -> Class...
//   - Map<String,List<Int>>[] -> Map[]
//
// 不能用 strings.Split(t, "<")[0]：那会把 `>` 之后的 `[]` / `...` 一并丢弃，
// 导致 `f(Class<?>[])` 与 `f(Class<?>)` 压成同一个 QN（重载被压平）。
func StripGenericArgs(t string) string {
	var b strings.Builder
	depth := 0
	for _, r := range t {
		switch r {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// Clean 清洗类型/符号文本：去掉 new/extends/super 前缀、泛型、参数括号、数组尾缀等。
//
// 关键顺序：先剥离泛型实参（嵌套感知），再处理通配符关键字前缀。
// 否则 `ServiceHelper<..., Set<? super SomeEnum>>` 会因包含 `super ` 被截断成
// `SomeEnum>>>`，最终误解析为 SomeEnum（而非 ServiceHelper）。
// 通配符/前缀剥离只对“整串以 ? / extends / super 开头”生效，不会误伤泛型内部。
func Clean(s string) string {
	// type-use 注解可修饰继承子句/泛型实参/数组维度上的类型（`extends @Marker Base`、
	// `Foo<@Marker Bar>`、`String @Marker []`）。不剥离会得到 `Marker Base` 之类
	// 非法类型文本，父类型解析/重载比较全部失败。整串只有注解时保留旧行为
	// （退化为去掉前导 `@`），避免把注解名本身清洗成空串。
	if strings.Contains(s, "@") {
		if stripped := StripTypeUseAnnotations(s); strings.TrimSpace(stripped) != "" {
			s = stripped
		}
	}
	s = strings.TrimPrefix(s, "@")
	s = strings.TrimPrefix(s, "new ")
	s = StripGenericArgs(s)
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "?")
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "extends "); ok {
		s = rest
	} else if rest, ok := strings.CutPrefix(s, "super "); ok {
		s = rest
	}
	s = strings.Split(s, "(")[0]
	s = strings.TrimSuffix(s, "...")
	// 源码里的类型文本可以跨行并在 `.` 两侧留空白（protobuf 生成代码常见：
	// `(akka...ReplicatedEventSourcing\n    .Snapshot)`）；不归一会让 QN 查找与
	// 重载类型比较因字符串不等而失败。
	s = NormalizeTypeWhitespace(s)
	return strings.TrimSpace(strings.TrimRight(s, "> ,[]"))
}

// NormalizeTypeWhitespace 折叠类型文本中的换行/制表/连续空白，并移除点号两侧空白。
func NormalizeTypeWhitespace(s string) string {
	if !strings.ContainsAny(s, "\n\r\t ") {
		return s
	}
	s = strings.Join(strings.Fields(s), " ")
	// 保护变长参数 `...`：否则 ". " 规则会把 `String[]... s` 粘成 `String[]...s`。
	s = strings.ReplaceAll(s, "...", "\x00")
	s = strings.ReplaceAll(s, " .", ".")
	s = strings.ReplaceAll(s, ". ", ".")
	s = strings.ReplaceAll(s, "\x00", "...")
	return s
}

// NormalizeTypeText 统一类型文本的声明侧归一化：剥离 type-use 注解并折叠空白。
// 所有把源码片段写入 QN/Mores 的类型提取点都应走这里，避免跨行全限定类型
// （protobuf 生成代码常见）把换行带进方法 QN / parameters_with_qn。
func NormalizeTypeText(s string) string {
	return NormalizeTypeWhitespace(StripTypeUseAnnotations(s))
}

// SplitArraySuffix 拆出类型文本尾部的数组维度后缀，返回基类型与规范化的 `[]` 串。
// 数组维度是 Java 重载签名的一部分（`put(byte)` 与 `put(byte[])` 是不同方法），
// 任何用于重载消歧/类型比较的清洗都必须保留它。
//
//	byte[]              -> byte, []
//	String [][]         -> String, [][]
//	List<String>[]      -> List<String>, []
//	byte @Nullable []   -> 交给 StripTypeUseAnnotations 先行处理
func SplitArraySuffix(s string) (base, suffix string) {
	s = strings.TrimSpace(s)
	for {
		t := strings.TrimRight(s, " ")
		if !strings.HasSuffix(t, "]") {
			break
		}
		i := strings.LastIndex(t, "[")
		if i < 0 || strings.TrimSpace(t[i+1:len(t)-1]) != "" {
			break
		}
		suffix = "[]" + suffix
		s = strings.TrimSpace(t[:i])
	}
	return s, suffix
}

// CleanPreserveArray 与 Clean 相同，但保留数组维度与变长 `...` 语义：
// 变长 `...` 归一为元素类型（重载比较时按元素类型计），数组维度原样保留。
//
//	byte[]           -> byte[]
//	String [][]      -> String[][]
//	java.lang.Object... -> java.lang.Object
func CleanPreserveArray(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "...")
	base, suffix := SplitArraySuffix(s)
	return Clean(base) + suffix
}

// IsPrimitiveType 判断是否为 Java 基本类型。
func IsPrimitiveType(t string) bool {
	pt := []string{"int", "long", "double", "float", "boolean", "char", "byte", "short", "void"}
	return Contains(pt, t)
}

// IsBoxedPrimitive 判断是否为基本类型的包装类短名。
func IsBoxedPrimitive(t string) bool {
	bt := []string{"Integer", "Long", "Double", "Float", "Boolean", "Character", "Byte", "Short", "Void"}
	return Contains(bt, t)
}

// IsTypeVariable 判断字符串是否为泛型类型变量（单大写字母，如 T/E/S/K/V）。
// 泛型类型变量不是真实类型依赖，不应产外部 Class。
func IsTypeVariable(s string) bool {
	if len(s) != 1 {
		return false
	}
	return s[0] >= 'A' && s[0] <= 'Z'
}

// PackageNameOf 返回文件上下文声明的包名；非 Java 上下文（未实现
// javactx.PackageAwareFileContext）返回空串。
func PackageNameOf(fc core.FileContext) string {
	if pfc, ok := fc.(javactx.PackageAwareFileContext); ok {
		return pfc.PackageName()
	}
	return ""
}

// PkgOf 从全限定 QN 提取包前缀（最后一段点号之前部分）。
// 无点号或异常时返回 <external>，确保外部符号总能归入一个包。
func PkgOf(qn string) string {
	if i := strings.LastIndex(qn, "."); i > 0 {
		return qn[:i]
	}
	return "<external>"
}

// HasMethodParameterInfo 从方法元素的 Mores 中读取参数类型 QN 列表。
func MethodParamsQN(elem interface{ GetMores() map[string]interface{} }) []string {
	return nil // 占位，实际使用处直接访问 Mores
}

// ExtractMoresString 从 Mores 字典安全读取字符串值。
func ExtractMoresString(mores map[string]interface{}, key string) string {
	if mores == nil {
		return ""
	}
	if v, ok := mores[key].(string); ok {
		return v
	}
	return ""
}

// ExtractMoresStrings 从 Mores 字典安全读取字符串切片值。
func ExtractMoresStrings(mores map[string]interface{}, key string) []string {
	if mores == nil {
		return nil
	}
	if v, ok := mores[key].([]string); ok {
		return v
	}
	return nil
}

// ExtractMoresBool 从 Mores 字典安全读取布尔值。
func ExtractMoresBool(mores map[string]interface{}, key string) bool {
	if mores == nil {
		return false
	}
	if v, ok := mores[key].(bool); ok {
		return v
	}
	return false
}
