package engine

import (
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
)

// =============================================================================
// 阶段 1: Collector（收集符号定义，文件级并行）
// =============================================================================

// CollectorStage 并行解析源文件并收集符号定义到全局上下文。
type CollectorStage struct {
	scheduler *Scheduler
}

// NewCollectorStage 创建 Collector 阶段。
func NewCollectorStage(scheduler *Scheduler) *CollectorStage {
	return &CollectorStage{scheduler: scheduler}
}

// Name 返回阶段名。
func (s *CollectorStage) Name() string { return "collector" }

// Execute 并行收集。
// 注意：解析/收集使用扫描得到的绝对路径，但 FileContext 内部统一以相对项目根的
// 路径登记（与 Extractor 的查找键、Linker/Exporter 的展示一致）。
//
// 注册顺序确定性：并行完成的文件上下文先暂存，全部完成后按相对路径排序再串行注册。
// 全局索引（如「定义优先」主索引）对同 QN 先到先得，若按完成顺序注册，跨文件同名
// 符号的解析结果会随调度抖动（同一份代码每次分析可能不同）。排序注册使结果可复现。
func (s *CollectorStage) Execute(ec *EngineContext) error {
	absRoot, _ := filepath.Abs(ec.Config.RootPath)
	stageStart := time.Now()

	// 可选预扫：语言实现可基于完整文件集构建跨文件只读索引
	// （如 C/C++ 的 include 图与宏表），在并行解析前完成一次。
	prep, err := s.prepare(ec, absRoot)
	if err != nil {
		return err
	}

	// 文件级并行解析/收集，结果暂存待排序注册。
	pending, err := s.collectFiles(ec, absRoot, stageStart, prep)

	// 按相对路径排序后串行注册，保证全局索引与定义顺序可复现。
	sort.Slice(pending, func(i, j int) bool { return pending[i].relPath < pending[j].relPath })

	// 注册前基于全量定义做一次跨文件归一化（语言可选能力）。
	// 必须在注册前完成，索引键才会按归一化后的 Kind 建立。
	s.normalizeDefinitions(ec, pending)

	// 路径相对化与跨文件归一化都会就地改写元素标识（File 元素 QN 绝对→相对、
	// C/C++ 类外定义 QN 补全、Method→Function 归正）。这些改写发生在各文件
	// FileContext 的派生索引（短名/QN/Kind/声明定义键）建立之后，必须重建，
	// 否则文件内查找按旧键未命中会回退全局主索引——同 QN 跨文件时命中别的文件。
	// 放在注册之前、所有归一化之后统一执行一次。
	s.rebuildIndexes(ec, pending)

	s.registerContexts(ec, pending)
	return err
}

// prepare 执行可选的跨文件预扫（语言未实现 ParsePreparer 时返回 nil）。
func (s *CollectorStage) prepare(ec *EngineContext, absRoot string) (core.ParsePreparation, error) {
	preparer, ok := ec.Impl.Parser.(core.ParsePreparer)
	if !ok {
		return nil, nil
	}
	prepStart := time.Now()
	p, err := preparer.Prepare(absRoot, ec.Config.FilePaths)
	ec.Profiler.AddStageSub("collector", "collector.prepare", time.Since(prepStart))
	if err != nil {
		return nil, err
	}
	return p, nil
}

// collectFiles 用 LPT 调度并行处理全部文件，返回暂存的文件上下文。
// LPT 大文件先解析以压缩尾延迟；注册顺序仍在全部完成后按相对路径排序，
// 故调度顺序不影响结果确定性。
func (s *CollectorStage) collectFiles(ec *EngineContext, absRoot string, stageStart time.Time, prep core.ParsePreparation) ([]collectedFile, error) {
	var mu sync.Mutex
	var pending []collectedFile
	err := s.scheduler.Run(OrderBySizeDesc(ec.Config.FilePaths), func(path string, p core.Parser) error {
		return s.collectFile(ec, absRoot, stageStart, prep, path, p, &mu, &pending)
	})
	return pending, err
}

