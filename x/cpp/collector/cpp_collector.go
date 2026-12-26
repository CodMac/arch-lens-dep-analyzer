// Package collector 实现 C/C++ 语言 core.Collector 接口：
// 将单个源文件解析为 FileContext（含全部代码元素定义与索引）。
//
// C/C++ 与 Java 的关键差异：
//   - QN 分隔符为 ::（namespace/类/方法层级）
//   - 声明与定义分离（FUNCTION_DECL/METHOD_DECL 与 FUNCTION/METHOD 成对）
//   - 条件编译在 Parser 层做「投影」：未选中分支按字节置空格（等长），
//     AST 中只保留一条语法完整的分支；条件标签由投影区间回填 cpp.condition
//   - 匿名 struct 不产独立元素，字段挂承载实体
package collector

import (
	"strings"
	"sync"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/helper"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// maxASTDepth 是 AST 遍历的架构级深度上限。语法树深度由源码嵌套决定，
// 正常代码远低于该值；超限说明遇到了异常/畸形树，直接停止下钻以避免栈溢出。
const maxASTDepth = 512

// Collector 实现 core.Collector。
type Collector struct {
	resolver core.SymbolResolver

	// condRegions 条件编译分支区间：文件路径 -> 被选中的分支区间（按 Start 升序）。
	// 由 Parser 的预处理投影产出：AST 中已不存在 preproc_ifdef 节点，
	// 条件标签只能从投影结果回填。引擎按文件并行调用 CollectDefinitions，故需加锁。
	mu          sync.Mutex
	condRegions map[string][]preproc.Region
	// deadRegions #if 0 死区区间：文件路径 -> 死区（按 Start 升序）。
	// 原始树保留死区代码，需据此跳过其元素。
	deadRegions map[string][]preproc.Region
}

// New 创建 C/C++ Collector。
func New(resolver core.SymbolResolver) *Collector {
	return &Collector{
		resolver:    resolver,
		condRegions: make(map[string][]preproc.Region),
		deadRegions: make(map[string][]preproc.Region),
	}
}

// NormalizeDefinitions 实现 core.PostCollectNormalizer。
//
// 单文件收集时，类外/跨文件定义 `int ns::f(...)` 的声明器限定名含 `::`，
// declarator.IsMethodContext 无法区分「namespace 限定」与「类限定」，一律暂判为
// Method/MethodDecl。全量定义可见后，若该函数的直接父级是 namespace
// （而非类型），则归正为 Function/FunctionDecl。
//
// 判定优先级：父级同时存在类型与同名 namespace 时按类型处理（保守，避免把
// 真正的类方法误判为自由函数）；父级未知时保持原 Kind。
func (c *Collector) NormalizeDefinitions(defs []*core.DefinitionEntry) {
	typeQNs := make(map[string]bool)
	nsQNs := make(map[string]bool)
	for _, d := range defs {
		switch d.Element.Kind {
		case model.Struct, model.Class, model.Enum:
			typeQNs[d.Element.QualifiedName] = true
		case model.Namespace:
			nsQNs[d.Element.QualifiedName] = true
		}
	}
	for _, d := range defs {
		elem := d.Element
		var want model.ElementKind
		switch elem.Kind {
		case model.Method:
			want = model.Function
		case model.MethodDecl:
			want = model.FunctionDecl
		default:
			continue
		}
		parent := d.ParentQN
		if parent == "" || typeQNs[parent] || !nsQNs[parent] {
			continue
		}
		elem.Kind = want
	}

	// 类外定义前缀补全：`Buffer::kCRLF` 定义在 `using namespace muduo::net;`
	// 之后，其真实 QN 是 `muduo::net::Buffer::kCRLF`。首段是裸名且不是已知
	// namespace/类型时，按全局唯一同名类型补全；同名类型有歧义则跳过。
	c.completeOutOfLinePrefixes(defs, typeQNs, nsQNs)
}

// completeOutOfLinePrefixes 把裸首段的类外定义 QN 补全为完整类型 QN，
// 并同步其子树（嵌套类型/成员）与展示层字段。
func (c *Collector) completeOutOfLinePrefixes(defs []*core.DefinitionEntry, typeQNs, nsQNs map[string]bool) {
	typeByShort := make(map[string]string)
	dupShort := make(map[string]bool)
	for _, d := range defs {
		e := d.Element
		switch e.Kind {
		case model.Struct, model.Class, model.Enum:
		default:
			continue
		}
		short := e.Name
		if short == "" {
			if parts := helper.SplitQN(e.QualifiedName); len(parts) > 0 {
				short = parts[len(parts)-1]
			}
		}
		if short == "" {
			continue
		}
		if q, ok := typeByShort[short]; ok && q != e.QualifiedName {
			dupShort[short] = true
		} else {
			typeByShort[short] = e.QualifiedName
		}
	}
	// 先确定「裸首段 -> 完整类型 QN」的补全映射。
	rewrite := make(map[string]string)
	for _, d := range defs {
		parent := d.ParentQN
		if parent == "" || strings.Contains(parent, helper.QNSep) {
			continue
		}
		if typeQNs[parent] || nsQNs[parent] || dupShort[parent] {
			continue
		}
		typeQN, ok := typeByShort[parent]
		if !ok || typeQN == parent {
			continue
		}
		rewrite[parent] = typeQN
	}
	if len(rewrite) == 0 {
		return
	}
	// 再按首段重写整棵子树（嵌套类型/成员/函数），保证父级链一致。
	for _, d := range defs {
		e := d.Element
		parts := helper.SplitQN(e.QualifiedName)
		if len(parts) < 2 {
			continue
		}
		full, ok := rewrite[parts[0]]
		if !ok {
			continue
		}
		e.QualifiedName = full + e.QualifiedName[len(parts[0]):]
		d.ParentQN = helper.PkgOf(e.QualifiedName)
		e.EnclosingQN = d.ParentQN
		e.NamespaceQN = helper.PkgOf(full)
		e.TypeQN = full
		e.GetMores()[constants.NamespaceName] = e.NamespaceQN
	}
}

// identified 描述一个待注册的元素及其声明器节点（QN 计算用）。
type identified struct {
	elem     *model.CodeElement
	declNode coreast.Node // 声明器节点（函数/变量/字段），可为 nil
	sig      string       // 函数参数签名 "(int,char*)"，非函数为空
	isDecl   bool         // 是否为「声明」（非定义）：声明与定义共享同一 QN，不参与重复计数
	relQN    string       // 类外定义的相对限定名（如 channel_operation::handler_work_base），可为空
	parentQN string       // 计算后的父级 QN（assignQN 填充）
}
