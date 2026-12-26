package symbol_resolver

import (
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

type typeSig struct {
	base     string
	ptr      int
	ref      bool
	cvConst  bool
	cvVol    bool
	array    bool
	unknown  bool
	variadic bool
}

// callInfo 汇总一次调用的实参信息（惰性计算类型签名）。
type callInfo struct {
	argc      int
	args      []coreast.Node
	node      coreast.Node // 调用/被调者节点（按调用点上下文解析形参类型）
	sigs      []typeSig
	sigsReady bool
}

// callInfoOf 从归一化表达式构造 callInfo。
func callInfoOf(e *expr) *callInfo {
	if e == nil {
		return nil
	}
	return &callInfo{argc: e.argc, args: e.args, node: e.node}
}

// callInfoFromNode 从调用节点（或其后代）构造 callInfo。
func (r *SymbolResolver) callInfoFromNode(node coreast.Node) *callInfo {
	if node == nil {
		return nil
	}
	call := findAncestorOrSelf(node, "call_expression")
	if call == nil {
		return nil
	}
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return &callInfo{node: call}
	}
	return &callInfo{argc: args.NamedChildCount(), args: namedChildren(args), node: call}
}

// parseTypeSig 解析类型文本为签名。baseQN 为已解析的 base QN（可空）。
func parseTypeSig(raw, baseQN string) typeSig {
	raw = helper.NormalizeTypeText(raw)
	if raw == "" {
		return typeSig{unknown: true}
	}
	if raw == "..." {
		return typeSig{variadic: true}
	}
	sig := typeSig{
		ptr:     strings.Count(raw, "*"),
		ref:     strings.Contains(raw, "&"),
		cvConst: strings.Contains(raw, "const"),
		cvVol:   strings.Contains(raw, "volatile"),
		array:   strings.Contains(raw, "["),
	}
	sig.base = strings.TrimSpace(baseQN)
	if sig.base == "" {
		sig.base = helper.BaseTypeName(raw)
	}
	if sig.base == "" || sig.base == "?" {
		return typeSig{unknown: true}
	}
	return sig
}

// paramSigs 从函数元素的参数元数据提取形参签名。
// 未限定的 base（如 `string`）按调用点上下文再解析一次：声明所在头文件的
// 传递 include 中可能有 `using std::string;`，而该 using 不在本文件上下文里。
func (r *SymbolResolver) paramSigs(rc *resolveCtx, node coreast.Node, e *model.CodeElement) []typeSig {
	if e == nil || e.Extra == nil {
		return nil
	}
	raw, _ := e.Extra.Mores[constants.FunctionParameters].([]string)
	qn, _ := e.Extra.Mores[constants.FunctionParametersWithQN].([]string)
	candTP, _ := e.Extra.Mores[constants.TemplateParams].(string)
	candParams := helper.TemplateParamNames(candTP)
	out := make([]typeSig, len(raw))
	for i, p := range raw {
		typePart, _ := helper.SplitParam(p)
		baseQN := ""
		if i < len(qn) {
			if qp, _ := helper.SplitParam(qn[i]); qp != "" {
				baseQN = qp
			}
		}
		// 候选自身的模板类型参数（Blob<Dtype> 的 Dtype）不能按调用点上下文再解析，
		// 否则会被调用方同名的局部 typedef 污染。
		lookupName := strings.TrimPrefix(baseQN, helper.QNSep)
		if candParams[helper.BaseTypeName(lookupName)] {
			out[i] = parseTypeSig(typePart, baseQN)
			continue
		}
		// 去掉前导 `::` 后再判断是否为单段名：binder 在声明文件上下文无法解析
		// 的 `string` 会被锚成全局 `::string`，但调用点上下文可能通过 using 可见。
		if lookupName != "" && !strings.Contains(lookupName, helper.QNSep) {
			if t := r.lookupTypeAt(rc, node, helper.BaseTypeName(lookupName)); t != nil && t.QualifiedName != "" {
				baseQN = t.QualifiedName
			}
		}
		out[i] = parseTypeSig(typePart, baseQN)
	}
	return out
}

