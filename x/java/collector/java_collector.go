// Package collector 实现 Java 语言 core.Collector 接口：
// 将单个源文件解析为 FileContext（含全部代码元素定义与索引）。
package collector

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/collector/desugar"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	javactx "github.com/CodMac/arch-lens-dep-analyzer/x/java/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/enricher/ele"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// Collector 实现 core.Collector，按五步流程收集符号定义：
// initFileElem -> processTopLevelDeclarations -> collectBasicDefinitions
// -> refineVariableScopes -> enrichMetadata -> applySyntacticSugar。
type Collector struct {
	resolver core.SymbolResolver
	desugar  *collectordesugar.DeSugar
}

// maxASTDepth 是 AST 遍历的架构级深度上限。语法树深度由源码嵌套决定，
// 正常代码远低于该值；超限说明遇到了异常/畸形树，停止下钻以避免栈溢出。
const maxASTDepth = 512

// New 创建 Java Collector。
func New(resolver core.SymbolResolver) *Collector {
	return &Collector{
		resolver: resolver,
		desugar:  collectordesugar.NewDeSugar(resolver),
	}
}

// =============================================================================
// core.Collector 接口实现
// =============================================================================

// CollectDefinitions 从源文件收集符号定义并产出 FileContext。
func (c *Collector) CollectDefinitions(src coreast.SourceFile) (core.FileContext, error) {
	if src == nil || src.Root() == nil {
		return nil, fmt.Errorf("empty source file")
	}
	root := src.Root()
	content := src.Content()
	path := src.Path()

	fCtx := javactx.NewFileContext(path, "", root, &content)

	// Step 0: 注册文件自身节点并计算指标
	c.initFileElem(fCtx)

	// Step 1: 基础声明 (Package & Imports)
	c.processTopLevelDeclarations(fCtx)

	// Step 2: 递归收集定义 (Building Tree)
	nameOccurrence := make(map[string]int)
	c.collectBasicDefinitions(root, fCtx, helper.PackageNameOf(fCtx), nameOccurrence, 0)

	// Step 3: 变量特殊作用域修正
	c.refineVariableScopes(fCtx)

	// Step 4: 元数据增强 (Metadata & Signatures)
	c.enrichMetadata(fCtx)

	// Step 5: 语法糖处理 (Records, Enums, Constructors, Lombok)。
	// applySyntacticSugar 内部在 Record 组件 Kind 改写后重建索引，使同一阶段的
	// 字段级语法糖（FindByKind(Field)）能看到已转为 FIELD 的 Record 组件；
	// 同时覆盖 Step3 refineVariableScopes 对变量 QN/ParentQN 的就地改写。
	c.applySyntacticSugar(fCtx)

	// Step 6: 展示层字段（NamespaceQN / EnclosingQN / TypeQN）
	c.fillDisplayFields(fCtx)

	return fCtx, nil
}

// fillDisplayFields 填充展示层三字段：
//   - NamespaceQN：元素所属包（Java 文件内所有元素同包）
//   - EnclosingQN：元素直接词法外层（即 ParentQN）
//   - TypeQN：元素所属最外层具名类型（类型元素取自身所在的最外层类型）
//
// 必须在全部定义（含 desugar 新增）注册、ParentQN 最终确定后执行。
func (c *Collector) fillDisplayFields(fCtx core.FileContext) {
	// 默认包（无 package 声明）是真实存在的 unnamed package，用哨兵 QN 归属，
	// 否则元素既无 NamespaceQN 也不在任何 PACKAGE 节点下。
	pkg := helper.PackageNameOf(fCtx)
	if pkg == "" {
		pkg = constants.DefaultPackageQN
	}
	for _, entry := range fCtx.Definitions() {
		elem := entry.Element
		if elem.Kind == model.File {
			continue
		}
		elem.NamespaceQN = pkg
		elem.EnclosingQN = entry.ParentQN
		elem.TypeQN = outermostNamedType(fCtx, entry)
	}
}

