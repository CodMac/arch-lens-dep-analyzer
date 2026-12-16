// Package linker 实现 C/C++ 语言 core.Linker 接口：
//   - Contain 拓扑（Namespace 层级 / File → 顶层元素）
//   - ImplLink 声明-实现链接（函数级签名配对，定义 → 声明）
package linker

import (
	"path/filepath"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

// Linker 实现 core.Linker。
type Linker struct{}

// New 创建 C/C++ Linker。
func New() *Linker { return &Linker{} }

// LinkHierarchy 构建 C/C++ 拓扑树并补齐 ImplLink。
func (l *Linker) LinkHierarchy(gc core.GlobalContext) []*model.DependencyRelation {
	relMap := make(map[string]*model.DependencyRelation)

	// 全局定义只取一次：Definitions() 每次都会复制全量切片（大项目可达数十万指针），
	// 后续各子步骤复用同一快照，避免重复复制与遍历。
	defs := gc.Definitions()

	// --- 1. File → 顶层元素 ---
	for _, fCtx := range gc.FileContexts() {
		filePath := fCtx.FilePath()
		for _, entry := range fCtx.Definitions() {
			if entry.Element.Kind == model.File {
				continue
			}
			if isTopLevel(entry, fCtx) {
				l.addRel(relMap, model.File, filePath, entry.Element.Kind, entry.Element.QualifiedName, filePath)
			}
		}
	}

	// --- 2. Namespace 层级（C++） ---
	l.linkNamespaces(gc, relMap)

	// --- 3. ImplLink（定义 → 声明） ---
	l.linkImpl(gc, defs, relMap)
	l.linkImplVariables(gc, defs, relMap)

	// --- 4. OVERRIDE（派生方法 → 基类方法） ---
	l.linkOverrides(gc, defs, relMap)

	result := make([]*model.DependencyRelation, 0, len(relMap))
	for _, rel := range relMap {
		result = append(result, rel)
	}
	return result
}

// isTopLevel 判定元素是否直接挂在文件节点下。
// C++：无 namespace 前缀（ParentQN 为空）、父级是 namespace、或类外/跨文件定义。
func isTopLevel(entry *core.DefinitionEntry, fCtx core.FileContext) bool {
	if entry.ParentQN == "" {
		return true
	}
	p, ok := fCtx.FindByQualifiedName(entry.ParentQN)
	if !ok {
		// 父级不在本文件：类外/跨文件定义（int p::f() / int p::R::m()），
		// 该定义是本文件作用域内的实体 → 视为文件根。
		return true
	}
	switch p.Element.Kind {
	case model.Namespace:
		return true
	case model.Class, model.Struct, model.Enum:
		// 父级是本文件的类型：仅当定义语法上位于文件/namespace 作用域
		// （类外定义）才是文件根；类内成员/枚举常量不是。
		return isOutOfLineDefinition(entry.Node)
	}
	return false
}

// isOutOfLineDefinition 判断元素节点是否定义在文件/namespace 作用域
// （而非类体、枚举体、函数体、lambda 体内）。
func isOutOfLineDefinition(node coreast.Node) bool {
	if node == nil {
		return false
	}
	for cur := node.Parent(); cur != nil; cur = cur.Parent() {
		switch cur.Kind() {
		case "field_declaration_list", "enumerator_list", "compound_statement", "lambda_expression":
			return false
		}
	}
	return true
}

// linkNamespaces 构建 Namespace → File 关系。
// Namespace → SubNamespace / 直接子元素统一由 Extractor 的 Contain 产出（按 ParentQN），
// 此处不重复生成，避免同一 (Source, Target) 出现两条 CONTAIN。
func (l *Linker) linkNamespaces(gc core.GlobalContext, relMap map[string]*model.DependencyRelation) {

	// Namespace → File（文件内出现该 namespace 即建边）。
	for _, fCtx := range gc.FileContexts() {
		nfc, ok := fCtx.(cppctx.NamespaceAware)
		if !ok {
			continue
		}
		for _, ns := range nfc.Namespaces() {
			l.addRel(relMap, model.Namespace, ns, model.File, fCtx.FilePath(), fCtx.FilePath())
		}
	}
}

// linkImpl 按函数签名配对声明与定义，产出 ImplLink（定义 → 声明）。
// 签名 = 完整 QN（含 ns::Class）+ 参数类型列表；static 函数无声明不参与；
// 只声明无定义不建链接。
func (l *Linker) linkImpl(gc core.GlobalContext, defs []*core.DefinitionEntry, relMap map[string]*model.DependencyRelation) {
	type sigInfo struct {
		signature string
		defs      []*model.CodeElement
		decls     []*model.CodeElement
	}
	// 实测：签名推导虽为纯 CPU 工作，但只占 linker 总耗时的小部分；按核分片会产生
	// 多份索引 map 并在合并时放大内存与遍历成本，整阶段反而变慢（bde 516s→679s）。
	// 因此保持单遍串行建索引，仅复用上层一次性取得的定义快照。
	index := make(map[string]*sigInfo)
	for _, def := range defs {
		elem := def.Element
		if !isFunctionKind(elem.Kind) {
			continue
		}
		// static 自由函数是内部链接、无跨文件声明，不参与配对；
		// static 成员函数是外部链接（声明在类内、定义在类外），应正常配对。
		if isStaticFreeFunc(elem) {
			continue
		}
		sig := implSignature(elem)
		if sig == "" {
			continue
		}
		for _, key := range implLinkKeys(elem, sig) {
			info := index[key]
			if info == nil {
				info = &sigInfo{signature: sig}
				index[key] = info
			}
			if isDeclKind(elem.Kind) {
				info.decls = append(info.decls, elem)
			} else {
				info.defs = append(info.defs, elem)
			}
		}
	}

	closures := newIncludeClosureCache(gc)
	for _, info := range index {
		sig := info.signature
		if len(info.defs) == 0 || len(info.decls) == 0 {
			continue
		}
		// 同一函数可能在多个头文件重复声明，全部建链，避免只连第一个声明而丢失其余。
		for _, def := range info.defs {
			// 只与定义文件 include 闭包内的声明配对：C++ 定义必须能看到其声明，
			// 否则会把不同翻译单元中同签名的独立函数（如各测试程序的 main）误配。
			visible := closures.visible(def.Path)
			for _, decl := range info.decls {
				if !visible[decl.Path] {
					continue
				}
				// 去重键必须含定义文件路径：同一 QN+签名的定义可能出现在多个文件
				// （如条件编译下的桩类、合并副本），否则后到的定义会被误判为重复而丢失。
				key := string(model.ImplLink) + ":" + def.QualifiedName + "@" + def.Path + "->" + decl.QualifiedName + "@" + decl.Path
				if _, exists := relMap[key]; exists {
					continue
				}
				relMap[key] = &model.DependencyRelation{
					Type:     model.ImplLink,
					Source:   def,
					Target:   decl,
					Location: def.Location,
					Mores:    map[string]interface{}{constants.RelImplLinkSignature: sig},
				}
			}
		}
	}
}

// linkImplVariables 配对全局变量的 extern 声明与定义，产出 ImplLink（定义 → 声明）。
// 签名 = QN + 原始类型，避免同名不同类型的变量误配；只声明无定义不建链。
// 局部变量没有声明项（extern 局部声明极少且无对应定义），自然不参与配对。
func (l *Linker) linkImplVariables(gc core.GlobalContext, defs []*core.DefinitionEntry, relMap map[string]*model.DependencyRelation) {
	type varInfo struct {
		defs  []*model.CodeElement
		decls []*model.CodeElement
	}
	index := make(map[string]*varInfo)
	for _, def := range defs {
		elem := def.Element
		if elem.Kind != model.Variable || elem.Extra == nil {
			continue
		}
		raw, _ := elem.Extra.Mores[constants.VariableRawType].(string)
		// 归一化 elaborated-type 关键字：声明侧 `extern struct X v;` 与定义侧 `X v;`
		// 的 raw_type 分别为 "struct X" / "X"，不归一化会导致签名不一致、漏配 ImplLink。
		sig := elem.QualifiedName + "|" + normalizeVarSigType(raw)
		info := index[sig]
		if info == nil {
			info = &varInfo{}
			index[sig] = info
		}
		if isDeclarationElem(elem) {
			info.decls = append(info.decls, elem)
		} else {
			info.defs = append(info.defs, elem)
		}
	}

	closures := newIncludeClosureCache(gc)
	for sig, info := range index {
		if len(info.defs) == 0 || len(info.decls) == 0 {
			continue
		}
		for _, def := range info.defs {
			visible := closures.visible(def.Path)
			for _, decl := range info.decls {
				if !visible[decl.Path] {
					continue
				}
				key := string(model.ImplLink) + ":" + def.QualifiedName + "@" + def.Path + "->" + decl.QualifiedName + "@" + decl.Path
				if _, exists := relMap[key]; exists {
					continue
				}
				relMap[key] = &model.DependencyRelation{
					Type:     model.ImplLink,
					Source:   def,
					Target:   decl,
					Location: def.Location,
					Mores:    map[string]interface{}{constants.RelImplLinkSignature: sig},
				}
			}
		}
	}
}

// includeClosureCache 缓存每个文件的传递 include 闭包（含自身）。
// ImplLink 只应在定义文件实际可见的声明范围内配对，避免跨翻译单元误配。
type includeClosureCache struct {
	files map[string]core.FileContext
	cache map[string]map[string]bool
}

func newIncludeClosureCache(gc core.GlobalContext) *includeClosureCache {
	return &includeClosureCache{
		files: gc.FileContexts(),
		cache: make(map[string]map[string]bool),
	}
}

// visible 返回 from 文件通过 #include（传递）可达的文件集合，含 from 自身。
func (c *includeClosureCache) visible(from string) map[string]bool {
	if m, ok := c.cache[from]; ok {
		return m
	}
	seen := make(map[string]bool)
	queue := []string{from}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		if seen[path] {
			continue
		}
		seen[path] = true
		fc, ok := c.files[path]
		if !ok {
			continue
		}
		for _, imps := range fc.Imports() {
			for _, imp := range imps {
				if imp == nil {
					continue
				}
				for _, included := range resolveIncludePath(c.files, imp.RawImportPath) {
					if !seen[included] {
						queue = append(queue, included)
					}
				}
			}
		}
	}
	c.cache[from] = seen
	return seen
}

