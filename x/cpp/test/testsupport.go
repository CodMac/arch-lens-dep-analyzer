// Package testsupport 提供 C/C++ 测试共用的流水线搭建、testdata 定位与断言辅助。
// 仅可被 x/cpp/test 及其子包导入。
package testsupport

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/engine"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	_ "github.com/CodMac/arch-lens-dep-analyzer/x/cpp" // 注册 C/C++ 实现
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
)

// TestDataDir 指向测试样例目录。
var TestDataDir = ""

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			panic("go.mod not found above testsupport")
		}
		dir = parent
	}
}

func init() {
	TestDataDir = filepath.Join(repoRoot(), "x", "cpp", "testdata")
}

// RepoRoot 返回仓库根目录的绝对路径。
func RepoRoot() string { return repoRoot() }

// absRoot 将测试传入的 root（相对仓库根或绝对）规范为绝对路径。
func AbsRoot(root string) string {
	if filepath.IsAbs(root) {
		return root
	}
	return filepath.Join(repoRoot(), root)
}

// ParserFactory 返回可创建 parser 的工厂闭包（供 engine 调度器使用）。
func ParserFactory(impl *core.LanguageImpl) func() (core.Parser, error) {
	return func() (core.Parser, error) {
		return impl.Parser.NewParser(), nil
	}
}

// CppImpl 获取已注册的 C++ 语言实现。
func CppImpl(t *testing.T) *core.LanguageImpl {
	t.Helper()
	impl, err := core.Get(core.LangCPP)
	if err != nil {
		t.Fatalf("get cpp impl: %v", err)
	}
	return impl
}

// ResolvePaths 将 testdata 子目录下的指定扩展名文件拼为绝对路径列表。
func ResolvePaths(t *testing.T, dir string, exts ...string) []string {
	t.Helper()
	if len(exts) == 0 {
		exts = []string{"*.c", "*.h", "*.cpp", "*.hpp", "*.cc", "*.cxx"}
	}
	var files []string
	for _, ext := range exts {
		matches, err := filepath.Glob(filepath.Join(TestDataDir, dir, ext))
		if err != nil {
			t.Fatalf("glob %s: %v", ext, err)
		}
		files = append(files, matches...)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatalf("no testdata files matched in %s", dir)
	}
	return files
}

