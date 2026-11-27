# 开发

需要 Go 1.24+、macOS 和 Xcode Command Line Tools。可以运行 `xcode-select -p` 检查工具链。模块路径为本地 `fileclean`，入口是 `cmd/fileclean`。

```sh
make build                 # 输出 bin/fileclean
make check                 # gofmt 检查、race 测试、vet
make fmt                   # 格式化 Go
make install               # 安装到 Go bin 目录
```

等价构建：

```sh
CGO_ENABLED=1 go build -trimpath -o bin/fileclean ./cmd/fileclean
```

## 测试

默认测试在临时目录中验证查询、选择、排序、异步预览协议、撤回上限、冲突保护和净统计，不打开真实预览，也不把文件放入系统废纸篓。

以下测试会使用测试自己创建的文件：

```sh
FILECLEAN_TEST_TRASH=1 go test ./internal/app -run 'TestNative(Trash|Undo)Integration' -v
FILECLEAN_TEST_PREVIEW=1 go test ./internal/app -run TestNativePreviewIntegration -v
```

指定真实视频作只读预览验证：

```sh
FILECLEAN_TEST_PREVIEW=1 FILECLEAN_TEST_PREVIEW_FILE='/absolute/path/video.mov' \
  go test ./internal/app -run TestNativePreviewIntegration -v
```

废纸篓集成测试可能在系统废纸篓里留下其测试文件；撤回集成测试会恢复自己的测试文件。预览测试会短暂显示原生窗口。

## 修改要点

- 列布局同时用于渲染与鼠标命中；更改宽度时同步验证窄终端。
- 文件操作返回成功、失败和真实路径，模型收到结果后再更新状态。
- 预览中的操作应复用 TUI 按键逻辑；异步切换时拒绝过期的删除事件。
- 文件恢复不覆盖目标；历史只记录成功删除，部分恢复失败可重试。
- 不回退到 qlmanage；AppKit 保持初始 OS 线程，预览窗口不在 TUI 进程内运行。

原生代码可用 clang-format 格式化；Go 的标准检查不额外要求安装 clang-format。

## 产物

`bin/` 和 `dist/` 被 Git 忽略。源码发布包应包含 `cmd/`、`internal/`、`docs/`、`examples/`、Go 模块文件、README 和 Makefile，不包含缓存宿主、用户终端配置或测试临时文件。
