# fileclean

用 Go 编写的 macOS 文件清理 TUI。递归查找文件，默认按大小从大到小排列，支持多选并移入系统废纸篓。

## 运行

当前目录附带的 `fileclean` 是 macOS Apple Silicon（arm64）可执行文件。在终端进入本目录后运行：

```sh
./fileclean ~/Downloads

# 所有类型，排除图片
./fileclean ~/Downloads --exclude jpg,jpeg,png,heic

# 包含压缩包和视频，但排除 dmg；最终只有 zip 和 mp4
./fileclean ~/Downloads --include zip,dmg,mp4 --exclude dmg

# 显式包含所有类型，包括没有扩展名的文件
./fileclean ~/Downloads --include '*' --exclude log,tmp

# 也可重复指定；-t 和 --type 是 --include 的别名
./fileclean . --include mp4 --include mov --exclude mov
./fileclean . -t zip,dmg

# 和 find 一样按名称、大小、修改时间查询
./fileclean ~/Downloads -type f -iname '*.mp4' -size +100M -mtime +30

# 括号和“或”条件可与 include/exclude 混用
./fileclean . -maxdepth 3 \( -name '*.zip' -o -name '*.dmg' \) --exclude dmg

# 跳过某个子目录，保留其他匹配的文件
./fileclean . -name .git -prune -o -type f

./fileclean --help
```

不传目录时扫描当前目录。目录与选项可以以任意顺序出现。路径含空格时加引号。

需要交互式终端，建议至少 84×20；最小支持 48×12。

文字使用终端默认前景色和背景色，适配浅色 / 深色主题。列表、统计和提示统一使用正常字重，当前行反色高亮；用 ASCII 的 `>`、`[ ]` / `[x]` 和旋转字符标识光标、选择和进度，减少特殊字符触发的字体回退。错误提示加下划线。实际字体及字号由终端设置决定。

## 类型规则

| 参数 | 含义 |
| --- | --- |
| `--include` / `-t` / `--type` | 包含的文件扩展名，默认 `*`，即所有类型 |
| `--exclude` / `-x` | 排除的文件扩展名，默认不排除；**优先于 include** |

同一参数中的多个类型用逗号分隔，重复参数会累加。类型不区分大小写，`mp4`、`.mp4`、`'*.mp4'` 等价；支持 `tar.gz` 这样的复合扩展名。`*` 表示所有类型，`--exclude '*'` 会排除所有文件。这里的类型规则只匹配扩展名，不按文件内容或 MIME 类型识别。

过滤条件是：**命中 include，并且没有命中 exclude**，与参数先后顺序无关。请为 `*` 和 `*.mp4` 加引号，避免 shell 事先展开。

## find 参数

查询参数由系统 `/usr/bin/find` 执行，名称通配符、正则、大小和时间单位遵循本机 `find` 的规则。匹配结果再应用 `--include` / `--exclude`，最后进入 TUI。

- 名称 / 路径：`-name`、`-iname`、`-path`、`-ipath`、`-regex`、`-iregex`。
- 属性：`-type`、`-size`、`-empty`、`-perm`、`-user`、`-group`、`-inum`、`-links` 等。
- 时间：`-mtime`、`-mmin`、`-atime`、`-ctime`、`-newer`、`-newermt` 等。
- 遍历：`-maxdepth`、`-mindepth`、`-depth`、`-prune`、`-xdev` / `-mount`，以及 `-E`、`-H`、`-L`、`-P`、`-s`、`-d` 等全局选项。
- 组合：`\( ... \)`、`!` / `-not`、`-a` / `-and`、`-o` / `-or`，保留系统 find 的优先级。

`-type f` 是 find 的文件类型条件；`--type mp4` / `-t mp4` 是本程序的扩展名过滤别名。`-x` 仍是 `--exclude` 的短选项；限制文件系统边界可用 `-xdev`，或在 `--` 后使用 find 的 `-x`。

