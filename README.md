<p align="center">
  <img src="docs/assets/banner.svg" alt="findo — 让软件、Agent 产生的垃圾无处遁形，让有价值的文件一直被记得。" width="100%">
</p>

<p align="center">
  <strong>让软件、Agent 产生的垃圾无处遁形，<br>让有价值的文件一直被记得。</strong><br><br>
  极快响应 · 低资源占用 · 千万级列表流畅操作<br>
  原生 preview，极致体验 · 操作友好 · 免费开源<br>
  查找、预览、选择、清理、收集，把文件整理接进你的 macOS 终端工作流。
</p>

<p align="center">
  <a href="https://github.com/ygcaicn/findo/actions/workflows/ci.yml"><img src="https://github.com/ygcaicn/findo/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/ygcaicn/findo/releases"><img src="https://img.shields.io/github/v/release/ygcaicn/findo?color=5bba9b" alt="GitHub Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT License"></a>
  <img src="https://img.shields.io/badge/macOS-14%2B-black" alt="macOS 14+">
</p>

<p align="center">
  简体中文 · <a href="README.en.md">English</a> · <a href="docs/usage.md">完整用法</a> · <a href="https://github.com/ygcaicn/findo/releases">下载</a>
</p>

findo 是面向 macOS 的文件查找 CLI / TUI。用查询表达式或原生 `find` 参数找到文件，在按大小排序的列表里打开 Quick Look、连续选择，再移入废纸篓或收集到一个目录。键盘、鼠标和原生预览面板共享操作，最多可撤回最近 100 步移动，重新打开相同扫描根后仍可恢复。

软件和 Agent 工作流留下的缓存、依赖与构建产物，用查询和规则集中找出来；有价值的图片、文档与视频，边预览边筛选，收集到明确的位置。可复用的索引，让下次查找有迹可循。

## 为什么用 findo

- **快，而且轻**：后台渐进扫描、筛选与排序，界面只绘制视口；面向千万级文件列表设计，保持导航、输入和选择流畅。
- **1000 万条记录也能流畅交互**：本机合成数据基准中，移动＋删除结果更新＋视口生成 P95 为 **0.350 ms**，列表 Go 存活堆约 **79.44 MiB**。测量不含完整磁盘扫描、终端绘制或整个进程 RSS，详见[性能报告](docs/performance.md)。
- **免费，没有功能付费门槛**：MIT 开源，自由使用、修改和分发。
- **操作友好**：键盘和鼠标都能用，支持连续选择、点击排序、搜索历史与会话内撤回，常用操作无需离开列表。
- **原生 preview，极致体验**：直接使用 macOS Quick Look，视频可切换原生播放器。预览置顶，浏览、连续选择、收集、清理与撤回都能在面板内完成，并与终端列表同步。
- **按条件找到目标**：多目录、大小、时间、类型、正则、布尔表达式，以及原生 `find` 条件。
- **认识开发项目**：内置 `node_modules`、Python 虚拟环境、Rust / Swift / Xcode / Gradle 构建产物等规则，按目录汇总大小。
- **整理成一组**：`c` 把所选文件移动到收集目录，同名自动编号；`d` 移入系统废纸篓，`u` 按操作顺序撤回。
- **复用扫描结果**：可选 `.fo` 索引与首屏缓存，可选 FSEvents 自动刷新；大列表在后台扫描、筛选和排序。
- **按习惯定制**：YAML / JSON 规则、外部 resolver、标签与图标；支持简体中文、繁体中文和英文。

## 安装

支持 **macOS 14+，Apple Silicon / Intel**。Homebrew 和 GitHub 安装使用预编译包，运行时无需 Go 或 Xcode。

### Homebrew

```sh
brew tap ygcaicn/findo https://github.com/ygcaicn/findo
brew install ygcaicn/findo/findo
```

升级：`brew update && brew upgrade ygcaicn/findo/findo`。

### curl / GitHub Releases

```sh
curl -fsSL https://github.com/ygcaicn/findo/releases/latest/download/install.sh | sh
```

自动选择 CPU 架构，下载固定版本的 Release 并校验 SHA-256，默认安装到 `~/.local/bin/findo`，无需 `sudo`。首次使用可将其加入 PATH：

