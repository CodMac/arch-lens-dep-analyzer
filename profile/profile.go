// Package profile 采集分析流水线的阶段 / 子步骤 / 文件级耗时，以及 CPU 与 IO 指标。
//
// 设计要点：
//   - 引擎负责阶段级与文件级 wall time；
//   - 语言实现通过可选 Traced 接口接收 *Trace，上报文件内子步骤；
//   - CPU 时间取进程 user+sys 增量（阶段级），用于区分 CPU 密集与 IO / 等待；
//   - 计时数据只进入 analysis_summary.json / profile_files.jsonl，不进入元素与关系输出。
package profile

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// SubSample 是一个子步骤的聚合耗时。
type SubSample struct {
	Name   string `json:"name"`
	WallMS int64  `json:"wall_ms"`
	Count  int    `json:"count,omitempty"`
}

// FileSample 是单文件的耗时与规模。
type FileSample struct {
	Path        string      `json:"path"`
	Bytes       int64       `json:"bytes"`
	Lines       int         `json:"lines"`
	CodeLines   int         `json:"code_lines"`
	ReadMS      int64       `json:"read_ms"`
	ParseMS     int64       `json:"parse_ms"`
	CollectMS   int64       `json:"collect_ms"`
	ExtractMS   int64       `json:"extract_ms"`
	QueueWaitMS int64       `json:"queue_wait_ms"`
	ParseCount  int         `json:"parse_count"`
	Elements    int         `json:"elements"`
	Relations   int         `json:"relations"`
	Subs        []SubSample `json:"subs,omitempty"`
}

// StageSample 是一个流水线阶段的耗时。
type StageSample struct {
	Name      string      `json:"name"`
	WallMS    int64       `json:"wall_ms"`
	CPUTimeMS int64       `json:"cpu_ms,omitempty"`
	Subs      []SubSample `json:"subs,omitempty"`
}

// SchedulerStats 是文件级并发的利用情况。
type SchedulerStats struct {
	Workers    int     `json:"workers"`
	BusyMS     int64   `json:"busy_ms"`
	IdleMS     int64   `json:"idle_ms"`
	Efficiency float64 `json:"efficiency"`
}

// IOStats 是源码读取的 IO 放大统计。
type IOStats struct {
	ReadCalls     int64   `json:"read_calls"`
	ReadBytes     int64   `json:"read_bytes"`
	UniqueBytes   int64   `json:"unique_bytes"`
	Amplification float64 `json:"amplification"`
}

// Report 是完整的耗时报告。
type Report struct {
	Enabled      bool                       `json:"enabled"`
	WallMS       int64                      `json:"wall_ms"`
	CPUTimeMS    int64                      `json:"cpu_ms"`
	CPURatio     float64                    `json:"cpu_ratio"`
	Concurrency  int                        `json:"concurrency"`
	Stages       []StageSample              `json:"stages,omitempty"`
	Schedulers   map[string]*SchedulerStats `json:"schedulers,omitempty"`
	IO           *IOStats                   `json:"io,omitempty"`
	TopSlowFiles []FileSample               `json:"top_slow_files,omitempty"`
	// Files 为全部文件明细，不写入 summary（由 profile_files.jsonl 承载）。
	Files []FileSample `json:"-"`
}

type subAcc struct {
	wall  time.Duration
	count int
}

type stageAcc struct {
	name     string
	wall     time.Duration
	cpu      time.Duration
	subs     map[string]*subAcc
	subOrder []string
}

// Recorder 聚合一次运行的全部计时数据，并发安全。
type Recorder struct {
	enabled bool

	mu         sync.Mutex
	stages     map[string]*stageAcc
	stageOrder []string
	files      map[string]*FileSample
	fileOrder  []string
	subTotals  map[string]*subAcc
	subOrder   []string

	pipelineWall time.Duration
	pipelineCPU  time.Duration
}

