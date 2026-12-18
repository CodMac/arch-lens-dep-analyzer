// Package extractor 实现 C/C++ 语言 core.Extractor 接口：
// 从单个文件提取静态结构关系（Import/Contain/Extend/Parameter/Return/TypeArg）
// 与动作关系（Call/Create/Cast/Assign/Use/Throw）。
package extractor

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// Extractor 实现 core.Extractor。
type Extractor struct {
	resolver core.SymbolResolver

	// includeIdxMu/includeIdxGC/includeIdx 按全局上下文缓存 include 路径索引：
	// 索引只依赖全局定义集，逐文件重建会重复复制并遍历全部定义（O(files×defs)）。
	includeIdxMu sync.Mutex
	includeIdxGC core.GlobalContext
	includeIdx   *fileIncludeIndex
}

// New 创建 C/C++ Extractor。
func New(resolver core.SymbolResolver) *Extractor {
	return &Extractor{resolver: resolver}
}

// resolveTypeAt 按使用位置解析类型；解析器未实现 ScopedTypeResolver 时退回 ResolveType。
func (e *Extractor) resolveTypeAt(gc core.GlobalContext, fCtx core.FileContext, node coreast.Node, symbol string) *model.CodeElement {
	if sr, ok := e.resolver.(core.ScopedTypeResolver); ok {
		return sr.ResolveTypeAt(gc, fCtx, node, symbol, model.Class)
	}
	return e.resolver.ResolveType(gc, fCtx, symbol, model.Class)
}

// Extract 提取指定文件（相对路径）的全部依赖关系。
func (e *Extractor) Extract(relPath string, gc core.GlobalContext) ([]*model.DependencyRelation, error) {
	return e.extract(relPath, gc, nil)
}

// ExtractTraced 是 Extract 的计时版本（core.TracedExtractor）。
func (e *Extractor) ExtractTraced(relPath string, gc core.GlobalContext, tr *profile.Trace) ([]*model.DependencyRelation, error) {
	return e.extract(relPath, gc, tr)
}

func (e *Extractor) extract(relPath string, gc core.GlobalContext, tr *profile.Trace) ([]*model.DependencyRelation, error) {
	fCtx, ok := gc.FileContext(relPath)
	if !ok {
		return nil, fmt.Errorf("file context not found: %s", relPath)
	}

	var rels []*model.DependencyRelation
	end := tr.Sub("extract.hierarchy")
	rels = append(rels, e.extractHierarchy(fCtx, gc)...)
	end()
	end = tr.Sub("extract.structural")
	rels = append(rels, e.extractStructural(fCtx, gc)...)
	end()
	end = tr.Sub("extract.actions")
	actionRels := e.extractActions(fCtx, gc)
	end()
	rels = append(rels, actionRels...)
	end = tr.Sub("extract.capture")
	rels = append(rels, deriveCaptures(actionRels)...)
	end()
	return rels, nil
}

// deriveCaptures 从 Lambda 的 USE/ASSIGN 推导 CAPTURE 关系：
// 目标为 Lambda 作用域之外的局部变量（非字段/枚举常量）即为闭包捕获。
func deriveCaptures(actionRels []*model.DependencyRelation) []*model.DependencyRelation {
	var out []*model.DependencyRelation
	seen := make(map[string]bool)
	for _, r := range actionRels {
		if r.Source == nil || r.Target == nil || r.Source.Kind != model.Lambda {
			continue
		}
		if r.Type != model.Use && r.Type != model.Assign {
			continue
		}
		if r.Target.Kind != model.Variable || r.Target.IsFormExternal {
			continue
		}
		// 目标位于 Lambda 自身作用域内（参数/局部变量）则非捕获。
		if strings.HasPrefix(r.Target.QualifiedName, r.Source.QualifiedName+helper.QNSep) {
			continue
		}
		key := r.Source.QualifiedName + "->" + r.Target.QualifiedName
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, &model.DependencyRelation{
			Type:     model.Capture,
			Source:   r.Source,
			Target:   r.Target,
			Location: r.Location,
			Mores:    map[string]interface{}{constants.RelRawText: r.Target.Name},
		})
	}
	return out
}

// =============================================================================
// 结构关系
// =============================================================================

// extractHierarchy 提取 Import（#include）与 Contain 关系。
func (e *Extractor) extractHierarchy(fCtx core.FileContext, gc core.GlobalContext) []*model.DependencyRelation {
	var rels []*model.DependencyRelation

	fileDef, ok := gc.FindByQualifiedName(fCtx.FilePath())
	if ok {
		fileSource := fileDef.Element
		// 项目内 include 的路径索引按全局上下文构建一次（避免每个文件都复制并扫描全部定义）。
		var fileIdx *fileIncludeIndex
		for _, imports := range fCtx.Imports() {
			for _, imp := range imports {
				if fileIdx == nil && !imp.BoolAttr(constants.ImportAttrIsSystem) {
					fileIdx = e.includeIndex(gc)
				}
				target := e.resolveInclude(gc, fCtx, imp, fileIdx)
				if target == nil {
					continue
				}
				mores := map[string]interface{}{
					constants.RelRawText:         imp.RawImportPath,
					constants.RelIncludeIsSystem: imp.BoolAttr(constants.ImportAttrIsSystem),
				}
				if imp.BoolAttr(constants.ImportAttrIsModule) {
					mores[constants.RelImportIsModule] = true
				}
				if imp.BoolAttr(constants.ImportAttrIsExport) {
					mores[constants.RelImportIsExport] = true
				}
				rels = append(rels, &model.DependencyRelation{
					Type:     model.Import,
					Source:   fileSource,
					Target:   target,
					Location: imp.Location,
					Mores:    mores,
				})
			}
		}
	}

	// Contain 按 (SourceQN, TargetQN, TargetKind) 去重：同一元素的多棵语法树条目
	// 只产一条；但声明/定义是不同 Kind 的两个元素，各自都应有父级入边，
	// 否则定义元素在拓扑中成为孤儿。
	seen := make(map[string]bool)
	for _, entry := range fCtx.Definitions() {
		if entry.ParentQN == "" {
			continue
		}
		// 父元素优先按本文件解析：跨文件同 QN 类型（各文件各有一个 Outer）时，
		// 全局查找只会返回其中一个，导致子元素全部挂到同一父元素上。
		parent, ok := fCtx.FindByQualifiedName(entry.ParentQN)
		if !ok {
			// 父级不在本文件：类外/跨文件定义，回退全局查找。
			parent, ok = gc.FindByQualifiedName(entry.ParentQN)
		}
		if !ok {
			continue
		}
		key := entry.ParentQN + "->" + string(entry.Element.Kind) + "|" + entry.Element.QualifiedName
		if seen[key] {
			continue
		}
		seen[key] = true
		rels = append(rels, &model.DependencyRelation{
			Type: model.Contain, Source: parent.Element, Target: entry.Element,
		})
	}
	return rels
}

// includeIndex 返回按全局上下文缓存的 include 路径索引（只读，构建一次）。
func (e *Extractor) includeIndex(gc core.GlobalContext) *fileIncludeIndex {
	e.includeIdxMu.Lock()
	defer e.includeIdxMu.Unlock()
	if e.includeIdx != nil && e.includeIdxGC == gc {
		return e.includeIdx
	}
	e.includeIdxGC = gc
	e.includeIdx = newFileIncludeIndex(gc)
	return e.includeIdx
}

// resolveInclude 解析 #include 目标：项目内头文件 → File 元素；系统头 → 外部符号。
func (e *Extractor) resolveInclude(gc core.GlobalContext, fCtx core.FileContext, imp *core.ImportInfo, fileIdx *fileIncludeIndex) *model.CodeElement {
	if !imp.BoolAttr(constants.ImportAttrIsSystem) {
		// 项目内头文件：优先同目录，再按路径后缀匹配已收集的 File 元素（相对项目根）。
		if target := fileIdx.lookup(imp.RawImportPath, fCtx.FilePath()); target != nil {
			return target
		}
	}
	return helper.NewExternalElement(model.File, imp.Alias, imp.RawImportPath)
}

// fileIncludeIndex 按 basename 分桶的 File 元素索引，用于 include 路径后缀匹配。
// 同一 basename 的候选保持 Definitions 原始顺序，命中语义与线性扫描一致。
type fileIncludeIndex struct {
	byBase map[string][]*model.CodeElement
}

// newFileIncludeIndex 从全局定义构建 File 元素索引。
func newFileIncludeIndex(gc core.GlobalContext) *fileIncludeIndex {
	idx := &fileIncludeIndex{byBase: make(map[string][]*model.CodeElement)}
	for _, def := range gc.Definitions() {
		if def.Element.Kind != model.File {
			continue
		}
		qn := strings.ReplaceAll(def.Element.QualifiedName, "\\", "/")
		base := qn
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		idx.byBase[base] = append(idx.byBase[base], def.Element)
	}
	return idx
}

