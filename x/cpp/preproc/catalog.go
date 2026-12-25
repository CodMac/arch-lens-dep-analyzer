package preproc

import "strings"

// Catalog 是宏归一化的分类对象：汇总「单文件启发式 + 翻译单元宏表 +
// 项目级并集」，统一回答宏名是否为对象式/函数式、展开体是否为空/属性/
// 类型/声明/控制流等。规则只依赖 Catalog 的语义查询，不再各自维护名字集合。
type Catalog struct {
	obj      map[string]bool
	fn       map[string]bool
	info     map[string]MacroInfo
	declMemo map[string]bool
	roles    map[string]MacroRole
}

// MacroRole 是宏展开体的语法角色（位掩码，一个宏可同时具备多种角色）。
// 规则按「位置 + 角色」决策，避免各自重复解释展开体。
type MacroRole uint32

const (
	// RoleAttributeObject 空展开/纯属性的对象式宏（含可见性/调用约定）。
	RoleAttributeObject MacroRole = 1 << iota
	// RoleAttributeCall 纯属性的函数式宏（__attribute__/__declspec/告警开关）。
	RoleAttributeCall
	// RoleType 展开为类型或类型声明（struct/class/union/enum/typedef）。
	RoleType
	// RoleDeclLike 展开为声明（typedef/struct/静态常量等）。
	RoleDeclLike
	// RoleGuard 展开体以 if 开头（语句位置的守卫宏）。
	RoleGuard
	// RoleControlFlowObject 对象式控制流宏（展开为 if/for/块）。
	RoleControlFlowObject
	// RoleControlFlowCall 函数式控制流宏（展开为 if/for/do）。
	RoleControlFlowCall
	// RoleLambdaTail 展开体以 lambda 捕获 `[&]`/`[=]` 结尾。
	RoleLambdaTail
	// RolePaste 名字拼接宏（展开体含 ##）。
	RolePaste
	// RoleDefaultValue 默认实参宏（展开体以 = 开头）。
	RoleDefaultValue
)

// Role 返回宏的语法角色。结果按宏名缓存：分类只依赖宏定义与内置表，
// 与出现位置无关，可在整文件内复用。
func (t *Catalog) Role(name string) MacroRole {
	if r, ok := t.roles[name]; ok {
		return r
	}
	var r MacroRole
	if t.isAttributeObject(name) {
		r |= RoleAttributeObject
	}
	if t.isAttributeCall(name) {
		r |= RoleAttributeCall
	}
	if t.isTypeMacro(name) {
		r |= RoleType
	}
	if t.isDeclLike(name) {
		r |= RoleDeclLike
	}
	if t.expandsToIf(name) {
		r |= RoleGuard
	}
	if t.isControlFlowObject(name) {
		r |= RoleControlFlowObject
	}
	if t.isControlFlowCall(name) {
		r |= RoleControlFlowCall
	}
	if t.isLambdaTailCall(name) {
		r |= RoleLambdaTail
	}
	if t.isPasteMacro(name) {
		r |= RolePaste
	}
	if t.isDefaultValueMacro(name) {
		r |= RoleDefaultValue
	}
	t.roles[name] = r
	return r
}

// HasRole 判断宏是否具备某角色。
func (t *Catalog) HasRole(name string, role MacroRole) bool {
	return t.Role(name)&role != 0
}

// builtinAttributeCalls 是未在项目内定义、但可判定为纯属性的函数式宏：
// GNU/MSVC 的属性说明符 `__attribute__((...))` / `__declspec(...)`。
// 它们出现在声明符之后或类型之前，整段置空不改变语法。
var builtinAttributeCalls = map[string]bool{
	"__attribute__": true, "__attribute": true, "__declspec": true,
	// EABase（EASTL 依赖，通常不在待分析仓库内）的声明说明符宏：
	// `EA_CONSTEXPR`/`EA_NOEXCEPT_IF(...)`/`EA_PREFIX_ALIGN(...)` 等。
	// 不置空会让 tree-sitter 把它们当成返回类型/命名空间段。
	"EA_PREFIX_ALIGN": true, "EA_NOEXCEPT_IF": true, "EA_NOEXCEPT_EXPR": true,
	"EA_DISABLE_GCC_WARNING": true, "EA_DISABLE_CLANG_WARNING": true,
	"EA_DISABLE_VC_WARNING": true, "EA_RESTORE_GCC_WARNING": true,
	"EA_RESTORE_CLANG_WARNING": true, "EA_RESTORE_VC_WARNING": true,
}

