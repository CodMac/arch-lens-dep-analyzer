package ele

import (
	"strings"

	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/declarator"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

func (e *Enricher) enrichFunction(elem *model.CodeElement, node coreast.Node, src []byte) {
	mores := elem.GetMores()
	// 函数体不单独建 SCOPE_BLOCK（否则局部变量 QN 会多一层 block$N），
	// 由函数元素自身代表函数体作用域，便于展示层按块折叠。
	if node.ChildByFieldName("body") != nil {
		mores[constants.BlockKind] = "function_body"
		mores[constants.BlockIsFunctionBody] = true
	}
	decl := node.ChildByFieldName("declarator")

	// 返回类型
	if t := node.ChildByFieldName("type"); t != nil {
		mores[constants.FunctionReturnType] = declarator.NormalizeTypeText(helper.GetNodeContent(t, src))
	}
	// 尾置返回类型（auto f() -> T）：语义返回类型取 `->` 后的类型，覆盖占位符 auto。
	if tr := declarator.TrailingReturnTypeText(decl, src); tr != "" {
		mores[constants.FunctionReturnType] = tr
	}
	// 转换运算符 `operator T()`：语法上无返回类型，转换目标 T 由 operator_cast
	// 的 type 字段给出，作为返回类型建模（下游据此产 RETURN 关系）。
	if oc := declarator.FindOperatorCast(decl); oc != nil {
		if t := oc.ChildByFieldName("type"); t != nil {
			mores[constants.FunctionReturnType] = declarator.NormalizeTypeText(helper.GetNodeContent(t, src))
		}
	}
	// 完整返回类型：基类型 + 声明器中位于函数名之外的指针/引用限定符（含 cv）。
	if rt := declarator.ReturnDeclTypeText(node, src); rt != "" {
		mores[constants.FunctionReturnDeclType] = rt
	}
	// 测试宏合成函数（TEST/TEST_F/...）：返回类型位保留宏名作为标记
	// （见 preproc.normalizeTestMacros），语义上测试体返回 void。还原标记，
	// 避免错误元数据与虚假 RETURN 关系。
	if rt, ok := mores[constants.FunctionReturnType].(string); ok && preproc.IsTestMacroName(rt) {
		mores[constants.FunctionReturnType] = "void"
		mores[constants.FunctionReturnDeclType] = "void"
	}

	// 参数列表
	fd := declarator.FindFunctionDeclarator(decl)
	if fd != nil {
		if pNode := fd.ChildByFieldName("parameters"); pNode != nil {
			var params []string
			variadic := declarator.HasVariadicToken(pNode)
			for i := 0; i < pNode.NamedChildCount(); i++ {
				p := pNode.NamedChild(i)
				if p.Kind() == "variadic_parameter" {
					// C grammar 用 variadic_parameter 节点，C++ grammar 用匿名 `...` token。
					variadic = true
					params = append(params, "...")
					continue
				}
				// 展示用参数列表保留原文（含模板实参），与 QN 签名口径分离。
				t := declarator.ParamTypeText(p, src, false)
				if t == "" {
					continue
				}
				if n := declarator.ParamName(p, src); n != "" {
					params = append(params, t+" "+n)
				} else {
					params = append(params, t)
				}
			}
			if variadic && (len(params) == 0 || params[len(params)-1] != "...") {
				params = append(params, "...")
			}
			// 无参函数（`f()` 与 `f(void)`）不写空参数键，保持两种写法口径一致。
			if len(params) > 0 && !(len(params) == 1 && params[0] == "void") {
				mores[constants.FunctionParameters] = params
			}
			if variadic {
				mores[constants.FunctionIsVariadic] = true
			}
		}
	}

	// 修饰符：storage_class_specifier / type_qualifier / virtual
	var mods []string
	isVirtual := false
	// 声明节点上的 const/volatile 属于返回类型（如 `const int& f() const`），
	// 不是函数修饰符；函数修饰符的 const/volatile 只在函数声明符上。
	scanModifiers(node, src, &mods, &isVirtual, true)
	if fd != nil {
		scanModifiers(fd, src, &mods, &isVirtual, false)
	}
	if len(mods) > 0 {
		if elem.Extra == nil {
			elem.Extra = &model.Extra{}
		}
		elem.Extra.Modifiers = mods
	}
	if isVirtual {
		mores[constants.FunctionIsVirtual] = true
	}
	for _, m := range mods {
		switch m {
		case "override":
			mores[constants.FunctionIsOverride] = true
		case "final":
			mores[constants.FunctionIsFinal] = true
		}
	}

	// 纯虚函数：field_declaration 的 default_value 为 0
	if node.Kind() == "field_declaration" {
		if dv := node.ChildByFieldName("default_value"); dv != nil {
			if strings.TrimSpace(dv.Utf8Text(src)) == "0" {
				mores[constants.FunctionIsPureVirtual] = true
			}
		}
	}

	// explicit / noexcept：explicit 在声明节点上，noexcept 在函数声明符上。
	if declarator.HasChildKind(node, "explicit_function_specifier") || declarator.HasChildKind(fd, "explicit_function_specifier") {
		mores[constants.FunctionIsExplicit] = true
	}
	if declarator.HasChildKind(node, "noexcept") || declarator.HasChildKind(fd, "noexcept") {
		mores[constants.FunctionIsNoexcept] = true
	}

	// = default / = delete：function_definition 无函数体，由子句节点区分。
	if declarator.HasChildKind(node, "default_method_clause") {
		mores[constants.FunctionIsDefaulted] = true
	}
	if declarator.HasChildKind(node, "delete_method_clause") {
		mores[constants.FunctionIsDeleted] = true
	}

	// 名称语义
	name := elem.Name
	if strings.HasPrefix(name, "operator") {
		mores[constants.FunctionIsOperator] = true
	}
	if strings.HasPrefix(name, "~") {
		mores[constants.FunctionIsDestructor] = true
	}
	if node.ChildByFieldName("type") == nil && !strings.HasPrefix(name, "~") && !strings.HasPrefix(name, "operator") {
		mores[constants.FunctionIsConstructor] = true
	}
}

func scanModifiers(node coreast.Node, src []byte, mods *[]string, isVirtual *bool, skipCV bool) {
	if node == nil {
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		ch := node.Child(i)
		switch ch.Kind() {
		case "storage_class_specifier", "virtual_specifier":
			*mods = append(*mods, helper.GetNodeContent(ch, src))
		case "type_qualifier":
			text := helper.GetNodeContent(ch, src)
			if skipCV && (text == "const" || text == "volatile") {
				continue
			}
			*mods = append(*mods, text)
		case "virtual":
			*isVirtual = true
			*mods = append(*mods, "virtual")
		}
	}
}
