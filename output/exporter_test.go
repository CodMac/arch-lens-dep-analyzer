package output

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExporterRemovesStaleRelationFiles 回归：重复导入同一 out-dir 时，
// 本次不再产出的关系分片（如 ANNOTATION 归零）必须被清理，不能残留旧文件。
func TestExporterRemovesStaleRelationFiles(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "relation_annotation.jsonl")
	if err := os.WriteFile(stale, []byte("{}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// 非关系分片不应被误删。
	keep := filepath.Join(dir, "extra.jsonl")
	if err := os.WriteFile(keep, []byte("{}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	elems := []*model.CodeElement{{Kind: model.Class, Name: "A", QualifiedName: "p.A"}}
	rels := []*model.DependencyRelation{{Type: model.Call}}
	if _, _, err := NewExporter(dir).ExportJsonL(elems, rels); err != nil {
		t.Fatalf("export: %v", err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale relation_annotation.jsonl 未被清理（err=%v）", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "relation_call.jsonl")); err != nil {
		t.Errorf("本次产出的 relation_call.jsonl 应存在：%v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("非关系分片 extra.jsonl 不应被删除：%v", err)
	}
}
