package core

import (
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
)

// ImportInfo 描述文件中的一个导入声明。
type ImportInfo struct {
	// RawImportPath 导入的原始路径（如 "java.util.List"）。
	RawImportPath string

	// Alias 导入的短名（如 "List"）。
	Alias string

	// Kind 导入声明的目标元素类型（Class/Constant/Package）。
	Kind model.ElementKind

	// Location 导入声明位置。
	Location *model.Location

	// Attrs 语言专属属性（core 不解释其语义）。
	// 约定 key 使用语言前缀，避免跨语言冲突：
	//   - Java:  "java.import.is_wildcard" (bool)
	//   - C/C++: "cpp.include.is_system"   (bool)
	Attrs map[string]any
}

// GetAttr 读取语言专属属性；不存在时返回 nil。
func (i *ImportInfo) GetAttr(key string) any {
	if i == nil || i.Attrs == nil {
		return nil
	}
	return i.Attrs[key]
}

// SetAttr 写入语言专属属性（Attrs 为 nil 时自动初始化）。
func (i *ImportInfo) SetAttr(key string, value any) {
	if i.Attrs == nil {
		i.Attrs = make(map[string]any)
	}
	i.Attrs[key] = value
}

// BoolAttr 读取布尔属性；不存在或类型不符时返回 false。
func (i *ImportInfo) BoolAttr(key string) bool {
	v, _ := i.GetAttr(key).(bool)
	return v
}

// FileContext 描述单个源文件的符号定义集合与索引。
//
// 分层设计：core 只保留语言无关契约，通用索引/去重机制由 BaseFileContext 提供；
// 语言专属能力由各语言包定义可选能力接口（如 x/java/context.PackageAwareFileContext、
// cppctx.NamespaceAware），core 接口本身不含任何语言概念。
type FileContext interface {
	// FilePath 文件路径（相对项目根）。
	FilePath() string

	// SetFilePath 设置文件路径（引擎路径相对化时调用）。
	SetFilePath(path string)

	// Root 语法树根节点（供 query 遍历/提取器使用）。
	Root() coreast.Node

	// SetRoot 设置语法树根节点。
	SetRoot(root coreast.Node)

	// SourceBytes 源文件字节内容（供 AST 文本切片）。
	SourceBytes() *[]byte

	// SetSourceBytes 设置源文件字节内容。
	SetSourceBytes(b *[]byte)

	// Definitions 本文件收集的定义。
	Definitions() []*DefinitionEntry

	// AddDefinition 注册一个定义并更新索引。
	AddDefinition(def *DefinitionEntry)

	// Imports 导入表：短名 -> 导入信息列表（同名可多条）。
	Imports() map[string][]*ImportInfo

	// AddImport 注册一个导入。
	AddImport(shortName string, info *ImportInfo)

	// FindByShortName 按短名返回定义（可能多个）。
	FindByShortName(name string) ([]*DefinitionEntry, bool)

	// FindByQualifiedName 按限定名返回定义。
	FindByQualifiedName(qn string) (*DefinitionEntry, bool)

	// FindByKind 按元素类型返回定义。
	FindByKind(kind model.ElementKind) ([]*DefinitionEntry, bool)
}

// FileIndexPolicy 是语言提供的文件级索引策略。
//
// 「声明/定义」是 C/C++ 概念：同键条目是否需要由定义替换声明、查找时是否定义优先，
// 均由语言实现判定；Java 等无此概念的语言不设置策略（不替换、全部视为定义）。
type FileIndexPolicy interface {
	// ShouldReplace 判断同键（QN+Kind）的新条目是否替换旧条目。
	ShouldReplace(old, new *DefinitionEntry) bool

	// IsDefinition 判断条目是否为「定义」（FindByQualifiedName 定义优先）。
	IsDefinition(entry *DefinitionEntry) bool
}

// DuplicateDefinitionKeeper 是语言可选能力：同键（QN+Kind）已存在时，
// 是否仍把新条目保留在**文件内定义列表**中。
//
// 仅用于文件内区间索引（如 C/C++ 条件编译同一函数在两个分支各定义一次时，
// 让两个 AST 节点都能映射到同一元素、各自产出动作关系）；全局索引与导出
// 仍按 QN+Kind+Path 去重，不会产生重复元素。
type DuplicateDefinitionKeeper interface {
	KeepDuplicateDefinition(old, new *DefinitionEntry) bool
}

// DefinitionReindexer 是语言可选能力：定义列表被**就地改写**后（QualifiedName/
// Kind/ParentQN 在收集后期被修正，如 Java 变量重挂作用域、Record 组件
// Variable→Field），按最终列表重建全部派生索引。
//
// 不重建会让 FindByQualifiedName/FindByKind 与 Definitions() 脱节：文件内
// 查找按旧 QN 未命中而回退全局主索引，跨文件同 QN（多模块同名类）时解析到
// 另一个文件的同名元素。语言收集器应在所有就地改写完成后调用一次。
type DefinitionReindexer interface {
	RebuildIndex()
}

