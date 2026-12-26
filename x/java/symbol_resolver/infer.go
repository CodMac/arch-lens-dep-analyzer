package symbol_resolver

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// =============================================================================
// 实参收集与重载类型推断
// =============================================================================

// TypeInferencer 负责表达式/实参的静态类型推断。
// 仅依赖 SymbolResolver 的符号查找能力（ResolveVar/ResolveFunc/作用域回溯），
// 与解析入口解耦，便于复用与单独测试。
type TypeInferencer struct {
	resolver *SymbolResolver
}

// collectArgs 从调用节点收集实参数量与推断类型。
func (inf *TypeInferencer) collectArgs(gc core.GlobalContext, node coreast.Node, fc core.FileContext) (int, []string) {
	if node == nil {
		return 0, nil
	}
	invNode := inf.resolver.findInvocationNode(node)
	if invNode == nil {
		return 0, nil
	}
	args := invNode.ChildByFieldName("arguments")
	if args == nil {
		return 0, nil
	}
	argCount := args.NamedChildCount()
	types := make([]string, 0, argCount)
	for i := 0; i < argCount; i++ {
		types = append(types, inf.inferArgType(gc, args.NamedChild(i), fc))
	}
	return argCount, types
}

// inferArgType 推断单个实参的大致类型。
// 支持字面量/对象创建/数组创建/强转（已有），以及标识符/字段访问/方法调用（C-6 新增），
// 使 pickBestOverload 能区分双重重载（如 hasPlainJavaAnnotationsOnly(Object)/(Class<?>)）。
func (inf *TypeInferencer) inferArgType(gc core.GlobalContext, arg coreast.Node, fc core.FileContext) string {
	if arg == nil {
		return "unknown"
	}
	src := *fc.SourceBytes()
	switch arg.Kind() {
	case "string_literal":
		return "String"
	case "character_literal":
		return "char"
	case "decimal_integer_literal", "hex_integer_literal", "binary_integer_literal", "octal_integer_literal":
		// 整数字面量的 long 后缀决定类型：`1L` 不能被当成 int（否则
		// `f(int)/f(long)` 会按声明顺序或加宽误选 int 重载）。
		return integerLiteralType(arg.Utf8Text(src))
	case "decimal_floating_point_literal", "hex_floating_point_literal":
		return floatingLiteralType(arg.Utf8Text(src))
	case "true", "false":
		return "boolean"
	case "null_literal":
		return "null"
	case "class_literal":
		// `X.class` 的静态类型恒为 java.lang.Class。
		return "java.lang.Class"
	case "binary_expression":
		return inf.inferBinaryType(gc, fc, arg)
	case "unary_expression":
		return inf.inferUnaryType(gc, fc, arg)
	case "ternary_expression":
		return inf.inferTernaryType(gc, fc, arg)
	case "switch_expression":
		return inf.inferSwitchExpressionType(gc, fc, arg)
	case "instanceof_expression":
		return "boolean"
	case "object_creation_expression", "cast_expression":
		if t := arg.ChildByFieldName("type"); t != nil {
			// 按声明点作用域解析为 QN：`new Model()` 可能同时存在单类型导入的同名外部
			// 类型与同包同名类型，只返回裸名会让重载消歧把两者视为等价并选中先声明的
			// 重载（如 this(new Model()) 误回指当前构造器）。
			// cast 可能是数组类型 `(byte[]) x`，数组维度参与重载签名，需保留。
			base, arraySuffix := helper.SplitArraySuffix(t.Utf8Text(src))
			raw := helper.Clean(base)
			if elem := helper.ResolveTypeNameAt(gc, fc, arg, raw); elem != nil {
				return elem.QualifiedName + arraySuffix
			}
			return raw + arraySuffix
		}
		return "unknown"
	case "array_creation_expression":
		if t := arg.ChildByFieldName("type"); t != nil {
			raw := helper.Clean(t.Utf8Text(src))
			// 维度个数由 dimensions/dimensions_expr 子节点决定：`new int[2][3]`
			// 的 type 字段只是 `int`，固定拼一个 "[]" 会把二维数组压成一维。
			dims := 0
			for i := 0; i < arg.NamedChildCount(); i++ {
				switch arg.NamedChild(i).Kind() {
				case "dimensions", "dimensions_expr":
					dims++
				}
			}
			if dims == 0 {
				dims = 1
			}
			suffix := strings.Repeat("[]", dims)
			if elem := helper.ResolveTypeNameAt(gc, fc, arg, raw); elem != nil {
				return elem.QualifiedName + suffix
			}
			return raw + suffix
		}
		return "unknown"
	case "array_access":
		// 数组下标：元素类型 = 被索引表达式的类型去掉一维数组。
		// 支持变量/字段/方法返回/嵌套下标（matrix[0] -> int[]）。
		if arr := arg.ChildByFieldName("array"); arr != nil {
			if t := inf.inferArgType(gc, arr, fc); t != "" && t != "unknown" {
				base, suffix := helper.SplitArraySuffix(t)
				if suffix != "" {
					return base + suffix[2:]
				}
			}
		}
		return "unknown"
	case "parenthesized_expression":
		if n := arg.NamedChild(0); n != nil {
			return inf.inferArgType(gc, n, fc)
		}
		return "unknown"
	case "this", "super":
		// `this`/`super` 是独立节点类型，不是变量；按所在类型/父类型推断。
		// `f(this)` 若退化为 unknown，会在同元数重载间按声明顺序误选。
		if container := helper.GetBestElement(fc, arg, []model.ElementKind{
			model.Class, model.Interface, model.Enum, model.AnonymousClass,
		}); container != nil {
			if arg.Kind() == "this" {
				return container.QualifiedName
			}
			for _, rawSuper := range helper.InheritanceSupertypes(container) {
				if parents := helper.ResolveInheritanceParent(gc, fc, container, helper.Clean(rawSuper)); len(parents) > 0 {
					return parents[0].Element.QualifiedName
				}
			}
		}
		return "unknown"
	case "identifier":
		// 变量/参数/类成员字段：按声明类型推断。
		sym := arg.Utf8Text(src)
		if t := inf.inferTypeFromVar(gc, fc, arg, sym); t != "" {
			return t
		}
		return "unknown"
	case "field_access":
		// obj.field / Type.CONST：按字段声明类型推断。
		if t := inf.inferTypeFromFieldAccess(gc, fc, arg); t != "" {
			return t
		}
		return "unknown"
	case "method_invocation":
		// fn()：按方法返回类型推断。
		if t := inf.inferTypeFromMethodCall(gc, fc, arg); t != "" {
			return t
		}
		return "unknown"
	default:
		return "unknown"
	}
}

