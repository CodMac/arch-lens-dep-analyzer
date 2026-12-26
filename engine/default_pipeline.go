package engine

import (
	"fmt"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
)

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