// resolveIncludePath 把 include 原始路径解析为项目内文件路径：
// 先精确匹配，再按路径后缀匹配（`base.h` 命中 `collector/base.h`）。
func resolveIncludePath(files map[string]core.FileContext, raw string) []string {
	raw = filepath.ToSlash(raw)
	if raw == "" {
		return nil
	}
	if _, ok := files[raw]; ok {
		return []string{raw}
	}
	var matches []string
	suffix := "/" + raw
	for path := range files {
		if strings.HasSuffix(path, suffix) {
			matches = append(matches, path)
		}
	}
	return matches
}

// isDeclarationElem 判断元素是否标记为声明（extern 变量 / 前向声明等）。
func isDeclarationElem(elem *model.CodeElement) bool {
	if elem.Extra == nil {
		return false
	}
	v, _ := elem.Extra.Mores[constants.IsDeclaration].(bool)
	return v
}

// normalizeVarSigType 归一化变量 ImplLink 签名中的类型文本：剥离 elaborated-type 关键字
// （struct/class/enum/union），使 `extern struct X v;` 与 `X v;` 可配对。
// 匿名类型（`struct { ... }`）不剥离，保留其原文用于区分。
func normalizeVarSigType(raw string) string {
	s := strings.TrimSpace(raw)
	for {
		trimmed := s
		for _, kw := range []string{"struct ", "class ", "enum ", "union "} {
			if strings.HasPrefix(s, kw) {
				rest := s[len(kw):]
				if rest != "" && rest[0] != '{' {
					s = strings.TrimSpace(rest)
				}
				break
			}
		}
		if s == trimmed {
			return s
		}
	}
}

