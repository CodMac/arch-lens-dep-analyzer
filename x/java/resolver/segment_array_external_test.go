package resolver

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestResolveSegmentArrayOnExternalMethod 回归：外部方法元素（NewExternalElement，
// Extra 为 nil）作为数组下标段的接收者时不得空指针崩溃。
//
// 触发形态：`s.split(",")[0]` 中 split 是外部方法，SegmentArray 段此前直接读取
// curr.Extra.Mores 取返回类型；外部方法没有 Extra，导致分析器 panic 中断整个仓库。
func TestResolveSegmentArrayOnExternalMethod(t *testing.T) {
	env := newGuardEnv()
	cr := NewChainResolver(env.gc, env.fc)

	ext := model.NewExternalElement(model.Method, "split", "String.split")
	if ext.Extra != nil {
		t.Fatalf("前置条件不成立：外部方法的 Extra 应为 nil")
	}

	got := cr.resolveSegment(ext, ExpressionSegment{Kind: SegmentArray, Name: ""}, 0, nil)
	if got == nil {
		t.Fatal("外部方法上的数组下标段不应返回 nil（应保持接收者）")
	}
	if got != ext {
		t.Fatalf("外部方法上的数组下标段应保持接收者，got %q", got.QualifiedName)
	}
}
