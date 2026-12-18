// Package collector 实现 C/C++ 语言 core.Collector 接口：
// 将单个源文件解析为 FileContext（含全部代码元素定义与索引）。
//
// C/C++ 与 Java 的关键差异：
//   - QN 分隔符为 ::（namespace/类/方法层级）
//   - 声明与定义分离（FUNCTION_DECL/METHOD_DECL 与 FUNCTION/METHOD 成对）
//   - 条件编译在 Parser 层做「投影」：未选中分支按字节置空格（等长），
//     AST 中只保留一条语法完整的分支；条件标签由投影区间回填 cpp.condition
//   - 匿名 struct 不产独立元素，字段挂承载实体
package collector

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// maxASTDepth 是 AST 遍历的架构级深度上限。语法树深度由源码嵌套决定，
// 正常代码远低于该值；超限说明遇到了异常/畸形树，直接停止下钻以避免栈溢出。
const maxASTDepth = 512

// Collector 实现 core.Collector。
type Collector struct {
	resolver core.SymbolResolver

	// condRegions 条件编译分支区间：文件路径 -> 被选中的分支区间（按 Start 升序）。
	// 由 Parser 的预处理投影产出：AST 中已不存在 preproc_ifdef 节点，
	// 条件标签只能从投影结果回填。引擎按文件并行调用 CollectDefinitions，故需加锁。
	mu          sync.Mutex
	condRegions map[string][]preproc.Region
	// deadRegions #if 0 死区区间：文件路径 -> 死区（按 Start 升序）。
	// 原始树保留死区代码，需据此跳过其元素。
	deadRegions map[string][]preproc.Region
}

// New 创建 C/C++ Collector。
func New(resolver core.SymbolResolver) *Collector {
	return &Collector{
		resolver:    resolver,
		condRegions: make(map[string][]preproc.Region),
		deadRegions: make(map[string][]preproc.Region),
	}
}

// NormalizeDefinitions 实现 core.PostCollectNormalizer。
//
// 单文件收集时，类外/跨文件定义 `int ns::f(...)` 的声明器限定名含 `::`，
// isMethodContext 无法区分「namespace 限定」与「类限定」，一律暂判为
// Method/MethodDecl。全量定义可见后，若该函数的直接父级是 namespace
// （而非类型），则归正为 Function/FunctionDecl。
//
// 判定优先级：父级同时存在类型与同名 namespace 时按类型处理（保守，避免把
// 真正的类方法误判为自由函数）；父级未知时保持原 Kind。
func (c *Collector) NormalizeDefinitions(defs []*core.DefinitionEntry) {
	typeQNs := make(map[string]bool)
	nsQNs := make(map[string]bool)
	for _, d := range defs {
		switch d.Element.Kind {
		case model.Struct, model.Class, model.Enum:
			typeQNs[d.Element.QualifiedName] = true
		case model.Namespace:
			nsQNs[d.Element.QualifiedName] = true
		}
	}
	for _, d := range defs {
		elem := d.Element
		var want model.ElementKind
		switch elem.Kind {
		case model.Method:
			want = model.Function
		case model.MethodDecl:
			want = model.FunctionDecl
		default:
			continue
		}
		parent := d.ParentQN
		if parent == "" || typeQNs[parent] || !nsQNs[parent] {
			continue
		}
		elem.Kind = want
	}

	// 类外定义前缀补全：`Buffer::kCRLF` 定义在 `using namespace muduo::net;`
	// 之后，其真实 QN 是 `muduo::net::Buffer::kCRLF`。首段是裸名且不是已知
	// namespace/类型时，按全局唯一同名类型补全；同名类型有歧义则跳过。
	c.completeOutOfLinePrefixes(defs, typeQNs, nsQNs)
}

// completeOutOfLinePrefixes 把裸首段的类外定义 QN 补全为完整类型 QN，
// 并同步其子树（嵌套类型/成员）与展示层字段。
func (c *Collector) completeOutOfLinePrefixes(defs []*core.DefinitionEntry, typeQNs, nsQNs map[string]bool) {
	typeByShort := make(map[string]string)
	dupShort := make(map[string]bool)
	for _, d := range defs {
		e := d.Element
		switch e.Kind {
		case model.Struct, model.Class, model.Enum:
		default:
			continue
		}
		short := e.Name
		if short == "" {
			if parts := helper.SplitQN(e.QualifiedName); len(parts) > 0 {
				short = parts[len(parts)-1]
			}
		}
		if short == "" {
			continue
		}
		if q, ok := typeByShort[short]; ok && q != e.QualifiedName {
			dupShort[short] = true
		} else {
			typeByShort[short] = e.QualifiedName
		}
	}
	// 先确定「裸首段 -> 完整类型 QN」的补全映射。
	rewrite := make(map[string]string)
	for _, d := range defs {
		parent := d.ParentQN
		if parent == "" || strings.Contains(parent, helper.QNSep) {
			continue
		}
		if typeQNs[parent] || nsQNs[parent] || dupShort[parent] {
			continue
		}
		typeQN, ok := typeByShort[parent]
		if !ok || typeQN == parent {
			continue
		}
		rewrite[parent] = typeQN
	}
	if len(rewrite) == 0 {
		return
	}
	// 再按首段重写整棵子树（嵌套类型/成员/函数），保证父级链一致。
	for _, d := range defs {
		e := d.Element
		parts := helper.SplitQN(e.QualifiedName)
		if len(parts) < 2 {
			continue
		}
		full, ok := rewrite[parts[0]]
		if !ok {
			continue
		}
		e.QualifiedName = full + e.QualifiedName[len(parts[0]):]
		d.ParentQN = helper.PkgOf(e.QualifiedName)
		e.EnclosingQN = d.ParentQN
		e.NamespaceQN = helper.PkgOf(full)
		e.TypeQN = full
		e.GetMores()[constants.NamespaceName] = e.NamespaceQN
	}
}

// identified 描述一个待注册的元素及其声明器节点（QN 计算用）。
type identified struct {
	elem     *model.CodeElement
	declNode coreast.Node // 声明器节点（函数/变量/字段），可为 nil
	sig      string       // 函数参数签名 "(int,char*)"，非函数为空
	isDecl   bool         // 是否为「声明」（非定义）：声明与定义共享同一 QN，不参与重复计数
	relQN    string       // 类外定义的相对限定名（如 channel_operation::handler_work_base），可为空
	parentQN string       // 计算后的父级 QN（assignQN 填充）
}

// =============================================================================
// core.Collector 接口实现
// =============================================================================

// CollectDefinitions 从源文件收集符号定义并产出 FileContext。
func (c *Collector) CollectDefinitions(src coreast.SourceFile) (core.FileContext, error) {
	return c.collectDefinitions(src, nil)
}

// CollectDefinitionsTraced 是 CollectDefinitions 的计时版本（core.TracedCollector）。
func (c *Collector) CollectDefinitionsTraced(src coreast.SourceFile, tr *profile.Trace) (core.FileContext, error) {
	return c.collectDefinitions(src, tr)
}

func (c *Collector) collectDefinitions(src coreast.SourceFile, tr *profile.Trace) (core.FileContext, error) {
	if src == nil || src.Root() == nil {
		return nil, fmt.Errorf("empty source file")
	}
	root := src.Root()
	content := src.Content()
	path := src.Path()

	fCtx := cppctx.NewFileContext(path, root, &content)

	// Step 0: 文件自身元素
	end := tr.Sub("collect.file_elem")
	c.initFileElem(fCtx)
	end()

	// 条件编译区间：由 Parser 的投影结果提供（AST 中已无 preproc_* 节点）。
	//
	// 未选中分支的代码已被置空，但其中的 #include/#define/#undef/#pragma 仍被保留
	// （见 preproc.KeepIncludes），这些行仍会产出元素，因此 Dropped 区间也要参与
	// 条件标签回填，否则保留下来的宏/导入会丢失 cpp.condition。
	if ps, ok := src.(interface{ Preproc() *preproc.Result }); ok {
		if proj := ps.Preproc(); proj != nil {
			regions := make([]preproc.Region, 0, len(proj.Regions)+len(proj.Dropped))
			regions = append(regions, proj.Regions...)
			regions = append(regions, proj.Dropped...)
			if len(regions) > 0 {
				c.setCondRegions(path, regions)
			}
			if len(proj.Dead) > 0 {
				c.setDeadRegions(path, proj.Dead)
			}
		}
	}

	// Step 1: 顶层声明（#include）
	end = tr.Sub("collect.top_level")
	c.processTopLevelDeclarations(fCtx)
	end()

	// Step 2: 递归收集定义
	end = tr.Sub("collect.definitions")
	nameOccurrence := make(map[string]int)
	c.collectBasicDefinitions(root, fCtx, "", "", nil, nameOccurrence, 0)
	end()

	// Step 2b: 原始树补元素。投影树只保留每组一个分支，嵌套/其余分支的符号
	// 不在其中；原始树保留 preproc_* 节点与全部分支体，可补齐。
	// AddDefinition 按 QN+Kind 幂等，重复符号自动忽略。
	// 条件标签无需切换：首遍的 Regions/Dropped 区间已覆盖全部分支。
	var rawRoot coreast.Node
	end = tr.Sub("collect.raw_tree")
	if rp, ok := src.(interface{ RawRoot() coreast.Node }); ok {
		rawRoot = rp.RawRoot()
		if rawRoot != nil {
			c.collectBasicDefinitions(rawRoot, fCtx, "", "", nil, make(map[string]int), 0)
		}
	}
	end()

	// Step 2c: 分支回补。仅当原始树不可用（有 ERROR）时才有补充树。
	// 补充树只需遍历相对主树新增可见的分支体区间（AltSpans）；区间外的节点与
	// 主树一致，重复遍历会显著放大 collect 成本（大文件可达数十秒）。
	end = tr.Sub("collect.alt_tree")
	if ap, ok := src.(interface{ AltRoots() []coreast.Node }); ok {
		alts := ap.AltRoots()
		var altSpans [][][2]int
		if as, ok := src.(interface{ AltRootSpans() [][][2]int }); ok {
			altSpans = as.AltRootSpans()
		}
		var scopeIdx *scopeIndex
		if len(altSpans) > 0 {
			scopeIdx = buildScopeIndex(fCtx, content)
		}
		seenAlt := make(map[altNodeKey]bool)
		for i, altRoot := range alts {
			if altRoot == nil {
				continue
			}
			var spans [][2]int
			if i < len(altSpans) {
				spans = altSpans[i]
			}
			// 区间位于函数体/控制流块内时，块编号依赖整棵补充树的遍历顺序，
			// 剪枝会导致 block$N 错位；此时退回整树遍历以保证 QN 一致。
			if len(spans) == 0 || scopeIdx == nil || altSpansUnsafe(altRoot, spans) {
				c.collectBasicDefinitions(altRoot, fCtx, "", "", nil, make(map[string]int), 0)
				continue
			}
			c.collectSpanned(altRoot, spans, fCtx, scopeIdx, seenAlt, 0)
		}
	}
	end()

	// Step 3: 元数据增强
	end = tr.Sub("collect.enrich")
	c.enrichMetadata(fCtx)
	end()

	// Step 4: 汇总命名空间列表（C++ 多 namespace）
	// Step 5: 展示层字段（NamespaceQN / EnclosingQN / TypeQN）
	end = tr.Sub("collect.summary")
	c.collectNamespaces(fCtx)
	c.fillDisplayFields(fCtx)

	// Step 6: 暴露动作提取需要的全部语法树根节点。
	// Extractor 阶段拿不到 SourceFile，只能经由 FileContext 取树。
	roots := cppctx.ActionRoots{Primary: fCtx.Root(), Raw: rawRoot}
	if ap, ok := src.(interface{ AltRoots() []coreast.Node }); ok {
		roots.Alts = ap.AltRoots()
	}
	if ap, ok := src.(interface{ AltRootSpans() [][][2]int }); ok {
		roots.AltSpans = ap.AltRootSpans()
	}
	if ps, ok := src.(interface{ Preproc() *preproc.Result }); ok {
		if proj := ps.Preproc(); proj != nil {
			roots.Dead = proj.Dead
		}
	}
	fCtx.SetActionRoots(roots)
	end()

	c.releaseCondStack(fCtx.FilePath())
	return fCtx, nil
}

// fillDisplayFields 填充展示层三字段：
//   - NamespaceQN：元素所属最近外层 namespace 全 QN（无则空）
//   - EnclosingQN：元素直接词法外层（即 ParentQN）
//   - TypeQN：元素所属最外层具名类型（类型元素取自身所在的最外层类型）
//
// 必须在全部定义注册、ParentQN 最终确定、namespace 列表汇总后执行。
func (c *Collector) fillDisplayFields(fCtx core.FileContext) {
	nsSet := make(map[string]bool)
	if nfc, ok := fCtx.(cppctx.NamespaceAware); ok {
		for _, ns := range nfc.Namespaces() {
			nsSet[ns] = true
		}
	}
	for _, entry := range fCtx.Definitions() {
		elem := entry.Element
		if elem.Kind == model.File {
			continue
		}
		displayQN := normalizeDisplayQN(fCtx, elem.QualifiedName, nsSet)
		elem.EnclosingQN = displayEnclosingQN(fCtx, entry)
		elem.NamespaceQN = nearestNamespace(fCtx, entry, nsSet, displayQN)
		elem.TypeQN = outermostType(fCtx, entry, nsSet, elem.NamespaceQN, displayQN)
		// cpp.namespace 与展示层 NamespaceQN 同源：最近外层 namespace 全 QN（无则空），
		// 不是直接父容器（类/函数内的成员其 namespace 仍为空或外层 namespace）。
		elem.GetMores()[constants.NamespaceName] = elem.NamespaceQN
	}
}

// displayEnclosingQN 返回元素的直接词法外层 QN。
// 外层是 namespace 时剥离重开消歧后缀（ns$2 -> ns）；外层是类型时保留原始 QN。
func displayEnclosingQN(fCtx core.FileContext, entry *core.DefinitionEntry) string {
	if entry.ParentQN == "" {
		return ""
	}
	if parent, ok := fCtx.FindByQualifiedName(entry.ParentQN); ok && parent.Element.Kind == model.Namespace {
		return stripNamespaceDisambig(entry.ParentQN)
	}
	return entry.ParentQN
}

// nearestNamespace 返回元素所属最近外层 namespace 全 QN。
// namespace 元素自身取其父 namespace；其余元素取 QN 的最长 namespace 前缀。
func nearestNamespace(fCtx core.FileContext, entry *core.DefinitionEntry, nsSet map[string]bool, displayQN string) string {
	elem := entry.Element
	if elem.Kind == model.Namespace {
		return helper.PkgOf(displayQN)
	}
	parts := helper.SplitQN(displayQN)
	for i := len(parts) - 1; i > 0; i-- {
		cand := strings.Join(parts[:i], helper.QNSep)
		if isNamespaceQN(fCtx, cand, nsSet) {
			return cand
		}
	}
	// 跨文件类外定义（源文件不写 namespace 块，仅限定定义）：本文件查不到
	// namespace 定义，沿父链回退推导。
	if p := entry.ParentQN; p != "" {
		if parent, ok := fCtx.FindByQualifiedName(p); ok {
			// 父级在本文件可见：递归取其 namespace（父级可能是函数/块/类型）。
			return nearestNamespace(fCtx, parent, nsSet,
				normalizeDisplayQN(fCtx, parent.Element.QualifiedName, nsSet))
		}
		return namespaceFromQNStruct(p)
	}
	return ""
}

// namespaceFromQNStruct 在父级定义不可见时按 QN 结构推导 namespace：
// 函数签名段（含括号）上溯到其宿主，多段 QN 视为「namespace::类型」取前缀；
// 单段无法区分全局类型与 namespace，按类型处理返回空。
// 例：ool_no_block::Remote::method(int) -> ool_no_block；GlobalCls -> ""。
func namespaceFromQNStruct(qn string) string {
	if qn == "" {
		return ""
	}
	if strings.Contains(qn, "(") {
		return namespaceFromQNStruct(helper.PkgOf(qn))
	}
	if strings.Contains(qn, helper.QNSep) {
		return helper.PkgOf(qn)
	}
	return ""
}

// outermostType 返回元素所属最外层具名类型 QN（展示层 L2 宿主）。
// 类型元素（Class/Struct/Enum）取自身命名空间前缀之后的第一段；
// 成员/方法/局部元素沿父链上溯到类型，再取该类型所在的最外层类型。
func outermostType(fCtx core.FileContext, entry *core.DefinitionEntry, nsSet map[string]bool, nsQN, displayQN string) string {
	if isCppTypeKind(entry.Element.Kind) {
		return topTypeSegment(displayQN, nsQN)
	}
	parentQN := entry.ParentQN
	for parentQN != "" {
		parent, ok := fCtx.FindByQualifiedName(parentQN)
		if !ok {
			// 跨文件类外定义（impl_a.cpp 的 impl::Service::member）：父级类型定义
			// 在头文件，本文件上下文查不到，按 QN 结构回退推导。
			return typeFromQN(displayQN, nsQN)
		}
		if isCppTypeKind(parent.Element.Kind) {
			parentDisplayQN := normalizeDisplayQN(fCtx, parent.Element.QualifiedName, nsSet)
			return topTypeSegment(parentDisplayQN, nsQN)
		}
		parentQN = parent.ParentQN
	}
	return ""
}

// normalizeDisplayQN 将 QN 中 namespace 段的重开消歧后缀（$N）剥离，
// 仅用于展示层字段；元素自身的 QualifiedName 保持原样。
func normalizeDisplayQN(fCtx core.FileContext, qn string, nsSet map[string]bool) string {
	parts := helper.SplitQN(qn)
	raw := make([]string, 0, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		raw = append(raw, p)
		seg := p
		if isNamespaceQN(fCtx, strings.Join(raw, helper.QNSep), nsSet) {
			seg = stripNamespaceDisambig(p)
		}
		out = append(out, seg)
	}
	return strings.Join(out, helper.QNSep)
}