// implSignature 构造 ImplLink 配对签名：函数名 QN（去尾部参数列表）+ 规范化参数类型列表。
// 参数类型以 Binder 的 parameters_with_qn 为基准（已展开 typedef/using、剥离 struct tag、
// 数组/指针退化），再从原始文本补回 const/指针/引用限定，避免 `f(S)` 与 `f(const S&)`
// 因 WithQN 丢限定符而误并。
func implSignature(elem *model.CodeElement) string {
	if elem.Extra == nil {
		return ""
	}
	raw, _ := elem.Extra.Mores[constants.FunctionParameters].([]string)
	withQN, _ := elem.Extra.Mores[constants.FunctionParametersWithQN].([]string)
	types := make([]string, 0, len(raw))
	for i, p := range raw {
		q := ""
		if i < len(withQN) {
			q = withQN[i]
		}
		types = append(types, canonicalParamType(p, q))
	}
	base, qual := splitTrailingQualifier(elem.QualifiedName)
	return stripParamList(base) + "(" + strings.Join(types, ",") + ")" + qual
}

// implLinkKeys 返回一个函数的 ImplLink 索引键集合：
//   - 基于参数类型展开的规范化签名（可跨 typedef 拼写差异配对）；
//   - 基于 QN 的字面签名（同一函数的声明/定义 QN 本就相同，作为兜底）。
//
// QN 兜底用于「声明与定义对参数类型的 WithQN 展开不一致」的场景：
// 如类模板成员在头文件用 key_type、在实现文件用模板参数名，展开结果不同，
// 但两者 QN 完全一致，应视为同一函数。键加 "sig:"/"qn:" 前缀隔离两类。
func implLinkKeys(elem *model.CodeElement, sig string) []string {
	keys := []string{"sig:" + sig}
	if qn := strings.Join(strings.Fields(elem.QualifiedName), " "); qn != "" {
		keys = append(keys, "qn:"+qn)
	}
	return keys
}