// ResolveTree 递归收集 testdata 子目录下指定扩展名的源文件。
// 用于包含嵌套子目录的样例组（如 extractor/cpp/structural/nested/）。
func ResolveTree(t *testing.T, dir string, exts ...string) []string {
	t.Helper()
	if len(exts) == 0 {
		exts = []string{".c", ".h", ".cpp", ".hpp", ".cc", ".cxx"}
	}
	want := make(map[string]bool, len(exts))
	for _, e := range exts {
		want[e] = true
	}
	var files []string
	err := filepath.Walk(filepath.Join(TestDataDir, dir), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !want[filepath.Ext(path)] {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatalf("no testdata files matched in %s", dir)
	}
	return files
}

// RunPipeline 跑完整五阶段流水线。
func RunPipeline(t *testing.T, root string, paths []string, level core.FilterLevel) *engine.EngineContext {
	t.Helper()
	impl := CppImpl(t)
	ec, err := engine.RunDefault(engine.Config{
		Language:    core.LangCPP,
		RootPath:    AbsRoot(root),
		FilePaths:   paths,
		Concurrency: 4,
		FilterLevel: level,
	}, ParserFactory(impl))
	if err != nil {
		t.Fatalf("run pipeline: %v", err)
	}
	return ec
}

// runCollect 并行执行 Collect 阶段，将文件注册进 GlobalContext。
func runCollect(t *testing.T, impl *core.LanguageImpl, gc core.GlobalContext, root string, paths []string) {
	t.Helper()
	sched := engine.NewScheduler(4, ParserFactory(impl))
	absRootPath := AbsRoot(root)

	// 与引擎 CollectorStage 一致：解析前完成可选预扫（跨文件宏表等）。
	var prep core.ParsePreparation
	if preparer, ok := impl.Parser.(core.ParsePreparer); ok {
		p, err := preparer.Prepare(absRootPath, paths)
		if err != nil {
			t.Fatalf("prepare stage: %v", err)
		}
		prep = p
	}

	err := sched.Run(paths, func(path string, p core.Parser) error {
		if prep != nil {
			if consumer, ok := p.(core.ParsePreparationConsumer); ok {
				consumer.SetParsePreparation(prep)
			}
		}
		src, err := p.ParseFile(path)
		if err != nil {
			return err
		}
		fc, err := impl.Collector.CollectDefinitions(src)
		if err != nil {
			return err
		}
		relPath, err := filepath.Rel(absRootPath, path)
		if err != nil {
			return err
		}
		// 与 engine.normalizeFilePath 保持一致：文件上下文与 File 元素统一用相对路径。
		slashRel := filepath.ToSlash(relPath)
		fc.SetFilePath(slashRel)
		for _, def := range fc.Definitions() {
			el := def.Element
			if el == nil {
				continue
			}
			if el.Kind == model.File {
				el.QualifiedName = slashRel
			}
			el.Path = slashRel
			if el.Location != nil {
				el.Location.FilePath = slashRel
			}
		}
		gc.RegisterFileContext(fc)
		return nil
	})
	if err != nil {
		t.Fatalf("collect stage: %v", err)
	}
}

// RunExtraction 跑"解析 -> Collect -> Bind -> Extract"四步，
// 返回可断言的 GlobalContext 与关系（不含 Linker 的 Contain 与 NoiseFilter 过滤）。
func RunExtraction(t *testing.T, root string, paths []string) (core.GlobalContext, []*model.DependencyRelation) {
	t.Helper()
	impl := CppImpl(t)

	ec, err := engine.NewContext(engine.Config{
		Language:    core.LangCPP,
		RootPath:    root,
		FilePaths:   paths,
		Concurrency: 4,
		FilterLevel: core.LevelRaw,
	})
	if err != nil {
		t.Fatalf("create context: %v", err)
	}

	runCollect(t, impl, ec.GC, root, paths)

	if err := impl.Binder.BindSymbols(ec.GC); err != nil {
		t.Fatalf("bind stage: %v", err)
	}

	sched := engine.NewScheduler(4, ParserFactory(impl))
	absRootPath := AbsRoot(root)
	var mu sync.Mutex
	err = sched.Run(paths, func(path string, _ core.Parser) error {
		relPath, err := filepath.Rel(absRootPath, path)
		if err != nil {
			return err
		}
		rels, err := impl.Extractor.Extract(filepath.ToSlash(relPath), ec.GC)
		if err != nil {
			return err
		}
		mu.Lock()
		ec.Relations = append(ec.Relations, rels...)
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatalf("extract stage: %v", err)
	}

	return ec.GC, ec.Relations
}

// RunCollection 只跑"解析 -> Collect"两步，返回含全部定义（未 Bind）的 GlobalContext。
func RunCollection(t *testing.T, root string, paths []string) core.GlobalContext {
	t.Helper()
	impl := CppImpl(t)
	gc := impl.NewGlobalContext(impl.SymbolResolver, impl.SymbolBuilder)
	runCollect(t, impl, gc, root, paths)
	return gc
}

// dirPaths 递归收集测试用例目录下的源文件，并以该目录作为分析根。
func dirPaths(t *testing.T, dir string) (root string, paths []string) {
	t.Helper()
	paths = ResolveTree(t, dir)
	return filepath.Dir(paths[0]), paths
}

// RunCollectionDir 以 testdata 用例目录为根跑"解析 -> Collect"。
func RunCollectionDir(t *testing.T, dir string) core.GlobalContext {
	t.Helper()
	root, paths := dirPaths(t, dir)
	return RunCollection(t, root, paths)
}

// RunExtractionDir 以 testdata 用例目录为根跑"解析 -> Collect -> Bind -> Extract"。
func RunExtractionDir(t *testing.T, dir string) (core.GlobalContext, []*model.DependencyRelation) {
	t.Helper()
	root, paths := dirPaths(t, dir)
	return RunExtraction(t, root, paths)
}

// FindDef 按 QN 在全局上下文中查找定义，找不到则 fatal。
func FindDef(t *testing.T, gc core.GlobalContext, qn string) *model.CodeElement {
	t.Helper()
	entry, ok := gc.FindByQualifiedName(qn)
	if !ok {
		t.Fatalf("definition not found: %s", qn)
	}
	return entry.Element
}

// DefExists 判断某 QN 的定义是否存在。
func DefExists(gc core.GlobalContext, qn string) bool {
	_, ok := gc.FindByQualifiedName(qn)
	return ok
}

// RelFilter 按类型过滤关系列表。
func RelFilter(rels []*model.DependencyRelation, typ model.DependencyType) []*model.DependencyRelation {
	var out []*model.DependencyRelation
	for _, r := range rels {
		if r.Type == typ {
			out = append(out, r)
		}
	}
	return out
}

// FindRel 在关系中查找满足谓词的第一条，找不到则 fatal。
func FindRel(t *testing.T, rels []*model.DependencyRelation, pred func(*model.DependencyRelation) bool) *model.DependencyRelation {
	t.Helper()
	for _, r := range rels {
		if pred(r) {
			return r
		}
	}
	t.Fatalf("no relation matched predicate")
	return nil
}

// HasRel 判断是否存在满足谓词的关系。
func HasRel(rels []*model.DependencyRelation, pred func(*model.DependencyRelation) bool) bool {
	for _, r := range rels {
		if pred(r) {
			return true
		}
	}
	return false
}

// PrintCodeElements 打印全部定义（调试用）。
func PrintCodeElements(t *testing.T, gc core.GlobalContext) {
	t.Helper()
	for _, def := range gc.Definitions() {
		el := def.Element
		t.Logf("  [%s] %s (parent=%s)", el.Kind, el.QualifiedName, def.ParentQN)
	}
}

// PrintRelations 打印全部关系（调试用）。
func PrintRelations(t *testing.T, rels []*model.DependencyRelation) {
	t.Helper()
	for _, r := range rels {
		if r == nil {
			continue
		}
		src, tgt := "?", "?"
		if r.Source != nil {
			src = r.Source.QualifiedName
		}
		if r.Target != nil {
			tgt = r.Target.QualifiedName
		}
		t.Logf("  [%s] %s -> %s", r.Type, src, tgt)
	}
}

// AssertDef 断言某 QN 的定义存在且 kind 匹配（wantKind 传空串则只校验存在）。
func AssertDef(t *testing.T, gc core.GlobalContext, qn string, wantKind model.ElementKind) *model.CodeElement {
	t.Helper()
	entry, ok := gc.FindByQualifiedName(qn)
	if !ok {
		t.Errorf("definition not found: %s", qn)
		return nil
	}
	if wantKind != "" && entry.Element.Kind != wantKind {
		t.Errorf("%s kind = %s, want %s", qn, entry.Element.Kind, wantKind)
	}
	return entry.Element
}

// AssertNoDef 断言某 QN 的定义不存在。
func AssertNoDef(t *testing.T, gc core.GlobalContext, qn string) {
	t.Helper()
	if _, ok := gc.FindByQualifiedName(qn); ok {
		t.Errorf("definition should NOT exist: %s", qn)
	}
}

// AssertMores 断言某 QN 元素的 Mores 键值（want 传 nil 表示仅断言键存在）。
func AssertMores(t *testing.T, gc core.GlobalContext, qn, key string, want interface{}) {
	t.Helper()
	elem := AssertDef(t, gc, qn, "")
	if elem == nil {
		return
	}
	got, ok := elem.GetMores()[key]
	if !ok {
		t.Errorf("%s Mores[%s] missing", qn, key)
		return
	}
	if want != nil && !moresEqual(got, want) {
		t.Errorf("%s Mores[%s] = %v (%T), want %v (%T)", qn, key, got, got, want, want)
	}
}

func moresEqual(got, want interface{}) bool {
	switch w := want.(type) {
	case []string:
		g, ok := got.([]string)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range g {
			if g[i] != w[i] {
				return false
			}
		}
		return true
	case string:
		g, ok := got.(string)
		return ok && g == w
	case bool:
		g, ok := got.(bool)
		return ok && g == w
	case int:
		g, ok := got.(int)
		return ok && g == w
	}
	return got == want
}

// ChildrenOf 返回某父 QN 下的全部子定义。
func ChildrenOf(t *testing.T, gc core.GlobalContext, parentQN string) []*model.CodeElement {
	t.Helper()
	var out []*model.CodeElement
	for _, def := range gc.Definitions() {
		if def.ParentQN == parentQN {
			out = append(out, def.Element)
		}
	}
	return out
}

// AssertDisplayFields 断言元素展示层三字段。
func AssertDisplayFields(t *testing.T, gc core.GlobalContext, qn, wantNS, wantEnc, wantType string) {
	t.Helper()
	elem := FindDef(t, gc, qn)
	if elem.NamespaceQN != wantNS {
		t.Errorf("%s NamespaceQN = %q, want %q", qn, elem.NamespaceQN, wantNS)
	}
	if elem.EnclosingQN != wantEnc {
		t.Errorf("%s EnclosingQN = %q, want %q", qn, elem.EnclosingQN, wantEnc)
	}
	if elem.TypeQN != wantType {
		t.Errorf("%s TypeQN = %q, want %q", qn, elem.TypeQN, wantType)
	}
	// cpp.namespace 与 NamespaceQN 同源：最近外层 namespace，而非直接父容器。
	if got, _ := elem.GetMores()[constants.NamespaceName].(string); got != wantNS {
		t.Errorf("%s Mores[%s] = %q, want %q", qn, constants.NamespaceName, got, wantNS)
	}
}

// =============================================================================
// 共享断言与收集辅助：供 base / C / C++ 三组测试文件复用。
// =============================================================================

// coreGlobalContext 是 core.GlobalContext 的别名（测试辅助签名用）。
type coreGlobalContext = core.GlobalContext

// collectC 收集指定 C 场景目录下的全部 .c/.h 文件。
func CollectC(t *testing.T, group string) core.GlobalContext {
	t.Helper()
	paths := ResolvePaths(t, "collector/c/"+group, "*.c", "*.h")
	return RunCollection(t, "x/cpp/testdata", paths)
}

// collectCpp 收集指定 C++ 场景目录（含嵌套子目录）下的全部源文件。
func CollectCpp(t *testing.T, group string) core.GlobalContext {
	t.Helper()
	paths := ResolveTree(t, "collector/cpp/"+group, ".c", ".h", ".cpp", ".hpp")
	return RunCollection(t, "x/cpp/testdata", paths)
}

// writeSourceToTemp 将源码写入 t.TempDir() 并返回 (根目录, 源文件绝对路径)。
// 用于不应进入 e2e 全量扫描、因而不污染 baseline.golden 的回归样例。
func WriteSourceToTemp(t *testing.T, filename, content string) (string, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, filename)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write temp source %s: %v", filename, err)
	}
	return root, path
}