// builtinAttributeMacros 是常见平台 SDK 中未在本项目头文件集内定义的
// 「纯属性/调用约定」对象式宏。它们出现在返回类型与声明符之间
// （`void CALLBACK f(...)`），不置空会让 tree-sitter 把宏名当成类型后的
// 标识符而报 ERROR。按已知属性对象宏处理（任意位置置空均安全）。
var builtinAttributeMacros = map[string]bool{
	"CALLBACK": true, "WINAPI": true, "WINAPIV": true, "APIENTRY": true,
	"STDAPICALLTYPE": true, "STDMETHODCALLTYPE": true, "CDECL": true,
	"NTAPI": true, "PASCAL": true, "FAR": true, "NEAR": true,
	// glibc 的 extern "C" 开闭括号宏：成对置空后括号平衡，声明按普通
	// C++ 声明解析。
	"__BEGIN_DECLS": true, "__END_DECLS": true,
	// Windows SDK 的 SAL 注解宏：位于类型之前（`IN HANDLE h`），项目内
	// 通常看不到定义。不置空会被 tree-sitter 当成类型，导致 HANDLE 等
	// 真实类型被误当作声明符（幻影 VARIABLE）。
	"IN": true, "OUT": true, "OPTIONAL": true, "INOUT": true,
	"IN_OPT": true, "OUT_OPT": true, "INOUT_OPT": true,
	"_In_": true, "_Out_": true, "_Inout_": true,
	"_In_opt_": true, "_Out_opt_": true, "_Inout_opt_": true,
	"_In_z_": true, "_Out_z_": true, "_Inout_z_": true,
	"_Reserved_": true, "_Check_return_": true, "_Success_": true,
	"_Post_": true, "_Pre_": true,
	// Boost 的属性/说明符宏（定义在外部 boost 头，项目内通常不可见）：
	// `static BOOST_NORETURN return_type f()` / `BOOST_NORETURN T C::f()`。
	// 不置空会被 tree-sitter 当成返回类型/标识符，破坏依赖返回类型与限定定义。
	"BOOST_NORETURN": true, "BOOST_NOINLINE": true, "BOOST_FORCEINLINE": true,
	"BOOST_NOEXCEPT": true, "BOOST_CONSTEXPR": true, "BOOST_CXX14_CONSTEXPR": true,
	"BOOST_SYMBOL_VISIBLE": true, "BOOST_SYMBOL_EXPORT": true, "BOOST_SYMBOL_IMPORT": true,
	// EABase 的 constexpr/inline 说明符：`inline EA_CONSTEXPR T f()`。
	// 项目内通常不可见，按纯属性置空；保留真实返回类型 `T`。
	"EA_CONSTEXPR": true, "EA_CONSTEXPR_OR_CONST": true,
	"EA_CPP14_CONSTEXPR": true, "EA_CPP17_CONSTEXPR": true, "EA_CPP20_CONSTEXPR": true,
	"EA_FORCE_INLINE": true, "EA_NO_INLINE": true,
	// <inttypes.h> 的格式化串拼接宏（`"%" PRId64`）：置空后为合法字符串。
	"PRId8": true, "PRId16": true, "PRId32": true, "PRId64": true, "PRIdMAX": true,
	"PRIi8": true, "PRIi16": true, "PRIi32": true, "PRIi64": true, "PRIiMAX": true,
	"PRIo8": true, "PRIo16": true, "PRIo32": true, "PRIo64": true, "PRIoMAX": true,
	"PRIu8": true, "PRIu16": true, "PRIu32": true, "PRIu64": true, "PRIuMAX": true,
	"PRIx8": true, "PRIx16": true, "PRIx32": true, "PRIx64": true, "PRIxMAX": true,
	"PRIX8": true, "PRIX16": true, "PRIX32": true, "PRIX64": true, "PRIXMAX": true,
}