// fullDeclTypeText 返回变量/字段的完整声明类型（含 cv/指针/引用/数组）。
func fullDeclTypeText(v *model.CodeElement) string {
	if v == nil || v.Extra == nil {
		return ""
	}
	for _, k := range []string{constants.VariableDeclType, constants.FieldDeclType} {
		if t, ok := v.Extra.Mores[k].(string); ok && t != "" {
			return t
		}
	}
	return declaredTypeWithArgs(v)
}

// baseQNText 返回变量/字段的 base 类型 QN。
func baseQNText(v *model.CodeElement) string {
	if v == nil || v.Extra == nil {
		return ""
	}
	for _, k := range []string{constants.VariableTypeWithQN, constants.FieldTypeWithQN} {
		if t, ok := v.Extra.Mores[k].(string); ok && t != "" {
			return t
		}
	}
	return ""
}

// literalTypeSig 推断字面量的类型；非字面量返回 false。
func literalTypeSig(node coreast.Node, src []byte) (typeSig, bool) {
	switch node.Kind() {
	case "string_literal", "concatenated_string", "raw_string_literal":
		return typeSig{base: "char", ptr: 1, cvConst: true, array: true}, true
	case "char_literal":
		return typeSig{base: "char"}, true
	case "number_literal":
		text := strings.ToLower(strings.TrimSpace(node.Utf8Text(src)))
		base := "int"
		if !strings.HasPrefix(text, "0x") && (strings.Contains(text, ".") || strings.Contains(text, "e") || strings.HasSuffix(text, "f")) {
			base = "double"
		}
		return typeSig{base: base}, true
	case "true", "false":
		return typeSig{base: "bool"}, true
	case "nullptr":
		return typeSig{base: "nullptr_t", ptr: 1}, true
	}
	return typeSig{}, false
}

// typeSigOfArg 推断实参节点的静态类型。
func (r *SymbolResolver) typeSigOfArg(rc *resolveCtx, node coreast.Node, src []byte) typeSig {
	if node == nil {
		return typeSig{unknown: true}
	}
	key := rc.key("arg", node, "")
	if !rc.enter(key) {
		return typeSig{unknown: true}
	}
	defer rc.leave(key)
	// most vexing parse 的实参列表被解析为参数声明：取 type 字段继续推导。
	if node.Kind() == "parameter_declaration" {
		if t := node.ChildByFieldName("type"); t != nil {
			return r.typeSigOfArg(rc, t, src)
		}
		return typeSig{unknown: true}
	}
	if sig, ok := literalTypeSig(node, src); ok {
		return sig
	}
	// 取地址/解引用：normalize 会剥掉 `&`/`*` 以便解析底层变量，但类型推断
	// 必须保留指针层级，否则 `f(&local)` 的实参被当成值类型，与 `T*` 形参
	// 不兼容而退化到按个数兜底、选错重载。
	if node.Kind() == "pointer_expression" {
		op := ""
		if o := node.ChildByFieldName("operator"); o != nil {
			op = strings.TrimSpace(o.Utf8Text(src))
		}
		arg := node.ChildByFieldName("argument")
		sig := r.typeSigOfArg(rc, arg, src)
		if sig.unknown {
			return sig
		}
		switch op {
		case "&":
			sig.ptr++
			sig.ref = false
		case "*":
			if sig.ptr > 0 {
				sig.ptr--
			} else if sig.array {
				sig.array = false
			} else {
				return typeSig{unknown: true}
			}
		}
		return sig
	}
	e := r.normalize(node, src)
	if e == nil {
		return typeSig{unknown: true}
	}
	return r.typeSigOfExpr(rc, e, src)
}