// lookup 按 include 路径后缀匹配 File 元素。
// 相对 include（无目录分隔）优先命中包含文件所在目录的同名头文件，
// 与 C/C++ 预处理器「先查包含文件所在目录」的语义一致，避免跨目录同名头文件误命中。
func (idx *fileIncludeIndex) lookup(raw, fromFile string) *model.CodeElement {
	if idx == nil {
		return nil
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	fromFile = strings.ReplaceAll(fromFile, "\\", "/")
	base := raw
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	// 显式相对路径（./ ../）按包含文件所在目录归一化后再精确匹配。
	// 例：tests/common.h 的 `#include "../cJSON.c"` → cJSON.c。
	if (strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "../")) && fromFile != "" {
		dir := ""
		if i := strings.LastIndex(fromFile, "/"); i >= 0 {
			dir = fromFile[:i]
		}
		want := raw
		if dir != "" {
			want = dir + "/" + raw
		}
		want = path.Clean(want)
		for _, elem := range idx.byBase[base] {
			if strings.ReplaceAll(elem.QualifiedName, "\\", "/") == want {
				return elem
			}
		}
	}
	// 同目录优先。
	if !strings.Contains(raw, "/") && fromFile != "" {
		dir := ""
		if i := strings.LastIndex(fromFile, "/"); i >= 0 {
			dir = fromFile[:i]
		}
		want := raw
		if dir != "" {
			want = dir + "/" + raw
		}
		for _, elem := range idx.byBase[base] {
			if strings.ReplaceAll(elem.QualifiedName, "\\", "/") == want {
				return elem
			}
		}
	}
	suffix := "/" + raw
	for _, elem := range idx.byBase[base] {
		qn := strings.ReplaceAll(elem.QualifiedName, "\\", "/")
		if qn == raw || strings.HasSuffix(qn, suffix) {
			return elem
		}
	}
	return nil
}

// extractStructural 提取 Extend/Parameter/Return/TypeArg。
func (e *Extractor) extractStructural(fCtx core.FileContext, gc core.GlobalContext) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	// 条件编译两分支可对同一 QN+Kind 各注册一个定义条目（供动作区间索引把
	// 两个 AST 节点都映射到该元素）。结构性关系按元素身份产出，同 QN+Kind
	// 的重复条目只处理首个，避免签名/继承/类型依赖关系成倍重复。
	seenElem := make(map[string]bool)
	for _, entry := range fCtx.Definitions() {
		elem := entry.Element
		if elem.Extra == nil {
			continue
		}
		elemKey := elem.QualifiedName + "|" + string(elem.Kind)
		if seenElem[elemKey] {
			continue
		}
		seenElem[elemKey] = true
		mores := elem.Extra.Mores

		// 继承（C++ base_class_clause）
		if elem.Kind == model.Class || elem.Kind == model.Struct {
			if supers, ok := mores[constants.ClassSuperClass].([]string); ok {
				for _, s := range supers {
					// 嵌套基类 `Outer<T>::Inner` 需保留 `::Inner`，否则会被截断成外层 `Outer`。
					target := e.resolveTypeAt(gc, fCtx, entry.Node, helper.BaseClassName(s))
					if target == nil {
						continue
					}
					// 模板偏特化 `struct X : X<T,...>` 的基类与自身同 QN，跳过自环。
					if target.QualifiedName == elem.QualifiedName {
						continue
					}
					rels = append(rels, &model.DependencyRelation{
						Type: model.Extend, Source: elem, Target: target,
						Mores: map[string]interface{}{constants.RelRawText: s},
					})
				}
			}
		}

		// 友元（C++ friend 声明）
		if elem.Kind == model.Class || elem.Kind == model.Struct {
			rels = append(rels, e.extractFriendRels(fCtx, gc, elem, entry.Node)...)
		}

		// 函数签名（Parameter/Return）
		if isFunctionKind(elem.Kind) {
			rels = append(rels, e.extractSignatureRels(fCtx, gc, elem, entry.Node)...)
		}

		// 变量/字段类型（TypeArg + 类型 Use）
		rels = append(rels, e.extractTypeArgRels(fCtx, gc, elem, entry.Node)...)
	}
	return rels
}

// extractFriendRels 提取 C++ 友元关系：类 → 友元类型 / 友元函数。
func (e *Extractor) extractFriendRels(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node) []*model.DependencyRelation {
	if elem.Extra == nil {
		return nil
	}
	mores := elem.Extra.Mores
	var rels []*model.DependencyRelation

	if types, ok := mores[constants.ClassFriendTypes].([]string); ok {
		for _, t := range types {
			target := e.resolveTypeAt(gc, fCtx, node, t)
			if target == nil {
				continue
			}
			rels = append(rels, &model.DependencyRelation{
				Type: model.Friend, Source: elem, Target: target,
				Mores: map[string]interface{}{constants.RelRawText: t},
			})
		}
	}
	if funcs, ok := mores[constants.ClassFriendFunctions].([]string); ok {
		for _, f := range funcs {
			target := e.resolveFriendFunc(gc, fCtx, elem.QualifiedName, f)
			if target == nil {
				continue
			}
			rels = append(rels, &model.DependencyRelation{
				Type: model.Friend, Source: elem, Target: target,
				Mores: map[string]interface{}{constants.RelRawText: f},
			})
		}
	}
	return rels
}

// resolveFriendFunc 按 "名(签名)" 在类所在命名空间及上层作用域查找友元函数。
func (e *Extractor) resolveFriendFunc(gc core.GlobalContext, fCtx core.FileContext, classQN, text string) *model.CodeElement {
	for scope := helper.PkgOf(classQN); ; {
		if entry, ok := gc.FindByQualifiedName(helper.BuildQN(scope, text)); ok {
			return entry.Element
		}
		next := helper.PkgOf(scope)
		if next == scope {
			break
		}
		scope = next
	}
	if entries, ok := fCtx.FindByShortName(text); ok {
		for _, entry := range entries {
			if isFunctionKind(entry.Element.Kind) {
				return entry.Element
			}
		}
	}
	return nil
}

// templateParamSet 返回元素模板参数名集合（Dtype/TypeParam/N 等）。
func templateParamSet(mores map[string]any) map[string]bool {
	raw, _ := mores[constants.TemplateParams].(string)
	return helper.TemplateParamNames(raw)
}

// extractSignatureRels 提取 Parameter / Return 关系。
func (e *Extractor) extractSignatureRels(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	mores := elem.Extra.Mores
	tparams := templateParamSet(mores)

	if params, ok := mores[constants.FunctionParameters].([]string); ok {
		qnParams, _ := mores[constants.FunctionParametersWithQN].([]string)
		for i, p := range params {
			if p == "..." {
				continue
			}
			// 模板类型参数不是真实类型依赖，不产 PARAMETER 关系。
			if tparams[helper.BaseTypeName(paramTypeOnly(p))] {
				continue
			}
			var target *model.CodeElement
			if i < len(qnParams) {
				// WithQN 元素形如 "QN name"（命名参数），查找前剥离末尾参数名。
				if t := e.lookupTypeQN(gc, fCtx, paramTypeOnly(qnParams[i]), tparams); t != nil {
					target = t
				}
			}
			if target == nil {
				typePart := paramTypeOnly(p)
				target = e.resolveTypeAt(gc, fCtx, node, typePart)
			}
			// 参数类型不应是 namespace（如 `strm(sock, session)` 的 most-vexing-parse）。
			if target == nil || target.Kind == model.Namespace {
				continue
			}
			rels = append(rels, &model.DependencyRelation{
				Type: model.Parameter, Source: elem, Target: target,
				Mores: map[string]interface{}{constants.RelRawText: p},
			})
		}
	}

	if rt, ok := mores[constants.FunctionReturnType].(string); ok && rt != "" && rt != "void" {
		var target *model.CodeElement
		if tparams[helper.BaseTypeName(rt)] {
			return rels
		}
		if qn, ok := mores[constants.FunctionReturnTypeWithQN].(string); ok && qn != "" {
			target = e.lookupTypeQN(gc, fCtx, qn, tparams)
		}
		if target == nil {
			target = e.resolveTypeAt(gc, fCtx, node, rt)
		}
		if target != nil && target.Kind != model.Namespace {
			rels = append(rels, &model.DependencyRelation{
				Type: model.Return, Source: elem, Target: target,
				Mores: map[string]interface{}{constants.RelRawText: rt},
			})
		}
	}
	return rels
}

// isTypeDependencyTarget 判断 TYPE_ARG 目标是否为类型实体。
// 宏语句（CGRAPH_FUNCTION_BEGIN）、枚举常量（Enum::LAZY）等非类型符号可能被
// tree-sitter 当成类型名解析；它们不是类型依赖，不能产 TYPE_ARG。
func isTypeDependencyTarget(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Struct, model.Enum, model.Type,
		model.Interface, model.Trait, model.AnonymousClass, model.AnonymousStruct:
		return true
	}
	return false
}