// NewRecorder 创建记录器。enabled 为 false 时全部方法为空操作。
func NewRecorder(enabled bool) *Recorder {
	return &Recorder{
		enabled:   enabled,
		stages:    make(map[string]*stageAcc),
		files:     make(map[string]*FileSample),
		subTotals: make(map[string]*subAcc),
	}
}

// Enabled 返回是否启用采集。
func (r *Recorder) Enabled() bool { return r != nil && r.enabled }

// SetPipeline 记录整条流水线的 wall / CPU 时间。
func (r *Recorder) SetPipeline(wall, cpu time.Duration) {
	if !r.Enabled() {
		return
	}
	r.mu.Lock()
	r.pipelineWall = wall
	r.pipelineCPU = cpu
	r.mu.Unlock()
}

// AddStage 累加一个阶段的耗时。
func (r *Recorder) AddStage(name string, wall, cpu time.Duration) {
	if !r.Enabled() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.stageLocked(name)
	st.wall += wall
	st.cpu += cpu
}

// AddStageSub 累加一个阶段级子步骤（如 collector.prepare）。
func (r *Recorder) AddStageSub(stage, sub string, d time.Duration) {
	if !r.Enabled() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.stageLocked(stage)
	st.addSub(sub, d, 0)
}

func (r *Recorder) stageLocked(name string) *stageAcc {
	st, ok := r.stages[name]
	if !ok {
		st = &stageAcc{name: name, subs: make(map[string]*subAcc)}
		r.stages[name] = st
		r.stageOrder = append(r.stageOrder, name)
	}
	return st
}

func (s *stageAcc) addSub(name string, d time.Duration, count int) {
	a, ok := s.subs[name]
	if !ok {
		a = &subAcc{}
		s.subs[name] = a
		s.subOrder = append(s.subOrder, name)
	}
	a.wall += d
	a.count += count
}

// FileTrace 为单个文件创建计时对象。未启用时返回 nil（Trace 方法对 nil 安全）。
func (r *Recorder) FileTrace(path string) *Trace {
	if !r.Enabled() {
		return nil
	}
	return &Trace{path: path, rec: r, subs: make(map[string]*subAcc)}
}

// Flush 将单文件计时并入全局。parse/collect/extract/queueWait 为引擎测得的 wall time。
func (r *Recorder) Flush(t *Trace, parse, collect, extract, queueWait time.Duration) {
	if !r.Enabled() || t == nil {
		return
	}
	t.mu.Lock()
	fs := &FileSample{
		Path:        t.path,
		Bytes:       t.bytes,
		Lines:       t.lines,
		CodeLines:   t.codeLines,
		ReadMS:      t.read.Milliseconds(),
		ParseMS:     parse.Milliseconds(),
		CollectMS:   collect.Milliseconds(),
		ExtractMS:   extract.Milliseconds(),
		QueueWaitMS: queueWait.Milliseconds(),
		ParseCount:  t.parseCount,
		Elements:    t.elements,
		Relations:   t.relations,
	}
	for _, name := range t.subOrder {
		a := t.subs[name]
		fs.Subs = append(fs.Subs, SubSample{Name: name, WallMS: a.wall.Milliseconds(), Count: a.count})
	}
	t.mu.Unlock()

	// 同一文件会分阶段 Flush（collector 后 extractor），按字段合并而非覆盖。
	newSubs := fs.Subs
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.files[fs.Path]; ok {
		if fs.Bytes > 0 {
			old.Bytes = fs.Bytes
		}
		if fs.Lines > 0 {
			old.Lines = fs.Lines
		}
		if fs.CodeLines > 0 {
			old.CodeLines = fs.CodeLines
		}
		if fs.ReadMS > 0 {
			old.ReadMS = fs.ReadMS
		}
		if fs.ParseMS > 0 {
			old.ParseMS = fs.ParseMS
		}
		if fs.CollectMS > 0 {
			old.CollectMS = fs.CollectMS
		}
		if fs.ExtractMS > 0 {
			old.ExtractMS = fs.ExtractMS
		}
		if fs.ParseCount > 0 {
			old.ParseCount = fs.ParseCount
		}
		if fs.Elements > 0 {
			old.Elements = fs.Elements
		}
		if fs.Relations > 0 {
			old.Relations = fs.Relations
		}
		if fs.QueueWaitMS > old.QueueWaitMS {
			old.QueueWaitMS = fs.QueueWaitMS
		}
		old.Subs = mergeSubs(old.Subs, fs.Subs)
		fs = old
	} else {
		r.fileOrder = append(r.fileOrder, fs.Path)
	}
	r.files[fs.Path] = fs
	for _, s := range newSubs {
		r.addSubTotalLocked(s.Name, time.Duration(s.WallMS)*time.Millisecond, s.Count)
	}
}

