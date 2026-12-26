package resolver

import "testing"

// TestVisitGuard_ReentryRejected 断言同一 key 在递归栈中重入返回 false（环检测）。
func TestVisitGuard_ReentryRejected(t *testing.T) {
	g := NewVisitGuard(10)

	if !g.Enter("k") {
		t.Fatalf("first Enter(k) = false, want true")
	}
	// 同一 key 再次进入（尚未 Leave）代表递归环，必须被拒绝。
	if g.Enter("k") {
		t.Fatalf("re-Enter(k) = true, want false (cycle)")
	}
}

// TestVisitGuard_SiblingAfterLeave 断言 Leave 之后兄弟分支可再次进入同一 key。
func TestVisitGuard_SiblingAfterLeave(t *testing.T) {
	g := NewVisitGuard(10)

	if !g.Enter("a") {
		t.Fatalf("first Enter(a) = false, want true")
	}
	g.Leave("a")

	// Leave 后同一 key 应可再次进入（兄弟分支合法重访）。
	if !g.Enter("a") {
		t.Fatalf("Enter(a) after Leave = false, want true")
	}
}

// TestVisitGuard_DepthBudget 断言超过深度预算后即使 key 不同也返回 false。
func TestVisitGuard_DepthBudget(t *testing.T) {
	g := NewVisitGuard(2)

	if !g.Enter("a") {
		t.Fatalf("Enter(a) = false, want true")
	}
	if !g.Enter("b") {
		t.Fatalf("Enter(b) = false, want true")
	}
	// depth 已达 2，第三个唯一节点应被深度预算拒绝。
	if g.Enter("c") {
		t.Fatalf("Enter(c) = true at depth limit, want false")
	}

	// Leave 释放一层预算后，唯一 key 应可进入。
	g.Leave("b")
	if !g.Enter("c") {
		t.Fatalf("Enter(c) after Leave = false, want true")
	}
}

// TestVisitGuard_ZeroDepth 断言 maxDepth=0 时任何进入都被拒绝（边界）。
func TestVisitGuard_ZeroDepth(t *testing.T) {
	g := NewVisitGuard(0)
	if g.Enter("x") {
		t.Fatalf("Enter(x) with maxDepth=0 = true, want false")
	}
}

// TestVisitGuard_Constants 断言守卫预算常量为预期的架构级上限。
// 该常量被作用域链/继承链/成员候选收集三处共享，语义变化会影响全部递归点。
func TestVisitGuard_Constants(t *testing.T) {
	if MaxScopeChainDepth != 256 {
		t.Errorf("MaxScopeChainDepth = %d, want 256", MaxScopeChainDepth)
	}
	if MaxInheritanceDepth != 64 {
		t.Errorf("MaxInheritanceDepth = %d, want 64", MaxInheritanceDepth)
	}
}
