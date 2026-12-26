package collector

import (
	"fmt"
	"path/filepath"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/enricher/ele"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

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
	enricher := ele.New(fCtx)
	end = tr.Sub("collect.enrich")
	enricher.Metadata()
	end()

	// Step 4: 汇总命名空间列表（C++ 多 namespace）
	// Step 5: 展示层字段（NamespaceQN / EnclosingQN / TypeQN）
	end = tr.Sub("collect.summary")
	enricher.Namespaces()
	enricher.Display()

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
