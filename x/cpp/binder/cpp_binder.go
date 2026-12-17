// Package binder 实现 C/C++ 语言 core.Binder 接口：
// 将元素上收集到的 raw 类型字符串（返回值/参数/变量/字段类型）
// 解析为 QualifiedName，写入 WithQN 后缀的 Mores 键。
//
// C/C++ 与 Java 的关键差异：
//   - QN 分隔符为 ::，短名作用域上溯沿 ns/类嵌套链
//   - typedef/using 别名链需先展开再解析
//   - 无 import 语句，跨文件类型靠全局 QN 与 include 表
package binder

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// Binder 实现 core.Binder。
type Binder struct {
	resolver core.SymbolResolver
}

// New 创建 C/C++ Binder。
func New(resolver core.SymbolResolver) *Binder {
	return &Binder{resolver: resolver}
}

// BindSymbols 遍历全局上下文中的全部定义，完成 raw 类型到 QN 的绑定。
// GlobalContext 内部自加锁，此处通过快照遍历，不持有任何锁。
func (b *Binder) BindSymbols(gc core.GlobalContext) error {
	for _, fCtx := range gc.FileContexts() {
		for _, entry := range fCtx.Definitions() {
			elem := entry.Element
			if elem.Extra == nil {
				continue
			}
			mores := elem.Extra.Mores
			tparams, _ := mores[constants.TemplateParams].(string)
			tparamNames := helper.TemplateParamNames(tparams)

			// 1. 返回值
			if raw, ok := mores[constants.FunctionReturnType].(string); ok && raw != "" {
				if qn := b.resolveToQN(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, raw); qn != "" {
					mores[constants.FunctionReturnTypeWithQN] = qn
				}
			}

			// 2. 参数列表 ["type name", ...]
			if params, ok := mores[constants.FunctionParameters].([]string); ok {
				qnParams := make([]string, len(params))
				copy(qnParams, params)
				for i, p := range params {
					if p == "..." {
						qnParams[i] = p
						continue
					}
					typePart, namePart := helper.SplitParam(p)
					if typePart == "" {
						continue
					}
					qn := b.resolveToQN(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, typePart)
					if qn == "" {
						// 匿名内联类型无 QN，保留原始类型文本以免签名丢类型。
						qn = typePart
					}
					if namePart != "" {
						qnParams[i] = qn + " " + namePart
					} else {
						qnParams[i] = qn
					}
				}
				mores[constants.FunctionParametersWithQN] = qnParams
			}

			// 3. 变量类型
			if raw, ok := mores[constants.VariableRawType].(string); ok && raw != "" {
				if qn := b.resolveToQN(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, raw); qn != "" {
					mores[constants.VariableTypeWithQN] = qn
				}
			}

			// 4. 字段类型
			if raw, ok := mores[constants.FieldRawType].(string); ok && raw != "" {
				if qn := b.resolveToQN(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, raw); qn != "" {
					mores[constants.FieldTypeWithQN] = qn
					// 源码写的是 typedef 别名（cJSON_bool），展开后是基本类型 int：
					// 保留别名供展示层显示源码拼写，type_with_qn 仍用于类型匹配。
					if alias := fieldTypeAlias(raw, qn); alias != "" {
						mores[constants.FieldTypeAlias] = alias
					}
				}
			}

			// 5. typedef/using 底层类型（concept 的 underlying 是约束表达式，不是类型，跳过）
			if isConcept(mores) {
				continue
			}
			// 匿名 struct/union/class 承载实体（typedef struct {...} Point;）：
			// 别名本身即目标类型，底层文本不是可解析的类型名，不绑定 QN。
			if raw, ok := mores[constants.TypeUnderlying].(string); ok && raw != "" && !isAnonymousTypeText(raw) {
				if isFunctionPointerType(raw) {
					// 函数指针别名的底层不是可解析的具名类型，别名自身即目标。
					mores[constants.TypeUnderlyingWithQN] = elem.QualifiedName
				} else if qn := b.resolveToQN(gc, fCtx, elem.QualifiedName, elem.NamespaceQN, tparamNames, raw); qn != "" {
					mores[constants.TypeUnderlyingWithQN] = qn
				}
			}
		}
	}
	return nil
}

// fieldTypeAlias 返回字段源码类型别名：仅当 raw 是单段标识符（无指针/数组/
// 模板/cv/struct 前缀）且展开后的 QN 与之不同（typedef 展开）时保留。
func fieldTypeAlias(raw, qn string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == qn {
		return ""
	}
	if strings.ContainsAny(raw, " \t*&[]<>") {
		return ""
	}
	return raw
}

