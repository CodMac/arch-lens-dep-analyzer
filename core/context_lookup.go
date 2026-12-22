package core

import "strings"

// SameFilePath 判断两个文件路径是否指向同一文件。
// 引擎不同阶段可能混用绝对路径与相对项目根路径（收集阶段元素 Path 为绝对，
// 提取阶段 FileContext.FilePath 为相对），直接 == 会漏匹配。
func SameFilePath(a, b string) bool {
	a = strings.ReplaceAll(a, "\\", "/")
	b = strings.ReplaceAll(b, "\\", "/")
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	ta := strings.TrimPrefix(a, "./")
	tb := strings.TrimPrefix(b, "./")
	return strings.HasSuffix(a, "/"+tb) || strings.HasSuffix(b, "/"+ta)
}

// FindByQualifiedNameScoped 优先在文件上下文内按 QN 查找定义，未命中再回退全局主索引。
//
// 该函数用于「词法作用域」语义的查找：父元素、宿主类型、外层类/作用域链。
// 同一 QN 可能在不同文件中重复出现（示例工程副本、测试桩、合并源、同名 static
// 函数等），全局主索引只会返回其中一份；若直接使用，会把 A.java 的成员解析到
// 另一份同名 A 上，产出跨文件的错误归属（CONTAIN、构造器 RETURN 等）。
//
// 纯类型引用（可能跨文件且 QN 已唯一）不必使用本函数；当引用名本身可跨文件
// 重名时，应结合语言导入/包含规则解析，而不是直接查全局主索引。
func FindByQualifiedNameScoped(gc GlobalContext, fc FileContext, qn string) (*DefinitionEntry, bool) {
	if qn == "" {
		return nil, false
	}
	if fc != nil {
		if entry, ok := fc.FindByQualifiedName(qn); ok {
			return entry, true
		}
	}
	if gc == nil {
		return nil, false
	}
	return gc.FindByQualifiedName(qn)
}

// FindOverloadCandidatesScoped 与 GlobalContext.FindOverloadCandidates 相同，
// 但当候选里存在当前文件内的条目时，仅返回这些条目。
//
// 重载索引按「去参 QN」聚合，跨文件同 QN 的方法/构造器会同时进入候选；
// 调用方（成员解析、构造器消解）必须优先选当前文件的定义，否则会把 b.java
// 的 `new Helper()` 解析到 a.java 里同名 Helper 的构造器。
func FindOverloadCandidatesScoped(gc GlobalContext, fc FileContext, noParamsQN string) ([]*DefinitionEntry, bool) {
	entries, ok := gc.FindOverloadCandidates(noParamsQN)
	if !ok || fc == nil || len(entries) == 0 {
		return entries, ok
	}
	self := fc.FilePath()
	same := make([]*DefinitionEntry, 0, len(entries))
	for _, e := range entries {
		if SameFilePath(e.Element.Path, self) {
			same = append(same, e)
		}
	}
	if len(same) > 0 {
		return same, true
	}
	return entries, true
}
