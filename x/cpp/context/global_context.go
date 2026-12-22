package context

import (
	"sort"
	"strings"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// GlobalContext 是 C/C++ 的全局符号上下文。
//
// C/C++ 没有「包声明」：NAMESPACE 元素由 Collector 在遍历 namespace_definition 时创建，
// 故 RegisterFileContext 直接委托 Base，无需额外注册步骤。
type GlobalContext struct {
	*core.BaseGlobalContext

	// includeIdx 是 include 路径后缀索引（惰性构建，只读）：
	// suffix -> 以 "/"+suffix 结尾的文件路径。避免每次 include 解析都全量扫描文件集。
	includeOnce sync.Once
	includeIdx  map[string][]string

	// usingCache 记忆化 TransitiveUsingTarget 的结果（含否定结果）：
	// Binder/Extractor 对同一文件的同名类型会反复查询 include 闭包。
	usingMu    sync.RWMutex
	usingCache map[usingKey]string
}

type usingKey struct {
	file string
	name string
	ns   string
}

// NewGlobalContext 创建 C/C++ 全局上下文。
func NewGlobalContext(resolver core.SymbolResolver, builder core.SymbolBuilder) core.GlobalContext {
	return &GlobalContext{
		BaseGlobalContext: core.NewBaseGlobalContext(resolver, builder, NewDefinitionIndex(builder)),
	}
}

// VisibleDefinitions 返回 fromFile 可见的定义（实现 core.FileVisibility）。
//
// C/C++ 可见性近似规则：
//   - 本文件定义；
//   - 沿 include 边可达的文件定义（include 路径按「精确匹配 → 路径后缀匹配」解析）；
//   - 全局作用域（无 namespace）定义对所有文件可见。
//
// 宏展开、条件编译与 include 目录搜索不在建模范围内，故这是近似视图。
func (gc *GlobalContext) VisibleDefinitions(fromFile string) []*core.DefinitionEntry {
	files := gc.FileContexts()
	seen := make(map[string]bool)
	queue := []string{fromFile}
	var out []*core.DefinitionEntry

	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		if seen[path] {
			continue
		}
		seen[path] = true

		fc, ok := files[path]
		if !ok {
			continue
		}
		out = append(out, fc.Definitions()...)
		for _, imps := range fc.Imports() {
			for _, imp := range imps {
				if imp == nil {
					continue
				}
				for _, included := range gc.resolveInclude(imp.RawImportPath) {
					if !seen[included] {
						queue = append(queue, included)
					}
				}
			}
		}
	}

	// 全局作用域定义对所有文件可见（跨翻译单元符号在模型中视为全局）。
	for _, def := range gc.Definitions() {
		if seen[def.Element.Path] {
			continue
		}
		if isGlobalScope(def.Element) {
			out = append(out, def)
		}
	}
	return out
}

// ResolveInclude 把 include 原始路径解析为项目内文件路径（导出给 Resolver/Binder）。
func ResolveInclude(files map[string]core.FileContext, raw string) []string {
	return resolveInclude(files, raw)
}

// TransitiveUsingTarget 在 fromFile 的直接/传递 include 中查找 `using X;`
// 声明，返回与 useNS 命名空间匹配的目标限定名。
//
// 典型场景：blob.hpp 未展开 include，但经 common.hpp 的 `using std::string;`
// （位于 namespace caffe）可见 `string`；若只查本文件 using 会退化为全局短名，
// 误命中 gtest 的 testing::internal::string。
func TransitiveUsingTarget(gc core.GlobalContext, fromFile core.FileContext, name, useNS string) string {
	if fromFile == nil || name == "" {
		return ""
	}
	// 走语言实现的记忆化版本（Binder/Extractor 会重复查询同一文件的大量同名类型）。
	if c, ok := gc.(*GlobalContext); ok {
		return c.transitiveUsingTarget(fromFile, name, useNS)
	}
	return transitiveUsingTarget(gc, fromFile, name, useNS)
}

