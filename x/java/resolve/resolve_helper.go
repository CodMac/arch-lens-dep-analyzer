// Package resolve 提供 Java 类型/符号/继承解析能力。
// 仅依赖 core/model 与 types/modelutil 等无环工具包。
package resolve

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
)

// IsScopeContainer 是否容器 kind。
// EnumConstant 也是容器：`A { ... }` 是枚举常量的匿名子类，其成员（字段/方法）
// 必须挂在常量之下（`枚举.A.方法()`），而不是平铺到枚举上再靠 `$N` 消歧。
func IsScopeContainer(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Interface, model.Enum, model.KAnnotation,
		model.Method, model.Lambda, model.ScopeBlock, model.AnonymousClass,
		model.EnumConstant:
		return true
	}
	return false
}

// PreciseResolve 根据 symbol 查找符号定义（4 级检索）。
// v2 中 GlobalContext 内部自加锁，此处不再持锁（避免嵌套锁死锁）。
func PreciseResolve(gc core.GlobalContext, fc core.FileContext, symbol string) []*core.DefinitionEntry {
	return preciseResolve(gc, fc, symbol, make(map[string][]*core.DefinitionEntry))
}

// preciseResolve 带记忆化：点分嵌套解析会对同一符号的所有前缀反复求值，
// 长点分名（几十段）下退化为指数级；memo 将每个符号的求值次数降为一次。
func preciseResolve(gc core.GlobalContext, fc core.FileContext, symbol string,
	memo map[string][]*core.DefinitionEntry) []*core.DefinitionEntry {
	if res, ok := memo[symbol]; ok {
		return res
	}
	// 先占位，防止异常自引用导致的环。
	memo[symbol] = nil
	res := preciseResolveUncached(gc, fc, symbol, memo)
	memo[symbol] = res
	return res
}

func preciseResolveUncached(gc core.GlobalContext, fc core.FileContext, symbol string,
	memo map[string][]*core.DefinitionEntry) []*core.DefinitionEntry {
	// 短符号，文件内查找
	if defs, ok := fc.FindByShortName(symbol); ok {
		return defs
	}

	// 短符号，升级为确切 QN，全局查找。
	// JLS §7.5.1：单类型导入遮蔽同包类型。若存在非通配符单类型导入，
	// 即便其 QN 未收录进 GlobalContext（外部库），也【不得回退】到同包/
	// 裸全局查找——直接返回 nil，由调用方（ResolveType）外部兜底用 import
	// 包前缀分配归属（如 io.r2dbc.spi.Parameter）。
	if imps, ok := fc.Imports()[symbol]; ok {
		found := false
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) {
				continue
			}
			found = true
			if def, defOK := gc.FindByQualifiedName(imp.RawImportPath); defOK {
				return []*core.DefinitionEntry{def}
			}
			// 静态导入的方法：import 路径不带参数列表（如 `...ValidationUtils.ensureNotBlank`），
			// 而方法 QN 含 `(参数)`，精确查找必然 miss；改用「去参 QN」的重载候选索引命中，
			// 否则裸名静态方法调用（`ensureNotBlank(x, "x")`）无法解析、CALL 丢失。
			if imp.Kind == model.Constant {
				if cands, ok := gc.FindOverloadCandidates(imp.RawImportPath); ok && len(cands) > 0 {
					return cands
				}
			}
		}
		if found {
			return nil
		}
	}

	// 短符号，包内查找
	pkgQN := gc.BuildQualifiedName(PackageNameOf(fc), symbol)
	if def, ok := core.FindByQualifiedNameScoped(gc, fc, pkgQN); ok {
		return []*core.DefinitionEntry{def}
	}

	// 短符号，升级为匹配式 QN，全局查找（通配符导入）
	for _, imps := range fc.Imports() {
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) {
				basePath := strings.TrimSuffix(imp.RawImportPath, "*")
				if def, ok := core.FindByQualifiedNameScoped(gc, fc, basePath+symbol); ok {
					return []*core.DefinitionEntry{def}
				}
			}
		}
	}
	if def, ok := core.FindByQualifiedNameScoped(gc, fc, symbol); ok {
		return []*core.DefinitionEntry{def}
	}

	// 点分嵌套名：Class.NestedInterface 形态（如 CodecConfigurer.DefaultCodecs）。
	// import 键是外层短名（CodecConfigurer），整串查 import 必然 miss；
	// 拆外层逐级解析：先按标准检索解析外层，再在解析 QN 下拼后缀查全局定义。
	if strings.Contains(symbol, ".") && isDottedIdentifierName(symbol) {
		if def := resolveDottedNested(gc, fc, symbol, memo); def != nil {
			return []*core.DefinitionEntry{def}
		}
	}

	return nil
}

