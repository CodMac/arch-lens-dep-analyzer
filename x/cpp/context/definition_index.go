package context

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// DefinitionIndex 是 C/C++ 的全局定义索引。
//
// 骨架复用 core.BaseDefinitionIndex，C/C++ 语义仅通过策略表达：
//   - 全量索引键 = QN + "|" + Kind + "|" + Path：声明/定义 QN 相同但 Kind 不同
//     （FUNCTION_DECL vs FUNCTION），需共存；`static` 函数、多个示例文件的 `main`、
//     合并副本会在不同文件出现相同 QN+Kind，也需共存（否则整文件元素丢失）。
//   - 主索引 = 裸 QN：定义优先，纯声明（无对应定义）也需可查找。
//   - 重载索引 = 去参 QN：自由函数与声明同样参与重载消解。
type DefinitionIndex struct {
	*core.BaseDefinitionIndex
}

// NewDefinitionIndex 创建 C/C++ 全局定义索引。
func NewDefinitionIndex(builder core.SymbolBuilder) *DefinitionIndex {
	return &DefinitionIndex{core.NewBaseDefinitionIndex(builder, cppIndexPolicy{})}
}

// cppIndexPolicy 实现 C/C++ 的索引语义。
type cppIndexPolicy struct{}

// ShouldReplace 声明与定义同 QN 同 Kind（C 的 struct Fwd; struct Fwd{};）：定义覆盖声明。
func (cppIndexPolicy) ShouldReplace(old, def *core.DefinitionEntry) bool {
	return IsDeclaration(old.Element) && !IsDeclaration(def.Element)
}

// PreferPrimary 定义优先：声明不覆盖已有定义，但纯声明符号仍需可查找；
// 若先注册的是声明、后注册定义，则定义覆盖声明。
func (cppIndexPolicy) PreferPrimary(current, candidate *core.DefinitionEntry) bool {
	return IsDeclaration(current.Element) && !IsDeclaration(candidate.Element)
}

// IsDefinition 非声明条目即定义。
func (cppIndexPolicy) IsDefinition(entry *core.DefinitionEntry) bool {
	return !IsDeclaration(entry.Element)
}

// IsOverloadKind 自由函数与声明同样参与重载索引。
func (cppIndexPolicy) IsOverloadKind(kind model.ElementKind) bool {
	switch kind {
	case model.Method, model.Function, model.MethodDecl, model.FunctionDecl:
		return true
	}
	return false
}