// isImplementationSource 判断宏定义所在文件是否为「实现文件」（.c/.cc/.cpp/
// .cxx/.m/.mm）。实现文件里的小写函数式宏通常是文件内局部辅助宏；头文件里
// 的同形宏是跨 TU 公共宏，不应被项目级并集的去噪规则丢弃。
func isImplementationSource(path string) bool {
	if path == "" {
		return false
	}
	p := strings.ToLower(path)
	for _, ext := range []string{".c", ".cc", ".cpp", ".cxx", ".m", ".mm"} {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

func newCatalog(src []byte, macros, global map[string]MacroInfo) *Catalog {
	t := &Catalog{
		obj:      make(map[string]bool),
		fn:       make(map[string]bool),
		info:     make(map[string]MacroInfo),
		declMemo: make(map[string]bool),
		roles:    make(map[string]MacroRole),
	}
	for name := range objectMacroNames(src) {
		t.obj[name] = true
	}
	for name := range functionMacroNames(src) {
		t.fn[name] = true
	}
	// 翻译单元宏表优先于单文件启发式；项目级并集兜底头文件片段场景。
	merge := func(m map[string]MacroInfo, skipKeywords bool) {
		for name, info := range m {
			// 项目级并集包含所有文件的宏定义。某个 .cpp 里的
			// `#define inline __inline` 若泄漏到其它文件，会把 C++ 关键字
			// `inline` 当作属性宏整体置空，破坏无关文件的声明。关键字形态
			// 的宏只在真正可见它的翻译单元（macros）中生效。
			if skipKeywords && (declQualifierWords[name] || attributeWords[name] || builtinTypeWords[name]) {
				continue
			}
			// 项目级并集还会把「普通小写标识符 → 关键字」的宏（如 zlib 的
			// `#define local static`）套到无关文件，把该文件里的同名变量改写掉。
			// 这类宏只在真正可见它的翻译单元（macros）中生效。
			if skipKeywords && !isMacroLikeName(name) {
				body := strings.TrimSpace(info.Body)
				if declQualifierWords[body] || attributeWords[body] || builtinTypeWords[body] {
					continue
				}
			}
			// 普通小写标识符的函数式宏（如 ofMatrix4x4.cpp 内的
			// `#define swap(a,i,j)`）多为实现文件的局部辅助宏，只在真正可见
			// 它的翻译单元内生效。项目级并集若把它套到无关文件，会把同名
			// 真实函数/方法调用（`void C::swap(C&)`、`a.swap(b)`）当成宏调用
			// 整段置空，产出空名字方法与丢失的 CALL。
			// 判据是「名字含小写字母」而非「非宏名形态」：`SWAP`/`REQUIRE` 这类
			// 无下划线的全大写函数宏仍可能是跨文件的公共宏，应继续参与项目级
			// 兜底；只有 `swap`/`min`/`move` 这类普通标识符形态的实现局部宏
			// 才会与真实函数/方法同名。
			// 判据进一步限定为「定义在实现文件里」：定义在头文件（.h/.hpp）
			// 中的小写函数式宏是跨 TU 的公共宏（如 xtd 的 `using_`），
			// 不能因名字小写而被项目级并集丢弃，否则其别名链（`block_scope_`
			// → `using_` → `for`）在无关文件里断链，控制流归一化失效。
			if skipKeywords && info.Kind == MacroFunction && hasLowerLetter(name) && isImplementationSource(info.DefFile) {
				continue
			}
			if info.Kind == MacroFunction {
				t.fn[name] = true
				delete(t.obj, name)
			} else {
				t.obj[name] = true
				delete(t.fn, name)
			}
			t.info[name] = info
		}
	}
	merge(macros, false)
	merge(global, true)
	// 平台调用约定宏兜底：项目未定义（系统 SDK 提供）时也按属性对象处理。
	for name := range builtinAttributeMacros {
		if _, ok := t.info[name]; ok {
			continue
		}
		t.obj[name] = true
		t.info[name] = MacroInfo{Name: name, Kind: MacroObject, Shape: ShapeAttribute}
	}
	for name := range builtinAttributeCalls {
		if _, ok := t.info[name]; ok {
			continue
		}
		t.fn[name] = true
		delete(t.obj, name)
		t.info[name] = MacroInfo{Name: name, Kind: MacroFunction, Shape: ShapeAttribute}
	}
	return t
}

func (t *Catalog) isFunction(name string) bool { return t.fn[name] }

// isObject 判定 name 是否按对象式宏处理：已知对象宏，或未知但形如宏名。
// 已知函数式宏一律返回 false。
func (t *Catalog) isObject(name string) bool {
	if t.fn[name] {
		return false
	}
	return t.obj[name] || isMacroLikeName(name)
}

func (t *Catalog) lookup(name string) (MacroInfo, bool) {
	info, ok := t.info[name]
	return info, ok
}

// vaArgsPassthrough 判定 name 是否为展开体恰为 `__VA_ARGS__` 的透传宏
// （`#define OF_DEPRECATED_MSG(message, ...) __VA_ARGS__`）。这类宏不改变
// 语法，只把可变实参原样展开，归一化时应丢弃宏名、括号与 `...` 之前的
// 具名实参，保留可变实参本身。返回需要丢弃的具名实参个数。
func (t *Catalog) vaArgsPassthrough(name string) (fixed int, addSemicolon bool, ok bool) {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return 0, false, false
	}
	// 允许展开体末尾带分号（`#define DECL(...) __VA_ARGS__;`）：宏本身补一个
	// 分号，调用点未写分号时也必须补回；调用点已有分号则多出空语句，合法。
	body := strings.TrimSpace(info.Body)
	if strings.HasSuffix(body, ";") {
		addSemicolon = true
		body = strings.TrimSpace(strings.TrimSuffix(body, ";"))
	}
	if body != "__VA_ARGS__" {
		return 0, false, false
	}
	return info.FixedParams, addSemicolon, true
}

// isAttributeObject 判定 name 是否为「空展开/纯属性」的对象式宏。
// 这类宏展开后不产生任何语法，任意位置置空都不改变语义。
func (t *Catalog) isAttributeObject(name string) bool {
	return t.attributeObject(name, make(map[string]bool))
}

// isFunctionSuffixMacro 判断对象式宏是否展开为函数声明符后缀关键字/属性
// （`#define API_NOEXCEPT noexcept`、`#define API_OVERRIDE override`）。
// 用于 `int f() API_NOEXCEPT;`：区分「函数名 + 后缀宏」与「类型宏 + 声明符」。
func (t *Catalog) isFunctionSuffixMacro(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroObject {
		return false
	}
	b := strings.TrimSpace(info.Body)
	switch b {
	case "noexcept", "override", "final", "const", "volatile", "mutable", "constexpr":
		return true
	}
	return strings.HasPrefix(b, "[[") || strings.HasPrefix(b, "__attribute__") ||
		strings.HasPrefix(b, "__declspec")
}

// attributeObject 递归判定对象式宏的展开体是否为空/纯属性，或仅由另一个
// 空/属性对象宏名构成（`#define A` / `#define B A` / `#define C B` 这类
// 多级别名在条件编译下会产生非空 Body，直接看 Shape 会漏判）。
func (t *Catalog) attributeObject(name string, visiting map[string]bool) bool {
	if visiting[name] {
		return false
	}
	info, ok := t.info[name]
	if !ok || info.Kind != MacroObject {
		return false
	}
	if info.Shape == ShapeEmpty || info.Shape == ShapeAttribute {
		return true
	}
	b := strings.TrimSpace(info.Body)
	// 展开体是「_Pragma 类宏调用」（`#define X __micron_pragma_(GCC ...)`）：
	// pragma 不参与语法，整体视为纯属性。条件编译下同一宏可能一边为空、
	// 一边为 pragma，按并集口径统一处理。
	if callee, ok := leadingCallCallee(b); ok {
		if ci, ok := t.info[callee]; ok && strings.Contains(ci.Body, "_Pragma") {
			return true
		}
	}
	if isSimpleIdentifier(b) {
		visiting[name] = true
		defer delete(visiting, name)
		return t.attributeObject(b, visiting)
	}
	// 展开体以标准属性 `[[...]]` 开头（`[[gnu::always_inline]] static inline`）：
	// 属性块本身无语义，剥掉后按剩余 token 判定。
	for strings.HasPrefix(b, "[[") {
		j := strings.Index(b, "]]")
		if j < 0 {
			break
		}
		b = strings.TrimSpace(b[j+2:])
	}
	if b == "" {
		return true
	}
	if fields := strings.Fields(b); len(fields) == 1 {
		if attributeWords[fields[0]] {
			return true
		}
		if isSimpleIdentifier(fields[0]) {
			visiting[name] = true
			defer delete(visiting, name)
			return t.attributeObject(fields[0], visiting)
		}
	}
	// 多个属性限定符/属性宏的组合（`GLM_CUDA_FUNC_DEF GLM_INLINE`）：
	// 每个 token 都是属性词或属性对象宏时整体视为纯属性。
	if len(strings.Fields(b)) > 1 {
		visiting[name] = true
		defer delete(visiting, name)
		for _, tok := range strings.Fields(b) {
			if attributeWords[tok] {
				continue
			}
			// `inline __attribute__((always_inline))` 这类组合：GCC/MSVC 属性
			// 说明符本身也是纯属性（MurmurHash3 的 FORCE_INLINE）。
			if strings.HasPrefix(tok, "__attribute__") || strings.HasPrefix(tok, "__declspec") {
				continue
			}
			if isSimpleIdentifier(tok) && t.attributeObject(tok, visiting) {
				continue
			}
			return false
		}
		return true
	}
	return false
}

// leadingCallCallee 判断 b 是否以「标识符 + 空白 + (」开头，返回该标识符。
func leadingCallCallee(b string) (string, bool) {
	i := 0
	for i < len(b) && (b[i] == '_' || b[i] >= 'a' && b[i] <= 'z' || b[i] >= 'A' && b[i] <= 'Z' || b[i] >= '0' && b[i] <= '9') {
		i++
	}
	if i == 0 {
		return "", false
	}
	j := i
	for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
		j++
	}
	if j >= len(b) || b[j] != '(' {
		return "", false
	}
	return b[:i], true
}