// PreciseResolveType 与 PreciseResolve 检索顺序一致，但只接受类型类命中。
// 类型位置（参数/返回/泛型实参/继承/强转等）上，同文件的枚举常量/字段/变量
// 可能与被引用类型同名（如 `enum Type { ..., String }` 遮蔽 java.lang.String，
// 或字段名与类型名同为 JApiCmpXmlRoot）。此时不得返回该非类型，须继续按
// import / 同包 / 通配符 / 全局 QN 检索真正的类型。
func PreciseResolveType(gc core.GlobalContext, fc core.FileContext, symbol string) []*core.DefinitionEntry {
	return preciseResolveType(gc, fc, symbol, make(map[string][]*core.DefinitionEntry))
}

// preciseResolveType 带记忆化，避免长点分名在嵌套前缀解析上指数级递归。
func preciseResolveType(gc core.GlobalContext, fc core.FileContext, symbol string,
	memo map[string][]*core.DefinitionEntry) []*core.DefinitionEntry {
	if res, ok := memo[symbol]; ok {
		return res
	}
	memo[symbol] = nil
	res := preciseResolveTypeUncached(gc, fc, symbol, memo)
	memo[symbol] = res
	return res
}

func preciseResolveTypeUncached(gc core.GlobalContext, fc core.FileContext, symbol string,
	memo map[string][]*core.DefinitionEntry) []*core.DefinitionEntry {
	// 短符号，文件内查找（仅类型）。
	if defs, ok := fc.FindByShortName(symbol); ok {
		if only := filterTypeDefs(defs); len(only) > 0 {
			return only
		}
	}

	// 单类型导入：即便 QN 未收录（外部库）也不得回退同包/裸全局查找。
	if imps, ok := fc.Imports()[symbol]; ok {
		found := false
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) {
				continue
			}
			found = true
			if def, defOK := gc.FindByQualifiedName(imp.RawImportPath); defOK && isTypeKind(def.Element.Kind) {
				return []*core.DefinitionEntry{def}
			}
		}
		if found {
			return nil
		}
	}

	// 短符号，包内查找。
	pkgQN := gc.BuildQualifiedName(PackageNameOf(fc), symbol)
	if def, ok := core.FindByQualifiedNameScoped(gc, fc, pkgQN); ok && isTypeKind(def.Element.Kind) {
		return []*core.DefinitionEntry{def}
	}

	// 通配符导入。
	for _, imps := range fc.Imports() {
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) {
				basePath := strings.TrimSuffix(imp.RawImportPath, "*")
				if def, ok := core.FindByQualifiedNameScoped(gc, fc, basePath+symbol); ok && isTypeKind(def.Element.Kind) {
					return []*core.DefinitionEntry{def}
				}
			}
		}
	}

	// 全局 QN。
	if def, ok := core.FindByQualifiedNameScoped(gc, fc, symbol); ok && isTypeKind(def.Element.Kind) {
		return []*core.DefinitionEntry{def}
	}

	// 点分嵌套类型名。
	if strings.Contains(symbol, ".") && isDottedIdentifierName(symbol) {
		if def := resolveDottedNestedType(gc, fc, symbol, memo); def != nil {
			return []*core.DefinitionEntry{def}
		}
	}

	return nil
}

// filterTypeDefs 过滤出类型类定义。
func filterTypeDefs(defs []*core.DefinitionEntry) []*core.DefinitionEntry {
	var out []*core.DefinitionEntry
	for _, d := range defs {
		if isTypeKind(d.Element.Kind) {
			out = append(out, d)
		}
	}
	return out
}

