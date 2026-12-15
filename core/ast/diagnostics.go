package ast

// ParseDiagnostics 是 SourceFile 的可选能力：报告解析质量问题。
//
// 与「分析失败」不同：语法树含 tree-sitter ERROR、条件编译投影退化等情况
// 仍能按 best-effort 产出元素/关系，不应让文件失败；但这些信号需要暴露给
// 上层（analysis_summary.json 的 warnings），避免消费方把不完整结果当完整结果。
type ParseDiagnostics interface {
	// ParseWarnings 返回解析质量警告；空切片表示无异常。
	ParseWarnings() []string
}