// BaseFileContext 是 FileContext 的通用实现：提供索引/去重等语言无关机制。
// 语言实现内嵌本结构复用基础能力，可按需覆盖方法。
type BaseFileContext struct {
	filePath string

	root coreast.Node

	definitions []*DefinitionEntry

	imports map[string][]*ImportInfo

	sourceBytes *[]byte

	// 索引：短名 -> 定义（文件内消歧）。
	shortNameMap map[string][]*DefinitionEntry

	// 索引：限定名 -> 定义列表。
	// 同 QN 可对应多个 Kind（C/C++ 的 FUNCTION/FUNCTION_DECL、METHOD/METHOD_DECL），
	// 单值映射会让后注册者覆盖先注册者，查找结果随注册顺序变化；列表保留全部条目，
	// FindByQualifiedName 再按「定义优先」挑选。
	qualifiedNameMap map[string][]*DefinitionEntry

	// 索引：元素 kind -> 定义。
	kindMap map[model.ElementKind][]*DefinitionEntry

	// 索引：QN + "|" + Kind -> definitions 下标（声明/定义同键原地替换用）。
	declDefIndex map[string]int

	// policy 语言提供的声明/定义策略；nil 表示无声明概念。
	policy FileIndexPolicy
}

// NewBaseFileContext 创建一个空的 Base 文件上下文。
func NewBaseFileContext(filePath string, root coreast.Node, sourceBytes *[]byte) *BaseFileContext {
	return &BaseFileContext{
		filePath:         filePath,
		root:             root,
		imports:          make(map[string][]*ImportInfo),
		sourceBytes:      sourceBytes,
		definitions:      make([]*DefinitionEntry, 0),
		shortNameMap:     make(map[string][]*DefinitionEntry),
		qualifiedNameMap: make(map[string][]*DefinitionEntry),
		kindMap:          make(map[model.ElementKind][]*DefinitionEntry),
		declDefIndex:     make(map[string]int),
	}
}

// SetIndexPolicy 设置语言提供的文件级索引策略（声明/定义语义）。
func (fc *BaseFileContext) SetIndexPolicy(policy FileIndexPolicy) { fc.policy = policy }

// FilePath 返回文件路径。
func (fc *BaseFileContext) FilePath() string { return fc.filePath }

// SetFilePath 设置文件路径。
func (fc *BaseFileContext) SetFilePath(path string) { fc.filePath = path }

// Root 返回语法树根节点。
func (fc *BaseFileContext) Root() coreast.Node { return fc.root }

// SetRoot 设置语法树根节点。
func (fc *BaseFileContext) SetRoot(root coreast.Node) { fc.root = root }

// SourceBytes 返回源文件字节内容。
func (fc *BaseFileContext) SourceBytes() *[]byte { return fc.sourceBytes }

// SetSourceBytes 设置源文件字节内容。
func (fc *BaseFileContext) SetSourceBytes(b *[]byte) { fc.sourceBytes = b }

// Definitions 返回本文件定义列表（副本，避免调用方篡改内部切片）。
func (fc *BaseFileContext) Definitions() []*DefinitionEntry {
	return append([]*DefinitionEntry(nil), fc.definitions...)
}

// AddDefinition 注册一个定义并更新索引。
// 同 QN + Kind 的替换由 FileIndexPolicy 决定（C/C++：声明 → 定义原地替换）。
func (fc *BaseFileContext) AddDefinition(def *DefinitionEntry) {
	fc.ensureInit()
	key := def.Element.QualifiedName + "|" + string(def.Element.Kind)
	if idx, ok := fc.declDefIndex[key]; ok {
		old := fc.definitions[idx]
		if fc.policy != nil && fc.policy.ShouldReplace(old, def) {
			fc.definitions[idx] = def
			if list := fc.shortNameMap[old.Element.Name]; list != nil {
				for i, d := range list {
					if d == old {
						list[i] = def
						break
					}
				}
			}
			if list := fc.kindMap[def.Element.Kind]; list != nil {
				for i, d := range list {
					if d == old {
						list[i] = def
						break
					}
				}
			}
			if list := fc.qualifiedNameMap[def.Element.QualifiedName]; list != nil {
				for i, d := range list {
					if d == old {
						list[i] = def
						break
					}
				}
			}
		} else if keeper, ok := fc.policy.(DuplicateDefinitionKeeper); ok && keeper.KeepDuplicateDefinition(old, def) {
			// 同键的第二个定义（如条件编译两分支各定义一次）：保留为独立条目，
			// 供文件内区间索引把两个 AST 节点都映射到该元素；declDefIndex 仍指向
			// 首个条目，声明→定义替换语义不受影响，全局索引/导出按 QN+Kind+Path 去重。
			fc.definitions = append(fc.definitions, def)
			fc.shortNameMap[def.Element.Name] = append(fc.shortNameMap[def.Element.Name], def)
			fc.qualifiedNameMap[def.Element.QualifiedName] = append(fc.qualifiedNameMap[def.Element.QualifiedName], def)
			fc.kindMap[def.Element.Kind] = append(fc.kindMap[def.Element.Kind], def)
		}
		return
	}
	fc.declDefIndex[key] = len(fc.definitions)
	fc.definitions = append(fc.definitions, def)
	fc.shortNameMap[def.Element.Name] = append(fc.shortNameMap[def.Element.Name], def)
	fc.qualifiedNameMap[def.Element.QualifiedName] = append(fc.qualifiedNameMap[def.Element.QualifiedName], def)
	fc.kindMap[def.Element.Kind] = append(fc.kindMap[def.Element.Kind], def)
}

