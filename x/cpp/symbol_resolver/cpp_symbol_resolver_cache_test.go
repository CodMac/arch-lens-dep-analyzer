package symbol_resolver

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestTypeOfCachesResolvedResult 是「链式接收者类型解析重复求值」的回归测试。
//
// 背景：typeOf 与 memberReceiverType / resolveValue / resolveFunc 相互递归，
// 长链式调用（如 folly futures 的 `.thenTry(...).via(...).thenValue(...)`）中
// 同一条接收者子链会被反复求值，旧实现复杂度呈指数级，全量分析会卡死数十分钟。
// 产线修复在 expr 上引入 typeResolved / typeElem 缓存：首次求值后置位，后续
// 对同一 expr 的 typeOf 直接命中缓存，不再递归。
//
// 测试刻意避开脆弱的时间阈值，用可确定性断言的缓存语义证明「同一 expr 只求值
// 一次」：
//  1. 构造 formNew 且 typeText 为空的 expr —— 其 typeOf 走短路分支、必然返回
//     nil，且不触碰 gc/fc（便于用零值 SymbolResolver 与 nil 上下文）；
//  2. 首次调用后断言缓存已置位（typeResolved=true）；
//  3. 人为向 typeElem 写入哨兵指针后再次调用 typeOf —— 若命中缓存则原样返回
//     哨兵；若实现回退为「每次重算」（即缺少缓存的旧实现），formNew+空 typeText
//     分支会重新返回 nil。
//
// 于是：旧实现下第 3 步断言失败（得到 nil 而非哨兵），新实现下稳定通过，且
// 整个用例不依赖任何计时。
func TestTypeOfCachesResolvedResult(t *testing.T) {
	r := &SymbolResolver{}
	e := &expr{form: formNew} // typeText 为空：typeOf 不触碰 gc/fc，直接返回 nil

	if e.typeResolved {
		t.Fatalf("新建 expr 不应处于已解析状态")
	}
	rc := newResolveCtx(r, nil, nil)
	if got := r.typeOf(rc, e); got != nil {
		t.Fatalf("首次 typeOf(formNew, 空 typeText) = %v, 期望 nil", got)
	}
	if !e.typeResolved {
		t.Fatalf("typeOf 首次求值后应置位 typeResolved")
	}

	// 注入哨兵：若再次调用真的命中缓存，会原样返回该指针，而非重新计算为 nil。
	sentinel := &model.CodeElement{Kind: model.Class, Name: "Cached", QualifiedName: "Cached"}
	e.typeElem = sentinel

	// 多次调用均应稳定命中缓存，不被重新计算覆盖。
	for i := 0; i < 10; i++ {
		if got := r.typeOf(rc, e); got != sentinel {
			t.Fatalf("第 %d 次 typeOf 应命中缓存返回哨兵而不重算；got %v, want cached sentinel", i+2, got)
		}
	}
}