// outermostNamedType 沿词法父链取最外层具名类型 QN；无具名类型祖先则返回空。
func outermostNamedType(fCtx core.FileContext, entry *core.DefinitionEntry) string {
	var outermost string
	if isNamedTypeKind(entry.Element.Kind) {
		outermost = entry.Element.QualifiedName
	}
	parentQN := entry.ParentQN
	seen := map[string]bool{}
	for parentQN != "" {
		if seen[parentQN] {
			// 防御 ParentQN 自环/环路：异常数据不应让展示层填充无限循环。
			break
		}
		seen[parentQN] = true
		parent, ok := fCtx.FindByQualifiedName(parentQN)
		if !ok {
			break
		}
		if isNamedTypeKind(parent.Element.Kind) {
			outermost = parent.Element.QualifiedName
		}
		parentQN = parent.ParentQN
	}
	return outermost
}

// isNamedTypeKind 判定是否为具名类型（可作展示层 L2 宿主）。
func isNamedTypeKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Interface, model.Enum, model.KAnnotation:
		return true
	}
	return false
}

// =============================================================================
// 核心生命周期 (Core Workflow)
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

func (c *Collector) processTopLevelDeclarations(fCtx core.FileContext) {
	root := fCtx.Root()
	for i := 0; i < root.ChildCount(); i++ {
		child := root.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "package_declaration":
			if ident := helper.FindNamedChildOfType(child, "scoped_identifier"); ident != nil {
				setPackageName(fCtx, helper.GetNodeContent(ident, *fCtx.SourceBytes()))
			} else if nameNode := helper.FindNamedChildOfType(child, "identifier"); nameNode != nil {
				// 单段包名（`package p;`）在 tree-sitter-java 中是 identifier，
				// 不是 scoped_identifier，也没有 name 字段；此前被静默当作默认包。
				setPackageName(fCtx, helper.GetNodeContent(nameNode, *fCtx.SourceBytes()))
			} else if nameNode := child.ChildByFieldName("name"); nameNode != nil {
				setPackageName(fCtx, helper.GetNodeContent(nameNode, *fCtx.SourceBytes()))
			}
		case "import_declaration":
			c.handleImport(child, fCtx)
		}
	}
}

// setPackageName 设置 Java 文件上下文的包名（Java 专属能力，经可选接口访问）。
func setPackageName(fCtx core.FileContext, name string) {
	if pfc, ok := fCtx.(javactx.PackageAwareFileContext); ok {
		pfc.SetPackageName(name)
	}
}

func (c *Collector) collectBasicDefinitions(node coreast.Node, fCtx core.FileContext, currentQN string, occurrences map[string]int, depth int) {
	if node == nil || depth > maxASTDepth {
		return
	}
	if node.IsNamed() {
		if elems, kind := c.identifyElements(node, fCtx, currentQN); len(elems) > 0 {
			for _, elem := range elems {
				c.applyUniqueQN(elem, node, currentQN, occurrences, fCtx.SourceBytes())
				fCtx.AddDefinition(&core.DefinitionEntry{Element: elem, ParentQN: currentQN, Node: node})
			}

			// 如果是作用域容器（如类或方法），继续深入
			if helper.IsScopeContainer(kind) {
				childOccurrences := make(map[string]int)
				for i := 0; i < node.ChildCount(); i++ {
					c.collectBasicDefinitions(node.Child(i), fCtx, elems[0].QualifiedName, childOccurrences, depth+1)
				}
				return
			}
		}
	}
	for i := 0; i < node.ChildCount(); i++ {
		c.collectBasicDefinitions(node.Child(i), fCtx, currentQN, occurrences, depth+1)
	}
}