// extractTypeArgRels 提取变量/字段的类型依赖（TypeArg）与模板实参。
func (e *Extractor) extractTypeArgRels(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	mores := elem.Extra.Mores
	tparams := templateParamSet(mores)

	var raw, qn string
	switch elem.Kind {
	case model.Variable:
		raw, _ = mores[constants.VariableRawType].(string)
		qn, _ = mores[constants.VariableTypeWithQN].(string)
	case model.Field:
		raw, _ = mores[constants.FieldRawType].(string)
		qn, _ = mores[constants.FieldTypeWithQN].(string)
	case model.Type:
		// typedef/using 底层类型也是类型依赖；concept 的 underlying 是约束
		// 表达式，匿名 struct 承载的底层不是可解析类型名，均跳过。
		if v, _ := mores[constants.TypeIsConcept].(bool); v {
			return nil
		}
		raw, _ = mores[constants.TypeUnderlying].(string)
		qn, _ = mores[constants.TypeUnderlyingWithQN].(string)
		if isAnonymousTypeText(raw) {
			return nil
		}
	default:
		return nil
	}
	if raw == "" {
		return nil
	}
	// 匿名内联类型（struct {..} / union {..} / enum {..}）：无 QN，不产类型依赖，
	// 否则回退解析会把定义体原文当成外部类型名（如 `{ int m1; int m2; }`）。
	if qn == "" && isAnonymousTypeText(raw) {
		return nil
	}
	// 模板类型参数不是真实类型依赖。raw 与 qn 都要检查：局部 typedef
	// （`typedef TypeParam Dtype;`）展开后 qn 才是模板参数名。
	if tparams[helper.BaseTypeName(raw)] || tparams[helper.BaseTypeName(qn)] {
		return nil
	}
	// 类型位实为项目内非类型符号（如宏语句 `defer(...)` 被误解析成变量类型，
	// 或 Windows 注解宏残留）：不产类型依赖。
	if sym := lookupAnySymbol(gc, fCtx, helper.BaseTypeName(raw)); sym != nil && !isTypeDependencyTarget(sym.Kind) {
		return nil
	}

	target := e.lookupTypeQN(gc, fCtx, qn, tparams)
	if target == nil {
		// typedef 展开为基本类型（`typedef int cJSON_bool;` 的 cJSON_bool）时，
		// qn 是 int 而 raw 仍是别名。此时回退按 raw 解析可命中别名元素，
		// 不能把基本类型当外部符号产 TYPE_ARG（会丢失对别名的依赖并产生噪音）。
		primitiveQN := qn != "" && e.resolver.IsPrimitive(helper.BaseTypeName(qn))
		// Binder 已解析出 QN 但源码集内无定义（外部符号，如 caffe.pb.h 不在源码集）：
		// 保留该 QN 作为外部符号，不能用原始短名重新解析（会丢掉命名空间）。
		// qn==raw 时说明未做归一化（基本类型/未解析短名），仍走原文解析。
		if qn != "" && qn != raw && !strings.Contains(qn, " ") && !primitiveQN {
			target = helper.NewExternalElement(model.Class, helper.BaseTypeName(qn), qn)
		} else {
			target = e.resolveTypeAt(gc, fCtx, node, raw)
		}
	}
	if target == nil || !isTypeDependencyTarget(target.Kind) {
		return nil
	}
	// 自引用（typedef struct X X;）不产关系。
	if target.QualifiedName == elem.QualifiedName {
		return nil
	}
	rels = append(rels, &model.DependencyRelation{
		Type: model.TypeArg, Source: elem, Target: target,
		Mores: map[string]interface{}{constants.RelRawText: raw},
	})

	// 模板实参：Foo<Bar, Baz> 的每个实参，含嵌套模板实参（vector<shared_ptr<X>> 的 X）。
	rels = append(rels, e.extractTemplateArgRels(fCtx, gc, elem, node, raw, tparams)...)
	return rels
}

// extractTemplateArgRels 递归提取模板实参依赖。
// 顶层实参各产一条 TYPE_ARG，并继续展开实参自身的模板实参，避免
// `vector<shared_ptr<Batch<Dtype>>>` 只命中 shared_ptr 而丢失内层 Batch。
func (e *Extractor) extractTemplateArgRels(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node, raw string, tparams map[string]bool) []*model.DependencyRelation {
	return e.extractTemplateArgRelsSeen(fCtx, gc, elem, node, raw, tparams, make(map[string]bool))
}

// extractTemplateArgRelsSeen 在递归展开中按 (目标 QN, 原文) 去重：
// `pair<list<X>::iterator, list<X>::iterator>` 的两个实参相同，内层 X 会被
// 展开两次，产出内容完全相同的 TYPE_ARG（无 Location 可区分出现次数）。
func (e *Extractor) extractTemplateArgRelsSeen(fCtx core.FileContext, gc core.GlobalContext, elem *model.CodeElement, node coreast.Node, raw string, tparams map[string]bool, seen map[string]bool) []*model.DependencyRelation {
	var rels []*model.DependencyRelation
	for _, arg := range helper.TemplateArgs(raw) {
		// 非类型实参（N - 1 / 1 / true / sizeof(T)）不是类型依赖。
		if helper.IsNonTypeTemplateArg(arg) {
			continue
		}
		if tparams[helper.BaseTypeName(arg)] {
			continue
		}
		// 精确 QN 命中非类型元素（如枚举常量 Enum::LAZY）：不是类型依赖。
		// resolveTypeAt 对未知限定名会退化成外部 CLASS，需先用符号表判定。
		if sym := lookupAnySymbol(gc, fCtx, helper.BaseTypeName(arg)); sym != nil && !isTypeDependencyTarget(sym.Kind) {
			continue
		}
		at := e.resolveTypeAt(gc, fCtx, node, arg)
		if at != nil && isTypeDependencyTarget(at.Kind) {
			key := at.QualifiedName + "\x00" + arg
			if !seen[key] {
				seen[key] = true
				rels = append(rels, &model.DependencyRelation{
					Type: model.TypeArg, Source: elem, Target: at,
					Mores: map[string]interface{}{constants.RelRawText: arg},
				})
			}
		}
		rels = append(rels, e.extractTemplateArgRelsSeen(fCtx, gc, elem, node, arg, tparams, seen)...)
	}
	return rels
}

// lookupAnySymbol 按精确 QN 查找任意元素（文件内优先，再查全局索引）。
// 用于识别被当作类型实参的非类型符号（枚举常量/宏/变量等）。
func lookupAnySymbol(gc core.GlobalContext, fCtx core.FileContext, qn string) *model.CodeElement {
	if qn == "" {
		return nil
	}
	if entry, ok := fCtx.FindByQualifiedName(qn); ok {
		return entry.Element
	}
	if entry, ok := gc.FindByQualifiedName(qn); ok {
		return entry.Element
	}
	return nil
}

// lookupTypeQN 按 QN 查找类型元素（含声明 kind 容忍）。
// 单大写字母 QN 可能是模板类型变量：只接受本文件内的真实类型，
// 避免模板参数 T 被其它文件的 struct T 污染。
func (e *Extractor) lookupTypeQN(gc core.GlobalContext, fCtx core.FileContext, qn string, tparams map[string]bool) *model.CodeElement {
	if qn == "" {
		return nil
	}
	// 模板类型参数不是真实类型依赖，不能绑定到其它文件的同名 typedef。
	if tparams[helper.BaseTypeName(qn)] {
		return nil
	}
	// 本文件内定义优先，避免跨文件同名 QN（多个样例各自定义 Color/Node/Widget）
	// 命中其它文件的类型。
	if entry, ok := fCtx.FindByQualifiedName(qn); ok {
		switch entry.Element.Kind {
		case model.Class, model.Struct, model.Enum, model.Type:
			return entry.Element
		}
	}
	if entry, ok := gc.FindByQualifiedName(qn); ok {
		if helper.IsTypeVariable(qn) && entry.Element.Path != fCtx.FilePath() {
			return nil
		}
		switch entry.Element.Kind {
		case model.Class, model.Struct, model.Enum, model.Type:
			return entry.Element
		}
	}
	return nil
}

// =============================================================================
// 动作关系
// =============================================================================

// maxASTDepth 是 AST 遍历的架构级深度上限。语法树深度由源码嵌套决定，
// 正常代码远低于该值；超限说明遇到了异常/畸形树，直接停止下钻以避免栈溢出。
const maxASTDepth = 512

// actionCtx 描述一次动作提取的上下文。
type actionCtx struct {
	resolver core.SymbolResolver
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
}

// resolveTypeAt 按使用位置解析类型（动作上下文版本）。
func (ac *actionCtx) resolveTypeAt(node coreast.Node, symbol string) *model.CodeElement {
	if sr, ok := ac.resolver.(core.ScopedTypeResolver); ok {
		return sr.ResolveTypeAt(ac.gc, ac.fCtx, node, symbol, model.Class)
	}
	return ac.resolver.ResolveType(ac.gc, ac.fCtx, symbol, model.Class)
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

func (ac *actionCtx) add(relType model.DependencyType, source, target *model.CodeElement, node coreast.Node, mores map[string]interface{}) {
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
		Mores:    mores,
	}
	ac.rels = append(ac.rels, rel)
}

