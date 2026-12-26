// Package modelutil 提供 Java 模型/上下文层面的轻量访问工具：
// 包名归属、QN 包前缀、Mores 安全读取等，不涉及符号解析逻辑。
package modelutil

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/core/textutil"
)

// PackageNameOf 返回文件上下文声明的包名；非 Java 上下文（未提供
// PackageName 能力）返回空串。
// 使用结构化接口而非依赖 x/java/context，避免本工具包反向依赖语言上下文。
func PackageNameOf(fc core.FileContext) string {
	if pfc, ok := fc.(interface{ PackageName() string }); ok {
		return pfc.PackageName()
	}
	return ""
}

// PkgOf 从全限定 QN 提取包前缀（最后一段点号之前部分）。
// 无点号或异常时返回 <external>，确保外部符号总能归入一个包。
func PkgOf(qn string) string {
	return textutil.PackagePrefix(qn, ".", "<external>")
}

// MethodParamsQN 从方法元素的 Mores 中读取参数类型 QN 列表。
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
