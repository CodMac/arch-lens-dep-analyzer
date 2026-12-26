package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestRelationEnricherKeepsInternalTargetIntact 关系增强器只能就地改写「外部兜底
// 符号」（IsFormExternal），不得改写已注册的内部定义元素：关系 Target 与全局/
// 文件索引共享同一 *CodeElement 指针，改写 Name/QN 会让索引键与元素身份脱节。
//
// 覆盖三类会写 Target 的增强器：
//   - CreateEnricher：super() 归一化为 Object（若 super() 解析到内部父构造器）；
//   - ThrowEnricher：helper.Clean 清洗内部异常类型名/QN；
//   - AnnotationEnricher：截断内部注解 QN 的参数列表。
func TestRelationEnricherKeepsInternalTargetIntact(t *testing.T) {
	paths := ResolvePaths(t, "extractor/rel_shared_target")
	gc, _ := RunExtraction(t, TestDataDir, paths)

	cases := []struct {
		qn   string
		kind model.ElementKind
	}{
		{"st.Base.Base()", model.Method},
		{"st.MyEx.MyEx(String)", model.Method},
		{"st.MyAnno", model.KAnnotation},
	}
	for _, c := range cases {
		entry, ok := gc.FindByQualifiedName(c.qn)
		if !ok {
			t.Fatalf("内部定义 %q 在关系增强后从全局索引消失", c.qn)
		}
		if entry.Element.QualifiedName != c.qn {
			t.Errorf("内部定义元素身份被关系增强器改写：want %q, got Name=%q QN=%q",
				c.qn, entry.Element.Name, entry.Element.QualifiedName)
		}
		if entry.Element.Kind != c.kind {
			t.Errorf("内部定义 %q Kind=%s, want %s", c.qn, entry.Element.Kind, c.kind)
		}
	}
}