// handleCall 处理函数调用。
func (ac *actionCtx) handleCall(node coreast.Node) {
	fn := node.ChildByFieldName("function")
	if fn == nil {
		return
	}
	// `this->operator!=(x)`：function 字段退化为 `this`，运算符名在 ERROR 子节点。
	// 交给 Resolver 按整个 call 节点归一化为 this->operatorX 成员调用。
	resolveNode := fn
	if _, ok := helper.ThisOperatorCall(node, *ac.fCtx.SourceBytes()); ok {
		resolveNode = node
	}
	// 链式调用 `f()(a)(b)`：外层 call_expression 的 function 是内层
	// call_expression，被调者是「内层调用的返回值」而非最内层函数。
	// 内层已产出 CALL，这里不能把整条链都记成对最内层函数的重复调用。
	if fn.Kind() == "call_expression" {
		return
	}
	// 间接调用 `(*f())()`：被调者是 f() 返回指针的解引用，静态目标未知；
	// 内层 f() 已单独产出 CALL，这里不重复记为对 f 的调用。
	if isDerefOfCall(fn, *ac.fCtx.SourceBytes()) {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	// `(T)(x)`：tree-sitter 把带括号操作数的 C 风格强转解析为 call_expression
	// （function 为 parenthesized_expression）。括号内是已知类型时语义为 CAST；
	// 外部名（如 `(std::signbit)(x)`）保持原样，避免把函数名误判成类型。
	if fn.Kind() == "parenthesized_expression" && fn.NamedChildCount() == 1 {
		inner := fn.NamedChild(0)
		if t := ac.resolver.ResolveAction(ac.gc, ac.fCtx, inner, model.Cast); t != nil &&
			isTypeElementKind(t.Kind) && !t.IsFormExternal {
			ac.add(model.Cast, source, t, inner, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(inner, *ac.fCtx.SourceBytes()),
				constants.RelAstKind: "call_expression",
			})
			return
		}
	}
	// static_cast<T>(x) 等显式转换：语义为 CAST 而非 CALL。
	if isCastCall(fn, *ac.fCtx.SourceBytes()) {
		target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, fn, model.Call)
		if target != nil && target.Kind != model.Primitive {
			ac.add(model.Cast, source, target, fn, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(fn, *ac.fCtx.SourceBytes()),
				constants.RelAstKind: "call_expression",
			})
		}
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, resolveNode, model.Call)
	// 目标解析为类型：说明这是转换/typedef 构造（如 const_cast<T>(x)），语义为 CAST。
	if target != nil && isTypeElementKind(target.Kind) {
		ac.add(model.Cast, source, target, resolveNode, map[string]interface{}{
			constants.RelRawText: helper.GetNodeContent(resolveNode, *ac.fCtx.SourceBytes()),
			constants.RelAstKind: "call_expression",
		})
		return
	}
	// 函数式宏调用：解析器对未知调用会兜底为外部函数，故在外部兜底时改判宏。
	// 宏不展开，但「使用了哪个宏」是真实依赖。
	if target == nil || target.IsFormExternal {
		if m := ac.lookupMacro(macroCallNameNode(fn)); m != nil {
			ac.add(model.Use, source, m, fn, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(fn, *ac.fCtx.SourceBytes()),
				constants.RelAstKind: "call_expression",
			})
			return
		}
	}
	callMores := map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(resolveNode, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "call_expression",
	}
	// 经函数指针字段的间接调用：目标为方法槽，标记便于展示层区分直接/间接调用。
	if target != nil && target.Extra != nil {
		if slot, _ := target.Extra.Mores[constants.MethodIsFunctionPointerSlot].(bool); slot {
			callMores[constants.RelCallIsIndirect] = true
		}
	}
	ac.add(model.Call, source, target, resolveNode, callMores)
	ac.emitCallTemplateArgs(source, fn)
}

// isDerefOfCall 判断被调者是否是「函数调用结果指针的解引用」：
// `(*f())()` / `(*f(a))()` —— 括号包裹的 pointer_expression（operator `*`），
// 其操作数是 call_expression。此类间接调用的静态目标未知，不应记为对 f 的调用。
func isDerefOfCall(fn coreast.Node, src []byte) bool {
	n := fn
	for n != nil && n.Kind() == "parenthesized_expression" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	if n == nil || n.Kind() != "pointer_expression" {
		return false
	}
	op := n.ChildByFieldName("operator")
	if op == nil || strings.TrimSpace(op.Utf8Text(src)) != "*" {
		return false
	}
	arg := n.ChildByFieldName("argument")
	for arg != nil && arg.Kind() == "parenthesized_expression" && arg.NamedChildCount() == 1 {
		arg = arg.NamedChild(0)
	}
	return arg != nil && arg.Kind() == "call_expression"
}

// overloadableBinaryOps 是建模为成员 operator 重载的二元运算符。
// 赋值类运算符是 assignment_expression，不在此列。
var overloadableBinaryOps = map[string]bool{
	"+": true, "-": true, "*": true, "/": true, "%": true,
	"==": true, "!=": true, "<": true, ">": true, "<=": true, ">=": true,
	"&&": true, "||": true, "&": true, "|": true, "^": true, "<<": true, ">>": true,
}

// handleBinaryOp 解析二元运算符重载：a + b → 左操作数类型的 operator+。
func (ac *actionCtx) handleBinaryOp(node coreast.Node) {
	op := ""
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch == nil || ch.IsNamed() {
			continue
		}
		if overloadableBinaryOps[ch.Kind()] {
			op = ch.Kind()
			break
		}
	}
	if op == "" {
		return
	}
	sr, ok := ac.resolver.(core.BinaryOperatorResolver)
	if !ok {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := sr.ResolveBinaryOperator(ac.gc, ac.fCtx, node, op)
	if target == nil {
		return
	}
	ac.add(model.Call, source, target, node, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(node, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "binary_expression",
	})
}

// macroCallNameNode 提取成员式宏调用的宏名节点：链式调用 `obj.MACRO(args)`
// 的函数位是 field_expression（`... .MACRO`），其 field 才是宏名；限定调用
// `ns::MACRO(args)` 取末段标识符。其它形态原样返回。
func macroCallNameNode(fn coreast.Node) coreast.Node {
	if fn == nil {
		return nil
	}
	switch fn.Kind() {
	case "parenthesized_expression":
		// C 风格类型转换的「函数位」是括号包裹的类型名：`(RETURN_TYPE)(x)`。
		// 若括号内是单个标识符且其为源码集内宏，按宏使用处理。
		if fn.NamedChildCount() == 1 {
			if c := fn.NamedChild(0); c != nil && c.Kind() == "identifier" {
				return c
			}
		}
	case "field_expression":
		if f := fn.ChildByFieldName("field"); f != nil {
			return f
		}
	case "qualified_identifier":
		for i := fn.NamedChildCount() - 1; i >= 0; i-- {
			if c := fn.NamedChild(i); c != nil {
				switch c.Kind() {
				case "identifier", "field_identifier", "type_identifier":
					return c
				}
			}
		}
	}
	return fn
}

// lookupMacro 按短名查找宏元素（本文件优先）。宏 QN 为裸宏名。
func (ac *actionCtx) lookupMacro(node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	name := strings.TrimSpace(helper.GetNodeContent(node, *ac.fCtx.SourceBytes()))
	if name == "" || strings.ContainsAny(name, ".:-><(") {
		return nil
	}
	if entries, ok := ac.fCtx.FindByShortName(name); ok {
		for _, e := range entries {
			if e.Element.Kind == model.Macro {
				return e.Element
			}
		}
	}
	for _, def := range ac.gc.FindByShortName(name) {
		if def.Element.Kind == model.Macro {
			return def.Element
		}
	}
	return nil
}

// lookupObjectMacro 按短名查找对象式宏（排除函数式宏）。
// 裸标识符使用位置只可能是对象式宏：函数式宏名后无 `(` 时不是宏调用，
// 否则同名函数式宏（如 gtest 的 TEST）会被误判为使用。
func (ac *actionCtx) lookupObjectMacro(node coreast.Node) *model.CodeElement {
	m := ac.lookupMacro(node)
	if m == nil {
		return nil
	}
	if fn, _ := m.GetMores()[constants.MacroIsFunctionLike].(bool); fn {
		return nil
	}
	return m
}

// emitCallTemplateArgs 提取调用表达式模板实参的类型依赖（make_shared<Foo>() → TYPE_ARG Foo）。
func (ac *actionCtx) emitCallTemplateArgs(source *model.CodeElement, fn coreast.Node) {
	fn = callTemplateName(fn)
	if fn == nil {
		return
	}
	var args coreast.Node
	for i := 0; i < fn.NamedChildCount(); i++ {
		if c := fn.NamedChild(i); c != nil && c.Kind() == "template_argument_list" {
			args = c
			break
		}
	}
	if args == nil {
		return
	}
	var tparams map[string]bool
	if source != nil {
		tparams = templateParamSet(source.GetMores())
	}
	for i := 0; i < args.NamedChildCount(); i++ {
		arg := args.NamedChild(i)
		if arg == nil || arg.Kind() != "type_descriptor" {
			continue
		}
		raw := helper.GetNodeContent(arg, *ac.fCtx.SourceBytes())
		// 模板类型参数（含 TYPED_TEST 的 TypeParam）不是真实类型依赖。
		if tparams[helper.BaseTypeName(raw)] {
			continue
		}
		// 非类型实参（constexpr 变量如 `align_up<co::cache_line_size>`）：
		// 精确 QN 命中项目内非类型元素时跳过。
		if sym := lookupAnySymbol(ac.gc, ac.fCtx, helper.BaseTypeName(raw)); sym != nil && !isTypeDependencyTarget(sym.Kind) {
			continue
		}
		target := ac.resolveTypeAt(arg, raw)
		if target == nil || !isTypeDependencyTarget(target.Kind) {
			continue
		}
		ac.add(model.TypeArg, source, target, arg, map[string]interface{}{
			constants.RelRawText: raw,
		})
	}
}