// isAttributeCall 判定函数式宏的展开体（传递解析）是否为空/纯属性。
// 这类宏调用展开后不产生语法，整段置空是安全的。
func (t *Catalog) isAttributeCall(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	return t.attrBody(name, make(map[string]bool))
}

func (t *Catalog) attrBody(name string, visiting map[string]bool) bool {
	if visiting[name] {
		return false
	}
	info, ok := t.info[name]
	if !ok {
		return false
	}
	visiting[name] = true
	defer delete(visiting, name)
	b := strings.TrimSpace(info.Body)
	// 展开体是「_Pragma 类宏调用」（`#define D(x) __micron_pragma_(...)`）：
	// pragma 不产生语法，视为纯属性。
	if callee, ok := leadingCallCallee(b); ok {
		if ci, ok := t.info[callee]; ok && strings.Contains(ci.Body, "_Pragma") {
			return true
		}
	}
	// 展开体以标准属性 `[[...]]` 开头（如 ABSL_DEPRECATE_AND_INLINE →
	// `[[deprecated]] ABSL_REFACTOR_INLINE`）：剥掉属性块后，剩余若是
	// 属性对象宏别名（ABSL_REFACTOR_INLINE → inline）也视为纯属性。
	if b != "" && !isAttributeBody(b) {
		for strings.HasPrefix(b, "[[") {
			j := strings.Index(b, "]]")
			if j < 0 {
				break
			}
			b = strings.TrimSpace(b[j+2:])
		}
		if b == "" {
			return true
		}
		if isSimpleIdentifier(b) && t.attributeObject(b, visiting) {
			return true
		}
	}
	if b == "" || isAttributeBody(b) {
		return true
	}
	// 展开体是另一个函数式宏调用：递归到其展开体。
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	first := b[s:i]
	if first != "" && t.fn[first] {
		j := i
		for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
			j++
		}
		if j < len(b) && b[j] == '(' {
			return t.attrBody(first, visiting)
		}
	}
	return false
}