// collectFile 处理单个文件：解析 → 收集 → 路径相对化 → LOC/警告 → 暂存。
// 失败时按 BestEffort 决定返回 nil（继续）或原始错误（中止）。
func (s *CollectorStage) collectFile(ec *EngineContext, absRoot string, stageStart time.Time, prep core.ParsePreparation, path string, p core.Parser, mu *sync.Mutex, pending *[]collectedFile) error {
	relPath := RelPath(absRoot, path)
	taskStart := time.Now()
	queueWait := taskStart.Sub(stageStart)
	tr := ec.Profiler.FileTrace(relPath)

	if prep != nil {
		if consumer, ok := p.(core.ParsePreparationConsumer); ok {
			consumer.SetParsePreparation(prep)
		}
	}
	parseStart := time.Now()
	src, parseErr := parseWithTrace(p, path, tr)
	parseDur := time.Since(parseStart)
	if parseErr != nil {
		return s.failFile(ec, relPath, tr, parseErr, taskStart, parseDur, 0, queueWait)
	}

	collectStart := time.Now()
	fc, collectErr := collectWithTrace(ec.Impl.Collector, src, tr)
	collectDur := time.Since(collectStart)
	if collectErr != nil {
		return s.failFile(ec, relPath, tr, collectErr, taskStart, parseDur, collectDur, queueWait)
	}
	// 每文件只取一次定义快照：Definitions() 会复制整个切片，此前在相对化、
	// 计数与成功标记中各复制一次。
	defs := fc.Definitions()
	normalizeFilePath(fc, relPath, defs)
	tr.SetElements(len(defs))

	mu.Lock()
	*pending = append(*pending, collectedFile{relPath: relPath, fc: fc})
	mu.Unlock()
	ec.markFileSuccess(relPath, len(defs), parseDur+collectDur)
	// LOC 依赖 markFileSuccess 建立的 outcome，必须在其后回填。
	if b := fc.SourceBytes(); b != nil {
		lines, codeLines := CountLOC(*b)
		ec.markFileLines(relPath, lines, codeLines)
		tr.SetLOC(lines, codeLines)
	}
	// 解析质量诊断（语法错误/投影退化/回补截断）：仍计为成功，但写入 warnings。
	if diag, ok := src.(coreast.ParseDiagnostics); ok {
		ec.markFileWarnings(relPath, diag.ParseWarnings())
	}
	ec.Profiler.Flush(tr, parseDur, collectDur, 0, queueWait)
	return nil
}

// failFile 记录单文件失败；BestEffort 下吞掉错误继续处理其余文件，否则返回原始错误。
func (s *CollectorStage) failFile(ec *EngineContext, relPath string, tr *profile.Trace, err error, taskStart time.Time, parseDur, collectDur, queueWait time.Duration) error {
	ec.markFileFailure(relPath, "collector", err, time.Since(taskStart))
	ec.Profiler.Flush(tr, parseDur, collectDur, 0, queueWait)
	if ec.Config.BestEffort {
		return nil
	}
	return err
}

// normalizeDefinitions 在注册前基于全量定义执行一次跨文件归一化（语言可选能力）。
func (s *CollectorStage) normalizeDefinitions(ec *EngineContext, pending []collectedFile) {
	normStart := time.Now()
	if norm, ok := ec.Impl.Collector.(core.PostCollectNormalizer); ok {
		var all []*core.DefinitionEntry
		for _, c := range pending {
			all = append(all, c.fc.Definitions()...)
		}
		norm.NormalizeDefinitions(all)
	}
	ec.Profiler.AddStageSub("collector", "collector.normalize", time.Since(normStart))
}

// rebuildIndexes 在就地改写元素标识后重建各文件上下文派生索引。
func (s *CollectorStage) rebuildIndexes(ec *EngineContext, pending []collectedFile) {
	reindexStart := time.Now()
	for _, c := range pending {
		if r, ok := c.fc.(core.DefinitionReindexer); ok {
			r.RebuildIndex()
		}
	}
	ec.Profiler.AddStageSub("collector", "collector.reindex", time.Since(reindexStart))
}

// registerContexts 按排序后的顺序串行注册到全局上下文。
func (s *CollectorStage) registerContexts(ec *EngineContext, pending []collectedFile) {
	regStart := time.Now()
	for _, c := range pending {
		ec.GC.RegisterFileContext(c.fc)
	}
	ec.Profiler.AddStageSub("collector", "collector.register", time.Since(regStart))
}

// parseWithTrace 优先走 TracedParser，未实现时退回普通解析。
func parseWithTrace(p core.Parser, path string, tr *profile.Trace) (coreast.SourceFile, error) {
	if tp, ok := p.(core.TracedParser); ok {
		return tp.ParseFileTraced(path, tr)
	}
	return p.ParseFile(path)
}

// collectWithTrace 优先走 TracedCollector，未实现时退回普通收集。
func collectWithTrace(c core.Collector, src coreast.SourceFile, tr *profile.Trace) (core.FileContext, error) {
	if tc, ok := c.(core.TracedCollector); ok {
		return tc.CollectDefinitionsTraced(src, tr)
	}
	return c.CollectDefinitions(src)
}
