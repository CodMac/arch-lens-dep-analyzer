// Package jdk 封装常见 JDK 标准库方法的最小返回类型知识。
package jdk

import (
	"strings"

	jtypes "github.com/CodMac/arch-lens-dep-analyzer/x/java/types"
)

// KnownJdkReturnType 返回 JDK 常见方法在给定接收者类型下的返回类型。
//
// 外部符号（JDK/第三方）的方法没有 MethodReturnType Mores，实参类型推断因此
// 退化为 unknown，进而让同元数的重载候选按声明顺序决胜——常见后果是调用者
// 命中自身（自环）或 primitive/包装、数组/引用之间选错。
//
// 这里维护一份**最小**的标准库返回类型知识表，仅服务于实参类型推断：
//   - 包装类型拆箱：`Integer.intValue()` -> int（Number 系全部覆盖）；
//   - Object/Throwable/String/集合的常用方法；
//   - 静态工厂/解析方法（`Integer.parseInt` 等）。
//
// 表项必须是确定的标准库签名；未知方法返回 ("", false)，由调用方保持 unknown。
// 不参与元素/关系产出，避免把推断知识写入模型。
func KnownJdkReturnType(receiverType, method string) (string, bool) {
	// 与接收者无关的高置信拆箱方法：Number 及其子类。
	switch method {
	case "intValue":
		return "int", true
	case "longValue":
		return "long", true
	case "shortValue":
		return "short", true
	case "byteValue":
		return "byte", true
	case "floatValue":
		return "float", true
	case "doubleValue":
		return "double", true
	case "charValue":
		return "char", true
	case "booleanValue":
		return "boolean", true
	}

	base := simpleTypeBase(receiverType)
	switch base {
	case "Object":
		switch method {
		case "toString":
			return "String", true
		case "hashCode":
			return "int", true
		case "getClass":
			return "java.lang.Class", true
		case "equals":
			return "boolean", true
		}
	case "Throwable", "Exception", "RuntimeException", "Error":
		switch method {
		case "getMessage", "toString", "getLocalizedMessage":
			return "String", true
		case "getCause", "fillInStackTrace":
			return "java.lang.Throwable", true
		case "getStackTrace":
			return "java.lang.StackTraceElement[]", true
		case "getSuppressed":
			return "java.lang.Throwable[]", true
		}
	case "String":
		switch method {
		case "valueOf", "format", "join":
			return "String", true
		case "length", "hashCode", "indexOf", "lastIndexOf", "compareTo":
			return "int", true
		case "isEmpty", "equals", "equalsIgnoreCase", "startsWith", "endsWith", "contains", "matches":
			return "boolean", true
		case "charAt":
			return "char", true
		case "trim", "strip", "toString", "substring", "toLowerCase", "toUpperCase", "replace", "concat", "intern":
			return "String", true
		case "getBytes":
			return "byte[]", true
		case "toCharArray":
			return "char[]", true
		case "split":
			return "String[]", true
		}
	case "Integer":
		switch method {
		case "parseInt", "compare", "compareTo", "hashCode", "bitCount", "numberOfTrailingZeros", "numberOfLeadingZeros":
			return "int", true
		case "toString", "toHexString", "toBinaryString", "toOctalString":
			return "String", true
		case "valueOf", "decode":
			return "Integer", true
		}
	case "Long":
		switch method {
		case "parseLong", "compare", "compareTo", "hashCode", "bitCount":
			return "long", true
		case "toString", "toHexString", "toBinaryString", "toOctalString":
			return "String", true
		case "valueOf", "decode":
			return "Long", true
		}
	case "Short":
		if method == "parseShort" || method == "compare" || method == "compareTo" {
			return "short", true
		}
		if method == "valueOf" || method == "decode" {
			return "Short", true
		}
	case "Byte":
		if method == "parseByte" || method == "compare" || method == "compareTo" {
			return "byte", true
		}
		if method == "valueOf" || method == "decode" {
			return "Byte", true
		}
	case "Double":
		if method == "parseDouble" || method == "compare" || method == "compareTo" {
			return "double", true
		}
		if method == "valueOf" {
			return "Double", true
		}
	case "Float":
		if method == "parseFloat" || method == "compare" || method == "compareTo" {
			return "float", true
		}
		if method == "valueOf" {
			return "Float", true
		}
	case "Boolean":
		if method == "parseBoolean" || method == "compare" || method == "compareTo" {
			return "boolean", true
		}
		if method == "valueOf" {
			return "Boolean", true
		}
	case "Character":
		if method == "charValue" {
			return "char", true
		}
		if method == "compare" || method == "compareTo" || method == "hashCode" {
			return "int", true
		}
	case "Math", "StrictMath":
		switch method {
		case "abs", "max", "min", "floorDiv", "floorMod":
			return "int", true
		case "round":
			return "long", true
		}
	// 常见 JDK 静态工厂 / 流式 API：返回类型确定，用于外部方法作实参时的推断。
	case "ByteBuffer":
		switch method {
		case "wrap", "allocate", "allocateDirect", "put", "putInt", "putLong", "putShort", "putChar", "putFloat",
			"putDouble", "flip", "clear", "rewind", "mark", "reset", "limit", "position", "order", "slice",
			"duplicate", "asReadOnlyBuffer", "compact":
			return "java.nio.ByteBuffer", true
		}
	case "ByteArrayOutputStream":
		if method == "toByteArray" {
			return "byte[]", true
		}
	case "StringBuilder", "StringBuffer":
		switch method {
		case "append", "insert", "replace", "reverse", "delete", "deleteCharAt":
			return base, true
		}
	case "Paths":
		if method == "get" {
			return "java.nio.file.Path", true
		}
	case "Path":
		switch method {
		case "of", "resolve", "toAbsolutePath", "normalize", "getFileName", "getParent", "relativize":
			return "java.nio.file.Path", true
		}
	case "Files":
		switch method {
		case "readAllBytes":
			return "byte[]", true
		case "readString":
			return "String", true
		case "lines", "list", "walk":
			return "java.util.stream.Stream", true
		}
	case "URI":
		if method == "create" {
			return "java.net.URI", true
		}
	case "Duration":
		switch method {
		case "ofMillis", "ofSeconds", "ofNanos", "ofMinutes", "ofHours", "ofDays":
			return "java.time.Duration", true
		}
	case "Instant":
		switch method {
		case "now", "ofEpochMilli", "ofEpochSecond":
			return "java.time.Instant", true
		}
	case "Arrays":
		switch method {
		case "asList":
			return "java.util.List", true
		}
	case "Collections":
		switch method {
		case "emptyList", "singletonList", "unmodifiableList", "synchronizedList":
			return "java.util.List", true
		case "emptySet", "singleton", "unmodifiableSet", "synchronizedSet":
			return "java.util.Set", true
		case "emptyMap", "singletonMap", "unmodifiableMap", "synchronizedMap":
			return "java.util.Map", true
		}
	case "Optional":
		switch method {
		case "of", "ofNullable", "empty":
			return "java.util.Optional", true
		}
	case "List", "Collection", "Set", "Queue", "Deque", "Map", "Iterable":
		switch method {
		case "size", "hashCode":
			return "int", true
		case "isEmpty", "contains", "containsKey", "containsValue", "equals":
			return "boolean", true
		case "toString":
			return "String", true
		case "get", "remove", "put", "poll", "peek", "pop":
			// 泛型元素类型无法从接收者文本稳定取出，保持 unknown。
			return "", false
		}
	}
	return "", false
}

// simpleTypeBase 取类型文本的简单基名：剥泛型/数组/包前缀。
// 例：`java.util.List<? extends Agent>` -> `List`；`String[]` -> `String`。
func simpleTypeBase(t string) string {
	if t == "" {
		return ""
	}
	base := jtypes.Clean(t)
	base, _ = jtypes.SplitArraySuffix(base)
	if i := strings.LastIndex(base, "."); i >= 0 {
		base = base[i+1:]
	}
	return strings.TrimSpace(base)
}