// transitiveUsingTarget 是带记忆化的语言实现版本。
func (gc *GlobalContext) transitiveUsingTarget(fromFile core.FileContext, name, useNS string) string {
	key := usingKey{file: fromFile.FilePath(), name: name, ns: useNS}
	gc.usingMu.RLock()
	if v, ok := gc.usingCache[key]; ok {
		gc.usingMu.RUnlock()
		return v
	}
	gc.usingMu.RUnlock()

	v := transitiveUsingTargetWith(gc, fromFile, name, useNS, gc.resolveInclude)

	gc.usingMu.Lock()
	if gc.usingCache == nil {
		gc.usingCache = make(map[usingKey]string)
	}
	gc.usingCache[key] = v
	gc.usingMu.Unlock()
	return v
}

func transitiveUsingTarget(gc core.GlobalContext, fromFile core.FileContext, name, useNS string) string {
	files := gc.FileContexts()
	fallback := func(raw string) []string { return resolveInclude(files, raw) }
	return transitiveUsingTargetWith(gc, fromFile, name, useNS, fallback)
}

func transitiveUsingTargetWith(gc core.GlobalContext, fromFile core.FileContext, name, useNS string, resolve func(string) []string) string {
	seen := map[string]bool{fromFile.FilePath(): true}
	queue := []core.FileContext{fromFile}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, imps := range cur.Imports() {
			for _, imp := range imps {
				if imp == nil {
					continue
				}
				for _, path := range resolve(imp.RawImportPath) {
					if seen[path] {
						continue
					}
					seen[path] = true
					inc, ok := gc.FileContext(path)
					if !ok {
						continue
					}
					ua, ok := inc.(UsingAware)
					if !ok {
						queue = append(queue, inc)
						continue
					}
					target, found := ua.UsingTypeAlias(name)
					if !found || target == "" {
						queue = append(queue, inc)
						continue
					}
					aliasNS, _ := ua.UsingAliasNamespace(name)
					if usingNamespaceVisible(aliasNS, useNS) {
						return target
					}
					queue = append(queue, inc)
				}
			}
		}
	}
	return ""
}

// usingNamespaceVisible 判断 using 声明所在命名空间 aliasNS 是否对 useNS 可见：
// 全局 using 对所有作用域可见；命名空间 using 对其自身及内层命名空间可见。
func usingNamespaceVisible(aliasNS, useNS string) bool {
	if aliasNS == "" {
		return true
	}
	return useNS == aliasNS || strings.HasPrefix(useNS, aliasNS+"::")
}

// resolveInclude 是语言上下文的后缀索引版本：首次调用时构建索引，之后 O(1) 查询。
func (gc *GlobalContext) resolveInclude(raw string) []string {
	raw = helper.NormalizePathSeparators(raw)
	if raw == "" {
		return nil
	}
	gc.includeOnce.Do(func() {
		idx := make(map[string][]string)
		for p := range gc.FileContexts() {
			for i := 0; i < len(p); i++ {
				if p[i] == '/' {
					suffix := p[i+1:]
					idx[suffix] = append(idx[suffix], p)
				}
			}
		}
		for k := range idx {
			sort.Strings(idx[k])
		}
		gc.includeIdx = idx
	})
	if _, ok := gc.FileContext(raw); ok {
		return []string{raw}
	}
	return gc.includeIdx[raw]
}

// resolveInclude 把 include 原始路径解析为项目内文件路径：
// 先精确匹配，再按路径后缀匹配（`base.h` 命中 `collector/base.h`）。
// 后缀匹配可能命中多个同名头文件，全部返回由调用方按集合处理。
func resolveInclude(files map[string]core.FileContext, raw string) []string {
	raw = helper.NormalizePathSeparators(raw)
	if raw == "" {
		return nil
	}
	if _, ok := files[raw]; ok {
		return []string{raw}
	}
	var matches []string
	suffix := "/" + raw
	for path := range files {
		if strings.HasSuffix(path, suffix) {
			matches = append(matches, path)
		}
	}
	return matches
}

// isGlobalScope 判断元素是否位于全局作用域（无任何词法外层：既不在 namespace，
// 也不是类/函数/块的成员）。用 EnclosingQN 而非 namespace 判定：类/函数内的成员
// 即使 namespace 为空也不属于全局作用域，不应跨翻译单元可见。
func isGlobalScope(elem *model.CodeElement) bool {
	if elem == nil {
		return true
	}
	return elem.EnclosingQN == ""
}
