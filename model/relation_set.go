package model

// RelationSet 是按调用方给定身份键去重、并保持插入顺序的关系集合。
//
// 层级拓扑（linker）与派生关系（derived）都需要「同一条关系只产出一次」，
// 但身份键由各阶段按语义决定（CONTAIN 用两端 Kind+QN，ImplLink 还要含文件路径，
// TypeArg 还要含 index/raw_text）。集合只负责去重与顺序，键的构造留在调用方。
type RelationSet struct {
	index map[string]struct{}
	rels  []*DependencyRelation
}

// NewRelationSet 创建空关系集合。
func NewRelationSet() *RelationSet {
	return &RelationSet{index: make(map[string]struct{})}
}

// Put 在 key 未出现过时加入 rel，返回是否真正加入。
func (s *RelationSet) Put(key string, rel *DependencyRelation) bool {
	if _, exists := s.index[key]; exists {
		return false
	}
	s.index[key] = struct{}{}
	s.rels = append(s.rels, rel)
	return true
}

// Contains 判断 key 是否已存在。
func (s *RelationSet) Contains(key string) bool {
	_, exists := s.index[key]
	return exists
}

// List 返回按插入顺序的关系切片（副本，避免调用方篡改内部状态）。
func (s *RelationSet) List() []*DependencyRelation {
	return append([]*DependencyRelation(nil), s.rels...)
}

// Len 返回已收集的关系数量。
func (s *RelationSet) Len() int { return len(s.rels) }

// ContainKey 构造 CONTAIN 关系的去重身份键：源/目标都含 Kind。
// 同名不同类的元素（typedef 的 TYPE 与 #define 的 MACRO、FUNCTION_DECL 与
// FUNCTION）是不同节点，只按 QN 去重会让其一静默丢失入边。
func ContainKey(srcKind ElementKind, srcQN string, tgtKind ElementKind, tgtQN string) string {
	return string(srcKind) + "\x00" + srcQN + "\x00" + string(tgtKind) + "\x00" + tgtQN
}
