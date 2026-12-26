package extractor

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	relenricher "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/enricher/rel"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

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
	ac.add(model.Use, source, target, node, relenricher.Meta{
		RawText: helper.GetNodeContent(qual, *ac.fCtx.SourceBytes()),
		AstKind: "using_declaration",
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
	ac.add(model.Use, source, target, node, relenricher.Meta{
		RawText: name,
		AstKind: "using_declaration",
	})
}

// resolveNamespaceTarget 解析 `using namespace` 的目标命名空间：
// 先精确匹配；相对限定名（`using namespace detail::rapidxml;` 位于
// `boost::property_tree::xml_parser` 内）按当前命名空间逐级补前缀，
// 命中源码命名空间后返回其 QN，否则按外部符号兜底。
func (ac *actionCtx) resolveNamespaceTarget(source *model.CodeElement, name string) *model.CodeElement {
	if entry, ok := core.FindByQualifiedNameScoped(ac.gc, ac.fCtx, name); ok && entry.Element.Kind == model.Namespace {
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
			if entry, ok := core.FindByQualifiedNameScoped(ac.gc, ac.fCtx, helper.BuildQN(ns, name)); ok &&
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
	if entry, ok := core.FindByQualifiedNameScoped(ac.gc, ac.fCtx, name); ok && entry.Element.Kind == model.Namespace {
		target = entry.Element
	} else {
		target = helper.NewExternalElement(model.Namespace, name, name)
	}
	ac.add(model.Use, source, target, node, relenricher.Meta{
		RawText: name,
		AstKind: "namespace_alias_definition",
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
