package resolver

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
)

// TestResolveSegmentExternalReceiverMatrix 是对「外部元素 Extra==nil 参与链式解析」
// 的穷举守卫：外部 Method/Field/Class 作为接收者，逐一驱动全部段种类
// （字段、方法、方法引用、数组下标、嵌套类），断言不 panic。
//
// 这类缺陷的表现是全仓分析 panic（如 SegmentArray 直接读 curr.Extra.Mores）；
// 修复不能只补单个分支，任何段若新增对外部元素的元数据读取都必须过此矩阵。
func TestResolveSegmentExternalReceiverMatrix(t *testing.T) {
	env := newGuardEnv()
	cr := NewChainResolver(env.gc, env.fc)

	withReturn := func(ret string) *model.CodeElement {
		e := model.NewExternalElement(model.Method, "next", "ext.Owner.next")
		e.GetMores()[constants.MethodReturnType] = ret
		return e
	}

	receivers := map[string]*model.CodeElement{
		"external-method-nil-extra": model.NewExternalElement(model.Method, "split", "String.split"),
		"external-method-with-ret":  withReturn("String"),
		"external-method-array-ret": withReturn("String[]"),
		"external-field-nil-extra":  model.NewExternalElement(model.Field, "value", "ext.Owner.value"),
		"external-class-nil-extra":  model.NewExternalElement(model.Class, "Class", "java.lang.Class"),
	}

	segments := []ExpressionSegment{
		{Kind: SegmentField, Name: "value"},
		{Kind: SegmentMethod, Name: "call"},
		{Kind: SegmentMethod, Name: "ref", IsMethodRef: true},
		{Kind: SegmentArray},
		{Kind: SegmentClass, Name: "Inner"},
	}

	for rname, recv := range receivers {
		for _, seg := range segments {
			rname, recv, seg := rname, recv, seg
			t.Run(rname+"/"+segKindName(seg.Kind), func(t *testing.T) {
				defer func() {
					if p := recover(); p != nil {
						t.Fatalf("外部接收者 %s 的段 %v 触发 panic: %v", recv.QualifiedName, seg.Kind, p)
					}
				}()
				_ = cr.resolveSegment(recv, seg, 0, nil)
			})
		}
	}

	// 明确语义：外部方法上的数组下标必须保持接收者（不能丢链、不能构造幻影类型）。
	ext := model.NewExternalElement(model.Method, "split", "String.split")
	got := cr.resolveSegment(ext, ExpressionSegment{Kind: SegmentArray}, 0, nil)
	if got != ext {
		t.Fatalf("外部方法上的数组下标应保持接收者，got %v", got)
	}
}

func segKindName(k SegmentKind) string {
	switch k {
	case SegmentField:
		return "field"
	case SegmentMethod:
		return "method"
	case SegmentArray:
		return "array"
	case SegmentClass:
		return "class"
	}
	return "unknown"
}
