package helper

import (
	"path/filepath"
	"slices"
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
		if def := resolveDottedNested(gc, fc, symbol); def != nil {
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
		if def := resolveDottedNestedType(gc, fc, symbol); def != nil {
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
func resolveDottedNestedType(gc core.GlobalContext, fc core.FileContext, symbol string) *core.DefinitionEntry {
	for i := len(symbol) - 1; i > 0; i-- {
		if symbol[i] != '.' {
			continue
		}
		outer := symbol[:i]
		suffix := symbol[i+1:]
		outerDefs := PreciseResolveType(gc, fc, outer)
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

// splitTopLevel 按 sep 切分，忽略 <>、()、[] 内的分隔符。
func splitTopLevel(s string, sep rune) []string {
	var out []string
	angle, paren, bracket := 0, 0, 0
	start := 0
	for i, r := range s {
		switch r {
		case '<':
			angle++
		case '>':
			if angle > 0 {
				angle--
			}
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		default:
			if r == sep && angle == 0 && paren == 0 && bracket == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + len(string(r))
			}
		}
	}
	if start <= len(s) {
		if tail := strings.TrimSpace(s[start:]); tail != "" {
			out = append(out, tail)
		}
	}
	return out
}

// typeScopeAt 返回 node 所在的最内层类型（类/接口/枚举/注解/匿名类）QN。
func typeScopeAt(fc core.FileContext, node coreast.Node) (string, bool) {
	if node == nil {
		return "", false
	}
	scope := GetBestElement(fc, node, []model.ElementKind{
		model.Class, model.Interface, model.Enum, model.KAnnotation, model.AnonymousClass,
	})
	if scope == nil {
		return "", false
	}
	return scope.QualifiedName, true
}

// ResolveInheritedMemberType 在 ownerQN 对应类型（类/接口/枚举/注解）的继承链上
// 查找名为 simple 的成员类型。用于「实现类按简单名引用父接口/父类声明的嵌套类型」
// 的场景（如 `MethodReference implements Assignment` 内的 `AssignmentType`）。
func ResolveInheritedMemberType(gc core.GlobalContext, fc core.FileContext, ownerQN, simple string) *model.CodeElement {
	if ownerQN == "" || simple == "" {
		return nil
	}
	owner, ok := core.FindByQualifiedNameScoped(gc, fc, ownerQN)
	if !ok || !IsTypeKind(owner.Element.Kind) {
		return nil
	}
	return findInheritedMemberType(gc, fc, owner.Element, simple, make(map[string]bool))
}

// findInheritedMemberType 在 owner 的父类/接口继承链上查找名为 simple 的成员类型。
// 用于解析子类中以简单名引用的父类嵌套类型（Java 成员类型可被继承）。
// 继承父类型用 ResolveInheritanceParent 解析（按父类型声明文件 import 解析，跨包可靠）。
func findInheritedMemberType(gc core.GlobalContext, fc core.FileContext, owner *model.CodeElement, simple string, visited map[string]bool) *model.CodeElement {
	if owner == nil || owner.Extra == nil {
		return nil
	}
	key := owner.QualifiedName
	if key == "" || visited[key] {
		return nil
	}
	visited[key] = true

	for _, name := range InheritanceSupertypes(owner) {
		for _, parentDef := range ResolveInheritanceParent(gc, fc, owner, Clean(name)) {
			parent := parentDef.Element
			if parent == nil || !IsTypeKind(parent.Kind) {
				continue
			}
			if def, ok := core.FindByQualifiedNameScoped(gc, fc, parent.QualifiedName+"."+simple); ok && IsTypeKind(def.Element.Kind) {
				return def.Element
			}
			if elem := findInheritedMemberType(gc, fc, parent, simple, visited); elem != nil {
				return elem
			}
		}
	}
	return nil
}

// IsUnknownDeclaredType 判断变量/字段的声明类型是否不可知（lambda 推断形参
// `inferred`、`var`、以及未写入类型元数据的空值 / `unknown`）。
// 这类接收者无法确定成员所在类型：普通成员调用不得据此构造外部伪符号
// （`inferred.foo()` / `x.foo()`），与 docs 「var 接收者 CALL 不产出、USE 照常」一致。
func IsUnknownDeclaredType(elem *model.CodeElement) bool {
	if elem == nil || elem.Extra == nil {
		return false
	}
	t, _ := elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	if t == "" {
		t, _ = elem.Extra.Mores[constants.FieldRawType].(string)
	}
	t = Clean(t)
	return t == "" || t == "inferred" || t == "var" || t == "unknown"
}

// StaticImportMemberQNs 返回裸名 symbol 通过静态导入可见的候选成员限定名。
// 静态导入有两种形态，均需展开为「成员 QN」参与查找：
//   - 显式：import static a.b.C.foo;  -> a.b.C.foo
//   - 通配：import static a.b.C.*;    -> a.b.C.foo
//
// 通配静态导入在 FileContext 中以 "*" 为键、Kind=Constant，无法按 symbol 直接命中，
// 必须遍历 import 表展开；否则裸名字段/方法引用会退化为外部符号（随后被
// LevelBalanced 过滤，表现为整条 USE/CALL 静默丢失）。
func StaticImportMemberQNs(fc core.FileContext, symbol string) []string {
	if symbol == "" {
		return nil
	}
	var qns []string
	if imps, ok := fc.Imports()[symbol]; ok {
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) || imp.Kind != model.Constant {
				continue
			}
			qns = append(qns, imp.RawImportPath)
		}
	}
	for _, imps := range fc.Imports() {
		for _, imp := range imps {
			if !imp.BoolAttr(constants.ImportAttrIsWildcard) || imp.Kind != model.Constant {
				continue
			}
			basePath := strings.TrimSuffix(imp.RawImportPath, "*") // 保留结尾 '.'
			qns = append(qns, basePath+symbol)
		}
	}
	return qns
}

// hasSingleTypeImport 判断文件是否存在指定短名的非通配符单类型导入。
func hasSingleTypeImport(fc core.FileContext, shortName string) bool {
	imps, ok := fc.Imports()[shortName]
	if !ok {
		return false
	}
	for _, imp := range imps {
		if !imp.BoolAttr(constants.ImportAttrIsWildcard) {
			return true
		}
	}
	return false
}

// ResolveTypeStrict 是类型位置的统一解析入口：只返回类型类元素。
// 基本类型产 PRIMITIVE 元素；符号表未命中时产外部类型（有 import 用 import
// 包前缀，否则归 <external>），与 ResolveType 的外部兜底口径一致。
// 调用方需自行处理「泛型类型变量不产关系」的语义（见 IsDeclaredTypeParameter）。
func ResolveTypeStrict(gc core.GlobalContext, fc core.FileContext, symbol string) *model.CodeElement {
	symbol = Clean(symbol)
	if symbol == "" || symbol == "?" {
		return nil
	}
	if IsPrimitiveType(symbol) {
		return &model.CodeElement{Name: symbol, QualifiedName: symbol, Kind: model.Primitive, IsFormExternal: true}
	}
	if defs := PreciseResolveType(gc, fc, symbol); len(defs) > 0 {
		return defs[0].Element
	}
	// 单大写字母且未命中：视为泛型类型变量，不产外部类型依赖。
	if IsTypeVariable(symbol) {
		return nil
	}

	// 外部兜底：优先选用「类型导入」而非「静态成员导入」。
	// 同一短名可能同时被 `import java.net.URL`（类型，Kind=Class）与
	// `import static a.b.Document.URL`（字段/常量，Kind=Constant）导入；类型位置上
	// 裸名应解析为类型导入，绝不能取首个导入（可能是静态字段）导致把
	// `URL url()` 的返回类型错绑到 Document.URL 字段。仅当无类型导入时
	// 才退回首个非通配符导入（保留静态导入嵌套类型的历史兜底）。
	qn, pkg := symbol, "<external>"
	if imps, ok := fc.Imports()[symbol]; ok {
		var chosen *core.ImportInfo
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) {
				continue
			}
			if imp.Kind != model.Constant { // 类型导入（Class 等）
				chosen = imp
				break
			}
		}
		if chosen == nil {
			for _, imp := range imps {
				if imp.BoolAttr(constants.ImportAttrIsWildcard) {
					continue
				}
				chosen = imp
				break
			}
		}
		if chosen != nil {
			qn, pkg = chosen.RawImportPath, PkgOf(chosen.RawImportPath)
		}
	}
	return &model.CodeElement{Name: symbol, QualifiedName: qn, NamespaceQN: pkg, Kind: model.Class, IsFormExternal: true}
}