// isNamespaceQN 判定 QN 是否指向 namespace 元素。
func isNamespaceQN(fCtx core.FileContext, qn string, nsSet map[string]bool) bool {
	if nsSet[qn] {
		return true
	}
	if e, ok := fCtx.FindByQualifiedName(qn); ok && e.Element.Kind == model.Namespace {
		return true
	}
	return false
}

// stripNamespaceDisambig 剥离 QN 末段的数字消歧后缀：ns$2 -> ns。
// 匿名 namespace（$anon）与 lambda/block（$1 但非 namespace）不受影响。
func stripNamespaceDisambig(seg string) string {
	i := strings.LastIndex(seg, "$")
	if i <= 0 || i == len(seg)-1 {
		return seg
	}
	for _, c := range seg[i+1:] {
		if c < '0' || c > '9' {
			return seg
		}
	}
	return seg[:i]
}

// typeFromQN 在父级定义不可见时，按 QN 结构推导最外层类型：
// 去掉 namespace 前缀后，若首段是类型名（非函数签名）且后续还有段，则首段即宿主类型。
// 例：ns=impl, qn=impl::Service::member(int) -> impl::Service；
//
//	ns=impl, qn=impl::split_a(int)::x -> ""（首段是函数，不是类型）。
func typeFromQN(qn, nsQN string) string {
	rest := qn
	if nsQN != "" {
		prefix := nsQN + helper.QNSep
		if strings.HasPrefix(qn, prefix) {
			rest = qn[len(prefix):]
		}
	}
	parts := helper.SplitQN(rest)
	if len(parts) < 2 || strings.Contains(parts[0], "(") {
		return ""
	}
	if nsQN != "" {
		return nsQN + helper.QNSep + parts[0]
	}
	return parts[0]
}

// topTypeSegment 去掉 namespace 前缀后取第一段类型 QN。
// 例：ns=a, qn=a::Outer::Inner -> a::Outer；qn=a::Outer -> a::Outer。
func topTypeSegment(qn, nsQN string) string {
	rest := qn
	if nsQN != "" {
		prefix := nsQN + helper.QNSep
		if strings.HasPrefix(qn, prefix) {
			rest = qn[len(prefix):]
		}
	}
	parts := helper.SplitQN(rest)
	if len(parts) == 0 {
		return ""
	}
	first := parts[0]
	// 首段是函数签名（含括号）说明宿主是函数/局部作用域，无具名宿主类型。
	// 例：freeFnWithLocal()::LocalInFree -> ""。
	if strings.Contains(first, "(") {
		return ""
	}
	if nsQN != "" {
		return nsQN + helper.QNSep + first
	}
	return first
}

// isCppTypeKind 判定是否为具名类型（可作展示层 L2 宿主）。
func isCppTypeKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Struct, model.Enum:
		return true
	}
	return false
}

// =============================================================================
// 核心生命周期
// =============================================================================

func (c *Collector) initFileElem(fCtx core.FileContext) {
	filePath := fCtx.FilePath()
	fileElem := &model.CodeElement{
		Kind:          model.File,
		Name:          filepath.Base(filePath),
		QualifiedName: filePath,
		Path:          filePath,
		IsFormSource:  true,
	}
	fCtx.AddDefinition(&core.DefinitionEntry{Element: fileElem, ParentQN: "", Node: fCtx.Root()})
}

// processTopLevelDeclarations 收集 #include 声明（可出现在条件编译分支内）。
func (c *Collector) processTopLevelDeclarations(fCtx core.FileContext) {
	c.walkIncludes(fCtx.Root(), fCtx)
}

func (c *Collector) walkIncludes(node coreast.Node, fCtx core.FileContext) {
	if node == nil {
		return
	}
	if node.Kind() == "preproc_include" {
		if !c.inDeadZone(fCtx.FilePath(), node) {
			c.handleInclude(node, fCtx)
		}
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		c.walkIncludes(node.Child(i), fCtx)
	}
}

// handleInclude 将 #include 登记为文件级导入。
// 项目内 "foo.h" → File 元素；系统 <stdio.h> → 外部符号（cpp.include.is_system=true）。
func (c *Collector) handleInclude(node coreast.Node, fCtx core.FileContext) {
	pathNode := node.ChildByFieldName("path")
	if pathNode == nil {
		return
	}
	raw := helper.GetNodeContent(pathNode, *fCtx.SourceBytes())
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "<")
	raw = strings.TrimSuffix(raw, ">")
	raw = strings.TrimPrefix(raw, "\"")
	raw = strings.TrimSuffix(raw, "\"")
	if raw == "" {
		return
	}
	isSystem := pathNode.Kind() == "system_lib_string"
	alias := raw
	if i := strings.LastIndexAny(raw, "/\\"); i >= 0 {
		alias = raw[i+1:]
	}
	info := &core.ImportInfo{
		Kind:          model.File,
		Alias:         alias,
		RawImportPath: raw,
		Location:      helper.ExtractLocation(node, fCtx.FilePath()),
	}
	info.SetAttr(constants.ImportAttrIsSystem, isSystem)
	fCtx.AddImport(alias, info)
}

// moduleDirectiveRe 匹配 C++20 模块声明/导入（tree-sitter 不识别，按源码文本判定）。
var moduleDirectiveRe = regexp.MustCompile(`^(?:export[ \t]+)?(import|module)\b[ \t]*(.*)$`)

// moduleNameRe 校验具名模块名（a.b.c / a:b），避免把 `module = 1;` 这类同名变量误判。
var moduleNameRe = regexp.MustCompile(`^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*(?::[A-Za-z_]\w*)?$`)

// elaboratedTypeRe 匹配参数签名中的 elaborated-type 关键字前缀（struct/enum/union/class）。
var elaboratedTypeRe = regexp.MustCompile(`\b(?:struct|class|enum|union)[ \t]+`)

// friendClassDeclRe 从被降级解析为 declaration 的友元类声明文本中提取目标类型
// （`friend class a::b::C;` → `a::b::C`）。语法错误/宏污染下 tree-sitter 会把它
// 解析成普通 declaration，需按文本兜底识别，避免产出幻影 VARIABLE。
var friendClassDeclRe = regexp.MustCompile(`^friend\s*(?:class|struct)\s+([A-Za-z_]\w*(?:::[A-Za-z_]\w*)*)`)

// friendClassTypeFromText 从友元类声明文本中提取目标类型；非 `friend class/struct X`
// 形态（如友元函数）返回空串。
func friendClassTypeFromText(text string) string {
	if m := friendClassDeclRe.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
		return m[1]
	}
	return ""
}