// isControlFlowObject 判定对象式宏展开后是否为控制流语句（if/for/while/...）。
// 典型如协程宏 BOOST_ASIO_CORO_YIELD（展开为 for/if）。置空宏名后，
// 其后的块成为普通复合语句，语法保持完好。
// conditionKeyword 返回控制流宏展开体前导的「条件关键字」（if/while/switch）。
// 这类宏必须等长改写为关键字而不是整体置空：置空后 `else`/`else if` 会
// 失去配对的 `if`，tree-sitter 将其解析为孤立 `else`，导致整段语法塌陷
// （concurrentqueue.h 的 MOODYCAMEL_CONSTEXPR_IF + else if 链）。
// for/do/else 不在此列：其宏实参形态与关键字参数列表不一定对应。
func (t *Catalog) conditionKeyword(name string) string {
	info, ok := t.info[name]
	if !ok {
		return ""
	}
	return t.conditionKeywordBody(info.Body, make(map[string]bool))
}

func (t *Catalog) conditionKeywordBody(body string, visiting map[string]bool) string {
	b := strings.TrimSpace(body)
	if b == "" {
		return ""
	}
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	first := b[s:i]
	// 只接受「展开体仅有关键字本身」的形态：宏只提供 `if`/`if constexpr`
	// （条件与块由调用点提供），改写为关键字可保持 else 链配对。
	// 展开体自带语句/块（`#define CHECK() if (...) { ... }`）时不能改写：
	// 调用点没有对应的块，改写后语义与语法都不完整，应整体置空。
	rest := strings.TrimSpace(b[i:])
	switch first {
	case "if":
		if rest == "" || rest == "constexpr" {
			return "if"
		}
		// 自带条件头的宏（`#define GUARD(x) if (x)`）在调用点由实参提供
		// 条件（`GUARD(cond)`）。展开体只剩条件头、没有语句体时，把宏名改写
		// 为关键字并保留调用实参即可得到完整语句，`else` 仍能配对。
		if h := strings.TrimPrefix(rest, "constexpr"); h != rest {
			rest = strings.TrimSpace(h)
		}
		if headerOnlyParen(rest) {
			return "if"
		}
	case "while", "switch":
		if rest == "" || headerOnlyParen(rest) {
			return first
		}
	}
	if first != "" && !visiting[first] {
		if info, ok := t.info[first]; ok {
			visiting[first] = true
			defer delete(visiting, first)
			return t.conditionKeywordBody(info.Body, visiting)
		}
	}
	return ""
}

// headerOnlyParen 判断 rest 是否恰为一个括号条件头（`(...)`），其后无语句体。
// 用于识别「宏只提供 if/while/switch 条件头，条件/语句体由调用点提供」的形态。
func headerOnlyParen(rest string) bool {
	if rest == "" || rest[0] != '(' {
		return false
	}
	depth := 0
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return strings.TrimSpace(rest[i+1:]) == ""
			}
		}
	}
	return false
}

func (t *Catalog) isControlFlowObject(name string) bool {
	info, ok := t.info[name]
	if !ok {
		return false
	}
	return t.controlFlowBody(info.Body, make(map[string]bool))
}

// isControlFlowCall 判定函数式宏展开后是否为控制流语句。
//
// 不校验宏种类：项目级宏并集里同名宏可能在不同文件被定义为对象式/函数式
// （BDE 的 `BSLMA_TESTALLOCATOR_EXCEPTION_TEST_BEGIN` 在多数头文件带参、
// 在某测试文件里定义为无参对象宏）。调用点是否带实参由源码形态决定，
// 因此这里只按展开体判定，避免并集取到另一形态时漏判。
func (t *Catalog) isControlFlowCall(name string) bool {
	info, ok := t.info[name]
	if !ok {
		return false
	}
	return t.controlFlowBody(info.Body, make(map[string]bool))
}

// isLambdaTailCall 判定函数式宏的展开体是否以 lambda 声明符结尾，
// 即 `... + [=](auto&& yield)` 这类「调用后紧跟的块就是 lambda 体」的宏。
// 典型为 folly 的 GENERATOR(T)（展开为 GeneratorBuilder<T>() + [=](auto&& yield)）。
func (t *Catalog) isLambdaTailCall(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	b := strings.TrimSpace(info.Body)
	if b == "" || b[len(b)-1] != ')' {
		return false
	}
	// 从结尾回溯出 lambda 声明符 `](...)`：结尾是 ')'，向前找配对的 '('，
	// 再向前跳过空白，期望是 ']'。
	depth := 0
	open := -1
	for i := len(b) - 1; i >= 0; i-- {
		switch b[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				open = i
			}
		}
		if open >= 0 {
			break
		}
	}
	if open < 0 {
		return false
	}
	j := open - 1
	for j >= 0 && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
		j--
	}
	return j >= 0 && b[j] == ']'
}

