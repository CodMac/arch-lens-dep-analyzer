package collector

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// =============================================================================
// 元素识别
// =============================================================================

func (c *Collector) identifyElements(node coreast.Node, fCtx core.FileContext, tmplParams string) ([]identified, model.ElementKind) {
	src := *fCtx.SourceBytes()
	switch node.Kind() {
	case "function_definition":
		// 裸函数式宏调用语句紧跟 `namespace X {` 时（如
		// `Q_LOGGING_CATEGORY(...)\nnamespace Http2 {`），tree-sitter-cpp 会把整段
		// 误解析成 function_definition：宏名作返回类型、`namespace` 关键字被当成
		// 函数名、真实命名空间名落进 ERROR。`namespace` 是保留关键字，不可能作
		// 函数名，故命中即还原为命名空间元素。
		if nm, ok := misparsedNamespaceName(node, src); ok {
			return []identified{{elem: newElem(model.Namespace, nm, tmplParams)}}, model.Namespace
		}
		// `obj.method() = 0;` / `mutable_size() = 0;` 位于函数体内时，tree-sitter
		// 会把「调用 + 赋 0」误解析成无体、无返回类型的 function_definition +
		// pure_virtual_clause（与纯虚声明同形）。真实纯虚声明是类体内的
		// field_declaration，不会走到这里；整节点跳过，避免产出
		// `outer()::method()` 这类伪函数元素。
		if node.ChildByFieldName("body") == nil && node.ChildByFieldName("type") == nil && declarator.HasChildKind(node, "pure_virtual_clause") {
			return nil, ""
		}
		decl := node.ChildByFieldName("declarator")
		name, _ := declarator.FullName(decl, src)
		kind := model.Function
		if declarator.IsMethodContext(node, decl, src) {
			kind = model.Method
		}
		elem := newElem(kind, name, tmplParams)
		// `= default` / `= delete`：无函数体，但仍是类内定义（编译器生成/删除），
		// 记 is_declaration 便于区分，kind 保持定义语义。
		if node.ChildByFieldName("body") == nil {
			elem.GetMores()[constants.IsDeclaration] = true
		}
		return []identified{{elem: elem, declNode: decl, sig: declarator.ParamSignature(decl, src)}}, kind

	case "declaration":
		return c.identifyDeclaration(node, fCtx, tmplParams)

	case "field_declaration":
		decl := node.ChildByFieldName("declarator")
		if isFunc, _ := declarator.Classify(decl, src); isFunc {
			name, _ := declarator.FullName(decl, src)
			elem := newElem(model.MethodDecl, name, tmplParams)
			elem.GetMores()[constants.FunctionIsDeclaration] = true
			return []identified{{elem: elem, declNode: decl, sig: declarator.ParamSignature(decl, src), isDecl: true}}, model.MethodDecl
		}
		var out []identified
		for _, d := range declarator.Declarators(node) {
			name, _ := declarator.FullName(d, src)
			if name == "" {
				continue
			}
			out = append(out, identified{elem: newElem(model.Field, name, tmplParams), declNode: d})
			// 函数指针字段（void (*fn)(int)）同时建模为可调用方法槽：
			// 字段保留数据成员语义（赋值/使用），方法槽供 `obj->fn(...)` 的 CALL 目标，
			// 避免 CALL 指向 FIELD（展示层不接受）。
			dt := declarator.DeclTypeText(node, name, src)
			if helper.IsFunctionPointerDeclType(dt) {
				slot := newElem(model.Method, name, tmplParams)
				slotMores := slot.GetMores()
				slotMores[constants.MethodIsFunctionPointerSlot] = true
				slotMores[constants.FieldDeclType] = dt
				if sig := helper.FunctionPointerSignature(dt); sig != "" {
					slotMores[constants.FieldSignature] = sig
				}
				out = append(out, identified{
					elem:     slot,
					declNode: d,
					sig:      helper.FunctionPointerParamSig(dt),
				})
			}
		}
		if len(out) == 0 {
			return nil, ""
		}
		return out, model.Field

	case "struct_specifier", "union_specifier":
		if node.ChildByFieldName("name") == nil {
			// 匿名 struct：不产独立元素，字段挂承载实体（决策 #2）。
			return nil, ""
		}
		if declarator.IsTypeReference(node) {
			// 局部/字段声明中的类型引用（struct Node n;）不是定义。
			return nil, ""
		}
		name := declarator.NormalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
		if name == "" {
			// 条件编译分支树的解析降级：`template <class> struct TC;` 可能给出
			// 零宽的 type_identifier（文本为空），此时从声明名节点之后的源码
			// 文本恢复真实类型名，避免产出 `ns::` 这类空末段 QN。
			name = recoverTypeNameAfterNode(node.ChildByFieldName("name"), src)
		}
		if name == "" {
			return nil, ""
		}
		return []identified{newTypeIdentified(model.Struct, name, tmplParams,
			node.ChildByFieldName("body") == nil)}, model.Struct

	case "class_specifier":
		if node.ChildByFieldName("name") == nil {
			return nil, ""
		}
		if declarator.IsTypeReference(node) {
			return nil, ""
		}
		name := declarator.NormalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
		if name == "" {
			name = recoverTypeNameAfterNode(node.ChildByFieldName("name"), src)
		}
		if name == "" {
			return nil, ""
		}
		return []identified{newTypeIdentified(model.Class, name, tmplParams,
			node.ChildByFieldName("body") == nil)}, model.Class

	case "enum_specifier":
		if node.ChildByFieldName("name") == nil {
			return nil, ""
		}
		if declarator.IsTypeReference(node) {
			return nil, ""
		}
		// `enum : T { ... }`（匿名枚举 + typedef 作底层类型）：tree-sitter 不支持
		// 非内置类型作底层类型，会把 `:` 解析成 ERROR，并把底层类型 T 填进 name
		// 字段。若 enum 关键字与 name 之间存在 `:`，说明该 name 是底层类型而非
		// 枚举名，按匿名枚举处理，枚举常量挂当前容器。
		if declarator.EnumNameIsUnderlyingType(node, node.ChildByFieldName("name"), src) {
			return nil, ""
		}
		name := declarator.NormalizeDeclaredTypeName(node.ChildByFieldName("name"), src)
		// 匿名 enum（`enum : int { A, B };`）：tree-sitter-cpp 会给出一个文本为空的
		// type_identifier（非 nil），归一化后为空串。空名不能作为 QN 段，否则产出
		// `ns::` 与 `ns::::A`。按匿名处理：不产 Enum 元素，枚举常量挂当前容器。
		if name == "" {
			return nil, ""
		}
		return []identified{newTypeIdentified(model.Enum, name, tmplParams,
			node.ChildByFieldName("body") == nil)}, model.Enum

	case "enumerator":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return nil, ""
		}
		name := helper.GetNodeContent(nameNode, src)
		return []identified{{elem: newElem(model.EnumConstant, name, tmplParams)}}, model.EnumConstant

	case "type_definition":
		// typedef 可含多个声明器：typedef int TI1, TI2; / typedef struct {...} A, *B;
		var out []identified
		for _, d := range declarator.Declarators(node) {
			name, _ := declarator.FullName(d, src)
			if name == "" {
				continue
			}
			out = append(out, identified{elem: newElem(model.Type, name, tmplParams), declNode: d})
		}
		if len(out) == 0 {
			return nil, ""
		}
		return out, model.Type

	case "alias_declaration":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return nil, ""
		}
		name := helper.GetNodeContent(nameNode, src)
		return []identified{{elem: newElem(model.Type, name, tmplParams)}}, model.Type

	case "concept_definition":
		// C++20 concept 是一种具名类型约束，归 TYPE；约束表达式记 underlying。
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			for i := 0; i < node.NamedChildCount(); i++ {
				if ch := node.NamedChild(i); ch != nil && ch.Kind() == "identifier" {
					nameNode = ch
					break
				}
			}
		}
		if nameNode == nil {
			return nil, ""
		}
		name := helper.GetNodeContent(nameNode, src)
		elem := newElem(model.Type, name, tmplParams)
		elem.GetMores()[constants.IsDeclaration] = false
		elem.GetMores()[constants.TypeIsConcept] = true
		return []identified{{elem: elem}}, model.Type

	case "namespace_definition":
		nameNode := node.ChildByFieldName("name")
		name := "$anon"
		if nameNode != nil {
			name = helper.GetNodeContent(nameNode, src)
		}
		return []identified{{elem: newElem(model.Namespace, name, tmplParams)}}, model.Namespace

	case "preproc_def", "preproc_function_def":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return nil, ""
		}
		name := helper.GetNodeContent(nameNode, src)
		elem := newElem(model.Macro, name, tmplParams)
		elem.GetMores()[constants.MacroName] = name
		if v := node.ChildByFieldName("value"); v != nil {
			elem.GetMores()[constants.MacroBody] = helper.GetNodeContent(v, src)
		}
		elem.GetMores()[constants.MacroIsFunctionLike] = node.Kind() == "preproc_function_def"
		if p := node.ChildByFieldName("parameters"); p != nil {
			var params []string
			variadic := false
			for i := 0; i < p.NamedChildCount(); i++ {
				ch := p.NamedChild(i)
				if ch.Kind() == "identifier" {
					params = append(params, helper.GetNodeContent(ch, src))
				}
			}
			for i := 0; i < p.ChildCount(); i++ {
				if p.Child(i).Kind() == "..." {
					variadic = true
				}
			}
			if len(params) > 0 {
				elem.GetMores()[constants.MacroParameters] = params
			}
			if variadic {
				elem.GetMores()[constants.MacroIsVariadic] = true
			}
		}
		return []identified{{elem: elem}}, model.Macro

	case "parameter_declaration", "optional_parameter_declaration", "variadic_parameter_declaration":
		// 函数指针类型里的形参名（`void (*f)(size_t sz);` 的 sz）是类型的一部分，
		// 不是可引用变量；继续下钻会产出 `Struct::sz` 这类幽灵 Variable。
		if declarator.IsFunctionPointerParameter(node) {
			return nil, ""
		}
		name := declarator.ParamName(node, src)
		if name == "" {
			return nil, ""
		}
		return []identified{{elem: newElem(model.Variable, name, tmplParams)}}, model.Variable

	case "for_range_loop":
		// range-for 的循环变量不在 declaration 节点内（type/declarator 直接挂 for_range_loop）。
		decl := node.ChildByFieldName("declarator")
		name, _ := declarator.FullName(decl, src)
		if name == "" {
			return nil, ""
		}
		return []identified{{elem: newElem(model.Variable, name, tmplParams), declNode: decl}}, model.Variable

	case "lambda_expression":
		return []identified{{elem: newElem(model.Lambda, "lambda", tmplParams)}}, model.Lambda

	case "compound_statement":
		if !isBlockScope(node) {
			return nil, ""
		}
		elem := newElem(model.ScopeBlock, "block", tmplParams)
		if kind := blockKind(node); kind != "" {
			elem.GetMores()[constants.BlockKind] = kind
		}
		return []identified{{elem: elem}}, model.ScopeBlock
	}
	return nil, ""
}

