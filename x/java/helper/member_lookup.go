package helper

import (
	"slices"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// FindMemberByDisplayName 在指定容器内按「显示名」查找成员，忽略 `$N` 消歧后缀。
//
// `applyUniqueQN` 会给同容器内重名元素追加 `$N`（如嵌套类 `Tick` 与同名字段
// 并存时，字段 QN 为 `...Tick$2`）。QN 是展示/去重身份，引用点仍只写源码名
// `Tick`，因此按 `容器QN.名` 精确查找会命中同名的类型（或直接落空），
// 值位置的字段/变量引用必须额外按 Name 查找并过滤 Kind。
//
// 返回同文件优先的候选；跨文件同名容器仅作为兜底。
func FindMemberByDisplayName(gc core.GlobalContext, fc core.FileContext, containerQN, name string, kinds ...model.ElementKind) *core.DefinitionEntry {
	if gc == nil || containerQN == "" || name == "" {
		return nil
	}
	var fallback *core.DefinitionEntry
	for _, entry := range gc.FindByShortName(name) {
		if entry == nil || entry.Element == nil {
			continue
		}
		if entry.Element.Name != name || entry.ParentQN != containerQN {
			continue
		}
		if len(kinds) > 0 && !slices.Contains(kinds, entry.Element.Kind) {
			continue
		}
		if fc != nil && core.SameFilePath(entry.Element.Path, fc.FilePath()) {
			return entry
		}
		if fallback == nil {
			fallback = entry
		}
	}
	return fallback
}
