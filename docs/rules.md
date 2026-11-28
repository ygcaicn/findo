# findo 规则与展示配置

findo 的定位是：**查找、预览、选择、清理、收集**。查询定义来源和结果，识别器定义图标、项目名称和提示。展示名称与真实文件名分别保存。

## 加载配置

默认在 `$XDG_CONFIG_HOME/findo` 中寻找第一个存在的 `rules.yaml`、`rules.yml` 或 `rules.json`。未设置 XDG_CONFIG_HOME 时使用 `~/.config/findo`。读取时不创建目录。

`--rules-file` 可重复指定。加载顺序为核心、已安装规则包、默认用户文件、rules.d、显式文件；同一实际文件只加载一次。JSON 使用与 YAML 相同的对象结构，旧 JSON 数组格式继续支持。

~~~sh
findo ~/Program --rules-file examples/findo-rules.yaml -q 'rule:workspace'
findo rule list --rules-file examples/findo-rules.yaml
findo --rules-file examples/findo-rules.yaml -q 'rule:wework-media' --explain
~~~

[完整示例](../examples/findo-rules.yaml)可直接使用。

[规则包管理](rule-packages.md)支持 URL 订阅、YAML 继承、namespace、版本更新和回滚。[清理规则集](cleanup.md)中的 CoreDevice 与企业微信规则由官方包提供；`cleanup`、`dev-cache`、`dev-dependencies` 均由官方包提供，核心只保留通用文件和项目识别规则。

## 搜索规则

~~~yaml
version: 1

rules:
  workspace:
    name: 文档和项目资源
    sources:
      - roots: {mode: inherit}
        select:
          files: "rule:doc or rule:photo"
          directories: "rule:node_modules or rule:venv"

  app-media:
    sources:
      - roots:
          mode: replace
          paths: ["~/Downloads/app-cache"]
        select:
          files: "rule:photo or rule:video"

  combined:
    query: "rule:workspace or rule:app-media"
~~~

每个规则选择 sources、query 或旧版原子 rules 中的一种，不能混用。ID 取映射键，name 可省略；aliases 可定义别名。引用名称不区分大小写。

query 可嵌套引用。直接、间接、别名或否定形成的循环都会被拒绝，错误列出引用链。最多 64 层、8192 展开节点、256 扫描分支。

同名搜索规则默认报错，需要显式替换：

~~~yaml
version: 1
rules:
  media:
    override: true
    query: "rule:photo or rule:video"
~~~

### 根路径

| mode | 含义 |
| --- | --- |
| inherit | 继承调用方的根；最外层使用 CLI 根，未指定时使用当前目录 |
| replace | 完全使用自身 paths |
| append | 合并继承根和 paths，去重后扫描 |

省略 roots 默认继承。只有 paths 或 resolver 时默认 replace。显式 inherit 不接受 paths/resolver，replace/append 需要 paths 或 resolver。

绝对路径保留，`~` / `~/` 展开主目录；其他路径以**当前规则文件的目录**为基准。paths 支持文件系统 glob，星号匹配一个路径段；缺失匹配视为空结果。根可以是目录或单个普通文件。查询的 match: 通配符则可跨目录。

子规则未指定根时继承上下文；子规则显式 replace 使用自己的根。比如固定缓存来源里的 files: rule:doc 会在缓存来源筛选文档；官方包的 wework 使用 replace，独立于输入根。

### 可编程 resolver

规则有两个外部程序扩展点：`roots.resolver` 发现扫描根，`classifiers.<id>.resolver` 提供展示元数据。程序可以用 Python、JavaScript 或任何可执行文件编写，自行读取文件、调用系统 API、访问其他来源；新增来源和识别逻辑无需修改 findo。Go 核心只处理调用协议，不包含 macOS 缓存或 app 归属逻辑。

~~~yaml
version: 1
rules:
  darwin-cache:
    sources:
      - roots:
          resolver:
            command: [python3, macos-cache-resolver.py]
            timeout_ms: 3000
          paths: ["*"]
        select: {directories: true}

classifiers:
  cache-owner:
    when: "rule:darwin-cache"
    resolver:
      command: [python3, macos-cache-resolver.py]
    display:
      name: "{meta.app_name}"
      fallback: "{entry.name}"
      secondary: "{entry.name}"
      tip: "{meta.app_status} · {meta.evidence} · {meta.app_path}"
~~~

`command` 是 argv 数组，直接启动程序，不做 shell 展开或占位符替换。工作目录是定义 resolver 的规则文件所在目录，所以脚本路径可以写相对路径。命令以当前用户权限执行，应将带 resolver 的规则文件视为可执行代码。

每次调用从 stdin 接收一个 JSON 请求，stdout 必须只输出一个 JSON 对象，诊断信息写入 stderr。

| operation | 请求 | 响应 |
| --- | --- | --- |
| roots | `{"version":1,"operation":"roots","home":"/Users/me","roots":["/work"]}` | `{"paths":["/absolute/cache"]}` |
| metadata | `{"version":1,"operation":"metadata","home":"/Users/me","entry":{"path":"/cache/app","name":"app","type":"directory","size":1024}}` | `{"values":{"app_name":"Example","evidence":"bundle-id"}}` |