// splitTrailingQualifier 把 QN 拆成「参数列表结尾部分」与「cv/ref 限定符后缀」：
// `C::f(int) const` → (`C::f(int)`, ` const`)。
func splitTrailingQualifier(qn string) (string, string) {
	i := strings.LastIndex(qn, ")")
	if i < 0 || i == len(qn)-1 {
		return qn, ""
	}
	return qn[:i+1], qn[i+1:]
}

// canonicalParamType 生成参数类型的规范化文本：
// 基类型取 WithQN（别名展开 / tag 剥离 / 指针引用数组剥离后的 QN），
// 限定符（const/volatile/指针/引用/数组）从原始文本补回，数组按指针退化。
func canonicalParamType(raw, withQN string) string {
	rawType := paramTypeOnly(raw)
	base := ""
	if withQN != "" {
		base = paramTypeOnly(withQN)
	}
	if base == "" || strings.ContainsAny(base, "*&[]()") {
		base = helper.BaseTypeName(rawType)
	}
	if base == "" {
		return rawType
	}
	base = canonicalPrimitive(base)
	ptrs := strings.Count(rawType, "*") + strings.Count(rawType, "[")
	refs := strings.Count(rawType, "&")
	var b strings.Builder
	if hasWord(rawType, "const") {
		b.WriteString("const ")
	}
	b.WriteString(base)
	b.WriteString(strings.Repeat("*", ptrs))
	b.WriteString(strings.Repeat("&", refs))
	if hasWord(rawType, "volatile") {
		b.WriteString(" volatile")
	}
	return b.String()
}

// canonicalPrimitive 归一化基本类型的等价拼写：
// `unsigned`→`unsigned int`、`signed`→`int`、`long`/`long int`→`long`、
// `unsigned long int`→`unsigned long`、`short int`→`short` 等。
func canonicalPrimitive(s string) string {
	if !helper.IsPrimitive(s) {
		return s
	}
	fields := strings.Fields(s)
	has := func(w string) bool {
		for _, f := range fields {
			if f == w {
				return true
			}
		}
		return false
	}
	if len(fields) == 1 {
		switch fields[0] {
		case "unsigned":
			return "unsigned int"
		case "signed":
			return "int"
		}
		return s
	}
	if has("void") || has("float") || has("double") || has("bool") || has("wchar_t") {
		return s
	}
	longCount := 0
	for _, f := range fields {
		if f == "long" {
			longCount++
		}
	}
	var base string
	switch {
	case has("char"):
		base = "char"
	case has("short"):
		base = "short"
	case longCount >= 2:
		base = "long long"
	case longCount == 1:
		base = "long"
	default:
		base = "int"
	}
	if has("unsigned") {
		return "unsigned " + base
	}
	if has("signed") && base == "char" {
		return "signed char"
	}
	return base
}