// inferTypeFromVar 依据变量/参数/类成员字段的声明类型推断实参类型。
// 复用 ResolveVar：局部变量/参数命中 VariableTypeWithQN（回退 VariableRawType），
// 类成员字段经 resolveInScopeHierarchy 命中 Field 的 FieldRawType。
func (inf *TypeInferencer) inferTypeFromVar(gc core.GlobalContext, fc core.FileContext, node coreast.Node, symbol string) string {
	if varElem := inf.resolver.ResolveVar(gc, fc, node, "", symbol); varElem != nil && varElem.Extra != nil {
		// 枚举常量没有字段类型 Mores，其静态类型就是声明它的枚举。
		if varElem.Kind == model.EnumConstant {
			return varElem.EnclosingQN
		}
		if t, ok := varElem.Extra.Mores[constants.VariableTypeWithQN].(string); ok && t != "" {
			return helper.CleanPreserveArray(t)
		}
		if t, ok := varElem.Extra.Mores[constants.VariableRawType].(string); ok && t != "" {
			return helper.CleanPreserveArray(t)
		}
		if t, ok := varElem.Extra.Mores[constants.FieldRawType].(string); ok && t != "" {
			return helper.CleanPreserveArray(t)
		}
	}
	return ""
}

// inferTypeFromFieldAccess 依据字段访问（obj.field / Type.CONST）的字段声明类型推断实参类型。
func (inf *TypeInferencer) inferTypeFromFieldAccess(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	obj := node.ChildByFieldName("object")
	fieldNode := node.ChildByFieldName("field")
	if obj == nil || fieldNode == nil {
		return ""
	}
	src := *fc.SourceBytes()
	fieldName := fieldNode.Utf8Text(src)

	// 场景 A：类型静态常量访问（Type.CONST）——receiver 是类型名。
	if obj.Kind() == "identifier" || obj.Kind() == "scoped_type_identifier" {
		objName := helper.Clean(obj.Utf8Text(src))
		if ents := helper.PreciseResolve(gc, fc, objName); len(ents) > 0 {
			recv := ents[0].Element
			if recv.Kind == model.Class || recv.Kind == model.Interface || recv.Kind == model.Enum {
				// 枚举常量按完整 QN 直接判定：它们不是普通 Field，成员解析路径
				// 可能不返回，静态类型应为其枚举自身。
				if e, ok := core.FindByQualifiedNameScoped(gc, fc, gc.BuildQualifiedName(recv.QualifiedName, fieldName)); ok &&
					e.Element.Kind == model.EnumConstant {
					return recv.QualifiedName
				}
				if field := inf.resolver.resolveInScopeHierarchy(gc, fc, nil, recv.QualifiedName, fieldName, true, recv); field != nil {
					// `EnumType.CONST` 的静态类型是枚举自身，而不是字段类型。
					if field.Kind == model.EnumConstant {
						return recv.QualifiedName
					}
					if field.Extra != nil {
						if t, ok := field.Extra.Mores[constants.FieldRawType].(string); ok && t != "" {
							return helper.CleanPreserveArray(t)
						}
					}
				}
			}
		}
	}

	// 场景 B：实例字段访问（obj.field）——先解析 obj 类型。
	// 走 inferArgType 而非仅 inferTypeFromVar：`this.field` / `super.field`
	// 的 object 不是变量，只有统一入口能给出接收者类型。
	t := inf.inferArgType(gc, obj, fc)
	if t == "unknown" || t == "" {
		t = inf.inferTypeFromVar(gc, fc, obj, obj.Utf8Text(src))
	}
	if t != "" && t != "unknown" {
		if ents := helper.PreciseResolve(gc, fc, t); len(ents) > 0 {
			recv := ents[0].Element
			if recv.Kind == model.Class || recv.Kind == model.Interface || recv.Kind == model.Enum {
				if field := inf.resolver.resolveInScopeHierarchy(gc, fc, nil, recv.QualifiedName, fieldName, false, recv); field != nil && field.Extra != nil {
					if ft, ok := field.Extra.Mores[constants.FieldRawType].(string); ok && ft != "" {
						return helper.CleanPreserveArray(ft)
					}
				}
			}
		}
	}
	return ""
}