// resolveDottedNestedType 与 resolveDottedNested 一致，但外层与结果都必须是类型。
func resolveDottedNestedType(gc core.GlobalContext, fc core.FileContext, symbol string,
	memo map[string][]*core.DefinitionEntry) *core.DefinitionEntry {
	for i := len(symbol) - 1; i > 0; i-- {
		if symbol[i] != '.' {
			continue
		}
		outer := symbol[:i]
		suffix := symbol[i+1:]
		outerDefs := preciseResolveType(gc, fc, outer, memo)
		if len(outerDefs) == 0 {
			continue
		}
		fullQN := outerDefs[0].Element.QualifiedName + "." + suffix
		if def, ok := core.FindByQualifiedNameScoped(gc, fc, fullQN); ok && isTypeKind(def.Element.Kind) {
			return def
		}
	}
	return nil
}

// ResolveTypeStrictScoped 在类型位置按词法嵌套作用域优先解析短名，再回退到
// ResolveTypeStrict。用于继承（extends/implements）等「声明所在作用域」语义：
// 短名应优先命中声明所在类型的外层类型（JLS 作用域），而非全局首个同名类型。
//   - scopeStart：声明所在类型的外层类型 QN；对顶层类型即其包名。
//   - 单类型导入（非通配符）按 JLS §7.5.1 遮蔽作用域查找，直接走严格解析。
func ResolveTypeStrictScoped(gc core.GlobalContext, fc core.FileContext, scopeStart, raw string) *model.CodeElement {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	simple := Clean(raw)
	if simple != "" {
		// 点分嵌套名（A.B / A.B.C）：外层 A 可能本身来自继承的成员类型
		// （如子类实现 RestClient.RequestHeadersSpec.Convertible... 时，
		// RequestHeadersSpec 是父接口 RestClient 的成员类型）。先按作用域
		// 解析首段，再拼剩余后缀。
		if idx := strings.Index(simple, "."); idx > 0 {
			if outer := resolveSimpleScoped(gc, fc, scopeStart, simple[:idx]); outer != nil {
				if def, ok := core.FindByQualifiedNameScoped(gc, fc, outer.QualifiedName+simple[idx:]); ok && IsTypeKind(def.Element.Kind) {
					return def.Element
				}
			}
		} else if elem := resolveSimpleScoped(gc, fc, scopeStart, simple); elem != nil {
			return elem
		} else if elem, ok := resolveBySingleTypeImport(gc, fc, simple); ok {
			// 单类型导入优先于「文件内短名回退」：否则 `implements ChatModel`
			// （import 了外部/其它模块的 ChatModel）会被同文件里恰好同名的嵌套
			// 类型（如 `enum ChatModel`）抢占，IMPLEMENT/EXTEND 目标错误。
			return elem
		}
	}
	return ResolveTypeStrict(gc, fc, raw)
}

// resolveSimpleScoped 在声明所在外层类型链上解析简单类型名：
// 先查词法作用域内的成员类型，再查继承自父类/接口的成员类型。
// 存在同名单类型导入时不做作用域解析（JLS §7.5.1 导入优先）。
func resolveSimpleScoped(gc core.GlobalContext, fc core.FileContext, scopeStart, simple string) *model.CodeElement {
	if simple == "" || strings.Contains(simple, ".") || hasSingleTypeImport(fc, simple) {
		return nil
	}
	visited := make(map[string]bool)
	for scope := scopeStart; scope != ""; {
		if !visited[scope] {
			visited[scope] = true
			// 1. 词法作用域内的成员类型（含自身嵌套、外层类型嵌套）。
			if entry, ok := core.FindByQualifiedNameScoped(gc, fc, scope+"."+simple); ok && IsTypeKind(entry.Element.Kind) {
				return entry.Element
			}
			// 2. 继承的成员类型：子类可按简单名引用父类/接口中声明的嵌套类型
			//    （如 Child extends Base 内 `class Inner extends Nested`，Nested
			//    声明在 Base 中）。仅查词法链会漏掉这类目标，退化为外部裸名后
			//    被噪声过滤，导致 EXTEND/IMPLEMENT 缺失。
			if owner, ok := core.FindByQualifiedNameScoped(gc, fc, scope); ok && IsTypeKind(owner.Element.Kind) {
				if elem := findInheritedMemberType(gc, fc, owner.Element, simple, make(map[string]bool)); elem != nil {
					return elem
				}
			}
		}
		parent, ok := core.FindByQualifiedNameScoped(gc, fc, scope)
		if !ok || parent.Element.Kind == model.Package {
			break
		}
		scope = parent.ParentQN
	}
	return nil
}

