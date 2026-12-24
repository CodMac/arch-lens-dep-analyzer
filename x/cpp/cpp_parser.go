package cpp

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
	cppast "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treeSitterC "github.com/tree-sitter/tree-sitter-c/bindings/go"
	treeSitterCpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
)

// CppParserFactory 实现 core.ParserFactory，创建 C/C++ 语言解析器。
// 同时实现 core.ParsePreparer：在并行解析前预扫文件集，构建跨文件宏表。
type CppParserFactory struct{}

// Prepare 预扫文件集，构建 include 图与「文件 → 翻译单元可见宏表」。
// 产物只读，供各 Parser 并发查询。
func (f *CppParserFactory) Prepare(root string, files []string) (core.ParsePreparation, error) {
	return preproc.BuildMacroIndex(root, files), nil
}

// NewParser 创建一个 C/C++ parser 实例。
func (f *CppParserFactory) NewParser() core.Parser {
	return &cppParser{parser: sitter.NewParser()}
}

type cppParser struct {
	parser     *sitter.Parser
	macroIndex *preproc.MacroIndex
}

// SetParsePreparation 接收预扫产物（core.ParsePreparationConsumer）。
func (p *cppParser) SetParsePreparation(prep core.ParsePreparation) {
	if idx, ok := prep.(*preproc.MacroIndex); ok {
		p.macroIndex = idx
	}
}

// ParseFile 解析指定路径的 C/C++ 源文件。
func (p *cppParser) ParseFile(path string) (coreast.SourceFile, error) {
	content, err := profile.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return p.parseBytes(path, content, nil)
}

// ParseFileTraced 是 ParseFile 的计时版本（core.TracedParser）。
func (p *cppParser) ParseFileTraced(path string, tr *profile.Trace) (coreast.SourceFile, error) {
	readStart := time.Now()
	content, err := profile.ReadFile(path)
	tr.AddRead(time.Since(readStart))
	if err != nil {
		return nil, err
	}
	tr.SetBytes(int64(len(content)))
	return p.parseBytes(path, content, tr)
}

