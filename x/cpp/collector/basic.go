package collector

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (c *Collector) collectBasicDefinitions(node coreast.Node, fCtx core.FileContext, currentQN, tmplParams string, specArgs []string, occurrences map[string]int, depth int) {
	if node == nil || depth > maxASTDepth {
		return
	}
	src := *fCtx.SourceBytes()

	// friend 声明（friend void f(); / friend class X;）不是成员定义/声明，
	// 不产类成员元素；但需记录友元目标（供 FRIEND 关系），并把友元函数声明
	// 注册为命名空间级 FunctionDecl（它不是类成员）。
	if node.Kind() == "friend_declaration" {
		c.collectFriendDeclaration(node, fCtx, currentQN, tmplParams, specArgs, depth)
		return
	}

	// 解析降级：语法错误/宏污染下 `friend class X;` 可能被解析为普通 declaration
	// （首 token 为 friend）。按文本提取友元类型并跳过，避免产出幻影 VARIABLE。
	if node.Kind() == "declaration" {
		if ft := friendClassTypeFromText(helper.GetNodeContent(node, src)); ft != "" {
			if entry, ok := fCtx.FindByQualifiedName(currentQN); ok {
				mores := entry.Element.GetMores()
				mores[constants.ClassFriendTypes] = appendMoresString(mores[constants.ClassFriendTypes], ft)
			}
			return
		}
	}

	// #if 0 死区：原始树会保留死区代码，跳过其元素。
	if node.IsNamed() && c.inDeadZone(fCtx.FilePath(), node) {
		return
	}

	// C++20 module / import：tree-sitter 无对应语法，会退化为普通 declaration /
	// expression_statement（产出伪 VARIABLE）。此处拦截并合成 IMPORT。
	if c.handleModuleDirective(node, fCtx) {
		return
	}

	// 控制流语句的声明作用域：catch 参数、if/while/switch 条件声明、
	// for 初始化声明、range-for 循环变量都只在该语句内可见，必须挂到
	// 语句主执行体的 ScopeBlock 下，否则会泄漏到外层函数并导致 USE 误绑定。
	if isControlFlowScope(node.Kind()) {
		if c.collectControlFlowScope(node, fCtx, currentQN, tmplParams, specArgs, occurrences, depth) {
			return
		}
	}

	// 模板声明：记录参数文本，传递给内部类型/函数。
	// 模板参数列表只作为文本记录，其内部 parameter_declaration（如 `Small T`）
	// 不是变量元素，不能下钻收集。
	if node.Kind() == "template_declaration" {
		params := ""
		if p := node.ChildByFieldName("parameters"); p != nil {
			params = helper.GetNodeContent(p, src)
		}
		childOcc := make(map[string]int)
		for i := 0; i < node.ChildCount(); i++ {
			ch := node.Child(i)
			if ch.Kind() == "template_parameter_list" {
				continue
			}
			// 特化：声明名含模板实参（Box<int> / Box<T*>）即为显式或偏特化，
			// 其实参向下传递给成员，使成员可区分所属特化。
			childSpec := declarator.SpecializationArgs(ch, src)
			// 类外成员定义 `template<class T> void Box<T>::f()` 的声明名含 <T>，
			// 但实参就是外层模板形参，属主模板定义而非偏特化；否则成员会被
			// 错误标记为来自特化。
			if allArgsAreTemplateParams(childSpec, params) {
				childSpec = nil
			}
			if childSpec == nil && params == "<>" {
				childSpec = []string{}
			}
			c.collectBasicDefinitions(ch, fCtx, currentQN, params, childSpec, childOcc, depth+1)
		}
		return
	}

	// 显式实例化（template void f<int>(...); / template class Foo<int>;）不是新定义，
	// 其形参列表中的 parameter_declaration 也不是变量。若继续下钻，会把形参注册成
	// 命名空间级幽灵 Variable（如 `ns::in` / `ns::weights`）。整节点消费，不再下钻。
	if node.Kind() == "template_instantiation" {
		return
	}

	// using 声明 / 命名空间别名：记录到文件上下文，供 Resolver 解析非限定名。
	if node.Kind() == "using_declaration" {
		c.collectUsingDeclaration(node, fCtx, currentQN)
		return
	}
	if node.Kind() == "namespace_alias_definition" {
		c.collectNamespaceAlias(node, fCtx)
		return
	}

	// C++17 嵌套 namespace（namespace a::b::c）：为每个前缀创建真实 namespace 元素，
	// 否则只产最内层元素，层级边缺失且 Namespace→File 指向不存在的中间层。
	if node.Kind() == "namespace_definition" && c.collectNestedNamespace(node, fCtx, currentQN, tmplParams, specArgs, depth) {
		return
	}

	if node.IsNamed() {
		items, kind := c.identifyElements(node, fCtx, tmplParams)
		if len(items) > 0 {
			// 类型参数化测试宏（TYPED_TEST/TYPED_TEST_P）合成函数：测试体中的
			// `TypeParam` 是 fixture 的类型参数。记录到函数及其局部变量，避免
			// 把 TypeParam 当作外部类型（TYPE_ARG）或外部函数（CALL）。
			if kind == model.Function && typedTestMacroOf(node, src) {
				tmplParams = "<typename TypeParam>"
				for i := range items {
					items[i].elem.GetMores()[constants.TemplateParams] = tmplParams
				}
			}
			cond := c.activeCondition(fCtx.FilePath(), node)
			for i := range items {
				it := &items[i]
				c.assignQN(it, currentQN, occurrences, src)
				markTemplateMeta(it.elem, node, src, tmplParams, specArgs, fCtx)
				it.elem.Path = fCtx.FilePath()
				it.elem.Location = helper.ExtractLocation(node, fCtx.FilePath())
				if cond != "" {
					it.elem.GetMores()[constants.Condition] = cond
				}
				// 声明/定义是 C/C++ 语义，标记写入元素元数据（core 不含该字段）。
				if it.isDecl {
					it.elem.GetMores()[constants.IsDeclaration] = true
				}
				fCtx.AddDefinition(&core.DefinitionEntry{
					Element:  it.elem,
					ParentQN: it.parentQN,
					Node:     node,
				})
			}

			if helper.IsScopeContainer(kind) {
				// 纯声明（函数/方法原型）没有函数体，其参数不是变量：
				// 不下钻参数列表，避免为原型产出 `f(int)::param` 这类幽灵 Variable。
				// 定义（Function/Method）的形参仍在作用域内，照常收集。
				if kind == model.FunctionDecl || kind == model.MethodDecl {
					return
				}
				scopeQN := items[0].elem.QualifiedName
				childOcc := make(map[string]int)
				for i := 0; i < node.ChildCount(); i++ {
					c.collectBasicDefinitions(node.Child(i), fCtx, scopeQN, tmplParams, specArgs, childOcc, depth+1)
				}
				return
			}

			// 匿名 struct/union 承载实体（决策 #2）：字段挂 typedef 名 / 变量名。
			// 多声明器（typedef struct {...} A, *B; / struct {...} s1, s2;）时每个承载实体各挂一份。
			if carriers := anonymousStructCarriers(node, items, src); len(carriers) > 0 {
				for _, carrier := range carriers {
					childOcc := make(map[string]int)
					for i := 0; i < node.ChildCount(); i++ {
						c.collectBasicDefinitions(node.Child(i), fCtx, carrier, tmplParams, specArgs, childOcc, depth+1)
					}
				}
				return
			}
		}
	}

	for i := 0; i < node.ChildCount(); i++ {
		c.collectBasicDefinitions(node.Child(i), fCtx, currentQN, tmplParams, specArgs, occurrences, depth+1)
	}
}