// ResolveTypeNameScoped 按声明元素 ownerQN 的作用域解析类型名，用于声明处结构关系
// （泛型实参、throws、参数/返回类型文本等，调用点只有元素 QN 而没有 AST 节点）。
// 解析顺序与 binder 一致：词法外层链 + 各层继承成员类型（单类型导入优先），
// 未命中再走 ResolveTypeStrict（同包/通配导入/全局 QN + 外部兜底）。
func ResolveTypeNameScoped(gc core.GlobalContext, fc core.FileContext, ownerQN, raw string) *model.CodeElement {
	clean := Clean(raw)
	if clean == "" {
		return nil
	}
	if !strings.Contains(clean, ".") && ownerQN != "" && !hasSingleTypeImport(fc, clean) {
		owner := GetOwnerClassQNScoped(gc, fc, &model.CodeElement{QualifiedName: ownerQN})
		for scope := owner; scope != ""; {
			if entry, ok := core.FindByQualifiedNameScoped(gc, fc, scope+"."+clean); ok && IsTypeKind(entry.Element.Kind) {
				return entry.Element
			}
			if elem := ResolveInheritedMemberType(gc, fc, scope, clean); elem != nil {
				return elem
			}
			parent, ok := core.FindByQualifiedNameScoped(gc, fc, scope)
			if !ok || parent.Element.Kind == model.Package {
				break
			}
			scope = parent.ParentQN
		}
	}
	return ResolveTypeStrict(gc, fc, raw)
}

// ResolveTypeNameAt 在 node 所在的词法/声明作用域解析类型名，仅返回源码内类型命中，
// 未命中返回 nil（由调用方决定外部兜底口径）。
//
// 这是表达式/动作层（接收者类型、cast/new/throws、switch 选择器、类型兜底等）的
// 统一解析入口，避免各入口各写一套短名查找而漏掉某些作用域。解析顺序：
//  1. 精确 QN（含点分嵌套）；
//  2. 基本类型；
//  3. 文件内短名（按 node 外层类作用域消歧）；
//  4. node 外层类链 + 各层继承成员类型（实现类引用父接口/父类嵌套类型）；
//  5. 点分嵌套：首段按上述作用域解析后拼后缀（外层可来自继承）；
//  6. 单类型导入（JLS §7.5.1，优先于同包）；
//  7. 同包 / 通配导入 / 静态导入 / 全局 QN（PreciseResolveType）。
func ResolveTypeNameAt(gc core.GlobalContext, fc core.FileContext, node coreast.Node, raw string) *model.CodeElement {
	return resolveTypeNameAt(gc, fc, node, raw, 0)
}