// typeSigOfExpr 推断归一化表达式的静态类型。
func (r *SymbolResolver) typeSigOfExpr(rc *resolveCtx, e *expr, src []byte) typeSig {
	if e == nil {
		return typeSig{unknown: true}
	}
	key := rc.key("sig", e.node, e.name)
	if !rc.enter(key) {
		return typeSig{unknown: true}
	}
	defer rc.leave(key)
	switch e.form {
	case formIdent, formMember:
		v := r.resolveValue(rc, e)
		if v == nil {
			return typeSig{unknown: true}
		}
		if v.Kind == model.EnumConstant {
			base := helper.PkgOf(v.QualifiedName)
			if base == "" {
				return typeSig{unknown: true}
			}
			return typeSig{base: base}
		}
		return parseTypeSig(fullDeclTypeText(v), baseQNText(v))
	case formCall:
		fn := r.resolveFunc(rc, e)
		if fn == nil {
			return typeSig{unknown: true}
		}
		// 外部方法无源码元数据，查内置返回类型表恢复实参类型推断
		// （如 `f(s.c_str())` 按 `const char*` 选择重载，而非退化为个数兜底）。
		if fn.IsFormExternal {
			if text, ok := builtinExternalReturnTypes[fn.QualifiedName]; ok {
				return parseTypeSig(text, "")
			}
			return typeSig{unknown: true}
		}
		if fn.Extra == nil {
			return typeSig{unknown: true}
		}
		full, _ := fn.Extra.Mores[constants.FunctionReturnDeclType].(string)
		base, _ := fn.Extra.Mores[constants.FunctionReturnTypeWithQN].(string)
		return parseTypeSig(full, base)
	case formNew:
		if e.typeText == "" {
			return typeSig{unknown: true}
		}
		sig := parseTypeSig(e.typeText, "")
		sig.ptr++
		return sig
	case formCast:
		return parseTypeSig(e.typeText, "")
	case formSubscript:
		return r.containerElementSig(rc, e.recv, src)
	case formText:
		return parseTypeSig(e.text, "")
	}
	return typeSig{unknown: true}
}

// containerElementSig 返回下标表达式的元素类型签名（保留指针/引用修饰）。
func (r *SymbolResolver) containerElementSig(rc *resolveCtx, recv *expr, src []byte) typeSig {
	raw := r.rawTypeTextOf(rc, recv)
	if raw == "" {
		return typeSig{unknown: true}
	}
	args := helper.TemplateArgs(raw)
	if len(args) == 0 {
		sig := parseTypeSig(raw, "")
		if sig.ptr > 0 {
			sig.ptr--
			return sig
		}
		if sig.array {
			sig.array = false
			return sig
		}
		return typeSig{unknown: true}
	}
	idx := 0
	switch helper.BaseTypeName(raw) {
	case "std::map", "map", "std::unordered_map", "unordered_map",
		"std::multimap", "multimap", "std::unordered_multimap", "unordered_multimap":
		idx = 1
	}
	if idx >= len(args) {
		return typeSig{unknown: true}
	}
	return parseTypeSig(args[idx], "")
}

// scoreParam 比较单个形参与实参签名。unknown 记 neutral（不淘汰）。
func scoreParam(param, arg typeSig) (int, bool) {
	if param.variadic {
		return 1, true
	}
	if param.unknown || arg.unknown {
		return 0, true
	}
	if arg.base == "nullptr_t" {
		if param.ptr > 0 || param.base == "nullptr_t" {
			return 2, true
		}
		return 0, false
	}
	if param.base != arg.base {
		return 0, false
	}
	if param.ptr == arg.ptr && param.ref == arg.ref && param.cvConst == arg.cvConst {
		return 4, true
	}
	if param.ptr == arg.ptr && param.ref && !arg.ref && param.cvConst {
		return 3, true // T -> const T&
	}
	if param.ptr == arg.ptr && param.cvConst && !arg.cvConst {
		return 3, true // T* -> const T*
	}
	if param.ptr == arg.ptr && param.ref && arg.ref {
		return 3, true // T& -> const T&
	}
	if arg.array && param.ptr == 1 {
		return 3, true // T[N] -> T*
	}
	if param.ptr == arg.ptr {
		return 2, true // 仅 cv 差异
	}
	return 0, false
}

