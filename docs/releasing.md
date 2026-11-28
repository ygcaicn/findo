# GitHub CI 与发布

仓库：`ygcaicn/findo`。当前发布平台为 macOS 14+，使用 macOS 15 原生 runner 分别构建 arm64 与 amd64；最低部署版本是 14.0，实际 CI 测试运行于 macOS 15，不代表已在所有 macOS 14 设备上验证。

## 工作流

| 工作流 | 触发 | 行为 |
| --- | --- | --- |
| `CI` | 分支 push、PR、手动调用、发布流程调用 | 双架构格式检查、race 测试、vet、分发测试、CLI 检查和真实 PTY 冒烟 |
| `Homebrew bottles` | Release 调用或手动输入稳定标签 | 双架构 bottle 打包、安装测试、校验后上传并更新同仓库 tap |
| `Release` | 推送 `vX.Y.Z` 或 `vX.Y.Z-rc.1` 等标签 | 调用完整 CI、双架构构建、校验、发布 GitHub Release；稳定版更新 Homebrew |

Actions 使用 `go.mod` 指定的 Go 版本、Python 3.12 与 cgo。CI 不开启真实废纸篓 / GUI 预览测试或千万条容量探针；这些测试需要显式环境变量。终端冒烟仅操作自建临时文件。

Release 依次执行：

1. 校验标签格式，完整运行 CI。
2. 使用 `macos-15`（arm64）和 `macos-15-intel`（amd64）原生构建，注入标签版本，检查 `--version`，执行 ad-hoc 签名。
3. 汇总两个压缩包，生成 `SHA256SUMS` 和含固定 URL / SHA-256 的 `findo.rb`。
4. 创建 draft，上传完整资产后公开。预发布标记为 prerelease，不替换 latest。
5. 稳定版调用 Homebrew bottles 工作流，从该 Release 的原生包安装到独立的 Homebrew keg，执行 `brew test` 和终端冒烟；使用 `brew bottle` 为两种架构打包。
6. 使用 `brew bottle --merge` 合并元数据，校验 bottle SHA-256 后上传，最后由 `github-actions[bot]` 更新默认分支 `Formula/findo.rb`。项目仓库即 Homebrew tap，不需要另一个仓库或 PAT。

发布文件为 `findo_darwin_arm64.tar.gz`、`findo_darwin_amd64.tar.gz`、`install.sh`、`SHA256SUMS` 和 `findo.rb`。两个压缩包分别包含 `findo`、`official.yaml`、`macos-caches.yaml`、MIT 许可证、双语 README 与 CHANGELOG。GitHub 自动提供标签源码包。稳定版另外提供标准 `*.bottle.tar.gz` 与合并后的 `findo.bottle.rb`；Homebrew 通过 bottle 直接安装，不触发源码构建检查。

## 首次配置

1. 把当前源码推送到 `ygcaicn/findo` 的默认分支（建议 `main`），启用 GitHub Actions。
2. 确认 Actions 可以获得 `contents: write`。PR / CI 保持只读权限，只有 Release 发布和 formula 更新 job 请求写权限。
3. 如默认分支有保护或 ruleset，需允许发布机器人更新 `Formula/findo.rb`，或在发布后手动下载 formula、通过 PR 合入。不要为此给外部 PR 开放写权限。
4. GitHub 仓库 About 可使用 README 中的产品介绍；可将 `docs/assets/social-card.png` 设置为 Social preview。

不需要仓库 secrets。未配置 Apple Developer ID / 公证，不能将当前签名称为“已公证”。若修改 runner 型号，保持实际 GOARCH 检查；若支持 fork，修改安装器默认仓库、README、Release 文案与 badge 地址。

## 发一个版本

以首次 `v0.8.0` 为例：

```sh
make check
make distribution-check
make build
python3 scripts/terminal-smoke.py
```

将 CHANGELOG 的本次内容整理为版本章节；按需更新 `internal/app/cli.go` 的源码默认版本，以及 `.github/RELEASE_TEMPLATE.md` 的用户可见更新说明。正式包版本始终由标签注入。

提交并推送要发布的源码后，确认 CI 通过，再对该提交打标签：

```sh
git tag -a v0.8.0 -m 'findo v0.8.0'
git push origin v0.8.0
```

发布后确认 Release 两个压缩包、校验文件、安装器及 formula 都在；确认 Homebrew bottles 工作流通过，且默认分支 `Formula/findo.rb` 已包含 bottle 校验值，再验证 README 中的安装命令。首个版本之前不对外承诺二进制安装命令已可用。

Homebrew 安装后可运行 `brew test ygcaicn/findo/findo`，验证版本、内置规则和查询计划。还应在两种真实架构下验证安装器，人工验证原生 Quick Look、收集、废纸篓与撤回。

## 本地检查产物

```sh
make package VERSION=0.8.0
tar -tzf dist/findo_darwin_arm64.tar.gz  # Intel 上改为 amd64
```

这是当前本机架构的完整 cgo 包；需要另一种架构时在对应 macOS 主机上构建。收齐两个架构后：

```sh
cp install.sh dist/install.sh
python3 scripts/release_metadata.py --repository ygcaicn/findo --tag v0.8.0
ruby -c dist/findo.rb
(cd dist && shasum -a 256 -c SHA256SUMS)
```

## 失败恢复

构建 / CI 失败时不会创建公开 Release。上传中断留下 draft，可重跑失败的 job 补齐上传；公开 Release 的资产不应被替换。已公开但 Homebrew 打包或更新失败时，可单独重跑失败的 job；也可手动调用 Homebrew bottles，传入该稳定版本标签。上传只补充新资产，已有同名资产必须校验一致，不能覆盖。

若受分支保护限制，下载 Release 中的 `findo.bottle.rb`，提交到默认分支 `Formula/findo.rb` 后合并即可；无需重建发布包。多个版本发布期间应等当前流程结束再打下一个标签，避免 formula 更新的并发 push 冲突。

已公开版本发现缺陷时发新版本；回退时可用 `FINDO_VERSION` 固定旧版本。预发布不更新 tap，使用显式标签安装。

## 独立发布规则

应用规则通过 `rules/official.yaml` 独立发布。修改规则、提升包内版本、运行 `make check` 与 `make distribution-check` 后合入主分支，用户运行 `findo rule update` 即可获取。无需创建程序版本标签；详细协议和回滚方式见[规则包管理](rule-packages.md)。二进制压缩包附带 `official.yaml` 与继承的 `macos-caches.yaml` 作为离线初始快照，安装与更新时自动刷新默认可信的官方 URL，网络不可用时使用快照；Homebrew 同时保存快照到 pkgshare。