func (c *Collector) refineVariableScopes(fCtx core.FileContext) {
	// 获取所有已注册的 block，用于后续比对。
	// 短名表按名字索引，名为 "block" 的普通变量也会命中，必须按 Kind 过滤，
	// 否则变量可能被重定位到自身形成 ParentQN 自环。
	allBlocks, _ := fCtx.FindByShortName("block")
	var blocks []*core.DefinitionEntry
	for _, b := range allBlocks {
		if b.Element.Kind == model.ScopeBlock {
			blocks = append(blocks, b)
		}
	}
	if len(blocks) == 0 {
		return
	}

	// 重新挂载后按「新父级 + 名字」重新编号：同名变量只有在最终同处一个作用域时
	// 才加 $N（如两个 switch 分支的 case X d 同属外层 block），而不同作用域的同名变量
	// （两个 catch 的 e 分属各自 block）保持裸名。直接沿用挂载前的 $N 会把临时消歧
	// 后缀带进最终 QN（catch block$3.e$2），直接丢弃后缀又会让同作用域的 switch
	// 模式变量坍缩成同一 QN（重复 CONTAIN + 元素丢失）。
	newOccurrences := make(map[string]int)
	rebuild := func(entry *core.DefinitionEntry, newParent string) {
		key := newParent + "|" + entry.Element.Name
		newOccurrences[key]++
		local := entry.Element.Name
		if newOccurrences[key] > 1 {
			local = fmt.Sprintf("%s$%d", entry.Element.Name, newOccurrences[key])
		}
		entry.ParentQN = newParent
		entry.Element.QualifiedName = c.resolver.BuildQualifiedName(newParent, local)
	}

	for _, entry := range fCtx.Definitions() {
		// 仅针对变量进行作用域修正
		if entry.Element.Kind != model.Variable {
			continue
		}

		// 1. 向上寻找最近的逻辑容器 (try/for/if/catch)
		containerNode := c.findNearestBlockParent(entry.Node)
		if containerNode == nil {
			continue
		}

		// 2. 遍历容器的子节点，寻找该变量逻辑上所属的 block 节点。
		// tree-sitter 中 if/else 是同一 if_statement 下的两个 block 子节点（else 无独立节点），
		// 因此不能固定匹配第一个 block（否则 else 块变量被误挂到 if 体块）。
		// 策略：优先选「包含变量声明行」的 block（最内层）；若无 block 包含变量行
		// （try-with-resources 资源变量/catch 参数/for 头变量/instanceof 模式变量，声明在块外），
		// 回退到第一个 block 子节点，保持原有行为不回归。
		varRow := -1
		if entry.Element.Location != nil {
			varRow = entry.Element.Location.StartLine
		}
		// 3. 在容器范围内找「包含变量声明行」的最内层 block。
		// 不能只看容器的直接子 block：switch 箭头规则（case X -> { ... }）等
		// 块嵌套在容器内部的更深层，若统一挂到容器的直接子块（如外层 if 体块），
		// 多个 case 的局部同名变量会坍缩成同一 QN（重复 CONTAIN 且元素丢失）。
		cStart, cEnd := int(containerNode.StartPoint().Row)+1, int(containerNode.EndPoint().Row)+1
		var best *core.DefinitionEntry
		bestSpan := 1 << 30
		// 头部变量回退挂载的语句体块必须按语法字段精确选择（body/consequence），
		// 不能取「容器内第一个 block」：try 的 catch/finally 块、if 的 else 块也会
		// 落在容器范围内，取错会把资源/pattern 变量挂到不该出现的作用域，
		// 使 else/finally 中的同名引用错误命中。
		preferredBody := statementBodyBlockNode(containerNode)
		strictBody := containerNode.Kind() == "if_statement"
		var fallback *core.DefinitionEntry
		for _, bDef := range blocks {
			loc := bDef.Element.Location
			if loc == nil {
				continue
			}
			if loc.StartLine < cStart || loc.EndLine > cEnd {
				continue
			}
			if preferredBody != nil {
				if bDef.Node != nil && bDef.Node.Equal(preferredBody) {
					fallback = bDef
				}
			} else if !strictBody && fallback == nil {
				fallback = bDef
			}
			if varRow >= 0 && varRow >= loc.StartLine && varRow <= loc.EndLine {
				if span := loc.EndLine - loc.StartLine; span < bestSpan {
					bestSpan, best = span, bDef
				}
			}
		}
		if best != nil {
			// 4. 变量声明行落在该 block 内：重定位到最内层包含它的 block。
			rebuild(entry, best.Element.QualifiedName)
			continue
		}

		// 5. 无 block 包含变量声明行：回退到语句体 block
		// （try-with-resources/catch/for 头/instanceof/while/do 条件模式变量）
		if fallback != nil {
			// 头部声明的变量作用域是「整个语句」（含初始化/条件/更新），但回退块
			// 的 Location 原本只覆盖语句体。若不把块区间前移到语句头，语句头部对
			// 该变量的引用/初始化动作在 GetBestElement 中找不到块，会退化为外层
			// 方法乃至同名方法（`for (int length = ...; length > 0; ...)` 误解析到
			// 其它类的 length()）。末尾保持语句体末行：if 的 then 体块不应把
			// pattern 变量泄漏进 else 块。
			//
			// 例外：
			//   - enhanced-for 的循环变量作用域仅限循环体（不含 iterable 表达式），
			//     不能把块起始行前移到 for 头，否则 `for (String s : s)` 中
			//     iterable 的 s 会被误解析为循环变量。
			//   - do-while 的 pattern 变量声明在尾部条件、位于循环体之后，块末端
			//     需后移到条件末行，否则条件中的引用落在块外。
			if loc := fallback.Element.Location; loc != nil {
				if containerNode.Kind() != "enhanced_for_statement" {
					fStart := int(containerNode.StartPoint().Row) + 1
					if fStart < loc.StartLine {
						loc.StartLine = fStart
						loc.StartColumn = int(containerNode.StartPoint().Column)
					}
				}
				if containerNode.Kind() == "do_statement" {
					fEnd := int(containerNode.EndPoint().Row) + 1
					if fEnd > loc.EndLine {
						loc.EndLine = fEnd
						loc.EndColumn = int(containerNode.EndPoint().Column)
					}
				}
			}
			rebuild(entry, fallback.Element.QualifiedName)
		}
	}
}