// collectUsingDeclaration 记录 `using ns::name;` 引入的短名与目标限定名。
func (c *Collector) collectUsingDeclaration(node coreast.Node, fCtx core.FileContext, namespaceQN string) {
	ua, ok := fCtx.(cppctx.UsingAware)
	if !ok {
		return
	}
	// `using namespace ns;` 引入整个命名空间，记录供 Resolver 做限定名/非限定名查找。
	for i := 0; i < node.ChildCount(); i++ {
		if ch := node.Child(i); ch != nil && ch.Kind() == "namespace" {
			c.collectUsingNamespace(node, ua)
			return
		}
	}
	src := *fCtx.SourceBytes()
	var qual coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		if ch := node.NamedChild(i); ch != nil && ch.Kind() == "qualified_identifier" {
			qual = ch
			break
		}
	}
	if qual == nil {
		return
	}
	nameNode := qual.ChildByFieldName("name")
	if nameNode == nil {
		return
	}
	name := strings.TrimSpace(nameNode.Utf8Text(src))
	target := strings.TrimSpace(qual.Utf8Text(src))
	// 前导 `::` 全局限定（`using ::ns::T;`）：tree-sitter 把外层
	// qualified_identifier 的 name 字段解析为内层限定名（`ns::T`），
	// 需取最后一段作为短名；目标 QN 去掉前导 `::`，与源码内 QN 形式一致。
	target = strings.TrimPrefix(target, "::")
	if i := strings.LastIndex(name, helper.QNSep); i >= 0 {
		name = name[i+len(helper.QNSep):]
	}
	if name == "" || target == "" {
		return
	}
	ua.AddUsingAliasNS(name, target, namespaceQN)
	// 类体内的 using 声明（`using Base::Base;` / `using Base::member;`）只把
	// 基类成员引入派生类，不向文件/命名空间作用域引入类型。若把它们当作类型
	// 别名，`using Response::Response;` 会让同文件里的类型名 `Response` 错解析为
	// `Response::Response`，进而把成员调用拼成 `Response::Response::method`。
	if !insideClassBody(node) {
		ua.AddUsingTypeAlias(name, target)
	}
}

