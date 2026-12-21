// Package main 是 arch-lens-dep-analyzer 的命令行入口（薄 CLI 层）。
// 只做参数解析、文件扫描、调用 engine 流水线并交给 output 导出，不承载任何分析逻辑。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	"github.com/CodMac/arch-lens-dep-analyzer/engine"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/output"
	"github.com/CodMac/arch-lens-dep-analyzer/profile"
	_ "github.com/CodMac/arch-lens-dep-analyzer/x/cpp"  // 注册 C/C++ 语言实现
	_ "github.com/CodMac/arch-lens-dep-analyzer/x/java" // 注册 Java 语言实现
)

// Config 命令行配置。
type Config struct {
	Lang        string
	SourcePath  string
	Filter      string
	Jobs        int
	OutDir      string
	FilterLevel int
	Strict      bool
	Profile     bool
	Exclude     string
	ShowVersion bool
}

func main() {
	os.Exit(run())
}

// run 执行一次完整分析，返回进程退出码。
// 0：全部成功或部分成功（best-effort）；1：全局失败、全部文件失败或 -strict 下存在失败文件。
func run() int {
	cfg := parseFlags()
	if cfg.ShowVersion {
		fmt.Println(versionString())
		return 0
	}
	totalStart := time.Now()
	totalCPUStart, _ := profile.ProcessCPU()

	absRoot, outRoot := resolveOutRoot(cfg.SourcePath, cfg.OutDir)
	resultExp := output.NewExporter(filepath.Join(outRoot, output.DirResult))
	profileExp := output.NewExporter(filepath.Join(outRoot, output.DirProfile))
	summaryExp := output.NewExporter(filepath.Join(outRoot, output.DirSummary))

	// 1. 扫描文件（排除输出子树，避免把上次输出当源码）。
	scanCPUStart, _ := profile.ProcessCPU()
	stepStart := time.Now()
	fmt.Fprintf(os.Stderr, "[1/4] 🔍 正在扫描目录: %s\n", cfg.SourcePath)
	files, effectiveFilter, scanErrs, err := scanFiles(cfg.SourcePath, cfg.Filter, cfg.Exclude, cfg.Lang, outRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ 扫描文件失败: %v\n", err)
		return 1
	}
	scanDur := time.Since(stepStart)
	scanCPU, _ := profile.ProcessCPU()
	fmt.Fprintf(os.Stderr, "    找到 %d 个候选文件 (耗时: %v)\n", len(files), scanDur.Round(time.Millisecond))

	relFiles := make([]string, 0, len(files))
	for _, f := range files {
		relFiles = append(relFiles, relPathOf(absRoot, f))
	}
	if err := summaryExp.ExportFileList(output.FileScanFiles, relFiles); err != nil {
		fmt.Fprintf(os.Stderr, "❌ 写入扫描清单失败: %v\n", err)
		return 1
	}

	if len(files) == 0 {
		fmt.Fprintf(os.Stderr, "❌ 没有找到待分析的源文件: 路径 %s 下无匹配文件\n", cfg.SourcePath)
		_ = summaryExp.ExportFileOutcomes(nil, scanErrs)
		_ = writeReport(summaryExp, cfg, effectiveFilter, nil, len(files), 0, len(scanErrs), scanDur, totalStart, time.Now(), "failed", fmt.Errorf("没有找到待分析的源文件"))
		return 1
	}

	// 2. 组装语言实现并执行五阶段流水线
	stepStart = time.Now()
	fmt.Fprintf(os.Stderr, "[2/4] ⚙️  正在分析代码符号与关系 (Level: %d)...\n", cfg.FilterLevel)
	impl, err := core.Get(core.Language(cfg.Lang))
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ 获取语言实现失败: %v\n", err)
		_ = summaryExp.ExportFileOutcomes(nil, scanErrs)
		_ = writeReport(summaryExp, cfg, effectiveFilter, nil, len(files), 0, len(scanErrs), scanDur, totalStart, time.Now(), "failed", err)
		return 1
	}

	ec, err := engine.RunDefault(engine.Config{
		Language:    core.Language(cfg.Lang),
		RootPath:    cfg.SourcePath,
		FilePaths:   files,
		Concurrency: cfg.Jobs,
		FilterLevel: core.FilterLevel(cfg.FilterLevel),
		BestEffort:  !cfg.Strict,
		Profile:     cfg.Profile,
	}, func() (core.Parser, error) {
		return impl.Parser.NewParser(), nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ 分析执行失败: %v\n", err)
		var succeeded, failed []engine.FileOutcome
		if ec != nil {
			succeeded, failed = splitOutcomes(ec.FileOutcomes())
		}
		failed = append(failed, scanErrs...)
		sort.Slice(failed, func(i, j int) bool { return failed[i].Path < failed[j].Path })
		_ = summaryExp.ExportFileOutcomes(succeeded, failed)
		_ = writeReport(summaryExp, cfg, effectiveFilter, ec, len(files), len(succeeded), len(failed), scanDur, totalStart, time.Now(), "failed", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "    分析完成 (耗时: %v)\n", time.Since(stepStart).Round(time.Millisecond))
	ec.Profiler.AddStage("scan", scanDur, scanCPU-scanCPUStart)

	// 3. 执行导出逻辑
	exportCPUStart, _ := profile.ProcessCPU()
	stepStart = time.Now()
	fmt.Fprintf(os.Stderr, "[3/4] 💾 正在写入结果文件...\n")
	ecCount, relCount, err := runExport(resultExp, ec)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ 导出失败: %v\n", err)
		_ = summaryExp.ExportFileOutcomes(nil, scanErrs)
		_ = writeReport(summaryExp, cfg, effectiveFilter, ec, len(files), 0, len(scanErrs), scanDur, totalStart, time.Now(), "failed", err)
		return 1
	}
	exportCPU, _ := profile.ProcessCPU()
	ec.Profiler.AddStage("export", time.Since(stepStart), exportCPU-exportCPUStart)
	fmt.Fprintf(os.Stderr, "    ✅ 完成: 导出实体=%d, 最终关系=%d (耗时: %v)\n", ecCount, relCount, time.Since(stepStart).Round(time.Millisecond))

	// 耗时报告：总 wall/CPU 覆盖 scan+analyze+export。
	if cfg.Profile {
		totalCPU, _ := profile.ProcessCPU()
		ec.Profiler.SetPipeline(time.Since(totalStart), totalCPU-totalCPUStart)
		if rep := ec.Profiler.Report(cfg.Jobs); rep != nil {
			if err := profileExp.ExportProfileFiles(rep.Files); err != nil {
				fmt.Fprintf(os.Stderr, "⚠️  写入耗时明细失败: %v\n", err)
			}
			fmt.Fprint(os.Stderr, rep.Text())
		}
	}

	// 4. 文件清单与任务概览
	succeeded, failed := splitOutcomes(ec.FileOutcomes())
	failed = append(failed, scanErrs...)
	sort.Slice(failed, func(i, j int) bool { return failed[i].Path < failed[j].Path })
	if err := summaryExp.ExportFileOutcomes(succeeded, failed); err != nil {
		fmt.Fprintf(os.Stderr, "❌ 写入文件清单失败: %v\n", err)
		return 1
	}
	status := "success"
	switch {
	case len(succeeded) == 0:
		status = "failed"
	case len(failed) > 0:
		status = "partial"
	}
	if err := writeReport(summaryExp, cfg, effectiveFilter, ec, len(files), len(succeeded), len(failed), scanDur, totalStart, time.Now(), status, nil); err != nil {
		fmt.Fprintf(os.Stderr, "❌ 写入任务概览失败: %v\n", err)
		return 1
	}
	if len(failed) > 0 {
		fmt.Fprintf(os.Stderr, "    ⚠️  %d 个文件失败，详见 %s\n", len(failed), output.FileScanFailed)
	}

	// 5. 总计
	fmt.Fprintf(os.Stderr, "\n[4/4] ✨ 所有任务执行完毕! 总耗时: %v\n", time.Since(totalStart).Round(time.Millisecond))

	if status == "failed" {
		return 1
	}
	if cfg.Strict && len(failed) > 0 {
		return 1
	}
	return 0
}