// inferTypeFromMethodCall 依据方法返回类型推断实参类型（fn() / obj.fn()）。
func (inf *TypeInferencer) inferTypeFromMethodCall(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	src := *fc.SourceBytes()

	// 提取调用目标（含 receiver 的完整形态，如 obj.fn 或 fn）。
	var recv string
	var name string
	if obj := node.ChildByFieldName("object"); obj != nil {
		recv = helper.Clean(obj.Utf8Text(src))
	}
	if n := node.ChildByFieldName("name"); n != nil {
		name = n.Utf8Text(src)
	} else {
		// 泛型方法调用形态：name 可能为 type_arguments，跳过取后续具名 identifier。
		for i := 0; i < node.NamedChildCount(); i++ {
			child := node.NamedChild(i)
			if child.Kind() == "identifier" {
				name = child.Utf8Text(src)
				break
			}
		}
	}
	if name == "" {
		return ""
	}

	// 方法返回类型：优先 MethodReturnTypeWithQN，回退 MethodReturnType。
	retQN := ""
	if method := inf.resolver.ResolveFunc(gc, fc, node, recv, name); method != nil && method.Extra != nil {
		if qn, ok := method.Extra.Mores[constants.MethodReturnTypeWithQN].(string); ok && qn != "" {
			retQN = qn
		} else if raw, ok := method.Extra.Mores[constants.MethodReturnType].(string); ok && raw != "" {
			retQN = raw
		}
	}
	if retQN == "" || retQN == "void" {
		// 外部方法（JDK 等）内部没有 MethodReturnType Mores，按下述顺序补推断，
		// 避免实参类型退化为 unknown 后由声明顺序决胜（同元数重载易选到调用者自身）：
		//   1. `Collection.toArray(T[])` 的返回类型 = 传入的数组实参类型（泛型契约）；
		//   2. 标准库最小知识表（包装拆箱、Object/Throwable/String/集合常用方法）。
		if name == "toArray" {
			if args := node.ChildByFieldName("arguments"); args != nil && args.NamedChildCount() == 1 {
				if t := inf.inferArgType(gc, args.NamedChild(0), fc); strings.HasSuffix(t, "[]") {
					return t
				}
			}
		}
		recvType := ""
		if obj := node.ChildByFieldName("object"); obj != nil {
			recvType = inf.inferArgType(gc, obj, fc)
			if recvType == "" || recvType == "unknown" {
				// 静态调用 `Integer.parseInt(...)` 的 object 是类型名，按变量推断
				// 得不到结果，退回源码类型文本交给标准库知识表。
				recvType = helper.Clean(obj.Utf8Text(src))
			}
		}
		if t, ok := helper.KnownJdkReturnType(recvType, name); ok {
			return t
		}
		return ""
	}
	return helper.CleanPreserveArray(retQN)
}

