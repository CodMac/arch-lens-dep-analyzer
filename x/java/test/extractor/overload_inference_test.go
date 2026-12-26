package extractor_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorOverloadArgInference 覆盖「外部方法返回类型未知 → 实参 unknown →
// 同元数重载按声明顺序决胜」这一族缺陷。每个用例的 CALL 目标都必须是 JLS
// 选择的重载，尤其不能是调用者自身（除真实递归）。
//
// 场景矩阵：
//  1. 包装类型拆箱方法：intValue/longValue/booleanValue/doubleValue ->
//     primitive 重载（原误选包装重载 = 自环）。
//  2. 静态解析方法：Integer.parseInt -> int 重载。
//  3. `Collection.toArray(T[])` 返回 T[] -> 以数组实参按固定元数调用 varargs
//     构造器（原误选 List 构造器 = 自环）。
//  4. `Throwable.getStackTrace()` -> StackTraceElement[] 重载（原误选
//     Throwable 重载 = 自环）。
//  5. `String.length()` -> int 重载。
//  6. 真实递归：单候选或精确匹配的自调用必须保持自环。
func TestExtractorOverloadArgInference(t *testing.T) {
	const cls = "x.infer.OverloadInferenceSuite"

	paths := javatest.ResolvePaths(t, "extractor/overload_inference/x/infer")
	root := filepath.Join(javatest.TestDataDir, "extractor", "overload_inference")
	_, rels := javatest.RunExtraction(t, root, paths)

	cases := []struct {
		src, target string
	}{
		{cls + ".unboxInt(Integer)", cls + ".add(int)"},
		{cls + ".unboxLong(Long)", cls + ".take(long)"},
		{cls + ".unboxBoolean(Boolean)", cls + ".flag(boolean)"},
		{cls + ".unboxDouble(Double)", cls + ".real(double)"},
		{cls + ".parseInt(String)", cls + ".intAdd(int)"},
		{cls + ".Composite.Composite(List)", cls + ".Composite.Composite(Agent...)"},
		{cls + ".sameStackTrace(Throwable,Throwable)", cls + ".eq(StackTraceElement[],StackTraceElement[])"},
		{cls + ".stringLen(String)", cls + ".intAdd(int)"},
		{cls + ".unboxChar(Character)", cls + ".letter(char)"},
		{cls + ".unboxFloat(Float)", cls + ".realF(float)"},
		{cls + ".objectGetClass(Object)", cls + ".klass(Class)"},
		{cls + ".listSize(java.util.List)", cls + ".intAdd(int)"},
		{cls + ".stringTrim(String)", cls + ".text(String)"},
	}
	for _, c := range cases {
		if !hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s 应 CALL %s", c.src, c.target)
		}
	}

	// 不能退化为包装/引用重载或自环。
	for _, c := range []struct{ src, target string }{
		{cls + ".unboxInt(Integer)", cls + ".add(Integer)"},
		{cls + ".unboxLong(Long)", cls + ".take(Long)"},
		{cls + ".unboxBoolean(Boolean)", cls + ".flag(Boolean)"},
		{cls + ".unboxDouble(Double)", cls + ".real(Double)"},
		{cls + ".parseInt(String)", cls + ".intAdd(Object)"},
		{cls + ".Composite.Composite(List)", cls + ".Composite.Composite(List)"},
		{cls + ".sameStackTrace(Throwable,Throwable)", cls + ".eq(Throwable,Throwable)"},
		{cls + ".unboxChar(Character)", cls + ".letter(Character)"},
		{cls + ".unboxFloat(Float)", cls + ".realF(Float)"},
		{cls + ".objectGetClass(Object)", cls + ".klass(Object)"},
		{cls + ".stringTrim(String)", cls + ".text(Object)"},
	} {
		if hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s 不应 CALL %s", c.src, c.target)
		}
	}

	// 真实递归保持自环。
	for _, src := range []string{cls + ".fact(int)", cls + ".rec(long)"} {
		if !hasCallTarget(rels, src, src) {
			t.Errorf("%s 的递归 CALL 应保持自环", src)
		}
	}

	// 值/调用关系中不得出现指向方法自身的非法包装（除递归）。
	for _, r := range rels {
		if r.Type != model.Call || r.Source == nil || r.Target == nil {
			continue
		}
		if r.Source.QualifiedName == r.Target.QualifiedName &&
			!strings.Contains(r.Source.QualifiedName, "fact(") &&
			!strings.Contains(r.Source.QualifiedName, "rec(") {
			t.Errorf("非递归场景出现自环 CALL: %s", r.Source.QualifiedName)
		}
	}
}