// AssertMods 断言元素携带指定修饰符（如 static/inline/extern）。
func AssertMods(t *testing.T, gc core.GlobalContext, qn, mod string) {
	t.Helper()
	elem := AssertDef(t, gc, qn, "")
	if elem == nil {
		return
	}
	if elem.Extra == nil || !ContainsStr(elem.Extra.Modifiers, mod) {
		var got []string
		if elem.Extra != nil {
			got = elem.Extra.Modifiers
		}
		t.Errorf("%s modifiers = %v, want contains %q", qn, got, mod)
	}
}

// AssertNoMores 断言元素不带指定 Mores 键（或值为 false 视为未标记）。
func AssertNoMores(t *testing.T, gc core.GlobalContext, qn, key string) {
	t.Helper()
	elem := AssertDef(t, gc, qn, "")
	if elem == nil {
		return
	}
	if v, ok := elem.GetMores()[key]; ok {
		if b, isBool := v.(bool); isBool && !b {
			return
		}
		t.Errorf("%s Mores[%s] should be absent, got %v", qn, key, v)
	}
}

// AssertNoKind 断言指定 kind 下不存在该 QN 的元素。
func AssertNoKind(t *testing.T, gc core.GlobalContext, qn string, kind model.ElementKind) {
	t.Helper()
	for _, def := range gc.Definitions() {
		if def.Element.QualifiedName == qn && def.Element.Kind == kind {
			t.Errorf("%s should NOT exist as kind %s", qn, kind)
			return
		}
	}
}