// macroStatementDeclRe 匹配「宏语句 + 宏调用」被 tree-sitter 误解析为声明的文本形态：
// 全大写宏名后紧跟另一个全大写宏调用 `MACRO_A MACRO_B(...)`。两行之间可能夹着
// 行尾续行符 `\`（宏定义体内）。
var macroStatementDeclRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*\s*\\?\s*[A-Z][A-Z0-9_]*\s*\(`)

// isMacroStatementDeclaration 判断 declaration 是否实为两条宏语句（无类型/声明符语义）。
// 典型：`CGRAPH_FUNCTION_BEGIN` 换行后 `CGRAPH_ASSERT_NOT_NULL(x)`，tree-sitter 会把
// 前者当类型、后者当声明符，产出幻影 VARIABLE 并派生错误的 TYPE_ARG。
func isMacroStatementDeclaration(node coreast.Node, src []byte) bool {
	if node.Kind() != "declaration" {
		return false
	}
	return macroStatementDeclRe.MatchString(strings.TrimSpace(helper.GetNodeContent(node, src)))
}

// handleModuleDirective 拦截顶层 C++20 module/import 指令：
//   - `export module foo;` / `module foo;`：不产元素，模块名记到 File 的 Mores；
//   - `module;` / `module :private;`：全局/私有模块片段，无名称，直接忽略；
//   - `import foo;` / `import <vector>;` / `import "foo.h";` / `export import foo;`：
//     不产伪 VARIABLE，合成文件级 Import（cpp.import.is_module=true）。
//
// 返回 true 表示节点已被消费，调用方不再下钻。
func (c *Collector) handleModuleDirective(node coreast.Node, fCtx core.FileContext) bool {
	if node == nil || node.Parent() == nil || node.Parent().Kind() != "translation_unit" {
		return false
	}
	switch node.Kind() {
	case "declaration", "expression_statement", "labeled_statement":
	default:
		return false
	}
	src := *fCtx.SourceBytes()
	text := strings.TrimSpace(helper.GetNodeContent(node, src))
	m := moduleDirectiveRe.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	kw := m[1]
	rest := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[2]), ";"))
	isExport := strings.HasPrefix(text, "export")

	if kw == "module" {
		// 全局模块片段（module;）与私有模块片段（module :private;）无模块名。
		if rest == "" || strings.HasPrefix(rest, ":") {
			if entry, ok := fCtx.FindByQualifiedName(fCtx.FilePath()); ok {
				mores := entry.Element.GetMores()
				if rest == "" {
					mores[constants.ModuleHasGlobalFragment] = true
				} else {
					mores[constants.ModuleHasPrivateFragment] = true
				}
			}
			return true
		}
		// 非模块名形态（如 `module = 1;` 的同名变量）不当作模块声明。
		if !moduleNameRe.MatchString(rest) {
			return false
		}
		if entry, ok := fCtx.FindByQualifiedName(fCtx.FilePath()); ok {
			mores := entry.Element.GetMores()
			mores[constants.ModuleName] = rest
			if isExport {
				mores[constants.ModuleIsExport] = true
			}
		}
		return true
	}

	// import：区分头文件单元（<...> / "..."）与具名模块。
	name, isSystem := "", false
	switch {
	case strings.HasPrefix(rest, "<") && strings.HasSuffix(rest, ">"):
		name, isSystem = strings.TrimSpace(rest[1:len(rest)-1]), true
	case strings.HasPrefix(rest, `"`) && strings.HasSuffix(rest, `"`):
		name = strings.TrimSpace(rest[1 : len(rest)-1])
	case strings.HasPrefix(rest, ":") && moduleNameRe.MatchString("m"+rest):
		// 模块分区导入（import :part;）。
		name = rest
	case moduleNameRe.MatchString(rest):
		name = rest
	default:
		// 非模块导入形态（如 `import(x);` 的同名函数调用），按普通语句处理。
		return false
	}
	if name == "" {
		return true
	}
	alias := name
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		alias = name[i+1:]
	}
	info := &core.ImportInfo{
		Kind:          model.File,
		Alias:         alias,
		RawImportPath: name,
		Location:      helper.ExtractLocation(node, fCtx.FilePath()),
	}
	info.SetAttr(constants.ImportAttrIsModule, true)
	info.SetAttr(constants.ImportAttrIsSystem, isSystem)
	if isExport {
		info.SetAttr(constants.ImportAttrIsExport, true)
	}
	fCtx.AddImport(alias, info)
	return true
}

// collectBasicDefinitions 递归收集定义。
// currentQN 为当前作用域 QN；tmplParams 为模板参数原文。
func (c *Collector) collectBasicDefinitions(node coreast.Node, fCtx core.FileContext, currentQN, tmplParams string, specArgs []string, occurrences map[string]int, depth int) {
	if node == nil || depth > maxASTDepth {
		return
	}
	src := *fCtx.SourceBytes()

	// friend 声明（friend void f(); / friend class X;）不是成员定义/声明，
	// 不产类成员元素；但需记录友元目标（供 FRIEND 关系），并把友元函数声明
	// 注册为命名空间级 FunctionDecl（它不是类成员）。
	if node.Kind() == "friend_declaration" {
		c.collectFriendDeclaration(node, fCtx, currentQN, tmplParams, specArgs, depth)
		return
	}

	// 解析降级：语法错误/宏污染下 `friend class X;` 可能被解析为普通 declaration
	// （首 token 为 friend）。按文本提取友元类型并跳过，避免产出幻影 VARIABLE。
	if node.Kind() == "declaration" {
		if ft := friendClassTypeFromText(helper.GetNodeContent(node, src)); ft != "" {
			if entry, ok := fCtx.FindByQualifiedName(currentQN); ok {
				mores := entry.Element.GetMores()
				mores[constants.ClassFriendTypes] = appendMoresString(mores[constants.ClassFriendTypes], ft)
			}
			return
		}
	}

	// #if 0 死区：原始树会保留死区代码，跳过其元素。
	if node.IsNamed() && c.inDeadZone(fCtx.FilePath(), node) {
		return
	}

	// C++20 module / import：tree-sitter 无对应语法，会退化为普通 declaration /
	// expression_statement（产出伪 VARIABLE）。此处拦截并合成 IMPORT。
	if c.handleModuleDirective(node, fCtx) {
		return
	}

	// 控制流语句的声明作用域：catch 参数、if/while/switch 条件声明、
	// for 初始化声明、range-for 循环变量都只在该语句内可见，必须挂到
	// 语句主执行体的 ScopeBlock 下，否则会泄漏到外层函数并导致 USE 误绑定。
	if isControlFlowScope(node.Kind()) {
		if c.collectControlFlowScope(node, fCtx, currentQN, tmplParams, specArgs, occurrences, depth) {
			return
		}
	}

	// 模板声明：记录参数文本，传递给内部类型/函数。
	// 模板参数列表只作为文本记录，其内部 parameter_declaration（如 `Small T`）
	// 不是变量元素，不能下钻收集。
	if node.Kind() == "template_declaration" {
		params := ""
		if p := node.ChildByFieldName("parameters"); p != nil {
			params = helper.GetNodeContent(p, src)
		}
		childOcc := make(map[string]int)
		for i := 0; i < node.ChildCount(); i++ {
			ch := node.Child(i)
			if ch.Kind() == "template_parameter_list" {
				continue
			}
			// 特化：声明名含模板实参（Box<int> / Box<T*>）即为显式或偏特化，
			// 其实参向下传递给成员，使成员可区分所属特化。
			childSpec := specializationArgsOf(ch, src)
			if childSpec == nil && params == "<>" {
				childSpec = []string{}
			}
			c.collectBasicDefinitions(ch, fCtx, currentQN, params, childSpec, childOcc, depth+1)
		}
		return
	}

	// 显式实例化（template void f<int>(...); / template class Foo<int>;）不是新定义，
	// 其形参列表中的 parameter_declaration 也不是变量。若继续下钻，会把形参注册成
	// 命名空间级幽灵 Variable（如 `ns::in` / `ns::weights`）。整节点消费，不再下钻。
	if node.Kind() == "template_instantiation" {
		return
	}

	// using 声明 / 命名空间别名：记录到文件上下文，供 Resolver 解析非限定名。
	if node.Kind() == "using_declaration" {
		c.collectUsingDeclaration(node, fCtx, currentQN)
		return
	}
	if node.Kind() == "namespace_alias_definition" {
		c.collectNamespaceAlias(node, fCtx)
		return
	}

	// C++17 嵌套 namespace（namespace a::b::c）：为每个前缀创建真实 namespace 元素，
	// 否则只产最内层元素，层级边缺失且 Namespace→File 指向不存在的中间层。
	if node.Kind() == "namespace_definition" && c.collectNestedNamespace(node, fCtx, currentQN, tmplParams, specArgs, depth) {
		return
	}

	if node.IsNamed() {
		items, kind := c.identifyElements(node, fCtx, tmplParams)
		if len(items) > 0 {
			// 类型参数化测试宏（TYPED_TEST/TYPED_TEST_P）合成函数：测试体中的
			// `TypeParam` 是 fixture 的类型参数。记录到函数及其局部变量，避免
			// 把 TypeParam 当作外部类型（TYPE_ARG）或外部函数（CALL）。
			if kind == model.Function && typedTestMacroOf(node, src) {
				tmplParams = "<typename TypeParam>"
				for i := range items {
					items[i].elem.GetMores()[constants.TemplateParams] = tmplParams
				}
			}
			cond := c.activeCondition(fCtx.FilePath(), node)
			for i := range items {
				it := &items[i]
				c.assignQN(it, currentQN, occurrences, src)
				markTemplateMeta(it.elem, node, src, tmplParams, specArgs, fCtx)
				it.elem.Path = fCtx.FilePath()
				it.elem.Location = helper.ExtractLocation(node, fCtx.FilePath())
				if cond != "" {
					it.elem.GetMores()[constants.Condition] = cond
				}
				// 声明/定义是 C/C++ 语义，标记写入元素元数据（core 不含该字段）。
				if it.isDecl {
					it.elem.GetMores()[constants.IsDeclaration] = true
				}
				fCtx.AddDefinition(&core.DefinitionEntry{
					Element:  it.elem,
					ParentQN: it.parentQN,
					Node:     node,
				})
			}

			if helper.IsScopeContainer(kind) {
				// 纯声明（函数/方法原型）没有函数体，其参数不是变量：
				// 不下钻参数列表，避免为原型产出 `f(int)::param` 这类幽灵 Variable。
				// 定义（Function/Method）的形参仍在作用域内，照常收集。
				if kind == model.FunctionDecl || kind == model.MethodDecl {
					return
				}
				scopeQN := items[0].elem.QualifiedName
				childOcc := make(map[string]int)
				for i := 0; i < node.ChildCount(); i++ {
					c.collectBasicDefinitions(node.Child(i), fCtx, scopeQN, tmplParams, specArgs, childOcc, depth+1)
				}
				return
			}

			// 匿名 struct/union 承载实体（决策 #2）：字段挂 typedef 名 / 变量名。
			// 多声明器（typedef struct {...} A, *B; / struct {...} s1, s2;）时每个承载实体各挂一份。
			if carriers := anonymousStructCarriers(node, items, src); len(carriers) > 0 {
				for _, carrier := range carriers {
					childOcc := make(map[string]int)
					for i := 0; i < node.ChildCount(); i++ {
						c.collectBasicDefinitions(node.Child(i), fCtx, carrier, tmplParams, specArgs, childOcc, depth+1)
					}
				}
				return
			}
		}
	}

	for i := 0; i < node.ChildCount(); i++ {
		c.collectBasicDefinitions(node.Child(i), fCtx, currentQN, tmplParams, specArgs, occurrences, depth+1)
	}
}

// collectUsingDeclaration 记录 `using ns::name;` 引入的短名与目标限定名。
func (c *Collector) collectUsingDeclaration(node coreast.Node, fCtx core.FileContext, namespaceQN string) {
	ua, ok := fCtx.(cppctx.UsingAware)
	if !ok {
		return
	}
	// `using namespace ns;` 引入整个命名空间，记录供 Resolver 做限定名/非限定名查找。
	for i := 0; i < node.ChildCount(); i++ {
		if ch := node.Child(i); ch != nil && ch.Kind() == "namespace" {
			c.collectUsingNamespace(node, ua)
			return
		}
	}
	src := *fCtx.SourceBytes()
	var qual coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		if ch := node.NamedChild(i); ch != nil && ch.Kind() == "qualified_identifier" {
			qual = ch
			break
		}
	}
	if qual == nil {
		return
	}
	nameNode := qual.ChildByFieldName("name")
	if nameNode == nil {
		return
	}
	name := strings.TrimSpace(nameNode.Utf8Text(src))
	target := strings.TrimSpace(qual.Utf8Text(src))
	// 前导 `::` 全局限定（`using ::ns::T;`）：tree-sitter 把外层
	// qualified_identifier 的 name 字段解析为内层限定名（`ns::T`），
	// 需取最后一段作为短名；目标 QN 去掉前导 `::`，与源码内 QN 形式一致。
	target = strings.TrimPrefix(target, "::")
	if i := strings.LastIndex(name, helper.QNSep); i >= 0 {
		name = name[i+len(helper.QNSep):]
	}
	if name == "" || target == "" {
		return
	}
	ua.AddUsingAliasNS(name, target, namespaceQN)
}

// collectUsingNamespace 记录 `using namespace ns;` 引入的命名空间。
func (c *Collector) collectUsingNamespace(node coreast.Node, ua cppctx.UsingAware) {
	src := *ua.SourceBytes()
	var target coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "namespace_identifier", "nested_namespace_specifier", "qualified_identifier", "identifier":
			// qualified_identifier 覆盖 `using namespace boost::property_tree;`：
			// 该形态此前未被记录，导致 Resolver 无法借助 using-directive 解析
			// `json_parser::detail::X` 这类相对限定类型名。
			target = ch
		}
	}
	if target == nil {
		return
	}
	var segs []string
	collectNamespaceSegments(target, src, &segs)
	if len(segs) == 0 {
		return
	}
	ua.AddUsingNamespace(strings.Join(segs, helper.QNSep))
}

// collectNamespaceAlias 记录 `namespace alias = target;` 的命名空间别名。
func (c *Collector) collectNamespaceAlias(node coreast.Node, fCtx core.FileContext) {
	ua, ok := fCtx.(cppctx.UsingAware)
	if !ok {
		return
	}
	src := *fCtx.SourceBytes()
	nameNode := node.ChildByFieldName("name")
	if nameNode == nil {
		return
	}
	alias := strings.TrimSpace(nameNode.Utf8Text(src))
	if alias == "" {
		return
	}
	// 目标可能是单个 namespace_identifier，也可能是 nested_namespace_specifier
	// （namespace na = outer::middle;），递归收集各段并以 :: 拼接。
	var target coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch == nil || ch.Equal(nameNode) {
			continue
		}
		switch ch.Kind() {
		case "namespace_identifier", "nested_namespace_specifier":
			target = ch
		}
	}
	if target == nil {
		return
	}
	var segs []string
	collectNamespaceSegments(target, src, &segs)
	if len(segs) == 0 {
		return
	}
	ua.AddNamespaceAlias(alias, strings.Join(segs, helper.QNSep))
}

// collectNamespaceSegments 递归收集 namespace_identifier 文本（支持嵌套限定名）。
func collectNamespaceSegments(node coreast.Node, src []byte, out *[]string) {
	if node == nil {
		return
	}
	if node.Kind() == "namespace_identifier" || node.Kind() == "identifier" {
		if s := strings.TrimSpace(node.Utf8Text(src)); s != "" {
			*out = append(*out, s)
		}
		return
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		collectNamespaceSegments(node.NamedChild(i), src, out)
	}
}

// anonymousStructCarriers 判定节点是否为「匿名 struct/union 的承载声明」，
// 若是则返回全部承载实体的 QN（typedef 名 / 变量名 / 字段名），供其成员字段挂载。
// 覆盖形态：typedef struct {...} Point; / struct {...} obj; / struct {...} inner;
// 多声明器形态（typedef struct {...} A, *B;）返回全部承载实体，字段各挂一份（允许冗余）。
func anonymousStructCarriers(node coreast.Node, items []identified, src []byte) []string {
	if len(items) == 0 {
		return nil
	}
	switch node.Kind() {
	case "type_definition", "declaration", "field_declaration":
	default:
		return nil
	}
	t := node.ChildByFieldName("type")
	if t == nil {
		return nil
	}
	if t.Kind() != "struct_specifier" && t.Kind() != "union_specifier" {
		return nil
	}
	if t.ChildByFieldName("name") != nil {
		return nil
	}
	// 只取承载实体（变量/字段/类型别名），函数声明器不是匿名类型的承载者。
	out := make([]string, 0, len(items))
	for _, it := range items {
		switch it.elem.Kind {
		case model.Variable, model.Field, model.Type:
			if it.elem.QualifiedName != "" {
				out = append(out, it.elem.QualifiedName)
			}
		}
	}
	return out
}

// resolveRelativeQN 将类外定义的相对限定名按当前命名空间补全前缀。
// 例：namespace app 内的 core::Base::helper -> app::core::Base::helper；
// 已含当前前缀（app::core::Base::helper）时不重复补全。
func resolveRelativeQN(full, currentQN string) string {
	if currentQN == "" {
		return full
	}
	if strings.HasPrefix(full, currentQN+helper.QNSep) {
		return full
	}
	return helper.BuildQN(currentQN, full)
}

// =============================================================================
// 条件编译栈
// =============================================================================

func (c *Collector) setCondRegions(path string, regions []preproc.Region) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.condRegions[path] = regions
}

func (c *Collector) setDeadRegions(path string, regions []preproc.Region) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadRegions[path] = regions
}

func (c *Collector) releaseCondStack(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.condRegions, path)
	delete(c.deadRegions, path)
}

// inDeadZone 判断节点是否**完全**落在 #if 0 死区内。
//
// 必须要求完全包含：tree-sitter 的错误恢复会在死区边界产出跨区 ERROR 节点
// （起点在死区内、终点在区外，可跨数百行），只看起点会把整段正常代码误判为死区。
func (c *Collector) inDeadZone(path string, node coreast.Node) bool {
	c.mu.Lock()
	regions := c.deadRegions[path]
	c.mu.Unlock()
	if len(regions) == 0 {
		return false
	}
	start, end := node.StartByte(), node.EndByte()
	for _, r := range regions {
		if start < r.Start {
			break
		}
		if start >= r.Start && end <= r.End {
			return true
		}
	}
	return false
}

// activeCondition 返回节点所在的最内层条件编译分支标签。
//
// 投影后 AST 中不再有 preproc_ifdef 节点，条件标签来自 Parser 记录的
// 「被选中分支区间」：取覆盖该节点起始字节、Depth 最大的区间。
func (c *Collector) activeCondition(path string, node coreast.Node) string {
	c.mu.Lock()
	regions := c.condRegions[path]
	c.mu.Unlock()
	if len(regions) == 0 {
		return ""
	}
	pos := node.StartByte()
	best := ""
	bestDepth := -1
	for _, r := range regions {
		if r.Start <= pos && pos < r.End && r.Depth > bestDepth {
			best, bestDepth = r.Label, r.Depth
		}
	}
	return best
}

// =============================================================================
// 元素识别
// =============================================================================

func (c *Collector) identifyElements(node coreast.Node, fCtx core.FileContext, tmplParams string) ([]identified, model.ElementKind) {
	src := *fCtx.SourceBytes()
	switch node.Kind() {
	case "function_definition":
		// `obj.method() = 0;` / `mutable_size() = 0;` 位于函数体内时，tree-sitter
		// 会把「调用 + 赋 0」误解析成无体、无返回类型的 function_definition +
		// pure_virtual_clause（与纯虚声明同形）。真实纯虚声明是类体内的
		// field_declaration，不会走到这里；整节点跳过，避免产出
		// `outer()::method()` 这类伪函数元素。
		if node.ChildByFieldName("body") == nil && node.ChildByFieldName("type") == nil && hasChildKind(node, "pure_virtual_clause") {
			return nil, ""
		}
		decl := node.ChildByFieldName("declarator")
		name, _ := declaratorFullName(decl, src)
		kind := model.Function
		if isMethodContext(node, decl, src) {
			kind = model.Method
		}
		elem := newElem(kind, name, tmplParams)
		// `= default` / `= delete`：无函数体，但仍是类内定义（编译器生成/删除），
		// 记 is_declaration 便于区分，kind 保持定义语义。
		if node.ChildByFieldName("body") == nil {
			elem.GetMores()[constants.IsDeclaration] = true
		}
		return []identified{{elem: elem, declNode: decl, sig: paramSignature(decl, src)}}, kind

	case "declaration":
		return c.identifyDeclaration(node, fCtx, tmplParams)

	case "field_declaration":
		decl := node.ChildByFieldName("declarator")
		if isFunc, _ := classifyDeclarator(decl, src); isFunc {
			name, _ := declaratorFullName(decl, src)
			elem := newElem(model.MethodDecl, name, tmplParams)
			elem.GetMores()[constants.FunctionIsDeclaration] = true
			return []identified{{elem: elem, declNode: decl, sig: paramSignature(decl, src), isDecl: true}}, model.MethodDecl
		}
		var out []identified
		for _, d := range collectDeclarators(node) {
			name, _ := declaratorFullName(d, src)
			if name == "" {
				continue
			}
			out = append(out, identified{elem: newElem(model.Field, name, tmplParams), declNode: d})
			// 函数指针字段（void (*fn)(int)）同时建模为可调用方法槽：
			// 字段保留数据成员语义（赋值/使用），方法槽供 `obj->fn(...)` 的 CALL 目标，
			// 避免 CALL 指向 FIELD（展示层不接受）。
			dt := declTypeText(node, name, src)
			if helper.IsFunctionPointerDeclType(dt) {
				slot := newElem(model.Method, name, tmplParams)
				slotMores := slot.GetMores()
				slotMores[constants.MethodIsFunctionPointerSlot] = true
				slotMores[constants.FieldDeclType] = dt
				if sig := helper.FunctionPointerSignature(dt); sig != "" {
					slotMores[constants.FieldSignature] = sig
				}
				out = append(out, identified{
					elem:     slot,
					declNode: d,
					sig:      helper.FunctionPointerParamSig(dt),
				})
			}
		}
		if len(out) == 0 {
			return nil, ""
		}
		return out, model.Field

	case "struct_specifier", "union_specifier":
		if node.ChildByFieldName("name") == nil {
			// 匿名 struct：不产独立元素，字段挂承载实体（决策 #2）。
			return nil, ""
		}
		if isTypeReference(node) {
			// 局部/字段声明中的类型引用（struct Node n;）不是定义。
			return nil, ""
		}
		name := normalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
		return []identified{newTypeIdentified(model.Struct, name, tmplParams,
			node.ChildByFieldName("body") == nil)}, model.Struct

	case "class_specifier":
		if node.ChildByFieldName("name") == nil {
			return nil, ""
		}
		if isTypeReference(node) {
			return nil, ""
		}
		name := normalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
		return []identified{newTypeIdentified(model.Class, name, tmplParams,
			node.ChildByFieldName("body") == nil)}, model.Class

	case "enum_specifier":
		if node.ChildByFieldName("name") == nil {
			return nil, ""
		}
		if isTypeReference(node) {
			return nil, ""
		}
		// `enum : T { ... }`（匿名枚举 + typedef 作底层类型）：tree-sitter 不支持
		// 非内置类型作底层类型，会把 `:` 解析成 ERROR，并把底层类型 T 填进 name
		// 字段。若 enum 关键字与 name 之间存在 `:`，说明该 name 是底层类型而非
		// 枚举名，按匿名枚举处理，枚举常量挂当前容器。
		if enumNameIsUnderlyingType(node, node.ChildByFieldName("name"), src) {
			return nil, ""
		}
		name := normalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
		// 匿名 enum（`enum : int { A, B };`）：tree-sitter-cpp 会给出一个文本为空的
		// type_identifier（非 nil），归一化后为空串。空名不能作为 QN 段，否则产出
		// `ns::` 与 `ns::::A`。按匿名处理：不产 Enum 元素，枚举常量挂当前容器。
		if name == "" {
			return nil, ""
		}
		return []identified{newTypeIdentified(model.Enum, name, tmplParams,
			node.ChildByFieldName("body") == nil)}, model.Enum

	case "enumerator":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return nil, ""
		}
		name := helper.GetNodeContent(nameNode, src)
		return []identified{{elem: newElem(model.EnumConstant, name, tmplParams)}}, model.EnumConstant

	case "type_definition":
		// typedef 可含多个声明器：typedef int TI1, TI2; / typedef struct {...} A, *B;
		var out []identified
		for _, d := range collectDeclarators(node) {
			name, _ := declaratorFullName(d, src)
			if name == "" {
				continue
			}
			out = append(out, identified{elem: newElem(model.Type, name, tmplParams), declNode: d})
		}
		if len(out) == 0 {
			return nil, ""
		}
		return out, model.Type

	case "alias_declaration":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return nil, ""
		}
		name := helper.GetNodeContent(nameNode, src)
		return []identified{{elem: newElem(model.Type, name, tmplParams)}}, model.Type

	case "concept_definition":
		// C++20 concept 是一种具名类型约束，归 TYPE；约束表达式记 underlying。
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			for i := 0; i < node.NamedChildCount(); i++ {
				if ch := node.NamedChild(i); ch != nil && ch.Kind() == "identifier" {
					nameNode = ch
					break
				}
			}
		}
		if nameNode == nil {
			return nil, ""
		}
		name := helper.GetNodeContent(nameNode, src)
		elem := newElem(model.Type, name, tmplParams)
		elem.GetMores()[constants.IsDeclaration] = false
		elem.GetMores()[constants.TypeIsConcept] = true
		return []identified{{elem: elem}}, model.Type

	case "namespace_definition":
		nameNode := node.ChildByFieldName("name")
		name := "$anon"
		if nameNode != nil {
			name = helper.GetNodeContent(nameNode, src)
		}
		return []identified{{elem: newElem(model.Namespace, name, tmplParams)}}, model.Namespace

	case "preproc_def", "preproc_function_def":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return nil, ""
		}
		name := helper.GetNodeContent(nameNode, src)
		elem := newElem(model.Macro, name, tmplParams)
		elem.GetMores()[constants.MacroName] = name
		if v := node.ChildByFieldName("value"); v != nil {
			elem.GetMores()[constants.MacroBody] = helper.GetNodeContent(v, src)
		}
		elem.GetMores()[constants.MacroIsFunctionLike] = node.Kind() == "preproc_function_def"
		if p := node.ChildByFieldName("parameters"); p != nil {
			var params []string
			variadic := false
			for i := 0; i < p.NamedChildCount(); i++ {
				ch := p.NamedChild(i)
				if ch.Kind() == "identifier" {
					params = append(params, helper.GetNodeContent(ch, src))
				}
			}
			for i := 0; i < p.ChildCount(); i++ {
				if p.Child(i).Kind() == "..." {
					variadic = true
				}
			}
			if len(params) > 0 {
				elem.GetMores()[constants.MacroParameters] = params
			}
			if variadic {
				elem.GetMores()[constants.MacroIsVariadic] = true
			}
		}
		return []identified{{elem: elem}}, model.Macro

	case "parameter_declaration", "optional_parameter_declaration", "variadic_parameter_declaration":
		// 函数指针类型里的形参名（`void (*f)(size_t sz);` 的 sz）是类型的一部分，
		// 不是可引用变量；继续下钻会产出 `Struct::sz` 这类幽灵 Variable。
		if isFunctionPointerParameter(node) {
			return nil, ""
		}
		name := paramName(node, src)
		if name == "" {
			return nil, ""
		}
		return []identified{{elem: newElem(model.Variable, name, tmplParams)}}, model.Variable

	case "for_range_loop":
		// range-for 的循环变量不在 declaration 节点内（type/declarator 直接挂 for_range_loop）。
		decl := node.ChildByFieldName("declarator")
		name, _ := declaratorFullName(decl, src)
		if name == "" {
			return nil, ""
		}
		return []identified{{elem: newElem(model.Variable, name, tmplParams), declNode: decl}}, model.Variable

	case "lambda_expression":
		return []identified{{elem: newElem(model.Lambda, "lambda", tmplParams)}}, model.Lambda

	case "compound_statement":
		if !isBlockScope(node) {
			return nil, ""
		}
		elem := newElem(model.ScopeBlock, "block", tmplParams)
		if kind := blockKind(node); kind != "" {
			elem.GetMores()[constants.BlockKind] = kind
		}
		return []identified{{elem: elem}}, model.ScopeBlock
	}
	return nil, ""
}

// collectNestedNamespace 处理 C++17 嵌套 namespace 语法（namespace a::b::c）。
// 为每个前缀创建 namespace 元素（ParentQN 指向上一级），再以最内层 QN 递归子元素。
// 返回 false 表示不是嵌套形态，交由通用流程处理。
func (c *Collector) collectNestedNamespace(node coreast.Node, fCtx core.FileContext, currentQN, tmplParams string, specArgs []string, depth int) bool {
	nameNode := node.ChildByFieldName("name")
	if nameNode == nil || nameNode.Kind() != "nested_namespace_specifier" {
		return false
	}
	src := *fCtx.SourceBytes()
	full := helper.GetNodeContent(nameNode, src)
	parts := strings.Split(full, helper.QNSep)
	if len(parts) < 2 {
		return false
	}
	cond := c.activeCondition(fCtx.FilePath(), node)
	parent := currentQN
	var prefix []string
	innermost := currentQN
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		prefix = append(prefix, p)
		qn := c.resolver.BuildQualifiedName(currentQN, strings.Join(prefix, helper.QNSep))
		elem := newElem(model.Namespace, p, tmplParams)
		elem.QualifiedName = qn
		elem.Path = fCtx.FilePath()
		elem.Location = helper.ExtractLocation(node, fCtx.FilePath())
		if cond != "" {
			elem.GetMores()[constants.Condition] = cond
		}
		fCtx.AddDefinition(&core.DefinitionEntry{
			Element:  elem,
			ParentQN: parent,
			Node:     node,
		})
		parent = qn
		innermost = qn
	}
	childOcc := make(map[string]int)
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() == "nested_namespace_specifier" {
			continue
		}
		c.collectBasicDefinitions(ch, fCtx, innermost, tmplParams, specArgs, childOcc, depth+1)
	}
	return true
}

// identifyDeclaration 处理 declaration：函数原型 → *Decl；其余声明器 → Variable。
// 混合形态（int mixf(int), mixv;）逐个声明器独立判定，不因命中首个函数而丢弃其余变量。
func (c *Collector) identifyDeclaration(node coreast.Node, fCtx core.FileContext, tmplParams string) ([]identified, model.ElementKind) {
	src := *fCtx.SourceBytes()
	// 宏语句被误解析成声明（`CGRAPH_FUNCTION_BEGIN` + `CGRAPH_ASSERT_NOT_NULL(x)`）：
	// 整节点无声明语义，跳过，避免幻影 VARIABLE 与错误 TYPE_ARG。
	if isMacroStatementDeclaration(node, src) {
		return nil, ""
	}
	decls := collectDeclarators(node)
	if len(decls) == 0 {
		return nil, ""
	}
	// 尾置返回类型 `auto f() -> decltype(expr1, expr2, ...)` 中若 decltype 内含
	// 逗号表达式，tree-sitter 会把逗号后的内容误解析为同一声明的其余声明器
	// （如 `static_cast<...>(h)` 被当成函数声明）。带尾置返回类型的函数声明
	// 不可能再有第二个声明器，故只保留首个，避免产出假函数元素。
	if len(decls) > 1 && declaratorHasTrailingReturnType(decls[0]) {
		decls = decls[:1]
	}

	_, extern, _ := scanStorage(node, src)
	var out []identified
	kind := model.ElementKind("")
	for _, d := range decls {
		// 结构化绑定（auto [a, b] = ...）：每个绑定名各产一个变量元素。
		if bindings := structuredBindingNames(d, src); len(bindings) > 0 {
			for _, b := range bindings {
				out = append(out, identified{elem: newElem(model.Variable, b, tmplParams), declNode: d})
			}
			if kind == "" {
				kind = model.Variable
			}
			continue
		}
		name, _ := declaratorFullName(d, src)
		if name == "" {
			continue
		}
		// C++17 类模板推导指引（`function(Args...) -> function<...>;`）：
		// 无返回类型的函数声明器 + 尾置返回类型，不是变量也不是函数元素。
		if node.ChildByFieldName("type") == nil && declaratorHasTrailingReturnType(d) {
			continue
		}
		if isFunc, _ := classifyDeclarator(d, src); isFunc {
			// most vexing parse：`T x(Y(a));` 在块/文件作用域实为变量构造，
			// 不是函数声明（类体内不允许括号初始化成员，故只在此处重分类）。
			// 条件表达式初始化器（`T x(cond ? a : b)`）同样被解析成函数声明。
			_, _, vexing := helper.VexingInit(d, src)
			exprInit := helper.IsExpressionInitializedDecl(d, src)
			if !vexing && !exprInit {
				k := model.FunctionDecl
				if isMethodContext(node, d, src) {
					k = model.MethodDecl
				}
				elem := newElem(k, name, tmplParams)
				elem.GetMores()[constants.FunctionIsDeclaration] = true
				out = append(out, identified{elem: elem, declNode: d, sig: paramSignature(d, src), isDecl: true})
				if kind == "" {
					kind = k
				}
				continue
			}
		}
		out = append(out, identified{elem: newElem(model.Variable, name, tmplParams), declNode: d, isDecl: extern})
		if kind == "" {
			kind = model.Variable
		}
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, kind
}

// structuredBindingNames 返回结构化绑定声明器中的各绑定名。
// 形态：init_declarator -> structured_binding_declarator [ identifier, identifier, ... ]
func structuredBindingNames(decl coreast.Node, src []byte) []string {
	d := decl
	if d != nil && d.Kind() == "init_declarator" {
		d = innerDeclarator(d)
	}
	if d == nil || d.Kind() != "structured_binding_declarator" {
		return nil
	}
	var out []string
	for i := 0; i < d.NamedChildCount(); i++ {
		ch := d.NamedChild(i)
		if ch.Kind() == "identifier" {
			out = append(out, strings.TrimSpace(ch.Utf8Text(src)))
		}
	}
	return out
}

// newTypeIdentified 构造类型元素。类外定义的嵌套类型名形如
// `channel_operation::handler_work_base`：Name 取末段，完整相对限定名
// 记录在 relQN 供 assignQN 拼接 QN。
func newTypeIdentified(kind model.ElementKind, name, tmplParams string, isDecl bool) identified {
	full := ""
	if i := strings.LastIndex(name, helper.QNSep); i > 0 {
		full = name
		name = name[i+len(helper.QNSep):]
	}
	return identified{
		elem:   newElem(kind, name, tmplParams),
		isDecl: isDecl,
		relQN:  full,
	}
}

// newElem 构造一个源码元素（Location/Path 由调用方填充）。
func newElem(kind model.ElementKind, name, tmplParams string) *model.CodeElement {
	elem := &model.CodeElement{
		Kind:         kind,
		Name:         name,
		IsFormSource: true,
	}
	if tmplParams != "" {
		elem.GetMores()[constants.TemplateParams] = tmplParams
	}
	return elem
}

// =============================================================================
// QN 计算
// =============================================================================

// assignQN 计算元素 QualifiedName（含声明器限定名与函数签名）。
func (c *Collector) assignQN(it *identified, currentQN string, occurrences map[string]int, src []byte) {
	elem := it.elem

	// 限定声明器（out-of-line 定义/类外变量）：相对限定名按当前命名空间补全前缀。
	if it.declNode != nil {
		if full, ok := declaratorFullName(it.declNode, src); ok && strings.Contains(full, helper.QNSep) {
			resolved := resolveRelativeQN(full, currentQN)
			elem.QualifiedName = resolved + it.sig
			it.parentQN = helper.PkgOf(resolved)
			// Name 只取最后一段（类外定义 Widget::~Widget 的 Name 应为 ~Widget），
			// 否则构造/析构/运算符等按名称判定的语义会失效。
			if parts := helper.SplitQN(resolved); len(parts) > 0 {
				elem.Name = parts[len(parts)-1]
			}
			return
		}
	}
	// 类外定义的嵌套类型（`class channel_operation::handler_work_base {...}`）：
	// 相对限定名按当前命名空间补全前缀，Name 已取末段。
	if it.relQN != "" {
		resolved := resolveRelativeQN(it.relQN, currentQN)
		elem.QualifiedName = resolved
		it.parentQN = helper.PkgOf(resolved)
		return
	}

	// 宏没有作用域语义：QN 固定为裸宏名（qn-format.md §8.1），
	// 即使定义在 namespace/函数体内也不加前缀，ParentQN 留空。
	if elem.Kind == model.Macro {
		it.parentQN = ""
		occurrences[elem.Name]++
		if n := occurrences[elem.Name]; n > 1 {
			elem.QualifiedName = fmt.Sprintf("%s$%d", elem.Name, n)
		} else {
			elem.QualifiedName = elem.Name
		}
		return
	}

	it.parentQN = currentQN

	// 函数/方法的消歧序号必须插在参数列表之前（apply$2(int,int)），
	// 否则 QN 不再以参数列表结尾，会被误判为缺参数列表。
	// 因此计数键用「名+签名」，序号只加在名字上。
	name, suffix := elem.Name, ""
	if isFunctionKind(elem.Kind) {
		suffix = it.sig
	}

	// 声明与定义共享同一 QN：声明不参与同名重复计数，
	// 否则同文件的 `int f(int); int f(int){}` 会被消歧成 f(int) / f(int)$2。
	if it.isDecl {
		elem.QualifiedName = c.resolver.BuildQualifiedName(currentQN, name+suffix)
		return
	}

	switch elem.Kind {
	case model.Namespace:
		// namespace 可重开：同名即同一实体，不参与 `$N` 消歧。
		// 否则重开块被消歧为 `ns$2`，其下所有子元素 QN 前缀随之变形，
		// 导致 `ns::T` 引用解析不到 `ns$2::T`、跨重开块的声明/定义无法配对。
		elem.QualifiedName = c.resolver.BuildQualifiedName(currentQN, name)
		return
	case model.Lambda, model.ScopeBlock:
		// Lambda/ScopeBlock 的 `$N` 是「同容器第 N 个 lambda/block」的序号，
		// 与普通同名元素（如名为 `block` 的变量）无关，故用独立计数键，
		// 避免变量 `block` 把作用域块挤成 `block$2`。
		key := "#" + elem.Name
		occurrences[key]++
		name = fmt.Sprintf("%s$%d", elem.Name, occurrences[key])
	default:
		// 消歧键含 Kind：QN+Kind 才是元素身份，跨 Kind 同名（C 的 struct tag 与
		// typedef 别名 `typedef struct X {...} X;`）不应触发 `$N`，否则 STRUCT 被
		// 挤成 `X$2`，下游 EXTEND/成员解析错指 typedef。
		key := name + suffix + "|" + string(elem.Kind)
		occurrences[key]++
		if occurrences[key] > 1 {
			name = fmt.Sprintf("%s$%d", name, occurrences[key])
		}
	}
	elem.QualifiedName = c.resolver.BuildQualifiedName(currentQN, name+suffix)
}

func isFunctionKind(k model.ElementKind) bool {
	switch k {
	case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
		return true
	}
	return false
}

// =============================================================================
// 声明器工具
// =============================================================================

// collectDeclarators 返回声明节点中的全部声明器（跳过类型/存储类/限定符/初始化器）。
func collectDeclarators(node coreast.Node) []coreast.Node {
	typeNode := node.ChildByFieldName("type")
	var out []coreast.Node
	// `field_declaration` 的 `= 初始化表达式` 是直接子节点（不像 `declaration`
	// 包在 init_declarator 内），且多个声明器平铺在同一层：
	// `float a = 1, b = 2, *c;` → [a, =, 1, ,, b, =, 2, ,, *c]。
	// 必须在每个 `=` 后跳过初始化表达式，直到顶层 `,`/`;`，再继续收集后续
	// 声明器；否则要么把初始化器当声明器（幻影字段），要么丢掉逗号后的字段。
	if node.Kind() == "field_declaration" {
		expectDecl := true
		for i := 0; i < node.ChildCount(); i++ {
			ch := node.Child(i)
			if ch == nil {
				continue
			}
			if !ch.IsNamed() {
				switch ch.Kind() {
				case "=":
					expectDecl = false
				case ",", ";":
					expectDecl = true
				}
				continue
			}
			if !expectDecl {
				continue
			}
			if typeNode != nil && ch.Equal(typeNode) {
				continue
			}
			switch ch.Kind() {
			case "storage_class_specifier", "type_qualifier", "attribute_declaration",
				"attribute_specifier", "virtual_specifier", "alignas_qualifier", "ms_declspec_modifier":
				continue
			}
			out = append(out, ch)
			expectDecl = false
		}
		return out
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch == nil {
			continue
		}
		if !ch.IsNamed() {
			continue
		}
		if typeNode != nil && ch.Equal(typeNode) {
			continue
		}
		switch ch.Kind() {
		case "storage_class_specifier", "type_qualifier", "attribute_declaration",
			"attribute_specifier", "virtual_specifier", "alignas_qualifier", "ms_declspec_modifier":
			continue
		}
		out = append(out, ch)
	}
	return out
}

// classifyDeclarator 判定声明器是否为函数形态。
// 函数指针变量（int (*fp)(int)）的 function_declarator 内层为 parenthesized_declarator
// 且括号内无函数声明器，不视为函数；
// 返回函数指针/数组指针的函数（int (*rfp(int))(int) / int (*rap(void))[5]）括号内有
// 函数声明器，仍视为函数。
func classifyDeclarator(decl coreast.Node, src []byte) (bool, string) {
	if decl == nil {
		return false, ""
	}
	switch decl.Kind() {
	case "function_declarator":
		// `T v(static_cast<U&&>(x));` 中 tree-sitter 会把转换表达式当成参数类型，
		// 解析为函数声明。转换表达式不是合法类型，该声明实为变量构造。
		if hasCastExpressionParameter(decl, src) {
			return false, ""
		}
		inner := decl.ChildByFieldName("declarator")
		if inner != nil && inner.Kind() == "parenthesized_declarator" {
			if findFunctionDeclaratorInParens(inner) == nil {
				return false, ""
			}
		}
		name, _ := declaratorFullName(inner, src)
		return true, name
	case "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator":
		return classifyDeclarator(innerDeclarator(decl), src)
	case "parenthesized_declarator":
		if findFunctionDeclaratorInParens(decl) == nil {
			return false, ""
		}
		name, _ := declaratorFullName(decl, src)
		return true, name
	case "operator_cast":
		// 转换运算符（operator bool / operator int）本身即函数形态。
		name, _ := declaratorFullName(decl, src)
		return true, name
	}
	return false, ""
}

// hasCastExpressionParameter 判断函数声明器的参数列表是否含类型转换表达式。
// 形态：parameter_declaration 的类型为 `static_cast<...>` 等（不是合法类型），
// 说明该声明实为 `T v(static_cast<U&&>(x));` 形式的变量构造。
func hasCastExpressionParameter(fd coreast.Node, src []byte) bool {
	pl := fd.ChildByFieldName("parameters")
	if pl == nil {
		return false
	}
	for i := 0; i < pl.NamedChildCount(); i++ {
		p := pl.NamedChild(i)
		if p.Kind() != "parameter_declaration" {
			continue
		}
		t := p.ChildByFieldName("type")
		if t == nil {
			continue
		}
		text := strings.TrimSpace(t.Utf8Text(src))
		for _, kw := range []string{"static_cast", "reinterpret_cast", "const_cast", "dynamic_cast"} {
			if strings.HasPrefix(text, kw) {
				return true
			}
		}
	}
	return false
}

// innerDeclarator 返回声明器的内层声明器。
// tree-sitter-cpp 中 pointer_declarator/init_declarator/array_declarator 用 declarator 字段，
// 但 reference_declarator（`D& f()` / `operator=`）没有该字段，内层声明器直接作为命名子节点。
func innerDeclarator(decl coreast.Node) coreast.Node {
	if decl == nil {
		return nil
	}
	if d := decl.ChildByFieldName("declarator"); d != nil {
		return d
	}
	for i := 0; i < decl.NamedChildCount(); i++ {
		ch := decl.NamedChild(i)
		switch ch.Kind() {
		case "function_declarator", "pointer_declarator", "reference_declarator",
			"array_declarator", "parenthesized_declarator", "qualified_identifier",
			"identifier", "type_identifier", "field_identifier", "operator_name",
			"destructor_name", "template_function", "attributed_declarator",
			"variadic_declarator":
			return ch
		}
	}
	return nil
}

// declaratorFullName 提取声明器的名称（剥指针/引用/数组/函数外层）。
// 第二个返回值为 true 表示名称为限定名（含 ::）。
func declaratorFullName(decl coreast.Node, src []byte) (string, bool) {
	if decl == nil {
		return "", false
	}
	switch decl.Kind() {
	case "pointer_declarator", "reference_declarator", "init_declarator",
		"array_declarator", "attributed_declarator", "variadic_declarator",
		"pointer_type_declarator":
		return declaratorFullName(innerDeclarator(decl), src)
	case "function_declarator":
		return declaratorFullName(innerDeclarator(decl), src)
	case "parenthesized_declarator":
		for i := 0; i < decl.NamedChildCount(); i++ {
			if n, ok := declaratorFullName(decl.NamedChild(i), src); n != "" {
				return n, ok
			}
		}
		return "", false
	case "structured_binding_declarator":
		// 结构化绑定（auto [a, b] = ...）：无单一名称，由 identifyDeclaration 展开。
		return "", false
	case "qualified_identifier":
		// 类外运算符（Holder::operator Target / Holder::operator delete）的 name
		// 是 operator_cast / operator_name，其文本含空格；整体 normalizeQualified
		// 会去空白拼成 operatorTarget()const / operatordelete，破坏运算符身份。
		// 按 scope/name 结构化拼接，名称部分交给对应分支归一化。
		if name := decl.ChildByFieldName("name"); name != nil &&
			(name.Kind() == "operator_cast" || name.Kind() == "operator_name") {
			n, _ := declaratorFullName(name, src)
			if scope := decl.ChildByFieldName("scope"); scope != nil {
				s, _ := declaratorFullName(scope, src)
				if s == "" {
					s = normalizeQualified(helper.GetNodeContent(scope, src))
				}
				return s + helper.QNSep + n, true
			}
			return n, true
		}
		// 成员函数指针（int (Svc::*pm)(void)）的 qualified_identifier 形态为
		// `Svc::*pm`：scope=Svc、name=pointer_type_declarator(*pm)。`*` 是指针语义
		// 而非作用域分隔，被声明实体名是 `pm`，需递归取内层名称，不能整体当限定名。
		if name := decl.ChildByFieldName("name"); name != nil && name.Kind() == "pointer_type_declarator" {
			return declaratorFullName(name, src)
		}
		return normalizeQualified(decl.Utf8Text(src)), true
	case "template_function":
		// 函数模板显式特化（template <> void f<int>(...)）的名称节点：
		// 取 name 字段（f），剥离模板实参。
		return declaratorFullName(decl.ChildByFieldName("name"), src)
	case "operator_cast":
		// 转换运算符（operator bool / operator int）：名称由 operator + 目标类型组成。
		// 目标类型若是模板（operator ParamGenerator<T>），按 QN 契约剥离实参。
		// 目标类型后的指针/引用限定符（operator S& / operator S*）也属于运算符身份，
		// 否则二者 QN 相同会被 QN|Kind|Path 去重合并。
		t := ""
		if tn := decl.ChildByFieldName("type"); tn != nil {
			t = normalizeParamType(helper.GetNodeContent(tn, src))
		}
		t = joinReturnQualifiers(t, decl, src)
		return normalizeTypeText("operator " + t), false
	case "operator_name":
		return canonicalOperatorName(decl.Utf8Text(src)), false
	case "destructor_name", "field_identifier", "identifier", "type_identifier":
		return strings.TrimSpace(decl.Utf8Text(src)), false
	}
	return "", false
}

// canonicalOperatorName 归一化运算符名称的空白：
// `operator ()` → `operator()`、`operator =` → `operator=`。
// C++ 允许 operator 与运算符符号之间任意空白，两种写法是同一个运算符；
// 若 QN 保留原文空白，声明与定义的签名会不一致，导致 ImplLink 丢失。
// 字面运算符（operator new / operator delete）必须保留一个分隔空格，
// 否则会拼成 `operatornew`。
func canonicalOperatorName(text string) string {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "operator") {
		return s
	}
	rest := strings.TrimSpace(s[len("operator"):])
	if rest == "" {
		return s
	}
	if c := rest[0]; (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
		return "operator " + rest
	}
	return "operator" + rest
}

// normalizeDeclaredTypeName 归一化类型定义的名称节点：剥离模板实参。
// 模板特化（template <> struct Box<int>）的 name 是 template_type，其文本含实参；
// QN 契约要求剥离（Box<int> → Box），与类外定义 Box<int>::run 的归一化一致。
func normalizeDeclaredTypeName(nameNode coreast.Node, src []byte) string {
	if nameNode == nil {
		return ""
	}
	text := helper.GetNodeContent(nameNode, src)
	if nameNode.Kind() == "template_type" {
		if n := nameNode.ChildByFieldName("name"); n != nil {
			text = helper.GetNodeContent(n, src)
		}
	}
	// 类外/跨行定义的嵌套类型名可能跨行（`Outer<T>::\n    Inner`），
	// 先去掉空白再剥离模板实参，否则 QN 段会带换行/缩进，并传染其全部成员。
	for _, sep := range [...]string{" ", "\t", "\n", "\r"} {
		text = strings.ReplaceAll(text, sep, "")
	}
	// 用 KeepSuffix 而非 StripTemplateArgs：后者遇到首个 `<` 即截断，
	// 会把类外定义的模板嵌套类 `Outer<T>::Inner` 截成 `Outer`，丢失 `::Inner`
	// 后缀，导致嵌套类 QN 错误、其成员被挂到外层类。
	return helper.StripTemplateArgsKeepSuffix(text)
}

// normalizeQualified 归一化限定名文本：去掉空白与各段的模板实参。
// 例：app::Box<int>::run -> app::Box::run
//
// 必须先整体剥离模板实参再按 :: 切分：模板实参内部可能含 ::（如
// Matcher<const std::string&>），先切分会把实参劈成两段，剥离失效。
func normalizeQualified(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\t", "")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = helper.StripTemplateArgsKeepSuffix(s)
	// 全局作用域限定符 `::Foo` 不是 QN 的一部分（QN 用相对/绝对命名空间前缀表达），
	// 生成代码（protobuf .pb.cc）大量使用 `::ns::Type`，前导 `::` 会产出空首段。
	s = strings.TrimPrefix(s, helper.QNSep)
	return s
}

// isMethodContext 判定函数是否属于类/结构体方法。
func isMethodContext(node, decl coreast.Node, src []byte) bool {
	if decl != nil {
		if full, ok := declaratorFullName(decl, src); ok && strings.Contains(full, helper.QNSep) {
			return true
		}
	}
	for curr := node.Parent(); curr != nil; curr = curr.Parent() {
		switch curr.Kind() {
		case "friend_declaration":
			// 友元函数是命名空间级函数，不是类成员。
			return false
		case "field_declaration_list":
			p := curr.Parent()
			if p != nil && (p.Kind() == "class_specifier" || p.Kind() == "struct_specifier" || p.Kind() == "union_specifier") {
				return true
			}
		case "function_definition", "translation_unit":
			return false
		}
	}
	return false
}

// enumNameIsUnderlyingType 判定 enum_specifier 的 name 字段是否其实是
// 「匿名枚举 `enum : T`」的底层类型 T（tree-sitter 对非内置底层类型解析出错时
// 会把 T 填进 name）。依据：enum 关键字到 name 之间出现 `:`。
func enumNameIsUnderlyingType(node, nameNode coreast.Node, src []byte) bool {
	start, end := node.StartByte(), nameNode.StartByte()
	if end <= start || end > len(src) {
		return false
	}
	for i := start; i < end; i++ {
		if src[i] == ':' {
			return true
		}
	}
	return false
}

// isTypeReference 判定 struct/class/enum 说明符是否为「类型引用」而非定义。
// 无 body 且父节点为声明/字段/参数/typedef 时是引用（struct Node n; / struct Fwd; 除外）。
func isTypeReference(node coreast.Node) bool {
	if node.ChildByFieldName("body") != nil {
		return false
	}
	p := node.Parent()
	if p == nil {
		return false
	}
	switch p.Kind() {
	case "translation_unit", "declaration_list":
		// 顶层/命名空间内的前向声明：保留为元素（记 is_declaration）。
		return false
	case "template_declaration":
		// 模板前向声明（template <typename T> class Foo;）：保留为元素。
		// 有 body 的模板定义已在函数开头返回 false。
		return false
	case "field_declaration":
		// 类内 `class Foo;`（无 declarator）是嵌套前向声明，保留为元素；
		// `struct Foo bar;`（有 declarator）才是类型引用。
		if p.ChildByFieldName("declarator") == nil {
			return false
		}
	}
	return true
}

// isBlockScope 判定 compound_statement 是否应作为独立作用域块。
// 函数体/Lambda 体的块由函数/Lambda 自身承载，不重复建块。
// isControlFlowScope 判定语句是否引入独立声明作用域。
func isControlFlowScope(kind string) bool {
	switch kind {
	case "if_statement", "for_statement", "while_statement", "do_statement",
		"switch_statement", "try_statement", "catch_clause", "for_range_loop":
		return true
	}
	return false
}

// primaryBody 返回语句的主执行体：if 取 consequence，其余取 body 字段；
// 兜底取第一个 compound_statement 子节点。
func primaryBody(node coreast.Node) coreast.Node {
	if node.Kind() == "if_statement" {
		if b := node.ChildByFieldName("consequence"); b != nil {
			return b
		}
	} else if b := node.ChildByFieldName("body"); b != nil {
		return b
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		if ch := node.NamedChild(i); ch != nil && ch.Kind() == "compound_statement" {
			return ch
		}
	}
	return nil
}

// isBodyLike 判定子节点是否应在外层作用域处理（分支体/嵌套语句），
// 而非挂到当前语句的声明作用域。
func isBodyLike(kind string) bool {
	switch kind {
	case "compound_statement", "else_clause", "catch_clause",
		"if_statement", "for_statement", "while_statement", "do_statement",
		"switch_statement", "try_statement", "for_range_loop":
		return true
	}
	return false
}

// collectControlFlowScope 把语句内的声明挂到主执行体的 ScopeBlock 下。
// 先处理主执行体（创建语句体块，编号与原先一致），再把其余子节点按其性质
// 分派：分支体/嵌套语句留在外层作用域，声明/参数/循环变量挂到块下。
func (c *Collector) collectControlFlowScope(node coreast.Node, fCtx core.FileContext, currentQN, tmplParams string, specArgs []string, occurrences map[string]int, depth int) bool {
	body := primaryBody(node)
	if body == nil {
		return false
	}
	// 主执行体是 compound_statement 时才会产 ScopeBlock；用 #block 计数
	// 直接推出块 QN，避免依赖 Definitions 查找（跨树补元素时 AddDefinition
	// 会按 QN 去重，第二棵树新建的块条目不会入库）。
	before := occurrences["#block"]
	c.collectBasicDefinitions(body, fCtx, currentQN, tmplParams, specArgs, occurrences, depth+1)
	if occurrences["#block"] == before {
		return false
	}
	blockQN := c.resolver.BuildQualifiedName(currentQN, fmt.Sprintf("block$%d", occurrences["#block"]))

	childOcc := make(map[string]int)
	src := *fCtx.SourceBytes()
	// range-for 的循环变量不在 declaration 节点内，需显式注册到块下。
	if node.Kind() == "for_range_loop" {
		if items, _ := c.identifyElements(node, fCtx, tmplParams); len(items) > 0 {
			for i := range items {
				it := &items[i]
				c.assignQN(it, blockQN, childOcc, src)
				it.elem.Path = fCtx.FilePath()
				it.elem.Location = helper.ExtractLocation(node, fCtx.FilePath())
				if it.isDecl {
					it.elem.GetMores()[constants.IsDeclaration] = true
				}
				fCtx.AddDefinition(&core.DefinitionEntry{
					Element: it.elem, ParentQN: it.parentQN, Node: node,
				})
			}
		}
	}

	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch == nil || ch.Equal(body) {
			continue
		}
		if isBodyLike(ch.Kind()) {
			// 分支体/嵌套语句仍属外层作用域，必须沿用外层 occurrences，
			// 否则块序号会从 1 重新计数并与已有块 QN 冲突。
			c.collectBasicDefinitions(ch, fCtx, currentQN, tmplParams, specArgs, occurrences, depth+1)
			continue
		}
		c.collectBasicDefinitions(ch, fCtx, blockQN, tmplParams, specArgs, childOcc, depth+1)
	}
	return true
}

// collectFriendDeclaration 处理类内 friend 声明：
//   - friend class/struct X;  → 记录友元类型文本
//   - friend <decl>;          → 记录友元函数 "名(签名)"，并在命名空间作用域
//     注册 FunctionDecl（友元函数不是类成员）
func (c *Collector) collectFriendDeclaration(node coreast.Node, fCtx core.FileContext, currentQN, tmplParams string, specArgs []string, depth int) {
	src := *fCtx.SourceBytes()
	var friendType, friendFunc, friendName string
	var innerDecl coreast.Node

	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "type_identifier", "qualified_identifier":
			friendType = normalizeQualified(helper.GetNodeContent(ch, src))
		case "declaration":
			innerDecl = ch
			for _, decl := range collectDeclarators(ch) {
				// 第二返回值表示「是否限定名」，不是成功标志。
				name, _ := declaratorFullName(decl, src)
				if name == "" {
					continue
				}
				friendName = name
				friendFunc = name + paramSignature(decl, src)
				break
			}
		}
	}

	if entry, ok := fCtx.FindByQualifiedName(currentQN); ok {
		mores := entry.Element.GetMores()
		if friendType != "" {
			mores[constants.ClassFriendTypes] = appendMoresString(mores[constants.ClassFriendTypes], friendType)
		}
		if friendFunc != "" {
			mores[constants.ClassFriendFunctions] = appendMoresString(mores[constants.ClassFriendFunctions], friendFunc)
		}
	}

	// 非限定友元函数声明注入最近的命名空间作用域（成为真实 FunctionDecl）；
	// 限定友元（friend void Z::g();）声明的是别的类的成员，不能当自由函数注册。
	if innerDecl != nil && friendName != "" && !strings.Contains(friendName, helper.QNSep) {
		c.collectBasicDefinitions(innerDecl, fCtx, helper.PkgOf(currentQN), tmplParams, specArgs, make(map[string]int), depth+1)
	}
}

// appendMoresString 向 []string 型 Mores 追加值（幂等：原始树补元素会重复遇到同一 friend）。
func appendMoresString(cur interface{}, val string) []string {
	if arr, ok := cur.([]string); ok {
		for _, v := range arr {
			if v == val {
				return arr
			}
		}
		return append(arr, val)
	}
	return []string{val}
}

// blockKind 按复合语句的父节点判定作用域块种类。
// 函数体不建 SCOPE_BLOCK（由 FUNCTION/METHOD 元素表示），故不会返回 function_body。
func blockKind(node coreast.Node) string {
	p := node.Parent()
	if p == nil {
		return ""
	}
	switch p.Kind() {
	case "if_statement":
		return "if"
	case "else_clause":
		return "else"
	case "for_statement", "for_range_loop":
		return "for"
	case "while_statement":
		return "while"
	case "do_statement":
		return "do"
	case "switch_statement":
		return "switch"
	case "case_statement":
		return "case"
	case "try_statement":
		return "try"
	case "catch_clause":
		return "catch"
	default:
		return "compound"
	}
}

func isBlockScope(node coreast.Node) bool {
	p := node.Parent()
	if p == nil {
		return false
	}
	switch p.Kind() {
	case "function_definition", "lambda_expression", "field_declaration_list",
		"declaration_list", "translation_unit":
		return false
	}
	return true
}

// paramSignature 返回函数参数类型签名 "(int,char*)"。
func paramSignature(decl coreast.Node, src []byte) string {
	fd := findFunctionDeclarator(decl)
	if fd == nil {
		return "()" + signatureQualifier(decl, src)
	}
	pNode := fd.ChildByFieldName("parameters")
	if pNode == nil {
		return "()" + signatureQualifier(decl, src)
	}
	var types []string
	for i := 0; i < pNode.NamedChildCount(); i++ {
		t := paramTypeText(pNode.NamedChild(i), src, true)
		if t == "" {
			continue
		}
		types = append(types, t)
	}
	// C++ grammar 把可变参数的 `...` 作为匿名 token（非具名子节点），
	// 需单独补入签名；C grammar 的 variadic_parameter 已是具名节点。
	if hasVariadicToken(pNode) && (len(types) == 0 || types[len(types)-1] != "...") {
		types = append(types, "...")
	}
	// f(void) 等价于无参。
	if len(types) == 1 && types[0] == "void" {
		types = nil
	}
	return "(" + strings.Join(types, ",") + ")" + signatureQualifier(decl, src)
}

// signatureQualifier 返回成员函数的 cv/ref 限定符后缀（如 " const"、" const &"）。
// 限定符是 C++ 函数签名的一部分：`int& f(int)` 与 `const int& f(int) const`
// 是不同重载，若不计入 QN 会因 QN+Kind 相同被去重合并。
func signatureQualifier(decl coreast.Node, src []byte) string {
	fd := findSignatureCarrier(decl)
	if fd == nil {
		return ""
	}
	var parts []string
	for i := 0; i < fd.ChildCount(); i++ {
		ch := fd.Child(i)
		switch ch.Kind() {
		case "type_qualifier", "ref_qualifier":
			if t := strings.TrimSpace(ch.Utf8Text(src)); t != "" {
				parts = append(parts, t)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

// findOperatorCast 在声明器链中查找转换运算符节点（operator_cast）。
func findOperatorCast(decl coreast.Node) coreast.Node {
	for decl != nil {
		switch decl.Kind() {
		case "operator_cast":
			return decl
		case "qualified_identifier":
			decl = decl.ChildByFieldName("name")
		case "function_declarator":
			decl = decl.ChildByFieldName("declarator")
		case "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator":
			decl = innerDeclarator(decl)
		default:
			return nil
		}
	}
	return nil
}

// findSignatureCarrier 定位承载 cv/ref 限定符的声明器节点：
// 普通函数是 function_declarator；转换运算符是 operator_cast 内的
// abstract_function_declarator（类外定义外面还包一层 qualified_identifier）。
func findSignatureCarrier(decl coreast.Node) coreast.Node {
	for decl != nil {
		switch decl.Kind() {
		case "function_declarator", "abstract_function_declarator":
			return decl
		case "operator_cast":
			decl = decl.ChildByFieldName("declarator")
		case "qualified_identifier":
			decl = decl.ChildByFieldName("name")
		case "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator":
			decl = innerDeclarator(decl)
		case "parenthesized_declarator":
			return findFunctionDeclaratorInParens(decl)
		default:
			return nil
		}
	}
	return nil
}

// findFunctionDeclarator 沿声明器链找到「被声明实体自身」的 function_declarator。
// 返回函数指针的函数（int (*rfp(int))(int)）外层 function_declarator 描述的是返回类型，
// 需穿透 parenthesized_declarator 找到内层 rfp 的 function_declarator。
func findFunctionDeclarator(decl coreast.Node) coreast.Node {
	for decl != nil {
		switch decl.Kind() {
		case "function_declarator":
			inner := decl.ChildByFieldName("declarator")
			if inner != nil && inner.Kind() == "parenthesized_declarator" {
				if fd := findFunctionDeclaratorInParens(inner); fd != nil {
					return fd
				}
			}
			return decl
		case "pointer_declarator", "reference_declarator", "init_declarator", "array_declarator":
			decl = innerDeclarator(decl)
		case "parenthesized_declarator":
			return findFunctionDeclaratorInParens(decl)
		default:
			return nil
		}
	}
	return nil
}

// declaratorHasTrailingReturnType 判断声明器链上的函数声明器是否带尾置返回类型。
func declaratorHasTrailingReturnType(decl coreast.Node) bool {
	fd := findFunctionDeclarator(decl)
	if fd == nil {
		return false
	}
	for i := 0; i < fd.NamedChildCount(); i++ {
		if fd.NamedChild(i).Kind() == "trailing_return_type" {
			return true
		}
	}
	return false
}

// findFunctionDeclaratorInParens 在括号声明器内查找函数声明器（穿透指针/引用/数组）。
func findFunctionDeclaratorInParens(paren coreast.Node) coreast.Node {
	if paren == nil {
		return nil
	}
	for i := 0; i < paren.NamedChildCount(); i++ {
		if fd := findFunctionDeclarator(paren.NamedChild(i)); fd != nil {
			return fd
		}
	}
	return nil
}

// paramTypeText 提取参数的类型文本（含 const/指针/引用/数组语义）。
// stripTpl 为 true 时剥离模板实参（用于 QN 签名）；为 false 时保留原文（用于展示）。
func paramTypeText(p coreast.Node, src []byte, stripTpl bool) string {
	if p == nil {
		return ""
	}
	// 注释是具名节点，会出现在参数列表的 NamedChild 中，但不是参数。
	if p.Kind() == "comment" {
		return ""
	}
	if p.Kind() == "variadic_parameter" {
		return "..."
	}
	norm := normalizeTypeText
	if stripTpl {
		norm = normalizeParamType
	}
	// 参数包展开（template <typename... T> void f(T... v)）：
	// variadic_parameter_declaration 的 type 字段是包元素类型，声明器带 `...`。
	// 签名按「包元素类型 + ...」记（T...），与 C 的 `...` 区分。
	if p.Kind() == "variadic_parameter_declaration" {
		t := ""
		if tn := p.ChildByFieldName("type"); tn != nil {
			t = helper.GetNodeContent(tn, src)
		}
		if decl := p.ChildByFieldName("declarator"); decl != nil {
			t += declaratorTypeSuffix(decl)
		}
		return norm(t + "...")
	}
	// optional_parameter_declaration 是带默认实参的形参（int b = 2），
	// 与 parameter_declaration 结构一致，但默认值不能进入 QN 签名。
	if p.Kind() != "parameter_declaration" && p.Kind() != "optional_parameter_declaration" {
		return norm(helper.GetNodeContent(p, src))
	}
	var parts []string
	for i := 0; i < p.ChildCount(); i++ {
		ch := p.Child(i)
		if ch.Kind() == "type_qualifier" {
			parts = append(parts, helper.GetNodeContent(ch, src))
		}
	}
	if t := p.ChildByFieldName("type"); t != nil {
		parts = append(parts, helper.GetNodeContent(t, src))
	}
	decl := p.ChildByFieldName("declarator")
	if decl != nil {
		if findFunctionDeclarator(decl) != nil {
			parts = append(parts, "(*)")
		} else {
			parts = append(parts, declaratorTypeSuffix(decl))
		}
	}
	return norm(strings.Join(parts, " "))
}

// declaratorTypeSuffix 返回声明器上的指针/引用/数组标记。
func declaratorTypeSuffix(decl coreast.Node) string {
	var sb strings.Builder
	for decl != nil {
		switch decl.Kind() {
		case "pointer_declarator", "abstract_pointer_declarator":
			sb.WriteString("*")
			decl = decl.ChildByFieldName("declarator")
		case "reference_declarator", "abstract_reference_declarator":
			// 右值引用（int&&）与左值引用（int&）在 QN 中必须区分。
			if countChildToken(decl, "&&") > 0 {
				sb.WriteString("&&")
			} else {
				sb.WriteString("&")
			}
			decl = innerDeclarator(decl)
		case "array_declarator", "abstract_array_declarator":
			sb.WriteString("[]")
			decl = innerDeclarator(decl)
		default:
			return sb.String()
		}
	}
	return sb.String()
}

// hasVariadicToken 判断参数列表中是否出现 `...`。
// tree-sitter-cpp 把可变参数的 `...` 作为匿名 token 子节点（不是 variadic_parameter）。
func hasVariadicToken(params coreast.Node) bool {
	if params == nil {
		return false
	}
	for i := 0; i < params.ChildCount(); i++ {
		if params.Child(i).Kind() == "..." {
			return true
		}
	}
	return false
}

// countChildToken 统计声明器直接子节点中指定运算符 token 的出现次数。
func countChildToken(decl coreast.Node, token string) int {
	n := 0
	for i := 0; i < decl.ChildCount(); i++ {
		if decl.Child(i).Kind() == token {
			n++
		}
	}
	return n
}

// normalizeTypeText 归一化类型文本：去掉 * & 前空格。
// 用于记录「原文类型」的 Mores（raw type / underlying / 基类），保留模板实参。
func normalizeTypeText(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " *", "*")
	s = strings.ReplaceAll(s, " &", "&")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, " [", "[")
	return s
}

// normalizeParamType 归一化**参数签名**中的类型文本：
//   - 剥离模板实参并保留其后的指针/引用/数组后缀（Blob<Dtype>* → Blob*）；
//   - 压缩空白、去掉 * & 与 [ 前的空格（const char * → const char*）。
//
// 关键字间的空格（const char、unsigned int）按规范保留。
func normalizeParamType(s string) string {
	s = helper.StripTemplateArgsKeepSuffix(s)
	s = normalizeTypeText(s)
	// 依赖类型前缀 typename 不是签名的一部分（typename T::type -> T::type）；
	// const/volatile 是类型限定符，必须保留。
	s = strings.ReplaceAll(s, "typename ", "")
	// elaborated-type 关键字（struct/enum/union/class）不是类型名的一部分：
	// 声明侧 `struct SigPoint` 与定义侧 `SigPoint` 必须得到相同签名 QN（§8.3）。
	return elaboratedTypeRe.ReplaceAllString(s, "")
}

// isFunctionPointerParameter 判定参数节点是否属于「函数指针类型」的形参列表，
// 而非被声明函数自身的形参。
//
// 例：`void (*fp)(size_t sz);` 的 `sz` 是 fp 的类型签名，不是变量；
// 而 `void g(void (*cb)(int sz));` 的 `cb` 是 g 的真实形参，`sz` 才是类型签名。
// 判据：找到包含该参数的 function_declarator，沿声明器包装上溯到首个
// 声明类节点；function_definition 说明是真实函数形参，field_declaration /
// declaration / parameter_declaration 说明是函数指针类型。
func isFunctionPointerParameter(node coreast.Node) bool {
	var fd coreast.Node
	for n := node.Parent(); n != nil; n = n.Parent() {
		if n.Kind() == "function_declarator" || n.Kind() == "abstract_function_declarator" {
			fd = n
			break
		}
	}
	if fd == nil {
		return false
	}
	cur := fd
	for {
		p := cur.Parent()
		if p == nil {
			return false
		}
		switch p.Kind() {
		case "pointer_declarator", "reference_declarator", "parenthesized_declarator",
			"attributed_declarator", "init_declarator", "array_declarator",
			"abstract_pointer_declarator", "abstract_reference_declarator":
			cur = p
		case "function_definition":
			return false
		case "field_declaration", "declaration", "parameter_declaration",
			"optional_parameter_declaration", "variadic_parameter_declaration":
			return true
		default:
			return false
		}
	}
}

// paramName 提取参数名。
func paramName(p coreast.Node, src []byte) string {
	if p == nil {
		return ""
	}
	switch p.Kind() {
	case "parameter_declaration", "optional_parameter_declaration", "variadic_parameter_declaration":
	default:
		return ""
	}
	name, _ := declaratorFullName(p.ChildByFieldName("declarator"), src)
	return name
}

// =============================================================================
// 元数据增强
// =============================================================================

func (c *Collector) enrichMetadata(fCtx core.FileContext) {
	src := *fCtx.SourceBytes()
	for _, entry := range fCtx.Definitions() {
		elem, node := entry.Element, entry.Node
		if node == nil {
			continue
		}
		mores := elem.GetMores()

		// 通用：可见性
		// （命名空间在 fillDisplayFields 阶段按展示层 NamespaceQN 写入；
		//  条件编译分支在 collectBasicDefinitions 注册时记录，此时条件栈已全部弹出）
		if vis := visibilityOf(node, src); vis != "" {
			mores[constants.Visibility] = vis
		}
		// extern "C" { ... } 内的元素记录链接规范。
		if lang := linkageOf(node, src); lang != "" {
			mores[constants.Linkage] = lang
		}

		switch elem.Kind {
		case model.File:
			mores[constants.FileRawLOC] = len(strings.Split(string(src), "\n"))
			mores[constants.FileLOC] = countEffectiveLOC(src)
		case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
			// 函数指针字段的可调用方法槽不是真实函数声明，跳过函数元数据采集。
			if slot, _ := mores[constants.MethodIsFunctionPointerSlot].(bool); slot {
				break
			}
			c.enrichFunction(elem, node, src)
		case model.Variable:
			c.enrichVariable(elem, node, src)
			c.linkLambdaInitializer(elem, entry, fCtx, src)
		case model.Field:
			c.enrichField(elem, node, src)
			c.linkLambdaInitializer(elem, entry, fCtx, src)
		case model.Lambda:
			c.enrichLambda(elem, node, src)
		case model.Struct:
			c.enrichStruct(elem, node, src)
		case model.Class:
			c.enrichClass(elem, node, src)
		case model.Enum:
			c.enrichEnum(elem, node, src)
		case model.EnumConstant:
			if v := enumConstantValue(node, src); v != "" {
				mores[constants.EnumConstantValue] = v
			}
		case model.Type:
			c.enrichType(elem, node, src)
		case model.Namespace:
			if countChildToken(node, "inline") > 0 {
				mores[constants.NamespaceIsInline] = true
			}
		}
	}
}

// typedTestMacroOf 报告 node 是否为类型参数化测试宏（TYPED_TEST/TYPED_TEST_P）
// 合成出的函数定义。其返回类型位保留宏名作为标记（见 preproc.normalizeTestMacros）。
func typedTestMacroOf(node coreast.Node, src []byte) bool {
	if node.Kind() != "function_definition" {
		return false
	}
	t := node.ChildByFieldName("type")
	if t == nil {
		return false
	}
	return preproc.IsTypedTestMacroName(strings.TrimSpace(helper.GetNodeContent(t, src)))
}

func (c *Collector) enrichFunction(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	// 函数体不单独建 SCOPE_BLOCK（否则局部变量 QN 会多一层 block$N），
	// 由函数元素自身代表函数体作用域，便于展示层按块折叠。
	if node.ChildByFieldName("body") != nil {
		mores[constants.BlockKind] = "function_body"
		mores[constants.BlockIsFunctionBody] = true
	}
	decl := node.ChildByFieldName("declarator")

	// 返回类型
	if t := node.ChildByFieldName("type"); t != nil {
		mores[constants.FunctionReturnType] = normalizeTypeText(helper.GetNodeContent(t, src))
	}
	// 尾置返回类型（auto f() -> T）：语义返回类型取 `->` 后的类型，覆盖占位符 auto。
	if tr := trailingReturnTypeText(decl, src); tr != "" {
		mores[constants.FunctionReturnType] = tr
	}
	// 转换运算符 `operator T()`：语法上无返回类型，转换目标 T 由 operator_cast
	// 的 type 字段给出，作为返回类型建模（下游据此产 RETURN 关系）。
	if oc := findOperatorCast(decl); oc != nil {
		if t := oc.ChildByFieldName("type"); t != nil {
			mores[constants.FunctionReturnType] = normalizeTypeText(helper.GetNodeContent(t, src))
		}
	}
	// 完整返回类型：基类型 + 声明器中位于函数名之外的指针/引用限定符（含 cv）。
	if rt := returnDeclTypeText(node, src); rt != "" {
		mores[constants.FunctionReturnDeclType] = rt
	}
	// 测试宏合成函数（TEST/TEST_F/...）：返回类型位保留宏名作为标记
	// （见 preproc.normalizeTestMacros），语义上测试体返回 void。还原标记，
	// 避免错误元数据与虚假 RETURN 关系。
	if rt, ok := mores[constants.FunctionReturnType].(string); ok && preproc.IsTestMacroName(rt) {
		mores[constants.FunctionReturnType] = "void"
		mores[constants.FunctionReturnDeclType] = "void"
	}

	// 参数列表
	fd := findFunctionDeclarator(decl)
	if fd != nil {
		if pNode := fd.ChildByFieldName("parameters"); pNode != nil {
			var params []string
			variadic := hasVariadicToken(pNode)
			for i := 0; i < pNode.NamedChildCount(); i++ {
				p := pNode.NamedChild(i)
				if p.Kind() == "variadic_parameter" {
					// C grammar 用 variadic_parameter 节点，C++ grammar 用匿名 `...` token。
					variadic = true
					params = append(params, "...")
					continue
				}
				// 展示用参数列表保留原文（含模板实参），与 QN 签名口径分离。
				t := paramTypeText(p, src, false)
				if t == "" {
					continue
				}
				if n := paramName(p, src); n != "" {
					params = append(params, t+" "+n)
				} else {
					params = append(params, t)
				}
			}
			if variadic && (len(params) == 0 || params[len(params)-1] != "...") {
				params = append(params, "...")
			}
			// 无参函数（`f()` 与 `f(void)`）不写空参数键，保持两种写法口径一致。
			if len(params) > 0 && !(len(params) == 1 && params[0] == "void") {
				mores[constants.FunctionParameters] = params
			}
			if variadic {
				mores[constants.FunctionIsVariadic] = true
			}
		}
	}

	// 修饰符：storage_class_specifier / type_qualifier / virtual
	var mods []string
	isVirtual := false
	// 声明节点上的 const/volatile 属于返回类型（如 `const int& f() const`），
	// 不是函数修饰符；函数修饰符的 const/volatile 只在函数声明符上。
	scanModifiers(node, src, &mods, &isVirtual, true)
	if fd != nil {
		scanModifiers(fd, src, &mods, &isVirtual, false)
	}
	if len(mods) > 0 {
		if elem.Extra == nil {
			elem.Extra = &model.Extra{}
		}
		elem.Extra.Modifiers = mods
	}
	if isVirtual {
		mores[constants.FunctionIsVirtual] = true
	}
	for _, m := range mods {
		switch m {
		case "override":
			mores[constants.FunctionIsOverride] = true
		case "final":
			mores[constants.FunctionIsFinal] = true
		}
	}

	// 纯虚函数：field_declaration 的 default_value 为 0
	if node.Kind() == "field_declaration" {
		if dv := node.ChildByFieldName("default_value"); dv != nil {
			if strings.TrimSpace(dv.Utf8Text(src)) == "0" {
				mores[constants.FunctionIsPureVirtual] = true
			}
		}
	}

	// explicit / noexcept：explicit 在声明节点上，noexcept 在函数声明符上。
	if hasChildKind(node, "explicit_function_specifier") || hasChildKind(fd, "explicit_function_specifier") {
		mores[constants.FunctionIsExplicit] = true
	}
	if hasChildKind(node, "noexcept") || hasChildKind(fd, "noexcept") {
		mores[constants.FunctionIsNoexcept] = true
	}

	// = default / = delete：function_definition 无函数体，由子句节点区分。
	if hasChildKind(node, "default_method_clause") {
		mores[constants.FunctionIsDefaulted] = true
	}
	if hasChildKind(node, "delete_method_clause") {
		mores[constants.FunctionIsDeleted] = true
	}

	// 名称语义
	name := elem.Name
	if strings.HasPrefix(name, "operator") {
		mores[constants.FunctionIsOperator] = true
	}
	if strings.HasPrefix(name, "~") {
		mores[constants.FunctionIsDestructor] = true
	}
	if node.ChildByFieldName("type") == nil && !strings.HasPrefix(name, "~") && !strings.HasPrefix(name, "operator") {
		mores[constants.FunctionIsConstructor] = true
	}
}

// hasChildKind 判断节点是否含指定 kind 的直接子节点。
func hasChildKind(node coreast.Node, kind string) bool {
	if node == nil {
		return false
	}
	for i := 0; i < node.ChildCount(); i++ {
		if node.Child(i).Kind() == kind {
			return true
		}
	}
	return false
}

func scanModifiers(node coreast.Node, src []byte, mods *[]string, isVirtual *bool, skipCV bool) {
	if node == nil {
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		switch ch.Kind() {
		case "storage_class_specifier", "virtual_specifier":
			*mods = append(*mods, helper.GetNodeContent(ch, src))
		case "type_qualifier":
			text := helper.GetNodeContent(ch, src)
			if skipCV && (text == "const" || text == "volatile") {
				continue
			}
			*mods = append(*mods, text)
		case "virtual":
			*isVirtual = true
			*mods = append(*mods, "virtual")
		}
	}
}

func (c *Collector) enrichVariable(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	if t := node.ChildByFieldName("type"); t != nil {
		raw := normalizeTypeText(helper.GetNodeContent(t, src))
		mores[constants.VariableRawType] = raw
		if args := helper.TemplateArgs(raw); len(args) > 0 {
			mores[constants.TemplateArgs] = args
		}
	}
	if dt := declTypeText(node, elem.Name, src); dt != "" {
		mores[constants.VariableDeclType] = dt
	}
	static, extern, isConst := scanStorage(node, src)
	if static {
		mores[constants.VariableIsStatic] = true
	}
	if extern {
		mores[constants.VariableIsExtern] = true
		// `extern int x;` 是声明；`extern int x = 0;` 是定义（带初始化器），
		// 不能标成声明，否则 ImplLink 会把定义误当作声明端。
		if !hasInitializer(node) {
			mores[constants.IsDeclaration] = true
		}
	}
	if isConst {
		mores[constants.VariableIsConst] = true
	}
	isConstexpr, isThreadLocal, alignas := scanVariableSpecifiers(node, src)
	if isConstexpr {
		mores[constants.VariableIsConstexpr] = true
	}
	if isThreadLocal {
		mores[constants.VariableIsThreadLocal] = true
	}
	if alignas != "" {
		mores[constants.VariableAlignas] = alignas
	}
	if isGlobalDeclaration(node) {
		mores[constants.VariableIsGlobal] = true
	}
}

// scanVariableSpecifiers 提取 constexpr / thread_local / alignas 等变量说明符。
// constexpr 与 alignas 是 type_qualifier，thread_local 是 storage_class_specifier。
func scanVariableSpecifiers(node coreast.Node, src []byte) (isConstexpr, isThreadLocal bool, alignas string) {
	if node == nil {
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		switch ch.Kind() {
		case "storage_class_specifier":
			if strings.TrimSpace(ch.Utf8Text(src)) == "thread_local" {
				isThreadLocal = true
			}
		case "type_qualifier":
			text := strings.TrimSpace(ch.Utf8Text(src))
			switch {
			case text == "constexpr":
				isConstexpr = true
			case strings.HasPrefix(text, "alignas"):
				alignas = alignasValue(ch, src)
			}
		}
	}
	return
}

// alignasValue 取 alignas(...) 括号内的对齐表达式原文（如 "16"、"alignof(T)"）。
func alignasValue(qual coreast.Node, src []byte) string {
	for i := 0; i < qual.NamedChildCount(); i++ {
		aq := qual.NamedChild(i)
		if aq == nil || aq.Kind() != "alignas_qualifier" {
			continue
		}
		text := strings.TrimSpace(aq.Utf8Text(src))
		if open := strings.IndexByte(text, '('); open >= 0 {
			if close := strings.LastIndexByte(text, ')'); close > open {
				return strings.TrimSpace(text[open+1 : close])
			}
		}
	}
	return ""
}

// declTypeText 构造变量的完整声明类型：基类型（含 cv 限定符）+ 声明器限定符。
// 例：`int *p` → `int*`、`const Foo& r` → `const Foo&`、`int arr[4]` → `int[4]`、
// `void (*fp)(int)` → `void (*)(int)`。raw_type 仍只保留基类型（供解析/依赖）。
func declTypeText(node coreast.Node, name string, src []byte) string {
	base := declaredBaseType(node, src)
	d := findDeclaratorByName(node, name, src)
	if d == nil {
		return base
	}
	// 带初始化器的声明器（int x = 0）文本含 "= 0"，只取真正的声明器部分。
	if d.Kind() == "init_declarator" {
		if inner := d.ChildByFieldName("declarator"); inner != nil {
			d = inner
		}
	}
	// most vexing parse（T x(Y(a));）：声明器是函数形态，但实为变量构造，
	// 完整声明类型只取基类型，不含 "(Y(a))" 初始化器文本。
	if _, _, vexing := helper.VexingInit(d, src); vexing {
		return base
	}
	nn := declaratorNameNode(d)
	if nn == nil {
		return base
	}
	start, end := d.StartByte(), d.EndByte()
	if start < 0 || end < start || end > len(src) {
		return base
	}
	ns, ne := nn.StartByte(), nn.EndByte()
	if ns < start || ne > end || ns > ne {
		return base
	}
	// 类外定义 `T S::x = ...` 的声明器含限定作用域 `S::`，它不是类型的一部分：
	// 只保留限定名之前的指针/引用限定符与名称之后的数组/参数列表。
	prefixEnd := ns
	if q := qualifiedDeclaratorNode(d, nn); q != nil {
		qs, qe := q.StartByte(), q.EndByte()
		// 限定名节点必须落在声明器内，且不晚于名称；否则忽略（多树遍历下
		// 节点可能来自不同语法树，父链回溯会命中无关节点）。
		if qs >= start && qe <= end && qs <= ns {
			prefixEnd = qs
		}
	}
	if prefixEnd < start || prefixEnd > end {
		return base
	}
	// 去掉声明器中的变量名，保留指针/引用/数组/参数列表等限定符。
	cleaned := strings.TrimSpace(string(src[start:prefixEnd]) + string(src[ne:end]))
	if cleaned == "" {
		return base
	}
	if strings.HasPrefix(cleaned, "(") {
		// 函数指针：`void` + `(*)(int)`。
		return strings.TrimSpace(base + " " + cleaned)
	}
	return strings.TrimSpace(base + cleaned)
}

// qualifiedDeclaratorNode 返回声明器内包裹被声明名的 qualified_identifier 节点
// （`S::x` / `Box<int>::x`），用于在完整声明类型中剔除限定作用域。
func qualifiedDeclaratorNode(d, nameNode coreast.Node) coreast.Node {
	if d != nil && d.Kind() == "qualified_identifier" && !isMemberPointerQualified(d) {
		return d
	}
	for n := nameNode.Parent(); n != nil && !n.Equal(d); n = n.Parent() {
		if n.Kind() == "qualified_identifier" && !isMemberPointerQualified(n) {
			// 只接受声明器内部的限定名；父链回溯若越过 d（多树节点身份不一致）
			// 可能命中声明器之外的节点，必须丢弃。
			if d != nil && (n.StartByte() < d.StartByte() || n.EndByte() > d.EndByte()) {
				return nil
			}
			return n
		}
	}
	return nil
}

// isMemberPointerQualified 判定 qualified_identifier 是否为成员指针形态
// （`Svc::*pm`：name 是 pointer_type_declarator）。此时 `Svc::` 属于类型
// （`int (Svc::*)(void)`），不是被声明名的限定作用域，不能从 decl_type 中剔除。
func isMemberPointerQualified(q coreast.Node) bool {
	n := q.ChildByFieldName("name")
	return n != nil && n.Kind() == "pointer_type_declarator"
}

// returnDeclTypeText 构造函数/方法的完整返回类型：基类型 + 声明器中位于函数名之外的
// 指针/引用限定符（含 cv）。例：`Operated& operator+=` -> "Operated&"、
// `const char* f()` -> "const char*"、`S&& f()` -> "S&&"。
// 转换运算符无 type 字段，目标类型与限定符在 operator_cast 内。
func returnDeclTypeText(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	decl := node.ChildByFieldName("declarator")
	// 尾置返回类型（auto f() -> T）：语义返回类型是 `->` 后的类型，而非占位符 auto。
	if tr := trailingReturnTypeText(decl, src); tr != "" {
		return tr
	}
	if oc := findOperatorCast(decl); oc != nil {
		base := ""
		if t := oc.ChildByFieldName("type"); t != nil {
			base = normalizeTypeText(helper.GetNodeContent(t, src))
		}
		return joinReturnQualifiers(base, oc, src)
	}
	return joinReturnQualifiers(declaredBaseType(node, src), decl, src)
}

// trailingReturnTypeText 提取尾置返回类型（`auto f() -> T` 中的 T）。
// 无尾置返回类型时返回空串。
func trailingReturnTypeText(decl coreast.Node, src []byte) string {
	return trailingReturnTypeOfDeclarator(findFunctionDeclarator(decl), src)
}

// trailingReturnTypeOfDeclarator 从函数声明符提取尾置返回类型。
func trailingReturnTypeOfDeclarator(fd coreast.Node, src []byte) string {
	if fd == nil {
		return ""
	}
	for i := 0; i < fd.NamedChildCount(); i++ {
		ch := fd.NamedChild(i)
		if ch.Kind() != "trailing_return_type" {
			continue
		}
		if td := ch.ChildByFieldName("type"); td != nil {
			return normalizeTypeText(helper.GetNodeContent(td, src))
		}
		for j := 0; j < ch.NamedChildCount(); j++ {
			if td := ch.NamedChild(j); td.Kind() == "type_descriptor" {
				return normalizeTypeText(helper.GetNodeContent(td, src))
			}
		}
	}
	return ""
}

// joinReturnQualifiers 沿声明器链收集位于函数声明器之外的指针/引用限定符文本。
func joinReturnQualifiers(base string, decl coreast.Node, src []byte) string {
	var prefix strings.Builder
	for cur := decl; cur != nil; {
		switch cur.Kind() {
		case "function_declarator", "abstract_function_declarator":
			cur = nil
		case "pointer_declarator", "reference_declarator",
			"abstract_pointer_declarator", "abstract_reference_declarator":
			inner := returnDeclaratorInner(cur)
			if inner == nil {
				cur = nil
				continue
			}
			prefix.WriteString(returnQualifierText(string(src[cur.StartByte():inner.StartByte()])))
			cur = inner
		case "operator_cast":
			cur = returnDeclaratorInner(cur)
		case "attributed_declarator", "init_declarator":
			cur = innerDeclarator(cur)
		default:
			cur = nil
		}
	}
	return normalizeTypeText(base + prefix.String())
}

// returnQualifierText 从声明器间隙提取指针/引用与 cv 限定符。
// 归一化会把宏调用括号等字节置空，但 Collector 读的是原始源码，间隙里可能
// 残留 `)` 等非类型字符（如 `CJSON_PUBLIC(const char*)` 归一化后间隙为 `*) `）。
// 只保留语义 token（* / & / const / volatile），避免污染完整返回类型。
func returnQualifierText(s string) string {
	var toks []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '*' || c == '&':
			toks = append(toks, string(c))
			i++
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			j := i
			for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
				j++
			}
			if w := s[i:j]; w == "const" || w == "volatile" {
				toks = append(toks, w)
			}
			i = j
		default:
			i++
		}
	}
	return strings.Join(toks, " ")
}

// returnDeclaratorInner 取声明器的内层声明器，兼容 abstract_*_declarator 与 operator_cast。
func returnDeclaratorInner(d coreast.Node) coreast.Node {
	if d == nil {
		return nil
	}
	if x := d.ChildByFieldName("declarator"); x != nil {
		return x
	}
	for i := 0; i < d.NamedChildCount(); i++ {
		switch ch := d.NamedChild(i); ch.Kind() {
		case "function_declarator", "abstract_function_declarator",
			"pointer_declarator", "reference_declarator",
			"abstract_pointer_declarator", "abstract_reference_declarator",
			"parenthesized_declarator", "array_declarator", "attributed_declarator":
			return ch
		}
	}
	return nil
}

// declaredBaseType 返回声明节点的类型说明符文本，前置 cv 限定符（const/volatile）。
func declaredBaseType(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	base := ""
	if t := node.ChildByFieldName("type"); t != nil {
		base = normalizeTypeText(helper.GetNodeContent(t, src))
	}
	var quals []string
	for i := 0; i < node.ChildCount(); i++ {
		if ch := node.Child(i); ch.Kind() == "type_qualifier" {
			q := strings.TrimSpace(ch.Utf8Text(src))
			// constexpr/consteval/constinit 是声明说明符而非类型限定符，
			// tree-sitter 将其归入 type_qualifier，不能进入类型文本。
			if q == "" || isNonTypeQualifier(q) {
				continue
			}
			quals = append(quals, q)
		}
	}
	if len(quals) > 0 {
		base = strings.Join(quals, " ") + " " + base
	}
	return strings.TrimSpace(base)
}

// isNonTypeQualifier 判定 tree-sitter 归入 type_qualifier 但语义上不属于类型的说明符。
func isNonTypeQualifier(q string) bool {
	switch q {
	case "constexpr", "consteval", "constinit":
		return true
	}
	return false
}

// findDeclaratorByName 在声明节点中查找名称匹配的声明器（多声明器场景）。
func findDeclaratorByName(node coreast.Node, name string, src []byte) coreast.Node {
	for _, d := range collectDeclarators(node) {
		if nn := declaratorNameNode(d); nn != nil &&
			strings.TrimSpace(nn.Utf8Text(src)) == name {
			return d
		}
	}
	return nil
}

// declaratorNameNode 沿声明器链找到被声明实体自身的名称节点。
func declaratorNameNode(d coreast.Node) coreast.Node {
	for d != nil {
		switch d.Kind() {
		case "identifier", "field_identifier", "operator_name", "destructor_name", "type_identifier":
			return d
		case "qualified_identifier":
			d = d.ChildByFieldName("name")
		case "function_declarator":
			d = d.ChildByFieldName("declarator")
		case "pointer_declarator", "reference_declarator", "init_declarator",
			"array_declarator", "attributed_declarator", "pointer_type_declarator":
			d = innerDeclarator(d)
		case "parenthesized_declarator":
			if d.NamedChildCount() == 0 {
				return nil
			}
			d = d.NamedChild(0)
		case "variadic_declarator":
			if d.NamedChildCount() == 0 {
				return nil
			}
			d = d.NamedChild(0)
		default:
			return nil
		}
	}
	return nil
}

// hasInitializer 判断声明节点是否含初始化器（`int x = 0;`）。
func hasInitializer(node coreast.Node) bool {
	for _, d := range collectDeclarators(node) {
		if d.Kind() == "init_declarator" {
			return true
		}
	}
	return false
}

func (c *Collector) enrichField(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	if t := node.ChildByFieldName("type"); t != nil {
		raw := normalizeTypeText(helper.GetNodeContent(t, src))
		mores[constants.FieldRawType] = raw
		if args := helper.TemplateArgs(raw); len(args) > 0 {
			mores[constants.TemplateArgs] = args
		}
	}
	if dt := declTypeText(node, elem.Name, src); dt != "" {
		mores[constants.FieldDeclType] = dt
		if helper.IsFunctionPointerDeclType(dt) {
			mores[constants.FieldIsFunctionPointer] = true
			if sig := helper.FunctionPointerSignature(dt); sig != "" {
				mores[constants.FieldSignature] = sig
			}
		}
	}
	static, _, isConst := scanStorage(node, src)
	if static {
		mores[constants.FieldIsStatic] = true
	}
	if isConst {
		mores[constants.FieldIsConst] = true
	}
}

func (c *Collector) enrichStruct(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	if node.Kind() == "union_specifier" {
		mores[constants.StructIsUnion] = true
	}
	if node.ChildByFieldName("body") == nil {
		mores[constants.StructIsDeclaration] = true
		mores[constants.IsDeclaration] = true
	}
	// struct 同样可继承（struct D : public B），基类记录规则与 class 一致。
	supers, specs := collectBaseClasses(node, src)
	if len(supers) > 0 {
		mores[constants.ClassSuperClass] = supers
	}
	if len(specs) > 0 {
		mores[constants.ClassBaseSpec] = specs
	}
	if hasVirtualSpecifier(node, src, "final") {
		mores[constants.ClassIsFinal] = true
	}
}

func (c *Collector) enrichClass(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	if node.ChildByFieldName("body") == nil {
		mores[constants.ClassIsDeclaration] = true
		mores[constants.IsDeclaration] = true
	}
	supers, specs := collectBaseClasses(node, src)
	if len(supers) > 0 {
		mores[constants.ClassSuperClass] = supers
	}
	if len(specs) > 0 {
		mores[constants.ClassBaseSpec] = specs
	}
	if hasVirtualSpecifier(node, src, "final") {
		mores[constants.ClassIsFinal] = true
	}
}

// collectBaseClasses 提取 base_class_clause 中的基类名与基类声明原文。
// 基类名保留原文（可能相对当前命名空间），由 Extractor 结合全局上下文解析；
// 基类声明原文按逗号分隔，保留 access/virtual（如 "virtual public BaseA"）。
func collectBaseClasses(node coreast.Node, src []byte) (names, specs []string) {
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch.Kind() != "base_class_clause" {
			continue
		}
		var parts []string
		flush := func() {
			if len(parts) == 0 {
				return
			}
			if spec := normalizeTypeText(strings.Join(parts, " ")); spec != "" {
				specs = append(specs, spec)
			}
			parts = nil
		}
		for j := 0; j < ch.ChildCount(); j++ {
			b := ch.Child(j)
			switch b.Kind() {
			case ",":
				flush()
			case ":":
				// 冒号不是基类声明的一部分。
			case "qualified_identifier", "type_identifier", "template_type":
				names = append(names, normalizeTypeText(helper.GetNodeContent(b, src)))
				parts = append(parts, strings.TrimSpace(helper.GetNodeContent(b, src)))
			default:
				parts = append(parts, strings.TrimSpace(helper.GetNodeContent(b, src)))
			}
		}
		flush()
	}
	return names, specs
}

// hasVirtualSpecifier 判定类声明是否带指定 virtual_specifier（如类级 final）。
func hasVirtualSpecifier(node coreast.Node, src []byte, want string) bool {
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() == "virtual_specifier" && strings.TrimSpace(helper.GetNodeContent(ch, src)) == want {
			return true
		}
	}
	return false
}

// enrichLambda 记录 lambda 的捕获方式、mutable / generic / variadic 形态。
func (c *Collector) enrichLambda(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	// 捕获列表：取 [ ... ] 内原文按逗号切分。
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch.Kind() != "lambda_capture_specifier" {
			continue
		}
		inner := strings.TrimSpace(helper.GetNodeContent(ch, src))
		inner = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(inner, "["), "]"))
		var caps []string
		for _, part := range strings.Split(inner, ",") {
			if p := strings.TrimSpace(part); p != "" {
				caps = append(caps, p)
			}
		}
		if len(caps) > 0 {
			mores[constants.LambdaCaptures] = caps
			for _, p := range caps {
				switch p {
				case "=":
					mores[constants.LambdaCaptureDefault] = "value"
				case "&":
					mores[constants.LambdaCaptureDefault] = "reference"
				}
			}
		}
		break
	}

	fd := findLambdaDeclarator(node)
	// 尾置返回类型（[](...) -> T）：供 auto 变量从 lambda 调用推导静态类型。
	if tr := trailingReturnTypeOfDeclarator(fd, src); tr != "" {
		mores[constants.FunctionReturnType] = tr
	}
	if hasChildKindText(node, "type_qualifier", "mutable", src) ||
		hasChildKindText(fd, "type_qualifier", "mutable", src) {
		mores[constants.LambdaIsMutable] = true
	}
	if fd == nil {
		return
	}
	pNode := fd.ChildByFieldName("parameters")
	if pNode == nil {
		return
	}
	generic, variadic := false, hasVariadicToken(pNode)
	for i := 0; i < pNode.NamedChildCount(); i++ {
		p := pNode.NamedChild(i)
		if p.Kind() == "variadic_parameter_declaration" {
			variadic = true
		}
		if strings.HasPrefix(paramTypeText(p, src, false), "auto") {
			generic = true
		}
	}
	if generic {
		mores[constants.LambdaIsGeneric] = true
	}
	if variadic {
		mores[constants.LambdaIsVariadic] = true
	}
}

// findLambdaDeclarator 返回 lambda 的函数声明符（abstract_function_declarator 或 function_declarator）。
func findLambdaDeclarator(node coreast.Node) coreast.Node {
	if node == nil {
		return nil
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		switch ch := node.NamedChild(i); ch.Kind() {
		case "abstract_function_declarator", "function_declarator":
			return ch
		}
	}
	return nil
}

// hasChildKindText 判定节点的直接子节点中是否存在指定 kind 且文本匹配的节点。
func hasChildKindText(node coreast.Node, kind, want string, src []byte) bool {
	if node == nil {
		return false
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() == kind && strings.TrimSpace(helper.GetNodeContent(ch, src)) == want {
			return true
		}
	}
	return false
}

// linkLambdaInitializer 记录「变量初始化为 lambda」的关联 Lambda QN，
// 使 `auto f = [](){...}; f();` 的调用能解析到 Lambda 元素。
func (c *Collector) linkLambdaInitializer(elem *model.CodeElement, entry *core.DefinitionEntry, fCtx core.FileContext, src []byte) {
	node := entry.Node
	if node == nil {
		return
	}
	var lam coreast.Node
	switch node.Kind() {
	case "declaration":
		// 定位该变量对应的声明器，取其 value 是否为 lambda_expression。
		for _, d := range collectDeclarators(node) {
			name, _ := declaratorFullName(d, src)
			if name != elem.Name {
				continue
			}
			if d.Kind() == "init_declarator" {
				if v := d.ChildByFieldName("value"); v != nil && v.Kind() == "lambda_expression" {
					lam = v
				}
			}
			break
		}
	case "field_declaration":
		for _, d := range collectDeclarators(node) {
			name, _ := declaratorFullName(d, src)
			if name != elem.Name {
				continue
			}
			if v := node.ChildByFieldName("default_value"); v != nil && v.Kind() == "lambda_expression" {
				lam = v
			}
			if lam == nil {
				for i := 0; i < node.NamedChildCount(); i++ {
					if ch := node.NamedChild(i); ch.Kind() == "lambda_expression" {
						lam = ch
						break
					}
				}
			}
			break
		}
	}
	if lam == nil {
		return
	}
	key := constants.VariableLambdaQN
	if elem.Kind == model.Field {
		key = constants.FieldLambdaQN
	}
	// 在已收集定义中找位置匹配的 Lambda 元素。
	for _, def := range fCtx.Definitions() {
		if def.Element.Kind != model.Lambda || def.Node == nil {
			continue
		}
		if def.Node.StartByte() == lam.StartByte() && def.Node.EndByte() == lam.EndByte() {
			elem.GetMores()[key] = def.Element.QualifiedName
			return
		}
	}
}

// markTemplateMeta 记录模板特化/实例化元数据：
//   - cpp.template.specializations：主模板元素上聚合其全部特化声明原文
//     （Box 记 ["Box<int>", "Box<T*>"]）
//   - cpp.template.is_specialization：特化声明及其成员标记为来自特化
//   - cpp.template.specialization_args：特化成员的所属特化实参
//     （Box<int> 的成员记 ["int"]、Box<T*> 记 ["T*"]）
//
// QN 仍剥离实参（特化并入主模板元素），故特化声明元素本身会被同 QN 去重；
// 其元数据聚合到已存在的主模板元素上，成员元数据随 specArgs 向下传递。
func markTemplateMeta(elem *model.CodeElement, node coreast.Node, src []byte, tmplParams string, specArgs []string, fCtx core.FileContext) {
	if elem == nil || node == nil {
		return
	}
	mores := elem.GetMores()

	// 本节点即特化声明：把原文聚合到同 QN 的存活元素（主模板）上。
	if name := templateDeclName(node, src); name != "" {
		if args := helper.TemplateArgs(name); len(args) > 0 {
			mores[constants.TemplateIsSpecialization] = true
			mores[constants.TemplateSpecializationArgs] = args
			if fCtx != nil {
				if existing, ok := fCtx.FindByQualifiedName(elem.QualifiedName); ok &&
					existing.Element != nil && existing.Element != elem &&
					existing.Element.Kind == elem.Kind {
					appendTemplateSpecialization(existing.Element, name)
				}
			}
		}
	}

	// 特化声明自身/其成员：标记来源并记录所属特化实参。
	if specArgs != nil {
		mores[constants.TemplateIsSpecialization] = true
		if len(specArgs) > 0 {
			mores[constants.TemplateSpecializationArgs] = specArgs
		}
	}
}

// specializationArgsOf 取模板声明内层声明的模板实参（Box<int> -> ["int"]）；
// 非特化声明返回 nil。
func specializationArgsOf(node coreast.Node, src []byte) []string {
	if node == nil {
		return nil
	}
	args := helper.TemplateArgs(templateDeclName(node, src))
	if len(args) == 0 {
		return nil
	}
	return args
}

// appendTemplateSpecialization 把特化声明原文追加到主模板元素的聚合列表（去重）。
func appendTemplateSpecialization(elem *model.CodeElement, name string) {
	mores := elem.GetMores()
	var list []string
	if v, ok := mores[constants.TemplateSpecializations].([]string); ok {
		list = v
	}
	for _, s := range list {
		if s == name {
			return
		}
	}
	mores[constants.TemplateSpecializations] = append(list, name)
}

// templateDeclName 取声明实体的原始名称文本（可能含模板实参）。
func templateDeclName(node coreast.Node, src []byte) string {
	switch node.Kind() {
	case "class_specifier", "struct_specifier", "union_specifier", "enum_specifier":
		if n := node.ChildByFieldName("name"); n != nil {
			return helper.GetNodeContent(n, src)
		}
	case "function_definition", "declaration":
		decl := node.ChildByFieldName("declarator")
		if decl == nil {
			return ""
		}
		// 显式特化的函数名是 template_function 节点（identity<int>）。
		if decl.Kind() == "template_function" {
			return helper.GetNodeContent(decl, src)
		}
		if d := findFunctionDeclarator(decl); d != nil {
			if inner := d.ChildByFieldName("declarator"); inner != nil {
				return helper.GetNodeContent(inner, src)
			}
		}
	}
	return ""
}

// enrichType 记录 typedef/using 别名的底层类型（供 Binder 解析别名链）。
func (c *Collector) enrichType(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	switch node.Kind() {
	case "type_definition":
		if t := node.ChildByFieldName("type"); t != nil {
			underlying := normalizeTypeText(helper.GetNodeContent(t, src))
			// 多声明器时各别名的指针/数组修饰不同：typedef int TI, *PTI;
			for _, d := range collectDeclarators(node) {
				name, _ := declaratorFullName(d, src)
				if name != elem.Name {
					continue
				}
				// 函数指针别名需要保留完整形态：typedef void (*cb_t)(int)
				// 的底层是 `void (*)(int)`，不能退化为 `void`。
				if findFunctionDeclarator(d) != nil {
					underlying = declTypeText(node, elem.Name, src)
				} else {
					underlying += declaratorTypeSuffix(d)
				}
				break
			}
			mores[constants.TypeUnderlying] = underlying
		}
	case "alias_declaration":
		if t := node.ChildByFieldName("type"); t != nil {
			raw := helper.GetNodeContent(t, src)
			// type_descriptor 的文本含内部类型，直接使用即可。
			mores[constants.TypeUnderlying] = normalizeTypeText(raw)
		}
	case "concept_definition":
		// 约束表达式（`= ` 之后到 `;` 之前）记入 underlying，供展示/审计。
		if v := node.ChildByFieldName("value"); v != nil {
			mores[constants.TypeUnderlying] = normalizeTypeText(helper.GetNodeContent(v, src))
		} else {
			for i := 0; i < node.NamedChildCount(); i++ {
				ch := node.NamedChild(i)
				if ch == nil || ch.Kind() == "identifier" {
					continue
				}
				mores[constants.TypeUnderlying] = normalizeTypeText(helper.GetNodeContent(ch, src))
				break
			}
		}
	}
}

func (c *Collector) enrichEnum(elem *model.CodeElement, node coreast.Node, src []byte) {
	text := node.Utf8Text(src)
	if strings.Contains(text, "enum class") || strings.Contains(text, "enum struct") {
		elem.GetMores()[constants.EnumIsScoped] = true
	}
	// 底层类型（enum E : int）：`:` 之后的类型说明符。
	if u := enumUnderlyingType(node, src); u != "" {
		elem.GetMores()[constants.EnumUnderlying] = u
	}
	// 前向声明（enum Tagged;）无 body，无枚举常量。
	if node.ChildByFieldName("body") == nil {
		elem.GetMores()[constants.IsDeclaration] = true
		elem.GetMores()[constants.EnumIsDeclaration] = true
	}
}

// enumUnderlyingType 提取 enum_specifier 中 `:` 之后的底层类型文本（无则空）。
func enumUnderlyingType(node coreast.Node, src []byte) string {
	seenColon := false
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() == ":" {
			seenColon = true
			continue
		}
		if !seenColon {
			continue
		}
		switch ch.Kind() {
		case "sized_type_specifier", "primitive_type", "type_identifier", "qualified_identifier":
			return normalizeTypeText(helper.GetNodeContent(ch, src))
		case "enumerator_list":
			return ""
		}
	}
	return ""
}

// enumConstantValue 提取枚举常量的显式值表达式原文（`=` 之后，无则空）。
func enumConstantValue(node coreast.Node, src []byte) string {
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() != "=" {
			continue
		}
		start, end := ch.EndByte(), node.EndByte()
		if start < 0 || end > len(src) || start >= end {
			return ""
		}
		return strings.TrimSpace(string(src[start:end]))
	}
	return ""
}

// countEffectiveLOC 计算有效代码行数（排除空行与纯注释行）。
// 简化处理：不处理块注释内的代码行，与 Java 版语义对齐（Java 版移除块注释后再统计）。
func countEffectiveLOC(src []byte) int {
	text := string(src)
	// 移除块注释。
	for {
		start := strings.Index(text, "/*")
		if start < 0 {
			break
		}
		end := strings.Index(text[start+2:], "*/")
		if end < 0 {
			text = text[:start]
			break
		}
		text = text[:start] + text[start+2+end+2:]
	}
	loc := 0
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "//") {
			loc++
		}
	}
	return loc
}

// scanStorage 提取 static/extern/const 标记。
func scanStorage(node coreast.Node, src []byte) (static, extern, isConst bool) {
	if node == nil {
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		switch ch.Kind() {
		case "storage_class_specifier":
			switch strings.TrimSpace(ch.Utf8Text(src)) {
			case "static":
				static = true
			case "extern":
				extern = true
			}
		case "type_qualifier":
			if strings.TrimSpace(ch.Utf8Text(src)) == "const" {
				isConst = true
			}
		}
	}
	return
}

// isGlobalDeclaration 判定 declaration 是否为全局变量（顶层或 namespace 内）。
// declaration_list（namespace/extern "C" 的体）与 linkage_specification 不改变作用域，
// 需继续上溯；否则 `extern "C" { int v; }` 内的全局变量会被误判为非全局。
func isGlobalDeclaration(node coreast.Node) bool {
	for curr := node.Parent(); curr != nil; curr = curr.Parent() {
		switch curr.Kind() {
		case "translation_unit", "namespace_definition":
			return true
		case "declaration_list", "linkage_specification":
			continue
		default:
			return false
		}
	}
	return false
}

// linkageOf 返回元素最近外层链接规范（extern "C" -> "C"）；无则空。
func linkageOf(node coreast.Node, src []byte) string {
	for anc := node.Parent(); anc != nil; anc = anc.Parent() {
		if anc.Kind() != "linkage_specification" {
			continue
		}
		for i := 0; i < anc.NamedChildCount(); i++ {
			ch := anc.NamedChild(i)
			if ch != nil && ch.Kind() == "string_literal" {
				return strings.Trim(helper.GetNodeContent(ch, src), `"`)
			}
		}
		return ""
	}
	return ""
}