// parseBytes 解析源码字节内容。
// 按扩展名选择 grammar：
//   - .c / .h 纯 C 优先用 c grammar（cpp 是 C 超集，.h 默认 cpp 以兼容 C++ 头文件，
//     但纯 C 项目 .c 用 c grammar 可获得与源语言一致的 AST）
//   - .cpp/.hpp/.cc/.cxx 用 cpp grammar
func (p *cppParser) parseBytes(path string, content []byte, tr *profile.Trace) (coreast.SourceFile, error) {
	parses := 0
	defer func() { tr.SetParseCount(parses) }()

	// 换行归一化：避免 CRLF/LF 检出差异传导到 AST 文本与 Mores 原文。
	end := tr.Sub("parse.eol")
	content = core.NormalizeEOL(content)
	end()
	// 解析用源码：消除 tree-sitter C++ grammar 的「宏调用 + 换行 + <<」歧义，
	// 以及类外析构定义中析构名后的模板实参歧义。
	// 归一化只替换空白字节，等长，故字节偏移对原始 content 仍然有效。
	// 另置空多行宏定义体内的注释，避免 preproc_arg 在注释处提前结束、
	// 把宏体剩余部分解析成幻影声明。
	end = tr.Sub("parse.macro_norm")
	parseContent := preproc.NormalizeMacroComments(content)
	// #pragma 行置空：pragma 出现在函数参数/成员初始化列表中间时会让
	// tree-sitter 劈裂语法结构（如把构造函数体当成 namespace 结束）。
	parseContent = preproc.BlankPragmaLines(parseContent)
	// 裸宏调用/@指令行紧跟声明关键字时，tree-sitter 会把两者粘连误解析
	// （`namespace()`/`class()` 幻影、类型名进 ERROR）。等长置空装饰行，
	// 使真实声明被正确解析。对所有 grammar 生效（C 的 struct/enum 同理）。
	parseContent = normalizeDeclarationDecorators(parseContent)
	if usesCppGrammar(path) {
		parseContent = normalizeShiftCalls(parseContent)
		parseContent = normalizeDestructorTemplateArgs(parseContent)
	}
	end()
	lang := sitter.NewLanguage(languageForPath(path))
	if err := p.parser.SetLanguage(lang); err != nil {
		return nil, err
	}

	// 当前文件在自身翻译单元内可见的宏表（跨文件预扫产物）。
	// 宏跟随 TU（文件 + 传递 include），用于识别定义在其他头文件中的宏。
	var macros, global map[string]preproc.MacroInfo
	if p.macroIndex != nil {
		macros = p.macroIndex.ForFile(path)
		global = p.macroIndex.Global()
	}

	// 条件编译投影：把未选中的 #if 分支按字节置空格（等长），
	// 避免预处理分支劈裂语法结构导致 root-level ERROR。
	end = tr.Sub("parse.project")
	proj := preproc.ProjectWithOptions(parseContent, preproc.Options{
		Pass:         preproc.PassFirst,
		KeepIncludes: true,
		Macros:       macros,
		GlobalMacros: global,
	})
	end()

	// 两棵树使用同一份宏归一化口径：`struct GTEST_API_ Foo` 等类型注解宏不归一化
	// 会被解析成函数，产生错误元素。
	// 原始树用于：
	//   - 退化检测（替代 projDegraded 内部的二次解析）；
	//   - 语法未被条件编译劈裂时，tree-sitter 把 #if 解析为 preproc_* 节点并保留
	//     全部分支体，rawTree 即「全分支树」，供 Collector/Extractor 补齐。
	end = tr.Sub("parse.raw")
	rawSrc, rawAnns, rawSynth := preproc.NormalizeMacrosWithAnns(parseContent, macros, global)
	_ = rawAnns
	end()
	end = tr.Sub("parse.projected")
	projSrc, projAnns, projSynth := preproc.NormalizeMacrosWithAnns(proj.Source, macros, global)
	_ = projAnns
	end()
	// 合成标识符（如 token-paste 类型别名）在原文中不存在，需随 SourceFile
	// 传给 Collector。投影只置空未选分支，不改变选中分支的合成结果，两棵树
	// 的合成 span 一致，合并去重即可。
	synthetic := mergeSyntheticIdents(rawSynth, projSynth)

	// 若投影最终源码与原始最终源码逐字节相同（无有效条件分支/宏归一化差异），
	// 两棵树必然等价，只需解析一次：主树本身就是全分支树，无需 rawTree 与回补。
	identity := bytes.Equal(rawSrc, projSrc)
	var rawTree *sitter.Tree
	if !identity {
		end = tr.Sub("parse.raw")
		rawTree = p.parser.Parse(rawSrc, nil)
		parses++
		end()
		if rawTree == nil {
			return nil, fmt.Errorf("tree-sitter failed to parse %s", path)
		}
	} else {
		tr.Count("parse.raw_skip_identity")
	}

	end = tr.Sub("parse.projected")
	tree := p.parser.Parse(projSrc, nil)
	parses++
	end()
	if tree == nil {
		if rawTree != nil {
			rawTree.Close()
		}
		return nil, fmt.Errorf("tree-sitter failed to parse %s", path)
	}

	// 投影退化检测：投影移除 #if 节点后，tree-sitter 的某些错误恢复会把
	// 后续成千上万行吞进单个节点（如含 "//" 的字符串触发误判）。
	// 此时退回原始源码解析：保留 preproc_* 节点，语法结构正确。
	// 投影区间仍随结果携带（等长特性使区间对原始源码同样有效）。
	degraded := false
	if !identity {
		degraded = projDegraded(tree.RootNode(), rawTree.RootNode())
	}
	if degraded {
		tree.Close()
		tree = rawTree
		rawTree = nil
	}
	// 非空白改写的区间（如 token-paste 类型别名）在原文与解析树中文本不同。
	// Collector / Enricher 按 AST 字节区间从 content 取文本，这里把 content 在
	// 这些区间覆盖为解析用的归一化文本，保证「名字/底层类型」读到真实值而非
	// 原文里的宏调用片段。区间外仍是原始源码。
	if len(synthetic) > 0 {
		content = overlaySynthetic(content, rawSrc, rawSynth)
		content = overlaySynthetic(content, projSrc, projSynth)
	}
	sf := cppast.NewProjectedSourceFile(path, content, tree, &proj)

	// 原始树只有语法完好（无 ERROR）时才是可信的「全分支树」。
	// 含 ERROR 时 tree-sitter 的错误恢复会产出跨条件边界的垃圾节点
	// （如把 `#endif } void f()` 整段吞成函数名），必须弃用。
	rawUsable := false
	if !identity {
		rawUsable = rawTree != nil && !rawTree.RootNode().HasError()
		if rawUsable {
			sf.SetRawRoot(rawTree)
		} else if rawTree != nil {
			rawTree.Close()
			rawTree = nil
		}
	}

	// 分支回补：首遍只保留每组一个分支，#elif/#else 独有符号会丢失。
	// 原始树可用时它本身就是全分支树，无需逐分支再投影；
	// 退化时主树已是原始树（同样含全部分支），也无需补；
	// 仅当主树是投影树且原始树含 ERROR 时才逐分支补投影。
	altTruncated := false
	if !identity && !rawUsable && !degraded {
		// 收集全部候选分支投影选项。投影 + 宏归一化 + 去重哈希 + 解析都是
		// 整文件级 CPU 工作，统一交给全局池并行；顺序去重与预算判定仍串行，
		// 保证产物与串行实现一致。候选上限避免病态文件无限生成。
		var altOpts []preproc.Options
		addAlt := func(o preproc.Options) {
			if len(altOpts) >= maxAltParsesPerFile*2 {
				return
			}
			altOpts = append(altOpts, o)
		}

		// 统一 Branch 序号：覆盖「所有组同时切到第 N 分支」的组合（主要是顶层组）。
		for branch := 2; branch <= preproc.MaxBranchCount(parseContent); branch++ {
			addAlt(preproc.Options{
				Pass:         preproc.PassFirst,
				Branch:       branch,
				KeepIncludes: true,
				Macros:       macros,
				GlobalMacros: global,
			})
		}
		// 逐组覆盖：仅对嵌套组补「外层保持首分支、内层切到非首分支」的组合。
		// 统一 Branch 会把外层组也切走，从而遮蔽内层组的候选分支
		// （如 #ifdef USE_OPENCV 内的 #ifdef CPU_ONLY ... #else）。
		// 顶层组的非首分支已由上面的统一 Branch 覆盖，无需逐组重复解析。
		for _, gi := range preproc.Groups(parseContent) {
			if gi.Dead || gi.Depth == 0 {
				continue
			}
			for branch := 2; branch <= gi.Branches; branch++ {
				addAlt(preproc.Options{
					Pass:         preproc.PassFirst,
					GroupStart:   gi.Start,
					GroupBranch:  branch,
					KeepIncludes: true,
					Macros:       macros,
					GlobalMacros: global,
				})
			}
		}

		if len(altOpts) > 0 {
			// 分批流式处理：每批并行投影 → 顺序粗去重 → 并行归一化 → 顺序去重/计预算。
			// 若一次性持有全部选项的投影源码，大文件（7.8MB × 64）单文件就可达 500MB，
			// 叠加并发是内存峰值与 GC 抖动的主因；分批把峰值限制在 批大小 × 单文件大小。
			// 顺序遍历选项保证了产物与串行实现一致。
			altBudget := altBudgetFor(len(parseContent))
			seenRaw := make(map[uint64]struct{})
			seenNorm := make(map[uint64]struct{})
			type altCandidate struct {
				src   []byte
				spans [][2]int
				hash  uint64
			}
			var altJobs []altParseJob
			for start := 0; start < len(altOpts); start += altPrepBatch {
				if altBudget <= 0 {
					// 预算已用尽，剩余选项不再投影；仍逐项计入截断诊断。
					for range altOpts[start:] {
						tr.Count("parse.alt_truncated")
					}
					altTruncated = true
					break
				}
				stop := start + altPrepBatch
				if stop > len(altOpts) {
					stop = len(altOpts)
				}
				preps := make([]altPrepared, stop-start)
				end := tr.Sub("parse.alt_prep")
				runAltPool(len(preps), func(_ *sitter.Parser, i int) {
					res := preproc.ProjectWithOptions(parseContent, altOpts[start+i])
					preps[i] = altPrepared{src: res.Source, regions: res.Regions, hash: hashBytes(res.Source)}
				})
				end()

				var candidates []altCandidate
				for i := range preps {
					// 该分支未引入新区间时无需解析整文件。
					spans := diffRegionSpans(preps[i].regions, proj.Regions)
					if len(spans) == 0 {
						tr.Count("parse.alt_skip_empty")
						continue
					}
					// 原始投影相同者必然归一化后也相同，先跳过。
					if _, ok := seenRaw[preps[i].hash]; ok {
						tr.Count("parse.alt_skip_dup")
						continue
					}
					seenRaw[preps[i].hash] = struct{}{}
					candidates = append(candidates, altCandidate{src: preps[i].src, spans: spans})
				}
				// 本批投影源码只保留候选引用；preps 在批结束后整体释放。
				preps = nil

				end = tr.Sub("parse.alt_norm")
				runAltPool(len(candidates), func(_ *sitter.Parser, i int) {
					candidates[i].src = preproc.NormalizeMacrosWith(candidates[i].src, macros, global)
					candidates[i].hash = hashBytes(candidates[i].src)
				})
				end()

				for _, c := range candidates {
					if altBudget <= 0 {
						tr.Count("parse.alt_truncated")
						altTruncated = true
						continue
					}
					if _, ok := seenNorm[c.hash]; ok {
						tr.Count("parse.alt_skip_dup")
						continue
					}
					seenNorm[c.hash] = struct{}{}
					altBudget--
					altJobs = append(altJobs, altParseJob{src: c.src, spans: c.spans})
				}
			}

			// 并行解析补充树，按提交下标回填，顺序与内容不变。
			if len(altJobs) > 0 {
				end = tr.Sub("parse.alt")
				altTrees := parseAltTrees(lang, altJobs)
				end()
				parses += len(altJobs)
				for i := range altJobs {
					tr.Count("parse.alt")
					if altTrees[i] == nil {
						continue
					}
					sf.AddAltRootSpans(altTrees[i], altJobs[i].spans)
				}
			}
		}
	}

	// 解析质量诊断：不阻断分析（best-effort），但需在 summary 的 file warnings
	// 中暴露，避免消费方把结构不完整的结果当作完整结果。
	var warns []string
	if tree.RootNode() != nil && tree.RootNode().HasError() {
		warns = append(warns, "主解析树包含语法错误（tree-sitter ERROR），元素/关系可能不完整")
	}
	if degraded {
		warns = append(warns, "条件编译投影退化，已回退原始树解析")
	}
	if altTruncated {
		warns = append(warns, "分支回补达到单文件上限，部分条件分支未补全")
	}
	sf.SetParseWarnings(warns)
	return sf, nil
}