// controlFlowNeedsStatement 判断控制流宏的展开体是否「只提供控制流头、语句体
// 由调用点提供」的形态（`for(...) for(...)`、`if(...)`）。这类宏调用必须整段
// 置空，否则残留的宏调用与其后的语句无法组成合法语法。
//
// 展开体自带语句/块（`do { } while(0)`、`if(x){...}`、`{...}` 块包装）是完整
// 语句，调用点按普通函数调用解析即可，置空反而会丢失后续语句/块结构。
func (t *Catalog) controlFlowNeedsStatement(name string) bool {
	info, ok := t.info[name]
	if !ok {
		return false
	}
	return t.controlFlowNeedsStatementBody(info.Body, make(map[string]bool))
}

func (t *Catalog) controlFlowNeedsStatementBody(body string, visiting map[string]bool) bool {
	b := strings.TrimSpace(body)
	for b != "" {
		// 单一标识符：沿别名链递归（`block_scope_` → `using_`）。
		if i := identPrefixLen(b); i == len(b) && i > 0 {
			alias := b
			if visiting[alias] {
				return false
			}
			info, ok := t.info[alias]
			if !ok {
				return false
			}
			visiting[alias] = true
			defer delete(visiting, alias)
			return t.controlFlowNeedsStatementBody(info.Body, visiting)
		}
		w, rest := leadingIdent(b)
		switch w {
		case "for", "while", "if", "switch":
		default:
			// 展开体是另一个宏（`BLOCK_SCOPE_(init)` → `USING_(init)`）：
			// 沿别名链递归到被调宏的展开体继续判定。
			rest = strings.TrimSpace(rest)
			if w != "" && (rest == "" || rest[0] == '(') && !visiting[w] {
				if info, ok := t.info[w]; ok {
					visiting[w] = true
					defer delete(visiting, w)
					return t.controlFlowNeedsStatementBody(info.Body, visiting)
				}
			}
			return false
		}
		rest = strings.TrimSpace(rest)
		if rest == "" {
			return true
		}
		if rest[0] != '(' {
			return false
		}
		depth, close := 0, -1
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					close = i
				}
			}
			if close >= 0 {
				break
			}
		}
		if close < 0 {
			return false
		}
		b = strings.TrimSpace(rest[close+1:])
		if b == "" {
			return true
		}
		if !startsWithControlHeader(b) {
			return false
		}
	}
	return false
}

// identPrefixLen 返回字符串前导标识符长度。
func identPrefixLen(s string) int {
	i := 0
	for i < len(s) && isIdentChar(s[i]) {
		i++
	}
	return i
}

// leadingIdent 返回前导标识符及其余部分。
func leadingIdent(s string) (string, string) {
	n := identPrefixLen(s)
	return s[:n], s[n:]
}

// startsWithControlHeader 判断字符串是否以控制流关键字开头。
func startsWithControlHeader(s string) bool {
	w, _ := leadingIdent(s)
	switch w {
	case "for", "while", "if", "switch":
		return true
	}
	return false
}

// controlFlowWords 是展开体前导出现即说明其为控制流语句的关键字。
var controlFlowWords = map[string]bool{
	"if": true, "else": true, "while": true, "for": true, "do": true,
	"switch": true, "goto": true, "return": true, "break": true, "continue": true,
	"yield": true, "co_yield": true, "co_await": true, "co_return": true,
}

func (t *Catalog) controlFlowBody(body string, visiting map[string]bool) bool {
	b := strings.TrimSpace(body)
	if b == "" {
		return false
	}
	// 展开体直接以块开头（`#define TRY_BLOCK(...) { ... }`）：宏调用后紧跟
	// `{` 时它只是「块包装」，置空后用户块成为普通复合语句。BDE 的
	// `BSLMA_TESTALLOCATOR_EXCEPTION_TEST_BEGIN(alloc) { ... }` 即此形态，
	// 不置空会被树解析成无返回类型的伪函数（并污染其内部块 QN 前缀）。
	if b[0] == '{' {
		return true
	}
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	first := b[s:i]
	if controlFlowWords[first] {
		return true
	}
	// 展开体是另一个宏调用：递归到其展开体。
	if first != "" && !visiting[first] {
		if info, ok := t.info[first]; ok {
			visiting[first] = true
			defer delete(visiting, first)
			return t.controlFlowBody(info.Body, visiting)
		}
	}
	return false
}