```sh
export PATH="$HOME/.local/bin:$PATH"
findo --version
```

将上面的 `export` 写入 `~/.zshrc` 可长期生效。指定版本、安装目录、手动下载与卸载见[安装说明](docs/installation.md)。

安装后运行 `findo update`：curl 安装会自动更新到最新稳定版；Homebrew 安装会提示 brew 更新命令。源码、手动安装和无法验证安装记录的程序只显示手动更新说明。`v0.8.0` 用户首次升级需重新运行上面的安装器，之后即可使用 `findo update`。

### 源码安装

需要 Go 1.24+ 和 Xcode Command Line Tools（`xcode-select --install`）。

```sh
git clone https://github.com/ygcaicn/findo.git
cd findo
make build
./bin/findo ~/Downloads

# 安装到 Go bin 目录，通常为 ~/go/bin；需将该目录加入 PATH
make install
```

源码包含 Objective-C 桥接和 SQLite，构建必须启用 cgo；Makefile 已设置 `CGO_ENABLED=1`。

## 一分钟上手

```sh
# 浏览下载目录，默认按大小从大到小排序
findo ~/Downloads

# 找到超过 1 GiB、修改已超过 7 天的视频或 PDF
findo ~/Downloads -q '(match:*.mp4 or match:*.pdf) size:+1G mtime:+7d'

# 找出项目依赖和 Python 虚拟环境
findo ~/Program -q 'rule:node_modules or rule:venv'

# 跨目录筛选图片和文档；按 c 才会移动到收集目录
findo ~/Downloads ~/Documents -q 'rule:photo or rule:doc' -c ~/Desktop/collection

# 原生 find 条件；--explain 只查看查询计划，不进入交互界面
findo ~/Downloads -type f -iname '*.mov' -size +100M --explain

# 只保存当前查询的全部匹配结果；加 --auto-refresh 开启文件变更监听
findo ~ --index -q 'rule:doc' --auto-refresh

# 保存完整来源根索引，供不同查询复用
findo ~/Program --index-root -q 'rule:venv'
```

进入列表后按 `/` 输入过滤条件，例如 `size:+500M !backup`。空格表示 AND，`or`、`!` 和括号可组合条件；`name/iname` 匹配名称，`path/ipath` 匹配路径，分别区分/忽略大小写；`match/imath` 是 `path/ipath` 的别名，`regex:` 兼容系统 find，`re:` 使用 Go 正则，裸词是完整路径子串。`type:` 只接受 `f`、`d`，可混合搜索：`findo /Applications -q '(type:d ipath:*.app maxdepth:3) or (type:f iname:*.so)'`。列表搜索只过滤已扫描项，`rule:` 不会增加扫描范围。

启动查询默认隐式添加 `!Library/CloudStorage`；传入 `--include-cloud` 取消这项默认排除，例如 `findo ~ --include-cloud -q 'rule:doc'`。

## 常用操作

| 按键 | 操作 |
| --- | --- |
| `j` / `k`、方向键 | 移动光标；`100j` / `100k` 跳过多行 |
| 空格 / Tab | 选中或取消选中 |
| `h` / `l`、`←` / `→` | 聚合列表返回 / 进入层级 |
| Shift + 方向键 / `J` / `K` | 移动并连续选中 |
| `p` | 打开或关闭预览；Enter 进入聚合或预览文件 |
| `c` | 移动到收集目录 |
| `d` / Backspace | 移入系统废纸篓 |
| `u` | 撤回上一次收集或删除，最多 100 步 |
| `/`、`a`、`s` | 搜索、全选、切换排序 |
| `r` / `Shift+R` | 手动刷新 / 切换自动刷新（默认关闭） |
| `o` / `x` / `y` | Finder 定位 / 默认应用打开 / 复制路径 |
| `?` / `q` | 查看帮助 / 关闭预览，无预览时退出 |

