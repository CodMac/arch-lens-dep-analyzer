package model

import (
	"fmt"
	"sort"
	"strings"
)

// RelationSortKey 构造关系的稳定排序键（字段顺序即优先级）：
// Type → Source(Path,QN,Kind) → Target(Path,QN,Kind) → Location → Mores。
// Mores 按 key 排序后序列化，避免 map 迭代顺序进入排序键。
//
// 关系由多阶段并行产出（extractor 按文件并发 append、linker 经 map 汇总），
// 插入顺序不构成契约。导出/快照前统一按此键排序，保证同一输入逐字节可复现。
func RelationSortKey(r *DependencyRelation) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	writeEnd := func(e *CodeElement) {
		if e == nil {
			b.WriteString("\x00\x00\x00")
			return
		}
		b.WriteString(e.Path)
		b.WriteByte('\x00')
		b.WriteString(e.QualifiedName)
		b.WriteByte('\x00')
		b.WriteString(string(e.Kind))
		b.WriteByte('\x00')
	}
	b.WriteString(string(r.Type))
	b.WriteByte('\x01')
	writeEnd(r.Source)
	writeEnd(r.Target)
	if loc := r.Location; loc != nil {
		fmt.Fprintf(&b, "%s\x00%d\x00%d\x00%d\x00%d\x00",
			loc.FilePath, loc.StartLine, loc.StartColumn, loc.EndLine, loc.EndColumn)
	} else {
		b.WriteString("\x00\x00\x00\x00\x00")
	}
	keys := make([]string, 0, len(r.Mores))
	for k := range r.Mores {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(fmt.Sprint(r.Mores[k]))
		b.WriteByte('\x01')
	}
	return b.String()
}

// SortRelations 按 RelationSortKey 稳定排序关系切片。
func SortRelations(rels []*DependencyRelation) {
	sort.SliceStable(rels, func(i, j int) bool {
		return RelationSortKey(rels[i]) < RelationSortKey(rels[j])
	})
}
