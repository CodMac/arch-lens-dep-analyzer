package symbol_resolver

// 本文件为 C++ 符号解析中两处「深递归/重入」缺陷修复的回归单元测试。
//
// 修复点 D：initializerNodeOf 由递归 DFS 改为迭代 DFS。JUCE 等库存在极深的
//   表达式树（超长链式初始值），递归实现会击穿 goroutine 栈导致进程崩溃。
//   本用例构造 50000 层嵌套括号初始化表达式，强制对整棵深树做完整遍历，
//   断言迭代实现能正常返回且不 panic / 不栈溢出。
//
// 修复点 E：deducePlaceholderType 增加重入守卫（placeholderPending）。自引用
//   初始化 `auto x = x;` 会让「推导初始化器类型 → 再次推导同一变量」无限递归。
//   守卫在推导中再次进入时直接返回 nil。本用例以 goroutine + 超时断言能返回。

import (
	"strings"
	"testing"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	cppast "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	cppctx "github.com/CodMac/arch-lens-dep-analyzer/x/cpp/context"
	sitter "github.com/tree-sitter/go-tree-sitter"
	treeSitterCpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
)

// parseCppForTest 用 tree-sitter cpp grammar 解析源码，返回根节点。
// 调用方须持有 tree 引用直到使用结束，避免底层树被 GC 回收。
func parseCppForTest(t *testing.T, src []byte) (*sitter.Tree, coreast.Node) {
	t.Helper()
	p := sitter.NewParser()
	if err := p.SetLanguage(sitter.NewLanguage(treeSitterCpp.Language())); err != nil {
		t.Fatalf("设置 tree-sitter 语言失败: %v", err)
	}
	tree := p.Parse(src, nil)
	if tree == nil || tree.RootNode() == nil {
		t.Fatalf("解析结果为空")
	}
	return tree, cppast.Wrap(tree.RootNode())
}

// TestInitializerNodeOfDeepChainIterative 覆盖修复点 D：
// 极深嵌套括号初始化表达式下，initializerNodeOf 的完整遍历（查找不存在的名字）
// 必须能迭代返回而不崩溃；查找存在的名字应返回非 nil 初始化器。
func TestInitializerNodeOfDeepChainIterative(t *testing.T) {
	const depth = 50000
	src := []byte("int v = " + strings.Repeat("(", depth) + "1" + strings.Repeat(")", depth) + ";\n")
	tree, root := parseCppForTest(t, src)
	defer tree.Close()

	if root.Kind() != "translation_unit" {
		t.Fatalf("根节点类型异常: %s", root.Kind())
	}
	if tree.RootNode().HasError() {
		t.Fatalf("深嵌套表达式解析不应产生语法错误")
	}

	// 查找存在的声明器：应返回其初始化器（深括号表达式）。
	if got := initializerNodeOf(root, "v", src); got == nil {
		t.Fatalf("应找到变量 v 的初始化器，实际为 nil")
	}

	// 查找不存在的名字：强制对整棵深树做完整迭代遍历。
	// 递归实现会在该深度击穿栈；迭代实现应正常返回 nil。
	var got coreast.Node
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("initializerNodeOf 深树遍历发生 panic（疑似栈溢出）: %v", r)
			}
		}()
		got = initializerNodeOf(root, "does_not_exist", src)
	}()
	if got != nil {
		t.Fatalf("查找不存在的名字应返回 nil，实际为 %v", got)
	}

	// nil 根节点应安全返回 nil。
	if got := initializerNodeOf(nil, "v", src); got != nil {
		t.Fatalf("nil 根节点应返回 nil，实际为 %v", got)
	}
}

// findInitDeclarator 返回根节点下首个 init_declarator 节点（测试辅助）。
func findInitDeclarator(t *testing.T, root coreast.Node) coreast.Node {
	t.Helper()
	stack := []coreast.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		if n.Kind() == "init_declarator" {
			return n
		}
		for i := n.NamedChildCount() - 1; i >= 0; i-- {
			stack = append(stack, n.NamedChild(i))
		}
	}
	t.Fatalf("未找到 init_declarator 节点")
	return nil
}

