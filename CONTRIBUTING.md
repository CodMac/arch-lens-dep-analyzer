# 贡献指南

感谢你愿意为 Arch-Lens-Dep-Analyzer 做贡献！本文说明开发环境、构建测试、提交规范与发布流程。

参与本项目即表示你同意遵守 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)。

## 开发环境

- **Go 1.25.2 或更高版本**（见 `go.mod`）
- **CGO 必须开启**：`CGO_ENABLED=1`
- **C 编译器**：tree-sitter 通过 cgo 编译内置 C 源码
  - Linux / macOS：`gcc` 或 `clang`
  - Windows：mingw-w64（如 MSYS2 的 `mingw-w64-x86_64-gcc`），并确保 `gcc` 在 `PATH` 中

验证环境：

```bash
go version
gcc --version      # Windows 上为 gcc.exe --version
go env CGO_ENABLED # 应为 1
```

## 构建

```bash
CGO_ENABLED=1 go build -o arch-lens-dep-analyzer ./cmd/analyzer
```

也可以直接安装到 `GOBIN`（二进制名为 `analyzer`）：

```bash
CGO_ENABLED=1 go install ./cmd/analyzer
```

## 测试

```bash
# 全部单元测试（含 e2e）
go test ./...

# 按语言
go test ./x/java/...
go test ./x/cpp/...

# 跳过 e2e 黄金快照（本地基线未刷新时使用）
go test -skip 'TestE2EGolden' ./...
```

### e2e 黄金快照策略

`x/java/testdata/e2e/` 与 `x/cpp/testdata/e2e/` 下的 `.golden.jsonl` **仅由维护者在发版前统一刷新**，功能/修复提交不包含 golden 变更。贡献者本地如因解析行为变化导致 e2e 失败：

```bash
# 仅在本地刷新，便于继续开发；不要提交
go test ./x/java/test -run TestE2EGolden -update
go test ./x/cpp/test -run TestE2EGolden -update
```

CI 在基线刷新前使用 `-skip 'TestE2EGolden'` 运行。

## 代码风格

- 提交前运行 `gofmt -w`，并保证 `gofmt -l .` 无输出。
- 运行 `go vet ./...`。
- 遵循现有分层：`cmd → engine → core → model`；语言实现放在 `x/{lang}/`，不要反向依赖。
- 新增语言或 SPI 能力时，先更新 `docs/` 对应文档（见 [language-extension.md](docs/language-extension.md)）。

## 提交规范

使用 [Conventional Commits](https://www.conventionalcommits.org/)：

```
<type>(<scope>): <subject>

<body>
```

- `type`：`feat` / `fix` / `test` / `docs` / `refactor` / `perf` / `build` / `ci` / `chore`
- `scope`：`java` / `cpp` / `engine` / `core` / `output` / `docs` 等
- 一个提交只做一件事；修复附带回归测试（测试可单独提交）。
- 不要在提交中包含 `testdata/e2e/*.golden.jsonl`。

## Pull Request

1. Fork 并基于 `main` 建分支（如 `fix/java-typeuse-annotation`）。
2. 补充/更新测试，保证 `go test ./...` 通过（或说明 e2e 需维护者刷新）。
3. 更新相关文档与 `CHANGELOG.md` 的 `Unreleased`（如适用）。
4. 填写 PR 模板，说明动机、改动与验证方式。
5. 维护者会进行 Review；合并前 CI 必须通过。

发现安全问题请勿开公开 Issue，按 [SECURITY.md](SECURITY.md) 私密报告。

## 发布

版本遵循 [Semantic Versioning](https://semver.org/)，发布流程见 [RELEASING.md](RELEASING.md)。