func (c *Collector) enrichMetadata(fCtx core.FileContext) {
	enricher := ele.NewEnricher(fCtx)

	for _, entry := range fCtx.Definitions() {
		enricher.EnrichMetadata(entry)
	}
}

func (c *Collector) applySyntacticSugar(fCtx core.FileContext) {
	// 5a: Record 成员。DesugarRecordMembers 会把组件元素就地改写 Variable→Field，
	// 改写后 kindMap 尚未更新。
	if clazz, ok := fCtx.FindByKind(model.Class); ok {
		for _, entry := range clazz {
			if entry.Node.Kind() == "record_declaration" {
				c.desugar.DesugarRecordMembers(entry.Element, entry.Node, fCtx)
			}
		}
	}

	// 5b: Record 组件 Kind 改写 + Step3 变量 QN 改写后，必须重建派生索引，
	// 否则下方 FindByKind(Field) 看不到已转为 FIELD 的组件（字段级语法糖失效），
	// 且文件内查找仍按旧 QN 未命中会回退全局主索引（跨文件同 QN 串文件）。
	if r, ok := fCtx.(core.DefinitionReindexer); ok {
		r.RebuildIndex()
	}

	// 5c: 类/枚举/字段级语法糖。此阶段只新增定义（AddDefinition 增量维护索引），
	// 不再就地改写既有元素标识。
	if clazz, ok := fCtx.FindByKind(model.Class); ok {
		for _, entry := range clazz {
			if entry.Node.Kind() == "class_declaration" {
				c.desugar.DesugarDefaultConstructor(entry.Element, entry.Node, fCtx)
				c.desugar.DesugarLombok(entry.Element, entry.Node, fCtx)
			}
		}
	}

	enums, ok := fCtx.FindByKind(model.Enum)
	if ok {
		for _, entry := range enums {
			c.desugar.DesugarEnumMethods(entry.Element, entry.Node, fCtx)
			// Lombok 注解可作用于枚举（@Getter/@ToString/@EqualsAndHashCode 等），
			// 枚举内部（静态块/方法）访问自身成员方法时依赖生成的方法定义。
			c.desugar.DesugarLombok(entry.Element, entry.Node, fCtx)
		}
	}

	// 字段级 @Getter/@Setter（类级注解只覆盖类上声明的注解）。
	if fields, ok := fCtx.FindByKind(model.Field); ok {
		for _, entry := range fields {
			c.desugar.DesugarLombokField(entry, entry.Node, fCtx)
		}
	}
}

// =============================================================================
// 元素识别逻辑 (Element Identification)
// =============================================================================

func (c *Collector) handleImport(node coreast.Node, fCtx core.FileContext) {
	isStatic, isWildcard := false, false
	var pathParts []string
	for i := 0; i < node.ChildCount(); i++ {
		child := node.Child(i)
		switch child.Kind() {
		case "static":
			isStatic = true
		case "scoped_identifier", "identifier", "asterisk":
			pathParts = append(pathParts, helper.GetNodeContent(child, *fCtx.SourceBytes()))
			if child.Kind() == "asterisk" {
				isWildcard = true
			}
		}
	}
	if len(pathParts) == 0 {
		return
	}
	fullPath := strings.Join(pathParts, ".")
	parts := strings.Split(fullPath, ".")
	alias := parts[len(parts)-1]

	entryKind := model.Class
	if isStatic {
		entryKind = model.Constant
	} else if isWildcard {
		entryKind = model.Package
	}

	info := &core.ImportInfo{
		Kind:          entryKind,
		Alias:         alias,
		RawImportPath: fullPath,
		Location:      helper.ExtractLocation(node, fCtx.FilePath()),
	}
	info.SetAttr(constants.ImportAttrIsWildcard, isWildcard)
	fCtx.AddImport(alias, info)
}

