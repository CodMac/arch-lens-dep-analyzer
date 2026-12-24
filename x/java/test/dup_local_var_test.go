package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// TestExtractorDuplicateLocalVarSameFile 回归：跨文件存在同包同名类（QN 完全相同）时，
// 方法/块内局部变量的 USE 必须解析到**当前文件**的定义，不能回退全局主索引命中
// 另一个文件的同名变量。
//
// 触发形态（Activiti activiti-examples 多个 DemoApplication 模块）：
//
//	for (ProcessDefinition pd : page.getContent()) { logger.info("..." + pd); }
//
// 多个文件都有 `run(String...)` 与 foreach 变量 pd，QN 都是
// `...DemoApplication.run(String...).block$1.pd`；文件内作用域查找未命中时
// 回退 gc.FindByQualifiedName 会稳定命中同 QN 的另一文件，产出跨文件 USE。
func TestExtractorDuplicateLocalVarSameFile(t *testing.T) {
	paths := resolveSuitePaths(t, "dup_local_var/a", "dup_local_var/b")
	_, rels := RunExtraction(t, TestDataDir, paths)

	seen := map[string]bool{}
	names := map[string]bool{}
	for _, r := range rels {
		if r.Type != model.Use || r.Source == nil || r.Target == nil {
			continue
		}
		// 局部变量只可能在同一文件被引用：任何跨文件 Variable USE 都是索引
		// 与 Definitions() 脱节后回退全局主索引造成的误解析。
		if r.Target.Kind != model.Variable {
			continue
		}
		src := r.Source.Path
		dst := r.Target.Path
		seen[src] = true
		names[r.Target.Name] = true
		if !samePath(src, dst) {
			t.Errorf("局部变量 %s 的 USE 跨文件解析：source=%q target=%q", r.Target.Name, src, dst)
		}
	}
	if len(seen) != 2 {
		t.Fatalf("应有来自两个文件的局部变量 USE，实际来源文件数 %d", len(seen))
	}
	// 覆盖收集后期会被就地改写的各类变量形态。
	for _, n := range []string{"pd", "in", "e", "local", "sw"} {
		if !names[n] {
			t.Errorf("未观察到变量 %q 的 USE（作用域重挂场景未被覆盖）", n)
		}
	}
}

// samePath 归一化路径分隔符后比较（引擎内部混用绝对/相对路径）。
func samePath(a, b string) bool {
	n := func(s string) string {
		out := make([]rune, 0, len(s))
		for _, r := range s {
			if r == '\\' {
				r = '/'
			}
			out = append(out, r)
		}
		return string(out)
	}
	return n(a) == n(b)
}
