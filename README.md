# Arch-Lens-Dep-Analyzer

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Go Version](https://img.shields.io/github/go-mod/go-version/CodMac/arch-lens-dep-analyzer)](go.mod)
[![Latest Release](https://img.shields.io/github/v/release/CodMac/arch-lens-dep-analyzer?sort=semver)](https://github.com/CodMac/arch-lens-dep-analyzer/releases)
[![CI](https://github.com/CodMac/arch-lens-dep-analyzer/actions/workflows/ci.yml/badge.svg)](https://github.com/CodMac/arch-lens-dep-analyzer/actions/workflows/ci.yml)

**Arch-Lens-Dep-Analyzer** 是一款基于 **tree-sitter** 的多语言静态架构依赖分析引擎。它读取源码文件，解析出代码元素（类、方法、字段、变量等）及其之间的依赖关系（调用、创建、使用、赋值、继承、实现、泛型、闭包捕获等），以 JSONL 形式输出，用于架构可视化、依赖审计与演化追踪。

当前已支持 **Java** 与 **C/C++** 两类语言实现（C 与 C++ 共用同一套 SPI 链），设计文档位于 [docs/](docs/overview.md)，含架构、数据模型、流水线、动作解析、测试体系与语言扩展等专题。

---

## 核心能力

* **16 类依赖关系**：Contain / Import / Extend / Implement / Friend / Call / Create / Assign / Use / Capture / TypeArg / Parameter / Return / Throw / Annotation / Cast，经 `Mores` 字典提供细粒度元数据（见[数据模型速查](#依赖关系速查)）。其中 Annotation 为 Java 专属，Friend 为 C++ 专属。
* **多阶段消解管线**：Collector → Binder → Extractor → Linker → NoiseFilter 五阶段，阶段间经 `EngineContext` 传递数据，Collector / Extractor 文件级并行（见 [pipeline.md](docs/pipeline.md)）。
* **三段式动作解析**：NodeContextResolver → ExpressionSegmenter → ChainResolver，从 AST 动作节点推导目标符号，含继承链回溯、重载打分、泛型元素传播与断链兜底（见 [action-resolution.md](docs/action-resolution.md)）。
* **C/C++ 统一实现**：C 与 C++ 共用 `x/cpp/`，Parser 按扩展名选 grammar；支持声明/定义双元素与 `ImplLink` 配对、条件编译全分支保留、函数指针字段（方法槽 + 间接调用）、类外/跨文件定义、命名空间/模板/运算符重载（见 [languages/cpp.md](docs/languages/cpp.md)）。
* **闭包捕获**：Lambda / 匿名类对外部变量的捕获（`capture_depth`、`is_effectively_final`）。
* **语法糖合成**：Record 组件/访问器/构造器、枚举 `values()`/`valueOf()`、Lombok 系列（`@Data`/`@Builder`/`@Slf4j` 等）。
* **SPI 多语言扩展**：core 定义契约、各语言经注册表接入（见 [language-extension.md](docs/language-extension.md)）。
* **三层测试 + 黄金回归**：collector / resolver / extractor 三层单测 + e2e 黄金基线（见 [testing.md](docs/testing.md)）。

---

## 架构总览

六层架构，依赖方向严格自上而下（cmd → engine → core → model），语言无关的 `core` 层不依赖任何 AST 库，语言实现通过 SPI 接入（见 [architecture.md](docs/architecture.md)）：

```
cmd/analyzer        CLI 入口（薄层：参数解析、文件扫描、调用引擎）
engine/             流水线编排（五阶段 Stage 抽象 + 并发调度）
core/               核心 SPI（语言注册表 + 各阶段接口 + AST 抽象 + astutil/textutil）
model/              数据模型（纯数据结构，零依赖）
x/{lang}/           语言实现（collector/binder/extractor/... 经 SPI 注册）
output/             导出器（jsonl）
docs/               设计文档
```

语言解析工具按职责分层：Java 的文本清洗、模型访问、JDK 知识、度量与类型/继承解析分别位于 `x/java/types`、`modelutil`、`jdk`、`metrics`、`resolve`；C++ 的字节级扫描原语统一在 `x/cpp/scan`；跨语言且口径不同的 AST/文本辅助收敛到 `core/astutil` 与 `core/textutil`，差异以显式参数表达。

引擎将「文件 → 关系」处理流程抽象为**五阶段流水线**（见 [pipeline.md](docs/pipeline.md)）：

```
Collector → Binder → Extractor → Linker → NoiseFilter
  并行收集     符号绑定     并行提取     层级拓扑     三级降噪
```

---

## 依赖关系速查

引擎可识别并提取以下维度的依赖关系，细粒度元数据由 `Mores` 字典承载（完整规范见 [data-model.md](docs/data-model.md)）：

| 关系类型 | 说明 |
| --- | --- |
| **Contain** | 拓扑包含关系（包、文件、成员） |
| **Import** | 源码级导入依赖 |
| **Extend** | 类/接口继承、匿名类实现接口 |
| **Implement** | 类实现接口 |
| **Friend** | C++ 友元：类授予类/函数访问权限 |
| **Call** | 方法调用、构造函数、方法引用 |
| **Create** | 对象实例化、数组创建 |
| **Assign** | 变量赋值、复合赋值、自增减 |
| **Use** | 标识符引用、字段访问 |
| **Capture** | 闭包捕获：Lambda 引用外部变量 |
| **TypeArg** | 泛型参数依赖 |
| **Parameter** | 方法形参类型依赖 |
| **Return** | 方法返回值类型依赖 |
| **Throw** | 异常抛出（声明或主动抛出） |
| **Annotation** | 注解引用 |
| **Cast** | 类型转换、Instanceof 检查 |

---

## 语言支持

| 语言 | 状态 | 默认扩展名 | 说明 |
| --- | --- | --- | --- |
| Java | ✅ 已落地 | `.java` | 15 类关系 + 语法糖，能力边界见 [languages/java.md](docs/languages/java.md) |
| C | ✅ 已落地 | `.c` / `.h` | 与 C++ 共用 `x/cpp/`，注册为 `core.LangC` |
| C++ | ✅ 已落地 | `.cpp` / `.hpp` / `.cc` / `.cxx` / `.h` | 全部 SPI + 声明/定义配对、条件编译、函数指针方法槽，能力边界见 [languages/cpp.md](docs/languages/cpp.md) |
| Go | 🚧 已声明未实现 | `.go` | `core` 已有 `LangGo` 常量，`x/go/` 尚未落地，推进计划见 [roadmap.md](docs/roadmap.md) |

---

## 快速开始

### 环境要求

- **Go 1.25.2+**（见 `go.mod`）
- **CGO 开启**：`CGO_ENABLED=1`
- **C 编译器**：tree-sitter 通过 cgo 编译内置 C 源码，无需单独安装 tree-sitter 动态库
  - Linux：`gcc` / `cc`
  - macOS：Xcode Command Line Tools
  - Windows：mingw-w64（如 MSYS2 的 `mingw-w64-x86_64-gcc`），并确保 `gcc` 在 `PATH` 中

### 安装

#### 方式一：预编译二进制（推荐）

从 [Releases](https://github.com/CodMac/arch-lens-dep-analyzer/releases) 下载对应平台的压缩包，解压后得到 `analyzer`（Windows 为 `analyzer.exe`），直接运行即可；使用随包的 `checksums.txt` 校验完整性。

#### 方式二：`go install`

```bash
CGO_ENABLED=1 go install github.com/CodMac/arch-lens-dep-analyzer/cmd/analyzer@latest
# 安装后的二进制名为 analyzer
```

#### 方式三：源码构建

```bash
# 克隆项目
git clone https://github.com/CodMac/arch-lens-dep-analyzer.git
cd arch-lens-dep-analyzer

# 下载依赖
go mod download

# 编译 CLI 工具
CGO_ENABLED=1 go build -o analyzer ./cmd/analyzer
```

查看构建版本：

```bash
./analyzer -version
# analyzer v0.1.0 (commit abc1234, built 2026-12-26T00:00:00Z)
```

发布构建通过 `-ldflags -X` 注入 `version` / `commit` / `date`，详见 [RELEASING.md](RELEASING.md)。

### 基础使用 (Usage)

Arch-Lens-Dep-Analyzer 提供命令行接口，支持多种输出格式和过滤等级。

#### 1. 基础 JSONL 导出

分析指定目录，并将结果导出为可供后续处理的 `jsonl` 格式：

```bash
# Java
./analyzer -path ./my-project -lang java -level 1 -out-dir ./result

# C/C++（C 用 -lang c；C++ 用 -lang cpp）
./analyzer -path ./my-cpp-project -lang cpp -level 1 -out-dir ./result
```

输出目录布局（`-out-dir` 未指定时默认为 `<源码根>/.archlen`）：

```
<out-dir>/
├── result/     # 分析结果
│   ├── element.jsonl
│   └── relation_{type}.jsonl
├── profile/    # 耗时诊断（仅 -profile）
│   └── profile_files.jsonl
└── summary/    # 运行概览与扫描清单
    ├── analysis_summary.json
    ├── scan_files.jsonl
    ├── scan_succeeded.jsonl
    └── scan_failed.jsonl
```

- `result/`：元素与关系。
- `summary/scan_files.jsonl`：参与扫描的候选文件。
- `summary/scan_succeeded.jsonl`：成功文件（含元素数、关系数、`collect_ms`/`extract_ms`/`duration_ms`）。
- `summary/scan_failed.jsonl`：失败文件（含失败阶段与错误信息）。
- `summary/analysis_summary.json`：任务概览（配置、文件/元素/关系计数、各阶段耗时、状态）。
- `profile/profile_files.jsonl`：每文件耗时明细（仅 `-profile` 时生成）。

#### 2. 核心参数说明

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-lang` | `java` | 分析的目标语言：`java` / `c` / `cpp`（`cpp` 覆盖 C++ 常见扩展名） |
| `-path` | `.` | 源码根路径 |
| `-level` | `1` | **过滤等级**：0(Raw), 1(Balanced), 2(Pure) |
| `-jobs` | CPU 核数 | 并发执行的任务数 |
| `-filter` | 按 `-lang` 扩展名生成 | 文件过滤正则（如 `cpp`：`.*\.(\.cpp|\.hpp|\.cc|\.cxx|\.h)$`） |
| `-exclude` | 空 | 排除文件/目录的正则，匹配相对源码根的 `/` 路径（如 `src/gtest/`） |
| `-out-dir` | `<源码根>/.archlen` | 输出根目录（其下自动创建 `result/profile/summary`） |
| `-strict` | `false` | 任一文件失败即返回非零退出码；默认 best-effort（跳过失败文件继续分析） |
| `-profile` | `false` | 采集阶段/子步骤/文件级耗时与 CPU、IO 指标，输出到 summary 与 `profile_files.jsonl` |
| `-version` | `false` | 输出构建版本（version / commit / date）并退出 |

---

## 文档索引

| 文档 | 内容 |
| --- | --- |
| [overview.md](docs/overview.md) | 设计总览：定位、目标、原则、分层 |
| [architecture.md](docs/architecture.md) | 分层架构详述：各层职责、依赖方向、模块清单 |
| [data-model.md](docs/data-model.md) | 数据模型：CodeElement / DependencyRelation / Mores / Location |
| [pipeline.md](docs/pipeline.md) | 五阶段流水线：Collector → Binder → Extractor → Linker → NoiseFilter |
| [action-resolution.md](docs/action-resolution.md) | 三段式动作解析：Context → Segment → Chain |
| [language-extension.md](docs/language-extension.md) | 语言扩展 SPI：注册表、接入新语言的步骤 |
| [languages/java.md](docs/languages/java.md) | Java 语言实现边界：能力清单、语法糖支持、已知限制 |
| [languages/cpp.md](docs/languages/cpp.md) | C/C++ 语言实现边界：元素/关系覆盖、声明-实现配对、条件编译、已知限制 |
| [roadmap.md](docs/roadmap.md) | 语言支持路标：现状矩阵、分阶段规划、范围边界 |
| [testing.md](docs/testing.md) | 测试体系：三层单测 + 黄金回归集 |
| [performance.md](docs/performance.md) | 耗时统计：分阶段/子步骤/文件级指标与判读方法 |
| [qn-format.md](docs/qn-format.md) | QN 格式规范：各元素 QN 形态、消歧规则、边界情况 |
| [RELEASING.md](RELEASING.md) | 发版流程：SemVer、质量门禁、发布物流水线、打 Tag 与发布后验证 |
| [CHANGELOG.md](CHANGELOG.md) | 版本变更记录（Keep a Changelog） |

---

## 测试

三层单元测试 + 端到端黄金回归集，详见 [testing.md](docs/testing.md)：

```bash
# 全部测试
go test ./...

# 仅 Java 层
go test ./x/java/...

# 仅 C/C++ 层（C 与 C++ 共用 x/cpp）
go test ./x/cpp/...

# 语言三层 + e2e 测试
go test ./x/java/test/...
go test ./x/cpp/test/...

# 更新 e2e 黄金快照
go test ./x/java/test -run TestE2EGolden -update
go test ./x/cpp/test/e2e -run TestE2EGolden -update
```

---

## 版本与兼容性

版本遵循 [Semantic Versioning](https://semver.org/)。`docs/qn-format.md` 与输出中的 `schema_version` 属于对外契约，破坏性变更会提升主版本号。变更记录见 [CHANGELOG.md](CHANGELOG.md)，完整发布流程见 [RELEASING.md](RELEASING.md)。

## 贡献与许可

* 欢迎提交 PR 增加新语言支持（如 Go, Python），接入步骤见 [language-extension.md](docs/language-extension.md)。
* 贡献前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md) 与 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)。
* 如果你发现特定 Java 语法糖或 C/C++ 语法结构未能解析，请提交 Issue 并附带代码片段；安全问题请按 [SECURITY.md](SECURITY.md) 私密报告。
* 本项目基于 [MIT License](LICENSE) 开源，Copyright (c) 2026 CodMac。
