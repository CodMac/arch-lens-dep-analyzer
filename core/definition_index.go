package core

import (
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// DefinitionIndexPolicy 是语言提供的全局索引策略。
//
// 索引骨架（全量键 qnIndex、主索引 primaryIndex、重载索引 overloadIndex、
// 同 QN 全量列表、短名列表）与语言无关，集中在本包 BaseDefinitionIndex；
// 语言仅需回答「同键是否替换」「主条目谁优先」「谁是定义」「谁参与重载」。
type DefinitionIndexPolicy interface {
	// ShouldReplace 判断同键（QN+Kind+Path）的新条目是否替换旧条目。
	ShouldReplace(old, def *DefinitionEntry) bool

	// PreferPrimary 判断同一裸 QN 的新条目是否应取代当前主条目。
	// 仅在裸 QN 已存在时调用；实现必须保证与注册顺序无关（确定性）。
	PreferPrimary(current, candidate *DefinitionEntry) bool

	// IsDefinition 判断条目是否为「定义」（FindAllByQualifiedName 定义优先排序）。
	IsDefinition(entry *DefinitionEntry) bool

	// IsOverloadKind 判断元素 kind 是否参与重载索引。
	IsOverloadKind(kind model.ElementKind) bool
}

// BaseDefinitionIndex 是 DefinitionIndex 的通用实现。
//
// 全量索引键 = QN + "|" + Kind + "|" + Path：同 QN 的不同 Kind（声明/定义）与
// 跨文件同名元素（多模块同名类、static 函数、合并副本）需共存。
//
// 实现内部不加锁，由 BaseGlobalContext 在同一把锁下调用。
type BaseDefinitionIndex struct {
	builder SymbolBuilder
	policy  DefinitionIndexPolicy

	qnIndex       map[string]*DefinitionEntry
	primaryIndex  map[string]*DefinitionEntry
	overloadIndex map[string][]*DefinitionEntry

	// qnAllIndex 同 QN 的全部条目，按注册顺序保存。
	qnAllIndex map[string][]*DefinitionEntry
	// shortNameIndex 短名 → 全部条目（跨文件）。
	shortNameIndex map[string][]*DefinitionEntry
}

// NewBaseDefinitionIndex 创建通用全局定义索引。
func NewBaseDefinitionIndex(builder SymbolBuilder, policy DefinitionIndexPolicy) *BaseDefinitionIndex {
	return &BaseDefinitionIndex{
		builder:        builder,
		policy:         policy,
		qnIndex:        make(map[string]*DefinitionEntry),
		primaryIndex:   make(map[string]*DefinitionEntry),
		overloadIndex:  make(map[string][]*DefinitionEntry),
		qnAllIndex:     make(map[string][]*DefinitionEntry),
		shortNameIndex: make(map[string][]*DefinitionEntry),
	}
}

// Add 索引一个定义。
func (idx *BaseDefinitionIndex) Add(def *DefinitionEntry) (*DefinitionEntry, bool) {
	key := qnKey(def.Element.QualifiedName, def.Element.Kind, def.Element.Path)
	if existing, exists := idx.qnIndex[key]; exists {
		if !idx.policy.ShouldReplace(existing, def) {
			return nil, false
		}
		idx.replace(existing, def)
		idx.qnIndex[key] = def
		// 替换只发生在语言声明「新条目可取代旧条目」时；被替换者通常也是主条目，
		// 语言保证这种取代同时满足「主条目优先」语义。
		idx.primaryIndex[def.Element.QualifiedName] = def
		return existing, true
	}

	idx.qnIndex[key] = def
	idx.qnAllIndex[def.Element.QualifiedName] = append(idx.qnAllIndex[def.Element.QualifiedName], def)
	idx.shortNameIndex[def.Element.Name] = append(idx.shortNameIndex[def.Element.Name], def)

	if existing, exists := idx.primaryIndex[def.Element.QualifiedName]; !exists {
		idx.primaryIndex[def.Element.QualifiedName] = def
	} else if idx.policy.PreferPrimary(existing, def) {
		idx.primaryIndex[def.Element.QualifiedName] = def
	}

	if idx.policy.IsOverloadKind(def.Element.Kind) {
		idx.appendOverload(def)
	}
	return nil, true
}

// FindByQualifiedName 按限定名查找定义。
func (idx *BaseDefinitionIndex) FindByQualifiedName(qn string) (*DefinitionEntry, bool) {
	e, ok := idx.primaryIndex[qn]
	return e, ok
}

// FindAllByQualifiedName 按限定名返回全部定义（定义优先的稳定分区）。
func (idx *BaseDefinitionIndex) FindAllByQualifiedName(qn string) []*DefinitionEntry {
	entries := idx.qnAllIndex[qn]
	if len(entries) == 0 {
		return nil
	}
	out := make([]*DefinitionEntry, 0, len(entries))
	for _, e := range entries {
		if idx.policy.IsDefinition(e) {
			out = append(out, e)
		}
	}
	for _, e := range entries {
		if !idx.policy.IsDefinition(e) {
			out = append(out, e)
		}
	}
	return out
}

// FindByShortName 按短名返回全部定义（跨文件）。
func (idx *BaseDefinitionIndex) FindByShortName(name string) []*DefinitionEntry {
	entries := idx.shortNameIndex[name]
	if len(entries) == 0 {
		return nil
	}
	return append([]*DefinitionEntry(nil), entries...)
}

// FindOverloadCandidates 按不含参数的 QN 查找可重载候选。
func (idx *BaseDefinitionIndex) FindOverloadCandidates(noParamsQN string) ([]*DefinitionEntry, bool) {
	entries, ok := idx.overloadIndex[noParamsQN]
	return entries, ok
}

// replace 用新条目替换已登记的同键旧条目（保持各列表顺序与索引一致）。
func (idx *BaseDefinitionIndex) replace(old, def *DefinitionEntry) {
	replaceEntry(idx.qnAllIndex[def.Element.QualifiedName], old, def)
	replaceEntry(idx.shortNameIndex[def.Element.Name], old, def)
	if idx.policy.IsOverloadKind(def.Element.Kind) {
		key := idx.builder.BuildQualifiedName(def.ParentQN, def.Element.Name)
		replaceEntry(idx.overloadIndex[key], old, def)
	}
}

func (idx *BaseDefinitionIndex) appendOverload(def *DefinitionEntry) {
	key := idx.builder.BuildQualifiedName(def.ParentQN, def.Element.Name)
	idx.overloadIndex[key] = append(idx.overloadIndex[key], def)
}

// qnKey 构造全量索引键：QN + "|" + Kind + "|" + Path。
func qnKey(qn string, kind model.ElementKind, path string) string {
	return qn + "|" + string(kind) + "|" + path
}

// replaceEntry 在切片中把 old 原地替换为 def。
func replaceEntry(entries []*DefinitionEntry, old, def *DefinitionEntry) {
	for i, e := range entries {
		if e == old {
			entries[i] = def
			return
		}
	}
}