// collectNestedNamespace 处理 C++17 嵌套 namespace 语法（namespace a::b::c）。
// 为每个前缀创建 namespace 元素（ParentQN 指向上一级），再以最内层 QN 递归子元素。
// 返回 false 表示不是嵌套形态，交由通用流程处理。
func (c *Collector) collectNestedNamespace(node coreast.Node, fCtx core.FileContext, currentQN, tmplParams string, specArgs []string, depth int) bool {
	nameNode := node.ChildByFieldName("name")
	if nameNode == nil || nameNode.Kind() != "nested_namespace_specifier" {
		return false
	}
	src := *fCtx.SourceBytes()
	full := helper.GetNodeContent(nameNode, src)
	parts := strings.Split(full, helper.QNSep)
	if len(parts) < 2 {
		return false
	}
	cond := c.activeCondition(fCtx.FilePath(), node)
	parent := currentQN
	var prefix []string
	innermost := currentQN
	for _, p := range parts {
		p = strings.TrimSpace(p)
		// C++20 允许 `namespace A::inline B`：`inline` 是修饰关键字，不是名字段。
		// 直接取文本会把 `inline B` 当作段名，产出含空格的非法命名空间 QN。
		if rest, ok := strings.CutPrefix(p, "inline "); ok {
			p = strings.TrimSpace(rest)
		}
		if p == "" {
			continue
		}
		prefix = append(prefix, p)
		qn := c.resolver.BuildQualifiedName(currentQN, strings.Join(prefix, helper.QNSep))
		elem := newElem(model.Namespace, p, tmplParams)
		elem.QualifiedName = qn
		elem.Path = fCtx.FilePath()
		elem.Location = helper.ExtractLocation(node, fCtx.FilePath())
		if cond != "" {
			elem.GetMores()[constants.Condition] = cond
		}
		fCtx.AddDefinition(&core.DefinitionEntry{
			Element:  elem,
			ParentQN: parent,
			Node:     node,
		})
		parent = qn
		innermost = qn
	}
	childOcc := make(map[string]int)
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		if ch.Kind() == "nested_namespace_specifier" {
			continue
		}
		c.collectBasicDefinitions(ch, fCtx, innermost, tmplParams, specArgs, childOcc, depth+1)
	}
	return true
}