// altParseJob 是一次待解析的分支补充投影。
type altParseJob struct {
	src   []byte
	spans [][2]int
}

// altPrepared 是阶段 1 的产物：宏归一化后的投影源码与去重哈希。
type altPrepared struct {
	src     []byte
	regions []preproc.Region
	hash    uint64
}

// 分支回补用全局工作池：投影、宏归一化与解析都是彼此独立的整文件级 CPU 工作。
// 按文件各起线程时，12 个文件同时回补会叠加出数十线程且几乎无加速；
// 全局池把全部任务均匀摊到 GOMAXPROCS 个核上。
var (
	altPoolOnce sync.Once
	altPoolCh   chan altPoolTask
)

type altPoolTask struct {
	idx int
	run func(p *sitter.Parser, idx int)
	wg  *sync.WaitGroup
}

// runAltPool 并发执行 n 个任务；每个 worker 独占一个 Parser，Language 只读共享。
func runAltPool(n int, fn func(p *sitter.Parser, idx int)) {
	if n <= 0 {
		return
	}
	altPoolOnce.Do(func() {
		altPoolCh = make(chan altPoolTask)
		for i := 0; i < runtime.GOMAXPROCS(0); i++ {
			go func() {
				p := sitter.NewParser()
				defer p.Close()
				for t := range altPoolCh {
					t.run(p, t.idx)
					t.wg.Done()
				}
			}()
		}
	})
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		altPoolCh <- altPoolTask{idx: i, run: fn, wg: &wg}
	}
	wg.Wait()
}

