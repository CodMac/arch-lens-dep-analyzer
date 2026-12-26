package engine

import (
	"path/filepath"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// collectedFile 是并行收集阶段暂存的文件上下文，待排序后统一注册。
type collectedFile struct {
	relPath string
	fc      core.FileContext
}

// RelPath 返回 path 相对项目根的 '/' 分隔路径；无法相对化时退回原路径。
func RelPath(absRoot, path string) string {
	rel, err := filepath.Rel(absRoot, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// normalizeFilePath 将 FileContext 内全部路径统一为相对项目根的路径，并用 '/' 作分隔符：
//   - FileContext.FilePath 本身（全局注册表的键）
//   - 文件元素（Kind==File）的 QualifiedName（与 extractHierarchy 的查找键一致）
//   - 各元素定义的 Path 与 Location.FilePath
//   - 各 Import 记录的 Location.FilePath（collector 阶段记录的是扫描时的绝对路径）
//
// 语言 SPI（Collector）不感知项目根，相对化是引擎的编排职责。
func normalizeFilePath(fc core.FileContext, relPath string, defs []*core.DefinitionEntry) {
	slashRel := filepath.ToSlash(relPath)
	fc.SetFilePath(slashRel)
	for _, def := range defs {
		el := def.Element
		if el == nil {
			continue
		}
		if el.Kind == model.File {
			el.QualifiedName = slashRel
		}
		el.Path = slashRel
		if el.Location != nil {
			el.Location.FilePath = slashRel
		}
	}
	for _, imps := range fc.Imports() {
		for _, imp := range imps {
			if imp.Location != nil {
				imp.Location.FilePath = slashRel
			}
		}
	}
}
