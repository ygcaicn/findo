# 清理规则集

官方规则包提供 `cleanup`、`coredevice-deltas`、`dev-cache` 与 `dev-dependencies`，并通过 `extends` 自动安装 `macos` 应用缓存与日志规则包。安装或升级程序时会自动准备官方包，默认信任，无需确认；日常可用 `findo rule update official` 独立更新。核心保留这些组合所复用的通用项目识别规则。详见[规则包管理](rule-packages.md)。

```sh
# 手动刷新或补装官方包（安装器已自动完成）
findo rule update official

# 查看规则、来源与路径
findo rule list

# 只查看 CoreDevice 安装差分缓存
findo -q 'rule:coredevice-deltas'

# 合并固定缓存来源与指定工作目录中的构建产物
findo cleanup ~/Program

# 先查看实际扫描范围
findo ~/Program -q 'rule:cleanup' --explain
```

`findo cleanup ~/Program` 等效于 `findo ~/Program -q 'rule:cleanup'`，也支持额外查询、原生 find 条件和索引参数。例如 `findo cleanup ~/Program -q 'size:+100M' --explain`。

进入列表后查看大小、预览并选择，按 `d` 移入废纸篓，`u` 撤回。规则负责发现候选项；只有执行文件操作才会移动数据。

## 规则范围

| 规则 | 内容 | 清理后的影响 |
| --- | --- | --- |
| `coredevice-deltas@official` | CoreDevice 的 `AppInstallationBinaryDeltas` 下每个 app 的目录 | 后续设备安装可能重新生成差分缓存；应在当前安装结束后清理 |
| `dev-cache@official` | 下表中的开发缓存和构建产物 | 重新构建、运行工具或下载依赖时生成，首次运行可能变慢 |
| `dev-dependencies@official` | 工作目录内的 `node_modules` 和 Python 虚拟环境 | 需要重新安装依赖；单独选择此规则 |
| `cleanup@official` | `macos-caches@official`、`coredevice-deltas` 与 `dev-cache` 的并集 | 合并应用缓存、日志、安装缓存与构建产物 |

`dev-cache@official` 复用现有核心规则：

| 内置规则 | 典型目标 |
| --- | --- |
| `xcode` | `~/Library/Developer/Xcode/DerivedData/*`、`SDKStatCaches.noindex`、项目 `build` |
| `swift` | Swift Package 项目的 `.build` |
| `rust` | Rust 项目的 `target` |
| `gradle` | Gradle 项目的 `.gradle`、`build` |
| `node-build` | Node 项目的 `.next`、`.nuxt`、`.turbo`、`.vite` |
| `python-cache` | `__pycache__`、`.pytest_cache`、`.mypy_cache`、`.ruff_cache` 等 |
| `python-build` | 有 Python 项目标识的 `build`、`dist`、`*.egg-info` 等 |
| `python-bytecode` | `.pyc`、`.pyo` |
| `package-cache` | npm、pnpm、Yarn、pip、uv、Gradle 的共享下载缓存 |

固定来源使用当前用户的 `~`；项目规则使用命令中的扫描根，省略扫描根时使用当前目录。详细路径和项目识别条件以 `rule list` 为准。构建目录也可能包含手动放入的文件，可先预览确认。依赖与虚拟环境需单独选择：

```sh
findo ~/Program -q 'rule:dev-dependencies'
```

## CoreDevice 路径

通用模式为：

```text
~/Library/Containers/com.apple.CoreDevice.CoreDeviceService/Data/Library/Caches/AppInstallationBinaryDeltas/*
```

例如 `app.reflect.personal.caiyagang`、`app.affine.personal.caiyagang` 都按一个完整目录展示和操作。用户名通过 `~` 展开，app 目录通过 `*` 匹配，缺失目录为空结果。扫描范围限定在 `AppInstallationBinaryDeltas` 的直接子目录，保留每个 app 的真实目录名和完整路径。

官方包的规则名唯一时可省略 `@official`。CoreDevice 候选目录带 `cache`、`coredevice`、`cleanable`、`rebuildable` 标签；例如仅显示大于 100 MiB 的目录：

```sh
findo -q 'rule:coredevice-deltas label:cleanable size:+100M'
```

## 自定义组合

[macos-cleanup.yaml](../examples/macos-cleanup.yaml) 另提供 `cleanup-large`（大于 100 MiB）和 `cleanup-with-dependencies`（加入项目依赖与虚拟环境）两个自定义组合，加载后使用：

```sh
findo ~/Program --rules-file examples/macos-cleanup.yaml -q 'rule:cleanup-large'
findo ~/Program --rules-file examples/macos-cleanup.yaml -q 'rule:cleanup-with-dependencies'
```

## 应用缓存与日志规则包

应用缓存子包把常见用户级缓存整理成规则树；由 `official` 继承时纳入 `official` namespace，单独安装时使用 `macos` namespace：顶层是分组（浏览器、通讯、编辑器、AI、Office、开发工具、日志），分组下每个应用一行，应用行展开就是可清理的子项。

- 应用行是聚合视图。选中它等于选中它下面的全部子项，不会把应用缓存目录本身移走。
- 子项按目录列出，例如 Chrome 的 `Default`、`System Profile`，每个都能单独选中清理。
- 只有一个缓存目录的应用（VS Code、Cursor、Sublime Text、Zed、Office、WPS、AI 应用）本身就是可清理项，不再多一层。
- Homebrew 按 `downloads` 下的安装包逐个列出，崩溃报告按文件列出。
- 目录、文件与标签都来自规则树；`label:cleanable`、`label:rebuildable` 可直接筛选，分组行只在存在匹配成员时保留。

更新官方包会自动安装此子包，可直接使用 `findo -q 'rule:macos-caches@official'`。也可单独安装：

```sh
findo rule add https://raw.githubusercontent.com/ygcaicn/findo/main/rules/macos-caches.yaml \
  --file rules/macos-caches.yaml
findo -q 'rule:macos-caches@macos'
```

进入列表后 `l`/`→` 展开分组或应用，`h`/`←` 返回，`Space` 选择整组，`d` 移入废纸篓。规则只列出候选，移动仍然由你确认。

固定路径在删除前仍需确认对应应用已退出；`dev-caches` 与 `official` 的 `dev-cache` 没有重叠路径。