// ResolveAnnotationTarget 解析注解类型名。
// 注解类型通常经单类型导入引入（如 `import lombok.Builder`），而文件内可能
// 恰好存在同名的内部嵌套类型（典型如 Lombok desugar 生成的 `X.Builder`）。
// PreciseResolveType 的第一步是「文件内短名查找」，会把 `@Builder` 错绑到某个
// 无关的内部 `Builder` 类。注解位置应先遵循单类型导入：命中导入则用其
// 全限定名（内部类型→内部元素；外部库→外部元素），否则回退 ResolveTypeStrict。
func ResolveAnnotationTarget(gc core.GlobalContext, fc core.FileContext, symbol string) *model.CodeElement {
	symbol = Clean(symbol)
	if symbol == "" {
		return nil
	}
	if elem, ok := resolveBySingleTypeImport(gc, fc, symbol); ok {
		return elem
	}
	local := ResolveTypeStrict(gc, fc, symbol)
	// 通配导入（如 `import lombok.*;`）下的注解：文件内命中可能只是 desugar 按该注解
	// 合成出来的嵌套类型（典型 `@Builder` -> X.Builder）。合成类型在注解归属时尚不存在，
	// 不应遮蔽通配导入的外部注解。用合成元素记录的原注解类型名反推 lombok.<symbol>。
	if local != nil && local.IsFormSugar && local.Extra != nil {
		if at, _ := local.Extra.Mores[constants.LombokAnnotationType].(string); at != "" && at == symbol &&
			hasWildcardImportOf(fc, "lombok") {
			return &model.CodeElement{
				Name:           symbol,
				QualifiedName:  "lombok." + symbol,
				NamespaceQN:    "lombok",
				Kind:           model.Class,
				IsFormExternal: true,
			}
		}
	}
	return local
}

