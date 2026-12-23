package symbol_resolver

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

type exprForm int

const (
	formIdent     exprForm = iota // 裸标识符：name
	formMember                    // 成员访问：recv.name / recv->name
	formScoped                    // 限定访问：scope::name
	formCall                      // 调用：callee(...)
	formNew                       // new T(...)
	formCast                      // (T)x / static_cast<T>(x)
	formText                      // 纯文本接收者（公开 SPI 传入 receiver 字符串时）
	formSubscript                 // 下标：recv[i]（静态类型为容器元素类型）
)

// expr 是动作节点的归一化描述（段 1 产出）。
// 段 2 只依赖本结构，不再关心原始 AST 形态。
type expr struct {
	form     exprForm
	node     coreast.Node   // 表达式节点（可为 nil）
	recv     *expr          // 接收者表达式（formMember / formScoped / formCall）
	name     string         // 成员名 / 函数名 / 标识符
	typeText string         // formNew / formCast 的类型文本
	text     string         // formText 的接收者原文
	argc     int            // formCall 的实参个数
	args     []coreast.Node // formCall 的实参节点（重载类型匹配用）
	global   bool           // 前导 `::`（全局作用域限定）
	arrow    bool           // formMember 是否用 `->` 访问（`->` 才解包智能指针）
	// calleeScoped 记录 formCall 的被调者原本是限定访问（A::f）还是成员访问
	// （obj.f / p->f）。normalize 把 callee 的 form 覆盖为 formCall 后，
	// 接收者语义（类型/命名空间 vs 值）只能靠该标记区分。
	calleeScoped bool

	// typeResolved/typeElem 缓存本次动作解析中 typeOf 的结果。
	// typeOf 与 memberReceiverType/resolveValue/resolveFunc 互相递归，同一条
	// 接收者子链会被多次重复求值（链式调用上呈指数级），folly 中可致分钟级
	// 卡死。expr 树由 normalize 按动作节点新建、仅单线程使用，故可就地缓存；
	// 缓存先置位后求值，重入同一表达式（理论上不存在）时直接返回 nil 断开环。
	typeResolved bool
	typeElem     *model.CodeElement
}

// normalize 将任意动作节点折叠为统一的 expr（段 1）。
func (r *SymbolResolver) normalize(node coreast.Node, src []byte) *expr {
	return r.normalizeDepth(node, src, 0)
}

