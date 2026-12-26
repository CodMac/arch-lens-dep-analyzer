# Tag 签名操作指南（v0.1.0）

> 适用环境：Windows 11 + Git Bash　GnuPG 2.4.5　Git 2.x
> 本机现状（已检查）：`gpg` 与 `ssh-keygen` 可用；`user.signingkey`、`gpg.format`、`tag.gpgsign` 均未配置；已有认证用 SSH 密钥 `~/.ssh/id_rsa.pub`。
> 配套文档：[RELEASING.md](RELEASING.md)

签名 tag 的作用：让 GitHub 对 tag 显示 **Verified**，并让下游可以 `git tag -v` 校验发布来源。GPG 与 SSH 两种方式任选其一，**推荐 GPG**（验证链路最通用）。

---

## 0. 前置检查

```bash
git config --get user.name
git config --get user.email
git config --get user.signingkey
git config --get gpg.format
gpg --version
```

注意事项：

- `user.email` 必须是 **GitHub 账号已验证的邮箱**，否则 tag 即使签名成功也只会显示 Unverified。
- 当前本机 `user.email = machao100@h-partners.com`，请先确认该邮箱已添加到 GitHub 账号并完成验证（GitHub → Settings → Emails）。
- 签名私钥只留在本机，不要提交到仓库，也不要放进 CI secrets（CI 不需要签名 tag）。

---

## 1. 推荐方案：GPG 签名

### 1.1 生成 GPG 密钥（如已有可跳过）

```bash
gpg --full-generate-key
```

交互选择建议：

- 密钥类型：`RSA and RSA`（或 `ECC (sign and encrypt)`）
- 密钥长度：`4096`
- 有效期：`2y`（到期前可续期）
- Real name：与 Git 提交身份一致（如 `machao`）
- Email：**必须与 GitHub 已验证邮箱一致**
- Passphrase：设置强口令并妥善保存

查看密钥：

```bash
gpg --list-secret-keys --keyid-format=long
```

输出中 `sec   rsa4096/ABCDEF1234567890` 的 `ABCDEF1234567890` 即 KEY_ID。

### 1.2 配置 Git 使用该密钥

```bash
git config --global user.signingkey ABCDEF1234567890

# 可选：默认对所有 tag 签名
git config --global tag.gpgsign true
```

Windows / Git Bash 下如遇 `gpg: signing failed: Inappropriate ioctl for device`：

```bash
export GPG_TTY=$(tty)
# 建议写入 ~/.bashrc 持久化
echo 'export GPG_TTY=$(tty)' >> ~/.bashrc
```

### 1.3 上传公钥到 GitHub

```bash
gpg --armor --export ABCDEF1234567890
```

复制输出（含 `-----BEGIN PGP PUBLIC KEY BLOCK-----`），到：

**GitHub → Settings → SSH and GPG keys → New GPG key**，粘贴保存。

### 1.4 本地试签与验签

```bash
git tag -s v0.1.0-rc.1 -m "analyzer v0.1.0-rc.1"
git tag -v v0.1.0-rc.1
```

`git tag -v` 输出 `Good signature` 即成功。

---

## 2. 备选方案：SSH 签名

> 认证用 `id_rsa` 不建议复用为签名密钥，建议生成专用签名密钥，避免 GitHub 上“密钥已被使用”的冲突。

### 2.1 生成专用签名密钥

```bash
ssh-keygen -t ed25519 -C "machao100@h-partners.com" -f ~/.ssh/id_ed25519_signing
```

### 2.2 上传公钥到 GitHub

```bash
cat ~/.ssh/id_ed25519_signing.pub
```

到 **GitHub → Settings → SSH and GPG keys → New SSH key**，**Key type 选择 `Signing Key`**，粘贴保存。

> 注意：类型必须选 Signing Key，而不是 Authentication Key。

### 2.3 配置 Git

```bash
git config --global gpg.format ssh
git config --global user.signingkey ~/.ssh/id_ed25519_signing.pub

# 可选：默认对所有 tag 签名
git config --global tag.gpgsign true
```

