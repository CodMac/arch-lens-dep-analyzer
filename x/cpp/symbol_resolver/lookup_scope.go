package symbol_resolver

import (
	"sort"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func usingNamespaces(fc core.FileContext) []string {
	if ua, ok := fc.(cppctx.UsingAware); ok {
		return ua.UsingNamespaces()
	}
	return nil
}

// usingQNMatches 判断源码元素 QN 是否命中 using 目标。
// using 目标可能是相对限定名（`using internal::f;`），源码 QN 带当前命名空间
// 前缀（`testing::internal::f(...)`），故除精确/前缀匹配外还接受 `::目标` 后缀。
func usingQNMatches(qn, target string) bool {
	if qn == target || strings.HasPrefix(qn, target+"(") {
		return true
	}
	return strings.HasSuffix(qn, helper.QNSep+target) ||
		strings.Contains(qn, helper.QNSep+target+"(")
}

// usingTarget 返回 using 声明引入的短名对应的目标限定名（成员/函数查找用）。
func usingTarget(fc core.FileContext, name string) string {
	if ua, ok := fc.(cppctx.UsingAware); ok {
		if t, found := ua.UsingAlias(name); found {
			return t
		}
	}
	return ""
}

// usingTypeTarget 返回 using 声明在类型位置引入的短名目标。
// 类体内的 `using Base::Base;` / `using Base::member;` 不是类型别名，必须排除，
// 否则裸类型名 `Response` 会被错解析为 `Response::Response`。
func usingTypeTarget(fc core.FileContext, name string) string {
	if ua, ok := fc.(cppctx.UsingAware); ok {
		if t, found := ua.UsingTypeAlias(name); found {
			return t
		}
	}
	return ""
}

// templateParamAt 判断 name 是否为 node 所在模板声明（类/函数模板）的参数。
// 模板类型参数（Dtype/TypeParam/N）不是真实类型依赖，解析时应返回 nil，
// 否则会被其它文件的同名 typedef 污染（如 caffe 的 Dtype）。
func templateParamAt(node coreast.Node, name string, src []byte) bool {
	if node == nil || name == "" {
		return false
	}
	for anc := node; anc != nil; anc = anc.Parent() {
		if anc.Kind() != "template_declaration" {
			continue
		}
		for i := 0; i < anc.NamedChildCount(); i++ {
			ch := anc.NamedChild(i)
			if ch == nil || ch.Kind() != "template_parameter_list" {
				continue
			}
			found := false
			for j := 0; j < ch.NamedChildCount(); j++ {
				p := ch.NamedChild(j)
				if p == nil {
					continue
				}
				if n := p.ChildByFieldName("name"); n != nil {
					found = true
					if strings.TrimSpace(n.Utf8Text(src)) == name {
						return true
					}
				}
			}
			if found {
				continue
			}
			// 退化：从参数文本解析（部分 grammar 无 name 字段）。
			if helper.TemplateParamNames(ch.Utf8Text(src))[name] {
				return true
			}
		}
	}
	return false
}

// templateParamAtElem 判断 name 是否为 node 所在模板声明的词法参数，或所在
// 作用域元素（如 TYPED_TEST 合成函数）声明的模板参数。
func (r *SymbolResolver) templateParamAtElem(fc core.FileContext, node coreast.Node, name string) bool {
	if name == "" {
		return false
	}
	if templateParamAt(node, name, *fc.SourceBytes()) {
		return true
	}
	if e := enclosingScope(fc, node); e != nil && e.Extra != nil {
		raw, _ := e.Extra.Mores[constants.TemplateParams].(string)
		return helper.TemplateParamNames(raw)[name]
	}
	return false
}

// lexicalTemplateParam 判断 name 是否为 node 所在模板声明的词法形参。
// 限定依赖名（`A::type` / `T::value`）的首段 A/T 同样是模板形参：
// 这类名字整体不可解析，不能因为带 `::` 就跳过依赖判定去跨文件查找。
func (r *SymbolResolver) lexicalTemplateParam(fc core.FileContext, node coreast.Node, name string) bool {
	if node == nil {
		return false
	}
	base := helper.BaseTypeName(name)
	if base == "" {
		return false
	}
	if r.templateParamAtElem(fc, node, base) {
		return true
	}
	if i := strings.Index(base, helper.QNSep); i > 0 {
		return r.templateParamAtElem(fc, node, strings.TrimSpace(base[:i]))
	}
	return false
}

// templateParamInMores 判断 name 是否为元素所在模板声明的形参。
// 变量/字段/形参/方法/别名元素在收集时记录了所属模板的形参
// （cpp.template.params），据此无需节点即可识别依赖类型。用于
// declaredTypeOf/returnTypeOf 这类只有元素、没有原始 AST 节点的场景，
// 避免多字母形参（Dtype/Allocator）被 lookupType 跨文件绑到同名真实类型。
func templateParamInMores(e *model.CodeElement, name string) bool {
	if e == nil || e.Extra == nil {
		return false
	}
	raw, _ := e.Extra.Mores[constants.TemplateParams].(string)
	if raw == "" {
		return false
	}
	params := helper.TemplateParamNames(raw)
	if len(params) == 0 {
		return false
	}
	base := helper.BaseTypeName(name)
	if base == "" {
		return false
	}
	if params[base] {
		return true
	}
	if i := strings.Index(base, helper.QNSep); i > 0 {
		return params[strings.TrimSpace(base[:i])]
	}
	return false
}

// dependentAliasAt 判断限定接收者名是否解析为「底层依赖模板形参」的源码别名。
// 例：`template<class A> struct S { using B = A; B::make(); }` 中 B 的底层是
// 形参 A；`B::make` 的实际宿主未知，不能退化成外部符号 `B::make`。
func (r *SymbolResolver) dependentAliasAt(fc core.FileContext, node coreast.Node, name string) bool {
	if r.lexicalTemplateParam(fc, node, name) {
		return true
	}
	base := helper.BaseTypeName(name)
	if base == "" {
		return false
	}
	if helper.IsTypeVariable(base) {
		return true
	}
	// 在词法作用域链与文件短名中寻找同名类型别名，判定其底层是否依赖形参。
	cands, _ := fc.FindByShortName(base)
	for _, scope := range r.scopeChain(fc, node) {
		cands = append(cands, localEntriesInScope(fc, scope, base)...)
	}
	for _, e := range cands {
		elem := e.Element
		if elem == nil || elem.Kind != model.Type || elem.Extra == nil {
			continue
		}
		u, _ := elem.Extra.Mores[constants.TypeUnderlyingWithQN].(string)
		if u == "" {
			continue
		}
		if templateParamInMores(elem, u) || helper.IsTypeVariable(helper.BaseTypeName(u)) {
			return true
		}
	}
	return false
}

// namespaceAt 返回节点所在元素的命名空间 QN（全局为空）。
func namespaceAt(fc core.FileContext, node coreast.Node) string {
	if e := enclosingScope(fc, node); e != nil {
		return e.NamespaceQN
	}
	return ""
}

// expandNamespaceAlias 若限定名的首段是命名空间别名，替换为目标命名空间。
// 例：alias_ns::inner::Deep → outer::middle::inner::Deep。
func expandNamespaceAlias(fc core.FileContext, qn string) string {
	if !strings.Contains(qn, helper.QNSep) {
		return qn
	}
	parts := strings.SplitN(qn, helper.QNSep, 2)
	if target := namespaceAliasTarget(fc, parts[0]); target != "" {
		return target + helper.QNSep + parts[1]
	}
	return qn
}

// namespaceAliasTarget 返回命名空间别名对应的目标命名空间名。
func namespaceAliasTarget(fc core.FileContext, name string) string {
	if ua, ok := fc.(cppctx.UsingAware); ok {
		if t, found := ua.NamespaceAlias(name); found {
			return t
		}
	}
	return ""
}

// lookupTypeAt 按使用位置查找类型：非限定名先沿词法作用域链查找，
// 再退回全局 lookupType（限定名/文件短名/全局短名）。
func (r *SymbolResolver) lookupTypeAt(rc *resolveCtx, node coreast.Node, name string) *model.CodeElement {
	key := rc.key("lookupType", node, name)
	if !rc.enter(key) {
		return nil
	}
	defer rc.leave(key)
	gc, fc := rc.gc, rc.fc
	// 模板形参不是真实类型依赖：它在当前模板内的实际类型未知，绝不能跨作用域/跨
	// 文件回退到同名类型。否则 `template<Allocator A> struct String` 内的 `A::alloc`
	// 会命中其它文件的 `using A = If<...>`（进而展开成毫不相关的类型），产生错误的
	// CALL/CAST/USE 目标。依赖限定名（`A::type`）的首段同样是形参，一并拦截。
	// 返回 nil 交给上层按「未知接收者」处理。
	if r.lexicalTemplateParam(fc, node, name) {
		return nil
	}
	if node != nil && !strings.Contains(name, helper.QNSep) {
		for _, scope := range r.scopeChain(fc, node) {
			// using 声明在声明所在作用域引入符号，优先于全局作用域（空 scope）。
			if scope == "" {
				target := usingTypeTarget(fc, name)
				if target == "" {
					// 本文件无 using 时，查传递 include 中命名空间匹配的 using。
					target = cppctx.TransitiveUsingTarget(gc, fc, name, namespaceAt(fc, node))
				}
				if target != "" && target != name {
					if t := r.lookupTypeAt(rc, node, target); t != nil {
						return t
					}
					// using 目标不在源码内：以目标限定名作为外部符号返回，
					// 不回退全局短名（否则会命中其它文件的同名类型）。
					return helper.NewExternalElement(model.Class, helper.BaseTypeName(target), target)
				}
			}
			qn := helper.BuildQN(scope, name)
			// 本文件内同作用域定义优先，避免命中其它文件的同名类型。
			for _, e := range localEntriesInScope(fc, scope, name) {
				if isTypeKind(e.Element.Kind) {
					return e.Element
				}
			}
			// 全局作用域：本文件短名优先于其它文件的全局精确 QN
			// （否则模板别名 Vec 会遮蔽本文件的 op::Vec）。
			if scope == "" {
				if entries, ok := fc.FindByShortName(name); ok {
					for _, e := range entries {
						if isTypeKind(e.Element.Kind) && !isLocalScopeQN(e.Element.EnclosingQN) {
							return e.Element
						}
					}
				}
			}
			// 局部作用域内的类型只在本文件可见，不能跨文件按 QN 回退。
			if isLocalScopeQN(scope) {
				continue
			}
			for _, entry := range gc.FindAllByQualifiedName(qn) {
				if isTypeKind(entry.Element.Kind) {
					return entry.Element
				}
			}
		}
	}
	return r.lookupType(gc, fc, name)
}

// lookupType 按限定名/短名查找类型元素。
func (r *SymbolResolver) lookupType(gc core.GlobalContext, fc core.FileContext, name string) *model.CodeElement {
	// 命名空间别名前缀展开：alias_ns::inner::Deep → outer::middle::inner::Deep。
	name = expandNamespaceAlias(fc, name)
	// 非限定名：本文件定义优先，避免跨文件同名类型互相污染。
	// 顺序：本文件全局作用域精确 QN → 本文件短名 → 全局精确 QN。
	// 文件短名必须先于全局精确 QN：否则其它文件的全局符号（如模板别名 Vec）
	// 会遮蔽本文件 namespace 内的同名类型（op::Vec）。
	if !strings.Contains(name, helper.QNSep) {
		for _, e := range localEntriesInScope(fc, "", name) {
			if isTypeKind(e.Element.Kind) {
				return e.Element
			}
		}
		if entries, ok := fc.FindByShortName(name); ok {
			for _, e := range entries {
				if isTypeKind(e.Element.Kind) && !isLocalScopeQN(e.Element.EnclosingQN) {
					return e.Element
				}
			}
		}
	}
	for _, entry := range gc.FindAllByQualifiedName(name) {
		if isTypeKind(entry.Element.Kind) {
			return entry.Element
		}
	}
	// 相对限定名：namespace app 内的 core::Base 实为 app::core::Base。
	if strings.Contains(name, helper.QNSep) {
		var namespaces []string
		if nfc, ok := fc.(cppctx.NamespaceAware); ok {
			namespaces = nfc.Namespaces()
		}
		for _, ns := range namespaces {
			if cand := helper.BuildQN(ns, name); cand != name {
				for _, entry := range gc.FindAllByQualifiedName(cand) {
					if isTypeKind(entry.Element.Kind) {
						return entry.Element
					}
				}
			}
		}
	}
	// 文件内短名优先（C 无 ns 时尤其重要）。函数内局部类型只在该函数内可见，
	// 不能作为本文件全局短名命中（避免无关函数里的 `using D = ...` 污染）。
	if entries, ok := fc.FindByShortName(name); ok {
		for _, e := range entries {
			if isTypeKind(e.Element.Kind) && !isLocalScopeQN(e.Element.EnclosingQN) {
				return e.Element
			}
		}
	}
	// using namespace 引入的命名空间：`using namespace caffe;` 后 `db::DB`
	// 应解析为 `caffe::db::DB`，`db` 本身也应解析为 `caffe::db`。
	// 放在文件内短名之后：同文件全局类型优先于 using 引入的同名类型。
	for _, ns := range usingNamespaces(fc) {
		cand := helper.BuildQN(ns, name)
		for _, entry := range gc.FindAllByQualifiedName(cand) {
			if isTypeKind(entry.Element.Kind) {
				return entry.Element
			}
		}
	}
	// 全局短名（跨文件）。按 QN 排序，避免同名类型命中依赖注册顺序。
	// 函数内局部类型不参与跨文件短名匹配。单大写字母名是模板类型变量（T/E/A…），
	// 只接受本文件内的真实类型，不能被其它文件的同名 typedef/using 污染
	// （与 LookupTypeQN 同口径）。
	for _, def := range r.sortedGlobalShortName(gc, name) {
		if isTypeKind(def.Element.Kind) && !isLocalScopeQN(def.Element.EnclosingQN) {
			if helper.IsTypeVariable(name) && def.Element.Path != fc.FilePath() {
				continue
			}
			return def.Element
		}
	}
	return nil
}

// localEntriesInScope 返回本文件内属于指定作用域 scope、短名为 name 的全部条目。
// 用于在作用域链查找时优先命中同文件定义，避免跨文件同名 QN 互相污染。
func localEntriesInScope(fc core.FileContext, scope, name string) []*core.DefinitionEntry {
	entries, ok := fc.FindByShortName(name)
	if !ok {
		return nil
	}
	// FindByShortName 已按短名过滤（e.Element.Name == name），故
	// BuildQN(e.ParentQN, name) == BuildQN(scope, name) 等价于父 QN 相同
	// （"::" 与空父级等价）。避免逐候选拼 QN 造成热路径开销。
	scope = normalizeParentQN(scope)
	var out []*core.DefinitionEntry
	for _, e := range entries {
		if normalizeParentQN(e.ParentQN) == scope {
			out = append(out, e)
		}
	}
	return out
}

// normalizeParentQN 把「无父级」的两种表示（空串与 "::"）归一。
func normalizeParentQN(qn string) string {
	if qn == "::" {
		return ""
	}
	return qn
}

// sortedByQN 返回按限定名排序的副本，消除跨文件同名符号对注册顺序的依赖。
func sortedByQN(defs []*core.DefinitionEntry) []*core.DefinitionEntry {
	out := append([]*core.DefinitionEntry(nil), defs...)
	sort.Slice(out, func(i, j int) bool {
		qi, qj := out[i].Element.QualifiedName, out[j].Element.QualifiedName
		if qi != qj {
			return qi < qj
		}
		// 同 QN（跨文件的前向声明 + 定义）：定义优先，避免同名声明遮蔽定义成员。
		di, dj := cppctx.IsDeclaration(out[i].Element), cppctx.IsDeclaration(out[j].Element)
		if di != dj {
			return !di
		}
		return out[i].Element.Path < out[j].Element.Path
	})
	return out
}

// lookupMember 在类型（含基类）中查找字段/枚举常量。
func (r *SymbolResolver) lookupMember(gc core.GlobalContext, fc core.FileContext, owner *model.CodeElement, name string) *model.CodeElement {
	for _, o := range r.typeChain(gc, fc, owner, 0) {
		qn := helper.BuildQN(o.QualifiedName, name)
		// 本文件内成员优先，避免跨文件同名类型的成员互相污染。
		for _, e := range localEntriesInScope(fc, o.QualifiedName, name) {
			switch e.Element.Kind {
			case model.Field, model.Variable, model.EnumConstant:
				return e.Element
			}
		}
		for _, entry := range gc.FindAllByQualifiedName(qn) {
			switch entry.Element.Kind {
			case model.Field, model.Variable, model.EnumConstant:
				return entry.Element
			}
		}
		// 无作用域枚举的枚举项注入直接外层类作用域：Caffe::CPU 命中 Caffe::Brew::CPU。
		if e := r.lookupInjectedEnumConstant(gc, fc, o.QualifiedName, name); e != nil {
			return e
		}
	}
	return nil
}

// lookupInjectedEnumConstant 查找无作用域枚举注入到 owner 作用域的枚举项。
// C++ 中无作用域枚举的枚举项注入其直接外层作用域（类/命名空间），
// 因此 `Caffe::CPU` 应命中 `Caffe::Brew::CPU`（Brew 非 enum class）。
func (r *SymbolResolver) lookupInjectedEnumConstant(gc core.GlobalContext, fc core.FileContext, ownerQN, name string) *model.CodeElement {
	if ownerQN == "" || name == "" {
		return nil
	}
	if entries, ok := fc.FindByShortName(name); ok {
		if e := r.matchInjectedEnumConstant(gc, entries, ownerQN, name); e != nil {
			return e
		}
	}
	return r.matchInjectedEnumConstant(gc, r.sortedGlobalShortName(gc, name), ownerQN, name)
}

// matchInjectedEnumConstant 在候选条目中找「直接外层作用域为 ownerQN 的无作用域枚举」的枚举项。
func (r *SymbolResolver) matchInjectedEnumConstant(gc core.GlobalContext, entries []*core.DefinitionEntry, ownerQN, name string) *model.CodeElement {
	for _, entry := range entries {
		e := entry.Element
		if e == nil || e.Kind != model.EnumConstant || e.Name != name {
			continue
		}
		enumQN := helper.PkgOf(e.QualifiedName)
		if enumQN == "" || helper.PkgOf(enumQN) != ownerQN {
			continue
		}
		for _, ee := range gc.FindAllByQualifiedName(enumQN) {
			if ee.Element == nil || ee.Element.Kind != model.Enum {
				continue
			}
			if ee.Element.Extra != nil {
				if scoped, _ := ee.Element.Extra.Mores[constants.EnumIsScoped].(bool); scoped {
					continue
				}
			}
			return e
		}
	}
	return nil
}

// lookupMemberFunc 在类型（含基类）中查找方法。
func (r *SymbolResolver) lookupMemberFunc(rc *resolveCtx, owner *model.CodeElement, name string, call *callInfo) *model.CodeElement {
	gc, fc := rc.gc, rc.fc
	for _, o := range r.typeChain(gc, fc, owner, 0) {
		// 本文件内成员函数优先。
		var localFuncs []*core.DefinitionEntry
		for _, e := range localEntriesInScope(fc, o.QualifiedName, name) {
			if isFunctionKind(e.Element.Kind) {
				localFuncs = append(localFuncs, e)
			}
		}
		if len(localFuncs) > 0 {
			if e := r.pickOverload(rc, localFuncs, call); e != nil {
				return e.Element
			}
		}
		qn := helper.BuildQN(o.QualifiedName, name)
		if entries, ok := gc.FindOverloadCandidates(qn); ok {
			if e := r.pickOverload(rc, entries, call); e != nil {
				return e.Element
			}
		}
	}
	return nil
}

// lookupConstructor 在类型中查找与实参个数匹配的构造器元素。
// 仅 Class/Struct 有构造器语义；typedef（TYPE）等返回 nil。
func (r *SymbolResolver) lookupConstructor(rc *resolveCtx, t *model.CodeElement, call *callInfo) *model.CodeElement {
	gc := rc.gc
	if t == nil || (t.Kind != model.Class && t.Kind != model.Struct) {
		return nil
	}
	qn := helper.BuildQN(t.QualifiedName, t.Name)
	entries, ok := gc.FindOverloadCandidates(qn)
	if !ok {
		return nil
	}
	// 仅保留与类型定义同文件的构造器：跨文件同名类型（如不同 TU 各自定义 Widget）
	// 的构造器 QN 相同，若不过滤会把 new Widget() 错配到另一文件的 Widget 构造器。
	// 构造器必在类体内声明（内联定义或声明），故同文件过滤不会漏掉头/源分离场景。
	sameFile := make([]*core.DefinitionEntry, 0, len(entries))
	for _, e := range entries {
		if e.Element != nil && e.Element.Path == t.Path {
			sameFile = append(sameFile, e)
		}
	}
	if e := r.pickOverload(rc, sameFile, call); e != nil {
		return e.Element
	}
	return nil
}

// externalTypeOf 按类型原文产外部类型元素（保留 :: 限定与原始形态）。
func (r *SymbolResolver) externalTypeOf(raw string) *model.CodeElement {
	raw = strings.TrimPrefix(helper.NormalizeTypeText(raw), "::")
	base := helper.BaseTypeName(raw)
	if base == "" || base == "?" {
		return nil
	}
	// 宏归一化按原始字节取文本可能残留宏包裹符号（`X)` / `X)*`），
	// 不是真实类型名；拒绝而非臆造。
	if !helper.IsValidQualifiedTypeName(base) {
		return nil
	}
	if r.IsPrimitive(base) {
		return &model.CodeElement{Name: base, QualifiedName: base, Kind: model.Primitive, IsFormExternal: true}
	}
	if helper.IsTypeVariable(base) {
		return nil
	}
	return helper.NewExternalElement(model.Class, base, raw)
}

// typeChainHasExternal 判断类型自身或其基类链上是否存在外部类型元素。
// 用于区分「成员确由外部基类提供」与「源码类型根本没有该成员（别名/依赖类型）」。
func (r *SymbolResolver) typeChainHasExternal(gc core.GlobalContext, fc core.FileContext, owner *model.CodeElement) bool {
	for _, o := range r.typeChain(gc, fc, owner, 0) {
		if o.IsFormExternal {
			return true
		}
		if o.Extra == nil {
			continue
		}
		// typeChain 只递归可解析的源码基类，外部基类会被跳过；此处补判：
		// 基类名非依赖且无法在源码中解析，则视为外部基类，成员可能由它提供。
		// 例：`struct Ext : std::vector<int>` 的 push_back 来自外部基类。
		// 依赖基类（`struct S : A`，A 为模板形参）不是具体外部类型，跳过，
		// 否则 S 上任意未知成员都会被当作外部方法。
		supers, _ := o.Extra.Mores[constants.ClassSuperClass].([]string)
		for _, s := range supers {
			base := helper.BaseTypeName(s)
			if base == "" || base == "?" {
				continue
			}
			if templateParamInMores(o, base) || helper.IsTypeVariable(base) {
				continue
			}
			if r.lookupType(gc, fc, base) == nil {
				return true
			}
		}
	}
	return false
}

// typeChain 返回类型自身及其基类链（广度优先，去环）。
func (r *SymbolResolver) typeChain(gc core.GlobalContext, fc core.FileContext, owner *model.CodeElement, depth int) []*model.CodeElement {
	return r.typeChainSeen(gc, fc, owner, depth, make(map[string]struct{}))
}

// typeChainSeen 是 typeChain 的实现：用已访问 QN 集合剪掉菱形/循环继承，
// 深度上限仍保留作为兜底。继承链在合法源码中远短于上限。
func (r *SymbolResolver) typeChainSeen(gc core.GlobalContext, fc core.FileContext, owner *model.CodeElement, depth int, seen map[string]struct{}) []*model.CodeElement {
	if owner == nil || depth > 8 {
		return nil
	}
	if _, ok := seen[owner.QualifiedName]; ok {
		return nil
	}
	seen[owner.QualifiedName] = struct{}{}
	out := []*model.CodeElement{owner}
	if owner.Extra == nil {
		return out
	}
	supers, _ := owner.Extra.Mores[constants.ClassSuperClass].([]string)
	for _, s := range supers {
		base := r.lookupType(gc, fc, helper.BaseTypeName(s))
		if base == nil || base.IsFormExternal || base.QualifiedName == owner.QualifiedName {
			continue
		}
		out = append(out, r.typeChainSeen(gc, fc, base, depth+1, seen)...)
	}
	return out
}

// lambdaElementOf 返回与给定 lambda_expression 节点位置一致的 Lambda 元素。
func lambdaElementOf(fc core.FileContext, node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	for _, entry := range fc.Definitions() {
		if entry.Element.Kind != model.Lambda || entry.Node == nil {
			continue
		}
		if entry.Node.Equal(node) {
			return entry.Element
		}
		// 动作遍历可能使用原始树/回补树，节点指针不同但字节区间一致
		// （投影等长），按区间兜底匹配。
		if entry.Node.StartByte() == node.StartByte() && entry.Node.EndByte() == node.EndByte() {
			return entry.Element
		}
		// 不同树对 lambda 尾部 `()` 的归属可能不同，导致 EndByte 不一致；
		// lambda 必以 `[` 开头，起始字节唯一，退化为按 StartByte 匹配。
		if entry.Node.StartByte() == node.StartByte() {
			return entry.Element
		}
	}
	return nil
}

// enclosingType 返回节点所属的类/结构体元素。
func enclosingType(fc core.FileContext, node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	start, end := node.StartByte(), node.EndByte()
	if sc, ok := fc.(cppctx.ScopeSpanAware); ok {
		return sc.EnclosingTypeAt(start, end)
	}
	var best *model.CodeElement
	bestSpan := -1
	for _, entry := range fc.Definitions() {
		k := entry.Element.Kind
		if k != model.Class && k != model.Struct {
			continue
		}
		if entry.Node == nil {
			continue
		}
		s, e := entry.Node.StartByte(), entry.Node.EndByte()
		if s <= start && end <= e {
			if span := e - s; bestSpan < 0 || span < bestSpan {
				bestSpan, best = span, entry.Element
			}
		}
	}
	return best
}

// =============================================================================
// 作用域链查找
// =============================================================================

// scopeChain 返回节点的词法作用域 QN 链（最内层 → 最外层 → ""）。
func (r *SymbolResolver) scopeChain(fc core.FileContext, node coreast.Node) []string {
	var chain []string
	// 控制流语句的条件/初始化/更新表达式不在语句体块内，但语句内声明的变量
	// （if/while/switch 条件声明、for 初始化变量）挂在语句体块下。此处把该块
	// 显式加入作用域链，避免退化为文件短名而误命中同名变量。
	for anc := node.Parent(); anc != nil; anc = anc.Parent() {
		if !isControlFlowKind(anc.Kind()) || !nodeInStatementHead(node, anc) {
			continue
		}
		if body := primaryBodyNode(anc); body != nil {
			if qn := blockQNByRange(fc, body); qn != "" {
				chain = append(chain, qn)
			}
		}
	}
	owner := enclosingScope(fc, node)
	if owner != nil {
		chain = append(chain, owner.QualifiedName)
		for scope := helper.PkgOf(owner.QualifiedName); scope != ""; {
			chain = append(chain, scope)
			next := helper.PkgOf(scope)
			if next == scope {
				break
			}
			scope = next
		}
	}
	chain = append(chain, "")
	return chain
}

// enclosingScope 返回节点所属的最内层作用域元素（函数/方法/类/Lambda/块）。
func enclosingScope(fc core.FileContext, node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	start, end := node.StartByte(), node.EndByte()
	if sc, ok := fc.(cppctx.ScopeSpanAware); ok {
		return sc.EnclosingScopeAt(start, end)
	}
	var best *model.CodeElement
	bestSpan := -1
	for _, entry := range fc.Definitions() {
		if !helper.IsScopeContainer(entry.Element.Kind) {
			continue
		}
		if entry.Node == nil {
			continue
		}
		s, e := entry.Node.StartByte(), entry.Node.EndByte()
		if s <= start && end <= e {
			if span := e - s; bestSpan < 0 || span < bestSpan {
				bestSpan, best = span, entry.Element
			}
		}
	}
	return best
}

// isLocalScopeQN 判断作用域 QN 是否为函数/方法/块/lambda 等局部作用域。
// 局部作用域内的名字只在本文件可见，不能跨文件按 QN 回退（不同文件的同名
// 函数如 main 会共享 QN，跨文件回退会命中其它文件的局部变量）。
func isLocalScopeQN(scope string) bool {
	return strings.Contains(scope, "(")
}

// lookupLocalVariable 仅沿词法作用域链查找局部变量（不跨文件、不查全局短名）。
// 用于判定「被调用者其实是局部可调用对象」，避免误产外部函数。
func (r *SymbolResolver) lookupLocalVariable(gc core.GlobalContext, fc core.FileContext, node coreast.Node, name string) *model.CodeElement {
	for _, scope := range r.scopeChain(fc, node) {
		// 本文件内同作用域局部变量优先。
		for _, e := range localEntriesInScope(fc, scope, name) {
			if e.Element.Kind == model.Variable {
				return e.Element
			}
		}
		if isLocalScopeQN(scope) {
			continue
		}
		qn := helper.BuildQN(scope, name)
		for _, entry := range gc.FindAllByQualifiedName(qn) {
			if entry.Element.Kind == model.Variable {
				return entry.Element
			}
		}
	}
	return nil
}

// lookupScopedSymbol 沿作用域链查找变量/字段/枚举常量。
func (r *SymbolResolver) lookupScopedSymbol(gc core.GlobalContext, fc core.FileContext, node coreast.Node, name string) *model.CodeElement {
	for _, scope := range r.scopeChain(fc, node) {
		// using 声明在声明所在作用域引入符号，优先于全局作用域（空 scope）。
		if scope == "" {
			if target := usingTarget(fc, name); target != "" && target != name {
				if elem := r.lookupScopedSymbol(gc, fc, node, target); elem != nil {
					return elem
				}
			}
		}
		qn := helper.BuildQN(scope, name)
		// 本文件内同作用域定义优先，避免命中其它文件的同名变量/字段/常量。
		for _, e := range localEntriesInScope(fc, scope, name) {
			switch e.Element.Kind {
			case model.Variable, model.Field, model.EnumConstant:
				return e.Element
			}
		}
		// 局部作用域（函数/方法/块/lambda）内的名字只在本文件可见，不能跨文件
		// 按 QN 回退：不同文件的同名函数（如 main）会共享 QN，跨文件回退会命中
		// 其它文件的局部变量（如两个文件各自 main 里的 datum）。
		if isLocalScopeQN(scope) {
			continue
		}
		for _, entry := range gc.FindAllByQualifiedName(qn) {
			switch entry.Element.Kind {
			case model.Variable, model.Field, model.EnumConstant:
				return entry.Element
			}
		}
		// 无作用域枚举的枚举项注入直接外层作用域（类/命名空间）。
		if e := r.lookupInjectedEnumConstant(gc, fc, scope, name); e != nil {
			return e
		}
	}
	// 文件内短名（同文件全局变量/字段）。
	if entries, ok := fc.FindByShortName(name); ok {
		for _, e := range entries {
			switch e.Element.Kind {
			case model.Variable, model.Field, model.EnumConstant:
				return e.Element
			}
		}
	}
	// 全局短名（跨文件全局变量/枚举常量）。按 QN 排序，避免命中依赖注册顺序。
	// 必须排除局部变量与类字段：它们不具全局可见性，按短名跨文件命中会
	// 把 `std::runtime_error(...)` 的 `std` 误解析为别的文件里的局部变量。
	for _, def := range r.sortedGlobalShortName(gc, name) {
		switch def.Element.Kind {
		case model.EnumConstant:
			return def.Element
		case model.Variable:
			if isGlobalVariable(def.Element) {
				return def.Element
			}
		}
	}
	return nil
}

// isGlobalVariable 判断变量是否为文件/全局作用域变量。
func isGlobalVariable(e *model.CodeElement) bool {
	if e == nil || e.Extra == nil {
		return false
	}
	isGlobal, _ := e.Extra.Mores[constants.VariableIsGlobal].(bool)
	return isGlobal
}

// lookupNamespaceSymbol 在命名空间接收者（ns::v）下查找变量/枚举常量。
// 只看 QN 前缀为 ns 的候选，保留 inline namespace 成员，避免全局短名污染。
func (r *SymbolResolver) lookupNamespaceSymbol(gc core.GlobalContext, ns *model.CodeElement, name string) *model.CodeElement {
	if ns == nil || ns.QualifiedName == "" {
		return nil
	}
	prefix := ns.QualifiedName + helper.QNSep
	for _, entry := range gc.FindAllByQualifiedName(helper.BuildQN(ns.QualifiedName, name)) {
		switch entry.Element.Kind {
		case model.Variable, model.Field, model.EnumConstant:
			return entry.Element
		}
	}
	for _, def := range r.sortedGlobalShortName(gc, name) {
		if !strings.HasPrefix(def.Element.QualifiedName, prefix) {
			continue
		}
		switch def.Element.Kind {
		case model.Variable, model.Field, model.EnumConstant:
			return def.Element
		}
	}
	return nil
}

// lookupNamespaceFunc 在命名空间接收者（ns::f）下查找函数。
// 只看 QN 前缀为 ns 的候选，保留 inline namespace 成员，避免全局短名污染。
func (r *SymbolResolver) lookupNamespaceFunc(rc *resolveCtx, ns *model.CodeElement, name string, call *callInfo) *model.CodeElement {
	gc := rc.gc
	if ns == nil || ns.QualifiedName == "" {
		return nil
	}
	if entries, ok := gc.FindOverloadCandidates(helper.BuildQN(ns.QualifiedName, name)); ok {
		if e := r.pickOverload(rc, entries, call); e != nil {
			return e.Element
		}
	}
	prefix := ns.QualifiedName + helper.QNSep
	var funcs []*core.DefinitionEntry
	for _, def := range gc.FindByShortName(name) {
		if isFunctionKind(def.Element.Kind) && strings.HasPrefix(def.Element.QualifiedName, prefix) {
			funcs = append(funcs, def)
		}
	}
	if len(funcs) > 0 {
		if e := r.pickOverload(rc, sortedByQN(funcs), call); e != nil {
			return e.Element
		}
	}
	return nil
}

// lookupAbsoluteFunc 按绝对 QN 查找函数（前导 `::` 限定全局作用域）。
// 不做当前命名空间前缀补全，避免 `::f` 命中当前命名空间里的同名函数。
func (r *SymbolResolver) lookupAbsoluteFunc(rc *resolveCtx, node coreast.Node, name string, call *callInfo) *model.CodeElement {
	gc, fc := rc.gc, rc.fc
	if name == "" {
		return nil
	}
	if entries, ok := gc.FindOverloadCandidates(name); ok {
		if e := r.pickOverload(rc, entries, call); e != nil {
			return e.Element
		}
	}
	scope := helper.PkgOf(name)
	short := helper.BaseTypeName(name)
	var funcs []*core.DefinitionEntry
	for _, e := range localEntriesInScope(fc, scope, short) {
		if isFunctionKind(e.Element.Kind) {
			funcs = append(funcs, e)
		}
	}
	if len(funcs) > 0 {
		if e := r.pickOverload(rc, funcs, call); e != nil {
			return e.Element
		}
	}
	return nil
}

// lookupScopedFunc 沿作用域链查找函数/方法。
func (r *SymbolResolver) lookupScopedFunc(rc *resolveCtx, node coreast.Node, name string, call *callInfo) *model.CodeElement {
	gc, fc := rc.gc, rc.fc
	for _, scope := range r.scopeChain(fc, node) {
		// using 声明在声明所在作用域引入符号，优先于全局作用域（空 scope）。
		if scope == "" {
			if target := usingTarget(fc, name); target != "" && target != name {
				if elem := r.lookupScopedFunc(rc, node, target, call); elem != nil {
					return elem
				}
			}
		}
		// 本文件内同作用域函数优先，避免命中其它文件的同名函数。
		var localFuncs []*core.DefinitionEntry
		for _, e := range localEntriesInScope(fc, scope, name) {
			if isFunctionKind(e.Element.Kind) {
				localFuncs = append(localFuncs, e)
			}
		}
		if len(localFuncs) > 0 {
			if e := r.pickOverload(rc, localFuncs, call); e != nil {
				return e.Element
			}
		}
		// 局部作用域内不能跨文件按 QN 回退（不同文件的同名函数共享 QN）。
		if isLocalScopeQN(scope) {
			continue
		}
		qn := helper.BuildQN(scope, name)
		if entries, ok := gc.FindOverloadCandidates(qn); ok {
			if e := r.pickOverload(rc, entries, call); e != nil {
				return e.Element
			}
		}
	}
	// 文件内短名（static 函数）。按类型/实参个数挑选重载。
	if entries, ok := fc.FindByShortName(name); ok {
		var funcs []*core.DefinitionEntry
		for _, e := range entries {
			if isFunctionKind(e.Element.Kind) {
				funcs = append(funcs, e)
			}
		}
		if len(funcs) > 0 {
			if e := r.pickOverload(rc, funcs, call); e != nil {
				return e.Element
			}
		}
	}
	// 全局短名（跨文件）。按 QN 排序后按类型/实参个数挑选重载，
	// 避免结果依赖注册顺序、忽略实参类型。
	var funcs []*core.DefinitionEntry
	for _, def := range gc.FindByShortName(name) {
		if isFunctionKind(def.Element.Kind) {
			funcs = append(funcs, def)
		}
	}
	if len(funcs) > 0 {
		if e := r.pickOverload(rc, sortedByQN(funcs), call); e != nil {
			return e.Element
		}
	}
	return nil
}

// =============================================================================
// 重载类型匹配
// =============================================================================

// typeSig 是形参/实参的类型签名：base 为 QN 或基本类型，其余为声明修饰。