// integerLiteralType 按 long 后缀区分整数字面量（十进制/十六/二进制/八进制
// 共用同一规则）：`1` -> int，`1L` -> long。
func integerLiteralType(text string) string {
	if strings.HasSuffix(text, "L") || strings.HasSuffix(text, "l") {
		return "long"
	}
	return "int"
}

// floatingLiteralType 按 float 后缀区分浮点字面量：`1.0` -> double，`1.0f` -> float。
func floatingLiteralType(text string) string {
	if strings.HasSuffix(text, "f") || strings.HasSuffix(text, "F") {
		return "float"
	}
	return "double"
}

// inferBinaryType 推断二元表达式的静态类型（JLS §15.17–15.18 / §15.21–15.24）：
// 比较/相等/逻辑运算 -> boolean；`+` 含字符串操作数 -> String；其余按数值提升。
func (inf *TypeInferencer) inferBinaryType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	src := *fc.SourceBytes()
	op := ""
	if n := node.ChildByFieldName("operator"); n != nil {
		op = n.Utf8Text(src)
	}
	if op == "" {
		return "unknown"
	}
	left := node.ChildByFieldName("left")
	right := node.ChildByFieldName("right")
	lt := inf.inferArgType(gc, left, fc)
	rt := inf.inferArgType(gc, right, fc)

	switch op {
	case "&&", "||", "==", "!=", "<", ">", "<=", ">=":
		return "boolean"
	case "+":
		// 任一操作数为 String（含字符串字面量）即字符串拼接。
		if isStringType(lt) || isStringType(rt) || isStringLiteralNode(left) || isStringLiteralNode(right) {
			return "String"
		}
		return numericPromote(lt, rt)
	case "-", "*", "/", "%":
		return numericPromote(lt, rt)
	case "&", "|", "^":
		if lt == "boolean" || rt == "boolean" {
			return "boolean"
		}
		return numericPromote(lt, rt)
	case "<<", ">>", ">>>":
		return unaryNumericPromote(lt)
	}
	return "unknown"
}