// scoreCandidate 计算候选重载的类型匹配总分；任一位置明确不兼容则淘汰。
func scoreCandidate(params []typeSig, sigs []typeSig, argc int) (int, bool) {
	if len(params) == 0 && argc == 0 {
		return 1, true
	}
	variadic := len(params) > 0 && params[len(params)-1].variadic
	// 允许实参少于形参：尾部形参可能带默认值（元数据不保留 `= default`）。
	// 合法代码中少传的尾部形参必有默认值；多传则明确不兼容。
	if !variadic && len(params) < argc {
		return 0, false
	}
	if variadic && argc < len(params)-1 {
		return 0, false
	}
	total := 0
	for i := 0; i < argc; i++ {
		if i >= len(params) {
			total++
			continue
		}
		s, ok := scoreParam(params[i], sigs[i])
		if !ok {
			return 0, false
		}
		total += s
	}
	return total, true
}

// callArgSigs 惰性计算并缓存实参类型签名。
func (r *SymbolResolver) callArgSigs(rc *resolveCtx, call *callInfo) []typeSig {
	if call.sigsReady {
		return call.sigs
	}
	src := rc.src
	call.sigs = make([]typeSig, len(call.args))
	for i, n := range call.args {
		call.sigs[i] = r.typeSigOfArg(rc, n, src)
	}
	call.sigsReady = true
	return call.sigs
}

// pickOverload 挑选重载：类型匹配优先，类型信息不足/并列时按实参个数兜底。
func (r *SymbolResolver) pickOverload(rc *resolveCtx, entries []*core.DefinitionEntry, call *callInfo) *core.DefinitionEntry {
	argc := 0
	if call != nil {
		argc = call.argc
	}
	if call != nil && len(call.args) > 0 {
		sigs := r.callArgSigs(rc, call)
		known := false
		for _, s := range sigs {
			if !s.unknown {
				known = true
				break
			}
		}
		if known {
			var best []*core.DefinitionEntry
			bestScore := -1
			for _, e := range sortedByQN(entries) {
				score, ok := scoreCandidate(r.paramSigs(rc, call.node, e.Element), sigs, argc)
				if !ok {
					continue
				}
				switch {
				case score > bestScore:
					best, bestScore = []*core.DefinitionEntry{e}, score
				case score == bestScore:
					best = append(best, e)
				}
			}
			if len(best) > 0 && bestScore > 0 {
				if len(best) == 1 {
					return best[0]
				}
				// 同一函数的声明与定义（QN 相同）并列时不算歧义，按定义优先。
				sameQN := true
				for _, e := range best[1:] {
					if e.Element.QualifiedName != best[0].Element.QualifiedName {
						sameQN = false
						break
					}
				}
				if sameQN {
					return pickOverloadByCount(best, argc)
				}
			}
		}
	}
	return pickOverloadByCount(entries, argc)
}

// pickOverloadByCount 按实参个数挑选重载（定义优先）。
func pickOverloadByCount(entries []*core.DefinitionEntry, argCount int) *core.DefinitionEntry {
	if len(entries) == 0 {
		return nil
	}
	var fallback *core.DefinitionEntry
	for _, e := range entries {
		params, _ := e.Element.Extra.Mores[constants.FunctionParameters].([]string)
		if len(params) == argCount {
			if !isDeclKind(e.Element.Kind) {
				return e
			}
			if fallback == nil {
				fallback = e
			}
		}
	}
	if fallback != nil {
		return fallback
	}
	// 无参数信息（或数量不匹配）：定义优先，否则首个。
	for _, e := range entries {
		if !isDeclKind(e.Element.Kind) {
			return e
		}
	}
	return entries[0]
}

// argCount 返回调用节点的实参个数。
func (r *SymbolResolver) argCount(node coreast.Node) int {
	call := findAncestorOrSelf(node, "call_expression", "new_expression")
	if call == nil {
		return 0
	}
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return 0
	}
	return args.NamedChildCount()
}

// namedChildren 返回节点的全部具名子节点。
func namedChildren(node coreast.Node) []coreast.Node {
	if node == nil {
		return nil
	}
	out := make([]coreast.Node, 0, node.NamedChildCount())
	for i := 0; i < node.NamedChildCount(); i++ {
		if ch := node.NamedChild(i); ch != nil {
			out = append(out, ch)
		}
	}
	return out
}

// =============================================================================
// 节点工具
// =============================================================================

// isCastKeyword 判断是否为 C++ 显式转换关键字。