// visibilityOf 返回成员所在的访问级别（最近的前置 access_specifier）。
func visibilityOf(node coreast.Node, src []byte) string {
	p := node.Parent()
	if p == nil || p.Kind() != "field_declaration_list" {
		return ""
	}
	vis := ""
	for i := 0; i < p.ChildCount(); i++ {
		ch := p.Child(i)
		if ch.Kind() == "access_specifier" {
			vis = strings.TrimSpace(ch.Utf8Text(src))
			continue
		}
		if ch.Equal(node) {
			return vis
		}
	}
	return vis
}

// collectNamespaces 汇总文件内出现的命名空间（含嵌套前缀）。
func (c *Collector) collectNamespaces(fCtx core.FileContext) {
	seen := make(map[string]bool)
	var out []string
	for _, entry := range fCtx.Definitions() {
		if entry.Element.Kind != model.Namespace {
			continue
		}
		parts := helper.SplitQN(entry.Element.QualifiedName)
		var cur []string
		for _, p := range parts {
			cur = append(cur, p)
			full := strings.Join(cur, helper.QNSep)
			if !seen[full] {
				seen[full] = true
				out = append(out, full)
			}
		}
	}
	if len(out) > 0 {
		if nfc, ok := fCtx.(cppctx.NamespaceAware); ok {
			nfc.SetNamespaces(out)
		}
	}
}