// insideClassBody 判断节点是否位于 class/struct/union 体内（而非命名空间/文件）。
func insideClassBody(node coreast.Node) bool {
	for p := node.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "class_specifier", "struct_specifier", "union_specifier":
			return true
		case "namespace_definition", "translation_unit":
			return false
		}
	}
	return false
}

// collectUsingNamespace 记录 `using namespace ns;` 引入的命名空间。
func (c *Collector) collectUsingNamespace(node coreast.Node, ua cppctx.UsingAware) {
	src := *ua.SourceBytes()
	var target coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "namespace_identifier", "nested_namespace_specifier", "qualified_identifier", "identifier":
			// qualified_identifier 覆盖 `using namespace boost::property_tree;`：
			// 该形态此前未被记录，导致 Resolver 无法借助 using-directive 解析
			// `json_parser::detail::X` 这类相对限定类型名。
			target = ch
		}
	}
	if target == nil {
		return
	}
	var segs []string
	collectNamespaceSegments(target, src, &segs)
	if len(segs) == 0 {
		return
	}
	ua.AddUsingNamespace(strings.Join(segs, helper.QNSep))
}

// collectNamespaceAlias 记录 `namespace alias = target;` 的命名空间别名。
func (c *Collector) collectNamespaceAlias(node coreast.Node, fCtx core.FileContext) {
	ua, ok := fCtx.(cppctx.UsingAware)
	if !ok {
		return
	}
	src := *fCtx.SourceBytes()
	nameNode := node.ChildByFieldName("name")
	if nameNode == nil {
		return
	}
	alias := strings.TrimSpace(nameNode.Utf8Text(src))
	if alias == "" {
		return
	}
	// 目标可能是单个 namespace_identifier，也可能是 nested_namespace_specifier
	// （namespace na = outer::middle;），递归收集各段并以 :: 拼接。
	var target coreast.Node
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch == nil || ch.Equal(nameNode) {
			continue
		}
		switch ch.Kind() {
		case "namespace_identifier", "nested_namespace_specifier":
			target = ch
		}
	}
	if target == nil {
		return
	}
	var segs []string
	collectNamespaceSegments(target, src, &segs)
	if len(segs) == 0 {
		return
	}
	ua.AddNamespaceAlias(alias, strings.Join(segs, helper.QNSep))
}

// collectNamespaceSegments 递归收集 namespace_identifier 文本（支持嵌套限定名）。
func collectNamespaceSegments(node coreast.Node, src []byte, out *[]string) {
	if node == nil {
		return
	}
	if node.Kind() == "namespace_identifier" || node.Kind() == "identifier" {
		if s := strings.TrimSpace(node.Utf8Text(src)); s != "" {
			*out = append(*out, s)
		}
		return
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		collectNamespaceSegments(node.NamedChild(i), src, out)
	}
}

// anonymousStructCarriers 判定节点是否为「匿名 struct/union 的承载声明」，
// 若是则返回全部承载实体的 QN（typedef 名 / 变量名 / 字段名），供其成员字段挂载。
// 覆盖形态：typedef struct {...} Point; / struct {...} obj; / struct {...} inner;
// 多声明器形态（typedef struct {...} A, *B;）返回全部承载实体，字段各挂一份（允许冗余）。
func anonymousStructCarriers(node coreast.Node, items []identified, src []byte) []string {
	if len(items) == 0 {
		return nil
	}
	switch node.Kind() {
	case "type_definition", "declaration", "field_declaration":
	default:
		return nil
	}
	t := node.ChildByFieldName("type")
	if t == nil {
		return nil
	}
	if t.Kind() != "struct_specifier" && t.Kind() != "union_specifier" {
		return nil
	}
	if t.ChildByFieldName("name") != nil {
		return nil
	}
	// 只取承载实体（变量/字段/类型别名），函数声明器不是匿名类型的承载者。
	out := make([]string, 0, len(items))
	for _, it := range items {
		switch it.elem.Kind {
		case model.Variable, model.Field, model.Type:
			if it.elem.QualifiedName != "" {
				out = append(out, it.elem.QualifiedName)
			}
		}
	}
	return out
}

// resolveRelativeQN 将类外定义的相对限定名按当前命名空间补全前缀。
// 例：namespace app 内的 core::Base::helper -> app::core::Base::helper；
// 已含当前前缀（app::core::Base::helper）时不重复补全。
func resolveRelativeQN(full, currentQN string) string {
	if currentQN == "" {
		return full
	}
	if strings.HasPrefix(full, currentQN+helper.QNSep) {
		return full
	}
	return helper.BuildQN(currentQN, full)
}
