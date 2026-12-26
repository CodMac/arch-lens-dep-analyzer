# 耗时统计（Profiling）

分析器内置分阶段 / 子步骤 / 文件级耗时采集，用于定位性能瓶颈，判断是 CPU 密集计算还是 IO / 等待空转。

## 启用

```bash
./analyzer -lang cpp -path ./caffe -level 0 -jobs 12 -out-dir ./out -profile
```

`-profile` 关闭时（默认）不采集，输出与行为完全不变。

启用后：

- `summary/analysis_summary.json` 增加 `profile` 段；
- 生成 `profile/profile_files.jsonl`（每文件一行明细）；
- stderr 打印阶段耗时表、IO 放大、调度效率与 Top 慢文件。

## 指标模型

| 指标 | 含义 | 用途 |
|---|---|---|
| `wall_ms` | 实际经过时间 | 用户感知耗时 |
| `cpu_ms` | 进程 user+sys 时间增量 | 与 wall 对比判断 CPU 饱和度 |
| `cpu_ratio` | `cpu_ms / wall_ms` | 接近并发数 → CPU 已跑满 |
| `schedulers.<stage>.efficiency` | `Σfile_wall / (workers × stage_wall)` | 低 → worker 空闲 / 长尾 / 串行化 |
| `io.amplification` | `read_bytes / unique_bytes` | > 1 表示同一文件被重复读取 |
| `parse_count` | 单文件被 tree-sitter 解析的次数 | 条件编译多分支导致的解析放大 |
| `queue_wait_ms` | 任务开始 - 阶段开始 | 排队等待调度的时间 |
| `lines` | 文件物理行数 | 规模基线，与耗时/元素做归一化对比 |
| `code_lines` | 去空白后非空行数 | 排除空行后的有效代码规模 |

## 采集层级

```
L0 CLI      scan / analyze / export / total
L1 Stage    collector / binder / extractor / linker / noise_filter
L2 SubStep  collector.prepare / collector.parse / collector.collect
            collector.normalize / collector.register
            parse.eol / parse.macro_norm / parse.project
            parse.raw / parse.projected / parse.alt / parse.alt_norm
            collect.file_elem / collect.top_level / collect.definitions
            collect.raw_tree / collect.alt_tree / collect.enrich / collect.summary
            extract.hierarchy / extract.structural / extract.actions / extract.capture
L3 File     bytes / lines / code_lines / read / parse / collect / extract / queue_wait / parse_count
```

语言实现通过可选接口上报子步骤，未实现时引擎只记录整体 wall time：

- `core.TracedParser.ParseFileTraced`
- `core.TracedCollector.CollectDefinitionsTraced`
- `core.TracedExtractor.ExtractTraced`

## 判读方法

1. **看总览**：`cpu_ratio` 接近 `jobs` → CPU 饱和；远小于 `jobs` 且调度效率低 → 等待 / 长尾。
2. **看阶段占比**：`share` 最大的阶段即主瓶颈。
3. **看子步骤**：阶段内耗时最高的子步骤。例如 `collect.alt_tree` 高说明条件编译多分支回补成本大；`extract.actions` 高说明动作解析/符号查找是热点。
4. **看文件长尾**：`top_slow_files` 中单文件 `parse_count` 异常大（如 78）说明该文件触发了大量分支重解析；单文件 `extract_ms` 远高于同规模文件说明解析器在该文件上退化。
5. **看 IO**：`amplification ≈ 2` 说明宏预扫与正式解析各读一遍全部源码。
6. **看调度效率**：单文件长尾会拉低整体效率——一个 worker 卡在大文件上，其余 worker 提前空闲。

## 已知成本点（caffe 实测）

295 文件、`-jobs 12`、`-level 0`：

- 总耗时约 6m54s，CPU/wall ≈ 1.32（12 worker 远未跑满）。
- `extractor` 占 68.9%，其中 `extract.actions` 是主热点。
- `collector` 占 27.5%，其中 `collect.alt_tree` + `parse.alt` 合计约 96s。
- `src/gtest/gtest.h` 单文件 `parse_count=78`、总耗时约 386s，是典型长尾。
- IO 放大 2.00x（宏预扫 + 正式解析各读一遍）。

## 实现位置

| 文件 | 职责 |
|---|---|
| `profile/profile.go` | Recorder / Trace / Report 聚合 |
| `profile/io.go` | `ReadFile` 包装与 IO 计数 |
| `profile/cpu_*.go` | 跨平台进程 CPU 时间（Windows `GetProcessTimes`，Unix `getrusage`） |
| `engine/pipeline.go` | 阶段 wall + CPU |
| `engine/collector_stage.go` | 文件级 parse/collect、prepare/normalize/register、queue wait |
| `engine/extractor_stage.go` | 文件级 extract 与临时字段清理 |
| `core/trace.go` | 语言可选 Traced 接口 |
| `x/cpp/*` | C++ parser/collector/extractor 子步骤埋点 |