// parseAltTrees 并行解析全部补充投影，按下标返回对应语法树（失败为 nil）。
func parseAltTrees(lang *sitter.Language, jobs []altParseJob) []*sitter.Tree {
	trees := make([]*sitter.Tree, len(jobs))
	runAltPool(len(jobs), func(p *sitter.Parser, i int) {
		if p.SetLanguage(lang) != nil {
			return
		}
		trees[i] = p.Parse(jobs[i].src, nil)
	})
	return trees
}

// maxAltParsesPerFile 限制单文件的分支回补解析次数，避免病态条件编译
// （大量嵌套 #if 组）触发上百次整文件解析。超限后停止补分支。
const maxAltParsesPerFile = 64

// altPrepBatch 是分支回补投影/归一化的批大小：限制单个文件同时驻留的投影
// 源码份数，避免大文件在 12 并发下把内存推到 GB 级。
const altPrepBatch = 16

// altBudgetFor 按文件体积收紧单文件分支回补预算。
// 巨型头文件（>1MB，如 bslstl_*_cpp03.h）单个投影就有 MB 级，按次数限额会让
// 单文件吃掉数十秒；此时分支补全的边际收益远低于解析成本，改为少量采样。
func altBudgetFor(size int) int {
	switch {
	case size > 4<<20:
		return 8
	case size > 1<<20:
		return 16
	default:
		return maxAltParsesPerFile
	}
}