// callTemplateName 定位调用目标中的模板函数/方法节点。
// 限定名（std::make_shared<Foo>）、成员调用（obj.method<Foo>）与显式
// template 消歧（obj.template dep<Foo>）会把 template_function/template_method
// 包在 qualified_identifier / field_expression / dependent_name 内。
func callTemplateName(fn coreast.Node) coreast.Node {
	if fn == nil {
		return nil
	}
	switch fn.Kind() {
	case "template_function", "template_method":
		return fn
	case "qualified_identifier", "field_expression", "dependent_name":
		for i := 0; i < fn.NamedChildCount(); i++ {
			c := fn.NamedChild(i)
			if c == nil || c.Kind() == "template_argument_list" {
				continue
			}
			if n := callTemplateName(c); n != nil {
				return n
			}
		}
	}
	return nil
}

// isTypeElementKind 判断元素是否为类型（转换目标 / typedef 构造）。
func isTypeElementKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Struct, model.Enum, model.Type:
		return true
	}
	return false
}

// isCastCall 判断调用目标是否为 C++ 显式转换（static_cast 等）。
func isCastCall(fn coreast.Node, src []byte) bool {
	if fn == nil || fn.Kind() != "template_function" {
		return false
	}
	name := fn.ChildByFieldName("name")
	if name == nil {
		return false
	}
	switch strings.TrimSpace(name.Utf8Text(src)) {
	case "static_cast", "dynamic_cast", "const_cast", "reinterpret_cast":
		return true
	}
	return false
}

// handleNew 处理 C++ new 表达式。
func (ac *actionCtx) handleNew(node coreast.Node) {
	t := node.ChildByFieldName("type")
	if t == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, t, model.Create)
	ac.add(model.Create, source, target, t, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(t, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "new_expression",
	})
	// new Foo(...) 的构造器调用：仅当存在真实构造器元素时才产 CALL。
	if args := node.ChildByFieldName("arguments"); args != nil {
		if target != nil {
			if ctor := ac.constructorOf(target, args.NamedChildCount()); ctor != nil {
				ac.add(model.Call, source, ctor, node, map[string]interface{}{
					constants.RelRawText: target.Name,
					constants.RelAstKind: "new_expression",
				})
			}
		}
	}
}

// constructorOf 解析与实参个数匹配的构造器元素。
// 仅 Class/Struct 有构造器语义；无显式构造器（隐式构造器 / typedef）返回 nil，
// 避免产指向不存在元素的 CALL（悬空）或 CALL→TYPE。
func (ac *actionCtx) constructorOf(t *model.CodeElement, argc int) *model.CodeElement {
	if t == nil || (t.Kind != model.Class && t.Kind != model.Struct) {
		return nil
	}
	qn := helper.BuildQN(t.QualifiedName, t.Name)
	entries, ok := ac.gc.FindOverloadCandidates(qn)
	if !ok {
		return nil
	}
	// 仅保留与类型定义同文件的构造器：跨文件同名类型（不同 TU 各自定义 Widget）
	// 的构造器 QN 相同，不过滤会把 new Widget() 错配到另一文件的构造器。
	sameFile := make([]*core.DefinitionEntry, 0, len(entries))
	for _, e := range entries {
		if e.Element != nil && e.Element.Path == t.Path {
			sameFile = append(sameFile, e)
		}
	}
	if e := pickConstructorOverload(sameFile, argc); e != nil {
		return e.Element
	}
	return nil
}

// pickConstructorOverload 按实参个数挑选构造器（定义优先，其次声明）。
// 尾部默认形参：形参个数 ≥ 实参个数仍为候选（元数据不保留 `= default`），
// 优先精确个数，其次取形参最少的多形参候选。
func pickConstructorOverload(entries []*core.DefinitionEntry, argc int) *core.DefinitionEntry {
	var exact, tail *core.DefinitionEntry
	tailParams := 0
	for _, e := range entries {
		params, _ := e.Element.Extra.Mores[constants.FunctionParameters].([]string)
		n := len(params)
		if n == argc {
			if e.Element.Kind != model.MethodDecl {
				return e
			}
			if exact == nil {
				exact = e
			}
			continue
		}
		if n > argc {
			better := tail == nil || n < tailParams ||
				(n == tailParams && e.Element.Kind != model.MethodDecl && tail.Element.Kind == model.MethodDecl)
			if better {
				tail = e
				tailParams = n
			}
		}
	}
	if exact != nil {
		return exact
	}
	if tail != nil {
		return tail
	}
	// 无参数信息：定义优先，否则首个。
	for _, e := range entries {
		if e.Element.Kind != model.MethodDecl {
			return e
		}
	}
	if len(entries) > 0 {
		return entries[0]
	}
	return nil
}

// handleCast 处理强转。
func (ac *actionCtx) handleCast(node coreast.Node) {
	t := node.ChildByFieldName("type")
	if t == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, t, model.Cast)
	// (void)x 是抑制未使用告警的惯用法，不是真实类型依赖。
	if target != nil && target.QualifiedName == "void" {
		return
	}
	ac.add(model.Cast, source, target, t, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(t, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "cast_expression",
	})
}

// handleAssign 处理赋值表达式。
func (ac *actionCtx) handleAssign(node coreast.Node) {
	left := node.ChildByFieldName("left")
	if left == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, left, model.Assign)
	// 下标/调用结果赋值（blob->mutable_cpu_data()[i] = v）会解析到方法。
	// 回退到基对象变量，避免产 ASSIGN→METHOD。
	if !isAssignTargetKind(target) {
		if root := assignRoot(left); root != nil && !root.Equal(left) {
			target = ac.resolver.ResolveAction(ac.gc, ac.fCtx, root, model.Assign)
		}
	}
	if !isAssignTargetKind(target) {
		return
	}
	op := ""
	if o := node.ChildByFieldName("operator"); o != nil {
		op = o.Utf8Text(*ac.fCtx.SourceBytes())
	}
	ac.add(model.Assign, source, target, left, map[string]interface{}{
		constants.RelRawText:        helper.GetNodeContent(left, *ac.fCtx.SourceBytes()),
		constants.RelAstKind:        "assignment_expression",
		constants.RelAssignOperator: op,
	})
}

// isAssignTargetKind 判断元素是否可作为赋值目标。
func isAssignTargetKind(e *model.CodeElement) bool {
	if e == nil {
		return false
	}
	return e.Kind == model.Variable || e.Kind == model.Field
}

// assignRoot 沿下标/调用/成员访问向下找到赋值的基对象节点。
// 例：blob->mutable_cpu_data()[i] → identifier(blob)。
func assignRoot(node coreast.Node) coreast.Node {
	cur := node
	for cur != nil {
		switch cur.Kind() {
		case "subscript_expression", "pointer_expression":
			cur = cur.ChildByFieldName("argument")
		case "parenthesized_expression":
			// parenthesized_expression 无字段名，取唯一具名子节点。
			if cur.NamedChildCount() == 0 {
				return nil
			}
			cur = cur.NamedChild(0)
		case "call_expression":
			cur = cur.ChildByFieldName("function")
		case "field_expression":
			// `this->field` 本身就是赋值的基对象（字段）；继续下钻到 this 会
			// 丢失字段，导致 `this->field[i] = v` 漏产 ASSIGN。
			if arg := cur.ChildByFieldName("argument"); arg != nil && (arg.Kind() == "this" || arg.Kind() == "this_expression") {
				return cur
			}
			cur = cur.ChildByFieldName("argument")
		case "binary_expression":
			// 指针算术解引用赋值 `*(p + i) = v`：基对象是左操作数 p。
			cur = cur.ChildByFieldName("left")
		case "update_expression":
			// `*(p++) = v` / `*(++p) = v`：基对象是自增/自减的操作数 p。
			cur = cur.ChildByFieldName("argument")
		default:
			return cur
		}
	}
	return nil
}

// handleInit 处理变量初始化（int x = expr; / Point p{...}）。
func (ac *actionCtx) handleInit(node coreast.Node) {
	decl := node.ChildByFieldName("declarator")
	value := node.ChildByFieldName("value")
	if decl == nil || value == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, decl, model.Assign)
	ac.add(model.Assign, source, target, decl, map[string]interface{}{
		constants.RelRawText:             helper.GetNodeContent(decl, *ac.fCtx.SourceBytes()),
		constants.RelAstKind:             "init_declarator",
		constants.RelAssignIsInitializer: true,
	})

	// 栈对象构造：T x(args) / T x{args} 调用构造器（与 new T(...) 同语义）。
	if value.Kind() != "argument_list" && value.Kind() != "initializer_list" {
		return
	}
	p := node.Parent()
	if p == nil {
		return
	}
	typeNode := p.ChildByFieldName("type")
	if typeNode == nil {
		return
	}
	typ := ac.resolveTypeAt(typeNode, helper.GetNodeContent(typeNode, *ac.fCtx.SourceBytes()))
	if typ == nil {
		return
	}
	if ctor := ac.constructorOf(typ, value.NamedChildCount()); ctor != nil {
		ac.add(model.Call, source, ctor, node, map[string]interface{}{
			constants.RelRawText: typ.Name,
			constants.RelAstKind: "init_declarator",
		})
	}
}

