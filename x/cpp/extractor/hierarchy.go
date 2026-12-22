package extractor

import (
	"path"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (e *Extractor) extractHierarchy(fCtx core.FileContext, gc core.GlobalContext) []*model.DependencyRelation {
	var rels []*model.DependencyRelation

	fileDef, ok := gc.FindByQualifiedName(fCtx.FilePath())
	if ok {
		fileSource := fileDef.Element
		// 项目内 include 的路径索引按全局上下文构建一次（避免每个文件都复制并扫描全部定义）。
		var fileIdx *fileIncludeIndex
		for _, imports := range fCtx.Imports() {
			for _, imp := range imports {
				if fileIdx == nil && !imp.BoolAttr(constants.ImportAttrIsSystem) {
					fileIdx = e.includeIndex(gc)
				}
				target := e.resolveInclude(gc, fCtx, imp, fileIdx)
				if target == nil {
					continue
				}
				mores := map[string]interface{}{
					constants.RelRawText:         imp.RawImportPath,
					constants.RelIncludeIsSystem: imp.BoolAttr(constants.ImportAttrIsSystem),
				}
				if imp.BoolAttr(constants.ImportAttrIsModule) {
					mores[constants.RelImportIsModule] = true
				}
				if imp.BoolAttr(constants.ImportAttrIsExport) {
					mores[constants.RelImportIsExport] = true
				}
				rels = append(rels, &model.DependencyRelation{
					Type:     model.Import,
					Source:   fileSource,
					Target:   target,
					Location: imp.Location,
					Mores:    mores,
				})
			}
		}
	}

	// Contain 按 (SourceQN, TargetQN, TargetKind) 去重：同一元素的多棵语法树条目
	// 只产一条；但声明/定义是不同 Kind 的两个元素，各自都应有父级入边，
	// 否则定义元素在拓扑中成为孤儿。
	seen := make(map[string]bool)
	for _, entry := range fCtx.Definitions() {
		if entry.ParentQN == "" {
			continue
		}
		// 父元素优先按本文件解析：跨文件同 QN 类型（各文件各有一个 Outer）时，
		// 全局查找只会返回其中一个，导致子元素全部挂到同一父元素上。
		parent, ok := e.resolveContainParent(fCtx, gc, entry.ParentQN)
		if !ok {
			continue
		}
		key := entry.ParentQN + "->" + string(entry.Element.Kind) + "|" + entry.Element.QualifiedName
		if seen[key] {
			continue
		}
		seen[key] = true
		rels = append(rels, &model.DependencyRelation{
			Type: model.Contain, Source: parent.Element, Target: entry.Element,
		})
	}
	return rels
}

// resolveContainParent 解析 CONTAIN 的父元素。
//
// 父级优先在本文件解析；类外成员定义等合法跨文件场景回退全局。当同一 QN 存在
// 多份副本（合并源、示例工程重复文件）时，全局主索引只返回其中一份，可能把子元素
// 挂到另一份副本上。此时只在候选里选与当前翻译单元相关的条目：本文件自身，或本文件
// 直接 include 的头文件；没有相关候选时保留主索引语义（避免破坏无法建立 include 关系
// 的纯声明场景）。
func (e *Extractor) resolveContainParent(fCtx core.FileContext, gc core.GlobalContext, parentQN string) (*core.DefinitionEntry, bool) {
	if parent, ok := fCtx.FindByQualifiedName(parentQN); ok {
		return parent, true
	}
	all := gc.FindAllByQualifiedName(parentQN)
	if len(all) <= 1 {
		return gc.FindByQualifiedName(parentQN)
	}
	included := e.includedFilePaths(fCtx, gc)
	if len(included) > 0 {
		for _, cand := range all {
			if core.SameFilePath(cand.Element.Path, fCtx.FilePath()) {
				return cand, true
			}
			for inc := range included {
				if core.SameFilePath(cand.Element.Path, inc) {
					return cand, true
				}
			}
		}
	}
	return gc.FindByQualifiedName(parentQN)
}

// includedFilePaths 返回本文件已解析的项目内 include 目标路径集合（正斜杠）。
func (e *Extractor) includedFilePaths(fCtx core.FileContext, gc core.GlobalContext) map[string]bool {
	out := make(map[string]bool)
	var fileIdx *fileIncludeIndex
	for _, imports := range fCtx.Imports() {
		for _, imp := range imports {
			if imp.BoolAttr(constants.ImportAttrIsSystem) {
				continue
			}
			if fileIdx == nil {
				fileIdx = e.includeIndex(gc)
			}
			if target := fileIdx.lookup(imp.RawImportPath, fCtx.FilePath()); target != nil {
				out[normalizeSlashes(target.QualifiedName)] = true
			}
		}
	}
	return out
}

func normalizeSlashes(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}

// includeIndex 返回按全局上下文缓存的 include 路径索引（只读，构建一次）。
func (e *Extractor) includeIndex(gc core.GlobalContext) *fileIncludeIndex {
	e.includeIdxMu.Lock()
	defer e.includeIdxMu.Unlock()
	if e.includeIdx != nil && e.includeIdxGC == gc {
		return e.includeIdx
	}
	e.includeIdxGC = gc
	e.includeIdx = newFileIncludeIndex(gc)
	return e.includeIdx
}

// resolveInclude 解析 #include 目标：项目内头文件 → File 元素；系统头 → 外部符号。
func (e *Extractor) resolveInclude(gc core.GlobalContext, fCtx core.FileContext, imp *core.ImportInfo, fileIdx *fileIncludeIndex) *model.CodeElement {
	if !imp.BoolAttr(constants.ImportAttrIsSystem) {
		// 项目内头文件：优先同目录，再按路径后缀匹配已收集的 File 元素（相对项目根）。
		if target := fileIdx.lookup(imp.RawImportPath, fCtx.FilePath()); target != nil {
			return target
		}
	}
	return helper.NewExternalElement(model.File, imp.Alias, imp.RawImportPath)
}

// fileIncludeIndex 按 basename 分桶的 File 元素索引，用于 include 路径后缀匹配。
// 同一 basename 的候选保持 Definitions 原始顺序，命中语义与线性扫描一致。
type fileIncludeIndex struct {
	byBase map[string][]*model.CodeElement
}

// newFileIncludeIndex 从全局定义构建 File 元素索引。
func newFileIncludeIndex(gc core.GlobalContext) *fileIncludeIndex {
	idx := &fileIncludeIndex{byBase: make(map[string][]*model.CodeElement)}
	for _, def := range gc.Definitions() {
		if def.Element.Kind != model.File {
			continue
		}
		qn := strings.ReplaceAll(def.Element.QualifiedName, "\\", "/")
		base := qn
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		idx.byBase[base] = append(idx.byBase[base], def.Element)
	}
	return idx
}

// lookup 按 include 路径后缀匹配 File 元素。
// 相对 include（无目录分隔）优先命中包含文件所在目录的同名头文件，
// 与 C/C++ 预处理器「先查包含文件所在目录」的语义一致，避免跨目录同名头文件误命中。
func (idx *fileIncludeIndex) lookup(raw, fromFile string) *model.CodeElement {
	if idx == nil {
		return nil
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	fromFile = strings.ReplaceAll(fromFile, "\\", "/")
	base := raw
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	// 显式相对路径（./ ../）按包含文件所在目录归一化后再精确匹配。
	// 例：tests/common.h 的 `#include "../cJSON.c"` → cJSON.c。
	if (strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "../")) && fromFile != "" {
		dir := ""
		if i := strings.LastIndex(fromFile, "/"); i >= 0 {
			dir = fromFile[:i]
		}
		want := raw
		if dir != "" {
			want = dir + "/" + raw
		}
		want = path.Clean(want)
		for _, elem := range idx.byBase[base] {
			if strings.ReplaceAll(elem.QualifiedName, "\\", "/") == want {
				return elem
			}
		}
	}
	// 同目录优先。
	if !strings.Contains(raw, "/") && fromFile != "" {
		dir := ""
		if i := strings.LastIndex(fromFile, "/"); i >= 0 {
			dir = fromFile[:i]
		}
		want := raw
		if dir != "" {
			want = dir + "/" + raw
		}
		for _, elem := range idx.byBase[base] {
			if strings.ReplaceAll(elem.QualifiedName, "\\", "/") == want {
				return elem
			}
		}
	}
	suffix := "/" + raw
	for _, elem := range idx.byBase[base] {
		qn := strings.ReplaceAll(elem.QualifiedName, "\\", "/")
		if qn == raw || strings.HasSuffix(qn, suffix) {
			return elem
		}
	}
	return nil
}

// extractStructural 提取 Extend/Parameter/Return/TypeArg。
