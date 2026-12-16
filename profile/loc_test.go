package profile

import (
	"testing"
	"time"
)

// TestTraceSetLOCFlush 验证 SetLOC 写入的行数在 Flush 后进入 FileSample。
func TestTraceSetLOCFlush(t *testing.T) {
	r := NewRecorder(true)
	tr := r.FileTrace("a.cpp")
	tr.SetBytes(100)
	tr.SetLOC(12, 9)
	r.Flush(tr, time.Millisecond, time.Millisecond, 0, 0)

	rep := r.Report(1)
	if rep == nil || len(rep.Files) != 1 {
		t.Fatalf("report files = %+v, want 1 entry", rep)
	}
	f := rep.Files[0]
	if f.Lines != 12 || f.CodeLines != 9 {
		t.Errorf("FileSample LOC = (Lines=%d, CodeLines=%d), want (12, 9)", f.Lines, f.CodeLines)
	}
}

// TestTraceSetLOCMerge 验证同一文件跨阶段 Flush 时按 >0 更新：
// 非零值覆盖旧值，零值保留旧值。
func TestTraceSetLOCMerge(t *testing.T) {
	r := NewRecorder(true)

	// 第一阶段：写入有效行数。
	tr := r.FileTrace("a.cpp")
	tr.SetLOC(20, 15)
	r.Flush(tr, 0, time.Millisecond, 0, 0)

	// 第二阶段：SetLOC(0,0) 表示本阶段未统计，应保留旧值。
	tr2 := r.FileTrace("a.cpp")
	tr2.SetLOC(0, 0)
	r.Flush(tr2, 0, 0, time.Millisecond, 0)

	// 第三阶段：新的非零值应覆盖。
	tr3 := r.FileTrace("a.cpp")
	tr3.SetLOC(30, 25)
	r.Flush(tr3, 0, 0, time.Millisecond, 0)

	rep := r.Report(1)
	if rep == nil || len(rep.Files) != 1 {
		t.Fatalf("report files = %+v, want 1 entry", rep)
	}
	f := rep.Files[0]
	if f.Lines != 30 || f.CodeLines != 25 {
		t.Errorf("merged LOC = (Lines=%d, CodeLines=%d), want (30, 25)", f.Lines, f.CodeLines)
	}
}

// TestTraceSetLOCNilSafe 验证 nil Trace 上调用 SetLOC 不 panic（未启用采集场景），
// 并确认该 nil 调用不产生副作用：随后真实 Trace 的 LOC 能正常入库。
func TestTraceSetLOCNilSafe(t *testing.T) {
	var tr *Trace
	tr.SetLOC(1, 1) // 不得 panic

	r := NewRecorder(true)
	real := r.FileTrace("nil-safety.cpp")
	real.SetLOC(2, 1)
	r.Flush(real, 0, 0, 0, 0)

	rep := r.Report(1)
	if rep == nil || len(rep.Files) != 1 {
		t.Fatalf("report files = %+v, want 1 entry", rep)
	}
	if f := rep.Files[0]; f.Lines != 2 || f.CodeLines != 1 {
		t.Errorf("FileSample LOC = (Lines=%d, CodeLines=%d), want (2, 1)", f.Lines, f.CodeLines)
	}
}
