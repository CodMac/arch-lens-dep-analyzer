package resolve

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
)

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
func resolveDottedNested(gc core.GlobalContext, fc core.FileContext, symbol string,
	memo map[string][]*core.DefinitionEntry) *core.DefinitionEntry {
	for i := len(symbol) - 1; i > 0; i-- {
		if symbol[i] != '.' {
			continue
		}
		outer := symbol[:i]
		suffix := symbol[i+1:]
		outerDefs := preciseResolve(gc, fc, outer, memo)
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
