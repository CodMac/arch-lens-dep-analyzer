package engine

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
)

// extractWithTrace 优先走 TracedExtractor，未实现时退回普通提取。
func extractWithTrace(e core.Extractor, relPath string, gc core.GlobalContext, tr *profile.Trace) ([]*model.DependencyRelation, error) {
	if te, ok := e.(core.TracedExtractor); ok {
		return te.ExtractTraced(relPath, gc, tr)
	}
	return e.Extract(relPath, gc)
}

// =============================================================================
// 阶段 3: Extractor（提取关系，文件级并行）
// =============================================================================

// ExtractorStage 并行提取每个文件的依赖关系，并统一清理临时字段。
type ExtractorStage struct {
	scheduler *Scheduler
}

// NewExtractorStage 创建 Extractor 阶段。
func NewExtractorStage(scheduler *Scheduler) *ExtractorStage {
	return &ExtractorStage{scheduler: scheduler}
}

// Name 返回阶段名。
func (s *ExtractorStage) Name() string { return "extractor" }

// Execute 并行提取关系。
func (s *ExtractorStage) Execute(ec *EngineContext) error {
	absRoot, _ := filepath.Abs(ec.Config.RootPath)
	stageStart := time.Now()
	var mu sync.Mutex

	// 同样按文件大小降序调度：关系顺序非契约，LPT 不改变产出集合。
	err := s.scheduler.Run(OrderBySizeDesc(ec.Config.FilePaths), func(path string, p core.Parser) error {
		relPath := RelPath(absRoot, path)
		// 收集阶段失败的文件没有 FileContext，跳过以免二次报错。
		if !ec.fileSucceeded(relPath) {
			return nil
		}

		taskStart := time.Now()
		queueWait := taskStart.Sub(stageStart)
		tr := ec.Profiler.FileTrace(relPath)
		extractStart := time.Now()
		rels, err := extractWithTrace(ec.Impl.Extractor, relPath, ec.GC, tr)
		extractDur := time.Since(extractStart)
		if err != nil {
			ec.markFileStageError(relPath, "extractor", err, extractDur)
			ec.Profiler.Flush(tr, 0, 0, extractDur, queueWait)
			if ec.Config.BestEffort {
				return nil
			}
			return err
		}

		mu.Lock()
		ec.Relations = append(ec.Relations, rels...)
		mu.Unlock()
		ec.markFileRelations(relPath, len(rels))
		ec.markFileExtracted(relPath, extractDur)
		tr.SetRelations(len(rels))
		ec.Profiler.Flush(tr, 0, 0, extractDur, queueWait)
		return nil
	})

	// 无论成功与否，统一清理临时字段，杜绝泄漏。
	ec.ClearTempFields()
	return err
}