// isPrefixGuard 判断守卫宏展开体是否为「前缀」形态：最后一个 if/for/while/switch
// 只提供条件头，语句体由调用点提供（如 `dbg_ifb(x) stmt;`、`LOCK(...) { ... }`）。
// 只有这类宏可等长改写为 `if`；展开体自带语句/块（`if (...) { return; }`）时必须
// 整体置空，否则会丢掉宏体或让调用点后续的 `}`/语句错误地成为 if 体。
func (t *Catalog) isPrefixGuard(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	b := info.Body
	lastParen := -1
	for i := 0; i < len(b); {
		if !isIdentStartByte(b[i]) {
			i++
			continue
		}
		s := i
		for i < len(b) && isIdentChar(b[i]) {
			i++
		}
		switch b[s:i] {
		case "if", "for", "while", "switch":
		default:
			continue
		}
		j := i
		for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
			j++
		}
		if b[s:i] == "if" && strings.HasPrefix(b[j:], "constexpr") {
			j += len("constexpr")
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
				j++
			}
		}
		if j < len(b) && b[j] == '(' {
			lastParen = j
		}
	}
	if lastParen < 0 {
		return false
	}
	depth := 0
	end := -1
	for k := lastParen; k < len(b); k++ {
		switch b[k] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				end = k + 1
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return false
	}
	rest := strings.TrimSpace(b[end:])
	if rest == "" {
		return true
	}
	// 占位符形态（如 `AUI_NULLSAFE(s)` → `if(...)_tmp`）：展开体在条件头之后
	// 只留一个标识符，调用点继续补表达式（`AUI_NULLSAFE(x)->f()`）。这类宏
	// 改写为 `if (args)` 后语义正确，也按前缀守卫处理。
	return isIdentStartByte(rest[0]) && allIdentChars(rest)
}

// allIdentChars 判断 s 从第二个字符起是否全部为标识符字符。
func allIdentChars(s string) bool {
	for i := 1; i < len(s); i++ {
		if !isIdentChar(s[i]) {
			return false
		}
	}
	return true
}

// isTypeMacro 判定函数式宏展开后是否为类型（返回类型宏，如
// BOOST_ASIO_INITFN_AUTO_RESULT_TYPE → ... → typename async_result<...>::return_type）。
// expandsToIf 判定函数式宏的展开体是否以 `if` 语句开头（守卫宏）。
func (t *Catalog) expandsToIf(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	b := strings.TrimSpace(info.Body)
	if !strings.HasPrefix(b, "if") {
		return false
	}
	return len(b) == 2 || !isIdentChar(b[2])
}

func (t *Catalog) isTypeMacro(name string) bool {
	return t.typeMacroBody(name, make(map[string]bool))
}

func (t *Catalog) typeMacroBody(name string, visiting map[string]bool) bool {
	if visiting[name] {
		return false
	}
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	visiting[name] = true
	defer delete(visiting, name)
	b := strings.TrimSpace(info.Body)
	for _, p := range []string{"typename", "decltype", "declval", "auto", "struct ", "class ", "enum ", "union "} {
		if strings.HasPrefix(b, p) {
			return true
		}
	}
	// 限定名/模板名/const 限定的类型表达式（`std::vector<T>`、`T::type`、
	// `const T`）：首 token 后紧跟 `::` 或 `<`，或首 token 本身是限定词。
	if typeExpressionHead(b) {
		return true
	}
	// 展开体是另一个宏调用：递归到其展开体。
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	first := b[s:i]
	if first != "" && t.fn[first] {
		j := i
		for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
			j++
		}
		if j < len(b) && b[j] == '(' {
			return t.typeMacroBody(first, visiting)
		}
	}
	return false
}

// typeExpressionHead 判断展开体是否以「类型表达式」开头：
// 限定名（`std::...`）、模板名（`Type<...>`）、const/volatile 限定，
// 或类型限定词。仅看首 token 及其后的 `::`/`<`，避免把普通函数调用
// （`foo(...)`）误判为类型宏。
func typeExpressionHead(b string) bool {
	if strings.HasPrefix(b, "::") {
		return true
	}
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	if i == s {
		return false
	}
	first := b[s:i]
	switch first {
	case "const", "volatile", "signed", "unsigned", "long", "short",
		"typename", "decltype", "auto", "mutable":
		return true
	}
	j := i
	for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
		j++
	}
	if j < len(b) && b[j] == '<' {
		return true
	}
	return j+1 < len(b) && b[j] == ':' && b[j+1] == ':'
}

// isPasteMacro 判定函数式宏是否为「名字拼接宏」（展开体含 ##）。
// 这类宏用于生成带前缀/后缀的标识符，等长置换时保留内层标识符即可。
func (t *Catalog) isPasteMacro(name string) bool {
	info, ok := t.info[name]
	return ok && info.Kind == MacroFunction && strings.Contains(info.Body, "##")
}

// isDefaultValueMacro 判定函数式宏是否为「默认实参宏」（展开体以 = 开头）。
func (t *Catalog) isDefaultValueMacro(name string) bool {
	info, ok := t.info[name]
	if !ok || info.Kind != MacroFunction {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(info.Body), "=")
}