// hasWord 判断类型文本中是否含指定关键字 token。
func hasWord(s, word string) bool {
	for _, f := range strings.Fields(s) {
		if f == word {
			return true
		}
	}
	return false
}

// stripParamList 去掉 QN 尾部的参数列表：`ns::C::f(int)` → `ns::C::f`，
// `C::operator()()` → `C::operator()`。非函数 QN 原样返回。
func stripParamList(qn string) string {
	if !strings.HasSuffix(qn, ")") {
		return qn
	}
	depth := 0
	for i := len(qn) - 1; i >= 0; i-- {
		switch qn[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				return qn[:i]
			}
		}
	}
	return qn
}

// paramTypeOnly 从 "int x" 提取 "int"。
func paramTypeOnly(p string) string {
	p = helper.NormalizeTypeText(p)
	if i := strings.LastIndexAny(p, " \t"); i > 0 {
		candidate := strings.TrimSpace(p[i+1:])
		if candidate != "" && !strings.ContainsAny(candidate, "*&[]<>,()") {
			return strings.TrimSpace(p[:i])
		}
	}
	return p
}

// isStaticFreeFunc 判定是否为 static 自由函数（内部链接，不参与 ImplLink 配对）。
func isStaticFreeFunc(elem *model.CodeElement) bool {
	if elem.Kind != model.Function && elem.Kind != model.FunctionDecl {
		return false
	}
	return isStaticFunc(elem)
}

// isStaticFunc 判定函数是否为 static。
func isStaticFunc(elem *model.CodeElement) bool {
	if elem.Extra == nil {
		return false
	}
	for _, m := range elem.Extra.Modifiers {
		if m == "static" {
			return true
		}
	}
	return false
}

// addRel 生成唯一 Key 并加入 Map（已存在则跳过）。
// path 为关系归属文件，写入两端元素，供快照区分跨文件同 QN 的关系。
func (l *Linker) addRel(m map[string]*model.DependencyRelation, srcKind model.ElementKind, srcQN string, tgtKind model.ElementKind, tgtQN string, path string) {
	// 去重键必须含目标 Kind：同名不同类的元素（`typedef ... uInt;` 的 TYPE 与
	// `#define uInt ...` 的 MACRO、同 QN 的 FUNCTION_DECL 与 FUNCTION）是不同节点，
	// 只按 QN 去重会让其一静默丢失 CONTAIN 入边。
	key := string(srcKind) + ":" + srcQN + "->" + string(tgtKind) + ":" + tgtQN
	if _, exists := m[key]; exists {
		return
	}
	m[key] = &model.DependencyRelation{
		Type: model.Contain,
		Source: &model.CodeElement{
			Kind: srcKind, QualifiedName: srcQN, Path: path, IsFormSource: true,
		},
		Target: &model.CodeElement{
			Kind: tgtKind, QualifiedName: tgtQN, Path: path, IsFormSource: true,
		},
	}
}

// linkOverrides 产出派生方法 → 基类方法的 OVERRIDE 关系。
// 仅对带 virtual/override 标记的派生方法建模，避免把同名同参的普通方法误判为覆盖；
// 沿基类链递归查找（多级继承），多继承时各基类分别建链。
func (l *Linker) linkOverrides(gc core.GlobalContext, defs []*core.DefinitionEntry, relMap map[string]*model.DependencyRelation) {
	classes := make(map[string]*model.CodeElement)
	methodsByClass := make(map[string][]*model.CodeElement)
	for _, def := range defs {
		e := def.Element
		switch e.Kind {
		case model.Class, model.Struct:
			// 同 QN 可能同时存在定义与前向声明（跨文件）；声明不得覆盖定义，
			// 否则后续 baseChain 读不到定义的 base_specs，OVERRIDE 丢失。
			if prev, ok := classes[e.QualifiedName]; !ok || (isDeclarationElem(prev) && !isDeclarationElem(e)) {
				classes[e.QualifiedName] = e
			}
		case model.Method, model.MethodDecl:
			if owner := helper.PkgOf(e.QualifiedName); owner != "" {
				methodsByClass[owner] = append(methodsByClass[owner], e)
			}
		}
	}

	for owner, methods := range methodsByClass {
		cls := classes[owner]
		if cls == nil {
			continue
		}
		for _, m := range methods {
			if !isOverridable(m) {
				continue
			}
			sig := strings.TrimPrefix(m.QualifiedName, owner+"::")
			if sig == m.QualifiedName || sig == "" {
				continue
			}
			for _, base := range baseChain(gc, classes, cls) {
				for _, bm := range methodsByClass[base.QualifiedName] {
					if strings.TrimPrefix(bm.QualifiedName, base.QualifiedName+"::") != sig {
						continue
					}
					key := string(model.Override) + ":" + m.QualifiedName + "->" + bm.QualifiedName + "@" + m.Path
					if _, exists := relMap[key]; exists {
						continue
					}
					relMap[key] = &model.DependencyRelation{
						Type:     model.Override,
						Source:   m,
						Target:   bm,
						Location: m.Location,
					}
				}
			}
		}
	}
}