// AssertFieldsOf 断言某承载实体的字段名集合完全匹配（排序后比较）。
func AssertFieldsOf(t *testing.T, gc core.GlobalContext, parentQN string, want []string) {
	t.Helper()
	var got []string
	for _, def := range gc.Definitions() {
		if def.ParentQN == parentQN && def.Element.Kind == model.Field {
			got = append(got, def.Element.Name)
		}
	}
	sort.Strings(got)
	sortedWant := append([]string(nil), want...)
	sort.Strings(sortedWant)
	if !moresEqual(got, sortedWant) {
		t.Errorf("%s fields = %v, want %v", parentQN, got, sortedWant)
	}
}

// AssertSignature 断言函数元素的参数签名 Mores（类型 + 参数名列表）。
func AssertSignature(t *testing.T, gc core.GlobalContext, qn string, want []string) {
	t.Helper()
	AssertMores(t, gc, qn, constants.FunctionParameters, want)
}

// assertElemInFile 在指定文件上下文中按 QN + kind 查找元素（声明/定义共存时按 kind 区分）。
func AssertElemInFile(t *testing.T, gc core.GlobalContext, filePath, qn string, kind model.ElementKind) *model.CodeElement {
	t.Helper()
	fc, ok := gc.FileContext(filePath)
	if !ok {
		t.Fatalf("file context not found: %s", filePath)
	}
	for _, def := range fc.Definitions() {
		if def.Element.QualifiedName == qn && def.Element.Kind == kind {
			return def.Element
		}
	}
	return nil
}

