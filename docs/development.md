# 开发

需要 Go 1.24+、macOS 和 Xcode Command Line Tools。可以运行 `xcode-select -p` 检查工具链。模块路径为本地 `findo`，入口是 `cmd/findo`。

```sh
make build                 # 输出 bin/findo
make check                 # gofmt 检查、race 测试、vet
make fmt                   # 格式化 Go
make install               # 安装到 Go bin 目录
```

等价构建：

```sh
CGO_ENABLED=1 go build -trimpath -o bin/findo ./cmd/findo
```

## 测试

默认测试在临时目录中验证查询、选择、排序、异步预览协议、撤回上限、冲突保护和净统计，不打开真实预览，也不把文件放入系统废纸篓。

监听测试覆盖首次扫描和操作期间的事件积压、单根内单文件刷新、重叠来源、glob 来源增删、目录汇总增量、文件身份和失败保留。测试把无关兄弟子树设为不可读，并修改未报告事件的兄弟文件，验证刷新只处理指定路径；另验证父目录退出结果时恢复被覆盖子项，以及原生相对路径、字面 glob 字符、深度和 prune。macOS 原生与端到端测试在工作区内创建独立 `.findo-watch-test-*` 目录并清理，以避开系统临时目录可能被 fseventsd 排除的情况；只修改测试自己创建的文件，不打开预览或使用废纸篓。

索引测试覆盖按根命名、完整数据与查询分离、多文件加载、身份/时间还原、压缩校验、原子保存、自动保存和并发锁。macOS 使用子进程写入测试文件来验证跨次打开后的 FSEvents 回放及忽略自身保存。视图测试验证后台准备时继续导航/编辑、按最新筛选和排序重算，以及丢弃过期 generation。

搜索属性条件测试覆盖大小和时间边界、单位/组合时长、溢出、布尔组合及错误恢复。macOS 还使用测试临时文件对照 `/usr/bin/find` 验证各时间字段和大小条件；这些检查只读取文件元数据。

macOS 的 collect 测试会移动测试自己创建的临时文件，验证拒绝覆盖、同名编号、启动时间目录、部分失败和独立统计，目标始终在测试临时目录中。

以下测试会使用测试自己创建的文件：

```sh
FINDO_TEST_TRASH=1 go test ./internal/app -run 'TestNative(Trash|Undo)Integration' -v
FINDO_TEST_PREVIEW=1 go test ./internal/app -run TestNativePreviewIntegration -v
```

指定真实视频作只读预览验证：

```sh
FINDO_TEST_PREVIEW=1 FINDO_TEST_PREVIEW_FILE='/absolute/path/video.mov' \
  go test ./internal/app -run TestNativePreviewIntegration -v
```

废纸篓集成测试可能在系统废纸篓里留下其测试文件；撤回集成测试会恢复自己的测试文件。预览测试会短暂显示原生窗口。

## 修改要点

- 列布局同时用于渲染与鼠标命中；更改宽度时同步验证窄终端。
- 文件操作返回成功、失败和真实路径，模型收到结果后再更新状态。
- 预览中的操作应复用 TUI 按键逻辑；异步切换时拒绝过期的删除事件。
- 文件恢复不覆盖目标；历史只记录成功删除，部分恢复失败可重试。
- 不回退到 qlmanage；AppKit 保持初始 OS 线程，预览窗口不在 TUI 进程内运行。
- 新增搜索前缀时在 `search_predicates.go` 的 `searchPrefixes` 注册编译器，布尔语法和输入处理无需改动；属性匹配使用扫描快照，避免每次按键读取磁盘。

原生代码可用 clang-format 格式化；Go 的标准检查不额外要求安装 clang-format。

## 扩展规则

应用规则优先放在 `rules/official.yaml`，提升包版本后独立发布，无需重编译。开发流程、继承、namespace 与信任验证见[规则包管理](rule-packages.md)。`internal/app/app_presets.json` 仅保留稳定的核心规则；其原子格式示例：

```json
{
  "id": "example",
  "name": "示例应用",
  "rules": [
    {
      "name": "媒体缓存",
      "paths": ["~/Library/Caches/example/*/media"],
      "include": ["mp4", "mov", "jpg"],
      "exclude": ["mov"]
    }
  ]
}
```

将条目追加到现有 JSON 数组中。应用 `id` 与 `aliases` 全局唯一，使用小写字母、数字、连字符或下划线；同一应用内的规则名唯一。全局规则路径为绝对路径或 `~/` 路径，支持 Go `filepath.Glob` 的 `*`、`?` 和字符集合。账号目录优先使用通配符，避免固定用户名或账号 ID。文件规则的 `include`、`exclude` 可省略，语义与 CLI 类型过滤一致。

