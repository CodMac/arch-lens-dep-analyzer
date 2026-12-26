package symbol_resolver

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
)

// 一次符号解析的递归预算。解析是「表达式 → 类型 → 成员 → 重载 → 实参类型」
// 的互递归图，任何一条环（自引用 auto、可调用对象重载、别名/using、函数指针
// 字段）都可能在没有会话级护栏时无限展开。预算按「一次顶层解析」计，不是
// 按文件或按进程计：单个动作的合法解析树远小于该上限。
const (
	maxResolveDepth = 256
	maxResolveSteps = 200_000
	// maxASTDepth 是 AST 折叠（normalize）的架构级深度上限。语法树深度由
	// 源码嵌套决定，正常代码远低于该值；超限停止下钻以避免栈溢出。
	maxASTDepth = 512
)

// resolveKey 是递归栈中的身份键。
//
// 不能直接用 *expr 指针：normalize 每次调用都会新建 expr，同一个 AST 节点
// 在环中会以不同指针反复出现，指针级缓存无法断环。AST 字节区间（投影等长，
// 区间稳定）才是表达式/节点的稳定身份；没有节点的元素级推导用 QN 作为身份。
type resolveKey struct {
	goal       string
	start, end int
	extra      string
}

// resolveCtx 是单次顶层解析的会话上下文。
//
// 职责：
//   - 携带 gc/fc/src，避免递归簇重复传参；
//   - 统一记录 in-flight 身份，环上再次进入直接返回 nil；
//   - 限制递归深度与总步数，防止「每个节点都不同」的长链把栈/内存耗尽。
//
// SymbolResolver 本身是跨文件、跨 goroutine 共享的无状态服务，会话只存在于
// 单次 ResolveAction/ResolveType 调用栈内，因此无需加锁，也不会相互污染。
type resolveCtx struct {
	r   *SymbolResolver
	gc  core.GlobalContext
	fc  core.FileContext
	src []byte

	depth    int
	steps    int
	inFlight map[resolveKey]struct{}
}

func newResolveCtx(r *SymbolResolver, gc core.GlobalContext, fc core.FileContext) *resolveCtx {
	rc := &resolveCtx{r: r, gc: gc, fc: fc}
	if fc != nil {
		rc.src = *fc.SourceBytes()
	}
	return rc
}

// key 用节点字节区间构造身份键；node 为空时退化为 extra（通常是元素 QN）。
func (rc *resolveCtx) key(goal string, node coreast.Node, extra string) resolveKey {
	k := resolveKey{goal: goal, start: -1, end: -1, extra: extra}
	if node != nil {
		k.start, k.end = node.StartByte(), node.EndByte()
	}
	return k
}

// enter 尝试进入一个受保护的解析步骤。返回 false 表示命中环或预算耗尽，
// 调用方应立即返回 nil（把该依赖降级为「未知」）。
func (rc *resolveCtx) enter(k resolveKey) bool {
	if rc.steps++; rc.steps > maxResolveSteps {
		return false
	}
	if rc.depth >= maxResolveDepth {
		return false
	}
	// 只对「元素级」推导做 in-flight 断环：这些步骤以 QN 为身份，重入必然
	// 是自引用（auto/decltype 推导、using 目标、返回类型）。
	// 表达式级步骤（type/value/func/expr/arg/sig…）的同一节点可能在重载
	// 选择中被合法地再次求值（外层与内层上下文不同），不能一律判环；
	// 它们由 depth/steps 预算兜底。
	if guardedGoal(k.goal) {
		if _, ok := rc.inFlight[k]; ok {
			return false
		}
	}
	if rc.inFlight == nil {
		rc.inFlight = make(map[resolveKey]struct{})
	}
	rc.inFlight[k] = struct{}{}
	rc.depth++
	return true
}

func (rc *resolveCtx) leave(k resolveKey) {
	delete(rc.inFlight, k)
	rc.depth--
}

// guardedGoal 判断该解析目标是否按 in-flight 身份断环。
func guardedGoal(goal string) bool {
	switch goal {
	case "auto", "decl", "lookupType", "ret":
		return true
	}
	return false
}