接收一个扫描目录，省略时为当前目录；也支持 BSD find 的 `-f 目录` 写法。相对路径条件保持原输入含义，例如 `fileclean . -path './cache/*'`。输出统一由 TUI 展示，`-print`、`-print0`、`-ls` 被当作真条件保留，不向终端输出原始列表。`-delete`、`-exec`、`-execdir`、`-ok` 及写文件动作不执行，清理使用 TUI 的废纸篓操作。

列表只接收普通文件，所以 `-type d` 不会列出目录。默认跳过链接；显式使用 `-L` 时，链接目录按系统 find 规则遍历，符号链接文件本身仍不进入清理列表。GNU find 独有而 macOS find 不支持的条件会显示查询错误。

## 快捷键

支持鼠标：单击文件行移动光标；点击左侧选择框选中 / 取消选中；双击文件行打开 / 关闭预览；滚轮上下滚动列表。点击文件行会应用当前搜索内容并退出输入状态。预览已打开时，点击其他文件也会同步更新预览。需要终端支持鼠标报告（常见的 macOS 终端均支持），程序退出时会恢复终端的鼠标设置。

点击 **大小 / 修改日期 / 文件名** 表头可按该列排序，再次点击切换升降序；当前列显示方向箭头。首次切换到名称列按 A→Z，修改日期列按最新优先。排序保留当前文件的焦点、预览、搜索和已选项目。窄窗口隐藏修改日期列，其他列仍可点击。

| 按键 | 操作 |
| --- | --- |
| `↑` / `↓` 或 `k` / `j` | 移动光标 |
| `PgUp` / `PgDn` | 翻页 |
| `Home` / `End` 或 `g` / `G` | 到首项 / 末项 |
| **空格** / **l** / **Tab** | 选中 / 取消选中当前文件 |
| **p** / **Enter** | 打开 / 关闭当前文件的系统 Quick Look 预览 |
| **d** / **Backspace（⌫）** | 将所有已选文件移入废纸篓；没有选中时处理光标所在文件 |
| `o` | 在 Finder 中打开所在目录并定位当前文件 |
| `c` | 将当前文件的完整路径复制到系统剪贴板 |
| `a` | 全选 / 取消选择当前搜索结果 |
| `/` | 按文件名实时搜索；Enter 应用，Esc 撤销，Ctrl+U 清空输入 |
| `s` | 循环切换大小、名称、修改日期的升降序 |
| `r` | 重新扫描，保留路径仍存在的选择 |
| `Esc` | 先关闭预览；否则取消扫描 / 清除搜索 / 清空选择 |
| `?` | 显示完整帮助 |
| `q` / `Ctrl+C` | 退出；废纸篓操作正在执行时，等待完成后可退出 |

文件列表只展示文件名、大小和修改日期。窄终端自动隐藏日期。光标所在文件的目录单独显示在底部，可用于区分不同目录中的同名文件。

搜索不会清除已选文件；已选项目被搜索隐藏时，顶部会显示“含隐藏 N”。d / Backspace 会处理**全部已选文件，包括隐藏项目**。在搜索输入状态下，空格、l、d、p 都是输入文字，Backspace 只编辑搜索文字。

预览使用原生 AppKit **QLPreviewPanel.sharedPreviewPanel**，在独立应用宿主中运行，不调用 `qlmanage`。切换文件时复用同一进程和共享面板，不暂停 TUI。

Quick Look 和备用播放器均置顶显示；切回终端或其他普通窗口时仍保持可见。更新预览不会抢走终端的键盘焦点。

- 终端中：空格 / l 选中，p / Enter 开关预览，上下键移动光标并更新预览。
- 预览面板中：空格 / Esc / p 关闭；j / k 或方向键上下移动，l / Tab 切换选择，d / Backspace 移入废纸篓。这些操作与 TUI 同步，删除后继续预览剩余列表中的当前文件；列表为空时自动关闭预览。
- 面板里还支持 a 全选、s 排序、r 刷新、o Finder 定位、c 复制路径、g / G 或 Home / End 到首尾、PgUp / PgDn 翻页；视频播放器兜底窗口也支持这些按键。
- 按住移动键可以连续浏览；选取和删除只响应一次按下，不随键盘自动重复。删除遵循 TUI 的已选文件规则，正在切换文件或执行废纸篓操作时不接受重复删除。
- 视频预览中可按 **v** 切换到原生 **AVPlayerView**；Quick Look 宿主异常退出时也会对视频自动尝试播放器兜底。
- 终端与预览面板通过结构化 IPC 同步，文件路径不会插入 shell 命令；退出 TUI 会关闭面板并停止播放。

