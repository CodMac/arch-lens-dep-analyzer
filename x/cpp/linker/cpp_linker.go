// Package linker 实现 C/C++ 语言 core.Linker 接口：
//   - Contain 拓扑（Namespace 层级 / File → 顶层元素）
//   - ImplLink 声明-实现链接（函数级签名配对，定义 → 声明）
package linker

import (
	"path"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/symbol_resolver"
)

// Linker 实现 core.Linker。
type Linker struct {
	resolver *symbol_resolver.SymbolResolver
}

// New 创建 C/C++ Linker。
func New(resolver *symbol_resolver.SymbolResolver) *Linker {
	return &Linker{resolver: resolver}
}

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
	// relMap 迭代顺序来自 Go map（随机）。按统一的关系身份键稳定排序，
	// 保证 `.archlen` 产物与下游阶段输入可逐字节复现。
	model.SortRelations(result)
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
	// 索引只保存配对候选；签名一律在产出关系时从定义端元素重新推导，
	// 避免「谁先创建索引项」决定 Mores（Definition 顺序来自并行收集，非契约）。
	type sigInfo struct {
		defs  []*model.CodeElement
		decls []*model.CodeElement
	}
	// 实测：签名推导虽为纯 CPU 工作，但只占 linker 总耗时的小部分；按核分片会产生
	// 多份索引 map 并在合并时放大内存与遍历成本，整阶段反而变慢（bde 516s→679s）。
	// 因此保持单遍串行建索引，仅复用上层一次性取得的定义快照。
	// 三层索引，配对优先级从高到低：
	//   qn    —— 声明与定义 QN 完全一致（含源码拼写）；最可靠。
	//   short —— QN 的函数名/参数类型剥掉命名空间限定后一致；覆盖
	//            「声明写短名、定义写全限定名」（`event_args` vs `xtd::event_args`）。
	//   sig   —— 参数类型经 typedef 展开后的规范化签名；仅在无歧义时兜底。
	//
	// 只按 sig 单一层做全组合配对会把「别名展开后同型」的不同重载（如
	// `continue_with(xtd::action&&)` 与 `continue_with(xtd::func&&)`，两者
	// 都展开为 `xtd::delegate`）交叉误链。分层后精确/短名先各自配对，sig 层
	// 只处理真正无法区分拼写的孤立场景。
	qnIndex := make(map[string]*sigInfo)
	shortIndex := make(map[string]*sigInfo)
	sigIndex := make(map[string]*sigInfo)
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
		insert := func(m map[string]*sigInfo, key string) {
			info := m[key]
			if info == nil {
				info = &sigInfo{}
				m[key] = info
			}
			if isDeclKind(elem.Kind) {
				info.decls = append(info.decls, elem)
			} else {
				info.defs = append(info.defs, elem)
			}
		}
		if qn := implQNKey(elem); qn != "" {
			insert(qnIndex, qn)
		}
		if short := implShortSignature(elem); short != "" {
			insert(shortIndex, short)
		}
		if sig := implSignature(elem); sig != "" {
			insert(sigIndex, sig)
		}
	}

	closures := newIncludeClosureCache(gc)
	emitted := make(map[*model.CodeElement]bool)
	// emit 把 def 与同 TU 的每个 decl 建链。返回是否至少建了一条。
	emit := func(def *model.CodeElement, decls []*model.CodeElement) bool {
		// 关系的签名属于定义端；声明端拼写可能与实现不同（QN 兜底键配对的
		// 典型场景），不能复用索引项里先到元素的签名。
		sig := implSignature(def)
		paired := false
		for _, decl := range decls {
			// 只与同一翻译单元内的声明配对，否则会把不同 TU 中同签名的独立函数
			// （如各测试程序的 main）误配。两种合法形态：
			//   1) 定义文件 include 声明文件（.cc → .hh）；
			//   2) 声明文件 include 定义文件（`Foo.hh` 末尾 include `Foo-impl.hh`，
			//      类外成员定义写在 impl 头中）——此时含 Foo.hh 的 TU 先看到声明、
			//      再看到定义，属于同一 TU，必须视为可见。
			if !closures.sameTU(def.Path, decl.Path) {
				continue
			}
			// 去重键必须含定义文件路径：同一 QN+签名的定义可能出现在多个文件
			// （如条件编译下的桩类、合并副本），否则后到的定义会被误判为重复而丢失。
			key := string(model.ImplLink) + ":" + def.QualifiedName + "@" + def.Path + "->" + decl.QualifiedName + "@" + decl.Path
			if _, exists := relMap[key]; exists {
				paired = true
				continue
			}
			relMap[key] = &model.DependencyRelation{
				Type:     model.ImplLink,
				Source:   def,
				Target:   decl,
				Location: def.Location,
				Mores:    map[string]interface{}{constants.RelImplLinkSignature: sig},
			}
			paired = true
		}
		if paired {
			emitted[def] = true
		}
		return paired
	}
	// 第一层：QN 完全一致。
	for _, info := range qnIndex {
		if len(info.defs) == 0 || len(info.decls) == 0 {
			continue
		}
		for _, def := range info.defs {
			emit(def, info.decls)
		}
	}
	// 第二层：剥掉命名空间限定后的短签名一致。
	for _, info := range shortIndex {
		if len(info.defs) == 0 || len(info.decls) == 0 {
			continue
		}
		for _, def := range info.defs {
			emit(def, info.decls)
		}
	}
	// 第三层：展开后的规范化签名一致，且该签名下只有一个未配对定义、声明端
	// 也只有一种 QN 拼写。存在多个候选说明无法区分具体重载，跳过以免误链。
	unpairedBySig := make(map[string][]*model.CodeElement)
	for _, info := range sigIndex {
		for _, def := range info.defs {
			if !emitted[def] {
				sig := implSignature(def)
				unpairedBySig[sig] = append(unpairedBySig[sig], def)
			}
		}
	}
	for sig, unpairedDefs := range unpairedBySig {
		if len(unpairedDefs) != 1 {
			continue
		}
		info := sigIndex[sig]
		if info == nil {
			continue
		}
		declQNs := make(map[string]bool)
		for _, decl := range info.decls {
			declQNs[implQNKey(decl)] = true
		}
		if len(declQNs) != 1 {
			continue
		}
		emit(unpairedDefs[0], info.decls)
	}
}

