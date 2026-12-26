package resolve

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
)

// ResolveInScope 在文件内同名定义中，按引用点所在的外层类作用域消歧（D-1）。
// 根因：同一文件存在多个同名嵌套类型（如 DataBufferUtils 的 ReadCompletionHandler.Attachment
// 与 WriteCompletionHandler.Attachment），FindByShortName 返回全部定义，调用方取 [0] 会按
// 文件收集顺序（先定义者优先）错配，而非按引用点所在嵌套类的作用域选择。
// 算法：引用点 node 定位当前外层类 -> 优先匹配当前类作用域下的类型候选（等于 scope 或
// scope 直接子成员，且必须是类型 kind，排除构造器 Method/字段等同名非类型）-> 未命中沿
// 词法外层类回溯 -> 全部未命中返回 nil（由调用方保持 [0] 原语义，外部兜底不受影响）。
// 注意：仅当 node 非空且候选多于 1 个时启用消歧；单一定义 / 无 node 时原样返回候选。
func ResolveInScope(gc core.GlobalContext, fc core.FileContext, node coreast.Node, defs []*core.DefinitionEntry) []*core.DefinitionEntry {
	if len(defs) <= 1 || node == nil {
		return defs
	}
	cls := GetBestElement(fc, node, []model.ElementKind{model.Class, model.Interface, model.Enum, model.AnonymousClass})
	if cls == nil {
		return defs
	}
	// 类型候选过滤：消歧只针对类型 kind（Class/Interface/Enum/KAnnotation/AnonymousClass），
	// 排除构造器 Method/字段/变量等同名非类型（否则 FindByShortName 混入构造器时会误命中）。
	var typeDefs []*core.DefinitionEntry
	for _, d := range defs {
		if isTypeKind(d.Element.Kind) {
			typeDefs = append(typeDefs, d)
		}
	}
	if len(typeDefs) <= 1 {
		return defs
	}
	seen := make(map[string]bool)
	for scope := cls.QualifiedName; scope != ""; {
		if !seen[scope] {
			seen[scope] = true
			for _, d := range typeDefs {
				// 匹配当前类作用域下的类型：嵌套成员（scope.Name）或顶层类型（等于 scope）。
				qn := d.Element.QualifiedName
				if qn == scope || strings.HasPrefix(qn, scope+".") {
					return []*core.DefinitionEntry{d}
				}
			}
		}
		parentEntry, ok := core.FindByQualifiedNameScoped(gc, fc, scope)
		if !ok {
			break
		}
		scope = parentEntry.ParentQN
	}
	return defs
}

// ResolveInheritanceParent 解析继承链上的父类/接口名（C-5 继承方法链）。
// 根因：父类裸名（如 ReaderContext）可能在调用方文件未 import，只在父类元素所在
// 文件 import（跨包继承链第 2/3 级或链式返回类型的父类）。调用方 fc 解析失败导致
// 继承链断裂、父类方法 CALL 缺失。
// 策略：优先用 elem.Path 反查父类元素所在文件的 fc 解析（该文件 import 了下一级
// 父类），失败回退调用方 fc 的常规检索，再失败返回 nil（调用方按原逻辑兜底）。
// 注意：引擎 normalizeFilePath 会把 elem.Path 相对化为 gc.FileContext key；但测试
// helper（RunExtraction）只相对化 fc.FilePath，元素 Path 仍为绝对路径。此处先按
// key 精确查找，miss 时按文件 basename 兜底反查（绝对/相对路径 basename 一致）。
func ResolveInheritanceParent(gc core.GlobalContext, fc core.FileContext, elem *model.CodeElement, name string) []*core.DefinitionEntry {
	// 1. 优先用元素所在文件解析：elem.Path 与 gc.FileContext key 一致（真实引擎）。
	//    注意：parentFC == fc 时（elem 就在调用方文件）【不得】跳过——此时应继续用
	//    elem 所在文件解析，而不是落入 basename 兜底（全量多同名文件时 basename 可能
	//    命中错误文件，如 servlet/reactive 各有 AbstractUrlHandlerMapping.java）。
	if elem != nil && elem.Path != "" {
		if parentFC, ok := gc.FileContext(elem.Path); ok {
			if defs := PreciseResolve(gc, parentFC, name); len(defs) > 0 {
				return defs
			}
		}
	}
	// 2. 测试环境兜底：elem.Path 为绝对路径（key 是相对路径），按 basename 反查。
	//    仅当步骤 1 未命中（gc.FileContext 无此 key）时执行，避免全量多同名文件误匹配。
	if elem != nil && elem.Path != "" {
		if _, ok := gc.FileContext(elem.Path); !ok {
			base := filepath.Base(elem.Path)
			for key, candidate := range gc.FileContexts() {
				if filepath.Base(key) == base {
					if defs := PreciseResolve(gc, candidate, name); len(defs) > 0 {
						return defs
					}
				}
			}
		}
	}
	// 3. 回退调用方 fc 常规检索。
	return PreciseResolve(gc, fc, name)
}