// hasWildcardImportOf 判断文件是否存在 pkg.* 的通配导入。
func hasWildcardImportOf(fc core.FileContext, pkg string) bool {
	for _, imps := range fc.Imports() {
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) && imp.RawImportPath == pkg+".*" {
				return true
			}
		}
	}
	return false
}

// resolveBySingleTypeImport 按单类型导入解析 symbol。ok=false 表示该短名没有
// 可用的非通配符、非静态成员导入（类型导入）。命中导入时：内部 QN 返回内部
// 元素；外部库返回外部元素（QN 取导入全限定名，由 LevelBalanced 过滤）。
func resolveBySingleTypeImport(gc core.GlobalContext, fc core.FileContext, symbol string) (*model.CodeElement, bool) {
	imps, ok := fc.Imports()[symbol]
	if !ok {
		return nil, false
	}
	for _, imp := range imps {
		if imp.BoolAttr(constants.ImportAttrIsWildcard) || imp.Kind == model.Constant {
			continue
		}
		if def, defOK := gc.FindByQualifiedName(imp.RawImportPath); defOK && IsTypeKind(def.Element.Kind) {
			return def.Element, true
		}
		return &model.CodeElement{
			Name:           symbol,
			QualifiedName:  imp.RawImportPath,
			NamespaceQN:    PkgOf(imp.RawImportPath),
			Kind:           model.Class,
			IsFormExternal: true,
		}, true
	}
	return nil, false
}