func (c *Collector) identifyElements(node coreast.Node, fCtx core.FileContext, parentQN string) ([]*model.CodeElement, model.ElementKind) {
	var kind model.ElementKind
	var names []string
	kindStr := node.Kind()

	switch kindStr {
	case "class_declaration", "record_declaration":
		kind = model.Class
	case "interface_declaration":
		kind = model.Interface
	case "enum_declaration":
		kind = model.Enum
	case "enum_constant":
		kind = model.EnumConstant
	case "annotation_type_declaration":
		kind = model.KAnnotation
	case "annotation_type_element_declaration", "method_declaration", "constructor_declaration":
		kind = model.Method
	case "field_declaration", "constant_declaration":
		// constant_declaration 为接口常量（interface X { String PLAIN = "plain"; }），
		// 隐式 public static final，收集为 Field 供 Type.CONST 静态访问解析。
		kind = model.Field
		names = c.extractAllVariableNames(node, fCtx.SourceBytes())
	case "local_variable_declaration", "formal_parameter", "spread_parameter", "catch_formal_parameter":
		kind = model.Variable
		names = c.extractAllVariableNames(node, fCtx.SourceBytes())
	case "resource":
		// try-with-resources 有两种形态：
		//   1. 声明新变量 `try (BufferedReader br = ...)` -> variable_declarator；
		//   2. 复用既有变量 `try (in)` / `try (in; out)` -> 裸 identifier（无 declarator）。
		// 形态 2 若只取 variable_declarator 会得到空名字，产出 QN 以 "." 结尾的
		// 非法 VARIABLE 元素（多资源时还因全局索引去重而丢失）。此处直接取 identifier。
		kind = model.Variable
		names = c.extractAllVariableNames(node, fCtx.SourceBytes())
		if len(names) == 0 {
			if ident := helper.FindNamedChildOfType(node, "identifier"); ident != nil {
				names = []string{helper.GetNodeContent(ident, *fCtx.SourceBytes())}
			} else {
				// 字段访问形态（try (this.res)）不是声明，不产元素。
				kind = ""
			}
		}
	case "enhanced_for_statement", "instanceof_expression":
		if nameNode := node.ChildByFieldName("name"); nameNode != nil {
			kind = model.Variable
			names = []string{helper.GetNodeContent(nameNode, *fCtx.SourceBytes())}
		}
	case "type_pattern", "record_pattern_component":
		// switch 模式变量（`case RuntimeException e ->`、`case Point(int x, int y) ->`）：
		// 绑定名是节点的最后一个 identifier（类型在前、名字在后，字段未命名）。
		for i := node.NamedChildCount() - 1; i >= 0; i-- {
			if ch := node.NamedChild(i); ch != nil && ch.Kind() == "identifier" {
				kind = model.Variable
				names = []string{helper.GetNodeContent(ch, *fCtx.SourceBytes())}
				break
			}
		}
	case "lambda_expression":
		kind = model.Lambda
		names = []string{"lambda"}
	case "method_reference":
		kind = model.MethodRef
		names = []string{"method_ref"}
	case "static_initializer":
		kind = model.ScopeBlock
		names = []string{"$static"}
	case "identifier":
		if k, n := c.identifyLambdaParameter(node, fCtx); k != "" {
			kind = k
			names = []string{n}
		}
	case "block":
		kind, names = c.identifyBlockType(node)
	case "object_creation_expression":
		if helper.FindNamedChildOfType(node, "class_body") != nil {
			kind = model.AnonymousClass
			names = []string{"anonymousClass"}
		}
	}

	if kind != "" && names == nil {
		names = []string{c.resolveMissingName(node, kind, parentQN, fCtx.SourceBytes())}
	}
	if kind == "" || names == nil {
		return nil, ""
	}

	var elements []*model.CodeElement
	for _, name := range names {
		// 多声明符（`int a = 1, b = 2;` / `String K1 = "x", K2 = "y";`）共用一个
		// 声明节点，但每个字段/变量的位置应是各自的 variable_declarator 区间，
		// 否则按位置回溯 Source 时整段声明都归到第一个名字，初始化器动作被错配
		// 到第一个字段（例如 `LOG_LEVEL_KEY_ = "LOG_LEVEL"` 的 Source 误记为
		// `PREFERENCES_SET_KEY_`）。找不到对应 declarator 时回退整节点区间。
		loc := helper.ExtractLocation(node, fCtx.FilePath())
		if dLoc := c.declaratorLocationByName(node, name, fCtx); dLoc != nil {
			loc = dLoc
		}
		elements = append(elements, &model.CodeElement{
			Kind:         kind,
			Name:         name,
			Path:         fCtx.FilePath(),
			Location:     loc,
			IsFormSource: true,
		})
	}
	return elements, kind
}

