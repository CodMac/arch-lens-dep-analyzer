package extractor_test

import (
	"path/filepath"
	"testing"

	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorOverloadLiteralInference 穷举「实参表达式形态未建模 → 类型推断
// 退化为 unknown → 同元数重载按声明顺序决胜」这一族缺陷的其余形态。
// 每个重载对都把宽泛类型声明在前，且每个场景独立方法，因此命中精确重载
// 只能来自该场景自身的实参推断：
//
//   - 字面量后缀：char / long（十进制/十六/二进制/八进制）/ float；
//   - 文本块（text block）作为字符串实参；
//   - 字符串拼接、数值二元表达式、关系/逻辑表达式、一元取反；
//   - 三元表达式（两分支同型）；
//   - switch 表达式；
//   - `this` 实参与 `this.field` 字段访问；
//   - 类字面量 `X.class`。
func TestExtractorOverloadLiteralInference(t *testing.T) {
	const cls = "x.infer.LiteralOverloadSuite"

	paths := javatest.ResolvePaths(t, "extractor/overload_inference_literals/x/infer")
	root := filepath.Join(javatest.TestDataDir, "extractor", "overload_inference_literals")
	_, rels := javatest.RunExtraction(t, root, paths)

	cases := []struct{ src, target, why string }{
		{cls + ".pChar(char)", cls + ".charArg(char)", "字符字面量 'a'"},
		{cls + ".pLongDec()", cls + ".longArg(long)", "十进制 long 字面量 1L"},
		{cls + ".pLongHex()", cls + ".longArg(long)", "十六进制 long 字面量 0x1FL"},
		{cls + ".pLongBin()", cls + ".longArg(long)", "二进制 long 字面量 0b101L"},
		{cls + ".pLongOct()", cls + ".longArg(long)", "八进制 long 字面量 010L"},
		{cls + ".pFloatDec()", cls + ".floatArg(float)", "float 字面量 1.0f"},
		{cls + ".pFloatExp()", cls + ".floatArg(float)", "float 字面量 1e3f"},
		{cls + ".pTextBlock()", cls + ".stringArg(String)", "文本块实参"},
		{cls + ".pConcat(int)", cls + ".stringArg(String)", "字符串拼接 \"a\" + i"},
		{cls + ".pBinary(int)", cls + ".binaryArg(int)", "数值二元表达式 i + 1"},
		{cls + ".pTernary(int,boolean)", cls + ".condArg(int)", "三元表达式（两分支 int）"},
		{cls + ".pRelational(int)", cls + ".boolArg(boolean)", "关系表达式 i > 0"},
		{cls + ".pUnary(boolean)", cls + ".boolArg(boolean)", "一元逻辑取反 !b"},
		{cls + ".pInstanceof(int)", cls + ".boolArg(boolean)", "instanceof 表达式"},
		{cls + ".pThis()", cls + ".thisArg(LiteralOverloadSuite)", "this 实参"},
		{cls + ".pThisField()", cls + ".fieldArg(String)", "this.field 字段访问"},
		{cls + ".pClassLiteral()", cls + ".classArg(Class)", "类字面量 String.class"},
		{cls + ".pSwitch(int)", cls + ".switchArg(int)", "switch 表达式（结果 int）"},
	}
	for _, c := range cases {
		if !hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s：%s 应 CALL %s", c.why, c.src, c.target)
		}
	}

	// 不得回退到声明顺序靠前的宽泛重载。
	for _, c := range []struct{ src, target, why string }{
		{cls + ".pChar(char)", cls + ".charArg(int)", "char 实参不应选 int 重载"},
		{cls + ".pLongDec()", cls + ".longArg(int)", "long 字面量不应选 int 重载"},
		{cls + ".pFloatDec()", cls + ".floatArg(double)", "float 字面量不应选 double 重载"},
		{cls + ".pConcat(int)", cls + ".stringArg(Object)", "字符串拼接不应选 Object 重载"},
		{cls + ".pBinary(int)", cls + ".binaryArg(Object)", "数值二元表达式不应选 Object 重载"},
		{cls + ".pTernary(int,boolean)", cls + ".condArg(long)", "三元表达式不应选 long 重载"},
		{cls + ".pThis()", cls + ".thisArg(Object)", "this 实参不应选 Object 重载"},
		{cls + ".pThisField()", cls + ".fieldArg(Object)", "this.field 不应选 Object 重载"},
		{cls + ".pClassLiteral()", cls + ".classArg(Object)", "类字面量不应选 Object 重载"},
		{cls + ".pSwitch(int)", cls + ".switchArg(Object)", "switch 表达式不应选 Object 重载"},
	} {
		if hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s：%s 不应 CALL %s", c.why, c.src, c.target)
		}
	}
}

// TestExtractorOverloadSpecificity 锁定 JLS §15.12.2.5「最具体方法」与
// 方向性可赋值：两个重载都适用时选参数类型更具体的那个，而不是声明顺序
// 靠前的那个；null 实参同样按最具体参数类型选择；枚举常量实参按枚举类型。
func TestExtractorOverloadSpecificity(t *testing.T) {
	const cls = "x.infer.SpecificitySuite"

	paths := javatest.ResolvePaths(t, "extractor/overload_inference_specificity/x/infer")
	root := filepath.Join(javatest.TestDataDir, "extractor", "overload_inference_specificity")
	_, rels := javatest.RunExtraction(t, root, paths)

	cases := []struct{ src, target, why string }{
		{cls + ".pPick(String)", cls + ".pick(String)", "String 实参：pick(String) 比 pick(Object) 更具体"},
		{cls + ".pTake(String)", cls + ".take(String)", "String 实参：take(String) 比 take(CharSequence) 更具体"},
		{cls + ".pTakeCs(CharSequence)", cls + ".take(CharSequence)", "CharSequence 实参（精确匹配）"},
		{cls + ".pArr(String[])", cls + ".arr(String[])", "String[] 实参：arr(String[]) 比 arr(Object[]) 更具体"},
		{cls + ".pNull()", cls + ".pickNull(String)", "null 实参：pickNull(String) 比 pickNull(Object) 更具体"},
		{cls + ".pEnum()", cls + ".enumArg(Color)", "枚举常量 Color.RED 的实参类型为枚举自身"},
		{"x.infer.SuperArgSuite.pSuper()", "x.infer.SuperBase.supArg(SuperBase)", "super 实参的静态类型为直接父类型"},
	}
	for _, c := range cases {
		if !hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s：%s 应 CALL %s", c.why, c.src, c.target)
		}
	}

	for _, c := range []struct{ src, target, why string }{
		{cls + ".pPick(String)", cls + ".pick(Object)", "String 实参不应选 pick(Object)"},
		{cls + ".pTake(String)", cls + ".take(CharSequence)", "String 实参不应选 take(CharSequence)"},
		{cls + ".pArr(String[])", cls + ".arr(Object[])", "String[] 实参不应选 arr(Object[])"},
		{cls + ".pNull()", cls + ".pickNull(Object)", "null 实参不应选 pickNull(Object)"},
		{cls + ".pEnum()", cls + ".enumArg(Object)", "Color.RED 不应选 enumArg(Object)"},
		{"x.infer.SuperArgSuite.pSuper()", "x.infer.SuperBase.supArg(Object)", "super 实参不应选 Object 重载"},
	} {
		if hasCallTarget(rels, c.src, c.target) {
			t.Errorf("%s：%s 不应 CALL %s", c.why, c.src, c.target)
		}
	}
}