首次预览会在 `~/Library/Caches/fileclean/` 创建并进行本机临时签名的宿主 `.app`，无需安装单独的辅助程序。TUI 无法提供可靠的文件行屏幕坐标，因此使用系统淡入 / 淡出，不伪造图标缩放动画的起点。

## 扫描与废纸篓

- 默认扫描普通文件，包括隐藏文件和隐藏目录；跳过符号链接和特殊文件。`.app` 等包目录也会递归扫描；find 参数会进一步限制遍历和匹配范围。
- 子目录或文件不可读时继续扫描，结束后显示跳过数量和首个错误；可以按 Esc 取消扫描并查看已发现的文件。
- 文件大小是逻辑大小。稀疏文件、硬链接、APFS 克隆、压缩文件的实际磁盘占用可能不同；汇总不是可回收空间的精确估计。
- 使用 macOS Foundation 的原生废纸篓 API，通过系统自带的 `osascript` 调用，不需要安装辅助程序或授予 Finder 自动化权限。
- Backspace 直接移入废纸篓，可在系统废纸篓中还原。移入废纸篓后仍占用磁盘，直到用户自行清空废纸篓。
- 执行前核对文件身份，扫描后文件被替换或变成目录 / 链接时拒绝操作，提示重新扫描。
- 批量操作中的失败项会保留在列表中，成功项移出列表；不支持废纸篓的卷会报告系统错误。

退出 TUI 时会在终端打印本次成功清理的文件数和总大小，例如 `本次清理：12 个文件，合计 1.6 GiB（已移入废纸篓）。`。统计跨刷新累计，失败项不计入；按移入前重新读取的文件逻辑大小累计，代表移走文件的大小。废纸篓里的文件仍占用磁盘空间。

## 从源码构建

Go **1.24+** 和 macOS 的 Xcode Command Line Tools（clang），通过 cgo 编译少量 AppKit / AVKit 桥接代码。运行预编译文件不需要开发工具。Intel Mac 可在本机从相同源码构建。

```sh
CGO_ENABLED=1 go build -trimpath -o fileclean .
./fileclean ~/Downloads --exclude log

# 可选：安装到 Go 的 bin 目录
CGO_ENABLED=1 go install .
```

依赖 Bubble Tea、Lip Gloss 和 pflag；版本记录在 `go.mod` / `go.sum`。

```sh
go test -race ./...
go vet ./...

# 可选集成测试：只将测试创建的临时文件移入真实 macOS 废纸篓
FILECLEAN_TEST_TRASH=1 go test -run TestNativeTrashIntegration -v

# 可选：会短暂打开本测试临时文件的 Quick Look 窗口
FILECLEAN_TEST_PREVIEW=1 go test -run TestNativePreviewIntegration -v

# 可选：再使用指定的真实视频验证（只读取，不修改视频）
FILECLEAN_TEST_PREVIEW=1 FILECLEAN_TEST_PREVIEW_FILE='/absolute/path/video.mov' \
  go test -run TestNativePreviewIntegration -v
```

主要代码：`main.go`（CLI 参数）、`scan.go`（扫描 / 过滤 / 排序）、`find.go`（find 参数与查询）、`model.go`（TUI 键盘交互）、`mouse.go`（点击 / 滚动）、`table.go`（列布局与表头排序）、`view.go`（渲染）、`preview.go`（预览 IPC / 生命周期）、`preview_host.go`（宿主准备）、`native_preview_darwin.*`（AppKit / AVKit 原生桥接）、`system*.go`（macOS 集成）。