### 2.4 配置本地验签（allowed_signers）

```bash
echo "machao100@h-partners.com $(cat ~/.ssh/id_ed25519_signing.pub)" >> ~/.ssh/allowed_signers
git config --global gpg.ssh.allowedSignersFile ~/.ssh/allowed_signers
```

### 2.5 本地试签与验签

```bash
git tag -s v0.1.0-rc.1 -m "analyzer v0.1.0-rc.1"
git tag -v v0.1.0-rc.1
```

---

## 3. 正式打 Tag 与推送

确认当前在发布提交且工作树干净：

```bash
git checkout main
git pull --ff-only origin main
git status --short          # 必须为空

git tag -s v0.1.0 -m "analyzer v0.1.0"
git tag -v v0.1.0           # 本地验签
git push origin v0.1.0
```

推送后 `release` 工作流自动执行；在 GitHub 的 **Tags** 页面确认 `v0.1.0` 显示 **Verified**。

### 3.1 重新签名已存在 Tag（重发，如 `v0.1.0`）

若 tag 已存在、需随「重新发布」指向新提交，先按 [RELEASING.md](RELEASING.md) §5.1 判断是否已被消费：

- **未被消费**（未推送，或已推送但未被 Go module proxy 缓存 / 无下游引用）：
  ```bash
  git tag -d v0.1.0
  git push origin :refs/tags/v0.1.0   # 仅在确认未被消费时执行
  git tag -s v0.1.0 -m "analyzer v0.1.0"
  git tag -v v0.1.0                   # 本地验签
  git push origin v0.1.0
  ```
- **已被消费**：**不要移动 tag**，改发新的 PATCH 版本（如 `v0.1.2`）并签名。

重签后到 GitHub **Tags** 页面确认新 tag 重新显示 **Verified**；旧签名随旧提交失效属预期。

---

## 4. GitHub 显示 Verified 的条件

- 签名密钥（GPG 公钥或 SSH Signing Key）已添加到 **同一个 GitHub 账号**；
- 签名身份中的邮箱是该账号的**已验证邮箱**；
- tag 是 annotated + signed（`git tag -s`），而不是 lightweight tag；
- 本地 `git tag -v` 能通过。

---

## 5. 常见问题

| 现象 | 原因与处理 |
| --- | --- |
| `gpg: signing failed: Inappropriate ioctl for device` | Git Bash 无 TTY：`export GPG_TTY=$(tty)` |
| `error: gpg failed to sign the data` | passphrase 输入失败或 pinentry 不可用；重试并确认 `GPG_TTY` |
| GitHub 显示 Unverified | 公钥未上传 / 邮箱未验证 / 密钥属于其他账号 |
| `gpg: no default secret key` | `user.signingkey` 未配置或 KEY_ID 错误 |
| SSH 签名报 `incorrect signature` | `user.signingkey` 应指向 **公钥** 路径；`allowed_signers` 邮箱需与签名身份一致 |
| GitHub 提示 “Key already in use” | 认证密钥与签名密钥冲突，按 §2.1 生成专用签名密钥 |

---

## 6. 安全与规则

- **不要删除或移动已被消费的 tag**（会破坏 Go module proxy 与 checksum 数据库）。
- 私钥不要提交、不要上传、不要放入 CI；CI 只负责构建，不负责签名。
- 建议备份私钥（GPG：`gpg --export-secret-keys --armor <KEY_ID>`；SSH：备份 `~/.ssh/id_ed25519_signing`）。
- 密钥设置有效期，到期前续期；丢失私钥只能换新密钥并重新上传 GitHub。
- 正式 tag 前先用 `v0.1.0-rc.1` 完整演练一次签名、推送与 Release 流水线。

---

## 7. 签名方式选择速查

| 场景 | 建议 |
| --- | --- |
| 想要最通用、可跨平台验证 | **GPG**（推荐） |
| 已有成熟 SSH 工作流、想少装工具 | SSH Signing Key |
| 团队/CI 需要自动验签 | GPG（`gpg --verify` 生态最成熟） |