// isSimpleIdentifier 判断文本是否为单个合法标识符。
func isSimpleIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !ok && !(i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// isDeclLike 判定函数式宏的展开体是否为声明（而非语句/表达式），
// 用于决定带分号的独立宏调用是否可置空。按宏体传递解析。
func (t *Catalog) isDeclLike(name string) bool {
	return t.declLike(name, make(map[string]bool))
}

func (t *Catalog) declLike(name string, visiting map[string]bool) bool {
	if v, ok := t.declMemo[name]; ok {
		return v
	}
	if visiting[name] {
		return false
	}
	info, ok := t.info[name]
	if !ok {
		return false
	}
	visiting[name] = true
	v := declLikeBody(info.Body, t, visiting)
	delete(visiting, name)
	t.declMemo[name] = v
	return v
}

// declBodyKeywords 是展开体**前导**出现即说明其为声明的关键字。
// 只看前导 token：语句宏体（表达式）即使内部出现 const 等词也不应误判。
var declBodyKeywords = map[string]bool{
	"struct": true, "class": true, "union": true, "enum": true,
	"typedef": true, "using": true, "template": true, "namespace": true,
	"friend": true, "static": true, "const": true, "constexpr": true,
	"extern": true,
	// 编译期断言宏（`#define template_compile_assert(c,n) static_assert(c,#n)`）
	// 是类作用域合法的声明式语句。
	"static_assert": true, "_Static_assert": true,
	// 展开体以类型关键字开头的声明（如 STRINGPIECE_BINARY_PREDICATE →
	// `bool operator<(...) const { ... }`）。按声明式宏整行置空，避免
	// 未展开的宏调用在类体内成为语法错误。
	"void": true, "bool": true, "char": true, "short": true, "int": true,
	"long": true, "float": true, "double": true, "signed": true, "unsigned": true,
	"auto": true, "size_t": true, "ssize_t": true, "wchar_t": true,
	// 访问说明符只可能出现在类声明体内（DISABLE_COPY_AND_ASSIGN 等）。
	"private": true, "public": true, "protected": true,
}

// declLikeBody 判定宏展开体是否以声明开头；展开体若是另一个宏调用则递归判定。
func declLikeBody(body string, t *Catalog, visiting map[string]bool) bool {
	b := strings.TrimSpace(body)
	// 前导标准属性（`[[nodiscard]] int f();`）无语义，剥掉后按剩余声明判定。
	for strings.HasPrefix(b, "[[") {
		j := strings.Index(b, "]]")
		if j < 0 {
			break
		}
		b = strings.TrimSpace(b[j+2:])
	}
	if b == "" {
		return false
	}
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s := i
	for i < len(b) && isIdentChar(b[i]) {
		i++
	}
	if i == s {
		return false
	}
	tok := b[s:i]
	if declBodyKeywords[tok] {
		return true
	}
	// 展开体定义运算符成员（`BCHAIN_OPERATOR(op)` →
	// `_bchain<T> operator op (T) const { ... }`）：首个 token 是返回类型，
	// 但体内 ` operator ` 表明这是声明式宏，调用行整行置空。
	if strings.Contains(b, " operator ") || strings.HasPrefix(b, "operator ") {
		return true
	}
	// 形如 `TypeName(args); ...`：展开体是构造器/成员函数声明
	// （如 DISABLE_COPY_AND_ASSIGN → `TypeName(const TypeName&); void operator=(...)`）。
	// 首个 token 后紧跟 `(` 且体内含顶层 `;`，与表达式语句宏（do/if/assert）区分。
	if i < len(b) && b[i] == '(' && hasTopLevelSemicolon(b) {
		return true
	}
	// 展开体是另一个宏调用：递归到其展开体。
	if t.fn[tok] {
		j := i
		for j < len(b) && (b[j] == ' ' || b[j] == '\t') {
			j++
		}
		if j < len(b) && b[j] == '(' {
			return t.declLike(tok, visiting)
		}
	}
	return false
}

// hasTopLevelSemicolon 判断文本是否含括号/花括号/方括号深度为 0 的 `;`。
func hasTopLevelSemicolon(s string) bool {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

// blankAttributeObjectMacros 置空已知「空展开/纯属性」对象式宏的全部出现。
// 跳过预处理指令行（避免破坏 #define 宏体）。
var builtinTypeWords = map[string]bool{
	"void": true, "bool": true, "char": true, "short": true, "int": true,
	"long": true, "float": true, "double": true, "signed": true, "unsigned": true,
	"wchar_t": true, "char8_t": true, "char16_t": true, "char32_t": true,
	"size_t": true, "ssize_t": true, "auto": true,
}

// declQualifierWords 是函数声明前的限定符关键字。
var declQualifierWords = map[string]bool{
	"static": true, "inline": true, "virtual": true, "constexpr": true,
	"explicit": true, "friend": true, "extern": true, "consteval": true,
	"constinit": true,
}

// blankLeadingObjectMacros 置空行首连续的对象式宏，前提是其后紧跟
// 内置类型关键字或 `X::` 限定类型（说明这些宏是可见性/属性注解）。
//
// 例：`GTEST_NO_INLINE_ GTEST_NO_TAIL_CALL_ std::string` → 两个宏置空。