`roots` 请求中的 roots 是 CLI 输入根；没有输入根时该字段可省略。返回的路径必须是绝对的**字面路径**，不是 glob。`paths: []` 表示没有来源。配置中 `roots.paths` 则作为相对 glob 应用到每个返回根上；省略时使用根自身，`["*"]` 选择其直接子项。不存在的路径为空结果。`append` 继续合并继承根；子规则可继承这些动态根。

metadata 的 `values` 是自定义字符串字典，可返回 app、设备、项目或任意领域的信息。字段名使用字母、数字、下划线，且不能以数字开头；模板用 `{meta.字段名}` 引用。`values: {}` 表示没有识别结果，缺失字段为空字符串。多个命中识别器的字段按应用顺序合并，同名字段由后者覆盖。元数据只影响展示，操作使用扫描得到的真实路径。

目录调用只在当前查询引用该来源时执行（包含用于排除结果的否定引用）；加载配置、`rule list` 和无关查询不会调用它。`--explain` 会解析实际来源，因此会执行目录 resolver。识别调用只作用于通过完整查询且命中 when 的条目。同一轮扫描缓存目录解析结果与同一程序、同一路径的元数据结果，列表搜索不再次调用；刷新重新解析。脚本应适合重复、只读调用。

默认每次调用超时 3 秒，`timeout_ms` 可设为 1～60000，0 使用默认值。stdout/stderr 各限制 1 MiB。取消扫描会取消当前调用。程序调用或协议失败会报错；动态来源中无法访问的路径会跳过，并在扫描统计和 explain 中披露。元数据解析失败会保留条目、使用名称 fallback，并将错误写入提示。

#### macOS 缓存示例

[macos-cache-resolver.py](../examples/macos-cache-resolver.py) 是独立的示例插件，依赖 Python 3 与 macOS 自带工具。它使用 `getconf DARWIN_USER_CACHE_DIR` 获得当前用户真实的缓存根，通过 NSWorkspace 查找与目录名完全一致的 bundle ID，并核对 bundle 元数据。Helper 的安装路径若位于主 app 内，会关联到外层 app，依据为 `embedded-bundle-id`；直接匹配为 `bundle-id`。未注册、已卸载的 app、系统服务或任意名称目录可能无法归属，此时保留目录名和 `unknown`，不会通过名称前缀猜测。

~~~sh
findo --rules-file examples/findo-rules.yaml -q 'rule:darwin-cache' --explain
findo --rules-file examples/findo-rules.yaml -q 'rule:darwin-cache'
~~~

将 YAML 与脚本一起复制到其他目录也可使用；修改脚本即可替换发现方式或归属策略。每个命中条目独立调用识别程序，适合整目录资源；大批量文件应由脚本自行做索引缓存或直接返回聚合目录。

### 选择文件和目录

- files/directories 字符串分别在普通文件或目录类型上执行查询。
- `files: true` 返回目录内所有普通文件，文件根则返回文件本身。
- `directories: true` 将每个目录根整体返回，只测量一次，不拆分内部子目录。
- false 或省略表示不返回该类型。
- 发现根内特定目录可用 `directories: "match:*/build"` 或 `directories: "rule:venv"`。

目录资源在外层条件未通过时，不退化为子目录结果。目录 size 使用递归逻辑大小；父目录与内部命中项合并，统计与操作只计算一次。原生 find 参数与整个 query 按 AND 组合，包括固定来源分支。

## 识别器

识别与搜索选择分开。普通 `-type d -name node_modules` 查询也会得到项目名、依赖图标和重建标记。识别在扫描时完成，列表搜索读取已有快照。

默认覆盖文件、目录、PDF、图片、音视频、Markdown、压缩包、数据库，以及 Node、Python、Xcode、Swift、Rust、Gradle、前端构建和共享包缓存。

~~~yaml
version: 1
classifiers:
  my-node-style:
    when: "rule:node_modules"
    priority: 100
    category: dependencies.node
    project:
      resolver: ancestor
      markers: ["package.json"]
      name_from:
        file: package.json
        field: name
    display:
      icon: "📦🟢"
      badges: ["rebuildable"]
      name: "{project.name}"
      fallback: "{entry.parent.name}"
      secondary: "{entry.name}"
      tip: "Node.js 项目依赖"

badges:
  rebuildable:
    icon: "🧹"
    label: 可重建
~~~

category 是类别字符串，不改变实际文件/目录类型。用户识别器优先于内置；同层 priority 越高越晚应用，同优先级按 ID 排序。主图标、名称和提示采用后应用值，标记去重合并。

同名识别器按字段覆盖，省略字段保留原配置。例如只改 PDF 图标：

~~~yaml
version: 1
classifiers:
  pdf:
    display:
      icon: "📄📕"
~~~

display.badges: [] 清除该识别器本身继承的标记；其他命中识别器的标记仍保留。

### 图标和提示

icon 是任意字符串，支持一个或多个 Emoji，包括 ZWJ 组合。badges 引用已定义标记，和主图标合并为一列。tip 是当前项说明，底部另显示真实完整路径。

