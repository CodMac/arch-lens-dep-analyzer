package output

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// 默认输出根目录名与子目录布局。
//
//	<out-root>/.archlen/
//	  result/   元素与关系
//	  profile/  耗时明细
//	  summary/  运行概览与扫描清单
const (
	DefaultRootName = ".archlen"
	DirResult       = "result"
	DirProfile      = "profile"
	DirSummary      = "summary"
)

// Exporter 负责将分析结果以 JSONL 写入指定输出目录。
type Exporter struct {
	OutDir string
}

// NewExporter 创建导出器。
func NewExporter(dir string) *Exporter {
	return &Exporter{OutDir: dir}
}

// ExportJsonL 将元素与关系分别导出为 JSONL 文件，返回（元素数, 关系数）。
func (e *Exporter) ExportJsonL(elements []*model.CodeElement, rels []*model.DependencyRelation) (int, int, error) {
	if err := os.MkdirAll(e.OutDir, 0755); err != nil {
		return 0, 0, err
	}

	// 清理上次运行遗留的关系分片：某关系类型本次为 0 条时不会生成对应文件，
	// 若不清理，重复导入同一 out-dir 会保留旧分片，造成元素/关系与 summary 不一致。
	if stale, err := filepath.Glob(filepath.Join(e.OutDir, "relation_*.jsonl")); err == nil {
		for _, p := range stale {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return 0, 0, err
			}
		}
	}

	// 按关系类型分文件（各类型文件互相独立，可并行编码/写盘）。
	byType := map[model.DependencyType][]*model.DependencyRelation{}
	for _, r := range rels {
		if r == nil {
			continue
		}
		byType[r.Type] = append(byType[r.Type], r)
	}
	types := make([]model.DependencyType, 0, len(byType))
	for t := range byType {
		types = append(types, t)
	}
	sort.Slice(types, func(i, j int) bool { return types[i] < types[j] })

	// 元素文件与各关系类型文件并行导出：每个文件内部严格保持原顺序，
	// 因此输出字节与串行版本一致。
	type exportResult struct {
		rels int
		err  error
	}
	results := make(chan exportResult, len(types)+1)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := writeJSONLFile(
			filepath.Join(e.OutDir, "element.jsonl"),
			func(w *JSONLWriter) (int, error) {
				n := 0
				for _, el := range elements {
					if el == nil {
						continue
					}
					if err := w.Write(el); err != nil {
						return n, err
					}
					n++
				}
				return n, nil
			})
		results <- exportResult{err: err}
	}()

	for _, t := range types {
		t := t
		wg.Add(1)
		go func() {
			defer wg.Done()
			relPath := filepath.Join(e.OutDir, "relation_"+strings.ToLower(string(t))+".jsonl")
			n, err := writeJSONLRelations(relPath, byType[t])
			results <- exportResult{rels: n, err: err}
		}()
	}
	wg.Wait()
	close(results)

	relCount := 0
	for r := range results {
		if r.err != nil {
			return 0, 0, r.err
		}
		relCount += r.rels
	}
	return len(elements), relCount, nil
}

// writeJSONLFile 创建文件并通过 fn 写入 JSONL，返回写入条数与首个错误。
func writeJSONLFile(path string, fn func(w *JSONLWriter) (int, error)) (int, error) {
	f, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	w := NewJSONLWriter(f)
	n, err := fn(w)
	if err != nil {
		_ = f.Close()
		return n, err
	}
	if err := w.Flush(); err != nil {
		_ = f.Close()
		return n, err
	}
	if err := f.Close(); err != nil {
		return n, err
	}
	return n, nil
}

// writeJSONLRelations 将关系逐条写入 path，返回写入条数。
func writeJSONLRelations(path string, rels []*model.DependencyRelation) (int, error) {
	return writeJSONLFile(path, func(w *JSONLWriter) (int, error) {
		n := 0
		for _, r := range rels {
			if err := w.Write(r); err != nil {
				return n, err
			}
			n++
		}
		return n, nil
	})
}
