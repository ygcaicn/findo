# fileclean

macOS 文件清理 CLI / TUI，主体使用 Go，原生预览和废纸篓操作通过少量 Objective-C 桥接系统接口。

递归扫描文件，默认按大小从大到小排序。支持 `find` 查询、扩展名包含 / 排除、键盘和鼠标操作、原生 Quick Look、移入废纸篓，以及最多 100 步撤回。

## 构建与运行

需要 Go 1.24+ 和 Xcode Command Line Tools。预编译文件运行时不需要开发工具。

```sh
make build
./bin/fileclean ~/Downloads
./bin/fileclean ~/Downloads --exclude jpg,png,heic
./bin/fileclean . -type f -iname '*.mov' -size +100M
./bin/fileclean . \( -name '*.zip' -o -name '*.dmg' \) --exclude dmg
```

`--include '*'` 是默认值，`--exclude` 优先。`-t` / `--type` 是 `--include` 的别名；`find` 的 `-type f` 则是文件类型条件。查询表达式中的通配符和括号需按 shell 规则引用或转义。

## 操作

| 按键 / 鼠标 | 操作 |
| --- | --- |
| `j` / `k`、上下键 | 移动光标 |
| 空格 / `l` / Tab | 选中或取消选中 |
| `p` / Enter | 打开或关闭原生预览 |
| `d` / Backspace | 已选文件移入废纸篓；未选时处理当前文件 |
| `u` | 撤回上一次删除，最多保留本次运行的 100 步 |
| `a`、`/`、`r` | 全选、搜索、刷新 |
| `o` / `c` | Finder 定位 / 复制完整路径 |
| `s` / 点击表头 | 切换排序；同一表头再次点击切换升降序 |
| 单击 / 点圆圈 / 双击 / 滚轮 | 定位 / 选中 / 预览 / 滚动 |
| `?` / `q` | 帮助 / 退出 |

预览窗口置顶，支持 `j/k` 浏览、`l` 选中、`d` 删除、`u` 撤回，并同步 TUI；面板内空格 / Esc / `p` 关闭预览。视频可按 `v` 切换到原生播放器。

退出打印本次净清理的文件数和逻辑总大小；恢复成功后扣回统计。文件在废纸篓里仍占用磁盘空间。

## 撤回规则

一次批量删除算一步。恢复到原位置，不覆盖同名文件；失败项可再次按 `u` 重试。最多保留最近 100 次删除操作，撤回记录仅在当前运行中有效。程序退出后，可在 Finder 的废纸篓中管理文件。

## 文档

- [完整用法与 find 参数](docs/usage.md)
- [架构与模块说明](docs/architecture.md)
- [构建、测试与发布](docs/development.md)
- [终端字体与 Ghostty 配置](docs/fonts.md)
- [版本记录](CHANGELOG.md)

运行 `make check` 执行格式检查、Go race 测试和 vet。编译结果位于 `bin/`，不纳入 Git。
