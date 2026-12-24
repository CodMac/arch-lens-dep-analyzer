package extractor_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorArrayScenarioMatrix 穷举「数组维度参与类型身份」的其余场景：
// 数组下标取元素、多维 new、Object[] 协变、泛型实参中的数组、record/Lombok 数组组件、
// type-use 注解与空白数组、instanceof 数组模式、数组元素的链式调用。
func TestExtractorArrayScenarioMatrix(t *testing.T) {
	const pkg = "com.example.rel.arrayscenarios"
	const cls = pkg + ".ArrayScenarios"

	paths := javatest.ResolvePaths(t, "extractor/array_scenarios")
	root := filepath.Join(javatest.TestDataDir, "extractor", "array_scenarios")
	gc, rels := javatest.RunExtraction(t, root, paths)

	// --- 1. 调用侧重载：数组元素/多维创建/协变/varargs ---
	want := map[string]string{
		cls + ".useArrayElement(Box[])":                          cls + ".pick(Box)",
		cls + ".useFieldElement()":                               cls + ".pick(Box)",
		cls + ".useParenthesized(Box[])":                         cls + ".pick(Box)",
		cls + ".useMethodArray()":                                cls + ".pick(Box[])",
		cls + ".useNew2d()":                                      cls + ".matrix(int[][])",
		cls + ".useRow(int[][])":                                 cls + ".matrix(int[])",
		cls + ".useAll(int[][])":                                 cls + ".matrix(int[][])",
		cls + ".useObjectCovariance(String[])":                   cls + ".any(Object[])",
		cls + ".useExactArray(Object[])":                         cls + ".any(Object[])",
		cls + ".useScalarAny(Object)":                            cls + ".any(Object)",
		cls + ".useVarargsArray(String[])":                       cls + ".va(String[]...)",
		cls + ".useVarargsScalar(String)":                        cls + ".va(String)",
		cls + ".useElementChain(Box[])":                          cls + ".Box.value()",
		cls + ".useSupplierElement(java.util.function.Supplier)": cls + ".Box.value()",
	}
	for src, target := range want {
		if !hasCallTarget(rels, src, target) {
			t.Errorf("%s 应命中 %s", src, target)
		}
	}

	// --- 2. 声明侧 Mores：泛型实参/数组、type-use 注解、空白、varargs ---
	// 方法 QN 的参数列表剥泛型实参（与源码规则一致），保留数组/变长后缀。
	javatest.AssertMores(t, gc, cls+".gen(List[])", constants.MethodParametersWithQN, []string{"java.util.List[]"})
	javatest.AssertMores(t, gc, cls+".gen2(java.util.Map[])", constants.MethodParametersWithQN, []string{"java.util.Map[]"})
	javatest.AssertMores(t, gc, cls+".space(byte[],int[])", constants.MethodParametersWithQN, []string{"byte[]", "int[]"})
	javatest.AssertMores(t, gc, cls+".va(String[]...)", constants.MethodParametersWithQN, []string{"String[]..."})
	javatest.AssertMores(t, gc, cls+".boxesField", constants.FieldRawType, "Box[]")
	javatest.AssertMores(t, gc, cls+".annField", constants.FieldRawType, "byte[]")

	// --- 3. record 组件数组：字段、访问器返回、规范构造器参数 ---
	javatest.AssertMores(t, gc, cls+".Holder.data", constants.FieldRawType, "byte[]")
	javatest.AssertMores(t, gc, cls+".Holder.lists", constants.FieldRawType, "List<String>[]")
	javatest.AssertMores(t, gc, cls+".Holder.data()", constants.MethodReturnTypeWithQN, "byte[]")
	javatest.AssertMores(t, gc, cls+".Holder.lists()", constants.MethodReturnTypeWithQN, "java.util.List[]")
	javatest.AssertMores(t, gc, cls+".Holder.Holder(byte[],List[])", constants.MethodParametersWithQN, []string{"byte[]", "java.util.List[]"})

	// --- 4. instanceof 数组模式变量保留数组维度 ---
	foundPattern := false
	for _, fc := range gc.FileContexts() {
		for _, entry := range fc.Definitions() {
			elem := entry.Element
			if elem.Kind != model.Variable || elem.Name != "s" || !strings.Contains(elem.QualifiedName, "isArrayPattern") {
				continue
			}
			foundPattern = true
			javatest.AssertMores(t, gc, elem.QualifiedName, constants.VariableRawType, "String[]")
			javatest.AssertMores(t, gc, elem.QualifiedName, constants.VariableTypeWithQN, "String[]")
		}
	}
	if !foundPattern {
		t.Errorf("instanceof 数组模式变量 s 未产出")
	}
}

func hasCallTarget(rels []*model.DependencyRelation, src, target string) bool {
	for _, r := range rels {
		if r.Type == model.Call && r.Source != nil && r.Target != nil &&
			r.Source.QualifiedName == src && r.Target.QualifiedName == target {
			return true
		}
	}
	return false
}