文件类型预设使用 `scope: roots`、`entry: file`、`paths: ["."]`，在 `include` 中列扩展名。路径相对于每个输入根，不能越过扫描范围。此类规则可与 CLI 过滤或 find 查询组合，不填写目录识别字段。media 通过 query 引用 photo/audio/video，无需重复扩展名；`file_type_rules_test.go` 会检查集合一致性、分类、组合、多根及相对 find 匹配。

项目整目录规则示例（放入预设的 rules 数组）：

```json
{
  "name": "项目编译缓存",
  "scope": "project",
  "entry": "directory",
  "paths": ["."],
  "directory_names": [".my-build"],
  "project_markers": ["my-project.json"],
  "require_markers": true,
  "skip_dirs": [".git", "node_modules"]
}
```

项目路径限定在扫描起点内。名称模式不含路径分隔符；`require_markers` 检查直接父目录，`directory_markers` 要求候选内存在普通标识文件（如 pyvenv.cfg）。`exclude_ancestors` 对完整祖先目录生效，包括扫描起点上方的 pnpm-store；`skip_dirs` 约束扫描起点下的遍历。整目录规则不填写扩展名过滤。全局规则可用 `project_plist` / `project_key` 定位项目。新增规则只需改 JSON。

多条规则匹配后合并；文件规则继续叠加 CLI 过滤，整目录规则只接受列表搜索。未知字段、重复应用 ID、无效路径模式及类型规则会被拒绝。`app_presets_test.go` 验证多账号、多应用、多规则、目录重叠去重，以及 CLI/find 过滤的组合行为。运行 `make check` 后可用 `./bin/findo rule list` 查看已打包的配置。

`scan_directories_test.go` 验证项目识别、标识约束、符号链接、目录去重和窄窗口显示；默认 macOS 目录收集测试只移动临时目录。`FINDO_TEST_TRASH=1 go test ./internal/app -run TestNativeDirectoryTrashUndoIntegration -v` 验证测试目录的真实废纸篓移动与撤回。

## 产物

GitHub CI、双架构 Release、Homebrew formula 与安装器的完整流程见[发布指南](releasing.md)。本地可运行 `make distribution-check` 验证分发脚本，`make package VERSION=0.8.0` 打包当前 macOS 架构；正式版本由标签注入。面向用户的三种安装方式见[安装说明](installation.md)。

`bin/` 和 `dist/` 被 Git 忽略。源码发布包应包含 `cmd/`、`internal/`、`docs/`、`examples/`、`rules/`、Go 模块文件、README 和 Makefile，不包含缓存宿主、用户终端配置或测试临时文件。

## 组合规则和查询编译

额外 JSON 数组中可用 `{"id":"my-docs","name":"旧文档","query":"rule:doc mtime:+30d !backup"}` 定义组合规则，使用 --rules-file 加载。原子规则继续使用 rules：scope: roots 继承输入根，scope: project 发现项目目录，省略 scope 使用固定 paths。组合规则只有 query，不能同时设置 rules。

查询测试应核对结果和扫描来源，尤其是 OR 中固定规则、原生 find 全局 AND、否定补充判断、相对根的 -path、目录汇总大小及父子合并顺序。列表规则匹配应确认不会启动额外扫描。新增 find 下推条件时，只有确实等价的子树才能在 NOT 下使用。

## 配置和名称迁移

完整结构见 [rules.md](rules.md)，示例为 examples/findo-rules.yaml。新增类别通常只需配置 when、project 和 display。配置测试覆盖 YAML/JSON、默认文件、相对根、来源替换/追加、嵌套与交集、目录资源、循环，以及多 Emoji 的显示宽度。文件操作层不依赖展示字段。

需要编程逻辑时，配置 roots.resolver 或 classifier.resolver，以 argv 启动外部程序；一个 JSON 请求通过 stdin 传入，一个 JSON 响应通过 stdout 返回。前者提供绝对根路径，后者提供任意字符串字段供 {meta.xxx} 使用。协议和缓存策略见 rules.md，macOS 缓存及 app 归属逻辑只放在 examples/macos-cache-resolver.py 中。rule_resolver_test.go 使用测试进程验证协议、超时/取消、输出限制、相对工作目录、未知归属回退、扫描内复用、刷新和无关规则不执行。
