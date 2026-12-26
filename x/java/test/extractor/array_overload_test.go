package extractor_test

import (
	"path/filepath"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	javatest "github.com/CodMac/arch-lens-dep-analyzer/x/java/test"
)

// TestExtractorArrayOverloadMatrix 数组维度是 Java 重载签名的一部分：
// `take(byte)` 与 `take(byte[])`、`takeBox(Box)` 与 `takeBox(Box[])` 是不同方法。
// 覆盖实参来源的全矩阵（变量/形参/字段/数组创建/强转/方法返回），
// 并验证 parameters_with_qn / return_type_with_qn 保留 `[]`。
//
// 修复前 binder 解析 QN 时经 helper.Clean 把 `[]` 剥掉，使数组/非数组重载
// 的 parameters_with_qn 打平；pickBestOverload 与实参类型推断也丢数组维度，
// 导致 `take(byte[])` 被解析成 `take(byte)`。
func TestExtractorArrayOverloadMatrix(t *testing.T) {
	const pkg = "com.example.rel.arrayoverload"
	const cls = pkg + ".ArrayOverload"

	paths := javatest.ResolvePaths(t, "extractor/array_overload")
	root := filepath.Join(javatest.TestDataDir, "extractor", "array_overload")
	gc, rels := javatest.RunExtraction(t, root, paths)

	// --- 1. 声明侧 Mores 必须保留数组维度 ---
	javatest.AssertMores(t, gc, cls+".take(byte[])", constants.MethodParametersWithQN, []string{"byte[]"})
	javatest.AssertMores(t, gc, cls+".takeBox(Box[])", constants.MethodParametersWithQN, []string{cls + ".Box[]"})
	javatest.AssertMores(t, gc, cls+".takeMatrix(int[][])", constants.MethodParametersWithQN, []string{"int[][]"})
	javatest.AssertMores(t, gc, cls+".bytes()", constants.MethodReturnTypeWithQN, "byte[]")
	javatest.AssertMores(t, gc, cls+".boxes()", constants.MethodReturnTypeWithQN, cls+".Box[]")

	// --- 2. 调用侧按 (源码行, 目标 QN) 精确断言 ---
	want := map[int]string{
		26: cls + ".take(byte)",
		27: cls + ".take(byte[])",
		28: cls + ".take(byte[])",
		29: cls + ".take(byte[])",
		30: cls + ".take(byte[])",
		31: cls + ".take(byte[])",
		33: cls + ".takeObject(Object)",
		34: cls + ".takeObject(Object[])",
		35: cls + ".takeObject(Object[])",
		37: cls + ".takeBox(Box)",
		38: cls + ".takeBox(Box[])",
		39: cls + ".takeBox(Box[])",
		40: cls + ".takeBox(Box[])",
		42: cls + ".takeMatrix(int[][])",
	}

	found := make(map[int][]string)
	for _, r := range rels {
		if r.Type != model.Call || r.Source == nil || r.Target == nil || r.Location == nil {
			continue
		}
		if r.Source.QualifiedName != cls+".run(byte,byte[],Box,Box[],Object,Object[],int[][])" {
			continue
		}
		line := r.Location.StartLine
		if _, ok := want[line]; ok {
			found[line] = append(found[line], r.Target.QualifiedName)
		}
	}

	// 同一行可能还有嵌套调用（如 `take(bytes())` 同时产出 bytes() 与 take(...)），
	// 因此按行比较目标集合而非取首条。
	for line, target := range want {
		matched := false
		for _, got := range found[line] {
			if got == target {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("第 %d 行重载解析错误：got %v, want 含 %s", line, found[line], target)
		}
	}
}