// inferUnaryType 推断一元表达式类型：`!` -> boolean，`+`/`-`/`~` 走一元数值提升。
func (inf *TypeInferencer) inferUnaryType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	src := *fc.SourceBytes()
	op := ""
	if n := node.ChildByFieldName("operator"); n != nil {
		op = n.Utf8Text(src)
	}
	operand := node.ChildByFieldName("operand")
	if op == "!" {
		return "boolean"
	}
	if op == "+" || op == "-" || op == "~" {
		return unaryNumericPromote(inf.inferArgType(gc, operand, fc))
	}
	return "unknown"
}

// inferTernaryType 推断三元表达式类型：两分支同型取该类型；`null` 分支取另一
// 分支类型；数值分支按二元数值提升。无法确定时保持 unknown，不猜。
func (inf *TypeInferencer) inferTernaryType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	cons := inf.inferArgType(gc, node.ChildByFieldName("consequence"), fc)
	alt := inf.inferArgType(gc, node.ChildByFieldName("alternative"), fc)
	if cons == alt {
		return cons
	}
	if cons == "null" {
		return alt
	}
	if alt == "null" {
		return cons
	}
	if t := numericPromote(cons, alt); t != "" {
		return t
	}
	return "unknown"
}

// inferSwitchExpressionType 推断 switch 表达式类型：取第一条以表达式形式产出
// 结果的 switch_rule 的类型（`case 1 -> 1;`）。分支体是 block 时取块内首条
// 表达式语句。混合/无法确定的形态保持 unknown。
func (inf *TypeInferencer) inferSwitchExpressionType(gc core.GlobalContext, fc core.FileContext, node coreast.Node) string {
	body := node.ChildByFieldName("body")
	if body == nil {
		return "unknown"
	}
	for i := 0; i < body.NamedChildCount(); i++ {
		rule := body.NamedChild(i)
		if rule.Kind() != "switch_rule" {
			continue
		}
		for j := 0; j < rule.NamedChildCount(); j++ {
			child := rule.NamedChild(j)
			switch child.Kind() {
			case "expression_statement":
				if n := child.NamedChild(0); n != nil {
					return inf.inferArgType(gc, n, fc)
				}
			case "block":
				for k := 0; k < child.NamedChildCount(); k++ {
					if stmt := child.NamedChild(k); stmt.Kind() == "expression_statement" {
						if n := stmt.NamedChild(0); n != nil {
							return inf.inferArgType(gc, n, fc)
						}
					}
				}
			}
		}
	}
	return "unknown"
}

// isStringType 判断类型文本是否为 String。
func isStringType(t string) bool {
	base, _ := helper.SplitArraySuffix(helper.Clean(t))
	return base == "String" || base == "java.lang.String"
}

// isStringLiteralNode 判断节点是否字符串字面量（含文本块）。
func isStringLiteralNode(n coreast.Node) bool {
	return n != nil && n.Kind() == "string_literal"
}

// numericRank 数值类型提升序（byte/short/char 先提升为 int）。
var numericRank = map[string]int{"int": 1, "long": 2, "float": 3, "double": 4}

// numericPromote 计算二元数值运算结果类型；任一操作数非数值/未知时返回 ""。
func numericPromote(a, b string) string {
	a = numericBase(a)
	b = numericBase(b)
	ra, okA := numericRank[a]
	rb, okB := numericRank[b]
	if !okA || !okB {
		return ""
	}
	if ra >= rb {
		return a
	}
	return b
}

// unaryNumericPromote 一元数值提升：byte/short/char -> int，其余保持。
func unaryNumericPromote(t string) string {
	switch numericBase(t) {
	case "byte", "short", "char":
		return "int"
	case "int", "long", "float", "double":
		return numericBase(t)
	}
	return ""
}

// numericBase 把 byte/short/char 归一到 int，其余原样返回。
func numericBase(t string) string {
	base, _ := helper.SplitArraySuffix(helper.Clean(t))
	switch base {
	case "byte", "short", "char":
		return "int"
	}
	return base
}

// findInvocationNode 向上查找调用节点。
