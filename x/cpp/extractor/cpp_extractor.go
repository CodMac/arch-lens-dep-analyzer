// Package extractor 实现 C/C++ 语言 core.Extractor 接口：
// 从单个文件提取静态结构关系（Import/Contain/Extend/Parameter/Return/TypeArg）
// 与动作关系（Call/Create/Cast/Assign/Use/Throw）。
package extractor

import (
	"fmt"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/extractor/derived"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/symbol_resolver"
)

// Extractor 实现 core.Extractor。
type Extractor struct {
	resolver *symbol_resolver.SymbolResolver

	// includeIdxMu/includeIdxGC/includeIdx 按全局上下文缓存 include 路径索引：
	// 索引只依赖全局定义集，逐文件重建会重复复制并遍历全部定义（O(files×defs)）。
	includeIdxMu sync.Mutex
	includeIdxGC core.GlobalContext
	includeIdx   *fileIncludeIndex
}

// New 创建 C/C++ Extractor。
func New(resolver *symbol_resolver.SymbolResolver) *Extractor {
	return &Extractor{resolver: resolver}
}

// resolveTypeAt 按使用位置解析类型；解析器未实现 ScopedTypeResolver 时退回 ResolveType。
func (e *Extractor) resolveTypeAt(gc core.GlobalContext, fCtx core.FileContext, node coreast.Node, symbol string) *model.CodeElement {
	return e.resolver.ResolveTypeAt(gc, fCtx, node, symbol, model.Class)
}

// Extract 提取指定文件（相对路径）的全部依赖关系。
func (e *Extractor) Extract(relPath string, gc core.GlobalContext) ([]*model.DependencyRelation, error) {
	return e.extract(relPath, gc, nil)
}

// ExtractTraced 是 Extract 的计时版本（core.TracedExtractor）。
func (e *Extractor) ExtractTraced(relPath string, gc core.GlobalContext, tr *profile.Trace) ([]*model.DependencyRelation, error) {
	return e.extract(relPath, gc, tr)
}

func (e *Extractor) extract(relPath string, gc core.GlobalContext, tr *profile.Trace) ([]*model.DependencyRelation, error) {
	fCtx, ok := gc.FileContext(relPath)
	if !ok {
		return nil, fmt.Errorf("file context not found: %s", relPath)
	}

	var rels []*model.DependencyRelation
	end := tr.Sub("extract.hierarchy")
	rels = append(rels, e.extractHierarchy(fCtx, gc)...)
	end()
	end = tr.Sub("extract.structural")
	rels = append(rels, e.extractStructural(fCtx, gc)...)
	end()
	end = tr.Sub("extract.actions")
	actionRels := e.extractActions(fCtx, gc)
	end()
	rels = append(rels, actionRels...)
	end = tr.Sub("extract.capture")
	rels = append(rels, derived.Captures(actionRels)...)
	end()
	return rels, nil
}

// deriveCaptures 从 Lambda 的 USE/ASSIGN 推导 CAPTURE 关系：
// 目标为 Lambda 作用域之外的局部变量（非字段/枚举常量）即为闭包捕获。
