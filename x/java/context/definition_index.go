package context

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// DefinitionIndex 是 Java 的全局定义索引。
//
// 骨架复用 core.BaseDefinitionIndex，Java 语义仅通过策略表达：
//   - 全量索引键 = QN + "|" + Kind + "|" + Path：同名类可在不同包/文件共存。
//   - 主索引 = 裸 QN：Java 无声明/定义分离，条目均为定义。
//   - 重载索引 = 去参 QN：仅 Method 参与重载消解。
type DefinitionIndex struct {
	*core.BaseDefinitionIndex
}

// NewDefinitionIndex 创建 Java 全局定义索引。
func NewDefinitionIndex(builder core.SymbolBuilder) *DefinitionIndex {
	return &DefinitionIndex{core.NewBaseDefinitionIndex(builder, javaIndexPolicy{})}
}

// javaIndexPolicy 实现 Java 的索引语义。
type javaIndexPolicy struct{}

// ShouldReplace Java 无声明/定义分离，同键条目视为重复定义。
func (javaIndexPolicy) ShouldReplace(_, _ *core.DefinitionEntry) bool { return false }

// PreferPrimary 同一裸 QN 可能同时出现在生产源与测试桩中。
// 主条目选择必须与并行收集顺序无关，否则解析目标会随运行漂移。
func (javaIndexPolicy) PreferPrimary(current, candidate *core.DefinitionEntry) bool {
	currentTest := isTestSourcePath(current.Element.Path)
	candidateTest := isTestSourcePath(candidate.Element.Path)
	if currentTest != candidateTest {
		return !candidateTest
	}
	return candidate.Element.Path < current.Element.Path
}

// IsDefinition Java 条目均为定义。
func (javaIndexPolicy) IsDefinition(*core.DefinitionEntry) bool { return true }

// IsOverloadKind 仅 Method 参与重载索引。
func (javaIndexPolicy) IsOverloadKind(kind model.ElementKind) bool {
	return kind == model.Method
}

// isTestSourcePath 判断相对路径是否位于 Maven/Gradle 的测试源码根（src/test/）。
func isTestSourcePath(path string) bool {
	path = strings.ReplaceAll(path, "\\", "/")
	return strings.HasPrefix(path, "src/test/") || strings.Contains(path, "/src/test/")
}
