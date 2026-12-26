package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorGenericChainMatrix 穷举泛型接收者类型参数具体化：
// 接收者来源（变量/字段/new/cast/方法返回/this）× 类型参数位置（首位/次位/
// 泛型包装返回/数组返回）× 声明位置（直接父类/多级继承/接口/接口继承/继承字段）。
// 所有链的最终字段 `.address` 都必须落到 Dest.address（FIELD），不得退化为方法。
func TestExtractorGenericChainMatrix(t *testing.T) {
	paths := javatest.ResolvePaths(t, "extractor/generic_chain_matrix/pkg")
	root := filepath.Join(javatest.TestDataDir, "extractor", "generic_chain_matrix")
	_, rels := javatest.RunExtraction(t, root, paths)

	const cls = "com.example.rel.genchain.GenericChainMatrix."
	field := cls + "Dest.address"

	cases := []struct{ src, why string }{
		{cls + "varFirst(Box)", "首位类型参数变量接收者"},
		{cls + "varSecond(Pair)", "次位类型参数变量接收者"},
		{cls + "varWrap(Box)", "泛型包装返回 Wrapper<T> 链式传递"},
		{cls + "varArray(Box)", "数组返回 T[] 的元素类型"},
		{cls + "inherit(DestBox)", "直接父类泛型实参"},
		{cls + "inheritField(DestBox)", "继承字段 T value 的类型具体化"},
		{cls + "inheritMulti(Leaf)", "多级继承 Leaf -> Mid<Dest> -> BaseBox<T>"},
		{cls + "iface(ProviderImpl)", "接口继承 SubProvider -> Provider<Dest>"},
		{cls + "varWildcard(Box)", "通配符上界 ? extends Dest"},
		{cls + "staticField()", "静态字段接收者"},
		{cls + "newExpr()", "new Box<Dest>() 接收者"},
		{cls + "newPair()", "new Pair<String,Dest>() 次位类型参数"},
		{cls + "newInherit()", "new 子类继承泛型父类"},
		{cls + "castExpr(Object)", "强转 (Box<Dest>) 接收者"},
		{cls + "methodChain()", "方法返回 Box<Dest> 作为接收者"},
		{cls + "methodPairChain()", "方法返回 Pair<String,Dest> 作为接收者（次位）"},
		{cls + "ThisSub.fromThis()", "this 上继承的字段与方法"},
	}

	for _, c := range cases {
		found := false
		for _, r := range rels {
			if r.Type != model.Assign || r.Source == nil || r.Target == nil ||
				r.Source.QualifiedName != c.src {
				continue
			}
			if r.Target.QualifiedName == field && r.Target.Kind == model.Field {
				found = true
			}
			if r.Target.Kind == model.Method {
				t.Errorf("%s（%s）的 ASSIGN 目标退化为方法：%s",
					c.src, c.why, r.Target.QualifiedName)
			}
		}
		if !found {
			t.Errorf("%s（%s）缺少 ASSIGN -> %s（FIELD）", c.src, c.why, field)
		}
	}
}