// callWithArgsResolver 是可选能力：显式提供实参列表节点的调用解析。
// most vexing parse 的调用在语法上没有 call_expression，需要单独传入实参节点。
type callWithArgsResolver interface {
	ResolveActionWithArgs(gc core.GlobalContext, fc core.FileContext, node coreast.Node, args coreast.Node, relType model.DependencyType) *model.CodeElement
}

// handleVexingInit 处理 most vexing parse 形式的变量构造：
// `T x(Y(a, b));` 被 tree-sitter 解析为函数声明，语义是变量 x 用 Y(a, b) 初始化。
// 产出 Y 的 CALL 与各实参的 USE（collector 已把 x 重分类为 VARIABLE）。
func (ac *actionCtx) handleVexingInit(node coreast.Node) {
	decl := node.ChildByFieldName("declarator")
	typeNode, args, ok := helper.VexingInit(decl, *ac.fCtx.SourceBytes())
	if !ok {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	src := *ac.fCtx.SourceBytes()
	// 多参数形态的 typeNode 是声明的类型（T x(a, b)），按栈对象构造解析构造器；
	// 单参数形态的 typeNode 是函数类型参数（T x(Y(a))），按被调者解析。
	var callee *model.CodeElement
	if p := typeNode.Parent(); p != nil && p.Kind() == "declaration" {
		typ := ac.resolveTypeAt(typeNode, helper.GetNodeContent(typeNode, src))
		callee = ac.constructorOf(typ, args.NamedChildCount())
	} else if ar, ok := ac.resolver.(callWithArgsResolver); ok {
		callee = ar.ResolveActionWithArgs(ac.gc, ac.fCtx, typeNode, args, model.Call)
	} else {
		callee = ac.resolver.ResolveAction(ac.gc, ac.fCtx, typeNode, model.Call)
	}
	// 被调者是函数式宏（`Container temp(EASTL_MOVE(a))`）：解析器兜底为外部
	// 函数时改判 USE→MACRO。
	if callee == nil || callee.IsFormExternal {
		if m := ac.lookupMacro(macroCallNameNode(typeNode)); m != nil {
			ac.add(model.Use, source, m, typeNode, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(typeNode, src),
				constants.RelAstKind: "call_expression",
			})
			callee = nil
		}
	}
	if callee != nil {
		ac.add(model.Call, source, callee, typeNode, map[string]interface{}{
			constants.RelRawText: helper.GetNodeContent(typeNode, src),
			constants.RelAstKind: "vexing_init",
		})
	}
	for i := 0; i < args.NamedChildCount(); i++ {
		p := args.NamedChild(i)
		if p == nil {
			continue
		}
		argType := p.ChildByFieldName("type")
		if argType == nil {
			continue
		}
		// 函数调用实参 f(...)：tree-sitter 把它解析为「返回 f 的函数类型参数」
		// （type + abstract_function_declarator），语义是 CALL f 而非 USE f。
		if isCallShapedArg(p) {
			target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, argType, model.Call)
			// 函数式宏（`T temp(EASTL_MOVE(a))`）：解析器对未知调用兜底为外部
			// 函数，故在外部兜底时改判 USE→MACRO，与普通调用表达式一致。
			if target == nil || target.IsFormExternal {
				if m := ac.lookupMacro(macroCallNameNode(argType)); m != nil {
					ac.add(model.Use, source, m, argType, map[string]interface{}{
						constants.RelRawText: helper.GetNodeContent(argType, src),
						constants.RelAstKind: "call_expression",
					})
					continue
				}
			}
			if target != nil {
				ac.add(model.Call, source, target, argType, map[string]interface{}{
					constants.RelRawText: helper.GetNodeContent(argType, src),
					constants.RelAstKind: "call_expression",
				})
			}
			continue
		}
		if target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, argType, model.Use); target != nil {
			ac.add(model.Use, source, target, argType, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(argType, src),
				constants.RelAstKind: "identifier",
			})
		}
	}
}

// isCallShapedArg 判断 most vexing parse 的实参参数声明是否是函数调用形态
// （`f()` / `f(a)`：type + abstract_function_declarator），而非裸名/限定名实参。
func isCallShapedArg(p coreast.Node) bool {
	if p == nil || p.ChildByFieldName("type") == nil {
		return false
	}
	for i := 0; i < p.NamedChildCount(); i++ {
		if ch := p.NamedChild(i); ch != nil && ch.Kind() == "abstract_function_declarator" {
			return true
		}
	}
	return false
}

// handleThrow 处理 throw 语句。
func (ac *actionCtx) handleThrow(node coreast.Node) {
	var arg coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		arg = node.NamedChild(i)
		break
	}
	if arg == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, arg, model.Throw)
	ac.add(model.Throw, source, target, arg, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(arg, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "throw_statement",
	})
}

// handleFieldInitializer 处理构造器成员初始化列表（: a(x), b(y)）。
// 语义为对成员字段的赋值。
func (ac *actionCtx) handleFieldInitializer(node coreast.Node) {
	field := node.NamedChild(0)
	if field == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	// 委托构造：`Delegating() : Delegating(0) {}` 的 field_initializer 目标是宿主类名
	// 本身（field_identifier 文本 == 类简名），语义为对同类另一构造器的调用。
	if field.Kind() == "field_identifier" && isConstructorElem(source) {
		if classQN, className, ok := classScopeOfCtor(source); ok &&
			strings.TrimSpace(field.Utf8Text(*ac.fCtx.SourceBytes())) == className {
			if target := ac.resolveDelegatingCtor(classQN, className, node); target != nil {
				ac.add(model.Call, source, target, node, map[string]interface{}{
					constants.RelRawText: helper.GetNodeContent(field, *ac.fCtx.SourceBytes()),
					constants.RelAstKind: "field_initializer",
				})
			}
			return
		}
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, field, model.Assign)
	// 基类初始化器（`StringObject(...) : String (str, n)`）不是对成员字段的赋值；
	// 裸名兜底还可能把它误解析成同名枚举常量。仅保留真正解析到变量/字段的目标。
	if !isAssignTargetKind(target) {
		return
	}
	ac.add(model.Assign, source, target, field, map[string]interface{}{
		constants.RelRawText:             helper.GetNodeContent(field, *ac.fCtx.SourceBytes()),
		constants.RelAstKind:             "field_initializer",
		constants.RelAssignIsInitializer: true,
	})
}

// isConstructorElem 判断元素是否为构造函数。
func isConstructorElem(e *model.CodeElement) bool {
	if e == nil {
		return false
	}
	v, _ := e.GetMores()[constants.FunctionIsConstructor].(bool)
	return v
}

// classScopeOfCtor 从构造器 QN（`A::B::B(...)`）推导宿主类 QN 与类简名。
func classScopeOfCtor(e *model.CodeElement) (classQN, className string, ok bool) {
	base := e.QualifiedName
	if i := strings.IndexByte(base, '('); i >= 0 {
		base = base[:i]
	}
	i := strings.LastIndex(base, "::")
	if i < 0 {
		return "", "", false
	}
	return base[:i], base[i+2:], true
}

// resolveDelegatingCtor 按实参个数在宿主类中挑选委托目标构造器（定义优先）。
func (ac *actionCtx) resolveDelegatingCtor(classQN, className string, node coreast.Node) *model.CodeElement {
	argc := 0
	if args := node.NamedChild(1); args != nil && args.Kind() == "argument_list" {
		argc = args.NamedChildCount()
	}
	entries, ok := ac.gc.FindOverloadCandidates(helper.BuildQN(classQN, className))
	if !ok {
		return nil
	}
	var best *model.CodeElement
	for _, e := range entries {
		if e.Element == nil || paramCountOf(e.Element) != argc {
			continue
		}
		if best == nil || (best.Kind == model.MethodDecl && e.Element.Kind == model.Method) {
			best = e.Element
		}
	}
	return best
}

// paramCountOf 返回函数元素的参数个数。
func paramCountOf(e *model.CodeElement) int {
	if e == nil {
		return 0
	}
	if v, ok := e.GetMores()[constants.FunctionParameters].([]string); ok {
		return len(v)
	}
	return 0
}