// resolveToQN 将 raw 类型字符串解析为 QN；基本类型原样返回。
// ownerQN 用于短名的词法作用域上溯。
func (b *Binder) resolveToQN(gc core.GlobalContext, fCtx core.FileContext, ownerQN, namespaceQN string, tparamNames map[string]bool, rawType string) string {
	rawType = helper.NormalizeTypeText(rawType)
	if rawType == "" {
		return ""
	}

	// 内联类型定义（struct X { ... } / enum { ... }）：类型文本含定义体，
	// 取标签名解析；匿名内联类型无 QN，返回空。
	if tag, inline := inlineTypeTag(rawType); inline {
		if tag == "" {
			return ""
		}
		rawType = tag
	}

	base := helper.BaseTypeName(rawType)
	if base == "" {
		// 依赖模板类型没有具体 QN，不能把原文当作外部类型。
		if helper.IsDependentTemplateType(rawType) {
			return ""
		}
		// 宏文本/表达式文本剥不出类型名时，原文也不是合法类型 QN。
		if !helper.IsValidQualifiedTypeName(strings.TrimSpace(rawType)) {
			return ""
		}
		return rawType
	}
	if b.resolver.IsPrimitive(base) {
		return base
	}
	// 宏文本（如 PB_TEST_CHOOSE_TYPE((...), ...)）按类型语法剥壳后可能残留
	// 分隔符，不是真实类型名，不能写入 WithQN 下游。
	if !helper.IsValidQualifiedTypeName(base) {
		return ""
	}
	// 模板类型参数（Dtype/TypeParam/N）不是真实类型依赖：保留原名，
	// 不能因其它文件存在同名 typedef 就展开（如 python 的 caffe::Dtype）。
	if tparamNames[base] {
		return base
	}

	// typedef/using 别名链展开（最多 8 层，防环）。
	// 单大写字母（T/B/E…）也可能是真实类型或别名，必须先展开/查找，
	// 只有确实解析不到时才按模板类型变量处理。
	origBase := base
	// using 声明引入的类型（using ns::Type; Type x;）：按目标限定名解析。
	// 必须先于别名展开：否则全局短名别名（其它文件的 typedef）会抢先命中，
	// 使 using 引入的外部类型被错误绑定到同名源码类型。
	if !strings.Contains(base, helper.QNSep) {
		found := false
		if ua, ok := fCtx.(cppctx.UsingAware); ok {
			if target, ok := ua.UsingAlias(base); ok && target != "" {
				base, found = target, true
			}
		}
		// 本文件无 using 时，查传递 include 中命名空间匹配的 using
		// （如 common.hpp 的 `using std::string;` 位于 namespace caffe）。
		if !found {
			if target := cppctx.TransitiveUsingTarget(gc, fCtx, base, namespaceQN); target != "" {
				base = target
			}
		}
	}
	base = b.expandAlias(gc, fCtx, ownerQN, tparamNames, base, 8)
	if base == "" {
		return rawType
	}
	// 别名链展开到模板类型参数（using ParentType = P）：P 不是真实类型，
	// 保留别名 QN（与模板别名退化口径一致），不能按短名命中同名的源码类型。
	if base != origBase && tparamNames[base] {
		if elem := b.findAliasElem(gc, fCtx, ownerQN, origBase); elem != nil {
			return elem.QualifiedName
		}
		return base
	}
	if b.resolver.IsPrimitive(base) {
		return base
	}
	// 模板别名底层退化为模板变量（template<class T> using Vec = T*;）：
	// 展开结果 "T" 无意义，保留别名自身 QN。
	// 但单大写字母也可能是真实类型（typedef S value_type; struct S {...};）：
	// 能解析到源码内类型时按真实类型处理，只有解析不到才视为模板变量。
	if helper.IsTypeVariable(base) && base != origBase {
		real := b.resolver.ResolveType(gc, fCtx, base, model.Class)
		if real == nil || real.IsFormExternal {
			if elem := b.findAliasElem(gc, fCtx, ownerQN, origBase); elem != nil {
				return elem.QualifiedName
			}
		}
	}

	// 短名 + owner 作用域：沿词法嵌套链上溯（ns::Class::member -> ns::Class -> ns）。
	if !strings.Contains(base, helper.QNSep) && ownerQN != "" {
		for scope := helper.PkgOf(ownerQN); scope != ""; {
			scoped := helper.BuildQN(scope, base)
			// 只接受类型：局部变量/字段可能与类型同名（`segment_type` 展开为
			// `segment` 后，块内变量 `segment` 会抢先命中），变量不是类型 QN。
			if entry, ok := gc.FindByQualifiedName(scoped); ok && isTypeElementKind(entry.Element.Kind) {
				return entry.Element.QualifiedName
			}
			next := helper.PkgOf(scope)
			if next == scope {
				break
			}
			scope = next
		}
	}

	ele := b.resolver.ResolveType(gc, fCtx, base, model.Class)
	if ele == nil {
		return base
	}
	return ele.QualifiedName
}

// isTypeElementKind 判断元素是否为可作为类型依赖的目标种类。
func isTypeElementKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Struct, model.Enum, model.Type,
		model.Interface, model.Trait, model.AnonymousClass, model.AnonymousStruct:
		return true
	}
	return false
}