按终端显示宽度排版，过长内容截断，不按单个字节或码点切图标。

~~~sh
findo ~/Downloads --icons emoji
findo ~/Downloads --icons text
findo ~/Downloads --icons none
~~~

text 用 F、D、PDF、PY 等文字及 * 标记；none 隐藏图标列。TERM=dumb 默认 text。列顺序为图标、大小、修改日期、名称；图标列没有表头，窄窗口隐藏日期，不显示百分比或占比条。

### 项目名称

ancestor 从父目录向上寻找 markers。name_from 读取 JSON、TOML、YAML 或 plist；field 可使用点分隔的嵌套路径。缺失、无效或超过 1 MiB 的元数据回退项目目录名。

xcode-workspace 使用 info.plist / WorkspacePath 关联原工作区，也支持项目内 build；无法关联项目的共享缓存保留自身名称。

| 资源 | 默认来源 |
| --- | --- |
| node_modules / 前端构建 | package.json 的 name |
| Python 环境 / 缓存 | pyproject.toml 的 project.name 或项目目录 |
| Rust target | Cargo.toml 的 package.name 或项目目录 |
| Xcode DerivedData | 原工作区名 |
| Swift / Gradle | 项目目录 |

### 模板字段

| 字段 | 内容 |
| --- | --- |
| {entry.name} | 实际条目名 |
| {entry.stem} | 去掉最后扩展名 |
| {entry.parent.name} | 真实父目录名 |
| {entry.path} | 真实完整路径 |
| {project.name} | 项目显示名称 |
| {project.path} | 项目完整路径 |
| {project.short_path} | 最短可辨识项目路径 |
| {category} | 资源类别 |
| {format} | 格式标识 |
| {meta.字段名} | resolver 返回的自定义字符串 |

name 取不到值时使用 fallback，再回退实际名称。普通文件默认文件名，普通目录默认目录名与 /；项目资源显示工程名和资源名称。同名结果补充最短可辨识路径。

模板只替换内置字段和 meta 字典中的数据，不执行代码；外部代码只在显式配置的 resolver 中执行。复制、预览、打开、收集、清理和撤回使用真实路径，展示不会改文件名。

## 名称迁移

命令、构建目标、Go 模块、原生预览宿主和新缓存目录均改用 findo。布局保存到用户配置目录的 findo/preview-window.json；新文件不存在时读取旧 fileclean 布局，后续保存到 findo，保留旧文件。

## 界面语言

默认跟随系统语言，支持简体中文、繁体中文和英文；不支持的系统语言回退英文。macOS 优先读取系统首选语言，FINDO_LANG、LC_ALL、LC_MESSAGES 可显式覆盖。用户文件名、项目名和配置中的自定义提示保留原内容。

~~~sh
findo --lang auto
findo --lang zh-CN
findo --lang zh-TW
findo --lang en
~~~

规则文件启动时加载；修改后重新启动生效。语言和图标设置不改变查询语法或真实文件操作路径。

## 标签筛选

使用 label: 匹配标签 ID，大小写不敏感，支持现有 AND、or、! 和括号。兼容 lable: 拼写；“可清理”可写成 label:可清理。

~~~sh
findo ~/Program -q 'rule:python label:cleanable'
findo ~/Program -q 'rule:python label:cache'
findo ~/Program -q 'rule:python label:build'
findo ~/Program -q 'rule:python label:environment'
findo ~/Program -q '(rule:python or rule:node_modules) label:cleanable'
~~~

进入列表后可输入 /label:cleanable，只筛选已发现条目。单独的启动 label: 条件沿用默认文件范围；目录资源用相应 rule: 确定来源和操作单位。

标签与展示标记分开。内置可重建资源带 cleanable、rebuildable，隐藏 🧹 不会移除语义标签。类别还提供 cache、environment、build、python、node 等标签；格式可提供 pdf、jpg 等。自定义标签在识别器中定义：

~~~yaml
version: 1
classifiers:
  review-docs:
    when: "rule:doc"
    labels: ["review"]
~~~

标签不随界面语言改变。识别器 when 不得直接或通过规则依赖 label:，以避免循环分类；标签条件可在搜索、query 和 sources 选择中使用，分类后执行完整匹配。

## Python 资源

rule:python 组合以下规则：

| 规则 | 条目 |
| --- | --- |
| python-cache | __pycache__、.pytest_cache、.mypy_cache、.ruff_cache、.tox、.nox、.hypothesis、.pytype、.pyre 等缓存目录 |
| python-build | 有 Python 项目标识的 build、dist、*.egg-info、*.dist-info、.eggs、htmlcov |
| python-bytecode | .pyc / .pyo 文件，排除 pnpm-store |
| venv | 带 pyvenv.cfg 的虚拟环境 |

pycache / __pycache__ 别名只选择 python-cache。缓存和字节码带 cache，构建产物带 build，虚拟环境带 environment；这些资源均有 python、cleanable、rebuildable 标签。build/dist 等名称须有直接父级 Python 项目标识才会纳入。