func (r *SymbolResolver) normalizeDepth(node coreast.Node, src []byte, depth int) *expr {
	if node == nil || depth > maxASTDepth {
		return nil
	}
	switch node.Kind() {
	case "identifier", "field_identifier", "type_identifier", "namespace_identifier",
		"operator_name", "destructor_name", "primitive_type", "sized_type_specifier":
		return &expr{form: formIdent, node: node, name: strings.TrimSpace(node.Utf8Text(src))}

	case "field_expression":
		field := node.ChildByFieldName("field")
		if field == nil {
			return nil
		}
		// `obj.template f<X>` 的 field 是 dependent_name / template_method：
		// 归一化以剥离 `template` 消歧符与模板实参。
		name := ""
		switch field.Kind() {
		case "template_function", "template_method", "dependent_name":
			if ne := r.normalizeDepth(field, src, depth+1); ne != nil && ne.name != "" {
				name = ne.name
			}
		}
		if name == "" {
			name = helper.GetNodeContent(field, src)
		}
		return &expr{
			form:  formMember,
			node:  node,
			recv:  r.normalizeDepth(node.ChildByFieldName("argument"), src, depth+1),
			name:  name,
			arrow: fieldExprArrow(node),
		}

	case "qualified_identifier":
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			return nil
		}
		// name 节点可能是 template_function：递归归一化以剥离模板实参与内部空白，
		// 否则外部兜底 QN 会残留 `<...>`（如 async_initiate<CompletionToken, ...>）。
		// 注意：tree-sitter 对 `a::b::c` 采用左嵌套，外层 name 可能是 qualified_identifier
		// （如 detail::svc::f 的 name 是 `svc::f`），此时必须保留原始限定文本，
		// 否则会丢掉中间段导致误命中同名成员。
		name := strings.TrimSpace(nameNode.Utf8Text(src))
		// name 节点可能是 template_function / dependent_name（`A::template f<X>`）：
		// 递归归一化以剥离 `template` 消歧符与模板实参。
		// 左嵌套限定名（`a::b::c` 的 name 是 `b::c`）保留相对限定名，
		// 但同样剥离内层的 `template` 与实参。
		switch nameNode.Kind() {
		case "template_function", "template_method", "dependent_name":
			if ne := r.normalizeDepth(nameNode, src, depth+1); ne != nil && ne.name != "" {
				name = ne.name
			}
		case "qualified_identifier":
			if ne := r.normalizeDepth(nameNode, src, depth+1); ne != nil {
				if full := flattenExprName(ne); full != "" {
					name = full
				}
			}
		}
		// 前导 `::`（全局作用域）：AST 首子为 `::` 且无 scope 字段。
		global := false
		if c0 := node.Child(0); c0 != nil && c0.Kind() == "::" {
			global = true
		}
		return &expr{
			form:   formScoped,
			node:   node,
			recv:   r.normalizeDepth(node.ChildByFieldName("scope"), src, depth+1),
			name:   name,
			global: global,
		}

	case "call_expression":
		// `this->operator!=(x)` / `this->operator*()`：tree-sitter 把 function
		// 字段退化为 `this`，运算符名在 ERROR 子节点。按成员调用归一化。
		if opName, ok := helper.ThisOperatorCall(node, src); ok {
			return &expr{
				form:  formMember,
				node:  node,
				recv:  r.normalizeDepth(node.ChildByFieldName("function"), src, depth+1),
				name:  opName,
				arrow: true,
			}
		}
		fnNode := node.ChildByFieldName("function")
		callee := r.normalizeDepth(fnNode, src, depth+1)
		if callee == nil {
			return nil
		}
		// 立即调用的 lambda：保留 lambda 节点本身，供段 2 直接命中 Lambda 元素。
		if fnNode != nil && fnNode.Kind() == "lambda_expression" {
			callee.form = formCall
			callee.node = fnNode
			callee.name = "lambda"
			if args := node.ChildByFieldName("arguments"); args != nil {
				callee.argc = args.NamedChildCount()
				callee.args = namedChildren(args)
			}
			return callee
		}
		// static_cast<T>(x) 等：保持转换语义，不当作普通调用。
		if callee.form == formCast {
			return callee
		}
		// 记录被调者原本是限定访问（A::f）还是成员访问（obj.f / p->f）：
		// 覆盖为 formCall 后，接收者按类型/命名空间还是按值解析依赖此标记。
		callee.calleeScoped = callee.form == formScoped
		callee.form = formCall
		callee.node = node
		if args := node.ChildByFieldName("arguments"); args != nil {
			callee.argc = args.NamedChildCount()
			callee.args = namedChildren(args)
		}
		return callee

	case "new_expression":
		return &expr{form: formNew, node: node, typeText: typeNodeName(node.ChildByFieldName("type"), src)}

	case "compound_literal_expression":
		// C++ 花括号临时对象 `T{...}`：按类型构造处理。作为调用被调者时
		// （`T{}(args)`）表示临时对象上的 operator() 调用。
		return &expr{form: formNew, node: node, typeText: typeNodeName(node.ChildByFieldName("type"), src)}

	case "cast_expression":
		return &expr{form: formCast, node: node, typeText: typeNodeName(node.ChildByFieldName("type"), src)}

	case "lambda_expression":
		// 立即调用 lambda 作为被调者：名称固定为 lambda，由 resolveFunc 按节点
		// 命中 Lambda 元素；避免默认分支把整段 lambda 源码当函数名。
		return &expr{form: formIdent, node: node, name: "lambda"}

	case "template_type":
		// 模板类型作接收者/限定名段（std::allocator_traits<decltype(d.alloc)>）：
		// 剥离模板实参保留限定名，避免实参（含 typename/decltype）进入 QN。
		return &expr{form: formIdent, node: node, name: helper.BaseTypeName(strings.TrimSpace(node.Utf8Text(src)))}

	case "dependent_name":
		// `template X<...>` 消歧符：取内部模板名的归一化结果，
		// 剥离前导 `template` 关键字与模板实参。
		for i := 0; i < node.NamedChildCount(); i++ {
			ch := node.NamedChild(i)
			if ch.Kind() == "template_function" || ch.Kind() == "template_method" {
				if ne := r.normalizeDepth(ch, src, depth+1); ne != nil {
					return ne
				}
			}
		}
		if n := node.NamedChildCount(); n > 0 {
			return r.normalizeDepth(node.NamedChild(n-1), src, depth+1)
		}
		return nil

	case "template_function", "template_method":
		nameNode := node.ChildByFieldName("name")
		name := ""
		if nameNode != nil {
			name = strings.TrimSpace(nameNode.Utf8Text(src))
		}
		if isCastKeyword(name) {
			return &expr{form: formCast, node: node, typeText: castTemplateArg(node, src)}
		}
		if nameNode != nil {
			return r.normalizeDepth(nameNode, src, depth+1)
		}
		return nil

	case "pointer_expression", "parenthesized_expression":
		arg := node.ChildByFieldName("argument")
		if arg == nil {
			for i := 0; i < node.NamedChildCount(); i++ {
				arg = node.NamedChild(i)
				break
			}
		}
		return r.normalizeDepth(arg, src, depth+1)

	case "subscript_expression":
		// 保留下标形态：接收者类型是容器，静态类型需解包为元素类型
		// （net_->input_blobs()[0]->cpu_data() 应解析到 Blob 的成员）。
		if arg := node.ChildByFieldName("argument"); arg != nil {
			return &expr{form: formSubscript, node: node, recv: r.normalizeDepth(arg, src, depth+1)}
		}
		return nil

	case "pointer_declarator", "reference_declarator", "array_declarator",
		"function_declarator", "parenthesized_declarator", "attributed_declarator":
		// 声明器链：`TypeX *n = ...` 的 init_declarator.declarator 是 pointer_declarator，
		// 需取内层标识符，否则名称退化为 "*n" 导致初始化 ASSIGN 解析不到变量本身。
		if inner := node.ChildByFieldName("declarator"); inner != nil {
			return r.normalizeDepth(inner, src, depth+1)
		}
		if node.NamedChildCount() > 0 {
			return r.normalizeDepth(node.NamedChild(0), src, depth+1)
		}
		return nil

	case "binary_expression":
		// 成员函数指针调用 (s->*pm)(...) / (s.*pm)(...)：不建模为普通 CALL，
		// 否则会退化为畸形外部符号（s->*）。
		if op := node.ChildByFieldName("operator"); op != nil {
			switch strings.TrimSpace(op.Utf8Text(src)) {
			case "->*", ".*":
				return nil
			}
		}

	case "ERROR":
		// 语法错误节点（如 tree-sitter 无法解析的 (s->*pm)）：不产伪符号。
		return nil
	}

	// 未知形态：退化为裸标识符（名称取原文）。
	return &expr{form: formIdent, node: node, name: strings.TrimSpace(node.Utf8Text(src))}
}