// misparsedNamespaceName 识别「裸宏调用语句 + namespace」被 tree-sitter 误解析成
// function_definition 的形态，返回真实命名空间名。
//
// 触发条件：函数名标识符的文本恰为保留关键字 `namespace`（合法函数不可能叫该名）。
// 名字来源按 AST 形态取：
//   - 紧随其后的 ERROR 内的首个标识符（`namespace Http2` 的 Http2 落在 ERROR）；
//   - 紧随其后的 namespace_identifier/identifier；
//   - 直接就是命名空间体（匿名命名空间）。
func misparsedNamespaceName(node coreast.Node, src []byte) (string, bool) {
	kw := -1
	for i := 0; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		if ch != nil && ch.Kind() == "identifier" && strings.TrimSpace(ch.Utf8Text(src)) == "namespace" {
			kw = i
			break
		}
	}
	if kw < 0 {
		return "", false
	}
	for i := kw + 1; i < node.NamedChildCount(); i++ {
		ch := node.NamedChild(i)
		switch ch.Kind() {
		case "compound_statement", "declaration_list":
			return "$anon", true
		case "ERROR":
			if id := firstIdentifierInSubtree(ch, src); id != "" {
				return id, true
			}
		case "namespace_identifier", "identifier", "nested_namespace_specifier":
			if t := strings.TrimSpace(ch.Utf8Text(src)); t != "" {
				return t, true
			}
		}
	}
	return "$anon", true
}

