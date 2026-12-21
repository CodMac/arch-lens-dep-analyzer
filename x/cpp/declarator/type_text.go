package declarator

import (
	"regexp"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// elaboratedTypeRe 匹配参数签名中的 elaborated-type 关键字前缀（struct/enum/union/class）。
var elaboratedTypeRe = regexp.MustCompile(`\b(?:struct|class|enum|union)[ \t]+`)

// NormalizeTypeText 归一化类型文本：去掉 * & 前空格。
// 用于记录「原文类型」的 Mores（raw type / underlying / 基类），保留模板实参。
func NormalizeTypeText(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " *", "*")
	s = strings.ReplaceAll(s, " &", "&")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, " [", "[")
	return s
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