// parseFlags 解析命令行参数。
func parseFlags() Config {
	c := Config{}
	flag.StringVar(&c.Lang, "lang", "java", "分析语言")
	flag.StringVar(&c.SourcePath, "path", ".", "源码根路径")
	flag.StringVar(&c.Filter, "filter", "", "文件过滤正则")
	flag.IntVar(&c.Jobs, "jobs", runtime.NumCPU(), "并发数")
	flag.StringVar(&c.OutDir, "out-dir", "", "输出根目录（默认 <源码根>/.archlen）")
	flag.IntVar(&c.FilterLevel, "level", 1, "过滤等级: 0(Raw), 1(Balanced), 2(Pure)")
	flag.BoolVar(&c.Strict, "strict", false, "任一文件失败即返回非零退出码（默认 best-effort）")
	flag.BoolVar(&c.Profile, "profile", true, "采集阶段/子步骤/文件级耗时与 CPU、IO 指标（默认开启，-profile=false 可关闭）")
	flag.StringVar(&c.Exclude, "exclude", "", "排除文件/目录的正则（匹配相对源码根的 '/' 路径）")
	flag.BoolVar(&c.ShowVersion, "version", false, "输出构建版本并退出")
	flag.Parse()
	return c
}

// runExport 将分析结果以 JSONL 导出到 result 目录。
func runExport(exporter *output.Exporter, ec *engine.EngineContext) (int, int, error) {
	rels := ec.Relations

	// 元素列表：GlobalContext 的全部定义。
	defs := ec.GC.Definitions()
	elements := make([]*model.CodeElement, 0, len(defs))
	for _, def := range defs {
		elements = append(elements, def.Element)
	}

	return exporter.ExportJsonL(elements, rels)
}