// hashBytes 返回字节内容的 FNV-1a 64 位哈希，用于投影去重。
func hashBytes(b []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return h.Sum64()
}

// diffRegionSpans 返回补充树相对主树新增可见的分支体区间。
// 补充树只需遍历这些区间内的节点，避免对整棵树重复做动作解析。
func diffRegionSpans(alt, primary []preproc.Region) [][2]int {
	seen := make(map[int]bool, len(primary))
	for _, r := range primary {
		seen[r.Start] = true
	}
	var spans [][2]int
	for _, r := range alt {
		if !seen[r.Start] {
			spans = append(spans, [2]int{r.Start, r.End})
		}
	}
	return spans
}

// projDegraded 判断投影后的语法树是否发生「巨型节点吞并」退化。
//
// 判据必须与原始解析对比：合法的整文件 namespace 同样会跨全文件，
// 只有「原始解析没有、投影后才有」的巨型节点才算退化。
func projDegraded(projRoot, rawRoot *sitter.Node) bool {
	if projRoot == nil || rawRoot == nil {
		return false
	}
	if maxTopSpan(projRoot) <= 1000 {
		return false
	}
	// 投影后出现原始解析没有的巨型节点（2 倍且多出 500 行以上）。
	return maxTopSpan(projRoot) > 2*maxTopSpan(rawRoot)+500
}

// maxTopSpan 返回顶层子节点中最大的行跨度。
// namespace_definition 除外：投影把被 #if 劈裂的 namespace 合并成完整节点
// 是期望效果（前缀恢复的来源），不算退化。
func maxTopSpan(root *sitter.Node) int {
	m := 0
	for i := 0; i < int(root.ChildCount()); i++ {
		c := root.Child(uint(i))
		if c.Kind() == "namespace_definition" {
			continue
		}
		if v := int(c.EndPosition().Row) - int(c.StartPosition().Row); v > m {
			m = v
		}
	}
	return m
}

// Close 释放 parser 底层资源。
func (p *cppParser) Close() {
	p.parser.Close()
}

// usesCppGrammar 判断扩展名是否走 C++ grammar（.c 走 C grammar）。
func usesCppGrammar(path string) bool {
	return strings.ToLower(filepath.Ext(path)) != ".c"
}

