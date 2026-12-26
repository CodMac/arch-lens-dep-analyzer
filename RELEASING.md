# 发布流程（RELEASING）

本文是 Arch-Lens-Dep-Analyzer 的完整发版方案，覆盖版本策略、质量门禁、发布流水线、打 Tag、发布后验证与补救。

## 决策记录

| 事项 | 决策 |
| --- | --- |
| 许可证 | MIT，Copyright (c) 2026 CodMac |
| 首个版本 | **`v0.1.0`**（推荐；如承诺 API 稳定可改为 `v1.0.0`） |
| 发布形态 | 源码 + 多平台预编译二进制 + `checksums.txt` |
| e2e golden | **不随功能/修复提交**；由维护者在发版前统一刷新 |
| Phase 0（工作树收尾） | 当前暂缓；**打 Tag 前必须完成** |

## 0. 发版前置条件（Definition of Done）

打 Tag 前必须全部满足：

- [ ] `git status` 干净（无未提交改动、无未跟踪的源码/测试文件）
- [ ] `main` 与 `origin/main` 同步
- [ ] 干净 clone 上 `CGO_ENABLED=1 go build ./...`、`go vet ./...`、单测通过
- [ ] 已提交 e2e golden 刷新（见 §3.3）
- [ ] CI 在 `linux / macos / windows` 三平台全绿
- [ ] `LICENSE`、`CHANGELOG.md`、`SECURITY.md`、`CONTRIBUTING.md` 就绪
- [ ] 版本号、Release Notes、发布物清单已确认
- [ ] `v*` tag 保护、`main` 分支保护已开启

## 1. 版本与兼容性策略