// IsTypeKind 判断元素是否为类型类（Class/Interface/Enum/KAnnotation/AnonymousClass）。
func IsTypeKind(k model.ElementKind) bool { return isTypeKind(k) }

// isTypeKind 判断元素是否为类型类（可作为点分嵌套名拆分的有效外层）。
func isTypeKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Interface, model.Enum, model.KAnnotation, model.AnonymousClass:
		return true
	}
	return false
}

// GetBestElement 根据 node 所在行与 kinds，匹配合适的 Element。
//
// 选择规则：行跨度最小者优先；跨度相同时取定义树更深者。
// 嵌套 lambda 与外层容器可能共享同一行范围（`-> () -> {...}` 的两层 lambda
// 起止行完全相同），此时必须取内层，否则作用域链从外层起步，内层声明的变量
// 解析不到，会退化成外部符号（悬空 CAPTURE 的根因之一）。
// 深度按 ParentQN 链计算（不能用 QN 长度：外层字段名可能比内层 lambda 更长）。
func GetBestElement(fc core.FileContext, node coreast.Node, kinds []model.ElementKind) *model.CodeElement {
	if node == nil {
		return nil
	}
	// 首选：文件上下文提供容器区间索引时做 O(log n) 归属查找，
	// 避免每次动作解析都复制并扫描全文件定义（见 context.containerIndex）。
	if p, ok := fc.(interface {
		BestContainer(coreast.Node, []model.ElementKind) *model.CodeElement
	}); ok {
		if el := p.BestContainer(node, kinds); el != nil {
			return el
		}
	}
	// 回退：未实现索引或索引无命中（如元素缺失 AST 节点）时按行号扫描。
	parentOf := make(map[string]string, len(fc.Definitions()))
	for _, entry := range fc.Definitions() {
		parentOf[entry.Element.QualifiedName] = entry.ParentQN
	}
	depthOf := func(qn string) int {
		d := 0
		for p := parentOf[qn]; p != ""; p = parentOf[p] {
			d++
			if d > 64 { // 防御异常环
				break
			}
		}
		return d
	}

	var best *model.CodeElement
	var minSize, bestDepth = 1 << 30, -1
	row := int(node.StartPoint().Row + 1)
	for _, entry := range fc.Definitions() {
		if slices.Contains(kinds, entry.Element.Kind) {
			loc := entry.Element.Location
			if loc != nil && row >= loc.StartLine && row <= loc.EndLine {
				size := loc.EndLine - loc.StartLine
				if size < minSize {
					minSize, best = size, entry.Element
					bestDepth = depthOf(entry.Element.QualifiedName)
					continue
				}
				if size == minSize {
					if d := depthOf(entry.Element.QualifiedName); d > bestDepth {
						best, bestDepth = entry.Element, d
					}
				}
			}
		}
	}
	return best
}

// GetRealPackage 获得 Element 的包名。
func GetRealPackage(gc core.GlobalContext, elem *model.CodeElement) string {
	curr := elem.QualifiedName
	for {
		idx := strings.LastIndex(curr, ".")
		if idx == -1 {
			return ""
		}
		curr = curr[:idx]

		if entry, ok := gc.FindByQualifiedName(curr); ok {
			if entry.Element.Kind == model.Package {
				return curr
			}
		} else {
			continue
		}
	}
}

// GetOwnerClassQN 获得 Element 的持有类 QN。
func GetOwnerClassQN(gc core.GlobalContext, elem *model.CodeElement) string {
	return GetOwnerClassQNScoped(gc, nil, elem)
}

// GetOwnerClassQNScoped 与 GetOwnerClassQN 相同，但父级链查找优先在 fc 内解析，
// 避免跨文件同 QN 时回溯到另一份同名副本的父链。
func GetOwnerClassQNScoped(gc core.GlobalContext, fc core.FileContext, elem *model.CodeElement) string {
	curr := elem
	for curr != nil {
		if curr.Kind == model.Class || curr.Kind == model.Interface || curr.Kind == model.Enum || curr.Kind == model.AnonymousClass {
			return curr.QualifiedName
		}
		if entry, ok := core.FindByQualifiedNameScoped(gc, fc, curr.QualifiedName); ok && entry.ParentQN != "" {
			if next, ok := core.FindByQualifiedNameScoped(gc, fc, entry.ParentQN); ok {
				curr = next.Element
				continue
			}
		}
		break
	}
	return ""
}