// expandAlias 展开 typedef/using 别名链。
// 查找顺序：限定名 → owner 词法作用域上溯 → 文件内短名 → 全局唯一短名。
// 全局存在多个同名别名时视为歧义、不展开（交给 ResolveType 按文件作用域解析）。
func (b *Binder) expandAlias(gc core.GlobalContext, fCtx core.FileContext, ownerQN string, tparamNames map[string]bool, name string, depth int) string {
	if depth <= 0 {
		return name
	}
	// 别名链展开到模板类型参数（using ParentType = P）时停止：
	// P 不是可解析的类型，不能继续按短名命中其它类/文件的同名别名（如 another
	// class 的 `using P = pugi::xml_node;`）。
	if tparamNames[name] {
		return name
	}
	elem := b.findAliasElem(gc, fCtx, ownerQN, name)
	if elem == nil || elem.Extra == nil {
		return name
	}
	// concept 的 underlying 是约束表达式，不是可展开的类型别名。
	if isConcept(elem.Extra.Mores) {
		return name
	}
	underlying, ok := elem.Extra.Mores[constants.TypeUnderlying].(string)
	if !ok || underlying == "" {
		return name
	}
	// 匿名 struct/union/class 承载实体（typedef struct {...} Point;）：
	// 别名本身即目标类型，底层文本不是可解析的类型名，不展开。
	if isAnonymousTypeText(underlying) {
		return elem.QualifiedName
	}
	// 函数指针别名（typedef void (*cb_t)(int)）：底层是函数指针类型，
	// 不是可展开的具名类型；别名本身即目标类型，避免退化为返回类型 `void`。
	if isFunctionPointerType(underlying) {
		return elem.QualifiedName
	}
	// 具名内联定义（typedef struct Named { ... } Named;）：取标签名作为下一跳，
	// 避免把定义体原文当成类型名。
	var next string
	if tag, inline := inlineTypeTag(underlying); inline {
		if tag == "" {
			return elem.QualifiedName
		}
		next = tag
	} else {
		next = helper.BaseTypeName(underlying)
	}
	if next == "" || next == name {
		return name
	}
	return b.expandAlias(gc, fCtx, elem.QualifiedName, tparamNames, next, depth-1)
}

// findAliasElem 按作用域优先级查找 typedef/using 元素：
// 限定名精确 → owner 词法作用域上溯 → 文件内短名 → 全局唯一短名。
// 全局同名候选多于一个时返回 nil（歧义）。
func (b *Binder) findAliasElem(gc core.GlobalContext, fCtx core.FileContext, ownerQN, name string) *model.CodeElement {
	if strings.Contains(name, helper.QNSep) {
		if entry, ok := gc.FindByQualifiedName(name); ok && entry.Element.Kind == model.Type {
			return entry.Element
		}
		return nil
	}
	// owner 词法作用域上溯：Outer::Inner::v 的 alias_t 先查 Outer::Inner::alias_t。
	for scope := helper.PkgOf(ownerQN); scope != ""; {
		if entry, ok := gc.FindByQualifiedName(helper.BuildQN(scope, name)); ok && entry.Element.Kind == model.Type {
			return entry.Element
		}
		next := helper.PkgOf(scope)
		if next == scope {
			break
		}
		scope = next
	}
	// 文件内短名优先（跨文件同名别名各按本文件解析）。
	if entries, ok := fCtx.FindByShortName(name); ok {
		for _, e := range entries {
			if e.Element.Kind == model.Type {
				return e.Element
			}
		}
	}
	// 全局短名：仅唯一候选时使用，避免跨文件同名别名互相污染。
	// 单大写字母可能是模板类型变量，不做跨文件全局查找（本文件内已查过）。
	if helper.IsTypeVariable(name) {
		return nil
	}
	var found *model.CodeElement
	// 走全局短名索引而非全量 Definitions 扫描：大型仓库（protobuf）中
	// 未命中的别名查询极多，全量扫描会退化为 O(查询数 × 定义数)。
	for _, def := range gc.FindByShortName(name) {
		if def.Element.Kind != model.Type || def.Element.Name != name {
			continue
		}
		if found != nil && found.QualifiedName != def.Element.QualifiedName {
			return nil
		}
		found = def.Element
	}
	return found
}

// inlineTypeTag 识别类型文本中的内联定义体（{ ... }）。
// 返回 (标签名, 是否内联定义)；匿名内联类型（struct { ... }）标签名为空。
// 例：struct NestedInner { int deep; } -> ("NestedInner", true)
//
//	enum { A, B } -> ("", true)
func inlineTypeTag(s string) (string, bool) {
	i := strings.IndexByte(s, '{')
	if i < 0 {
		return "", false
	}
	fields := strings.Fields(strings.TrimSpace(s[:i]))
	if len(fields) == 0 {
		return "", true
	}
	last := fields[len(fields)-1]
	switch last {
	case "struct", "union", "class", "enum":
		return "", true
	}
	return last, true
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

// isFunctionPointerType 判断类型文本是否为函数指针形态（含 `(*)`）。
func isFunctionPointerType(s string) bool {
	return strings.Contains(s, "(*)")
}

// isConcept 判断元素是否为 C++20 concept（其 underlying 是约束表达式）。
func isConcept(mores map[string]any) bool {
	v, ok := mores[constants.TypeIsConcept].(bool)
	return ok && v
}