// AssertMoresInFile 断言指定文件上下文中某元素的 Mores。
func AssertMoresInFile(t *testing.T, gc core.GlobalContext, filePath, qn string, kind model.ElementKind, key string, want interface{}) {
	t.Helper()
	elem := AssertElemInFile(t, gc, filePath, qn, kind)
	if elem == nil {
		t.Errorf("%s (kind=%s) not found in %s", qn, kind, filePath)
		return
	}
	got, exists := elem.GetMores()[key]
	if !exists {
		t.Errorf("%s Mores[%s] missing in %s", qn, key, filePath)
		return
	}
	if want != nil && !moresEqual(got, want) {
		t.Errorf("%s Mores[%s] = %v, want %v", qn, key, got, want)
	}
}

// findDefInFile 在指定文件上下文中按 QN + kind 查找定义（同文件声明/定义共存时按 kind 区分）。
func findDefInFile(gc coreGlobalContext, filePath, qn string, kind model.ElementKind) *model.CodeElement {
	fc, ok := gc.FileContext(filePath)
	if !ok {
		return nil
	}
	for _, def := range fc.Definitions() {
		if def.Element.QualifiedName == qn && (kind == "" || def.Element.Kind == kind) {
			return def.Element
		}
	}
	return nil
}

// assertDeclInFile 在指定文件上下文中断言声明元素存在。
func AssertDeclInFile(t *testing.T, gc coreGlobalContext, filePath, qn string, wantKind model.ElementKind) {
	t.Helper()
	if findDefInFile(gc, filePath, qn, wantKind) == nil {
		t.Errorf("%s declaration (kind=%s) not found in %s", qn, wantKind, filePath)
	}
}

// assertDeclMores 在指定文件上下文中断言声明元素的 Mores。
func AssertDeclMores(t *testing.T, gc coreGlobalContext, filePath, qn, key string, want interface{}) {
	t.Helper()
	elem := findDefInFile(gc, filePath, qn, model.MethodDecl)
	if elem == nil {
		t.Errorf("declaration not found in %s: %s", filePath, qn)
		return
	}
	got, exists := elem.GetMores()[key]
	if !exists {
		t.Errorf("%s Mores[%s] missing", qn, key)
		return
	}
	if !moresEqual(got, want) {
		t.Errorf("%s Mores[%s] = %v, want %v", qn, key, got, want)
	}
}

func IsTrue(v interface{}) bool {
	b, _ := v.(bool)
	return b
}

func ContainsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Entry 构造一个最小 DefinitionEntry（测试索引/上下文用）。
func Entry(qn, name, path string, kind model.ElementKind, decl bool) *core.DefinitionEntry {
	elem := &model.CodeElement{QualifiedName: qn, Name: name, Kind: kind, Path: path}
	if decl {
		elem.GetMores()[constants.IsDeclaration] = true
	}
	return &core.DefinitionEntry{Element: elem}
}

// ReadString 读取 testdata 下的文本文件（rel 相对 x/cpp/testdata）。
// 换行统一归一化为 LF：分析器读取源码后同样归一化，测试期望值必须与之一致，
// 否则 Windows(CRLF)/Linux(LF) 检出会在字符串比较处产生假失败。
func ReadString(t *testing.T, rel string) string {
	t.Helper()
	return string(ReadBytes(t, rel))
}

// ReadBytes 读取 testdata 下的文本文件（rel 相对 x/cpp/testdata），并归一化换行。
// 当前用例均为文本（源码/JSON），CRLF→LF 不改变语义；二进制用例不在本 helper 范围。
func ReadBytes(t *testing.T, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(TestDataDir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read testdata %s: %v", rel, err)
	}
	return core.NormalizeEOL(data)
}
