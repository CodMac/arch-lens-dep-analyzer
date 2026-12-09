package core

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
)

// TracedParser 是 Parser 的可选能力：解析时上报文件内子步骤耗时。
// 未实现时引擎只记录 ParseFile 的整体 wall time。
type TracedParser interface {
	ParseFileTraced(path string, tr *profile.Trace) (ast.SourceFile, error)
}

// TracedCollector 是 Collector 的可选能力：收集时上报文件内子步骤耗时。
type TracedCollector interface {
	CollectDefinitionsTraced(src ast.SourceFile, tr *profile.Trace) (FileContext, error)
}

// TracedExtractor 是 Extractor 的可选能力：提取时上报文件内子步骤耗时。
type TracedExtractor interface {
	ExtractTraced(relPath string, ctx GlobalContext, tr *profile.Trace) ([]*model.DependencyRelation, error)
}