// RebuildIndex 按 Definitions() 的最终内容重建全部派生索引。
//
// 供语言收集器在就地改写元素标识（QN/Kind/ParentQN）后调用；保留 definitions
// 顺序与「同 QN+Kind 首条占 declDefIndex」语义，与增量 AddDefinition 一致。
func (fc *BaseFileContext) RebuildIndex() {
	fc.ensureInit()
	fc.declDefIndex = make(map[string]int, len(fc.definitions))
	fc.shortNameMap = make(map[string][]*DefinitionEntry, len(fc.definitions))
	fc.qualifiedNameMap = make(map[string][]*DefinitionEntry, len(fc.definitions))
	fc.kindMap = make(map[model.ElementKind][]*DefinitionEntry, len(fc.definitions))
	for i, def := range fc.definitions {
		elem := def.Element
		fc.shortNameMap[elem.Name] = append(fc.shortNameMap[elem.Name], def)
		fc.qualifiedNameMap[elem.QualifiedName] = append(fc.qualifiedNameMap[elem.QualifiedName], def)
		fc.kindMap[elem.Kind] = append(fc.kindMap[elem.Kind], def)
		key := elem.QualifiedName + "|" + string(elem.Kind)
		if _, exists := fc.declDefIndex[key]; !exists {
			fc.declDefIndex[key] = i
		}
	}
}

// Imports 返回导入表（副本，避免调用方篡改内部映射）。
func (fc *BaseFileContext) Imports() map[string][]*ImportInfo {
	out := make(map[string][]*ImportInfo, len(fc.imports))
	for k, v := range fc.imports {
		out[k] = v
	}
	return out
}

// AddImport 注册一个导入。
func (fc *BaseFileContext) AddImport(shortName string, info *ImportInfo) {
	fc.ensureInit()
	fc.imports[shortName] = append(fc.imports[shortName], info)
}

// FindByShortName 按短名返回定义（可能多个，返回副本）。
func (fc *BaseFileContext) FindByShortName(name string) ([]*DefinitionEntry, bool) {
	entries, ok := fc.shortNameMap[name]
	if !ok {
		return nil, false
	}
	return append([]*DefinitionEntry(nil), entries...), true
}

// FindByQualifiedName 按限定名返回定义（同 QN 多条目时定义优先）。
// 同 QN 可能对应 FUNCTION 与 FUNCTION_DECL 等多个条目：优先返回非声明条目，
// 纯声明符号（无对应定义）仍可命中。
func (fc *BaseFileContext) FindByQualifiedName(qn string) (*DefinitionEntry, bool) {
	entries, ok := fc.qualifiedNameMap[qn]
	if !ok || len(entries) == 0 {
		return nil, false
	}
	if fc.policy != nil {
		for _, e := range entries {
			if fc.policy.IsDefinition(e) {
				return e, true
			}
		}
	}
	return entries[0], true
}

// FindByKind 按元素类型返回定义（返回副本）。
func (fc *BaseFileContext) FindByKind(kind model.ElementKind) ([]*DefinitionEntry, bool) {
	entries, ok := fc.kindMap[kind]
	if !ok {
		return nil, false
	}
	return append([]*DefinitionEntry(nil), entries...), true
}

// ensureInit 为未走构造函数的零值 BaseFileContext 惰性初始化索引。
func (fc *BaseFileContext) ensureInit() {
	if fc.imports == nil {
		fc.imports = make(map[string][]*ImportInfo)
	}
	if fc.shortNameMap == nil {
		fc.shortNameMap = make(map[string][]*DefinitionEntry)
	}
	if fc.qualifiedNameMap == nil {
		fc.qualifiedNameMap = make(map[string][]*DefinitionEntry)
	}
	if fc.kindMap == nil {
		fc.kindMap = make(map[model.ElementKind][]*DefinitionEntry)
	}
	if fc.declDefIndex == nil {
		fc.declDefIndex = make(map[string]int)
	}
}
