package engine

import "testing"

// TestCountLOC 验证物理行数（lines）与非空行数（codeLines）在各种边界输入下的精确取值。
func TestCountLOC(t *testing.T) {
	tests := []struct {
		name      string
		src       string
		wantLines int
		wantCode  int
	}{
		// 空输入：不产生任何行。
		{"empty", "", 0, 0},
		// 单行无结尾换行：Split 得 1 个元素，物理行 1。
		{"single line without newline", "package main", 1, 1},
		// 以换行结尾：末尾空元素不计为一行。
		{"single line with trailing newline", "package main\n", 1, 1},
		// 多行无结尾换行。
		{"two lines without trailing newline", "a\nb", 2, 2},
		// 多行以换行结尾。
		{"two lines with trailing newline", "a\nb\n", 2, 2},
		// 仅一个换行：一个空物理行，零非空行。
		{"only newline", "\n", 1, 0},
		// 连续空行。
		{"blank lines", "\n\n", 2, 0},
		// 空行与纯空白行混合在多行代码中。
		{"mixed blank and whitespace lines", "a\n\n   \n\t\nb\n", 5, 2},
		// 纯空白内容，无换行。
		{"whitespace only without newline", " \t  ", 1, 0},
		// 纯空白行，以换行结尾。
		{"whitespace only with trailing newline", "   \n\t\n", 2, 0},
		// CRLF 换行：\r 属于行内容，需被 TrimSpace 去除，且行计数与 LF 一致。
		{"crlf lines", "a\r\nb\r\n", 2, 2},
		// CRLF 中的空行（仅 \r）应计为物理行但不计为非空行。
		{"crlf blank line", "a\r\n\r\nb\r\n", 3, 2},
		// 多行混合：代码行、空行、缩进行、注释行（注释按非空行计入口径）。
		{
			"multiline mixed",
			"package x\n\nfunc f() {\n\t// comment\n\treturn\n}\n",
			6, 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotLines, gotCode := CountLOC([]byte(tt.src))
			if gotLines != tt.wantLines || gotCode != tt.wantCode {
				t.Errorf("CountLOC(%q) = (lines=%d, codeLines=%d), want (lines=%d, codeLines=%d)",
					tt.src, gotLines, gotCode, tt.wantLines, tt.wantCode)
			}
		})
	}
}

// TestMarkFileLines 验证 collector 成功后回填行数到已存在的结果记录，
// 且对不存在路径不产生新记录（避免误加空 outcome）。
func TestMarkFileLines(t *testing.T) {
	ec := &EngineContext{}
	ec.recordFileOutcome(FileOutcome{Path: "a.go", Elements: 3})
	ec.markFileLines("a.go", 10, 7)

	outcomes := ec.FileOutcomes()
	if len(outcomes) != 1 {
		t.Fatalf("outcomes = %d, want 1", len(outcomes))
	}
	if outcomes[0].Path != "a.go" || outcomes[0].Elements != 3 {
		t.Errorf("outcome mutated unexpectedly: %+v", outcomes[0])
	}
	if outcomes[0].Lines != 10 || outcomes[0].CodeLines != 7 {
		t.Errorf("markFileLines = (Lines=%d, CodeLines=%d), want (10, 7)",
			outcomes[0].Lines, outcomes[0].CodeLines)
	}

	// 未知路径不应新增记录。
	ec.markFileLines("missing.go", 5, 4)
	if got := len(ec.FileOutcomes()); got != 1 {
		t.Errorf("outcomes after unknown path = %d, want 1", got)
	}
}

// TestMarkFileLinesOverwrites 验证重复回填时以最新值为准。
func TestMarkFileLinesOverwrites(t *testing.T) {
	ec := &EngineContext{}
	ec.recordFileOutcome(FileOutcome{Path: "b.go"})
	ec.markFileLines("b.go", 3, 2)
	ec.markFileLines("b.go", 8, 6)

	outcomes := ec.FileOutcomes()
	if len(outcomes) != 1 {
		t.Fatalf("outcomes = %d, want 1", len(outcomes))
	}
	if outcomes[0].Lines != 8 || outcomes[0].CodeLines != 6 {
		t.Errorf("overwrite = (Lines=%d, CodeLines=%d), want (8, 6)",
			outcomes[0].Lines, outcomes[0].CodeLines)
	}
}
