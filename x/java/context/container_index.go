package context

import (
	"sort"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// containerEntry 是容器区间索引中的一条记录。
// 区间取元素的源码行范围（与旧 GetBestElement 的行号归属语义保持一致），
// depth 为词法嵌套深度，order 为定义注册顺序（并列时的稳定裁决）。
type containerEntry struct {
	startLine, endLine int
	startByte, endByte int
	depth              int
	order              int
	kind               model.ElementKind
	elem               *model.CodeElement
}

// containerIndex 是单文件的容器区间索引。
//
// 构建一次后按 startLine 升序排列，并记录前缀最大 endLine，使「包含某行的
// 最内层元素」查询可在 O(log n + 候选数) 内完成，避免每次动作解析都复制并扫描
// 全文件定义（该热路径曾是 Java extractor 的主要耗时与 GC 来源）。
type containerIndex struct {
	entries   []containerEntry
	prefixEnd []int

	// nodeEntries 按 AST 字节区间排序，供需要精确节点归属的调用方使用
	// （determinePreciseSource/matchElementByNode 的旧语义）。
	nodeEntries   []containerEntry
	prefixEndByte []int
}

// buildContainerIndex 从文件定义构建索引。仅收录带 Location 的元素，
// 与旧实现 `loc != nil` 的过滤口径一致。
func buildContainerIndex(fc *FileContext) *containerIndex {
	defs := fc.Definitions()
	parentOf := make(map[string]string, len(defs))
	for _, entry := range defs {
		if entry.Element != nil {
			parentOf[entry.Element.QualifiedName] = entry.ParentQN
		}
	}
	idx := &containerIndex{
		entries: make([]containerEntry, 0, len(defs)),
	}
	for order, entry := range defs {
		el := entry.Element
		if el == nil || el.Location == nil {
			continue
		}
		idx.entries = append(idx.entries, containerEntry{
			startLine: el.Location.StartLine,
			endLine:   el.Location.EndLine,
			depth:     containerDepth(parentOf, el.QualifiedName),
			order:     order,
			kind:      el.Kind,
			elem:      el,
		})
	}
	sort.Slice(idx.entries, func(i, j int) bool {
		if idx.entries[i].startLine != idx.entries[j].startLine {
			return idx.entries[i].startLine < idx.entries[j].startLine
		}
		return idx.entries[i].endLine > idx.entries[j].endLine
	})
	idx.prefixEnd = make([]int, len(idx.entries))
	maxEnd := -1
	for i := range idx.entries {
		if idx.entries[i].endLine > maxEnd {
			maxEnd = idx.entries[i].endLine
		}
		idx.prefixEnd[i] = maxEnd
	}

	// 字节区间索引：与行区间索引相互独立，供精确节点归属使用。
	for order, entry := range defs {
		el := entry.Element
		if el == nil || entry.Node == nil {
			continue
		}
		idx.nodeEntries = append(idx.nodeEntries, containerEntry{
			startByte: entry.Node.StartByte(),
			endByte:   entry.Node.EndByte(),
			depth:     containerDepth(parentOf, el.QualifiedName),
			order:     order,
			kind:      el.Kind,
			elem:      el,
		})
	}
	sort.Slice(idx.nodeEntries, func(i, j int) bool {
		if idx.nodeEntries[i].startByte != idx.nodeEntries[j].startByte {
			return idx.nodeEntries[i].startByte < idx.nodeEntries[j].startByte
		}
		return idx.nodeEntries[i].endByte > idx.nodeEntries[j].endByte
	})
	idx.prefixEndByte = make([]int, len(idx.nodeEntries))
	maxEnd = -1
	for i := range idx.nodeEntries {
		if idx.nodeEntries[i].endByte > maxEnd {
			maxEnd = idx.nodeEntries[i].endByte
		}
		idx.prefixEndByte[i] = maxEnd
	}
	return idx
}

// containerDepth 沿 ParentQN 向上计算词法深度，带环保护。
func containerDepth(parentOf map[string]string, qn string) int {
	d := 0
	for p := parentOf[qn]; p != ""; p = parentOf[p] {
		d++
		if d > 64 {
			break
		}
	}
	return d
}

// BestContainer 返回包含 node 起始行、kind 属于 kinds 的最内层元素。
// 选择规则与旧 GetBestElement 完全一致：行区间最小者优先；区间相同时取词法
// 深度更大者；仍并列时保留定义注册顺序更早者。
func (fc *FileContext) BestContainer(node coreast.Node, kinds []model.ElementKind) *model.CodeElement {
	if node == nil {
		return nil
	}
	idx := fc.containerIndex()
	if len(idx.entries) == 0 {
		return nil
	}
	row := int(node.StartPoint().Row) + 1
	hi := sort.Search(len(idx.entries), func(i int) bool {
		return idx.entries[i].startLine > row
	})
	var best *model.CodeElement
	bestSize, bestDepth, bestOrder := 1<<30, -1, 1<<30
	for i := hi - 1; i >= 0; i-- {
		// 前缀最大 endLine 仍小于 row：更早的区间不可能包含该行。
		if idx.prefixEnd[i] < row {
			break
		}
		e := idx.entries[i]
		if e.endLine < row || !containsKind(kinds, e.kind) {
			continue
		}
		size := e.endLine - e.startLine
		if size < bestSize ||
			(size == bestSize && e.depth > bestDepth) ||
			(size == bestSize && e.depth == bestDepth && e.order < bestOrder) {
			best, bestSize, bestDepth, bestOrder = e.elem, size, e.depth, e.order
		}
	}
	return best
}

// BestNodeContainer 返回字节区间包含 target 全部范围、kind 属于 kinds 的最内层
// 元素。选择规则与旧 matchElementByNode 一致：字节区间最小者优先；区间相同时
// 优先「元素自身 Location 包含 target 起点」者，再取 Location 跨度更小者；
// 仍并列保留定义注册顺序更早者。
func (fc *FileContext) BestNodeContainer(target coreast.Node, kinds []model.ElementKind) *model.CodeElement {
	if target == nil {
		return nil
	}
	idx := fc.containerIndex()
	if len(idx.nodeEntries) == 0 {
		return nil
	}
	tStart, tEnd := target.StartByte(), target.EndByte()
	tp := target.StartPoint()
	tRow, tCol := int(tp.Row)+1, int(tp.Column)
	hi := sort.Search(len(idx.nodeEntries), func(i int) bool {
		return idx.nodeEntries[i].startByte > tStart
	})
	var best *model.CodeElement
	bestSpan := -1
	var bestLocOK bool
	bestLocSpan := -1
	bestOrder := 1 << 30
	for i := hi - 1; i >= 0; i-- {
		if idx.prefixEndByte[i] < tEnd {
			break
		}
		e := idx.nodeEntries[i]
		if e.endByte < tEnd || !containsKind(kinds, e.kind) {
			continue
		}
		span := e.endByte - e.startByte
		locOK, locSpan := 0, 0
		if l := e.elem.Location; l != nil {
			if (l.StartLine < tRow || (l.StartLine == tRow && l.StartColumn <= tCol)) &&
				(tRow < l.EndLine || (tRow == l.EndLine && tCol <= l.EndColumn)) {
				locOK = 1
				locSpan = (l.EndLine-l.StartLine)*100000 + (l.EndColumn - l.StartColumn)
			}
		}
		better := false
		switch {
		case bestSpan < 0 || span < bestSpan:
			better = true
		case span == bestSpan:
			if locOK == 1 && !bestLocOK {
				better = true
			} else if locOK == 1 && bestLocOK && locSpan < bestLocSpan {
				better = true
			} else if locOK == boolToInt(bestLocOK) && locSpan == bestLocSpan && e.order < bestOrder {
				better = true
			}
		}
		if better {
			bestSpan = span
			best = e.elem
			bestLocOK = locOK == 1
			bestLocSpan = locSpan
			bestOrder = e.order
		}
	}
	return best
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func containsKind(kinds []model.ElementKind, kind model.ElementKind) bool {
	for _, k := range kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// containerIndex 惰性构建并缓存本文件的区间索引。
// 定义集在 extractor 阶段已不可变；AddDefinition 会将其置空以支持重收集。
func (fc *FileContext) containerIndex() *containerIndex {
	if fc.containerIdx == nil {
		fc.containerIdx = buildContainerIndex(fc)
	}
	return fc.containerIdx
}

// InvalidateContainerIndex 在定义集变化后使索引失效。
func (fc *FileContext) InvalidateContainerIndex() { fc.containerIdx = nil }

// RebuildIndex 重建定义索引，并使容器区间索引失效。
// 收集后期就地改写 QN/Kind 后必须调用，保证文件内查找与 Definitions() 一致。
func (fc *FileContext) RebuildIndex() {
	fc.BaseFileContext.RebuildIndex()
	fc.InvalidateContainerIndex()
}

// AddDefinition 注册定义并使容器索引失效。
func (fc *FileContext) AddDefinition(def *core.DefinitionEntry) {
	fc.BaseFileContext.AddDefinition(def)
	fc.InvalidateContainerIndex()
}