// IsDeclaredTypeParameter 判断 name 是否为 ownerQN 词法链上已声明的类型参数
// （类 `<ACCESS extends ...>` / 方法 `<E extends Number>`）。
// 类型参数不是真实类型依赖，类型位置不应产关系；多字母类型参数（如 ACCESS）
// 无法靠 IsTypeVariable 的「单大写字母」规则识别，需查声明。
func IsDeclaredTypeParameter(gc core.GlobalContext, fc core.FileContext, ownerQN, name string) bool {
	if name == "" || ownerQN == "" {
		return false
	}
	for scope := ownerQN; scope != ""; {
		entry, ok := core.FindByQualifiedNameScoped(gc, fc, scope)
		if !ok {
			break
		}
		if entry.Element.Extra != nil {
			for _, key := range []string{constants.ClassTypeParameters, constants.MethodTypeParameters} {
				if tp, ok := entry.Element.Extra.Mores[key].(string); ok && declaresTypeParameter(tp, name) {
					return true
				}
			}
		}
		scope = entry.ParentQN
	}
	return false
}

// declaresTypeParameter 判断类型参数声明文本（如 `<ACCESS extends X, TARGET>`）是否含 name。
func declaresTypeParameter(decl, name string) bool {
	decl = strings.TrimSpace(decl)
	if !strings.HasPrefix(decl, "<") || !strings.HasSuffix(decl, ">") {
		return false
	}
	inner := decl[1 : len(decl)-1]
	depth := 0
	start := 0
	for i, r := range inner {
		switch r {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				if typeParamName(inner[start:i]) == name {
					return true
				}
				start = i + 1
			}
		}
	}
	return typeParamName(inner[start:]) == name
}

// typeParamName 从单个类型参数声明中取参数名（`ACCESS extends X` -> ACCESS）。
func typeParamName(part string) string {
	part = strings.TrimSpace(part)
	if idx := strings.Index(part, "extends"); idx >= 0 {
		part = strings.TrimSpace(part[:idx])
	}
	if idx := strings.IndexAny(part, " \t"); idx >= 0 {
		part = part[:idx]
	}
	return part
}

// isDottedIdentifierName 判断 symbol 是否为合法的点分 Java 标识符（A.B.C）。
// 只有这种形态才值得按嵌套类型逐段解析；字符串字面量/表达式文本（含引号、
// 空格、括号等）进入 resolveDottedNested 会按其中的 '.' 指数级递归，必须拦截。
func isDottedIdentifierName(symbol string) bool {
	if symbol == "" {
		return false
	}
	start := 0
	for i := 0; i <= len(symbol); i++ {
		if i != len(symbol) && symbol[i] != '.' {
			continue
		}
		if i == start {
			return false // 空段（前导/连续/尾随 '.'）
		}
		first := symbol[start]
		if !isIdentStart(first) {
			return false
		}
		for j := start + 1; j < i; j++ {
			if !isIdentPart(symbol[j]) {
				return false
			}
		}
		start = i + 1
	}
	return true
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 ||
		(c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// resolveDottedNested 解析点分嵌套类型名（Class.NestedInterface / A.B.C 多级嵌套）。
// 从右向左尝试每个拆分点：拆为 outer + "." + suffix，先按标准检索解析 outer（短名/
// import/包内/通配符/全局），再在 outer 解析 QN 下拼 suffix 查全局定义。
// 递归调用 PreciseResolve 处理多级嵌套（外层自身可能也是嵌套名），字符串逐级缩短保证终止。
func resolveDottedNested(gc core.GlobalContext, fc core.FileContext, symbol string) *core.DefinitionEntry {
	for i := len(symbol) - 1; i > 0; i-- {
		if symbol[i] != '.' {
			continue
		}
		outer := symbol[:i]
		suffix := symbol[i+1:]
		outerDefs := PreciseResolve(gc, fc, outer)
		if len(outerDefs) == 0 {
			continue
		}
		elem := outerDefs[0].Element
		if !isTypeKind(elem.Kind) {
			continue
		}
		fullQN := elem.QualifiedName + "." + suffix
		if def, ok := core.FindByQualifiedNameScoped(gc, fc, fullQN); ok {
			return def
		}
	}
	return nil
}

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
