# v0.1.0 打 Tag 操作手册（剩余步骤）

> 更新时间：2026-12-16
> 配套文档：[RELEASING.md](RELEASING.md)（完整发版方案）、[TAG_SIGNING.md](TAG_SIGNING.md)（签名操作指南）

## 0. 当前状态

| 项目 | 状态 |
| --- | --- |
| Phase 1 发版门面（LICENSE / SECURITY / CONTRIBUTING / CODE_OF_CONDUCT / README / .gitignore） | ✅ 已提交 |
| Phase 2 CI（`ci.yml` / `codeql.yml` / `dependabot.yml`） | ✅ 已提交，**尚未在远端运行过** |
| Phase 3 版本注入 + CHANGELOG | ✅ 已提交 |
| Phase 4 发布流水线（`release.yml`：5 平台构建 + checksums + Release） | ✅ 已实现（本地提交，未推送） |
| 本地领先 `origin/main` | 22+ 个提交（以 `git rev-list --count origin/main..main` 为准） |
| 远端 tag | 无 |
| e2e golden | 由你在发版前手动全量刷新并独立提交（默认按“已完成”处理） |
| 二进制品名 | 已统一为 `analyzer` |
| 本地代码/文档提交 | 由我完成；**未 push、未打 tag** |

---

## 1. 前置条件（全部由你完成）

### 1.1 e2e golden 刷新

发版前本地全量刷新，并作为一个独立测试提交纳入发布：

```bash
CGO_ENABLED=1 go test ./x/java/test -run TestE2EGolden -update
CGO_ENABLED=1 go test ./x/cpp/test -run TestE2EGolden -update

CGO_ENABLED=1 go test ./...

git add x/java/testdata/e2e/baseline.golden.jsonl x/cpp/testdata/e2e/baseline.golden.jsonl
git commit -m "test(e2e): refresh golden baseline for v0.1.0"
```

> 当前本地两个 golden 已有未提交修改，刷新时一并确认结果。

### 1.2 完成剩余代码优化并推送 main

```bash
git status --short          # 确认没有遗漏的发布文件
git push origin main
```

推送后到 GitHub Actions 观察首次 CI：

- [ ] `ubuntu-latest` / `macos-latest` / `windows-latest` 的 build、vet、`go test -skip TestE2EGolden` 全绿
- [ ] Linux `-race` 通过
- [ ] `govulncheck` 通过
- [ ] CodeQL 通过

如失败，把失败 job 日志发我，我来修；`golangci-lint` 当前是 advisory，不阻断。

### 1.3 配置 Tag 签名

按 [TAG_SIGNING.md](TAG_SIGNING.md) 操作（GPG 或 SSH 任选，推荐 GPG）：

- [ ] 生成或确认签名密钥
- [ ] 配置 `git config user.signingkey`（SSH 还需 `gpg.format=ssh`）
- [ ] 将公钥作为 Signing Key 上传到 GitHub
- [ ] 本地试签 `git tag -s` + `git tag -v` 通过
- [ ] 确认 `user.email` 是 GitHub 已验证邮箱

### 1.4 GitHub 仓库设置

- [ ] `main` 分支保护：要求 PR + CI 通过、禁止 force push、禁止删除
- [ ] `v*` Tag 保护：限制创建/删除/移动
- [ ] Actions 权限：允许 GitHub Actions；工作流默认权限设为只读（`release.yml` 已自行声明 `contents: write`）
- [ ] 开启 Dependabot alerts 与 private vulnerability reporting（对应 [SECURITY.md](SECURITY.md)）
- [ ] 确认 Actions 可使用 `ubuntu-24.04-arm` runner（公开仓库免费）
- [ ] 可选：仓库 Description / Topics / Social preview

---

## 2. 发布演练（RC）

正式版前先用 RC 验证 5 平台构建、校验和与 Release 创建：

```bash
git tag -s v0.1.0-rc.1 -m "analyzer v0.1.0-rc.1"
git push origin v0.1.0-rc.1
```

检查 GitHub Release：

- [ ] 5 个产物齐全：linux amd64/arm64、darwin amd64/arm64、windows amd64
- [ ] 附件含 `checksums.txt`
- [ ] RC 自动标记为 pre-release
- [ ] 解压任一产物，`./analyzer -version` 输出 `v0.1.0-rc.1` 且 commit/date 正确
- [ ] `sha256sum -c checksums.txt` 通过
- [ ] tag 页面显示 **Verified**

> RC 的 tag **不要删除或移动**（避免模块代理污染）。

---

## 3. 版本定格检查

```bash
git checkout main
git pull --ff-only origin main
git status --short          # 必须为空

CGO_ENABLED=1 go build ./...
CGO_ENABLED=1 go vet ./...
CGO_ENABLED=1 go test -skip 'TestE2EGolden' ./...
gofmt -l cmd core engine model output profile x   # 应为空
```

