package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorInheritanceSupertypes 覆盖「直接父类型」的全部形态与键位：
// 父类、class implements（java.class.interfaces）、interface extends 与
// enum implements（java.interface.interfaces）。所有遍历点都必须同时读取三个键，
// 不能按 Kind 二选一，否则 enum/interface 链会静默丢失。
func TestExtractorInheritanceSupertypes(t *testing.T) {
	const pkg = "x.sup"

	paths := javatest.ResolvePaths(t, "extractor/inheritance_supertypes/x/sup")
	root := filepath.Join(javatest.TestDataDir, "extractor", "inheritance_supertypes")
	gc, rels := javatest.RunExtraction(t, root, paths)

	// 0. 关系：enum implements 接口必须产出 IMPLEMENT（枚举元数据此前完全缺失），
	//    接口继承父接口产出 EXTEND。
	for _, c := range []struct {
		typ         model.DependencyType
		src, target string
	}{
		{model.Implement, pkg + ".Leaf", pkg + ".Mid"},
		{model.Extend, pkg + ".Mid", pkg + ".Root"},
		{model.Implement, pkg + ".Diamond", pkg + ".DiamondC"},
	} {
		if !hasRelTarget(rels, c.typ, c.src, c.target) {
			t.Errorf("%s %s 应指向 %s", c.typ, c.src, c.target)
		}
	}

	// 1. CALL：继承/实现的方法成员（含 diamond 去重与最近覆写）。
	for _, c := range []struct{ src, target string }{
		{pkg + ".Use.callEnum(Leaf)", pkg + ".Mid.midDefault()"},
		{pkg + ".Use.callRecord(Rec)", pkg + ".Root.rootDefault()"},
		{pkg + ".Use.callDiamond(Diamond)", pkg + ".DiamondA.diamond()"},
		{pkg + ".Use.callNearest(NearSub)", pkg + ".NearSub.near()"},
		// 容器类型列表必须包含 Interface/Enum，否则裸调用退化为外部符号。
		{pkg + ".Root.rootDefault()", pkg + ".Root.rootHelper()"},
		{pkg + ".Leaf.callBare()", pkg + ".Root.rootDefault()"},
	} {
		if !hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s 应命中 %s", c.src, c.target)
		}
	}

	// 2. USE：类体内裸名常量沿接口继承链解析（enum / class 两条入口）。
	for _, src := range []string{
		pkg + ".Leaf.constUse()",
		pkg + ".Rec.constUse()",
		pkg + ".Holder.constUse()",
		pkg + ".Use.enumStatic()",
		pkg + ".Use.enumReceiver(Leaf)",
	} {
		if !hasUseTarget(rels, src, pkg+".Root.CONST") {
			t.Errorf("%s 中的 CONST 应解析到 %s.Root.CONST", src, pkg)
		}
	}

	// 3. 继承的嵌套类型：enum/class 以简单名引用父接口中的 Nested。
	for _, qn := range []string{
		pkg + ".Leaf.nestedUse()",
		pkg + ".Rec.nestedUse()",
		pkg + ".Holder.nestedUse()",
	} {
		javatest.AssertMores(t, gc, qn, constants.MethodReturnTypeWithQN, pkg+".Root.Nested")
	}
}

// hasUseTarget 判断是否存在 src → target 的 USE 关系。
func hasUseTarget(rels []*model.DependencyRelation, src, target string) bool {
	for _, r := range rels {
		if r.Type == model.Use && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == src && r.Target.QualifiedName == target {
			return true
		}
	}
	return false
}