// mergeSubs 按名称合并子步骤（同一文件跨阶段 Flush 时调用）。
func mergeSubs(old, add []SubSample) []SubSample {
	if len(add) == 0 {
		return old
	}
	idx := make(map[string]int, len(old))
	for i, s := range old {
		idx[s.Name] = i
	}
	for _, s := range add {
		if i, ok := idx[s.Name]; ok {
			old[i].WallMS += s.WallMS
			old[i].Count += s.Count
			continue
		}
		idx[s.Name] = len(old)
		old = append(old, s)
	}
	return old
}

func (r *Recorder) addSubTotalLocked(name string, d time.Duration, count int) {
	a, ok := r.subTotals[name]
	if !ok {
		a = &subAcc{}
		r.subTotals[name] = a
		r.subOrder = append(r.subOrder, name)
	}
	a.wall += d
	a.count += count
}

// Trace 是单文件的计时对象。所有方法对 nil 安全，便于在未启用时零成本调用。
type Trace struct {
	path string
	rec  *Recorder

	mu         sync.Mutex
	subs       map[string]*subAcc
	subOrder   []string
	bytes      int64
	lines      int
	codeLines  int
	read       time.Duration
	parseCount int
	elements   int
	relations  int
}

// Sub 返回一个结束函数，用法：defer tr.Sub("parse.read")()。
func (t *Trace) Sub(name string) func() {
	if t == nil {
		return func() {}
	}
	start := time.Now()
	return func() { t.Add(name, time.Since(start)) }
}

// Add 累加一个子步骤耗时。
func (t *Trace) Add(name string, d time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	a, ok := t.subs[name]
	if !ok {
		a = &subAcc{}
		t.subs[name] = a
		t.subOrder = append(t.subOrder, name)
	}
	a.wall += d
	t.mu.Unlock()
}

// Count 增加一个子步骤的计数（不累加耗时）。
func (t *Trace) Count(name string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	a, ok := t.subs[name]
	if !ok {
		a = &subAcc{}
		t.subs[name] = a
		t.subOrder = append(t.subOrder, name)
	}
	a.count++
	t.mu.Unlock()
}

// SetBytes 记录文件字节数。
func (t *Trace) SetBytes(n int64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.bytes = n
	t.mu.Unlock()
}

// SetLOC 记录文件行数：lines 为物理行，codeLines 为非空行。
func (t *Trace) SetLOC(lines, codeLines int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.lines = lines
	t.codeLines = codeLines
	t.mu.Unlock()
}

// AddRead 累加文件读取耗时。
func (t *Trace) AddRead(d time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.read += d
	t.mu.Unlock()
}

// SetParseCount 记录该文件被解析的次数（raw / projected / alt）。
func (t *Trace) SetParseCount(n int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.parseCount = n
	t.mu.Unlock()
}

// SetElements 记录文件产出的元素数。
func (t *Trace) SetElements(n int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.elements = n
	t.mu.Unlock()
}

// SetRelations 记录文件产出的关系数。
func (t *Trace) SetRelations(n int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.relations = n
	t.mu.Unlock()
}

// canonicalStageOrder 是阶段在报告中的固定顺序，保证输出可复现。
var canonicalStageOrder = []string{"scan", "collector", "binder", "extractor", "linker", "noise_filter", "export"}