// TestDeducePlaceholderTypeSelfReferenceGuard 覆盖修复点 E：
// `auto x = x;` 的自引用初始化下，deducePlaceholderType 必须借助重入守卫
// 返回 nil，而不是无限递归。用 goroutine + 超时保证用例不会挂死。
func TestDeducePlaceholderTypeSelfReferenceGuard(t *testing.T) {
	src := []byte("auto x = x;\n")
	tree, root := parseCppForTest(t, src)
	defer tree.Close()

	initNode := findInitDeclarator(t, root)
	v := &model.CodeElement{
		Kind:          model.Variable,
		Name:          "x",
		QualifiedName: "x",
		Extra: &model.Extra{Mores: map[string]interface{}{
			constants.VariableTypeWithQN: "auto",
		}},
	}
	fc := cppctx.NewFileContext("recursion_guard_test.cpp", root, &src)
	fc.AddDefinition(&core.DefinitionEntry{Element: v, ParentQN: "", Node: initNode})

	r := &SymbolResolver{}
	gc := cppctx.NewGlobalContext(r, nil)
	gc.RegisterFileContext(fc)

	type result struct{ elem *model.CodeElement }
	done := make(chan result, 1)
	go func() {
		done <- result{elem: r.deducePlaceholderType(newResolveCtx(r, gc, fc), v)}
	}()

	select {
	case res := <-done:
		if res.elem != nil {
			t.Fatalf("自引用 `auto x = x;` 应因重入守卫返回 nil，实际为 %v", res.elem)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("deducePlaceholderType 自引用用例超时（疑似无限递归/未触发重入守卫）")
	}
}

// TestDeducePlaceholderTypeEarlyReturns 覆盖 deducePlaceholderType 的早返回分支：
// 空参数、文件内查不到定义、声明无初始化器时均应安全返回 nil，不触发推导。
func TestDeducePlaceholderTypeEarlyReturns(t *testing.T) {
	r := &SymbolResolver{}
	if got := r.deducePlaceholderType(newResolveCtx(r, nil, nil), nil); got != nil {
		t.Fatalf("nil 参数应返回 nil，实际为 %v", got)
	}
	src := []byte("auto x = x;\n")
	fc := cppctx.NewFileContext("recursion_guard_test.cpp", nil, &src)
	v := &model.CodeElement{Kind: model.Variable, Name: "x", QualifiedName: "x"}
	if got := r.deducePlaceholderType(newResolveCtx(r, nil, fc), v); got != nil {
		t.Fatalf("文件内无定义时应返回 nil，实际为 %v", got)
	}

	// 声明无初始化器（`int y;`）：initializerNodeOf 返回 nil，推导应返回 nil。
	noInitSrc := []byte("int y;\n")
	tree, root := parseCppForTest(t, noInitSrc)
	defer tree.Close()
	y := &model.CodeElement{
		Kind:          model.Variable,
		Name:          "y",
		QualifiedName: "y",
		Extra: &model.Extra{Mores: map[string]interface{}{
			constants.VariableTypeWithQN: "auto",
		}},
	}
	fc2 := cppctx.NewFileContext("recursion_guard_test.cpp", root, &noInitSrc)
	fc2.AddDefinition(&core.DefinitionEntry{Element: y, ParentQN: "", Node: root.NamedChild(0)})
	gc := cppctx.NewGlobalContext(r, nil)
	gc.RegisterFileContext(fc2)
	if got := r.deducePlaceholderType(newResolveCtx(r, gc, fc2), y); got != nil {
		t.Fatalf("无初始化器的声明应返回 nil，实际为 %v", got)
	}
}

// TestDeducePlaceholderTypePendingGuardShortCircuit 直接验证会话级重入守卫：
// 同一变量已在 in-flight 集合中时，再次进入应短路返回 nil，不触碰文件上下文。
func TestDeducePlaceholderTypePendingGuardShortCircuit(t *testing.T) {
	src := []byte("auto x = x;\n")
	v := &model.CodeElement{
		Kind:          model.Variable,
		Name:          "x",
		QualifiedName: "x",
		Extra: &model.Extra{Mores: map[string]interface{}{
			constants.VariableTypeWithQN: "auto",
		}},
	}
	fc := cppctx.NewFileContext("recursion_guard_test.cpp", nil, &src)

	r := &SymbolResolver{}
	rc := newResolveCtx(r, nil, fc)
	key := rc.key("auto", nil, v.QualifiedName)
	if !rc.enter(key) {
		t.Fatalf("首次进入会话守卫应成功")
	}

	// fc 已可正常使用，但守卫应在查定义之前短路返回 nil。
	if got := r.deducePlaceholderType(rc, v); got != nil {
		t.Fatalf("待推导中的变量再次进入应返回 nil，实际为 %v", got)
	}
}
