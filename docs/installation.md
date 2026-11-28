# 安装、升级与卸载

预编译包面向 macOS 14+，提供 Apple Silicon（arm64）和 Intel（amd64）两种架构。程序使用原生 Quick Look、系统废纸篓、Finder 与 FSEvents；当前不提供 Linux / Windows 发行包。二进制安装无需 Go、Xcode 或单独的辅助程序。

## Homebrew

本项目自身作为 Homebrew tap，首次安装使用显式仓库地址：

```sh
brew tap ygcaicn/findo https://github.com/ygcaicn/findo
brew install ygcaicn/findo/findo
findo --version
```

这是自定义 tap；直接运行 `brew install findo` 不会从本仓库安装。首次稳定 Release 发布并完成 formula 更新后可用。

```sh
brew update
brew upgrade ygcaicn/findo/findo

# 卸载；按需移除 tap
brew uninstall ygcaicn/findo/findo
brew untap ygcaicn/findo
```

Homebrew 优先下载对应架构的固定版本 bottle 并检查 SHA-256，不在用户机器上编译。标准 bottle 在 macOS 15 上生成；未覆盖的旧系统会走 formula 安装流程，Homebrew 可能检查开发工具链。希望直接安装原生包时可使用下面的 curl 方式。预发布版本不会更新 tap。

## 官方规则的初始安装

安装器自动安装、刷新默认可信的官方规则，优先使用线上最新版，网络不可用时使用随包快照或已有较新缓存；没有交互终端也可完成。`findo update` 也会刷新官方规则。第三方规则首次安装仍需确认信任。`findo rule list` 展示规则，`findo rule sources` 仅显示订阅元数据。重新安装程序会刷新未固定的官方规则，并保留手动固定状态；详见[规则包管理](rule-packages.md)。

## curl / GitHub

```sh
curl -fsSL https://github.com/ygcaicn/findo/releases/latest/download/install.sh | sh
```

默认安装到 `~/.local/bin/findo`，不会使用 `sudo`，也不会修改 shell 配置。将以下内容加入 `~/.zshrc` 后执行 `source ~/.zshrc`：

```sh
export PATH="$HOME/.local/bin:$PATH"
```

安装器先把 `latest` 解析为固定标签，再从同一 Release 下载压缩包与 `SHA256SUMS`，避免更新期间混用两个版本。校验通过后检查二进制版本，在安装目录暂存并原子替换目标。下载、校验或版本检查失败时保留原来的安装。

希望先查看脚本再运行：

```sh
curl -fsSLo /tmp/findo-install.sh https://github.com/ygcaicn/findo/releases/latest/download/install.sh
less /tmp/findo-install.sh
sh /tmp/findo-install.sh
```

### 固定版本与自定义位置

以下以 `v0.8.0` 为例，替换为实际存在的标签：

```sh
curl -fsSLo /tmp/findo-install.sh https://github.com/ygcaicn/findo/releases/download/v0.8.0/install.sh
FINDO_VERSION=v0.8.0 FINDO_INSTALL_DIR="$HOME/bin" sh /tmp/findo-install.sh
```

| 变量 | 默认值 | 用途 |
| --- | --- | --- |
| `FINDO_VERSION` | `latest` | 标签或版本号，如 `v0.8.0`、`0.8.0`、`v0.8.0-rc.1` |
| `FINDO_INSTALL_DIR` | `~/.local/bin` | 目标目录，必须使用绝对路径 |
| `FINDO_REPOSITORY` | `ygcaicn/findo` | fork 的 `owner/repo`，需要相同产物结构 |

通过 Rosetta 运行的 shell 会识别为 Intel 并安装 amd64 包。需要原生 arm64 时，从原生终端运行安装器。

### 自动更新与渠道识别

```sh
findo update
```

- **curl 安装**：检查 GitHub 最新稳定版本，校验该版本安装脚本的 SHA-256，再调用安装器更新当前二进制所在目录。安装器继续校验原生包和版本，原子替换文件；不会自动降级。
- **Homebrew 安装**：显示 `brew update && brew upgrade ygcaicn/findo/findo`，由 Homebrew 管理升级。
- **源码 / 手动安装**：显示手动更新说明，不执行自动更新。

curl 安装器会在安装目录写入 `.findo-install`，包含来源仓库与当前二进制 SHA-256。缺少、无效或与当前文件不匹配的记录都不会授权自动更新；仅复制一个二进制不视为 curl 安装。通过符号链接启动时按真实二进制位置识别。

此功能从 `v0.8.1` 开始提供。`v0.8.0` 没有 update 命令，需先重新运行官方安装器升级一次。支持 `findo update --lang en` 等语言选项。

重新运行安装器也可升级；显式指定旧标签可以手动回退。卸载时移除二进制和安装记录：

```sh
rm "$HOME/.local/bin/findo"
rm "$HOME/.local/bin/.findo-install"
```

如设置过自定义安装目录，删除对应位置的 `findo`。

### 手动下载

从 [Releases](https://github.com/ygcaicn/findo/releases) 下载对应架构的压缩包和同一版本的 `SHA256SUMS`。仅对下载的文件检查校验值：

```sh
# Apple Silicon 示例；Intel 将 arm64 改为 amd64
awk '$2 == "findo_darwin_arm64.tar.gz"' SHA256SUMS > archive.sha256
test -s archive.sha256 && shasum -a 256 -c archive.sha256
tar -xzf findo_darwin_arm64.tar.gz
mkdir -p "$HOME/.local/bin"
install -m 755 findo "$HOME/.local/bin/findo"
```

SHA-256 用于验证压缩包与该 Release 的校验文件一致；它不是独立的发布者身份签名。

## 源码

需要 Go 1.24+、macOS 和 Xcode Command Line Tools：

```sh
xcode-select --install  # 已安装时跳过
git clone https://github.com/ygcaicn/findo.git
cd findo
# 可选：git checkout v0.8.0
make build
./bin/findo --version
make install
```

`make install` 使用 Go 安装路径，优先 `GOBIN`，否则为 `GOPATH/bin`，通常是 `~/go/bin`。查询位置：

```sh
go env GOBIN GOPATH
```

等价构建是 `CGO_ENABLED=1 go build -trimpath -o bin/findo ./cmd/findo`。关闭 cgo 无法提供完整的原生功能与 SQLite 列表；不支持交叉编译一个无 cgo 二进制作为正式包。

## macOS 下载处理与权限

发布包采用本机临时签名（ad-hoc），尚未使用 Apple Developer ID 签名或公证。若浏览器下载触发 Gatekeeper 提示，核实来源与校验值后，可按 macOS“系统设置 → 隐私与安全性”的系统流程批准；也可以使用源码构建。

访问受保护目录时，macOS 可能要求为所用终端应用授予文件访问权限。按实际需要授权。Quick Look 宿主在首次预览时于 `~/Library/Caches/findo/` 创建，不需要安装独立服务。

卸载程序不会删除自定义规则、索引或用户收集的文件。配置 / 缓存位置见[完整用法](usage.md)和[索引说明](indexes.md)；需要清理时先确认路径内容。
