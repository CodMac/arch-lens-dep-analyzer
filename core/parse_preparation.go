package core

// ParsePreparation 是语言自定义的、只读的跨文件预扫产物。
// 引擎在并行解析前构建一次，随后交给每个 Parser（见 ParsePreparationConsumer）。
// 典型用途：C/C++ 的 include 图与宏表（跨文件宏可见性）。
type ParsePreparation interface{}

// ParsePreparer 是 ParserFactory 的可选能力：在并行解析前，基于完整文件集
// 构建跨文件只读索引。返回值会传给实现了 ParsePreparationConsumer 的 Parser。
type ParsePreparer interface {
	Prepare(root string, files []string) (ParsePreparation, error)
}

// ParsePreparationConsumer 是 Parser 的可选能力：接收预扫产物。
// 引擎在调用 ParseFile 前注入；Parser 应将其视为只读。
type ParsePreparationConsumer interface {
	SetParsePreparation(prep ParsePreparation)
}
