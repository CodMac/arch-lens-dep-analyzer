package extractor

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
)

func (ac *actionCtx) handleNew(node coreast.Node) {
	t := node.ChildByFieldName("type")
	if t == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, t, model.Create)
	ac.add(model.Create, source, target, t, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(t, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "new_expression",
	})
	// new Foo(...) 的构造器调用：仅当存在真实构造器元素时才产 CALL。
	if args := node.ChildByFieldName("arguments"); args != nil {
		if target != nil {
			if ctor := ac.constructorOf(target, args.NamedChildCount()); ctor != nil {
				ac.add(model.Call, source, ctor, node, map[string]interface{}{
					constants.RelRawText: target.Name,
					constants.RelAstKind: "new_expression",
				})
			}
		}
	}
}

// constructorOf 解析与实参个数匹配的构造器元素。
// 仅 Class/Struct 有构造器语义；无显式构造器（隐式构造器 / typedef）返回 nil，
// 避免产指向不存在元素的 CALL（悬空）或 CALL→TYPE。
func (ac *actionCtx) constructorOf(t *model.CodeElement, argc int) *model.CodeElement {
	if t == nil || (t.Kind != model.Class && t.Kind != model.Struct) {
		return nil
	}
	qn := helper.BuildQN(t.QualifiedName, t.Name)
	entries, ok := ac.gc.FindOverloadCandidates(qn)
	if !ok {
		return nil
	}
	// 仅保留与类型定义同文件的构造器：跨文件同名类型（不同 TU 各自定义 Widget）
	// 的构造器 QN 相同，不过滤会把 new Widget() 错配到另一文件的构造器。
	sameFile := make([]*core.DefinitionEntry, 0, len(entries))
	for _, e := range entries {
		if e.Element != nil && e.Element.Path == t.Path {
			sameFile = append(sameFile, e)
		}
	}
	if e := pickConstructorOverload(sameFile, argc); e != nil {
		return e.Element
	}
	return nil
}

// pickConstructorOverload 按实参个数挑选构造器（定义优先，其次声明）。
// 尾部默认形参：形参个数 ≥ 实参个数仍为候选（元数据不保留 `= default`），
// 优先精确个数，其次取形参最少的多形参候选。
func pickConstructorOverload(entries []*core.DefinitionEntry, argc int) *core.DefinitionEntry {
	var exact, tail *core.DefinitionEntry
	tailParams := 0
	for _, e := range entries {
		params, _ := e.Element.Extra.Mores[constants.FunctionParameters].([]string)
		n := len(params)
		if n == argc {
			if e.Element.Kind != model.MethodDecl {
				return e
			}
			if exact == nil {
				exact = e
			}
			continue
		}
		if n > argc {
			better := tail == nil || n < tailParams ||
				(n == tailParams && e.Element.Kind != model.MethodDecl && tail.Element.Kind == model.MethodDecl)
			if better {
				tail = e
				tailParams = n
			}
		}
	}
	if exact != nil {
		return exact
	}
	if tail != nil {
		return tail
	}
	// 无参数信息：定义优先，否则首个。
	for _, e := range entries {
		if e.Element.Kind != model.MethodDecl {
			return e
		}
	}
	if len(entries) > 0 {
		return entries[0]
	}
	return nil
}

// handleCast 处理强转。
func (ac *actionCtx) handleCast(node coreast.Node) {
	t := node.ChildByFieldName("type")
	if t == nil {
		return
	}
	source := ac.sourceOf(node)
	if source == nil {
		return
	}
	target := ac.resolver.ResolveAction(ac.gc, ac.fCtx, t, model.Cast)
	// (void)x 是抑制未使用告警的惯用法，不是真实类型依赖。
	if target != nil && target.QualifiedName == "void" {
		return
	}
	ac.add(model.Cast, source, target, t, map[string]interface{}{
		constants.RelRawText: helper.GetNodeContent(t, *ac.fCtx.SourceBytes()),
		constants.RelAstKind: "cast_expression",
	})
}

// handleAssign 处理赋值表达式。