// handleDesignatedInit 处理指定初始化（P p{.x = 1}）的字段赋值。
// initializer_pair 的 field_designator 指明目标字段，语义为对成员字段的赋值。
func (ac *actionCtx) handleDesignatedInit(node coreast.Node) {
	designator := node.NamedChild(0)
	if designator == nil || designator.Kind() != "field_designator" {
		return
	}
	fieldName := ""
	for i := 0; i < designator.NamedChildCount(); i++ {
		if c := designator.NamedChild(i); c != nil && c.Kind() == "field_identifier" {
			fieldName = c.Utf8Text(*ac.fCtx.SourceBytes())
			break
		}
	}
	if fieldName == "" {
		return
	}
	typ := ac.declaredTypeOfInit(node)
	if typ == nil {
		return
	}
	target, ok := ac.gc.FindByQualifiedName(typ.QualifiedName + "::" + fieldName)
	if !ok || target.Element.Kind != model.Field {
		return
	}
	source := ac.sourceOf(node)
	ac.add(model.Assign, source, target.Element, designator, map[string]interface{}{
		constants.RelRawText:             helper.GetNodeContent(designator, *ac.fCtx.SourceBytes()),
		constants.RelAstKind:             "initializer_pair",
		constants.RelAssignIsInitializer: true,
	})
}

// declaredTypeOfInit 从 initializer_pair 向上找到所属声明并解析其类型。
func (ac *actionCtx) declaredTypeOfInit(node coreast.Node) *model.CodeElement {
	cur := node.Parent()
	for cur != nil && cur.Kind() != "init_declarator" {
		cur = cur.Parent()
	}
	if cur == nil {
		return nil
	}
	decl := cur.Parent()
	if decl == nil {
		return nil
	}
	typeNode := decl.ChildByFieldName("type")
	if typeNode == nil {
		return nil
	}
	return ac.resolveTypeAt(typeNode, helper.GetNodeContent(typeNode, *ac.fCtx.SourceBytes()))
}

// handleUsingDecl 处理 using 声明（using ns::f; / using Base::m;），
// 语义为声明作用域对目标符号的依赖（USE）。
func (ac *actionCtx) handleUsingDecl(node coreast.Node) {
	// `using namespace ns;` 是命名空间导入，目标是 Namespace 而非符号。
	if isNamespaceUsingDecl(node) {
		ac.handleUsingNamespace(node)
		return
	}
	var qual coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		if c := node.NamedChild(i); c != nil && c.Kind() == "qualified_identifier" {
			qual = c
			break
		}
	}
	if qual == nil {
		return
	}
	source := ac.scopeElementOf(node)
	if source == nil {
		return
	}
	// `using ns::Type;` 最常见的是导入类型。先按类型语义解析且只接受源码内类型，
	// 避免 `using ns::f;` 的函数被误判为外部类型。
	typeT := ac.resolveTypeAt(qual, helper.GetNodeContent(qual, *ac.fCtx.SourceBytes()))
	// 再按函数语义解析（using ns::f;），然后按值语义解析（using ns::v;）。
	// 变量 using 声明若先走 Call 会兜底产外部符号（ns2::v 被当外部函数），
	// 掩盖 Use 语义解析到的源码变量；故优先采用非外部结果。
	callT := ac.resolver.ResolveAction(ac.gc, ac.fCtx, qual, model.Call)
	useT := ac.resolver.ResolveAction(ac.gc, ac.fCtx, qual, model.Use)
	valid := func(e *model.CodeElement) bool { return e != nil && isUsingTargetKind(e.Kind) }
	var target *model.CodeElement
	switch {
	case typeT != nil && !typeT.IsFormExternal && isTypeElementKind(typeT.Kind):
		target = typeT
	case valid(callT) && !callT.IsFormExternal:
		target = callT
	case valid(useT) && !useT.IsFormExternal:
		target = useT
	case valid(callT):
		target = callT
	case valid(useT):
		target = useT
	default:
		return
	}
	ac.add(model.Use, source, target, node, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(qual, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "using_declaration",
	})
}

// isNamespaceUsingDecl 判断是否为 `using namespace ns;`（含 namespace 关键字）。
func isNamespaceUsingDecl(node coreast.Node) bool {
	for i := 0; i < node.ChildCount(); i++ {
		if c := node.Child(i); c != nil && c.Kind() == "namespace" {
			return true
		}
	}
	return false
}

// handleUsingNamespace 处理 `using namespace ns;`：产声明作用域对目标命名空间的 USE。
// 项目内命名空间解析到源码元素，否则按外部命名空间兜底（不能误判为函数）。
func (ac *actionCtx) handleUsingNamespace(node coreast.Node) {
	var qual coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		c := node.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "qualified_identifier", "namespace_identifier", "identifier":
			qual = c
		}
		if qual != nil {
			break
		}
	}
	if qual == nil {
		return
	}
	source := ac.scopeElementOf(node)
	if source == nil {
		return
	}
	name := strings.TrimSpace(helper.GetNodeContent(qual, *ac.fCtx.SourceBytes()))
	// `using namespace ::ns;` 的前导 `::` 是全局作用域限定，不进入 QN：
	// 否则目标会变成不存在的 `::ns`，与元素 QN（无前导 `::`）口径不一致。
	name = strings.TrimPrefix(name, "::")
	if name == "" {
		return
	}
	target := ac.resolveNamespaceTarget(source, name)
	ac.add(model.Use, source, target, node, map[string]interface{}{
		constants.RelRawText: name,
		constants.RelAstKind: "using_declaration",
	})
}

// resolveNamespaceTarget 解析 `using namespace` 的目标命名空间：
// 先精确匹配；相对限定名（`using namespace detail::rapidxml;` 位于
// `boost::property_tree::xml_parser` 内）按当前命名空间逐级补前缀，
// 命中源码命名空间后返回其 QN，否则按外部符号兜底。
func (ac *actionCtx) resolveNamespaceTarget(source *model.CodeElement, name string) *model.CodeElement {
	if entry, ok := ac.gc.FindByQualifiedName(name); ok && entry.Element.Kind == model.Namespace {
		return entry.Element
	}
	if source != nil {
		ns := ""
		if v, ok := source.GetMores()[constants.NamespaceName].(string); ok {
			ns = v
		}
		// Namespace 元素自身的 mores 记录的是父命名空间，需用其 QN 作为起点。
		if source.Kind == model.Namespace {
			ns = source.QualifiedName
		}
		if ns == "" {
			ns = helper.PkgOf(source.QualifiedName)
		}
		for ns != "" {
			if entry, ok := ac.gc.FindByQualifiedName(helper.BuildQN(ns, name)); ok &&
				entry.Element.Kind == model.Namespace {
				return entry.Element
			}
			ns = helper.PkgOf(ns)
		}
	}
	return helper.NewExternalElement(model.Namespace, name, name)
}

// isUsingTargetKind 判断 using 声明可指向的元素种类。
func isUsingTargetKind(k model.ElementKind) bool {
	switch k {
	case model.Function, model.Method, model.FunctionDecl, model.MethodDecl,
		model.Variable, model.Field, model.EnumConstant, model.Type:
		return true
	}
	return false
}

// handleNamespaceAlias 处理命名空间别名（namespace na = ns;），
// 语义为声明作用域对目标命名空间的依赖（USE）。
func (ac *actionCtx) handleNamespaceAlias(node coreast.Node) {
	var rhs coreast.Node
	seenEq := false
	for i := 0; i < node.NamedChildCount(); i++ {
		c := node.NamedChild(i)
		if c == nil {
			continue
		}
		if seenEq {
			rhs = c
			break
		}
		if c.Kind() == "namespace_identifier" {
			seenEq = true
		}
	}
	// 目标既可为简单名（google），也可为限定名（boost::python）。
	if rhs == nil || (rhs.Kind() != "namespace_identifier" && rhs.Kind() != "nested_namespace_specifier") {
		return
	}
	source := ac.scopeElementOf(node)
	if source == nil {
		return
	}
	name := strings.TrimSpace(rhs.Utf8Text(*ac.fCtx.SourceBytes()))
	// `namespace a = ::ns;` 的前导 `::` 是全局作用域限定，不进入 QN。
	name = strings.TrimPrefix(name, "::")
	if name == "" {
		return
	}
	// 源码内命名空间解析到元素；外部命名空间（google/boost::python）兜底为外部
	// Namespace，与 `using namespace ns;` 一致，避免别名依赖被静默丢弃。
	var target *model.CodeElement
	if entry, ok := ac.gc.FindByQualifiedName(name); ok && entry.Element.Kind == model.Namespace {
		target = entry.Element
	} else {
		target = helper.NewExternalElement(model.Namespace, name, name)
	}
	ac.add(model.Use, source, target, node, map[string]interface{}{
		constants.RelRawText: name,
		constants.RelAstKind: "namespace_alias_definition",
	})
}

// scopeElementOf 定位声明语句的所属作用域（函数/方法/Lambda/块/字段/类/命名空间），
// 文件作用域回退到 File 元素。
func (ac *actionCtx) scopeElementOf(node coreast.Node) *model.CodeElement {
	if best := innermostSpan(ac.scopes, node.StartByte(), node.EndByte()); best != nil {
		return best
	}
	if entry, ok := ac.gc.FindByQualifiedName(ac.fCtx.FilePath()); ok {
		return entry.Element
	}
	return nil
}

// isScopeKind 判断元素是否可作为声明语句的所属作用域。
func isScopeKind(elem *model.CodeElement) bool {
	switch elem.Kind {
	case model.Function, model.Method, model.Lambda, model.ScopeBlock, model.Field,
		model.Class, model.Struct, model.Namespace:
		return true
	}
	return false
}

