package resolve

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/modelutil"
	jtypes "github.com/CodMac/arch-lens-dep-analyzer/x/java/types"
)

// 本文件把解析逻辑使用的类型文本/包归属工具本地化，
// 使 resolve 只依赖无环的 types/modelutil，而不反向依赖 helper。

func Clean(s string) string                    { return jtypes.Clean(s) }
func Contains(s []string, str string) bool     { return jtypes.Contains(s, str) }
func IsPrimitiveType(t string) bool            { return jtypes.IsPrimitiveType(t) }
func IsTypeVariable(s string) bool             { return jtypes.IsTypeVariable(s) }
func PackageNameOf(fc core.FileContext) string { return modelutil.PackageNameOf(fc) }
func PkgOf(qn string) string                   { return modelutil.PkgOf(qn) }
