// Package context 提供 C/C++ 语言专属的 FileContext / GlobalContext 实现。
//
// 通用索引/去重/锁机制复用 core.Base*；本包只承载 C/C++ 的语义差异：
//   - 文件可含多个 namespace（实现 NamespaceAware）
//   - 命名空间按 :: 逐级注册为 NAMESPACE 元素
//   - 重载索引收 Function 族（C 自由函数 + 声明）
package context

import (
	"sort"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// IsDeclaration 判断元素是否为「声明」而非定义（C/C++ 前向声明、函数原型、extern 变量）。
// 声明/定义是 C/C++ 概念，标记存放在元素元数据中，core 不含该字段。
func IsDeclaration(elem *model.CodeElement) bool {
	if elem == nil || elem.Extra == nil {
		return false
	}
	v, _ := elem.Extra.Mores[constants.IsDeclaration].(bool)
	return v
}

// fileIndexPolicy 实现 core.FileIndexPolicy：同键声明被定义替换，查找定义优先。
type fileIndexPolicy struct{}

func (fileIndexPolicy) ShouldReplace(old, new *core.DefinitionEntry) bool {
	return IsDeclaration(old.Element) && !IsDeclaration(new.Element)
}

func (fileIndexPolicy) IsDefinition(entry *core.DefinitionEntry) bool {
	return !IsDeclaration(entry.Element)
}

// KeepDuplicateDefinition 保留条件编译两分支的同 QN 定义（均为非声明），
// 使两个 AST 节点都能映射到该元素、各自产出动作关系；全局索引仍去重。
// 仅当两者对应不同的 AST 节点（字节区间不同）时保留，避免投影树与原始树
// 对同一分支重复遍历产生相同节点的冗余条目。
func (fileIndexPolicy) KeepDuplicateDefinition(old, new *core.DefinitionEntry) bool {
	if IsDeclaration(old.Element) || IsDeclaration(new.Element) {
		return false
	}
	if old.Node == nil || new.Node == nil {
		return false
	}
	return old.Node.StartByte() != new.Node.StartByte() || old.Node.EndByte() != new.Node.EndByte()
}

// NamespaceAware 是 C/C++ 专属的可选能力接口：
// 一文件可含多个命名空间，其余语言无需实现。
type NamespaceAware interface {
	core.FileContext

	// Namespaces 命名空间列表（按出现顺序，含嵌套前缀）。
	Namespaces() []string

	// SetNamespaces 设置命名空间列表。
	SetNamespaces(ns []string)
}

// UsingAware 是 C/C++ 专属的可选能力接口：
// 记录 using 声明（using ns::f;）与命名空间别名（namespace na = ns;），
// 供 Resolver 在非限定名解析时优先命中被引入的符号。
type UsingAware interface {
	core.FileContext

	// UsingAlias 返回 using 声明引入的短名对应的目标限定名。
	UsingAlias(name string) (string, bool)

	// AddUsingAlias 记录一条 using 声明。
	AddUsingAlias(name, target string)

	// UsingTypeAlias 返回 using 声明在类型位置可引入的短名目标。
	// 仅记录命名空间/文件作用域的 using 声明；类体内 `using Base::Base;` /
	// `using Base::member;` 只引入成员，不是类型别名，不能污染类型解析。
	UsingTypeAlias(name string) (string, bool)

	// AddUsingTypeAlias 记录一条类型位置的 using 声明。
	AddUsingTypeAlias(name, target string)

	// UsingAliasNamespace 返回 using 声明所在的命名空间 QN（全局为空）。
	UsingAliasNamespace(name string) (string, bool)

	// AddUsingAliasNS 记录一条带命名空间归属的 using 声明。
	AddUsingAliasNS(name, target, namespaceQN string)

	// NamespaceAlias 返回命名空间别名对应的目标命名空间名。
	NamespaceAlias(alias string) (string, bool)

	// AddNamespaceAlias 记录一条命名空间别名。
	AddNamespaceAlias(alias, target string)

	// UsingNamespaces 返回 using namespace 引入的命名空间（按出现顺序）。
	UsingNamespaces() []string

	// AddUsingNamespace 记录一条 using namespace 引入。
	AddUsingNamespace(ns string)
}

// ActionRoots 汇总动作提取需要遍历的全部语法树根节点。
//
// 条件编译投影只保留每组一个分支，投影树无法覆盖 #elif/#else 与嵌套分支；
// 原始树（保留 preproc_* 节点）与分支回补树可补足。三棵树共享同一套字节坐标
// （投影等长），因此 Extractor 可按 (RelType, StartByte, EndByte) 去重。
type ActionRoots struct {
	// Primary 主树（投影树；退化时为原始树）。
	Primary coreast.Node
	// Raw 原始树（全分支），退化或不可用时为 nil。
	Raw coreast.Node
	// Alts 分支回补树（仅当原始树有 ERROR 时存在）。
	Alts []coreast.Node
	// AltSpans 与 Alts 对齐：每棵补充树只需遍历这些字节区间内的节点
	// （该分支相对主树新增可见的分支体）；nil 表示遍历整棵树。
	AltSpans [][][2]int
	// Dead #if 0 死区区间（按 Start 升序），死区内的动作不产关系。
	Dead []preproc.Region
}

// ScopeSpanAware 是 C/C++ 专属的可选能力接口：
// 按字节区间定位最内层作用域元素与 ScopeBlock 的 QN。
// 解析器对每个动作节点都要做这类查找，逐次扫描全部定义在大型文件上退化为平方级。
type ScopeSpanAware interface {
	core.FileContext

	// EnclosingScopeAt 返回包含 [start,end] 的最内层作用域元素。
	EnclosingScopeAt(start, end int) *model.CodeElement

	// EnclosingTypeAt 返回包含 [start,end] 的最内层类/结构体元素。
	EnclosingTypeAt(start, end int) *model.CodeElement

	// BlockQNAt 返回起止区间完全匹配的 ScopeBlock QN（无匹配返回空）。
	BlockQNAt(start, end int) string
}

// FileContext 是 C/C++ 的文件上下文：在通用实现之上增加命名空间列表。
type FileContext struct {
	*core.BaseFileContext

	namespaces  []string
	actionRoots ActionRoots

	usingAliases     map[string]string
	usingTypeAliases map[string]string
	usingAliasNS     map[string]string
	namespaceAliases map[string]string
	usingNamespaces  []string

	// spanOnce 惰性构建区间索引（定义在收集阶段完成后不再变化）。
	spanOnce   sync.Once
	scopeSpans []scopeSpan
	typeSpans  []scopeSpan
	blockQNs   map[blockSpanKey]string
}

// scopeSpan 是作用域元素的字节区间索引项；parent 为最近的外层作用域下标（-1 无）。
type scopeSpan struct {
	start, end int
	parent     int
	elem       *model.CodeElement
}

type blockSpanKey struct{ start, end int }

// NewFileContext 创建 C/C++ 文件上下文。
func NewFileContext(filePath string, root coreast.Node, sourceBytes *[]byte) *FileContext {
	fc := &FileContext{
		BaseFileContext: core.NewBaseFileContext(filePath, root, sourceBytes),
	}
	fc.SetIndexPolicy(fileIndexPolicy{})
	return fc
}

// Namespaces 返回文件内出现的命名空间（按出现顺序，含嵌套前缀）。
func (fc *FileContext) Namespaces() []string { return fc.namespaces }

// SetNamespaces 设置命名空间列表。
func (fc *FileContext) SetNamespaces(ns []string) { fc.namespaces = ns }

// UsingAlias 返回 using 声明引入的短名对应的目标限定名。
func (fc *FileContext) UsingAlias(name string) (string, bool) {
	t, ok := fc.usingAliases[name]
	return t, ok
}

// AddUsingAlias 记录一条 using 声明（命名空间归属为空）。
func (fc *FileContext) AddUsingAlias(name, target string) {
	fc.AddUsingAliasNS(name, target, "")
}

// UsingTypeAlias 返回 using 声明在类型位置可引入的短名目标。
func (fc *FileContext) UsingTypeAlias(name string) (string, bool) {
	t, ok := fc.usingTypeAliases[name]
	return t, ok
}

// AddUsingTypeAlias 记录一条类型位置的 using 声明。
func (fc *FileContext) AddUsingTypeAlias(name, target string) {
	if fc.usingTypeAliases == nil {
		fc.usingTypeAliases = make(map[string]string)
	}
	fc.usingTypeAliases[name] = target
}

// AddUsingAliasNS 记录一条带命名空间归属的 using 声明。
func (fc *FileContext) AddUsingAliasNS(name, target, namespaceQN string) {
	if fc.usingAliases == nil {
		fc.usingAliases = make(map[string]string)
	}
	fc.usingAliases[name] = target
	if fc.usingAliasNS == nil {
		fc.usingAliasNS = make(map[string]string)
	}
	fc.usingAliasNS[name] = namespaceQN
}

// UsingAliasNamespace 返回 using 声明所在的命名空间 QN（全局为空）。
func (fc *FileContext) UsingAliasNamespace(name string) (string, bool) {
	ns, ok := fc.usingAliasNS[name]
	return ns, ok
}

// NamespaceAlias 返回命名空间别名对应的目标命名空间名。
func (fc *FileContext) NamespaceAlias(alias string) (string, bool) {
	t, ok := fc.namespaceAliases[alias]
	return t, ok
}

// AddNamespaceAlias 记录一条命名空间别名。
func (fc *FileContext) AddNamespaceAlias(alias, target string) {
	if fc.namespaceAliases == nil {
		fc.namespaceAliases = make(map[string]string)
	}
	fc.namespaceAliases[alias] = target
}

// UsingNamespaces 返回 using namespace 引入的命名空间（按出现顺序）。
func (fc *FileContext) UsingNamespaces() []string { return fc.usingNamespaces }

// AddUsingNamespace 记录一条 using namespace 引入。
func (fc *FileContext) AddUsingNamespace(ns string) {
	if ns == "" {
		return
	}
	for _, existing := range fc.usingNamespaces {
		if existing == ns {
			return
		}
	}
	fc.usingNamespaces = append(fc.usingNamespaces, ns)
}

// SetActionRoots 设置动作提取需要遍历的语法树根节点。
func (fc *FileContext) SetActionRoots(r ActionRoots) { fc.actionRoots = r }

// ActionRoots 返回动作提取需要遍历的语法树根节点。
func (fc *FileContext) ActionRoots() ActionRoots { return fc.actionRoots }

// RebuildIndex 重建定义索引，并使惰性区间索引失效。
//
// 跨文件归一化会在收集后期就地改写元素的 QN/Kind（类外定义前缀补全、
// namespace 作用域外限定名函数 Method→Function）；区间索引按 Kind 分桶
// （scopeSpans/typeSpans）且以 QN 记录 block 键，改写后必须重建。
func (fc *FileContext) RebuildIndex() {
	fc.BaseFileContext.RebuildIndex()
	fc.spanOnce = sync.Once{}
	fc.scopeSpans = nil
	fc.typeSpans = nil
	fc.blockQNs = nil
}

// EnclosingScopeAt 返回包含 [start,end] 的最内层作用域元素。
func (fc *FileContext) EnclosingScopeAt(start, end int) *model.CodeElement {
	fc.spanOnce.Do(fc.buildSpanIndex)
	return innermostSpanAt(fc.scopeSpans, start, end)
}

// EnclosingTypeAt 返回包含 [start,end] 的最内层类/结构体元素。
func (fc *FileContext) EnclosingTypeAt(start, end int) *model.CodeElement {
	fc.spanOnce.Do(fc.buildSpanIndex)
	return innermostSpanAt(fc.typeSpans, start, end)
}

// BlockQNAt 返回起止区间完全匹配的 ScopeBlock QN。
func (fc *FileContext) BlockQNAt(start, end int) string {
	fc.spanOnce.Do(fc.buildSpanIndex)
	return fc.blockQNs[blockSpanKey{start: start, end: end}]
}

// innermostSpanAt 返回包含 [start,end] 的最内层区间。
// 区间按起点升序（同起点外层在前），parent 链接到最近的外层区间。
func innermostSpanAt(spans []scopeSpan, start, end int) *model.CodeElement {
	// 起点不超过 start 的最后一个区间即最深的候选。
	i := sort.Search(len(spans), func(i int) bool { return spans[i].start > start }) - 1
	for ; i >= 0; i = spans[i].parent {
		if spans[i].end >= end {
			return spans[i].elem
		}
	}
	return nil
}

// buildSpanIndex 构建区间索引：按起点升序（同起点外层在前），
// 并用栈计算每个区间最近的外层区间。
func (fc *FileContext) buildSpanIndex() {
	fc.blockQNs = make(map[blockSpanKey]string)
	for _, entry := range fc.BaseFileContext.Definitions() {
		if entry.Node == nil {
			continue
		}
		s, e := entry.Node.StartByte(), entry.Node.EndByte()
		switch entry.Element.Kind {
		case model.ScopeBlock:
			fc.blockQNs[blockSpanKey{start: s, end: e}] = entry.Element.QualifiedName
		case model.Class, model.Struct:
			fc.typeSpans = append(fc.typeSpans, scopeSpan{start: s, end: e, parent: -1, elem: entry.Element})
		}
		if helper.IsScopeContainer(entry.Element.Kind) {
			fc.scopeSpans = append(fc.scopeSpans, scopeSpan{start: s, end: e, parent: -1, elem: entry.Element})
		}
	}
	buildSpanParents(fc.scopeSpans)
	buildSpanParents(fc.typeSpans)
}

// buildSpanParents 按起点升序排序并用栈填充 parent（最近的外层区间）。
func buildSpanParents(spans []scopeSpan) {
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end > spans[j].end
	})
	stack := make([]int, 0, 16)
	for i := range spans {
		cur := spans[i]
		for len(stack) > 0 && spans[stack[len(stack)-1]].end < cur.start {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			if spans[top].end >= cur.end {
				spans[i].parent = top
			}
		}
		stack = append(stack, i)
	}
}
