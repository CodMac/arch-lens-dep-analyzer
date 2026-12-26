package engine

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// =============================================================================
// 阶段 2: Binder（符号绑定，串行）
// =============================================================================

// BinderStage 遍历全局定义完成类型绑定。
type BinderStage struct{}

// NewBinderStage 创建 Binder 阶段。
func NewBinderStage() *BinderStage { return &BinderStage{} }

// Name 返回阶段名。
func (s *BinderStage) Name() string { return "binder" }

// Execute 执行符号绑定。
func (s *BinderStage) Execute(ec *EngineContext) error {
	return ec.Impl.Binder.BindSymbols(ec.GC)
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
