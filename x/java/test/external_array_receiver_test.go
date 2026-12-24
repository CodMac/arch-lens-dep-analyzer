package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExtractorExternalArrayReceiver 回归：外部方法返回数组后再下标访问
// （`s.split(",")[0]`）不得因外部方法元素没有 Extra（Mores 为空）而空指针崩溃。
//
// SegmentArray 之前直接用 curr.Extra.Mores 读取返回类型；NewExternalElement
// 构造的外部方法 Extra 为 nil，数组下标段会 panic，导致整个仓库分析中断。
func TestExtractorExternalArrayReceiver(t *testing.T) {
	paths := resolveSuitePaths(t, "external_array_receiver")
	_, rels := RunExtraction(t, TestDataDir, paths)

	// 链应在外部接收者上解析出 split 的 CALL，并继续完成数组下标（不崩溃）。
	if rel := findRel(rels, func(r *model.DependencyRelation) bool {
		return r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == "extarr.ExtArray.first(String)" &&
			r.Target.QualifiedName == "String.split()" && r.Target.IsFormExternal
	}); rel == nil {
		t.Error("外部方法 s.split() 的 CALL 未找到")
	}
}