// implQNKey 把函数 QN 的连续空白归一为单空格，作为精确配对键。
func implQNKey(elem *model.CodeElement) string {
	return strings.Join(strings.Fields(elem.QualifiedName), " ")
}

// linkImplVariables 配对全局变量的 extern 声明与定义，产出 ImplLink（定义 → 声明）。
// 签名 = QN + 规范化类型，避免同名不同类型的变量误配；只声明无定义不建链。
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
		// 同一变量在声明/定义两侧可能用不同但等价的类型拼写（typedef 别名 vs 底层
		// 类型、`long int` vs `long`、`unsigned` vs `unsigned int`、`struct X` vs `X`）。
		// 与函数 ImplLink 一样按「规范化类型」建多键：raw_type 与展开后的 type_with_qn
		// 各产一个候选键，任一同键即配对，避免等价拼写漏配。
		keys, _ := varLinkKeys(elem)
		for _, sig := range keys {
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
	}

	closures := newIncludeClosureCache(gc)
	for _, info := range index {
		if len(info.defs) == 0 || len(info.decls) == 0 {
			continue
		}
		for _, def := range info.defs {
			// 变量签名同样由定义端重新推导：同一变量可有 raw/展开后两个等价键，
			// 索引项里「先到元素」的拼写不能代表配对关系。
			_, defSig := varLinkKeys(def)
			for _, decl := range info.decls {
				// 与函数同为「同一翻译单元」判定（含 impl 头、共同包含者形态）。
				if !closures.sameTU(def.Path, decl.Path) {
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
					Mores:    map[string]interface{}{constants.RelImplLinkSignature: defSig},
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
	// importers 是 include 关系的反向索引（直接包含某文件的文件）。
	// sameTU 用它求「共同包含者」，判定两个文件是否出现在同一翻译单元。
	importers map[string][]string
	ancestors map[string]map[string]bool
}

func newIncludeClosureCache(gc core.GlobalContext) *includeClosureCache {
	c := &includeClosureCache{
		files:     gc.FileContexts(),
		cache:     make(map[string]map[string]bool),
		importers: make(map[string][]string),
		ancestors: make(map[string]map[string]bool),
	}
	for path, fc := range c.files {
		for _, imps := range fc.Imports() {
			for _, imp := range imps {
				if imp == nil {
					continue
				}
				for _, included := range resolveIncludePath(c.files, fc.FilePath(), imp.RawImportPath) {
					c.importers[included] = append(c.importers[included], path)
				}
			}
		}
	}
	return c
}

// sameTU 判定两个文件是否出现在同一翻译单元中：
//   - a 的 include 闭包含 b，或 b 的闭包含 a（直接/间接包含关系）；
//   - 或存在共同的包含者 root，其闭包同时含 a 与 b（如 `rpc.hh` 同时包含
//     声明所在的 `rpc_types.hh` 与定义所在的 `rpc_impl.hh`）。
//
// 同签名同 QN 的声明/定义只有落在同一 TU 才可能是同一实体；不同 TU 中
// 的同签名独立函数（如各示例的 main）不会被误配。
func (c *includeClosureCache) sameTU(a, b string) bool {
	if a == b {
		return true
	}
	if c.visible(a)[b] || c.visible(b)[a] {
		return true
	}
	aa := c.ancestorSet(a)
	if len(aa) == 0 {
		return false
	}
	for anc := range c.ancestorSet(b) {
		if aa[anc] {
			return true
		}
	}
	return false
}

// ancestorSet 返回包含 from（传递）的所有文件集合，含 from 自身。
func (c *includeClosureCache) ancestorSet(from string) map[string]bool {
	if m, ok := c.ancestors[from]; ok {
		return m
	}
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		for _, importer := range c.importers[path] {
			if !seen[importer] {
				seen[importer] = true
				queue = append(queue, importer)
			}
		}
	}
	c.ancestors[from] = seen
	return seen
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
				for _, included := range resolveIncludePath(c.files, fc.FilePath(), imp.RawImportPath) {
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

// resolveIncludePath 把 include 原始路径解析为项目内文件路径。
//
// 解析顺序与 C/C++ 预处理器一致：先按包含文件所在目录解析相对路径（同名头文件
// 在不同目录时这是唯一的正确归属），再精确匹配项目根路径，最后按路径后缀匹配。
// 后缀匹配必须只返回最贴近包含文件的那一个候选：同一 basename 在多个目录重复
// （如各示例工程各有 ofApp.h）时，若把全部候选都视为可见，ImplLink 会把不同
// 翻译单元的声明-定义交叉配对，关系数呈乘积级膨胀。
func resolveIncludePath(files map[string]core.FileContext, from, raw string) []string {
	raw = helper.NormalizePathSeparators(raw)
	if raw == "" {
		return nil
	}
	from = helper.NormalizePathSeparators(from)

	// 1. 相对包含文件所在目录解析（含显式 ./ ../）。
	if !strings.HasPrefix(raw, "/") && from != "" {
		dir := ""
		if i := strings.LastIndex(from, "/"); i >= 0 {
			dir = from[:i]
		}
		cand := raw
		if dir != "" {
			cand = dir + "/" + raw
		}
		cand = normalizeRelPath(cand)
		if _, ok := files[cand]; ok {
			return []string{cand}
		}
	}

	// 2. 作为项目根相对路径精确匹配。
	if cand := normalizeRelPath(raw); cand != "" {
		if _, ok := files[cand]; ok {
			return []string{cand}
		}
	}

	// 3. 路径后缀匹配：多个候选时取与包含文件目录公共前缀最长者，
	// 相同时取字典序最小者，保证结果确定。
	suffix := "/" + normalizeRelPath(raw)
	var matches []string
	for path := range files {
		if strings.HasSuffix(path, suffix) {
			matches = append(matches, path)
		}
	}
	if len(matches) == 0 {
		return nil
	}
	fromDir := ""
	if from != "" {
		if i := strings.LastIndex(from, "/"); i >= 0 {
			fromDir = from[:i]
		}
	}
	best := matches[0]
	bestScore := commonDirPrefix(fromDir, best)
	for _, m := range matches[1:] {
		score := commonDirPrefix(fromDir, m)
		if score > bestScore || (score == bestScore && m < best) {
			best, bestScore = m, score
		}
	}
	return []string{best}
}

// normalizeRelPath 归一化路径中的 ./ 与 ../（不触碰绝对路径前缀）。
func normalizeRelPath(p string) string {
	if p == "" {
		return ""
	}
	cleaned := path.Clean(p)
	if cleaned == "." {
		return ""
	}
	return cleaned
}

// commonDirPrefix 返回两个路径的公共目录段数（用于同名头文件归属择近）。
func commonDirPrefix(fromDir, file string) int {
	a := strings.Split(fromDir, "/")
	b := strings.Split(file, "/")
	if len(b) > 1 {
		b = b[:len(b)-1]
	} else {
		b = nil
	}
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// isDeclarationElem 判断元素是否标记为声明（extern 变量 / 前向声明等）。
func isDeclarationElem(elem *model.CodeElement) bool {
	if elem.Extra == nil {
		return false
	}
	v, _ := elem.Extra.Mores[constants.IsDeclaration].(bool)
	return v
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
		types = append(types, symbol_resolver.CanonicalParamType(p, q))
	}
	base, qual := symbol_resolver.SplitTrailingQualifier(elem.QualifiedName)
	return symbol_resolver.StripParamList(base) + "(" + strings.Join(types, ",") + ")" + qual
}

// implShortSignature 构造「去掉命名空间限定」的配对签名：函数名 QN 保留完整
// 作用域（用于区分不同类的同名方法），参数类型用源码拼写（不做 typedef 展开），
// 再逐段剥掉类型名前的命名空间限定。
//
// 用于覆盖「声明写短名、定义写全限定名」的同一函数（`event_args` 与
// `xtd::event_args`）。若改用展开后的 WithQN，`xtd::action` 与 `xtd::func`
// 会被抹平成同一个 `xtd::delegate`，反而制造交叉误配。
func implShortSignature(elem *model.CodeElement) string {
	if elem.Extra == nil {
		return ""
	}
	raw, _ := elem.Extra.Mores[constants.FunctionParameters].([]string)
	types := make([]string, 0, len(raw))
	for _, p := range raw {
		t := symbol_resolver.CanonicalParamType(p, "")
		types = append(types, stripTypeQualifiers(t))
	}
	base, qual := symbol_resolver.SplitTrailingQualifier(elem.QualifiedName)
	return symbol_resolver.StripParamList(base) + "(" + strings.Join(types, ",") + ")" + qual
}

// stripTypeQualifiers 删除类型文本中各 `::` 链的限定前缀：`xtd::action` → `action`，
// `const std::vector<int>&` → `const vector<int>&`。仅用于签名比较，不改变产出 QN。
func stripTypeQualifiers(s string) string {
	out := s
	for {
		idx := strings.Index(out, "::")
		if idx < 0 {
			return out
		}
		j := idx
		for j > 0 {
			c := out[j-1]
			if c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
				j--
				continue
			}
			break
		}
		// j 是 `::` 前标识符的起点；前导 `::`（j==idx）一并去掉，避免残留。
		out = out[:j] + out[idx+2:]
	}
}

// varLinkKeys 返回一个变量的 ImplLink 索引键集合：<QN>|<规范化类型>。
// 类型分别取 raw_type 与展开后的 type_with_qn（如 typedef 别名展开为底层类型），
// 各自再做 elaborated-type 剥离与基本类型等价拼写归一，去重后返回。声明与定义在
// 任一候选类型上一致即视为同一变量，避免等价拼写导致的漏配；无类型信息时退回
// QN|（与历史行为一致）。
// 返回的首个键（优先 type_with_qn 展开后的限定类型）同时作为写入关系的规范签名，
// 使输出不受 map 迭代顺序影响。
func varLinkKeys(elem *model.CodeElement) ([]string, string) {
	raw, _ := elem.Extra.Mores[constants.VariableRawType].(string)
	withQN, _ := elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	seen := make(map[string]bool, 2)
	keys := make([]string, 0, 2)
	canonical := ""
	add := func(t string) {
		t = symbol_resolver.CanonicalPrimitive(symbol_resolver.NormalizeVarSigType(t))
		if t == "" {
			return
		}
		k := elem.QualifiedName + "|" + t
		if seen[k] {
			return
		}
		seen[k] = true
		keys = append(keys, k)
		if canonical == "" {
			canonical = k
		}
	}
	// 优先展开后的限定类型作为规范签名：raw 可能缺命名空间前缀（`Dep` vs `st::Dep`）。
	add(withQN)
	add(raw)
	if len(keys) == 0 {
		k := elem.QualifiedName + "|"
		keys = append(keys, k)
		canonical = k
	}
	return keys, canonical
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
			for _, base := range l.baseChain(gc, classes, cls) {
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
func (l *Linker) baseChain(gc core.GlobalContext, classes map[string]*model.CodeElement, cls *model.CodeElement) []*model.CodeElement {
	var out []*model.CodeElement
	seen := map[string]bool{cls.QualifiedName: true}
	queue := []*model.CodeElement{cls}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, name := range superClassesOf(cur) {
			qn := l.resolver.ResolveBaseTypeQN(gc, cur.QualifiedName, name)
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