// handleUse 处理标识符使用（排除定义点/调用名/字段名/类型位置）。
func (ac *actionCtx) handleUse(node coreast.Node) {
	if !isUsePosition(node) {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, node, model.Use)
	if target == nil {
		// 对象式宏的使用：链接到 MACRO 元素。
		if m := ac.lookupObjectMacro(node); m != nil {
			ac.add(model.Use, source, m, node, map[string]interface{}{
				constants.RelRawText: helper.GetNodeContent(node, *ac.fCtx.SourceBytes()),
				constants.RelAstKind: "identifier",
			})
		}
		return
	}
	switch target.Kind {
	case model.Variable, model.Field, model.EnumConstant:
	default:
		return
	}
	ac.add(model.Use, source, target, node, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(node, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "identifier",
	})
}

// handleUseComposite 处理复合左值的使用（w.count / Color::RED）。
// 这类节点由 field_expression / qualified_identifier 整体解析，其内部 identifier 已被
// isUsePosition 排除，故需在此单独处理。
func (ac *actionCtx) handleUseComposite(node coreast.Node) {
	if !isCompositeUsePosition(node) {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, node, model.Use)
	if target == nil {
		return
	}
	switch target.Kind {
	case model.Variable, model.Field, model.EnumConstant:
	default:
		return
	}
	if source.QualifiedName == target.QualifiedName {
		return
	}
	ac.add(model.Use, source, target, node, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(node, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: node.Kind(),
	})
}

// isFieldDefaultValue 判断节点是否为 field_declaration 的默认成员初始化值。
// 类内 `static const T x = Enum::V;` 的 default_value 是真实使用位置，
// 而同一 field_declaration 的 type/declarator 不是。
func isFieldDefaultValue(node coreast.Node) bool {
	p := node.Parent()
	if p == nil || p.Kind() != "field_declaration" {
		return false
	}
	dv := p.ChildByFieldName("default_value")
	return dv != nil && dv.Equal(node)
}

// isCompositeUsePosition 判定复合左值节点是否处于「使用」位置。
func isCompositeUsePosition(node coreast.Node) bool {
	p := node.Parent()
	if p == nil {
		return false
	}
	if p.Kind() == "field_declaration" {
		return isFieldDefaultValue(node)
	}
	switch p.Kind() {
	case "assignment_expression":
		// 赋值左侧由 handleAssign 处理，避免重复。
		if l := p.ChildByFieldName("left"); l != nil && l.Equal(node) {
			return false
		}
	case "init_declarator":
		// 声明器位置（变量名）非使用；value 位置（初始化表达式）是使用。
		if d := p.ChildByFieldName("declarator"); d != nil && d.Equal(node) {
			return false
		}
	case "declaration", "field_declaration", "parameter_declaration",
		"optional_parameter_declaration", "variadic_parameter_declaration", "variadic_declarator",
		"type_definition", "alias_declaration", "qualified_identifier",
		"call_expression", "field_expression", "template_argument_list",
		"base_class_clause", "namespace_definition", "using_declaration":
		return false
	}
	return true
}

// isUsePosition 判定 identifier 是否处于「使用」位置。
func isUsePosition(node coreast.Node) bool {
	p := node.Parent()
	if p == nil {
		return false
	}
	// 声明点（declarator 的 name）。
	if name := p.ChildByFieldName("name"); name != nil && name.Equal(node) {
		return false
	}
	// assignment_expression 的左侧由 handleAssign 处理，避免重复产 USE。
	if p.Kind() == "assignment_expression" {
		if l := p.ChildByFieldName("left"); l != nil && l.Equal(node) {
			return false
		}
	}
	// init_declarator 的 declarator 是声明点，value 是初始化表达式（使用）。
	if p.Kind() == "init_declarator" {
		if d := p.ChildByFieldName("declarator"); d != nil && d.Equal(node) {
			return false
		}
	}
	// range-for 的循环变量（`for (int v : xs)` 的 v）是声明点，不是使用。
	if p.Kind() == "for_range_loop" {
		if d := p.ChildByFieldName("declarator"); d != nil && d.Equal(node) {
			return false
		}
	}
	// field_declaration 的默认成员初始化值是使用位置，type/declarator 不是。
	if p.Kind() == "field_declaration" {
		return isFieldDefaultValue(node)
	}
	switch p.Kind() {
	case "declaration", "field_declaration", "parameter_declaration",
		"optional_parameter_declaration", "variadic_parameter_declaration",
		"variadic_declarator", "function_declarator", "structured_binding_declarator",
		"pointer_declarator", "reference_declarator", "array_declarator",
		"type_definition", "alias_declaration", "preproc_def", "preproc_function_def",
		"qualified_identifier", "namespace_definition", "template_parameter_list",
		"struct_specifier", "class_specifier", "enum_specifier", "enumerator",
		"call_expression", "field_expression", "lambda_expression",
		"preproc_ifdef", "preproc_if", "preproc_elif", "preproc_defined", "preproc_call":
		return false
	}
	// 类型位置（type 字段）。
	if t := p.ChildByFieldName("type"); t != nil && t.Equal(node) {
		return false
	}
	return true
}

// sourceOf 向上定位关系发起者（函数/方法/Lambda/块/字段/全局变量）。
// 局部变量不作为发起者：其声明内的动作（初始化表达式）归属所在函数，
// 与 Java「局部变量不是 source kind」语义一致。
func (ac *actionCtx) sourceOf(node coreast.Node) *model.CodeElement {
	return innermostSpan(ac.sources, node.StartByte(), node.EndByte())
}

// buildSpanIndexes 为文件定义构建「关系发起者」与「声明作用域」两套区间索引。
func buildSpanIndexes(fCtx core.FileContext) (sources, scopes []spanEntry) {
	for _, entry := range fCtx.Definitions() {
		if entry.Node == nil {
			continue
		}
		s, e := entry.Node.StartByte(), entry.Node.EndByte()
		item := spanEntry{start: s, end: e, elem: entry.Element}
		if isSourceKind(entry.Element) {
			sources = append(sources, item)
		}
		if isScopeKind(entry.Element) {
			scopes = append(scopes, item)
		}
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].start < sources[j].start })
	sort.Slice(scopes, func(i, j int) bool { return scopes[i].start < scopes[j].start })
	return sources, scopes
}

// innermostSpan 返回包含 [start,end] 的最小跨度元素。
// spans 按 start 升序，二分定位起点不超过 start 的前缀后向前扫描。
func innermostSpan(spans []spanEntry, start, end int) *model.CodeElement {
	hi := sort.Search(len(spans), func(i int) bool { return spans[i].start > start })
	var best *model.CodeElement
	bestSpan := -1
	for i := hi - 1; i >= 0; i-- {
		sp := spans[i]
		if end <= sp.end {
			if span := sp.end - sp.start; bestSpan < 0 || span < bestSpan {
				bestSpan, best = span, sp.elem
			}
		}
	}
	return best
}

func isSourceKind(elem *model.CodeElement) bool {
	switch elem.Kind {
	case model.Function, model.Method, model.Lambda, model.ScopeBlock, model.Field:
		return true
	case model.Variable:
		// 仅全局变量可作为关系发起者（其初始化表达式归属变量自身）。
		if elem.Extra == nil {
			return false
		}
		isGlobal, _ := elem.Extra.Mores[constants.VariableIsGlobal].(bool)
		return isGlobal
	}
	return false
}

// =============================================================================
// 辅助
// =============================================================================

// paramTypeOnly 从 "int x" 提取 "int"。
func paramTypeOnly(p string) string {
	p = helper.NormalizeTypeText(p)
	if i := strings.LastIndexAny(p, " \t"); i > 0 {
		candidate := strings.TrimSpace(p[i+1:])
		if candidate != "" && !strings.ContainsAny(candidate, "*&[]<>,()") {
			// 多词内置/限定类型（`const int`、`unsigned long`、`long long`）的
			// 末词是类型本身而非参数名，不能剥离，否则类型退化成 `const`。
			if builtinTypeWord[candidate] || candidate == "const" || candidate == "volatile" {
				return p
			}
			return strings.TrimSpace(p[:i])
		}
	}
	return p
}

// builtinTypeWord 是可能出现在多词类型末尾的内置类型关键字。
var builtinTypeWord = map[string]bool{
	"void": true, "bool": true, "char": true, "short": true, "int": true,
	"long": true, "float": true, "double": true, "signed": true, "unsigned": true,
	"wchar_t": true, "char8_t": true, "char16_t": true, "char32_t": true,
	"size_t": true, "ssize_t": true, "auto": true,
}

// isAnonymousTypeText 判断类型文本是否为匿名 struct/union/class/enum 定义
// （typedef struct { ... } Point; 的底层文本）。
func isAnonymousTypeText(s string) bool {
	s = strings.TrimSpace(s)
	for _, kw := range []string{"struct", "union", "class", "enum"} {
		if !strings.HasPrefix(s, kw) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(s, kw))
		return strings.HasPrefix(rest, "{") || strings.HasPrefix(rest, ":")
	}
	return false
}

func isFunctionKind(k model.ElementKind) bool {
	switch k {
	case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
		return true
	}
	return false
}