- [ ] `CHANGELOG.md` 的 `[0.1.0]` 发布日期与实际打 tag 日期一致（当前 `2026-12-16`，如跨天请同步修改）
- [ ] 版本号确认为 `v0.1.0`
- [ ] `schema_version=1` 与 `docs/qn-format.md` 无破坏性变更

---

## 4. 打正式签名 Tag

```bash
git tag -s v0.1.0 -m "analyzer v0.1.0"
git tag -v v0.1.0           # 本地验签
git push origin v0.1.0
```

推送后 `release` 工作流自动执行：5 平台构建 → 打包 → `checksums.txt` → 创建 GitHub Release。

---

## 5. 完善 GitHub Release

- [ ] 标题 `v0.1.0`
- [ ] Notes 使用 `CHANGELOG.md` 的 `[0.1.0]` 段落（工作流已自动提取，可在网页调整）
- [ ] 勾选 `Set as the latest release`
- [ ] 附件：5 个平台产物 + `checksums.txt`
- [ ] 可选：SBOM、`cosign` 签名、provenance attestation

---

## 6. 发布后验证

```bash
# 1) 校验和
sha256sum -c checksums.txt

# 2) 模块安装与版本
GOBIN=/tmp/bin CGO_ENABLED=1 \
  go install github.com/CodMac/arch-lens-dep-analyzer/cmd/analyzer@v0.1.0
/tmp/bin/analyzer -version
# 期望：analyzer v0.1.0 (commit ..., built ...)

# 3) 模块版本可见性
go list -m -versions github.com/CodMac/arch-lens-dep-analyzer
```

- [ ] 用发布二进制各跑一个 Java 与 C++ 样例，确认 `analysis_summary.json` 的 `schema_version` 与输出结构
- [ ] README 徽章/版本示例指向 `v0.1.0`
- [ ] 发布公告，观察 Issue / 安全报告 1–2 周

---

## 7. 回滚预案（备用）

- **不要删除或移动已被消费的 tag**（会破坏模块代理与 checksum 数据库）。
- 发布物有误：先撤销 Release 可见性，再发布新的 PATCH 版本（`v0.1.1`）。
- 安全或严重缺陷：按 [SECURITY.md](SECURITY.md) 协调披露并尽快发布 PATCH。

---

## 8. 我已完成/已准备好的内容

- **Phase 4 发布流水线** `.github/workflows/release.yml`：
  - 触发：`push: tags: ['v*']` + `workflow_dispatch`
  - 矩阵：linux amd64/arm64、darwin amd64/arm64、windows amd64，全部原生 CGO 构建
  - 版本注入：`main.version` / `main.commit` / `main.date`，构建后执行 `analyzer -version` 自检
  - 打包：二进制 + `LICENSE` + `README.md`，产物名 `analyzer_<version>_<os>_<arch>`
  - 汇总：生成 `checksums.txt`，从 `CHANGELOG.md` 提取对应版本 Notes，创建/更新 Release
  - RC 版本（含 `-`）自动标记 pre-release；重复运行会更新已有 Release 并覆盖附件
- **文档**：`RELEASING.md` 已更新 Phase 4 状态；新增 `TAG_SIGNING.md`；`CHANGELOG.md`、`README.md`、`CONTRIBUTING.md` 已就绪。
- **本地校验**：`go build ./...`、`go test ./cmd/analyzer/...`、`gofmt` 通过；`analyzer -version` 输出正确。
- **未执行**：没有 push 任何代码，没有创建任何 tag，没有改动远端。

---

## 9. 建议时间线

| 时间 | 事项 | 负责 |
| --- | --- | --- |
| 代码优化完成后 | 刷新 golden + 推送 main | 你 |
| 推送后 | 观察并修复 CI 首跑问题 | 你 + 我 |
| CI 全绿后 | 配置签名 + 仓库保护规则 | 你 |
| Day 1 | 推送 `v0.1.0-rc.1` 演练发布流水线 | 你 |
| Day 1 | 版本定格检查 | 我 + 你 |
| Day 2 | 打 `v0.1.0` 正式 tag → 发布 Release | 你 |
| Day 2 | 发布后验证与公告 | 你 + 我 |

---

## 10. 执行顺序速查

1. 刷新 e2e golden 并提交
2. 完成代码优化 → `git push origin main`
3. CI 三平台全绿
4. 配置签名（[TAG_SIGNING.md](TAG_SIGNING.md)）+ GitHub 保护规则
5. 推 `v0.1.0-rc.1` 演练
6. 版本定格检查
7. 推 `v0.1.0` 正式 tag
8. 完善 Release Notes
9. 发布后验证