// firstIdentifierInSubtree 返回子树中首个文本非空的标识符类节点文本。
func firstIdentifierInSubtree(node coreast.Node, src []byte) string {
	if node == nil {
		return ""
	}
	switch node.Kind() {
	case "identifier", "namespace_identifier", "type_identifier":
		if t := strings.TrimSpace(node.Utf8Text(src)); t != "" {
			return t
		}
		return ""
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		if t := firstIdentifierInSubtree(node.NamedChild(i), src); t != "" {
			return t
		}
	}
	return ""
}

// recoverTypeNameAfterNode 在声明名节点之后从源码文本恢复标识符。
// 用于条件编译分支树解析降级、type_identifier 退化为零宽空文本的场景。
func recoverTypeNameAfterNode(nameNode coreast.Node, src []byte) string {
	if nameNode == nil {
		return ""
	}
	i, n := nameNode.EndByte(), len(src)
	for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
		i++
	}
	if i >= n || !isIdentStartByte(src[i]) {
		return ""
	}
	j := i + 1
	for j < n && isIdentPartByte(src[j]) {
		j++
	}
	return string(src[i:j])
}

func isIdentStartByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPartByte(c byte) bool {
	return isIdentStartByte(c) || (c >= '0' && c <= '9')
}

// identifyDeclaration 处理 declaration：函数原型 → *Decl；其余声明器 → Variable。
// 混合形态（int mixf(int), mixv;）逐个声明器独立判定，不因命中首个函数而丢弃其余变量。
func (c *Collector) identifyDeclaration(node coreast.Node, fCtx core.FileContext, tmplParams string) ([]identified, model.ElementKind) {
	src := *fCtx.SourceBytes()
	// 宏语句被误解析成声明（`CGRAPH_FUNCTION_BEGIN` + `CGRAPH_ASSERT_NOT_NULL(x)`）：
	// 整节点无声明语义，跳过，避免幻影 VARIABLE 与错误 TYPE_ARG。
	if isMacroStatementDeclaration(node, src) {
		return nil, ""
	}
	decls := declarator.Declarators(node)
	if len(decls) == 0 {
		return nil, ""
	}
	// 尾置返回类型 `auto f() -> decltype(expr1, expr2, ...)` 中若 decltype 内含
	// 逗号表达式，tree-sitter 会把逗号后的内容误解析为同一声明的其余声明器
	// （如 `static_cast<...>(h)` 被当成函数声明）。带尾置返回类型的函数声明
	// 不可能再有第二个声明器，故只保留首个，避免产出假函数元素。
	if len(decls) > 1 && declarator.HasTrailingReturnType(decls[0]) {
		decls = decls[:1]
	}

	_, extern, _ := declarator.ScanStorage(node, src)
	var out []identified
	kind := model.ElementKind("")
	for _, d := range decls {
		// 结构化绑定（auto [a, b] = ...）：每个绑定名各产一个变量元素。
		if bindings := structuredBindingNames(d, src); len(bindings) > 0 {
			for _, b := range bindings {
				out = append(out, identified{elem: newElem(model.Variable, b, tmplParams), declNode: d})
			}
			if kind == "" {
				kind = model.Variable
			}
			continue
		}
		name, _ := declarator.FullName(d, src)
		if name == "" {
			continue
		}
		// C++17 类模板推导指引（`function(Args...) -> function<...>;`）：
		// 无返回类型的函数声明器 + 尾置返回类型，不是变量也不是函数元素。
		if node.ChildByFieldName("type") == nil && declarator.HasTrailingReturnType(d) {
			continue
		}
		if isFunc, _ := declarator.Classify(d, src); isFunc {
			// most vexing parse：`T x(Y(a));` 在块/文件作用域实为变量构造，
			// 不是函数声明（类体内不允许括号初始化成员，故只在此处重分类）。
			// 条件表达式初始化器（`T x(cond ? a : b)`）同样被解析成函数声明。
			_, _, vexing := helper.VexingInit(d, src)
			exprInit := helper.IsExpressionInitializedDecl(d, src)
			if !vexing && !exprInit {
				k := model.FunctionDecl
				if declarator.IsMethodContext(node, d, src) {
					k = model.MethodDecl
				}
				elem := newElem(k, name, tmplParams)
				elem.GetMores()[constants.FunctionIsDeclaration] = true
				out = append(out, identified{elem: elem, declNode: d, sig: declarator.ParamSignature(d, src), isDecl: true})
				if kind == "" {
					kind = k
				}
				continue
			}
		}
		out = append(out, identified{elem: newElem(model.Variable, name, tmplParams), declNode: d, isDecl: extern})
		if kind == "" {
			kind = model.Variable
		}
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, kind
}

// structuredBindingNames 返回结构化绑定声明器中的各绑定名。
// 形态：init_declarator -> structured_binding_declarator [ identifier, identifier, ... ]
func structuredBindingNames(decl coreast.Node, src []byte) []string {
	d := decl
	if d != nil && d.Kind() == "init_declarator" {
		d = declarator.Inner(d)
	}
	if d == nil || d.Kind() != "structured_binding_declarator" {
		return nil
	}
	var out []string
	for i := 0; i < d.NamedChildCount(); i++ {
		ch := d.NamedChild(i)
		if ch.Kind() == "identifier" {
			out = append(out, strings.TrimSpace(ch.Utf8Text(src)))
		}
	}
	return out
}

// newTypeIdentified 构造类型元素。类外定义的嵌套类型名形如
// `channel_operation::handler_work_base`：Name 取末段，完整相对限定名
// 记录在 relQN 供 assignQN 拼接 QN。
func newTypeIdentified(kind model.ElementKind, name, tmplParams string, isDecl bool) identified {
	full := ""
	if i := strings.LastIndex(name, helper.QNSep); i > 0 {
		full = name
		name = name[i+len(helper.QNSep):]
	}
	return identified{
		elem:   newElem(kind, name, tmplParams),
		isDecl: isDecl,
		relQN:  full,
	}
}

// newElem 构造一个源码元素（Location/Path 由调用方填充）。
func newElem(kind model.ElementKind, name, tmplParams string) *model.CodeElement {
	elem := &model.CodeElement{
		Kind:         kind,
		Name:         name,
		IsFormSource: true,
	}
	if tmplParams != "" {
		elem.GetMores()[constants.TemplateParams] = tmplParams
	}
	return elem
}
