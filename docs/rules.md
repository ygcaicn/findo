# findo 规则与展示配置

findo 的定位是：**查找、预览、选择、清理、收集**。查询定义来源和结果，识别器定义图标、项目名称和提示。展示名称与真实文件名分别保存。

文档入口：[规则规范 v1](rule-spec.md)定义运行契约；[编写指南](rule-authoring.md)提供从最小 query 到递归聚合的步骤；[完整案例](../examples/recursive-rules/README.md)可直接运行。本文保留完整配置与协议参考。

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

原有规则选择 sources、query 或旧版原子 rules 数组中的一种。递归规则另支持 roots、完整 query 和子 rules 映射，见下文。ID 取映射键，name 可省略；aliases 可定义别名。引用名称不区分大小写。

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

远程订阅规则包也支持 roots、节点选择、metadata resolver 与两个操作 hook，hook 与 resolver 共享同一个执行授权范围。安装新快照时必须分别确认来源与执行授权；`--trust` 只确认来源，自动化执行授权还需 `--trust-resolvers`。远程快照不附带脚本下载，命令的相对路径以本地快照目录为基准。详见[规则包安装与信任](rule-packages.md#安装与信任)。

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

## 递归规则与聚合列表

每个节点的 query 完整、独立；相同实际 root 下的节点查询做 OR 后共同扫描，扫描结果保留各节点的命中标记。父子结构用于分组和导航，不追加父 query、路径前缀或 type 条件。没有 query 的节点只参与编排，不贡献一个 true 分支。

```yaml
version: 1
rules:
  applications:
    roots:
      paths: ["/Applications"]
    rules:
      app:
        query: "maxdepth:10 type:d path:*.app"
        aggregate: {id: "{entry.path}", name: "{entry.name}"}
        rules:
          contents:
            query: "maxdepth:10 type:d path:*.app/*Contents"
            aggregate: {id: "{entry.path}", name: "{entry.name}"}
            rules:
              so:
                query: "maxdepth:10 type:f path:*.app/*Contents/* iname:*.so"
```

这里有三个独立分支：app 目录、app 内的 Contents 目录、Contents 内的 so 文件。构建结果是三个分支的 OR；公共深度上限可用于减少扫描。type 判断当前条目的真实类型，父层 type:d 不影响子层 type:f；同一叶子也可以用 `(type:f or type:d)` 混合类型。

子节点省略 roots 时使用最近祖先声明的来源。roots 的路径、glob、inherit/replace/append 和目录 resolver 协议与 sources.roots 相同。配置仍兼容旧 rules 数组与 sources 形式；同一节点的旧发现形式与递归发现形式互斥。

节点 query 内的 `rule:其他节点` 复用该节点自己的完整条件；没有独立 query 的编排节点提供其子树并集。CLI 入口 `-q 'rule:applications'` 扫描并浏览整个入口子树。循环查询引用和循环 ref 都会拒绝加载。

### 遍历剪枝（prune）

`roots.prune` 在遍历遇到匹配目录时停止向下搜索。例如跳过嵌套 app 的内部：

```yaml
roots:
  paths: ["/Applications"]
  prune: "type:d path:*.app/*.app"
```

该条件等价于 find 的 `-type d -path '*.app/*.app' -prune` 遍历动作，但与节点的结果条件独立。实际执行为 `(PRUNE条件 -a -prune -o -true) -a (节点查询的OR)`：匹配目录本身仍可被 query 选中，后代不再作为查询候选遍历。目录大小测量仍可能读取完整目录内容。prune 不代表禁止删除；若操作叶子选中了整个目录，移动目录仍包含其全部内容。

支持 `type`、`path/ipath`、`name/iname`、`match` 与 AND、or、!、括号；不支持 label、rule、size 或 resolver。条件使用实际 root 下的完整路径，不随树的显示层级拼接。省略 roots 时连同来源继承；`roots: {mode: inherit, prune: "..."}` 可替换继承来源的剪枝条件。replace 使用新来源与自己的策略，append 的显式 prune 应用于合并后的来源。显式另开一个嵌套 root 可以独立扫描它。

直接扫描、查询结果索引与完整根索引投影执行相同的剪枝策略。`--index-root` 的底层完整目录库存仍保留全根内容，prune 约束本次查询投影，不裁剪库存。

### 分组、成员与键

aggregate.id 生成本层分组 ID，aggregate.name 生成组标题；display.name 控制展开后的真实成员名称，省略时保留文件或目录本名。没有 aggregate 的节点不额外包一行。

聚合行也使用 rule.display 的 icon、badges、secondary、tip。展示逐字段从上级传给后代；下级只覆盖自己声明的字段。badges 是整列覆盖，`badges: []` 清空继承标记；secondary 与成员数并列显示。display.name/fallback 用于真实成员，聚合标题仍使用 aggregate.name。tip 与复制/预览路径独立，修改提示不会改变文件操作。

```yaml
display:
  icon: "🧭"
  badges: [rebuildable]
rules:
  temporary-files:
    query: "type:f name:*.tmp"
    aggregate: {id: temporary-files, name: 临时文件}
    # 未设置 display，聚合行和后代沿用 🧭🧹。
    rules:
      special:
        query: "type:f name:special-*.tmp"
        aggregate: {id: special, name: 特殊临时文件}
        display:
          icon: "📦"
          badges: []
```

子层 `special` 及其后代显示 📦，不会继续显示继承的 🧹。展示样式预先缓存，切层不会为继承展示重新扫描成员。

分组身份由 **父组身份、规则实例路径、实际来源范围、本层 ID** 组成，先编码为结构化元组，再生成内部键。标题不参与身份；`a1.app`、`a1`、`a1-contents` 不使用前缀或字符串拼接归属。不同节点、ref 挂载点或来源下的相同局部 ID 相互隔离。

当 aggregate.id 使用 entry.path，且命中的是目录时，该行可以作为目录锚点。子目录与文件按完整路径段关联到最近的匹配祖先目录；`.app → Contents → so` 因此只在自己的目录范围内成树。无法识别聚合键或目录归属的操作叶子保留为独立条目，并在提示中说明原因；相同 ID 出现互相冲突的标题则报配置错误。

有子规则的行汇总后代操作叶子的成员集合，目录锚点本身不自动变成删除目标。示例中选择 app 或 Contents 行，操作的是下面实际匹配的 so 文件；目录本身需要由操作叶子明确匹配。底层路径只保存一份，多分支可引用同一记录。数量按唯一成员路径计算，大小按目录覆盖关系去重；实际操作同样去除被选父目录覆盖的子项。

操作叶子允许混合文件与目录。目录 D 与 D 内的文件 F 同时命中时，成员列表保留 D、F 两条，计数为 2；大小只计一次 D，删除只移动 D，F 作为被覆盖成员处理，不再单独移动或执行 hook。这里的“覆盖”依据完整路径段，不依赖名称前缀。撤回也按实际移动单位恢复。

测量失败或超时的未知条目大小为 `—`。聚合行与当前层总量显示已知下界并加 `+`，例如 `12 MiB+`；全未知时为 `0 B+`。已知大小的目录覆盖其内部未知文件时无需再加 `+`；未知目录下可测得的成员贡献已知下界，不重复累计已知目录与其子项。

ID 在同一规则实例、来源和局部 ID 不变时稳定，显示语言、标题、排序、分页与截断不参与 ID。使用 `{entry.path}` 或 `{root.path}` 的 ID 会随相应路径重命名而改变；不承诺重命名前后的聚合或选中状态自动关联。刷新时按实际文件身份核对选择，原路径被新文件替换不会继承旧选择。

### 浏览与操作

- `l`/`→`、右键单击、双击或 Enter 进入聚合，`h`/`←` 返回上一层；返回时恢复光标、滚动位置、筛选和排序。
- `p` 预览当前行：目录锚点使用真实目录的普通原生预览；逻辑聚合显示标题、去重成员数、大小和本层子组/成员快照，最多列出 1000 行，超出时提示进入分组查看。逻辑聚合即使有 source root 提示，也不会把该 root 当成预览目标。临时预览文件随预览控制器关闭清理，选择和操作仍绑定原聚合成员。
- 导航使用可继续增长的层级栈，当前层按需读取；已验证超过 64 层的层级，不受查询引用深度限制。表达式展开仍受正常的复杂度预算限制。
- Space 选择聚合行会展开为当时的成员 ID 集合，Tab 保留兼容选择；l 只用于进入层级。刷新新增成员不自动加入，路径被其他文件替换时不继承旧选择。
- `d`、`c` 打包处理成员，`u` 撤回这次操作中成功移动的成员；失败项保留原因和重试记录。组内没有成员时不会处理目录锚点。
- 每个实际成员继续独立执行文件身份复核和 hook。公共祖先的同一个 hook 不因多个命中分支重复执行，storage_dir 仍按实际成员隔离。

### 排序、分页与空结果

聚合与真实成员混排，默认大小降序；可按大小、名称、修改时间升降序。聚合大小使用上述已知下界；修改时间取成员中最新时间，空聚合显示 `—`。名称使用当前语言展示名的小写排序键；同主排序值时按名称键升序，再按真实路径或稳定聚合键升序，保证翻页时顺序确定。

这里的分页是终端可视窗口：每页 `max(1, 终端高度 - 11)` 行，PgUp/PgDown 按页移动，调整窗口高度后重新计算。当前层只在内存保存紧凑的行引用，具体条目按需从 SQLite 读取；分页、排序与过滤不会重置全局选择。进入子组从首行开始并清空该层过滤；返回恢复父层状态，结果变化时将光标限制到有效范围。展开是层级导航，没有绑定页码的额外展开状态。

glob 无匹配或静态 root 不存在时，该来源产生零行，不生成占位组；没有命中成员或目录锚点的逻辑聚合不生成行。已经由查询命中的真实目录锚点及其编排祖先可作为空行保留，其成员数和大小为 0；可正常预览目录，选择/删除不会把锚点自动当作目标。动态 resolver 返回不可访问来源的跳过信息仍按 resolver 契约披露。

### 命名与字段提取

新增模板字段：root.path 为实际展开根的完整绝对路径，root.name 为末级目录名，entry.relative_path 相对于该根。它们来自真实 root，而不是原始 glob。显示超宽时按终端列宽截断，完整值仍保留，ID 和文件操作不使用截断文本。

capture 在进程内用 Go 正则命名分组提取字段，regex 编译后复用；root 级字段每个实际 root 计算一次。字段用 `{capture.名字}` 引用：

```yaml
capture:
  from: root.path
  regex: '/Google/(?P<browser>Chrome[^/]*)(/|$)'
aggregate:
  id: "{root.path}"
  name: "{capture.browser}"
```

from 支持 root.path、root.name、entry.path、entry.name、entry.relative_path。也可写普通常量名称；模板与正则不执行外部程序。父节点的展示模板、capture 和命名上下文可以供后代使用，查询条件仍然独立。

展示名支持字符串或语言映射：`aggregate.name` 及 `display.name/fallback/secondary/tip` 与 description 使用相同的语言回退顺序（当前语言、普通字符串、en、zh-CN、zh-TW、其余语言按键排序）。所有语言的模板均在加载时校验；`aggregate.id` 必须是非本地化字符串。

```yaml
aggregate:
  id: "{root.path}"
  name:
    zh-CN: "{root.name}超过7天的临时文件"
    en: "{root.name} temporary files older than 7 days"
```

长名称仅在渲染时按终端列宽截断，末尾使用 `…`；CJK 宽字符、组合字符与 ANSI 样式按终端显示宽度处理。完整原文与路径保留，截断不参与键、搜索、预览路径或文件操作。

### 子节点识别与标签

rule 可以直接声明 priority、category、labels，并与 display 一起复用现有 classifier 流程：

```yaml
rules:
  chrome-cache:
    roots: {paths: ["~/Library/Caches/Google/Chrome*/"]}
    query: "type:f path:*/Cache/Cache_Data/* mtime:+7d"
    priority: 200
    category: cache.browser
    labels: [cleanable, rebuildable]
    display:
      icon: "🧭"
      badges: [rebuildable]
      name: "{entry.name}"
      secondary: "Chrome"
      tip: "浏览器缓存；退出浏览器后清理更彻底，重新访问网站会重建"
```

不写 when，它自动绑定当前完整规则 ID。有 query 的节点分类自身精确命中；无 query 的编排节点分类子树并集。priority 默认 0；与外部 classifier 同优先级时，先应用内联声明，再应用外部绑定。多个内联节点同优先级时先父后子；标签/标记去重合并，类别和展示字段采用后应用值。只声明 display 的旧树节点保留原有分支展示方式，显式加 priority: 0 可进入统一分类排序。

这些字段支持旧 sources 规则及 ref 挂载覆盖；不改变候选和操作单位。rule.resolver 仍负责 query 精筛，metadata resolver 与 project 识别继续放在 classifiers。完整字段与顺序见[规则规范](rule-spec.md)。

也可以用 `classifiers.when` 独立绑定任意完整节点 ID，例如：

```yaml
classifiers:
  chrome-profile-cache:
    when: "rule:chrome-cache.profiles"
    category: cache.browser
    labels: [cleanable, rebuildable]
```

在 namespace 内按现有规则名解析，跨包可写 `rule:chrome-cache.profiles@my-pack`。有独立 query 的节点只识别它自己的精确命中（包含 root、depth、剪枝和 query resolver 的判断）；无 query 的编排节点使用其子树并集。标签赋给真实命中条目，不赋给虚拟聚合行，也不自动传播到任意后代；树内 `label:cleanable` 会保留包含匹配成员的聚合行。

扫描先匹配不依赖标签的节点，再据此执行 classifier，最后匹配依赖标签的节点并完成分类。classifier 的 when 禁止直接或间接依赖 label，包括绑定的节点 query 依赖标签，以拒绝循环识别。列表筛选读取快照，不再运行 resolver。

### 节点 resolver

节点可给完整 query 附加 resolver，用于候选精筛及元数据解析。它只作用于该节点命中的候选，按 scan/refresh 重新执行；索引快照加载保留已有结果，手动刷新重新解析。需要在操作时仍成立的业务条件写入 before_trash。

```yaml
query: "type:f name:*.tmp"
resolver:
  command: [python3, select-cache.py]
display:
  name: "{meta.display_name}"
  fallback: "{entry.name}"
```

程序以 argv 启动，输入仍是版本 1 JSON：operation 为 select，包含 home、roots、entry，以及已识别的 values 字典。响应须为 `{"include":true,"values":{"display_name":"缓存文件"}}` 或 `{"include":false}`。values 可省略，返回字段仍为字符串；拒绝只影响当前节点，协议或程序错误会使扫描报错。父分组或成员展示使用所属节点自己的 resolver 元数据。

### 跨来源编排

无 roots 的编排节点可以通过 ref 挂载已有规则，继承它的来源、查询、子树和操作 hook。ref 也支持已有的旧 sources、原子规则和 query 组合。需要跨 root 汇总一行时，把 aggregate 放在无 roots/query 的编排父节点上：

```yaml
rules:
  caches:
    aggregate: {id: caches, name: 缓存}
    rules:
      chrome:
        aggregate: {id: chrome, name: Chrome缓存}
        rules:
          instances: {ref: "chrome-cache@macos"}
      telegram:
        aggregate: {id: telegram, name: Telegram缓存}
        rules:
          instances: {ref: "telegram-cache@macos"}
```

被引用的规则须已定义、安装并启用；不同来源分别执行查询，成员可在同一父组下汇总。远程包中的嵌套 roots/query resolver 和 hook 都会进入已有的双重确认流程，安装或列出规则不会执行它们。

[Applications 完整案例](../examples/recursive-rules/applications.yaml)与 [Chrome 案例](../examples/recursive-rules/chrome-cache.yaml)可直接由 --rules-file 加载，详见[运行说明](../examples/recursive-rules/README.md)。--explain 会列出独立节点条件及实际扫描计划。

## 文件操作 hook

搜索规则可通过 `hooks.before_trash` 和 `hooks.after_undo_trash` 执行自定义程序。它们只在移入废纸篓及撤回删除时执行；配置加载、扫描、预览、`--explain`、规则列表及收集操作不会触发 hook。

```yaml
version: 1
rules:
  app-cache:
    sources:
      - roots:
          paths: ["~/Library/Caches/example-app"]
        select: {files: true}
    hooks:
      before_trash:
        command: [python3, app-cache-hook.py]
        timeout_ms: 10000
      after_undo_trash:
        command: [python3, app-cache-hook.py]
        timeout_ms: 10000
```

`command` 的 argv、工作目录、用户权限、超时及输出限制与 resolver 相同。默认超时 3 秒，最多 60 秒，stdout/stderr 各限制 1 MiB。多个命中规则按规则 ID 排序，各执行一次 before；撤回后按相反顺序执行 after。命中由扫描记录确定，普通文件查找也可能命中带 hook 的规则，不要求查询中显式写出该规则。hook 可以自行重新检查文件、进程、Git、工具状态，或执行额外清理。

每个 hook 从 stdin 接收单个 JSON 请求，例如：

```json
{
  "version": 1,
  "operation": "before_trash",
  "rule": "app-cache",
  "home": "/Users/me",
  "entry": {"path": "/cache/item", "name": "item", "type": "file", "size": 1024},
  "storage_dir": "/Users/me/Library/Application Support/findo/hook-state/entry-123"
}
```

请求还可包含识别器产生的 `metadata` 字符串字典。before 必须在 stdout 返回 `{"allow":true}`；可同时返回任意 JSON `state`，例如 `{"allow":true,"state":{"sidecar":"saved"}}`。返回 `{"allow":false,"reason":"应用正在运行"}`、非零退出、超时或协议错误，都会阻止当前条目进入废纸篓，并显示原因；其他条目可继续。这是 fail-closed 契约：包括进程崩溃、缺少显式 allow、输出超限、无效/多余协议内容，均不降级为允许；也不自动重试该次 before。findo 在 hook 完成后重新检查文件身份并测量大小，拒绝被替换的目标。

递归规则的请求还包含 matches 数组，记录各独立节点的 ID、实际 root 及捕获/resolver 元数据。这是扫描时的命中快照，供 hook 识别成员来源；需要实时确认的状态由 hook 再检查。

只有文件成功从废纸篓恢复后才执行 after。此时 `operation` 为 `after_undo_trash`，`entry.path` 是恢复后的原位置，附加 `trash_path` 和 before 返回的 `state`；after 成功时返回 `{}`。文件恢复失败不会执行 after。after 失败时文件已经恢复，错误与待重试 hook 写回撤回记录；再按 `u` 只重试尚未成功的 hook，不重复移动文件或重复计算恢复数量。

### 条目存储

findo 为每个操作条目、每条命中规则创建独立的 `storage_dir`，目录权限为 `0700`。同一条目的 before/after 使用同一个目录，可以保存备份文件、额外清理路径清单、SQLite 文件或任意恢复参数，不需自己按路径构造全局缓存。

- 目录在执行 hook 前按需创建，位于系统用户配置目录的 `findo/hook-state/` 下；扫描不会创建它。
- 存储路径、JSON state、规则来源及待重试阶段随撤回记录持久化，重启后撤回仍可读取。
- after 成功先写入持久完成标记，撤回日志提交后清理对应存储；旧日志重放不会再次执行已完成的 hook。after 失败则保留，重试不会覆盖原始备份。
- 超出最近 100 步撤回历史时，对应存储一并删除。before 或原生移动失败时保留已有存储，并在错误中列出路径，便于恢复该 hook 已完成的额外动作。

存储当前没有磁盘字节配额或按时间自动回收；1 MiB 仅限制单次程序 stdout/stderr，不限制 storage_dir。hook 应自行限制备份体积。before 拒绝或原生 move 失败时没有成功移动可供 u 撤回，残留目录不会自动纳入 100 步历史回收；用户按错误列出的路径恢复或确认后清理。再次 d 是一次新操作，会创建新的 storage_dir，并再次执行 before，不复用失败目录。after 的失败重试则沿用原记录与同一目录。磁盘满或写入失败同样报错并保留可用备份，不推断外部副作用的恢复方式。

执行使用删除时的规则定义。本地配置必须与当时的快照一致；远程包可读取已经确认过的原历史快照，但须仍订阅并启用该来源。定义变化、授权撤销或备份缺失会阻止 hook，已完成的原文件恢复不会被撤销。

额外动作的恢复逻辑由 after 实现：先把必要数据写进 `storage_dir`，再执行清理。findo 自动撤回的是原条目的 Trash 移动，不会推断如何撤回外部命令。before 的副作用和原生移动不构成事务；进程中断也可能发生在副作用完成和记录落盘之间，因此 hook 应当幂等并自行保护备份与冲突文件。需要跨命令持有工具锁的动作仍由 hook 程序负责。

远程包中的 hook 与 resolver 使用同一双重确认流程；自动化需 `--trust --trust-resolvers`。执行授权覆盖披露的全部 resolver 和 hook 命令。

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

category 是类别字符串，不改变实际文件/目录类型。用户识别器优先于内置；同层 priority 越高越晚应用；同优先级下，内联规则声明先于外部 classifier，多个内联节点先父后子，同深度及外部 classifier 各按 ID 排序。主图标、名称和提示采用后应用值，标记去重合并。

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

text 用 F、D、G（聚合）、PDF、PY 等文字及 * 标记；none 隐藏图标列。TERM=dumb 默认 text。列顺序为图标、大小、修改日期、名称；图标列没有表头，窄窗口隐藏日期，不显示百分比或占比条。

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
