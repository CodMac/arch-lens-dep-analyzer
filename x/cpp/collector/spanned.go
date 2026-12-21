package collector

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
)

// =============================================================================
// 分支回补的区间遍历（AltSpans）
// =============================================================================

// altNodeKey 用于跨补充树去重：同一字节区间 + 节点类型只收集一次。
type altNodeKey struct {
	start, end int
	kind       string
}

// scopeSpan 描述一个作用域元素（namespace/class/function 等）的字节区间与 QN。
type scopeSpan struct {
	start, end int
	qn         string
	tmplParams string
	specArgs   []string
}

// scopeIndex 由主树已收集的作用域元素构建，用于给补充树的区间节点恢复父级 QN。
type scopeIndex struct {
	spans []scopeSpan
}

func buildScopeIndex(fCtx core.FileContext, content []byte) *scopeIndex {
	lineStarts := lineStartOffsets(content)
	idx := &scopeIndex{}
	for _, def := range fCtx.Definitions() {
		el := def.Element
		if el == nil || el.Location == nil {
			continue
		}
		switch el.Kind {
		case model.Namespace, model.Class, model.Struct, model.Function, model.Method, model.Lambda, model.Enum:
		default:
			continue
		}
		s := offsetOf(lineStarts, el.Location.StartLine, el.Location.StartColumn)
		e := offsetOf(lineStarts, el.Location.EndLine, el.Location.EndColumn)
		if s < 0 || e < s {
			continue
		}
		mores := el.GetMores()
		sp := scopeSpan{start: s, end: e, qn: el.QualifiedName}
		if v, ok := mores[constants.TemplateParams].(string); ok {
			sp.tmplParams = v
		}
		if v, ok := mores[constants.TemplateSpecializationArgs].([]string); ok {
			sp.specArgs = v
		}
		idx.spans = append(idx.spans, sp)
	}
	return idx
}

// at 返回包含 offset 的最内层作用域及其模板上下文。
func (idx *scopeIndex) at(offset int) (qn, tmplParams string, specArgs []string) {
	best := -1
	bestSize := int(^uint(0) >> 1)
	for i, sp := range idx.spans {
		if offset < sp.start || offset >= sp.end {
			continue
		}
		if size := sp.end - sp.start; size < bestSize {
			best, bestSize = i, size
		}
	}
	if best < 0 {
		return "", "", nil
	}
	sp := idx.spans[best]
	return sp.qn, sp.tmplParams, sp.specArgs
}

func lineStartOffsets(src []byte) []int {
	starts := make([]int, 1, 1024)
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func offsetOf(lineStarts []int, line, col int) int {
	if line <= 0 || line > len(lineStarts) || col <= 0 {
		return -1
	}
	return lineStarts[line-1] + col - 1
}

// collectSpanned 遍历补充树：仅处理完全落在 spans 内的节点。
// 跨区间的祖先只向下递归；进入区间后从主树作用域索引恢复父级 QN。
func (c *Collector) collectSpanned(node coreast.Node, spans [][2]int, fCtx core.FileContext, scopeIdx *scopeIndex, seen map[altNodeKey]bool, depth int) {
	if depth > maxASTDepth {
		return
	}
	if node == nil || !overlapsSpans(node, spans) {
		return
	}
	if containedInSpans(node, spans) {
		key := altNodeKey{start: node.StartByte(), end: node.EndByte(), kind: node.Kind()}
		if seen[key] {
			return
		}
		seen[key] = true
		qn, tmpl, spec := scopeIdx.at(node.StartByte())
		c.collectBasicDefinitions(node, fCtx, qn, tmpl, spec, make(map[string]int), depth)
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		c.collectSpanned(node.Child(i), spans, fCtx, scopeIdx, seen, depth+1)
	}
}

func overlapsSpans(node coreast.Node, spans [][2]int) bool {
	s, e := node.StartByte(), node.EndByte()
	for _, sp := range spans {
		if s < sp[1] && e > sp[0] {
			return true
		}
	}
	return false
}

func containedInSpans(node coreast.Node, spans [][2]int) bool {
	s, e := node.StartByte(), node.EndByte()
	for _, sp := range spans {
		if s >= sp[0] && e <= sp[1] {
			return true
		}
	}
	return false
}

// altSpansUnsafe 判断补充树剪枝是否会破坏块编号：
// 若某个 span 位于函数体/控制流块内，且该块未被 span 完全覆盖，
// 则块编号依赖整树遍历顺序，必须退回整树遍历。
func altSpansUnsafe(root coreast.Node, spans [][2]int) bool {
	for _, sp := range spans {
		node := deepestContaining(root, sp[0])
		for n := node; n != nil; n = n.Parent() {
			if isBlockLikeKind(n.Kind()) && !containedInSpans(n, spans) {
				return true
			}
		}
	}
	return false
}

// deepestContaining 返回包含 offset 的最深节点。
func deepestContaining(root coreast.Node, offset int) coreast.Node {
	node := root
	for node != nil {
		var next coreast.Node
		for i := 0; i < node.ChildCount(); i++ {
			ch := node.Child(i)
			if ch != nil && ch.StartByte() <= offset && offset < ch.EndByte() {
				next = ch
				break
			}
		}
		if next == nil {
			return node
		}
		node = next
	}
	return nil
}

// isBlockLikeKind 判断节点是否引入块/控制流作用域（其 QN 依赖遍历顺序）。
func isBlockLikeKind(kind string) bool {
	switch kind {
	case "compound_statement", "if_statement", "for_statement", "while_statement",
		"do_statement", "switch_statement", "try_statement", "catch_clause",
		"for_range_loop", "lambda_expression":
		return true
	}
	return false
}
