package rel

import (
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
)

// CallEnricher 为调用关系（Call）补充间接调用标记。
type CallEnricher struct{}

// EnrichMetadata 标记经函数指针字段的间接调用：
// 目标为方法槽时写入 is_indirect，供展示层区分直接/间接调用。
func (e *CallEnricher) EnrichMetadata(rel *model.DependencyRelation) {
	if rel.Target == nil || rel.Target.Extra == nil {
		return
	}
	if slot, _ := rel.Target.Extra.Mores[constants.MethodIsFunctionPointerSlot].(bool); slot {
		rel.Mores[constants.RelCallIsIndirect] = true
	}
}
