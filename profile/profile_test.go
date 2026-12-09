package profile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecorderDisabled(t *testing.T) {
	r := NewRecorder(false)
	if r.Enabled() {
		t.Fatal("disabled recorder should report Enabled()==false")
	}
	r.AddStage("collector", time.Second, time.Second)
	if got := r.Report(4); got != nil {
		t.Fatalf("disabled recorder Report() = %+v, want nil", got)
	}
	// nil Trace 方法必须安全。
	var tr *Trace
	tr.Sub("x")()
	tr.Add("x", time.Second)
	tr.Count("x")
	tr.SetBytes(1)
	tr.AddRead(time.Second)
	tr.SetParseCount(1)
	tr.SetElements(1)
	tr.SetRelations(1)
}

func TestRecorderAggregatesAndMerges(t *testing.T) {
	r := NewRecorder(true)
	r.AddStage("collector", 100*time.Millisecond, 80*time.Millisecond)
	r.AddStageSub("collector", "collector.prepare", 10*time.Millisecond)
	r.AddStage("extractor", 50*time.Millisecond, 40*time.Millisecond)

	// collector 阶段 Flush：parse + collect。
	tr := r.FileTrace("a.cpp")
	tr.SetBytes(100)
	tr.AddRead(3 * time.Millisecond)
	tr.SetParseCount(2)
	tr.SetElements(5)
	tr.Sub("parse.raw")()
	tr.Sub("collect.definitions")()
	r.Flush(tr, 20*time.Millisecond, 30*time.Millisecond, 0, 5*time.Millisecond)

	// extractor 阶段再次 Flush：必须合并而非覆盖。
	tr2 := r.FileTrace("a.cpp")
	tr2.Sub("extract.actions")()
	tr2.SetRelations(7)
	r.Flush(tr2, 0, 0, 40*time.Millisecond, 8*time.Millisecond)

	rep := r.Report(4)
	if rep == nil || !rep.Enabled {
		t.Fatal("enabled recorder should produce a report")
	}
	if len(rep.Files) != 1 {
		t.Fatalf("files = %d, want 1", len(rep.Files))
	}
	f := rep.Files[0]
	if f.Path != "a.cpp" || f.Bytes != 100 || f.ParseMS != 20 || f.CollectMS != 30 || f.ExtractMS != 40 {
		t.Errorf("file sample = %+v", f)
	}
	if f.ParseCount != 2 || f.Elements != 5 || f.Relations != 7 {
		t.Errorf("file counts = %+v", f)
	}
	if f.QueueWaitMS != 8 {
		t.Errorf("queue wait should keep max(5,8)=8, got %d", f.QueueWaitMS)
	}
	if len(f.Subs) != 3 {
		t.Errorf("subs = %+v, want parse.raw/collect.definitions/extract.actions", f.Subs)
	}

	// collector 阶段应包含 parse/collect 汇总与子步骤。
	var collector *StageSample
	for i := range rep.Stages {
		if rep.Stages[i].Name == "collector" {
			collector = &rep.Stages[i]
		}
	}
	if collector == nil {
		t.Fatal("collector stage missing")
	}
	if collector.WallMS != 100 || collector.CPUTimeMS != 80 {
		t.Errorf("collector stage = %+v", collector)
	}
	names := map[string]int64{}
	for _, s := range collector.Subs {
		names[s.Name] = s.WallMS
	}
	for _, want := range []string{"collector.prepare", "collector.parse", "collector.collect", "parse.raw", "collect.definitions"} {
		if _, ok := names[want]; !ok {
			t.Errorf("collector sub %q missing: %+v", want, names)
		}
	}

	if rep.Schedulers["collector"] == nil || rep.Schedulers["extractor"] == nil {
		t.Errorf("scheduler stats missing: %+v", rep.Schedulers)
	}
}

func TestReadFileStats(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.cpp")
	if err := os.WriteFile(path, []byte("int x;"), 0644); err != nil {
		t.Fatal(err)
	}
	ResetIO()
	if _, err := ReadFile(path); err != nil {
		t.Fatal(err)
	}
	calls, bytes := ReadStats()
	if calls != 1 || bytes != 6 {
		t.Fatalf("read stats = (%d,%d), want (1,6)", calls, bytes)
	}
}