// normalizeShiftCalls 消除 tree-sitter C++ grammar 的语法歧义：
//
//	CHECK_LE(num_axes(), 4)
//	    << "msg";
//
// 这类「裸调用 + 换行 + <<」会被 grammar 误判为声明，整个调用在 AST 中退化成
// 零宽 identifier，调用本身与其内部实参调用全部丢失。等价地给该调用补一层
// 括号即可让 grammar 按表达式解析：
//
//	(CHECK_LE(num_axes(), 4)
//	    ) << "msg";
//
// 括号通过**替换原有空白字节**写入，输出与输入等长，故所有节点的字节偏移、
// 行号与原始源码保持一致；原始 content 仍用于文本/位置提取。
// 仅处理裸标识符调用（成员/限定调用 grammar 本身可正确解析），并跳过注释、
// 字符串、字符字面量与预处理指令行。
func normalizeShiftCalls(src []byte) []byte {
	n := len(src)
	var out []byte
	for i := 0; i < n; {
		c := src[i]
		if c == '/' && i+1 < n {
			if src[i+1] == '/' {
				i = skipLine(src, i)
				continue
			}
			if src[i+1] == '*' {
				i = skipBlockComment(src, i)
				continue
			}
		}
		if c == '"' || (c == '\'' && !isDigitSeparator(src, i)) {
			i = skipQuoted(src, i, c)
			continue
		}
		// 预处理指令行（#include/#define…）不参与归一化。
		if c == '#' && atLineStart(src, i) {
			i = skipLine(src, i)
			continue
		}
		if !isIdentStart(c) {
			i++
			continue
		}
		j := i + 1
		for j < n && isIdentPart(src[j]) {
			j++
		}
		k := j
		for k < n && (src[k] == ' ' || src[k] == '\t') {
			k++
		}
		if k >= n || src[k] != '(' {
			i = j
			continue
		}
		close := matchParen(src, k)
		if close < 0 {
			i = j
			continue
		}
		// 闭合括号之后必须跨至少一个换行才遇到 <<。
		m, sawNL := close+1, false
		for m < n && (src[m] == ' ' || src[m] == '\t' || src[m] == '\n') {
			if src[m] == '\n' {
				sawNL = true
			}
			m++
		}
		if !sawNL || m+1 >= n || src[m] != '<' || src[m+1] != '<' {
			i = close + 1
			continue
		}
		// 括号需占用两个既有空白字节：调用前一个、闭合括号后的缩进一个。
		if i == 0 || (src[i-1] != ' ' && src[i-1] != '\t') {
			i = close + 1
			continue
		}
		pos := -1
		for t := close + 1; t < m; t++ {
			if src[t] == ' ' || src[t] == '\t' {
				pos = t
				break
			}
		}
		if pos < 0 {
			i = close + 1
			continue
		}
		if out == nil {
			out = append([]byte(nil), src...)
		}
		out[i-1] = '('
		out[pos] = ')'
		i = m + 2
	}
	if out == nil {
		return src
	}
	return out
}

// normalizeDestructorTemplateArgs 消除类外析构函数定义中析构名后的模板实参歧义：
//
//	Foo<Dtype>::~Foo<Dtype>() { }
//
// tree-sitter C++ grammar 会把 `~Foo<Dtype>` 解析成 ERROR（析构名后不允许模板实参），
// 从而丢失整个定义。将析构名后的 `<...>` 等长置空格（保留换行），AST 恢复为
// `destructor_name [~Foo]`，字节偏移与行号不变。
func normalizeDestructorTemplateArgs(src []byte) []byte {
	n := len(src)
	var out []byte
	for i := 0; i < n; {
		c := src[i]
		if c == '/' && i+1 < n {
			if src[i+1] == '/' {
				i = skipLine(src, i)
				continue
			}
			if src[i+1] == '*' {
				i = skipBlockComment(src, i)
				continue
			}
		}
		if c == '"' || (c == '\'' && !isDigitSeparator(src, i)) {
			i = skipQuoted(src, i, c)
			continue
		}
		if c == '#' && atLineStart(src, i) {
			i = skipLine(src, i)
			continue
		}
		if c != '~' {
			i++
			continue
		}
		// 仅处理类外定义的析构名（`Class:::~Foo<...>(`）；`~static_cast<Bits>(0)`
		// 这类按位取反的转换表达式不属于目标，需排除。
		if !precededByScope(i, src) {
			i++
			continue
		}
		j := i + 1
		for j < n && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		if j >= n || !isIdentStart(src[j]) {
			i++
			continue
		}
		k := j + 1
		for k < n && isIdentPart(src[k]) {
			k++
		}
		m := k
		for m < n && (src[m] == ' ' || src[m] == '\t') {
			m++
		}
		if m >= n || src[m] != '<' {
			i = k
			continue
		}
		close := matchAngle(src, m)
		if close < 0 {
			i = k
			continue
		}
		p := close + 1
		for p < n && (src[p] == ' ' || src[p] == '\t' || src[p] == '\n') {
			p++
		}
		// 仅当析构名后的模板实参紧跟形参列表 `(` 时才归一化，避免误伤
		// `~Foo<T>` 之外的其他用法。
		if p >= n || src[p] != '(' {
			i = close + 1
			continue
		}
		if out == nil {
			out = append([]byte(nil), src...)
		}
		for t := m; t <= close; t++ {
			if out[t] != '\n' {
				out[t] = ' '
			}
		}
		i = close + 1
	}
	if out == nil {
		return src
	}
	return out
}

// precededByScope 判断 i 位置之前（跳过空白）是否为 `::`，
// 用于识别类外定义的析构名。
func precededByScope(i int, src []byte) bool {
	j := i - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n') {
		j--
	}
	if j < 1 || src[j] != ':' || src[j-1] != ':' {
		return false
	}
	return true
}

