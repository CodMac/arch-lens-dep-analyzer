package resolver

// 递归图遍历的预算。Java 的递归簇是局部图遍历（作用域链、继承链），
// 合法源码的深度远低于上限；超限说明遇到了环或畸形结构，直接停止回溯，
// 由调用方降级为外部符号/未解析，避免无限递归或栈耗尽。
const (
	// MaxScopeChainDepth 是 ParentQN 作用域链的回溯上限。
	MaxScopeChainDepth = 256
	// MaxInheritanceDepth 是类/接口继承链的回溯上限。
	MaxInheritanceDepth = 64
)

// VisitGuard 是单次递归遍历的环检测与深度预算。
// key 使用类型/作用域的 QN；同一 key 在递归栈中重入即判定为环。
type VisitGuard struct {
	seen  map[string]struct{}
	depth int
	max   int
}

// NewVisitGuard 创建带深度上限的访问守卫。
func NewVisitGuard(maxDepth int) *VisitGuard {
	return &VisitGuard{seen: make(map[string]struct{}), max: maxDepth}
}

// Enter 尝试进入一个节点。环重入或超深返回 false。
func (g *VisitGuard) Enter(key string) bool {
	if g.depth >= g.max {
		return false
	}
	if _, ok := g.seen[key]; ok {
		return false
	}
	g.seen[key] = struct{}{}
	g.depth++
	return true
}

// Leave 退出一个节点，允许后续兄弟分支再次访问同一 key。
func (g *VisitGuard) Leave(key string) {
	delete(g.seen, key)
	g.depth--
}