// splitOutcomes 按是否有错误拆分文件结果（保持输入顺序）。
func splitOutcomes(outcomes []engine.FileOutcome) (succeeded, failed []engine.FileOutcome) {
	for _, o := range outcomes {
		if o.Error == "" {
			succeeded = append(succeeded, o)
		} else {
			failed = append(failed, o)
		}
	}
	return succeeded, failed
}

// writeReport 组装并写出 analysis_summary.json。
func writeReport(exporter *output.Exporter, cfg Config, filter string, ec *engine.EngineContext, candidate, succeeded, failed int,
	scanDur time.Duration, started, finished time.Time, status string, runErr error) error {
	s := engine.RunSummary{
		SchemaVersion:   1,
		Language:        cfg.Lang,
		RootPath:        cfg.SourcePath,
		Filter:          filter,
		FilterLevel:     cfg.FilterLevel,
		Concurrency:     cfg.Jobs,
		StartedAt:       started.Format(time.RFC3339),
		FinishedAt:      finished.Format(time.RFC3339),
		DurationMS:      finished.Sub(started).Milliseconds(),
		Status:          status,
		Files:           engine.FileCounts{Candidate: candidate, Succeeded: succeeded, Failed: failed},
		ElementsByKind:  map[string]int{},
		RelationsByType: map[string]int{},
	}
	if runErr != nil {
		s.Error = runErr.Error()
	}
	s.Stages = append(s.Stages, engine.StageTiming{Name: "scan", DurationMS: scanDur.Milliseconds()})
	if ec != nil {
		s.Stages = append(s.Stages, ec.StageTimings...)
		s.Profile = ec.Profiler.Report(cfg.Jobs)
		for _, o := range ec.FileOutcomes() {
			if len(o.Warnings) > 0 {
				s.Files.Warnings++
			}
			s.Files.Lines += o.Lines
			s.Files.CodeLines += o.CodeLines
		}
		defs := ec.GC.Definitions()
		s.Elements = len(defs)
		for _, def := range defs {
			if def.Element != nil {
				s.ElementsByKind[string(def.Element.Kind)]++
			}
		}
		s.Relations = len(ec.Relations)
		for _, rel := range ec.Relations {
			if rel != nil {
				s.RelationsByType[string(rel.Type)]++
			}
		}
	}
	return exporter.ExportSummary(s)
}