鼠标支持定位、选择、双击预览、滚动和点击表头排序。预览面板支持同样的浏览、选择、收集、清理与撤回操作；视频可按 `v` 切换播放器。全部快捷键见[完整用法](docs/usage.md#快捷键)。

`c` / `d` 在有选择时处理**全部已选项，包括被搜索隐藏的项**；无选择时处理当前项。收集是移动，省略 `-c` 时首次收集会创建 `~/Desktop/collect_YYYYMMDD.HHMMSS`。撤回记录按扫描根持久保存，重新打开相同扫描根后仍可恢复最近 100 步；恢复时不会覆盖已有同名文件。移入废纸篓后仍占用磁盘，直到用户清空废纸篓。

## 核心规则与动态规则包

| 规则 | 内容 |
| --- | --- |
| `photo` / `doc` / `audio` / `video` | 图片、文档、音频、视频 |
| `media` | 图片、音频和视频的并集 |
| `node_modules` / `node-build` | Node 依赖和前端构建缓存 |
| `python` / `venv` | Python 缓存、构建产物、字节码和虚拟环境 |
| `xcode` / `swift` / `rust` / `gradle` | 对应项目的构建资源 |
| `package-cache` | npm、pnpm、Yarn、pip、uv、Gradle 共享下载缓存 |
| `coredevice-deltas@official` | 官方包：CoreDevice 设备安装差分缓存，按 app 目录汇总 |
| `dev-cache@official` / `dev-dependencies@official` | 官方包：开发缓存与构建产物 / 项目依赖与虚拟环境 |
| `cleanup@official` | 官方包：应用缓存、日志、安装缓存与开发构建产物的并集 |
| `wework@official` | 官方包：企业微信的固定缓存来源 |

`findo rule list` 查看完整规则。可以用 `label:cache/build/environment` 细分 Python 等资源。固定来源规则使用自己的路径；普通规则相对于输入目录查找，详见[规则说明](docs/rules.md)。

默认读取 `~/.config/findo/rules.yaml`，也可重复传入 `--rules-file` 加载配置。规则可嵌套，resolver 可通过 JSON 协议发现动态来源。参考[完整配置示例](examples/findo-rules.yaml)与[macOS 缓存 resolver](examples/macos-cache-resolver.py)。

[官方清理规则包](rules/official.yaml)通过 `extends` 包含 [macOS 应用缓存与日志](rules/macos-caches.yaml)，`cleanup` 统一查询两包候选项。两个固定官方来源默认信任，安装或升级程序时自动安装、刷新；规则也可独立更新，无需升级程序：

```sh
findo rule list                   # 按来源展示规则
findo rule sources                # 只看 URL、namespace、版本与状态
findo rule update                 # 全部来源；也可追加 namespace 或 URL
findo rule disable official
findo rule enable official
findo rule add https://example.com/team.yaml
findo rule del https://example.com/team.yaml
findo cleanup ~/Program
```

将本地 YAML 放进 `~/.config/findo/rules.d/` 即可自动加载。同名规则可用 `rule:clean@namespace` 指定；YAML 继承、多语言 description、自包含更新 URL、版本历史与回滚见[规则包管理](docs/rule-packages.md)。[清理规则集](docs/cleanup.md)列出具体缓存范围。

## 文档与参与

- [安装、升级与卸载](docs/installation.md)
- [完整用法、查询语法与文件操作](docs/usage.md)
- [规则、识别器与展示配置](docs/rules.md)
- [规则编写指南](docs/rule-authoring.md)、[规则规范 v1](docs/rule-spec.md)、[可运行案例](examples/recursive-rules/README.md)
- [索引说明](docs/indexes.md)、[性能与基准](docs/performance.md)、[内存报告](docs/memory.md)
- [架构](docs/architecture.md)、[开发指南](docs/development.md)、[贡献指南](CONTRIBUTING.md)
- [终端字体](docs/fonts.md)、[版本记录](CHANGELOG.md)
- [发布流程](docs/releasing.md)

性能数据来自指定环境和合成 / 测试数据，测量范围和复现方式见报告。文件大小是逻辑大小，不能直接视为可回收磁盘空间。

欢迎通过 [Issues](https://github.com/ygcaicn/findo/issues) 反馈问题或提交 PR。findo 使用 [MIT License](LICENSE)。