// declaratorLocationByName 返回多声明符声明中某个名字对应的 variable_declarator
// 源码区间；节点不含匹配的 declarator 时返回 nil（调用方回退到整声明区间）。
func (c *Collector) declaratorLocationByName(node coreast.Node, name string, fCtx core.FileContext) *model.Location {
	src := *fCtx.SourceBytes()
	for i := 0; i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() != "variable_declarator" {
			continue
		}
		if n := child.ChildByFieldName("name"); n != nil && helper.GetNodeContent(n, src) == name {
			return helper.ExtractLocation(child, fCtx.FilePath())
		}
	}
	return nil
}

func (c *Collector) identifyLambdaParameter(node coreast.Node, fCtx core.FileContext) (model.ElementKind, string) {
	parent := node.Parent()
	if parent == nil {
		return "", ""
	}

	pKind := parent.Kind()
	if pKind == "inferred_parameters" || pKind == "lambda_expression" {
		// 如果是单参数 Lambda (s -> ...)，确保 identifier 是参数位置而非 Body 位置
		if pKind == "lambda_expression" {
			firstChild := parent.NamedChild(0)
			if firstChild == nil || helper.GetNodeContent(firstChild, *fCtx.SourceBytes()) != helper.GetNodeContent(node, *fCtx.SourceBytes()) {
				return "", ""
			}
		}

		return model.Variable, helper.GetNodeContent(node, *fCtx.SourceBytes())
	}
	return "", ""
}

func (c *Collector) identifyBlockType(node coreast.Node) (model.ElementKind, []string) {
	parent := node.Parent()
	if parent == nil {
		return "", nil
	}

	pKind := parent.Kind()
	if pKind == "class_body" {
		return model.ScopeBlock, []string{"$instance"}
	}

	// 排除已经拥有作用域名称的块，防止 QN 冗余
	if pKind == "method_declaration" ||
		pKind == "constructor_declaration" ||
		pKind == "static_initializer" ||
		pKind == "lambda_expression" ||
		pKind == "method_reference" {
		return "", nil
	}

	return model.ScopeBlock, []string{"block"}
}

func (c *Collector) applyUniqueQN(elem *model.CodeElement, node coreast.Node, parentQN string, occurrences map[string]int, src *[]byte) {
	identity := elem.Name
	params := ""
	if elem.Kind == model.Method && (node.Kind() == "method_declaration" || node.Kind() == "constructor_declaration" || node.Kind() == "annotation_type_element_declaration") {
		params = c.extractParameterTypesOnly(node, src)
		identity += params
	}

	if elem.Kind == model.AnonymousClass || elem.Kind == model.Lambda || elem.Kind == model.ScopeBlock || elem.Kind == model.MethodRef {
		occurrences[elem.Name]++
		identity = fmt.Sprintf("%s$%d", elem.Name, occurrences[elem.Name])
	} else {
		occurrences[identity]++
		if occurrences[identity] > 1 {
			// 序号必须插在参数列表之前：`名$N(参数)`。
			// 若拼在末尾（`名(参数)$N`）会破坏 QN 契约「括号是参数签名、QN 以 ) 结尾」，
			// 并被 CallEnricher 误判为「缺参数列表」再补一个 `()`（`名(参数)$N()`）。
			identity = fmt.Sprintf("%s$%d%s", elem.Name, occurrences[identity], params)
		}
	}
	elem.QualifiedName = c.resolver.BuildQualifiedName(parentQN, identity)
}