// resolveOutRoot 解析输出根目录：
//   - 未指定 outDir 时默认 <源码根>/.archlen（源码根为文件时取其所在目录）；
//   - 指定时按绝对路径使用。
//
// 返回（绝对源码根, 绝对输出根）。
func resolveOutRoot(sourcePath, outDir string) (absRoot, outRoot string) {
	absRoot, _ = filepath.Abs(sourcePath)
	if info, err := os.Stat(absRoot); err == nil && !info.IsDir() {
		absRoot = filepath.Dir(absRoot)
	}
	if outDir == "" {
		return absRoot, filepath.Join(absRoot, output.DefaultRootName)
	}
	outRoot, _ = filepath.Abs(outDir)
	return absRoot, outRoot
}

// scanFiles 按正则过滤扫描目录下的源文件。
// 未指定 filter 时，按语言的扩展名列表生成默认正则（多扩展名语言如 C/C++ 需一次匹配多个扩展名）。
// excludeRoot 非空时跳过该子树（默认输出目录位于源码根内，避免把上次输出当源码）。
// 返回实际使用的 filter 与遍历过程中的路径错误（不中断扫描）。
func scanFiles(rootPath, filter, exclude, lang, excludeRoot string) ([]string, string, []engine.FileOutcome, error) {
	if filter == "" {
		exts, ok := langExtensions[lang]
		if !ok {
			// 未登记语言沿用历史行为：lang 值即扩展名。
			exts = []string{lang}
		}
		quoted := make([]string, 0, len(exts))
		for _, ext := range exts {
			quoted = append(quoted, regexp.QuoteMeta(strings.TrimPrefix(ext, ".")))
		}
		filter = fmt.Sprintf(`.*\.(%s)$`, strings.Join(quoted, "|"))
	}
	re, err := regexp.Compile(filter)
	if err != nil {
		return nil, filter, nil, err
	}
	var excludeRe *regexp.Regexp
	if exclude != "" {
		excludeRe, err = regexp.Compile(exclude)
		if err != nil {
			return nil, filter, nil, err
		}
	}

	absRoot, _ := filepath.Abs(rootPath)
	// 输出根等于源码根时不能排除，否则会跳过全部文件。
	if excludeRoot == absRoot {
		excludeRoot = ""
	}

	var files []string
	var scanErrs []engine.FileOutcome
	err = filepath.Walk(absRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			rel := relPathOf(absRoot, path)
			if path == absRoot {
				// 根目录本身不可访问时，相对路径退化为 "."，改用用户传入的根路径。
				rel = filepath.ToSlash(rootPath)
			}
			scanErrs = append(scanErrs, engine.FileOutcome{
				Path:  rel,
				Stage: "scan",
				Error: err.Error(),
			})
			return nil
		}
		if excludeRoot != "" && path == excludeRoot && info.IsDir() {
			return filepath.SkipDir
		}
		if excludeRe != nil {
			rel := relPathOf(absRoot, path)
			target := rel
			if info.IsDir() {
				target = rel + "/"
			}
			if excludeRe.MatchString(target) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if !info.IsDir() && re.MatchString(path) {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files, filter, scanErrs, err
}

// relPathOf 返回 path 相对项目根的 '/' 分隔路径。
func relPathOf(absRoot, path string) string {
	rel, err := filepath.Rel(absRoot, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// langExtensions 各语言的默认源文件扩展名列表（无自定义 filter 时的扫描依据）。
var langExtensions = map[string][]string{
	"java": {".java"},
	"go":   {".go"},
	"c":    {".c", ".h"},
	// C++ 语言族按超集扫描：纯 C 源（.c）用 c grammar 解析，模板实现常放在
	// .inl/.ipp/.tpp，头文件另有 .hh/.hxx 变体；漏扫会在 C++ 仓库中丢失
	// 整个编译单元或模板定义。
	"cpp": {".cpp", ".hpp", ".cc", ".cxx", ".c", ".h", ".hh", ".hxx", ".inl", ".ipp", ".tpp"},
}
