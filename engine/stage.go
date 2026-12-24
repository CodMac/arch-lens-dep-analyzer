package engine

import (
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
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

// Concurrent 返回 true（文件级并行）。
func (s *CollectorStage) Concurrent() bool { return true }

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
	var prep core.ParsePreparation
	if preparer, ok := ec.Impl.Parser.(core.ParsePreparer); ok {
		prepStart := time.Now()
		p, err := preparer.Prepare(absRoot, ec.Config.FilePaths)
		ec.Profiler.AddStageSub("collector", "collector.prepare", time.Since(prepStart))
		if err != nil {
			return err
		}
		prep = p
	}

	var mu sync.Mutex
	var pending []collectedFile

	// LPT 调度：大文件先解析，压缩文件级并行的尾延迟。注册顺序仍在全部完成后
	// 按相对路径排序，故调度顺序不影响结果确定性。
	err := s.scheduler.Run(OrderBySizeDesc(ec.Config.FilePaths), func(path string, p core.Parser) error {
		relPath := relPathOf(absRoot, path)
		taskStart := time.Now()
		queueWait := taskStart.Sub(stageStart)
		tr := ec.Profiler.FileTrace(relPath)

		if prep != nil {
			if consumer, ok := p.(core.ParsePreparationConsumer); ok {
				consumer.SetParsePreparation(prep)
			}
		}
		parseStart := time.Now()
		src, err := parseWithTrace(p, path, tr)
		parseDur := time.Since(parseStart)
		if err != nil {
			ec.markFileFailure(relPath, "collector", err, time.Since(taskStart))
			ec.Profiler.Flush(tr, parseDur, 0, 0, queueWait)
			if ec.Config.BestEffort {
				return nil
			}
			return err
		}

		collectStart := time.Now()
		fc, err := collectWithTrace(ec.Impl.Collector, src, tr)
		collectDur := time.Since(collectStart)
		if err != nil {
			ec.markFileFailure(relPath, "collector", err, time.Since(taskStart))
			ec.Profiler.Flush(tr, parseDur, collectDur, 0, queueWait)
			if ec.Config.BestEffort {
				return nil
			}
			return err
		}
		// 每文件只取一次定义快照：Definitions() 会复制整个切片，此前在相对化、
		// 计数与成功标记中各复制一次。
		defs := fc.Definitions()
		normalizeFilePath(fc, relPath, defs)
		tr.SetElements(len(defs))

		mu.Lock()
		pending = append(pending, collectedFile{relPath: relPath, fc: fc})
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
	})

	// 按相对路径排序后串行注册，保证全局索引与定义顺序可复现。
	sort.Slice(pending, func(i, j int) bool { return pending[i].relPath < pending[j].relPath })

	// 注册前基于全量定义做一次跨文件归一化（语言可选能力）。
	// 必须在注册前完成，索引键才会按归一化后的 Kind 建立。
	normStart := time.Now()
	if norm, ok := ec.Impl.Collector.(core.PostCollectNormalizer); ok {
		var all []*core.DefinitionEntry
		for _, c := range pending {
			all = append(all, c.fc.Definitions()...)
		}
		norm.NormalizeDefinitions(all)
	}
	ec.Profiler.AddStageSub("collector", "collector.normalize", time.Since(normStart))

	// 路径相对化与跨文件归一化都会就地改写元素标识（File 元素 QN 绝对→相对、
	// C/C++ 类外定义 QN 补全、Method→Function 归正）。这些改写发生在各文件
	// FileContext 的派生索引（短名/QN/Kind/声明定义键）建立之后，必须重建，
	// 否则文件内查找按旧键未命中会回退全局主索引——同 QN 跨文件时命中别的文件。
	// 放在注册之前、所有归一化之后统一执行一次。
	reindexStart := time.Now()
	for _, c := range pending {
		if r, ok := c.fc.(core.DefinitionReindexer); ok {
			r.RebuildIndex()
		}
	}
	ec.Profiler.AddStageSub("collector", "collector.reindex", time.Since(reindexStart))

	regStart := time.Now()
	for _, c := range pending {
		ec.GC.RegisterFileContext(c.fc)
	}
	ec.Profiler.AddStageSub("collector", "collector.register", time.Since(regStart))
	return err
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

// extractWithTrace 优先走 TracedExtractor，未实现时退回普通提取。
func extractWithTrace(e core.Extractor, relPath string, gc core.GlobalContext, tr *profile.Trace) ([]*model.DependencyRelation, error) {
	if te, ok := e.(core.TracedExtractor); ok {
		return te.ExtractTraced(relPath, gc, tr)
	}
	return e.Extract(relPath, gc)
}

// collectedFile 是并行收集阶段暂存的文件上下文，待排序后统一注册。
type collectedFile struct {
	relPath string
	fc      core.FileContext
}

// relPathOf 返回 path 相对项目根的 '/' 分隔路径；无法相对化时退回原路径。
func relPathOf(absRoot, path string) string {
	rel, err := filepath.Rel(absRoot, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// normalizeFilePath 将 FileContext 内全部路径统一为相对项目根的路径，并用 '/' 作分隔符：
//   - FileContext.FilePath 本身（全局注册表的键）
//   - 文件元素（Kind==File）的 QualifiedName（与 extractHierarchy 的查找键一致）
//   - 各元素定义的 Path 与 Location.FilePath
//   - 各 Import 记录的 Location.FilePath（collector 阶段记录的是扫描时的绝对路径）
//
// 语言 SPI（Collector）不感知项目根，相对化是引擎的编排职责。
func normalizeFilePath(fc core.FileContext, relPath string, defs []*core.DefinitionEntry) {
	slashRel := filepath.ToSlash(relPath)
	fc.SetFilePath(slashRel)
	for _, def := range defs {
		el := def.Element
		if el == nil {
			continue
		}
		if el.Kind == model.File {
			el.QualifiedName = slashRel
		}
		el.Path = slashRel
		if el.Location != nil {
			el.Location.FilePath = slashRel
		}
	}
	for _, imps := range fc.Imports() {
		for _, imp := range imps {
			if imp.Location != nil {
				imp.Location.FilePath = slashRel
			}
		}
	}
}

// =============================================================================
// 阶段 2: Binder（符号绑定，串行）
// =============================================================================

// BinderStage 遍历全局定义完成类型绑定。
type BinderStage struct{}

// NewBinderStage 创建 Binder 阶段。
func NewBinderStage() *BinderStage { return &BinderStage{} }

// Name 返回阶段名。
func (s *BinderStage) Name() string { return "binder" }

// Concurrent 返回 false（串行）。
func (s *BinderStage) Concurrent() bool { return false }

// Execute 执行符号绑定。
func (s *BinderStage) Execute(ec *EngineContext) error {
	return ec.Impl.Binder.BindSymbols(ec.GC)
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

// Concurrent 返回 true（文件级并行）。
func (s *ExtractorStage) Concurrent() bool { return true }

// Execute 并行提取关系。
func (s *ExtractorStage) Execute(ec *EngineContext) error {
	absRoot, _ := filepath.Abs(ec.Config.RootPath)
	stageStart := time.Now()
	var mu sync.Mutex

	// 同样按文件大小降序调度：关系顺序非契约，LPT 不改变产出集合。
	err := s.scheduler.Run(OrderBySizeDesc(ec.Config.FilePaths), func(path string, p core.Parser) error {
		relPath := relPathOf(absRoot, path)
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

// =============================================================================
// 阶段 4: Linker（层级拓扑，串行）
// =============================================================================

// LinkerStage 补齐层级关系。
type LinkerStage struct{}

// NewLinkerStage 创建 Linker 阶段。
func NewLinkerStage() *LinkerStage { return &LinkerStage{} }

// Name 返回阶段名。
func (s *LinkerStage) Name() string { return "linker" }

// Concurrent 返回 false（串行）。
func (s *LinkerStage) Concurrent() bool { return false }

// Execute 生成层级拓扑关系并追加到 Relations。
func (s *LinkerStage) Execute(ec *EngineContext) error {
	ec.Relations = append(ec.Relations, ec.Impl.Linker.LinkHierarchy(ec.GC)...)
	return nil
}

// =============================================================================
// 阶段 5: NoiseFilter（降噪，串行）
// =============================================================================

// NoiseFilterStage 按过滤等级移除噪音关系。
type NoiseFilterStage struct{}

// NewNoiseFilterStage 创建 NoiseFilter 阶段。
func NewNoiseFilterStage() *NoiseFilterStage { return &NoiseFilterStage{} }

// Name 返回阶段名。
func (s *NoiseFilterStage) Name() string { return "noise_filter" }

// Concurrent 返回 false（串行）。
func (s *NoiseFilterStage) Concurrent() bool { return false }

// Execute 执行降噪。
func (s *NoiseFilterStage) Execute(ec *EngineContext) error {
	filter := ec.Impl.NoiseFilter
	filter.SetLevel(ec.Config.FilterLevel)

	// LevelRaw 直通（仍需统一排序：关系由 extractor 并行 append、linker 经
	// map 汇总，插入顺序不稳定，导出前必须确定化）。
	if ec.Config.FilterLevel == core.LevelRaw {
		model.SortRelations(ec.Relations)
		return nil
	}

	result := make([]*model.DependencyRelation, 0, len(ec.Relations))
	for _, rel := range ec.Relations {
		if !filter.IsNoise(*rel) {
			result = append(result, rel)
		}
	}
	model.SortRelations(result)
	ec.Relations = result
	return nil
}

// =============================================================================
// 便捷：构建标准五阶段流水线
// =============================================================================

// NewDefaultPipeline 构建标准五阶段流水线，复用同一调度器。
func NewDefaultPipeline(concurrency int, parserFn func() (core.Parser, error)) *Pipeline {
	sched := NewScheduler(concurrency, parserFn)
	p := NewPipeline()
	p.AddStage(NewCollectorStage(sched))
	p.AddStage(NewBinderStage())
	p.AddStage(NewExtractorStage(sched))
	p.AddStage(NewLinkerStage())
	p.AddStage(NewNoiseFilterStage())
	return p
}

// RunDefault 便捷入口：构建标准流水线并运行。
func RunDefault(cfg Config, parserFn func() (core.Parser, error)) (*EngineContext, error) {
	ec, err := NewContext(cfg)
	if err != nil {
		return nil, fmt.Errorf("create engine context: %w", err)
	}

	pipeline := NewDefaultPipeline(cfg.Concurrency, parserFn)
	cpuStart, _ := profile.ProcessCPU()
	start := time.Now()
	err = pipeline.Run(ec)
	wall := time.Since(start)
	cpu, _ := profile.ProcessCPU()
	ec.Profiler.SetPipeline(wall, cpu-cpuStart)
	if err != nil {
		// 返回已填充的上下文，供调用方导出已完成部分与失败清单。
		return ec, err
	}
	return ec, nil
}