func resolveTypeNameAt(gc core.GlobalContext, fc core.FileContext, node coreast.Node, raw string, depth int) *model.CodeElement {
	simple := Clean(raw)
	if simple == "" || depth > 8 {
		return nil
	}

	// 1. 精确 QN。
	if def, ok := core.FindByQualifiedNameScoped(gc, fc, simple); ok && IsTypeKind(def.Element.Kind) {
		return def.Element
	}
	// 2. 基本类型。
	if IsPrimitiveType(simple) {
		return &model.CodeElement{Name: simple, QualifiedName: simple, Kind: model.Primitive, IsFormExternal: true}
	}

	// 3. 文件内短名（node 作用域消歧）。
	if defs, ok := fc.FindByShortName(simple); ok {
		for _, d := range ResolveInScope(gc, fc, node, defs) {
			if IsTypeKind(d.Element.Kind) {
				return d.Element
			}
		}
	}

	// 3.5 类型变量上界：`<T extends Base.Inner>` 时 T 的成员按上界类型解析。
	if elem := resolveTypeParameterBound(gc, fc, node, simple, depth); elem != nil {
		return elem
	}

	// 4. 词法外层类链 + 继承成员类型。
	// 只上溯到类边界：包级类型的可见性受单类型导入遮蔽（JLS §7.5.1），必须留给
	// 第 6 步的单类型导入统一裁决，不能在此按「包.短名」提前命中同包类型。
	if scope, ok := typeScopeAt(fc, node); ok {
		for scope != "" {
			owner, found := core.FindByQualifiedNameScoped(gc, fc, scope)
			if !found || owner.Element.Kind == model.Package {
				break
			}
			if def, ok := core.FindByQualifiedNameScoped(gc, fc, scope+"."+simple); ok && IsTypeKind(def.Element.Kind) {
				return def.Element
			}
			if elem := ResolveInheritedMemberType(gc, fc, scope, simple); elem != nil {
				return elem
			}
			scope = owner.ParentQN
		}
	}

	// 5. 点分嵌套：首段可能来自词法/继承作用域（如继承的 Inner.Deep）。
	if idx := strings.Index(simple, "."); idx > 0 {
		if outer := resolveTypeNameAt(gc, fc, node, simple[:idx], depth+1); outer != nil {
			if def, found := core.FindByQualifiedNameScoped(gc, fc, outer.QualifiedName+simple[idx:]); found && IsTypeKind(def.Element.Kind) {
				return def.Element
			}
		}
	}

	// 6. 单类型导入。
	if elem, ok := resolveBySingleTypeImport(gc, fc, simple); ok && IsTypeKind(elem.Kind) {
		return elem
	}

	// 7. 同包 / 通配导入 / 静态导入 / 全局 QN。
	if defs := PreciseResolveType(gc, fc, simple); len(defs) > 0 {
		return defs[0].Element
	}
	return nil
}

// resolveTypeParameterBound 解析类型变量 simple 的上界类型（`<T extends Base.Inner>`）。
// 依次查最近方法、最近类及其词法外层类的 type_parameters；上界再按同一作用域解析。
// 无上界（隐式 Object）或上界为外部类型时返回 nil（不产类型依赖）。
func resolveTypeParameterBound(gc core.GlobalContext, fc core.FileContext, node coreast.Node, simple string, depth int) *model.CodeElement {
	if node == nil || simple == "" {
		return nil
	}
	if method := GetBestElement(fc, node, []model.ElementKind{model.Method}); method != nil {
		if bound := typeParameterBoundOf(method, simple); bound != "" {
			return resolveTypeNameAt(gc, fc, node, bound, depth+1)
		}
	}
	cls := GetBestElement(fc, node, []model.ElementKind{
		model.Class, model.Interface, model.Enum, model.KAnnotation, model.AnonymousClass,
	})
	for cls != nil {
		entry, ok := core.FindByQualifiedNameScoped(gc, fc, cls.QualifiedName)
		if !ok {
			break
		}
		if bound := typeParameterBoundOf(entry.Element, simple); bound != "" {
			return resolveTypeNameAt(gc, fc, node, bound, depth+1)
		}
		if entry.ParentQN == "" {
			break
		}
		parent, ok := core.FindByQualifiedNameScoped(gc, fc, entry.ParentQN)
		if !ok || !IsTypeKind(parent.Element.Kind) {
			break
		}
		cls = parent.Element
	}
	return nil
}

// typeParameterBoundOf 从元素的 type_parameters 原始文本中取出指定类型变量的上界。
// 文本形如 `<T extends Base.Inner, U extends Number & Comparable<U>>`：
// 按顶层逗号切分声明，取 `NAME extends BOUND` 的首个上界（多界取第一个）。
func typeParameterBoundOf(elem *model.CodeElement, name string) string {
	if elem == nil || elem.Extra == nil {
		return ""
	}
	raw, _ := elem.Extra.Mores[constants.ClassTypeParameters].(string)
	if raw == "" {
		raw, _ = elem.Extra.Mores[constants.MethodTypeParameters].(string)
	}
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "<")
	raw = strings.TrimSuffix(raw, ">")
	if raw == "" {
		return ""
	}
	for _, decl := range splitTopLevel(raw, ',') {
		fields := strings.Fields(decl)
		if len(fields) < 3 || fields[0] != name || fields[1] != "extends" {
			continue
		}
		bound := strings.Join(fields[2:], " ")
		if idx := strings.Index(bound, "&"); idx >= 0 {
			bound = strings.TrimSpace(bound[:idx])
		}
		return bound
	}
	return ""
}
