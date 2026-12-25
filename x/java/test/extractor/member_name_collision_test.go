package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorMemberNameCollision 覆盖「同容器内类型与值同名 + `$N` 消歧后缀」
// 与「跨行类型文本」两类缺陷：
//
//   - 字段与嵌套类同名时，字段 QN 带 `$N`，但引用点仍写源码名；值位置的
//     字段引用必须按 Name 回查并过滤 Kind，否则会命中同名的类型元素
//     （ASSIGN Target Kind=CLASS）。
//   - 跨行书写的强转类型（`(a.b\n  .C)`）必须归一化空白后再解析/比较，
//     否则重载消歧退化为调用者自身。
//   - 外部 JDK 静态工厂（`ByteBuffer.wrap`）作为实参时按知识表推断返回类型。
func TestExtractorMemberNameCollision(t *testing.T) {
	const cls = "x.collision.NameCollisionSuite"
	const builder = cls + ".Builder"

	paths := javatest.ResolvePaths(t, "extractor/member_name_collision/x/collision")
	root := filepath.Join(javatest.TestDataDir, "extractor", "member_name_collision")
	gc, rels := javatest.RunExtraction(t, root, paths)

	// 1. 同名字段的初始化赋值目标不得命中同名的类型元素。目标正确解析为字段
	// 自身后，`source == target` 的自赋值会按既有口径过滤，因此这里断言
	// 「不存在 Target Kind=CLASS 的 ASSIGN」，而不是要求关系一定产出。
	fieldQN := cls + ".Tick$2"
	for _, r := range rels {
		if r.Type != model.Assign || r.Source == nil || r.Target == nil {
			continue
		}
		if r.Source.QualifiedName != fieldQN {
			continue
		}
		if r.Target.Kind == model.Class {
			t.Errorf("字段 %s 的 ASSIGN 目标误命中同名类型 %s", fieldQN, r.Target.QualifiedName)
		}
	}

	// 2. ByteBuffer.wrap 作为实参 -> ByteBuffer 重载（不是 byte[] 重载）。
	if !hasCallTarget(rels, cls+".probe(byte[],String)", cls+".fromBinary(java.nio.ByteBuffer,String)") {
		t.Errorf("ByteBuffer.wrap 实参应命中 fromBinary(java.nio.ByteBuffer,String)")
	}
	if hasCallTarget(rels, cls+".probe(byte[],String)", cls+".fromBinary(byte[],String)") {
		t.Errorf("ByteBuffer.wrap 实参不应命中 fromBinary(byte[],String)")
	}

	// 2b. 源码内全限定静态调用 -> Factory.make；全限定 JDK 调用不得错拼成 `java.wrap()`。
	if !hasCallTarget(rels, cls+".probeInternalFqn(byte[])", cls+".Factory.make(byte[])") {
		t.Errorf("全限定静态调用应命中 Factory.make(byte[])")
	}
	for _, r := range rels {
		if r.Type != model.Call || r.Target == nil {
			continue
		}
		if r.Target.QualifiedName == "java.wrap()" {
			t.Errorf("全限定 JDK 静态调用目标错拼为 %s（应为 java.nio.ByteBuffer.wrap）", r.Target.QualifiedName)
		}
	}

	// 3. 跨行强转类型 -> Specific 重载；不得退化为调用者自身。
	specificQN := builder + ".mergeFrom(" + cls + ".Specific)"
	if !hasCallTarget(rels, builder+".probe(Msg)", specificQN) {
		t.Errorf("跨行强转实参应命中 %s", specificQN)
	}
	// 跨行书写的形参类型必须归一化为标准 QN，且 parameters_with_qn 同步。
	javatest.AssertMores(t, gc, specificQN, constants.MethodParametersWithQN, []string{cls + ".Specific"})
	if hasCallTarget(rels, builder+".probe(Msg)", builder+".mergeFrom(Msg)") {
		t.Errorf("跨行强转实参不应命中 mergeFrom(Msg)（调用者自身）")
	}
}