// flattenExprName 把归一化表达式还原为限定名字符串（formScoped 递归拼接）。
func flattenExprName(e *expr) string {
	if e == nil {
		return ""
	}
	switch e.form {
	case formScoped:
		recv := flattenExprName(e.recv)
		if recv == "" {
			return e.name
		}
		return helper.BuildQN(recv, e.name)
	case formIdent, formMember, formText:
		if e.name != "" {
			return e.name
		}
		return e.text
	}
	return e.name
}

// receiverQNText 返回可作为 QN 前缀的接收者文本：
// 仅限归一化后的限定名/标识符（formScoped/formIdent），表达式型接收者返回空。
func receiverQNText(e *expr) string {
	if e == nil {
		return ""
	}
	switch e.form {
	case formScoped, formIdent:
		return flattenExprName(e)
	}
	return ""
}

// receiverIsScope 判断调用的接收者应按「类型/命名空间限定符」解析（A::f），
// 而非按值表达式解析（obj.f / p->f）。formCall 由 normalize 覆盖而来，
// 需借助 calleeScoped 还原被调者原本的形态。
func receiverIsScope(e *expr) bool {
	if e == nil {
		return false
	}
	if e.form == formScoped {
		return true
	}
	return e.form == formCall && e.calleeScoped
}

// isThisReceiver 判断接收者是否为 this / *this（值为宿主对象，不是类型/命名空间）。
func isThisReceiver(e *expr) bool {
	if e == nil {
		return false
	}
	if e.form == formText {
		t := strings.TrimSpace(e.text)
		return t == "this" || t == "*this"
	}
	return e.form == formIdent && strings.TrimSpace(e.name) == "this"
}

// exprText 返回表达式的源码文本（外部兜底 QN 用）。
func exprText(e *expr, src []byte) string {
	if e == nil {
		return ""
	}
	if e.form == formText {
		return e.text
	}
	if e.node != nil {
		return helper.GetNodeContent(e.node, src)
	}
	return e.text
}

// normalizeQualifiedReceiver 把接收者文本归一化为合法限定标识符（A::B::C）。
// 若文本含成员访问/调用/下标/花括号/模板等表达式成分，返回 ""，
// 让调用方退化为裸名，避免把源码表达式写进 QN（GAP-1）。
func normalizeQualifiedReceiver(s string) string {
	s = strings.TrimSpace(s)
	// 依赖类型前缀 typename 不是限定名的一部分。
	s = strings.TrimPrefix(s, "typename ")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "::")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return ""
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			ok := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
			if !ok && !(i > 0 && c >= '0' && c <= '9') {
				return ""
			}
		}
		out = append(out, p)
	}
	return strings.Join(out, "::")
}

// =============================================================================
// 段 2：查找
// =============================================================================

// wantKind 是段 2 的期望解析类别。
type wantKind int

const (
	wantValue wantKind = iota // 变量/字段/枚举常量
	wantFunc                  // 函数/方法
	wantType                  // 类型
)

// resolveExpr 按期望类别解析归一化表达式（段 2 入口）。