// GetOwnerClass 获得 Element 的持有类 CodeElement。
func GetOwnerClass(gc core.GlobalContext, elem *model.CodeElement) *model.CodeElement {
	return GetOwnerClassScoped(gc, nil, elem)
}

// GetOwnerClassScoped 与 GetOwnerClass 相同，持有类查找优先在 fc 内解析。
func GetOwnerClassScoped(gc core.GlobalContext, fc core.FileContext, elem *model.CodeElement) *model.CodeElement {
	qn := GetOwnerClassQNScoped(gc, fc, elem)
	if qn == "" {
		return nil
	}
	if entry, ok := core.FindByQualifiedNameScoped(gc, fc, qn); ok {
		return entry.Element
	}
	return nil
}

// GetOutermostClassQN 获取最外层的类名（例如把 A.B.C$1 还原为 A）。
func GetOutermostClassQN(qn string) string {
	parts := strings.Split(qn, ".")
	for i, part := range parts {
		if len(part) > 0 && part[0] >= 'A' && part[0] <= 'Z' {
			return strings.Join(parts[:i+1], ".")
		}
	}
	return ""
}

// ExtractLocation 从 AST 节点提取位置信息。
func ExtractLocation(node coreast.Node, path string) *model.Location {
	if node == nil {
		return nil
	}
	sp := node.StartPoint()
	ep := node.EndPoint()
	return &model.Location{
		FilePath:    path,
		StartLine:   sp.Row + 1,
		EndLine:     ep.Row + 1,
		StartColumn: sp.Column,
		EndColumn:   ep.Column,
	}
}

// FindNamedChildOfType 在具名子节点中查找指定类型。
func FindNamedChildOfType(node coreast.Node, nodeType string) coreast.Node {
	if node == nil {
		return nil
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		child := node.NamedChild(i)
		if child.Kind() == nodeType {
			return child
		}
	}
	return nil
}

// InheritanceSupertypes 返回类型元素的全部直接父类型原始文本（父类 + 接口）。
//
// Java 的继承信息分散在三个 Mores 键上：class（父类、implements）、interface
// （extends 父接口）、enum/record 之外的非 class 类型 implements 也落在
// java.interface.interfaces。任何继承遍历都必须同时读取三者，不能按 Kind
// 二选一——否则 enum 的 implements、interface 的父接口会静默丢失。
func InheritanceSupertypes(elem *model.CodeElement) []string {
	if elem == nil || elem.Extra == nil {
		return nil
	}
	mores := elem.Extra.Mores
	var out []string
	seen := make(map[string]bool, 3)
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	if sc, ok := mores[constants.ClassSuperClass].(string); ok {
		add(sc)
	}
	if itfs, ok := mores[constants.ClassImplementedInterfaces].([]string); ok {
		for _, itf := range itfs {
			add(itf)
		}
	}
	if itfs, ok := mores[constants.InterfaceImplementedInterfaces].([]string); ok {
		for _, itf := range itfs {
			add(itf)
		}
	}
	return out
}

// IsSubClassOf 判断 srcQN 类是否为 superQN 的子类（含自身）。
func IsSubClassOf(gc core.GlobalContext, fc core.FileContext, srcQN, superQN string) bool {
	return isSubClassOfRecursive(gc, fc, srcQN, superQN, make(map[string]bool))
}

func isSubClassOfRecursive(gc core.GlobalContext, fc core.FileContext, srcQN, superQN string, visited map[string]bool) bool {
	if srcQN == "" || superQN == "" || visited[srcQN] {
		return false
	}
	visited[srcQN] = true

	if srcQN == superQN || strings.HasSuffix(srcQN, "."+superQN) {
		return true
	}

	entry, ok := core.FindByQualifiedNameScoped(gc, fc, srcQN)
	if !ok || entry.Element.Extra == nil {
		return false
	}

	for _, parentName := range InheritanceSupertypes(entry.Element) {
		// 父类型必须按「声明当前类型所在文件」解析：中间父类可能只在该文件可见
		// （同包或 import），调用方文件未必 import 它。只用调用方 fc 会在中途
		// 解析失败，使多级继承判定（NameParam -> StringParam -> MethodParam）断链。
		parents := ResolveInheritanceParent(gc, fc, entry.Element, Clean(parentName))
		for _, p := range parents {
			if isSubClassOfRecursive(gc, fc, p.Element.QualifiedName, superQN, visited) {
				return true
			}
		}
	}
	return false
}
