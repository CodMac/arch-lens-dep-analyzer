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