// matchAngle 从 '<' 起匹配对应的 '>'，处理嵌套与 `>>`，跳过字符串/注释。
func matchAngle(src []byte, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch src[i] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return i
			}
		case '"', '\'':
			i = skipQuoted(src, i, src[i]) - 1
		case '/':
			if i+1 < len(src) {
				if src[i+1] == '/' {
					i = skipLine(src, i) - 1
				} else if src[i+1] == '*' {
					i = skipBlockComment(src, i) - 1
				}
			}
		}
	}
	return -1
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// atLineStart 判断 i 是否是行首（仅前面有空白）。
func atLineStart(src []byte, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch src[j] {
		case '\n':
			return true
		case ' ', '\t':
			continue
		default:
			return false
		}
	}
	return true
}

// isDigitSeparator 判断 i 处的单引号是否是数字分隔符（C++14 `1'000`），
// 而非字符字面量起始。
func isDigitSeparator(src []byte, i int) bool {
	return i > 0 && src[i-1] >= '0' && src[i-1] <= '9'
}

// skipLine 跳过行注释/预处理指令至行尾（不含换行符），处理反斜杠续行。
func skipLine(src []byte, i int) int {
	for i < len(src) {
		if src[i] == '\\' && i+1 < len(src) && src[i+1] == '\n' {
			i += 2
			continue
		}
		if src[i] == '\n' {
			return i
		}
		i++
	}
	return len(src)
}

// skipBlockComment 跳过块注释，返回注释结束后的位置。
func skipBlockComment(src []byte, i int) int {
	i += 2
	for i+1 < len(src) {
		if src[i] == '*' && src[i+1] == '/' {
			return i + 2
		}
		i++
	}
	return len(src)
}

// skipQuoted 跳过字符串/字符字面量（含转义），返回结束引号之后的位置。
func skipQuoted(src []byte, i int, quote byte) int {
	i++
	for i < len(src) {
		if src[i] == '\\' && i+1 < len(src) {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		i++
	}
	return len(src)
}

// matchParen 从 '(' 起匹配到对应的 ')'，跳过字符串/字符/注释；返回 ')' 下标。
func matchParen(src []byte, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch src[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		case '"':
			i = skipQuoted(src, i, src[i]) - 1
		case '\'':
			if isDigitSeparator(src, i) {
				continue
			}
			i = skipQuoted(src, i, src[i]) - 1
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				i = skipLine(src, i) - 1
			} else if i+1 < len(src) && src[i+1] == '*' {
				i = skipBlockComment(src, i) - 1
			}
		}
	}
	return -1
}

// overlaySynthetic 把归一化源码在非空白改写区间内的字节覆盖到 content 副本上。
// 归一化与原文等长，区间外内容不变；返回新切片，避免改写调用方持有的原始内容。
func overlaySynthetic(content, norm []byte, ids []preproc.SyntheticIdent) []byte {
	if len(ids) == 0 {
		return content
	}
	out := append([]byte(nil), content...)
	for _, id := range ids {
		if id.Start < 0 || id.End > len(out) || id.End > len(norm) || id.Start > id.End {
			continue
		}
		copy(out[id.Start:id.End], norm[id.Start:id.End])
	}
	return out
}

// mergeSyntheticIdents 合并两棵树的合成标识符并去重（按 span+name）。
// 投影树与原始树对同一选中分支的合成结果一致，去重后保留一份。
func mergeSyntheticIdents(a, b []preproc.SyntheticIdent) []preproc.SyntheticIdent {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make([]preproc.SyntheticIdent, 0, len(a)+len(b))
	seen := make(map[preproc.SyntheticIdent]bool, len(a)+len(b))
	for _, s := range a {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range b {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// languageForPath 根据文件扩展名选择 tree-sitter grammar 指针。
func languageForPath(path string) unsafe.Pointer {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".c":
		return treeSitterC.Language()
	case ".cpp", ".hpp", ".cc", ".cxx", ".h":
		// .h 默认 cpp grammar（超集，兼容纯 C 与 C++ 头文件）；
		// 其余 C++ 扩展名用 cpp grammar。
		return treeSitterCpp.Language()
	default:
		// 未知扩展名默认 cpp（超集）。
		return treeSitterCpp.Language()
	}
}