采用 [Semantic Versioning](https://semver.org/)：

- **MAJOR**：Go 公开 API 不兼容变更，或 JSONL 契约/`schema_version` 破坏性变更
- **MINOR**：新增语言、关系类型、向后兼容的能力
- **PATCH**：向后兼容的缺陷修复、性能优化、文档修正

首个版本建议 `v0.1.0`：项目尚无历史 tag，Go 包 API 与 `schema_version=1` 仍可能演进；预 1.0 版本允许在不升 MAJOR 的前提下调整。当连续两个 MINOR 版本无破坏性变更后，再发布 `v1.0.0`。

`schema_version` 与 `docs/qn-format.md` 的变更必须在 `CHANGELOG.md` 与 Release Notes 中显式声明。

## 2. CI 质量门禁（Phase 2）

已落地：`.github/workflows/ci.yml`（三平台测试 + govulncheck + advisory lint）、`.github/workflows/codeql.yml`、`.github/dependabot.yml`。其中 `golangci-lint` 初始为 advisory（`continue-on-error: true`），基线清理后改为阻断。

### 2.1 测试矩阵

| 维度 | 值 |
| --- | --- |
| OS | `ubuntu-latest` / `macos-latest` / `windows-latest` |
| Go | `1.25.x`（与 `go.mod` 一致） |
| CGO | `CGO_ENABLED=1` |

tree-sitter 通过 cgo 编译内置 C 源码，三平台都必须提供 C 编译器：

- Linux：`build-essential`
- macOS：Xcode Command Line Tools（runner 自带）
- Windows：`msys2/setup-msys2` + `mingw-w64-x86_64-gcc`，并将 `mingw64/bin` 加入 `PATH`

### 2.2 `ci.yml` 步骤

```yaml
name: ci
on:
  push:
    branches: [main]
  pull_request:
jobs:
  test:
    strategy:
      fail-fast: false
      matrix:
        os: [ubuntu-latest, macos-latest, windows-latest]
    runs-on: ${{ matrix.os }}
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
          cache: true
      # Windows: 安装 mingw-w64 并设置 CC
      - run: go mod verify
      - run: gofmt -l .        # 需为空
      - run: go vet ./...
      - run: go test ./...     # 含 e2e（golden 已随发布提交）
      # 可选：go test -race ./...
```

> e2e golden 已随发布提交，CI 与本地均运行全量测试；若某次发版未刷新 golden，需在 Release Notes 说明并临时跳过 `TestE2EGolden`。

### 2.3 其他门禁

- `golangci-lint run`（至少 `govet` / `staticcheck` / `ineffassign` / `unused`）
- `govulncheck ./...`
- CodeQL（Go）
- Dependabot（Go modules + GitHub Actions）
- 分支保护：`main` 需 PR + CI 通过；`v*` Tag 禁止删除/移动

## 3. 版本注入与变更记录（Phase 3）

已落地：`cmd/analyzer/version.go`（`version` / `commit` / `date` + `-version`）与根目录 `CHANGELOG.md`。

### 3.1 版本注入

新增 `cmd/analyzer/version.go`：

```go
package main

var (
    version = "dev"
    commit  = "none"
    date    = "unknown"
)
```

构建时注入：

```bash
CGO_ENABLED=1 go build -trimpath -buildvcs=true \
  -ldflags "-s -w \
    -X main.version=v0.1.0 \
    -X main.commit=$(git rev-parse --short HEAD) \
    -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o analyzer ./cmd/analyzer
```

新增 `-version` 参数并输出三要素。`analysis_summary.json` 的 `schema_version` 与工具版本相互独立。

### 3.2 CHANGELOG

采用 [Keep a Changelog](https://keepachangelog.com/) 结构：

```markdown
# Changelog

## [Unreleased]

## [0.1.0] - 2026-XX-XX

### Added
- Java / C / C++ 静态依赖分析（16 类关系、五阶段流水线、JSONL 输出）
- 三层测试与 e2e 黄金回归

### Known Limitations
- `var` 局部变量不推断类型
- 外部/基本类型关系按 LevelBalanced 过滤
- ...
```

首次发布建议人工整理（而非全自动生成），突出能力边界与 `schema_version`。

### 3.3 e2e golden 策略

- 日常功能/修复提交**不包含** `testdata/e2e/*.golden.jsonl`。
- 发版前由维护者统一刷新，并作为一个**独立的测试提交**（例如 `test(e2e): refresh golden baseline for v0.1.0`）纳入发布。
- e2e golden 刷新后，CI 与本地验证均运行全量测试；若某次发版未刷新，需在 Release Notes 中说明 e2e 基线状态。

## 4. 发布流水线（Phase 4）

已落地：`.github/workflows/release.yml`（`push: tags: ['v*']` 或 `workflow_dispatch` 触发；5 个平台原生构建、打包、生成 `checksums.txt`，并通过 `gh` 创建/更新 GitHub Release；RC 版本自动标记 pre-release）。

由于 **CGO 不可纯交叉编译**，二进制必须在目标平台原生构建。

### 4.1 目标矩阵

| OS | Arch | Runner | 产物 |
| --- | --- | --- | --- |
| linux | amd64 | `ubuntu-24.04` | `analyzer_v0.1.0_linux_amd64.tar.gz` |
| linux | arm64 | `ubuntu-24.04-arm` | `..._linux_arm64.tar.gz` |
| darwin | amd64 | `macos-13` | `..._darwin_amd64.tar.gz` |
| darwin | arm64 | `macos-13`（交叉编译） | `..._darwin_arm64.tar.gz` |
| windows | amd64 | `windows-2022` + mingw | `..._windows_amd64.zip` |

> 私有仓库不支持 macOS arm64 托管 runner（`macos-14` 会报 `configuration not supported`），因此 darwin/arm64 在 Intel 的 `macos-13` 上以 `GOARCH=arm64` + `CC=clang -arch arm64` 交叉编译。`macos-13` 队列较慢属于 GitHub 容量限制。

### 4.2 产物内容

- 二进制：`analyzer`（Windows 为 `.exe`）
- `LICENSE`、`README.md`
- `checksums.txt`（SHA256，覆盖全部发布物）
- 可选：SBOM（syft / SPDX）、`cosign` 签名、GitHub build provenance attestation

### 4.3 `release.yml` 实现要点

- 触发：`push: tags: ['v*']` 或 `workflow_dispatch`
- 权限最小化：`contents: write`（创建 Release）、`id-token: write`（provenance）
- 每个矩阵 job：`CGO_ENABLED=1` 构建 → 打包 → 上传 artifact
- 汇总 job：下载全部 artifact → 生成 `checksums.txt` → 创建 GitHub Release
- 使用 `GITHUB_TOKEN`，不要使用个人 PAT；Actions 按 SHA 固定版本（进阶）
- 可选：用 GoReleaser 负责打包/发布，但构建仍需在原生 runner 上完成

## 5. 打 Tag 与 GitHub Release（Phase 5）

签名配置与验签步骤见 [TAG_SIGNING.md](TAG_SIGNING.md)（GPG / SSH 两种方式）。

```bash
# 1) 确认在发布提交上
git checkout main
git pull --ff-only origin main
git status --short          # 必须为空

# 2) 打签名 tag（GPG；无 GPG 可用 SSH 签名）
git tag -s v0.1.0 -m "analyzer v0.1.0"

# 3) 推送 main 与 tag
git push origin main
git push origin v0.1.0
```

GitHub Release：

- 标题：`v0.1.0`
- Notes：从 `CHANGELOG.md` 的 `[0.1.0]` 整理，包含 Added / Fixed / Known Limitations / 升级说明
- 勾选 `Set as the latest release`
- 附上全部二进制、`checksums.txt`、SBOM

## 5.1 重新发布已存在版本（如 `v0.1.0`）

重新发布同一版本号意味着**移动 tag**，必须谨慎。先判断该 tag 是否已被消费：

- **未被消费**（未推送到远端，或已推送但未被 Go module proxy 缓存、无下游引用）：
  可本地删除后重建并重新签名推送：
  ```bash
  git tag -d v0.1.0
  git push origin :refs/tags/v0.1.0   # 仅在确认未被消费时执行
  git tag -s v0.1.0 -m "analyzer v0.1.0"
  git tag -v v0.1.0
  git push origin v0.1.0
  ```
- **已被消费**（proxy 已缓存 / 下游已依赖）：**不要移动 tag**，改为发布新的 PATCH（如 `v0.1.2`），并在 Release Notes 中说明原因与差异。

重发前的额外要求：

- [ ] 刷新 e2e golden，并作为独立测试提交纳入本次重发。
- [ ] `CHANGELOG.md` 的 `[0.1.0]` 日期更新为重发日期，并注明「重新发布」。
- [ ] README / 文档中的版本与示例日期同步。
- [ ] 若 GitHub Release 已存在，确认 `release` 工作流会更新资产；必要时手动编辑 Notes 标注「重新发布（内部结构收敛，行为不变）」。

## 6. 发布后验证（Phase 6）

- [ ] 从 GitHub Release 下载各平台产物，校验 SHA256
- [ ] 干净环境模块安装：

  ```bash
  GOBIN=/tmp/bin CGO_ENABLED=1 \
    go install github.com/CodMac/arch-lens-dep-analyzer/cmd/analyzer@v0.1.0
  ```

- [ ] 用发布二进制分别跑一个 Java 与 C++ 样例，确认 `analysis_summary.json` 的 `schema_version` 与输出结构
- [ ] 确认 `go list -m -versions github.com/CodMac/arch-lens-dep-analyzer` 可见新版本
- [ ] 更新 README 徽章与文档中的最新版本号
- [ ] 发布公告；观察 Issue/安全报告 1–2 周

## 7. 回滚与补救

- **不要删除或移动已被消费的 tag**（会破坏模块代理与校验和）。
- 发布物有误：先撤销 Release 的可见性，再发布新的 PATCH 版本。
- 安全或严重缺陷：按 [SECURITY.md](SECURITY.md) 协调披露，并尽快发布 PATCH。

## 8. 发版检查清单（单页）

- [ ] 版本号确定（`v0.1.0`）
- [ ] 若为重发：确认该 tag 是否已被消费，按 §5.1 选择「移动 tag」或「改发 PATCH」
- [ ] CHANGELOG 更新、日期正确（重发需注明「重新发布」）
- [ ] 干净 clone 三平台 CI 绿
- [ ] e2e golden 已刷新或 CI 已跳过并记录
- [ ] LICENSE / SECURITY / CONTRIBUTING / README 就绪
- [ ] 二进制矩阵构建成功、checksums 校验通过
- [ ] tag 已签名、Release 已发布并标记 Latest
- [ ] `go install ...@v0.1.0` 与样例 smoke test 通过
