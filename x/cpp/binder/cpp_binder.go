// Package binder 实现 C/C++ 语言 core.Binder 接口：
// 将元素上收集到的 raw 类型字符串（返回值/参数/变量/字段类型）
// 解析为 QualifiedName，写入 WithQN 后缀的 Mores 键。
//
// C/C++ 与 Java 的关键差异：
//   - QN 分隔符为 ::，短名作用域上溯沿 ns/类嵌套链
//   - typedef/using 别名链需先展开再解析
//   - 无 import 语句，跨文件类型靠全局 QN 与 include 表
package binder

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/symbol_resolver"
)

// Binder 实现 core.Binder。
type Binder struct {
	resolver *symbol_resolver.SymbolResolver
}

// New 创建 C/C++ Binder。
func New(resolver *symbol_resolver.SymbolResolver) *Binder {
	return &Binder{resolver: resolver}
}

// BindSymbols 遍历全局上下文中的全部定义，完成 raw 类型到 QN 的绑定。
// GlobalContext 内部自加锁，此处通过快照遍历，不持有任何锁。
func (b *Binder) BindSymbols(gc core.GlobalContext) error {
	for _, fCtx := range gc.FileContexts() {
		for _, entry := range fCtx.Definitions() {
			elem := entry.Element
			if elem.Extra == nil {
				continue
			}
			mores := elem.Extra.Mores
			tparams, _ := mores[constants.TemplateParams].(string)
			tparamNames := helper.TemplateParamNames(tparams)

			// 1. 返回值
			if raw, ok := mores[constants.FunctionReturnType].(string); ok && raw != "" {
				if qn := b.resolver.ResolveTypeText(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, raw); qn != "" {
					mores[constants.FunctionReturnTypeWithQN] = qn
				}
			}

			// 2. 参数列表 ["type name", ...]
			if params, ok := mores[constants.FunctionParameters].([]string); ok {
				qnParams := make([]string, len(params))
				copy(qnParams, params)
				for i, p := range params {
					if p == "..." {
						qnParams[i] = p
						continue
					}
					typePart, namePart := helper.SplitParam(p)
					if typePart == "" {
						continue
					}
					qn := b.resolver.ResolveTypeText(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, typePart)
					if qn == "" {
						// 匿名内联类型无 QN，保留原始类型文本以免签名丢类型。
						qn = typePart
					}
					if namePart != "" {
						qnParams[i] = qn + " " + namePart
					} else {
						qnParams[i] = qn
					}
				}
				mores[constants.FunctionParametersWithQN] = qnParams
			}

			// 3. 变量类型
			if raw, ok := mores[constants.VariableRawType].(string); ok && raw != "" {
				if qn := b.resolver.ResolveTypeText(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, raw); qn != "" {
					mores[constants.VariableTypeWithQN] = qn
				}
			}

			// 4. 字段类型
			if raw, ok := mores[constants.FieldRawType].(string); ok && raw != "" {
				if qn := b.resolver.ResolveTypeText(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, raw); qn != "" {
					mores[constants.FieldTypeWithQN] = qn
					// 源码写的是 typedef 别名（cJSON_bool），展开后是基本类型 int：
					// 保留别名供展示层显示源码拼写，type_with_qn 仍用于类型匹配。
					if alias := fieldTypeAlias(raw, qn); alias != "" {
						mores[constants.FieldTypeAlias] = alias
					}
				}
			}

			// 5. typedef/using 底层类型（concept 的 underlying 是约束表达式，不是类型，跳过）
			if symbol_resolver.IsConcept(mores) {
				continue
			}
			// 匿名 struct/union/class 承载实体（typedef struct {...} Point;）：
			// 别名本身即目标类型，底层文本不是可解析的类型名，不绑定 QN。
			if raw, ok := mores[constants.TypeUnderlying].(string); ok && raw != "" && !declarator.IsAnonymousTypeText(raw) {
				if symbol_resolver.IsFunctionPointerType(raw) {
					// 函数指针别名的底层不是可解析的具名类型，别名自身即目标。
					mores[constants.TypeUnderlyingWithQN] = elem.QualifiedName
				} else if qn := b.resolver.ResolveTypeText(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, raw); qn != "" {
					mores[constants.TypeUnderlyingWithQN] = qn
				}
			}
		}
	}
	return nil
}

// fieldTypeAlias 返回字段源码类型别名：仅当 raw 是单段标识符（无指针/数组/
// 模板/cv/struct 前缀）且展开后的 QN 与之不同（typedef 展开）时保留。
func fieldTypeAlias(raw, qn string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == qn {
		return ""
	}
	if strings.ContainsAny(raw, " \t*&[]<>") {
		return ""
	}
	return raw
}
