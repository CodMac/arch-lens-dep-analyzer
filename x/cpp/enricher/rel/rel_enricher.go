// Package rel 提供 C/C++ 依赖关系的元数据增强能力：
// 在 Extractor 产出关系骨架后，依据关系类型（Call/Assign/Cast/Use/...）
// 将语言特化属性写入 Relation 的 Mores，并统一清理私有临时字段。
//
// 与 Java 的 x/java/enricher/rel 对齐：Extractor 只负责确定 Source/Target/Location
// 与触发节点，元数据（raw_text / ast_kind / 类型专有键）由本包集中填充。
package rel

import (
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/constants"
)

// Meta 是 Extract 阶段向关系元数据增强器传递的轻量载荷。
//   - RawText：关系原始文本（通常取触发节点的源码片段）
//   - AstKind：记录到 Mores 的 AST 节点类型（可能不同于触发节点自身 Kind）
//   - Data：类型专有附加键（如赋值运算符、是否初始化）
type Meta struct {
	RawText string
	AstKind string
	Data    map[string]interface{}
}

// IEnricher 是单个关系类型的元数据增强契约。
type IEnricher interface {
	EnrichMetadata(rel *model.DependencyRelation)
}

// Enricher 按 DependencyType 分派到具体的关系增强器。
// 通用键（raw_text / ast_kind / Data）由 Enrich 统一写入，
// 类型增强器只补充需要额外推导的键。
type Enricher struct {
	enricherMap map[model.DependencyType]IEnricher
}

// New 创建关系元数据增强器。
func New() *Enricher {
	return &Enricher{
		enricherMap: map[model.DependencyType]IEnricher{
			model.Call: &CallEnricher{},
		},
	}
}

// Enrich 写入通用元数据、按关系类型分派增强，并在结束后清理私有临时字段。
func (e *Enricher) Enrich(rel *model.DependencyRelation, meta Meta) {
	// 惰性初始化 Mores，避免 enricher 直接写入 nil map 触发 panic。
	mores := rel.GetMores()
	mores[constants.RelRawText] = meta.RawText
	// 部分关系（如 TYPE_ARG）没有 AST 触发节点，不写入空 ast_kind。
	if meta.AstKind != "" {
		mores[constants.RelAstKind] = meta.AstKind
	}
	for k, v := range meta.Data {
		mores[k] = v
	}

	if enricher, ok := e.enricherMap[rel.Type]; ok {
		enricher.EnrichMetadata(rel)
	}

	// 清理临时字段，杜绝泄漏到输出。
	rel.ClearTemp()
}