// isOverridable 判断方法是否显式声明为虚函数/覆盖。
func isOverridable(e *model.CodeElement) bool {
	if e.Extra == nil {
		return false
	}
	for _, key := range []string{constants.FunctionIsVirtual, constants.FunctionIsOverride} {
		if v, _ := e.Extra.Mores[key].(bool); v {
			return true
		}
	}
	return false
}

// baseChain 返回类的全部祖先（含多级、多继承），按层序展开并去重。
func baseChain(gc core.GlobalContext, classes map[string]*model.CodeElement, cls *model.CodeElement) []*model.CodeElement {
	var out []*model.CodeElement
	seen := map[string]bool{cls.QualifiedName: true}
	queue := []*model.CodeElement{cls}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, name := range superClassesOf(cur) {
			qn := resolveBaseQN(gc, cur.QualifiedName, name)
			if qn == "" || seen[qn] {
				continue
			}
			base := classes[qn]
			if base == nil {
				continue
			}
			seen[qn] = true
			out = append(out, base)
			queue = append(queue, base)
		}
	}
	return out
}

// superClassesOf 读取类的基类名列表。
func superClassesOf(e *model.CodeElement) []string {
	if e.Extra == nil {
		return nil
	}
	switch v := e.Extra.Mores[constants.ClassSuperClass].(type) {
	case []string:
		return v
	case string:
		if v != "" {
			return []string{v}
		}
	}
	return nil
}

// resolveBaseQN 把基类名解析为全局类型 QN：先按当前 namespace 补全，再全局精确/短名。
func resolveBaseQN(gc core.GlobalContext, ownerQN, base string) string {
	// 基类名用 BaseClassName：保留嵌套基类的 `::Inner` 段（`Outer<T>::Inner`）。
	base = helper.BaseClassName(base)
	if base == "" {
		return ""
	}
	// 相对名先按当前作用域补全（含相对限定名，如 `Holder<T>::Callback` → `st::Holder::Callback`），
	// 再回退全局精确 QN。只对非限定名补全会漏掉嵌套基类，导致 OVERRIDE 丢失。
	if ns := helper.PkgOf(ownerQN); ns != "" {
		if entry, ok := gc.FindByQualifiedName(helper.BuildQN(ns, base)); ok && isTypeElem(entry.Element) {
			return entry.Element.QualifiedName
		}
	}
	if entry, ok := gc.FindByQualifiedName(base); ok && isTypeElem(entry.Element) {
		return entry.Element.QualifiedName
	}
	if !strings.Contains(base, helper.QNSep) {
		var found string
		for _, def := range gc.FindByShortName(base) {
			if !isTypeElem(def.Element) {
				continue
			}
			if found != "" && found != def.Element.QualifiedName {
				return "" // 歧义
			}
			found = def.Element.QualifiedName
		}
		return found
	}
	return ""
}

func isTypeElem(e *model.CodeElement) bool {
	switch e.Kind {
	case model.Class, model.Struct:
		return true
	}
	return false
}

func isFunctionKind(k model.ElementKind) bool {
	switch k {
	case model.Function, model.Method, model.FunctionDecl, model.MethodDecl:
		return true
	}
	return false
}

func isDeclKind(k model.ElementKind) bool {
	return k == model.FunctionDecl || k == model.MethodDecl
}