// Report 生成耗时报告。concurrency 为文件级并行度。
func (r *Recorder) Report(concurrency int) *Report {
	if !r.Enabled() {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	rep := &Report{
		Enabled:     true,
		Concurrency: concurrency,
		WallMS:      r.pipelineWall.Milliseconds(),
		CPUTimeMS:   r.pipelineCPU.Milliseconds(),
	}
	if r.pipelineWall > 0 {
		rep.CPURatio = float64(r.pipelineCPU) / float64(r.pipelineWall)
	}

	seen := make(map[string]bool, len(r.stages))
	addStage := func(name string) {
		st, ok := r.stages[name]
		if !ok || seen[name] {
			return
		}
		seen[name] = true
		rep.Stages = append(rep.Stages, r.stageSampleLocked(st))
	}
	for _, name := range canonicalStageOrder {
		addStage(name)
	}
	var unknown []string
	for _, name := range r.stageOrder {
		if !seen[name] {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	for _, name := range unknown {
		addStage(name)
	}

	// 文件明细：按路径排序；TopSlowFiles 按解析+收集+提取总耗时降序。
	files := make([]FileSample, 0, len(r.files))
	var uniqueBytes int64
	for _, path := range r.fileOrder {
		fs := *r.files[path]
		uniqueBytes += fs.Bytes
		files = append(files, fs)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	rep.Files = files

	top := make([]FileSample, len(files))
	copy(top, files)
	sort.Slice(top, func(i, j int) bool {
		return fileTotal(top[i]) > fileTotal(top[j])
	})
	const topN = 20
	if len(top) > topN {
		top = top[:topN]
	}
	rep.TopSlowFiles = top

	// 调度效率：collector / extractor 的 worker 忙时 / 理论可用时。
	rep.Schedulers = r.schedulersLocked(concurrency)

	// IO 放大。
	calls, readBytes := ReadStats()
	io := &IOStats{ReadCalls: calls, ReadBytes: readBytes, UniqueBytes: uniqueBytes}
	if uniqueBytes > 0 {
		io.Amplification = float64(readBytes) / float64(uniqueBytes)
	}
	rep.IO = io
	return rep
}

func fileTotal(f FileSample) int64 { return f.ParseMS + f.CollectMS + f.ExtractMS }

func (r *Recorder) stageSampleLocked(st *stageAcc) StageSample {
	s := StageSample{Name: st.name, WallMS: st.wall.Milliseconds(), CPUTimeMS: st.cpu.Milliseconds()}
	subs := make(map[string]*subAcc, len(st.subs))
	for n, a := range st.subs {
		subs[n] = &subAcc{wall: a.wall, count: a.count}
	}
	add := func(n string, d time.Duration, c int) {
		a, ok := subs[n]
		if !ok {
			a = &subAcc{}
			subs[n] = a
		}
		a.wall += d
		a.count += c
	}

	switch st.name {
	case "collector":
		var parse, collect time.Duration
		for _, fs := range r.files {
			parse += time.Duration(fs.ParseMS) * time.Millisecond
			collect += time.Duration(fs.CollectMS) * time.Millisecond
		}
		add("collector.parse", parse, len(r.files))
		add("collector.collect", collect, len(r.files))
		for n, a := range r.subTotals {
			if strings.HasPrefix(n, "parse.") || strings.HasPrefix(n, "collect.") {
				add(n, a.wall, a.count)
			}
		}
	case "extractor":
		var extract time.Duration
		for _, fs := range r.files {
			extract += time.Duration(fs.ExtractMS) * time.Millisecond
		}
		add("extractor.extract", extract, len(r.files))
		for n, a := range r.subTotals {
			if strings.HasPrefix(n, "extract.") {
				add(n, a.wall, a.count)
			}
		}
	}

	names := make([]string, 0, len(subs))
	for n := range subs {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if subs[names[i]].wall != subs[names[j]].wall {
			return subs[names[i]].wall > subs[names[j]].wall
		}
		return names[i] < names[j]
	})
	for _, n := range names {
		s.Subs = append(s.Subs, SubSample{Name: n, WallMS: subs[n].wall.Milliseconds(), Count: subs[n].count})
	}
	return s
}

func (r *Recorder) schedulersLocked(concurrency int) map[string]*SchedulerStats {
	out := make(map[string]*SchedulerStats)
	add := func(stage string, busy time.Duration) {
		st, ok := r.stages[stage]
		if !ok || st.wall <= 0 || concurrency <= 0 {
			return
		}
		avail := st.wall * time.Duration(concurrency)
		idle := avail - busy
		if idle < 0 {
			idle = 0
		}
		eff := 0.0
		if avail > 0 {
			eff = float64(busy) / float64(avail)
		}
		out[stage] = &SchedulerStats{
			Workers:    concurrency,
			BusyMS:     busy.Milliseconds(),
			IdleMS:     idle.Milliseconds(),
			Efficiency: eff,
		}
	}
	var collectorBusy, extractorBusy time.Duration
	for _, fs := range r.files {
		collectorBusy += time.Duration(fs.ParseMS+fs.CollectMS) * time.Millisecond
		extractorBusy += time.Duration(fs.ExtractMS) * time.Millisecond
	}
	add("collector", collectorBusy)
	add("extractor", extractorBusy)
	if len(out) == 0 {
		return nil
	}
	return out
}

// Text 返回人类可读的阶段耗时表（stderr 输出用）。
func (r *Report) Text() string {
	if r == nil || !r.Enabled {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n[profile] stage          wall       cpu   cpu/wall   share\n")
	total := r.WallMS
	for _, s := range r.Stages {
		ratio := 0.0
		if s.WallMS > 0 {
			ratio = float64(s.CPUTimeMS) / float64(s.WallMS)
		}
		share := 0.0
		if total > 0 {
			share = float64(s.WallMS) / float64(total) * 100
		}
		b.WriteString(formatRow("  "+s.Name, s.WallMS, s.CPUTimeMS, ratio, share))
		for _, sub := range s.Subs {
			b.WriteString(formatSubRow("    "+sub.Name, sub.WallMS, sub.Count))
		}
	}
	b.WriteString(formatRow("  total", r.WallMS, r.CPUTimeMS, r.CPURatio, 100))
	if r.IO != nil {
		b.WriteString("\n[profile] io: reads=")
		b.WriteString(itoa(r.IO.ReadCalls))
		b.WriteString(" read_bytes=")
		b.WriteString(itoa(r.IO.ReadBytes))
		b.WriteString(" unique_bytes=")
		b.WriteString(itoa(r.IO.UniqueBytes))
		b.WriteString(" amplification=")
		b.WriteString(ftoa(r.IO.Amplification))
		b.WriteString("x\n")
	}
	for stage, st := range r.Schedulers {
		b.WriteString("[profile] scheduler ")
		b.WriteString(stage)
		b.WriteString(": workers=")
		b.WriteString(itoa(int64(st.Workers)))
		b.WriteString(" busy_ms=")
		b.WriteString(itoa(st.BusyMS))
		b.WriteString(" idle_ms=")
		b.WriteString(itoa(st.IdleMS))
		b.WriteString(" efficiency=")
		b.WriteString(ftoa(st.Efficiency))
		b.WriteString("\n")
	}
	if len(r.TopSlowFiles) > 0 {
		b.WriteString("[profile] top slow files (parse+collect+extract):\n")
		for i, f := range r.TopSlowFiles {
			if i >= 10 {
				break
			}
			b.WriteString("  ")
			b.WriteString(f.Path)
			b.WriteString("  total_ms=")
			b.WriteString(itoa(fileTotal(f)))
			b.WriteString(" parse=")
			b.WriteString(itoa(f.ParseMS))
			b.WriteString(" collect=")
			b.WriteString(itoa(f.CollectMS))
			b.WriteString(" extract=")
			b.WriteString(itoa(f.ExtractMS))
			b.WriteString(" parse_count=")
			b.WriteString(itoa(int64(f.ParseCount)))
			b.WriteString("\n")
		}
	}
	return b.String()
}
