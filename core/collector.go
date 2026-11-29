package core

import (
	"github.com/CodMac/arch-lens-dep-analyzer/core/ast"
)

// Collector 负责将单个源文件解析为 FileContext（内含该文件的全部代码元素定义）。
// 各阶段中该接口在文件级并行执行。
type Collector interface {
	// CollectDefinitions 从源文件收集符号定义并产出 FileContext。
	CollectDefinitions(src ast.SourceFile) (FileContext, error)
}

// PostCollectNormalizer 是可选能力：全部文件收集完成、注册全局索引之前，
// 基于全量定义做一次跨文件归一化（如 C++ 命名空间限定自由函数的 Kind 校正）。
//
// 实现方在 NormalizeDefinitions 中原地修改元素；调用发生在注册之前，
// 因此全局索引键按修改后的 Kind 建立。语言未实现时跳过。
type PostCollectNormalizer interface {
	NormalizeDefinitions(defs []*DefinitionEntry)
}
