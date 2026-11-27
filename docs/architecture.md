# 架构

## 目录

```text
cmd/fileclean/             CLI 入口
internal/app/
  cli.go                  参数解析与 TUI 启停
  model.go                状态与消息循环
  keys.go                 键盘与搜索输入
  list.go                 列表、选择、排序、净清理统计
  mouse.go / table.go     鼠标命中与共享列布局
  view.go                 终端渲染
  scan.go / find.go       Go 扫描与系统 find 查询
  system*.go              文件操作的结果处理
  undo.go                 100 步撤回、恢复校验与历史管理
  native_files_darwin.*    Foundation 废纸篓与恢复桥接
  preview*.go             预览进程、IPC 与宿主准备
  model_preview.go        预览事件与 TUI 状态同步
  native_preview_darwin.*  AppKit / AVKit 宿主
  *_test.go               单元与可选集成测试
docs/                     使用、架构、开发与字体文档
examples/                 可选终端配置
bin/                      本机构建产物（忽略）
```

## 扫描和查询

默认用 `filepath.WalkDir` 递归收集普通文件，跳过符号链接。指定 find 参数时，用本机 `/usr/bin/find` 的查询和遍历语义，结果通过 NUL 分隔读取，再应用 include / exclude。

find 表达式先整体分组，再接普通文件条件和输出动作，避免 `-o` 绕过输出。删除、执行外部命令、写文件等 find 动作不执行。相对目录的原始拼写会保留给 find，维持 `-path './...'` 的语义。

## 废纸篓与撤回

Go 在移动前核对文件身份并读取最新逻辑大小，Foundation 的 `trashItemAtURL` 执行系统废纸篓操作，并返回实际目标 URL。本地卷、其他卷和 iCloud 目录的废纸篓位置可能不同，撤回使用这个真实路径。

一次删除结果中的成功项目组成一个撤回步骤。历史在模型内存中保存，最多 100 步。恢复前检查原路径冲突和废纸篓文件身份；原生 `moveItemAtURL` 也拒绝已有目标，防止检查后的竞争覆盖。失败项目回到历史顶部供重试。净清理统计只计成功移动，恢复成功后扣减。

删除或恢复执行中阻止重复文件操作和提前退出。模型接收结果后统一更新列表、光标、历史和统计。

## 原生预览

首次预览把当前可执行文件准备为带 Info.plist 的本机签名宿主 `.app`，按二进制哈希缓存在 `~/Library/Caches/fileclean/`。内部启动参数在包初始化时切换到原生模式：AppKit 留在初始 OS 线程，Go goroutine 从 stdin 读取 JSON 请求。

独立宿主复用 `QLPreviewPanel.sharedPreviewPanel`。路径更新通过 stdin/stdout 的 JSON 消息传递，不重启窗口；面板按键返回主进程，复用 TUI 的操作逻辑。原生窗口使用 floating level，取消失焦隐藏；后续文件更新不抢键盘焦点。

视频可切换 `AVPlayerView`。Quick Look 宿主异常退出时，对视频尝试一次播放器兜底。父进程关闭输入后宿主停止播放并退出，另有超时退出保护。TUI 无可靠的行屏幕坐标，预览使用系统淡入淡出。

## 平台

完整功能需要 macOS 与 cgo。Go 负责交互、查询、历史与生命周期；Objective-C 只封装 Foundation / AppKit / AVKit。字体本身由终端渲染，程序不设置字体家族。
