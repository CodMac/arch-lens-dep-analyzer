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
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/enricher/ele"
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
// declarator.IsMethodContext 无法区分「namespace 限定」与「类限定」，一律暂判为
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
			childSpec := declarator.SpecializationArgs(ch, src)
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
		if node.ChildByFieldName("body") == nil && node.ChildByFieldName("type") == nil && declarator.HasChildKind(node, "pure_virtual_clause") {
			return nil, ""
		}
		decl := node.ChildByFieldName("declarator")
		name, _ := declarator.FullName(decl, src)
		kind := model.Function
		if declarator.IsMethodContext(node, decl, src) {
			kind = model.Method
		}
		elem := newElem(kind, name, tmplParams)
		// `= default` / `= delete`：无函数体，但仍是类内定义（编译器生成/删除），
		// 记 is_declaration 便于区分，kind 保持定义语义。
		if node.ChildByFieldName("body") == nil {
			elem.GetMores()[constants.IsDeclaration] = true
		}
		return []identified{{elem: elem, declNode: decl, sig: declarator.ParamSignature(decl, src)}}, kind

	case "declaration":
		return c.identifyDeclaration(node, fCtx, tmplParams)

	case "field_declaration":
		decl := node.ChildByFieldName("declarator")
		if isFunc, _ := declarator.Classify(decl, src); isFunc {
			name, _ := declarator.FullName(decl, src)
			elem := newElem(model.MethodDecl, name, tmplParams)
			elem.GetMores()[constants.FunctionIsDeclaration] = true
			return []identified{{elem: elem, declNode: decl, sig: declarator.ParamSignature(decl, src), isDecl: true}}, model.MethodDecl
		}
		var out []identified
		for _, d := range declarator.Declarators(node) {
			name, _ := declarator.FullName(d, src)
			if name == "" {
				continue
			}
			out = append(out, identified{elem: newElem(model.Field, name, tmplParams), declNode: d})
			// 函数指针字段（void (*fn)(int)）同时建模为可调用方法槽：
			// 字段保留数据成员语义（赋值/使用），方法槽供 `obj->fn(...)` 的 CALL 目标，
			// 避免 CALL 指向 FIELD（展示层不接受）。
			dt := declarator.DeclTypeText(node, name, src)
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
		if declarator.IsTypeReference(node) {
			// 局部/字段声明中的类型引用（struct Node n;）不是定义。
			return nil, ""
		}
		name := declarator.NormalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
		return []identified{newTypeIdentified(model.Struct, name, tmplParams,
			node.ChildByFieldName("body") == nil)}, model.Struct

	case "class_specifier":
		if node.ChildByFieldName("name") == nil {
			return nil, ""
		}
		if declarator.IsTypeReference(node) {
			return nil, ""
		}
		name := declarator.NormalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
		return []identified{newTypeIdentified(model.Class, name, tmplParams,
			node.ChildByFieldName("body") == nil)}, model.Class

	case "enum_specifier":
		if node.ChildByFieldName("name") == nil {
			return nil, ""
		}
		if declarator.IsTypeReference(node) {
			return nil, ""
		}
		// `enum : T { ... }`（匿名枚举 + typedef 作底层类型）：tree-sitter 不支持
		// 非内置类型作底层类型，会把 `:` 解析成 ERROR，并把底层类型 T 填进 name
		// 字段。若 enum 关键字与 name 之间存在 `:`，说明该 name 是底层类型而非
		// 枚举名，按匿名枚举处理，枚举常量挂当前容器。
		if declarator.EnumNameIsUnderlyingType(node, node.ChildByFieldName("name"), src) {
			return nil, ""
		}
		name := declarator.NormalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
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
		for _, d := range declarator.Declarators(node) {
			name, _ := declarator.FullName(d, src)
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
		if declarator.IsFunctionPointerParameter(node) {
			return nil, ""
		}
		name := declarator.ParamName(node, src)
		if name == "" {
			return nil, ""
		}
		return []identified{{elem: newElem(model.Variable, name, tmplParams)}}, model.Variable

	case "for_range_loop":
		// range-for 的循环变量不在 declaration 节点内（type/declarator 直接挂 for_range_loop）。
		decl := node.ChildByFieldName("declarator")
		name, _ := declarator.FullName(decl, src)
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
	decls := declarator.Declarators(node)
	if len(decls) == 0 {
		return nil, ""
	}
	// 尾置返回类型 `auto f() -> decltype(expr1, expr2, ...)` 中若 decltype 内含
	// 逗号表达式，tree-sitter 会把逗号后的内容误解析为同一声明的其余声明器
	// （如 `static_cast<...>(h)` 被当成函数声明）。带尾置返回类型的函数声明
	// 不可能再有第二个声明器，故只保留首个，避免产出假函数元素。
	if len(decls) > 1 && declarator.HasTrailingReturnType(decls[0]) {
		decls = decls[:1]
	}

	_, extern, _ := declarator.ScanStorage(node, src)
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
		name, _ := declarator.FullName(d, src)
		if name == "" {
			continue
		}
		// C++17 类模板推导指引（`function(Args...) -> function<...>;`）：
		// 无返回类型的函数声明器 + 尾置返回类型，不是变量也不是函数元素。
		if node.ChildByFieldName("type") == nil && declarator.HasTrailingReturnType(d) {
			continue
		}
		if isFunc, _ := declarator.Classify(d, src); isFunc {
			// most vexing parse：`T x(Y(a));` 在块/文件作用域实为变量构造，
			// 不是函数声明（类体内不允许括号初始化成员，故只在此处重分类）。
			// 条件表达式初始化器（`T x(cond ? a : b)`）同样被解析成函数声明。
			_, _, vexing := helper.VexingInit(d, src)
			exprInit := helper.IsExpressionInitializedDecl(d, src)
			if !vexing && !exprInit {
				k := model.FunctionDecl
				if declarator.IsMethodContext(node, d, src) {
					k = model.MethodDecl
				}
				elem := newElem(k, name, tmplParams)
				elem.GetMores()[constants.FunctionIsDeclaration] = true
				out = append(out, identified{elem: elem, declNode: d, sig: declarator.ParamSignature(d, src), isDecl: true})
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
		d = declarator.Inner(d)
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
		if full, ok := declarator.FullName(it.declNode, src); ok && strings.Contains(full, helper.QNSep) {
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
			friendType = declarator.NormalizeQualified(helper.GetNodeContent(ch, src))
		case "declaration":
			innerDecl = ch
			for _, decl := range declarator.Declarators(ch) {
				// 第二返回值表示「是否限定名」，不是成功标志。
				name, _ := declarator.FullName(decl, src)
				if name == "" {
					continue
				}
				friendName = name
				friendFunc = name + declarator.ParamSignature(decl, src)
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