// statementBodyBlockNode 返回语句容器中承载「语句体」的 block 节点：
// if 的 consequence，其余（for/enhanced-for/while/do/try/catch）的 body。
// 返回 nil 表示语句体不是 block（单条语句），调用方据此决定是否回退。
func statementBodyBlockNode(container coreast.Node) coreast.Node {
	if container == nil {
		return nil
	}
	field := "body"
	if container.Kind() == "if_statement" {
		field = "consequence"
	}
	n := container.ChildByFieldName(field)
	if n != nil && n.Kind() == "block" {
		return n
	}
	return nil
}

func (c *Collector) findNearestBlockParent(node coreast.Node) coreast.Node {
	// for(String s : list)
	if node.Kind() == "enhanced_for_statement" {
		return node
	}

	// 往上查找
	curr := node.Parent()
	for curr != nil {
		k := curr.Kind()
		if k == "for_statement" || k == "enhanced_for_statement" || k == "try_with_resources_statement" ||
			k == "catch_clause" || k == "if_statement" || k == "while_statement" || k == "do_statement" {
			return curr
		}
		// 作用域容器是边界：变量/形参不得越过 lambda、方法引用、方法/构造器/类型声明
		// 被重定位到外层 if/for 块。否则 lambda 形参会从 `lambda$N.param` 被错误
		// 改写为外层 `block$M.param`，多个同名 lambda 形参坍缩成同一 QN。
		if k == "lambda_expression" || k == "method_reference" ||
			k == "method_declaration" || k == "constructor_declaration" ||
			k == "class_declaration" || k == "interface_declaration" ||
			k == "enum_declaration" || k == "record_declaration" ||
			k == "annotation_type_declaration" {
			break
		}
		curr = curr.Parent()
	}
	return nil
}

// =============================================================================
// 辅助工具逻辑 (Helper Utilities)
// =============================================================================

func (c *Collector) extractTypeString(node coreast.Node, src *[]byte) string {
	if node.Kind() == "identifier" {
		return "inferred"
	}
	if tNode := node.ChildByFieldName("type"); tNode != nil {
		// 剥离 type-use 注解：`byte @Nullable []` -> `byte[]`、
		// `com.x.@Nullable Y` -> `com.x.Y`（E1）。
		return helper.StripTypeUseAnnotations(helper.GetNodeContent(tNode, *src))
	}
	if node.Kind() == "spread_parameter" {
		for i := 0; i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			if strings.Contains(child.Kind(), "type") {
				return helper.StripTypeUseAnnotations(helper.GetNodeContent(child, *src)) + "..."
			}
		}
	}
	return "unknown"
}

func (c *Collector) extractParameterTypesOnly(node coreast.Node, src *[]byte) string {
	pNode := node.ChildByFieldName("parameters")
	if pNode == nil {
		return "()"
	}
	var types []string
	for i := 0; i < pNode.NamedChildCount(); i++ {
		child := pNode.NamedChild(i)
		// 跳过注释（tree-sitter 注释作为具名 extra 混入参数列表，否则会被
		// 当成一个参数并让参数 QN 多出 `unknown`）。
		if helper.IsCommentKind(child.Kind()) {
			continue
		}
		// 剥泛型实参但保留数组/变长后缀：`Class<?>[]` -> `Class[]`、`Class<?>...` -> `Class...`。
		// 用 Split("<")[0] 会丢掉 `>` 之后的 `[]`/`...`，把重载压成同一个 QN。
		tStr := helper.StripGenericArgs(c.extractTypeString(child, src))
		types = append(types, strings.TrimSpace(tStr))
	}
	return "(" + strings.Join(types, ",") + ")"
}

func (c *Collector) extractAllVariableNames(node coreast.Node, src *[]byte) []string {
	var names []string
	for i := 0; i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() == "variable_declarator" {
			if nNode := child.ChildByFieldName("name"); nNode != nil {
				names = append(names, helper.GetNodeContent(nNode, *src))
			}
		}
	}
	return names
}

func (c *Collector) resolveMissingName(node coreast.Node, kind model.ElementKind, parentQN string, src *[]byte) string {
	if nNode := node.ChildByFieldName("name"); nNode != nil {
		return helper.GetNodeContent(nNode, *src)
	}
	if kind == model.Method {
		parts := strings.Split(parentQN, ".")
		return parts[len(parts)-1]
	}
	return ""
}
