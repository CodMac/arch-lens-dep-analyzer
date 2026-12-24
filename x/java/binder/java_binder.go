// Package binder 实现 Java 语言 core.Binder 接口：
// 将元素上收集到的 raw 类型字符串（返回值/参数/异常/变量类型）
// 解析为 QualifiedName，写入 WithQN 后缀的 Mores 键，建立全局符号索引。
package binder

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/symbol_resolver"
)

// Binder 实现 core.Binder。
type Binder struct {
	resolver core.SymbolResolver
}

// New 创建 Java Binder。
func New() *Binder {
	return &Binder{
		resolver: symbol_resolver.New(),
	}
}

// BindSymbols 遍历全局上下文中的全部定义，完成 raw 类型到 QN 的绑定。
// 注意：GlobalContext 内部自加锁，此处通过快照遍历，不持有任何锁。
func (b *Binder) BindSymbols(gc core.GlobalContext) error {
	for _, fCtx := range gc.FileContexts() {
		for _, entry := range fCtx.Definitions() {
			elem := entry.Element
			if elem.Extra == nil {
				continue
			}

			// 1. 返回值消解（带 owner 作用域，优先解析 owner 的兄弟嵌套类）
			if raw, ok := elem.Extra.Mores[constants.MethodReturnType].(string); ok {
				elem.Extra.Mores[constants.MethodReturnTypeWithQN] = b.resolveToQNScoped(gc, fCtx, elem.QualifiedName, raw)
			}

			// 2. 参数列表消解 ["type name", "type name", ...]
			if params, ok := elem.Extra.Mores[constants.MethodParameters].([]string); ok {
				qnParams := make([]string, len(params))
				copy(qnParams, params)
				for i := 0; i < len(params); i++ {
					// 参数名恒为最后一个 token，类型为其前全部内容（可能含带空格的泛型实参，
					// 如 `Map<String, Object> inputSchema`；按 strings.Fields 恰好两段判断会把
					// 这类参数原样留在 parameters_with_qn，造成「部分 QN、部分原始声明」的混合）。
					typeText := helper.ExtractParamType(params[i])
					isVarargs := strings.HasSuffix(typeText, "...")
					if isVarargs {
						typeText = strings.TrimSuffix(typeText, "...")
					}
					qn := b.resolveToQNScoped(gc, fCtx, elem.QualifiedName, typeText)
					if isVarargs {
						qn += "..."
					}
					qnParams[i] = qn
				}
				elem.Extra.Mores[constants.MethodParametersWithQN] = qnParams
			}

			// 3. 异常消解（带 owner 作用域）
			if throws, ok := elem.Extra.Mores[constants.MethodThrowsTypes].([]string); ok {
				qnThrows := make([]string, len(throws))
				for i, t := range throws {
					qnThrows[i] = b.resolveToQNScoped(gc, fCtx, elem.QualifiedName, t)
				}
				elem.Extra.Mores[constants.MethodThrowsTypesWithQN] = qnThrows
			}

			// 4. 变量类型消解（带 owner 作用域）
			if raw, ok := elem.Extra.Mores[constants.VariableRawType].(string); ok {
				elem.Extra.Mores[constants.VariableTypeWithQN] = b.resolveToQNScoped(gc, fCtx, elem.QualifiedName, raw)
			}
		}
	}
	return nil
}

// resolveToQN 将 raw 类型字符串解析为 QN；基本类型原样返回。
func (b *Binder) resolveToQN(gc core.GlobalContext, fCtx core.FileContext, rawType string) string {
	return b.resolveToQNScoped(gc, fCtx, "", rawType)
}

// resolveToQNScoped 将 raw 类型字符串解析为 QN，ownerQN 用于短名作用域限定。
// 短名（如 Builder）在文件内 FindByShortName 可能命中多个同名嵌套类（外层 Builder 与
// 嵌套 Config.Builder），file-order 首个不一定是当前 owner 作用域下的嵌套类。
// 算法：沿词法嵌套链逐级上溯（当前类 -> 外层类 -> 更外层），尝试 scope+shortName；
// 例：Config.Builder 内方法返回 Builder -> Config.Builder；Config.builder() 返回 Builder
// -> Config.Builder；BuilderComprehensive.builder() 返回 Builder -> BuilderComprehensive.Builder。
func (b *Binder) resolveToQNScoped(gc core.GlobalContext, fCtx core.FileContext, ownerQN, rawType string) string {
	rawType = strings.TrimSpace(rawType)
	if rawType == "" {
		return ""
	}

	// 数组维度是重载签名的一部分（`put(byte)` vs `put(byte[])`）：先拆出后缀，
	// 仅对基类型做作用域解析，解析成功后回拼，避免 Clean 链把 `[]` 吃掉。
	base, arraySuffix := helper.SplitArraySuffix(rawType)
	if base == "" {
		return rawType
	}

	if b.resolver.IsPrimitive(base) {
		return base + arraySuffix
	}

	// 类型参数（如 <ACCESS extends ...> 的 ACCESS）不是真实类型依赖：
	// 保留原始文本，避免被同名的枚举常量/字段/类遮蔽（R3）。
	if helper.IsDeclaredTypeParameter(gc, fCtx, ownerQN, base) {
		return base + arraySuffix
	}

	// 统一作用域解析：词法嵌套链 + 各层继承成员类型（单类型导入优先），
	// 未命中再走同包/通配/静态导入/全局 QN。
	if ele := helper.ResolveTypeNameScoped(gc, fCtx, ownerQN, base); ele != nil {
		return ele.QualifiedName + arraySuffix
	}
	return rawType // 泛型变量/通配符等非类型：保留原始文本，QN 绑定失败不致命
}