// =============================================================================
// 分支回补的区间遍历（AltSpans）
// =============================================================================

// altNodeKey 用于跨补充树去重：同一字节区间 + 节点类型只收集一次。
type altNodeKey struct {
	start, end int
	kind       string
}

// scopeSpan 描述一个作用域元素（namespace/class/function 等）的字节区间与 QN。
type scopeSpan struct {
	start, end int
	qn         string
	tmplParams string
	specArgs   []string
}

// scopeIndex 由主树已收集的作用域元素构建，用于给补充树的区间节点恢复父级 QN。
type scopeIndex struct {
	spans []scopeSpan
}

func buildScopeIndex(fCtx core.FileContext, content []byte) *scopeIndex {
	lineStarts := lineStartOffsets(content)
	idx := &scopeIndex{}
	for _, def := range fCtx.Definitions() {
		el := def.Element
		if el == nil || el.Location == nil {
			continue
		}
		switch el.Kind {
		case model.Namespace, model.Class, model.Struct, model.Function, model.Method, model.Lambda, model.Enum:
		default:
			continue
		}
		s := offsetOf(lineStarts, el.Location.StartLine, el.Location.StartColumn)
		e := offsetOf(lineStarts, el.Location.EndLine, el.Location.EndColumn)
		if s < 0 || e < s {
			continue
		}
		mores := el.GetMores()
		sp := scopeSpan{start: s, end: e, qn: el.QualifiedName}
		if v, ok := mores[constants.TemplateParams].(string); ok {
			sp.tmplParams = v
		}
		if v, ok := mores[constants.TemplateSpecializationArgs].([]string); ok {
			sp.specArgs = v
		}
		idx.spans = append(idx.spans, sp)
	}
	return idx
}

