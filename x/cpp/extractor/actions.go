package extractor

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	relenricher "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/enricher/rel"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/symbol_resolver"
)

const maxASTDepth = 512

// actionCtx 描述一次动作提取的上下文。
type actionCtx struct {
	resolver *symbol_resolver.SymbolResolver
	fCtx     core.FileContext
	gc       core.GlobalContext
	rels     []*model.DependencyRelation
	// seen 动作节点去重键。投影等长 → 同一处源码在多棵树中字节坐标相同，
	// 按 (RelType, StartByte, EndByte) 去重即可避免重复关系。
	seen map[actionKey]bool
	// deadRegions #if 0 死区（按 Start 升序），死区内的动作不产关系。
	deadRegions []preproc.Region
	// sources / scopes 是按文件预构建的区间索引，避免每个动作节点重复扫描全部定义。
	sources []spanEntry
	scopes  []spanEntry
	// rel 负责把动作关系骨架的元数据写入 Mores。
	rel *relenricher.Enricher
}

// resolveTypeAt 按使用位置解析类型（动作上下文版本）。
func (ac *actionCtx) resolveTypeAt(node coreast.Node, symbol string) *model.CodeElement {
	return ac.resolver.ResolveTypeAt(ac.gc, ac.fCtx, node, symbol, model.Class)
}

// spanEntry 是定义元素的字节区间索引项。
type spanEntry struct {
	start, end int
	elem       *model.CodeElement
}

// actionKey 动作节点去重键。
type actionKey struct {
	relType   model.DependencyType
	startByte int
	endByte   int
}

// extractActions 遍历全部语法树提取动作关系。
//
// 投影树只覆盖每组一个分支；原始树（保留 preproc_* 节点）与分支回补树补足
// 其余分支。三棵树共享字节坐标，按 actionKey 去重。
func (e *Extractor) extractActions(fCtx core.FileContext, gc core.GlobalContext) []*model.DependencyRelation {
	ac := &actionCtx{
		resolver: e.resolver,
		fCtx:     fCtx,
		gc:       gc,
		seen:     make(map[actionKey]bool),
		rel:      relenricher.New(),
	}
	ac.sources, ac.scopes = buildSpanIndexes(fCtx)

	roots := []coreast.Node{fCtx.Root()}
	var alts []coreast.Node
	var altSpans [][][2]int
	if ar, ok := fCtx.(interface{ ActionRoots() cppctx.ActionRoots }); ok {
		r := ar.ActionRoots()
		if r.Primary != nil {
			roots = []coreast.Node{r.Primary}
		}
		if r.Raw != nil {
			roots = append(roots, r.Raw)
		}
		alts = r.Alts
		altSpans = r.AltSpans
		ac.deadRegions = r.Dead
	}

	for _, root := range roots {
		ac.walk(root, 0)
	}
	// 补充树只需遍历其相对主树新增可见的分支体区间，避免全树重复解析。
	for i, root := range alts {
		var spans [][2]int
		if i < len(altSpans) {
			spans = altSpans[i]
		}
		ac.walkSpanned(root, spans, 0)
	}
	return ac.rels
}

// walkSpanned 遍历补充树：仅在 spans 覆盖的区间内解析动作。
// 完全落在区间内的节点才处理；跨越区间边界的祖先节点只递归不下发动作。
func (ac *actionCtx) walkSpanned(node coreast.Node, spans [][2]int, depth int) {
	if depth > maxASTDepth {
		return
	}
	if node == nil {
		return
	}
	if len(spans) == 0 {
		ac.walk(node, depth)
		return
	}
	if !overlapsSpans(node, spans) {
		return
	}
	if containedInSpans(node, spans) {
		ac.process(node)
	}
	for i := 0; i < node.ChildCount(); i++ {
		ac.walkSpanned(node.Child(i), spans, depth+1)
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

// inDeadZone 判断节点是否**完全**落在 #if 0 死区内。
// 与 Collector 同口径：错误恢复会产出跨区 ERROR 节点，只看起点会误判。
func (ac *actionCtx) inDeadZone(node coreast.Node) bool {
	if len(ac.deadRegions) == 0 {
		return false
	}
	start, end := node.StartByte(), node.EndByte()
	for _, r := range ac.deadRegions {
		if start < r.Start {
			break
		}
		if start >= r.Start && end <= r.End {
			return true
		}
	}
	return false
}

func (ac *actionCtx) walk(node coreast.Node, depth int) {
	if depth > maxASTDepth {
		return
	}
	if node == nil {
		return
	}
	ac.process(node)
	// 显式转换的模板实参是类型而非运行时表达式。tree-sitter 会把
	// `static_cast<void (A::*)(const string&)>` 里的成员函数指针类型
	// 解析成嵌套 call_expression（`void (A::*)`），若继续下钻会产出
	// 指向 `void`/`int` 等基本类型的幻影 CALL。
	skipTemplateArgs := node.Kind() == "template_function" && isCastCall(node, *ac.fCtx.SourceBytes())
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if skipTemplateArgs && ch != nil && ch.Kind() == "template_argument_list" {
			continue
		}
		ac.walk(ch, depth+1)
	}
}

// process 对单个节点提取动作关系（不递归）。
func (ac *actionCtx) process(node coreast.Node) {
	switch node.Kind() {
	case "call_expression":
		ac.handleCall(node)
	case "binary_expression":
		ac.handleBinaryOp(node)
	case "new_expression":
		ac.handleNew(node)
	case "cast_expression":
		ac.handleCast(node)
	case "assignment_expression":
		ac.handleAssign(node)
	case "init_declarator":
		ac.handleInit(node)
	case "declaration":
		ac.handleVexingInit(node)
	case "throw_statement":
		ac.handleThrow(node)
	case "field_initializer":
		ac.handleFieldInitializer(node)
	case "initializer_pair":
		ac.handleDesignatedInit(node)
	case "using_declaration":
		ac.handleUsingDecl(node)
	case "namespace_alias_definition":
		ac.handleNamespaceAlias(node)
	case "identifier":
		ac.handleUse(node)
	case "field_expression", "qualified_identifier":
		ac.handleUseComposite(node)
	}
}

func (ac *actionCtx) add(relType model.DependencyType, source, target *model.CodeElement, node coreast.Node, meta relenricher.Meta) {
	if source == nil || target == nil {
		return
	}
	// 全局变量初始化（int g = 0;）的发起者即变量自身，自赋值不产关系。
	// 例外：函数递归调用（fact 调 fact）是真实控制流边，需保留。
	if source.QualifiedName == target.QualifiedName && relType != model.Call {
		return
	}
	// #if 0 死区内的动作不产关系。
	if ac.inDeadZone(node) {
		return
	}
	// 多树遍历去重：同一处源码在多棵树中字节坐标相同，只保留首条。
	k := actionKey{relType: relType, startByte: node.StartByte(), endByte: node.EndByte()}
	if ac.seen[k] {
		return
	}
	ac.seen[k] = true
	rel := &model.DependencyRelation{
		Type:     relType,
		Source:   source,
		Target:   target,
		Location: helper.ExtractLocation(node, ac.fCtx.FilePath()),
	}
	ac.rel.Enrich(rel, meta)
	ac.rels = append(ac.rels, rel)
}

// handleCall 处理函数调用。