// at 返回包含 offset 的最内层作用域及其模板上下文。
func (idx *scopeIndex) at(offset int) (qn, tmplParams string, specArgs []string) {
	best := -1
	bestSize := int(^uint(0) >> 1)
	for i, sp := range idx.spans {
		if offset < sp.start || offset >= sp.end {
			continue
		}
		if size := sp.end - sp.start; size < bestSize {
			best, bestSize = i, size
		}
	}
	if best < 0 {
		return "", "", nil
	}
	sp := idx.spans[best]
	return sp.qn, sp.tmplParams, sp.specArgs
}

func lineStartOffsets(src []byte) []int {
	starts := make([]int, 1, 1024)
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func offsetOf(lineStarts []int, line, col int) int {
	if line <= 0 || line > len(lineStarts) || col <= 0 {
		return -1
	}
	return lineStarts[line-1] + col - 1
}

// collectSpanned 遍历补充树：仅处理完全落在 spans 内的节点。
// 跨区间的祖先只向下递归；进入区间后从主树作用域索引恢复父级 QN。
func (c *Collector) collectSpanned(node coreast.Node, spans [][2]int, fCtx core.FileContext, scopeIdx *scopeIndex, seen map[altNodeKey]bool, depth int) {
	if depth > maxASTDepth {
		return
	}
	if node == nil || !overlapsSpans(node, spans) {
		return
	}
	if containedInSpans(node, spans) {
		key := altNodeKey{start: node.StartByte(), end: node.EndByte(), kind: node.Kind()}
		if seen[key] {
			return
		}
		seen[key] = true
		qn, tmpl, spec := scopeIdx.at(node.StartByte())
		c.collectBasicDefinitions(node, fCtx, qn, tmpl, spec, make(map[string]int), depth)
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		c.collectSpanned(node.Child(i), spans, fCtx, scopeIdx, seen, depth+1)
	}
}

func overlapsSpans(node coreast.Node, spans [][2]int) bool {
	s, e := node.StartByte(), node.EndByte()
	for _, sp := range spans {
		if s < sp[1] && e > sp[0] {
			return true
		}
	}
	return false
}

func containedInSpans(node coreast.Node, spans [][2]int) bool {
	s, e := node.StartByte(), node.EndByte()
	for _, sp := range spans {
		if s >= sp[0] && e <= sp[1] {
			return true
		}
	}
	return false
}

// altSpansUnsafe 判断补充树剪枝是否会破坏块编号：
// 若某个 span 位于函数体/控制流块内，且该块未被 span 完全覆盖，
// 则块编号依赖整树遍历顺序，必须退回整树遍历。
func altSpansUnsafe(root coreast.Node, spans [][2]int) bool {
	for _, sp := range spans {
		node := deepestContaining(root, sp[0])
		for n := node; n != nil; n = n.Parent() {
			if isBlockLikeKind(n.Kind()) && !containedInSpans(n, spans) {
				return true
			}
		}
	}
	return false
}

// deepestContaining 返回包含 offset 的最深节点。
func deepestContaining(root coreast.Node, offset int) coreast.Node {
	node := root
	for node != nil {
		var next coreast.Node
		for i := 0; i < node.ChildCount(); i++ {
			ch := node.Child(i)
			if ch != nil && ch.StartByte() <= offset && offset < ch.EndByte() {
				next = ch
				break
			}
		}
		if next == nil {
			return node
		}
		node = next
	}
	return nil
}

// isBlockLikeKind 判断节点是否引入块/控制流作用域（其 QN 依赖遍历顺序）。
func isBlockLikeKind(kind string) bool {
	switch kind {
	case "compound_statement", "if_statement", "for_statement", "while_statement",
		"do_statement", "switch_statement", "try_statement", "catch_clause",
		"for_range_loop", "lambda_expression":
		return true
	}
	return false
}
