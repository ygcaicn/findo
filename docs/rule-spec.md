# 规则规范 v1

本文定义当前已实现的规则语言与运行契约。编写新规则从[编写指南](rule-authoring.md)开始；完整字段示例及协议见[配置参考](rules.md)，分发与授权见[规则包](rule-packages.md)。

## 文档与节点

```yaml
version: 1
namespace: personal
rules:
  cache:
    name: 应用缓存
    description:
      zh-CN: 应用的可重建缓存。
      en: Rebuildable application caches.
    roots:
      paths: ["~/Library/Caches/Example*/"]
    priority: 200
    category: cache.browser
    labels: [cleanable, rebuildable]
    aggregate:
      id: "{root.path}"
      name: "{root.name}"
    rules:
      old-files:
        query: "type:f path:*/Cache/Cache_Data/* mtime:+7d"
        aggregate:
          id: old-files
          name: "{root.name}超过7天的缓存文件"
        display:
          name: "{entry.name}"
```

| 文档字段 | 类型与含义 |
| --- | --- |
| `version` | 配置格式版本，当前为 `1` |
| `namespace` | 可选命名空间；引用完整 ID 形如 `cache.old-files@personal` |
| `extends` | 父配置列表；元素为来源字符串或 `{url?, path?, namespace?}`，url 与 path 可共存，旧 source 继续兼容；path 相对声明文件解析，订阅包必须提供 HTTPS URL。省略 namespace 保持原样，`.` 纳入当前 namespace，其他合法名称覆盖 namespace；同名规则需显式 override |
| `rules` | ID 到规则节点的映射 |
| `classifiers` | 识别条件、标签、类别、项目与展示元数据 |
| `badges` | 展示标记定义；标记与语义标签相互独立 |

| 递归节点字段 | 类型与含义 |
| --- | --- |
| `name` | 可选字符串，省略时使用节点 ID；不是聚合键 |
| `description` | 字符串或语言到字符串的映射 |
| `aliases` | 可选别名列表，沿用普通规则名称解析 |
| `roots` | 本节点及后代继承的来源声明 |
| `query` | 可选、完整、独立的搜索表达式 |
| `rules` | 可选子节点映射，结构深度用于编排与导航 |
| `aggregate` | 可选 `{id, name}`，声明一个可进入的分组层 |
| `capture` | 可选 `{from, regex}`，在进程内提取命名分组 |
| `resolver` | 可选候选精筛程序；必须同时存在 query |
| `priority` | 可选分类优先级，默认 0；不影响 query 或遍历顺序 |
| `category` | 可选类别，与 classifier.category 语义相同 |
| `labels` | 可选语义标签列表，与 classifier.labels 语义相同 |
| `display` | 本层及后代的展示设置；聚合行使用图标、标记、次要文字和提示，真实成员还使用名称/回退 |
| `hooks` | `before_trash` / `after_undo_trash` 的程序定义 |
| `ref` | 挂载另一个规则的完整定义与子树 |

节点不声明独立的 `type`、`scope` 或 `when` 字段。类型在 query 中写；priority/category/labels 可以在 rule 内直接声明，也可用外部 classifier 绑定。递归 `rules` 映射与旧 `rules` 数组、旧 `sources` 形式不能在同一节点混用；旧配置仍受兼容支持。

`ref` 可以覆盖挂载点的 aggregate、priority、category、labels、display 和 hooks，不能同时声明 roots、query、resolver 或子 rules。被挂载的来源、查询和子树保持原定义语义；循环 ref 拒绝加载。

## 查询与来源

每个节点只执行自己完整写出的 query。父 query、路径和 type 不自动追加到子 query；树的上下级不代表查询 AND 或路径拼接。

```text
扫描候选(root) = root AND (Q1 OR Q11 OR Q12 OR Q111 OR ...)
节点命中(n)    = 有效root(n) AND Qn
```

同一实际来源与遍历策略的查询可以合并扫描，但必须保留每个节点的独立命中身份。无 query 的编排节点不贡献一个 true 分支。query 可同时包含 `type:f`、`type:d`，也可放在非叶节点；有子节点的查询结果用于识别/锚定，实际操作成员由后代叶节点决定。

| 条件 | 含义 |
| --- | --- |
| 空格 / `or` / `!` / `()` | AND / OR / 否定 / 分组；优先级为 !、AND、OR |
| `name` / `iname` | 名称 glob，分别区分/忽略大小写 |
| `path` / `ipath` | 完整路径 glob，`*` 可以跨目录分隔符 |
| `match` / `imath` | path / ipath 的兼容别名 |
| `re` | Go 正则；`regex` 使用原生 find 兼容语法 |
| `type:f` / `type:d` | 普通文件 / 目录；两者允许 OR，不改变子节点类型 |
| `size` | 文件大小或已测量的整目录大小条件 |
| `mtime/mmin` 等 | 修改、访问、变更或创建时间条件，详见[时间语法](usage.md) |
| `mindepth` / `maxdepth` | 相对实际扫描根的深度；根自身为 0 |
| `rule:ID` | 引用已定义规则；节点 query 中引用递归节点时复用其 own query，无 query 的节点提供子树并集 |
| `label:ID` | 匹配扫描分类得到的标签；列表筛选不扩大来源 |

有单位的 `mtime:+7d` 按精确时间间隔判断；裸 `mtime:+7` 沿用 find 的天数桶，不能互换。query 是 findo DSL，不能把原生 `-prune`、`-exec` 或 shell 命令直接放进去。CLI 的原生 find 参数与完整 query 整体 AND。

子节点省略 roots 时继承最近有效来源。roots 的模式为 inherit、replace、append；省略 mode 且有 paths/resolver 时为 replace，否则 inherit。

| roots 字段 | 契约 |
| --- | --- |
| `paths` | 路径/glob 列表。支持 `~`；普通相对路径以定义文件所在目录为基准 |
| `resolver` | operation=roots 的外部程序，返回绝对的字面根路径 |
| `prune` | 目录遍历剪枝条件，与所有节点 query 独立 |

roots.paths 使用 Go filepath.Glob：`*` 不跨路径段，不支持 shell 花括号展开，`**` 不表示递归。路径 query 的 glob 与 roots glob 是两种不同语义。来源按实际物理路径解析，不存在的静态路径或 glob 无匹配产生空来源。

有 roots resolver 时，paths 是相对其返回根的 glob 后缀；不能用绝对路径、`~` 或 `..` 越过返回根。返回 `paths: []` 表示没有来源。

### prune

```yaml
roots:
  paths: ["/Applications"]
  prune: "type:d path:*.app/*.app"
```

遇到匹配目录后停止向下发现候选；匹配目录本身仍可被 query 选中。等效遍历为 `(PRUNE条件 -a -prune -o -true) -a (节点查询OR)`。

仅支持 type、path/ipath、name/iname、match/imath 与布尔组合，不接受 label、rule、size、裸词或外部程序。省略 roots 时继承策略；显式 inherit+prune 替换继承来源的策略；append 的显式 prune 应用于合并来源。另行声明的嵌套 root 可独立扫描。

prune 不保护整目录操作内部的内容。若叶节点选中整个目录，移动与大小测量依然面向完整目录。完整根索引保留全量库存，prune 约束查询投影；直接扫描、结果索引和完整根索引投影的候选语义一致。

## 聚合身份、成员和操作

`aggregate.id` 是本层局部 ID 模板，必须为非空字符串；`aggregate.name` 是展示标题，省略时回退节点 name。没有 aggregate 的节点不会额外包一行。

```text
group_key = SHA256(JSON([parent_key, node_instance_id, source_identity, local_id]))
```

规则实例包含完整节点路径与 namespace/ref 挂载位置；有数据来源的节点加入实际 root 身份。无 roots/query 的编排父节点允许跨来源聚合。不能用标题、stem、路径前缀或字符串分隔符拼接代替身份；`a1.app`、`a1`、`a1-contents` 相互独立。

当 aggregate.id 使用 `{entry.path}` 且本节点命中目录时，建立真实目录锚点。后代按完整路径段找到最近匹配的祖先目录锚点；`.app → Contents → so` 的层级归属由此建立。找不到必需键或目录归属时保留独立条目并给出提示；同键不同标题报错。

父行的操作成员是后代叶节点命中的去重并集。底层每个物理路径只存一份，多分支可以引用同一条目；中间目录锚点不自动成为操作目标。叶节点允许混合文件与目录。

目录 D 与后代 F 同时作为叶成员时：列表与计数保留 D、F；大小按目录覆盖去重；删除/收集只移动 D，F 被覆盖，不再单独执行 hook。选择多个组也按同一覆盖关系去重。

每次 Space 选择固定当时的实际成员 ID；过滤、分页与进入层级不会缩减选择，刷新新增成员不会自动加入。刷新会复核文件身份，替换同路径文件不继承旧选择。一次 d/c 的成功移动组成一个撤回步骤；u 恢复实际移动单位。

ID 随身份元组稳定，标题、语言、排序、截断不参与 ID。包含 entry.path/root.path 的身份随相应路径重命名而改变，不承诺跨重命名保留分组或选择状态。

## 命名、字段提取与分类

| 字段 | 值 |
| --- | --- |
| `{root.path}` / `{root.name}` | glob/resolver 得到的实际绝对根 / 末级名称 |
| `{entry.path}` / `{entry.name}` | 实际完整路径 / 文件或目录本名 |
| `{entry.relative_path}` | 相对本次实际 root 的路径 |
| `{entry.stem}` / `{entry.parent.name}` | 去掉最后扩展名的名称 / 父目录名称 |
| `{capture.FIELD}` | 正则命名捕获 |
| `{meta.FIELD}` | 节点或分类 resolver 返回的字符串元数据 |
| `{project.name}`、`{project.path}`、`{project.short_path}` | classifier 识别的项目名称或路径；每个字段单独使用 |
| `{category}` / `{format}` | classifier 类别 / 文件格式标识 |

```yaml
capture:
  from: root.path
  regex: '/Google/(?P<browser>Chrome[^/]*)(/|$)'
aggregate:
  id: "{root.path}"
  name: "{capture.browser}"
```

capture.from 接受 root.path、root.name、entry.path、entry.name、entry.relative_path。root 捕获按本轮实际根缓存；条目捕获按条目求值。命名使用字段替换与 Go 命名正则，不执行 lambda、shell 或任意表达式。

display.name/fallback/secondary/tip 与 aggregate.name 接受字符串或语言映射；所有翻译模板在加载时校验。回退顺序为当前语言、普通字符串、en、zh-CN、zh-TW、其余语言按键排序。display.icon 为普通字符串，display.badges 为标记 ID 列表；display 控制成员及聚合行的展示，aggregate.name 控制组标题。

### 展示继承

rule.display 按规则树从上到下逐字段继承，未声明的字段沿用上级，下级显式声明的同名字段覆盖继承值。这也适用于聚合节点，不需要把图标或标记重复写在每一层。

| 字段 | 聚合行行为 |
| --- | --- |
| icon | 继承上级；本层设置则覆盖，空字符串隐藏图标。未配置时为 ▸ |
| badges | 继承上级；本层列表完整替换，`[]` 清空继承标记 |
| secondary | 继承/覆盖；与内建成员数并列显示，不替换数量 |
| tip | 继承/覆盖；仅用于说明，不承担文件路径或预览目标语义 |
| name / fallback | 用于真实成员；聚合标题始终使用 aggregate.name / 节点 name |

真实成员以分类结果为基础，下级显式 display 字段同样可以覆盖上级提供的展示。priority 继续用于分类顺序，不改变展示树的继承方向；labels/category 的查询识别范围不因展示继承扩大。外部 classifier 的识别结果不从任意成员推断为聚合外观，聚合外观使用规则树上声明的 display。

聚合的展示在构建索引时解析并缓存；切层和绘制不重新遍历成员或执行 resolver/hook。模板使用该聚合的命名上下文；逻辑组的 entry.name 为组标题、entry.path 为空，真实目录组使用目录条目。复制位置和原生预览路径独立于 tip 保存。

规则内的 priority/category/labels 会生成一条隐式 classifier，when 自动取所属完整规则 ID，无需也不接受重复声明 when；其 display 一同进入现有分类流程。旧 sources/原子规则也支持这些字段。外部 classifiers 继续用于独立配置识别逻辑、项目识别或 metadata resolver。

有独立 query 时只分类本节点精确命中；无 query 时分类子树并集。标签和类别不因父子结构自动继承，查询条件也不改变。内联分类与外部分类共享标签去重合并、类别和展示字段覆盖、badge 校验与 label 循环检测。

用户分类仍晚于内置分类；同层 priority 越大越晚应用。同优先级下，内联分类先于外部 classifier，便于外部统一覆盖；多个内联节点先父后子，同深度按完整 ID 排序；多个外部 classifier 按 ID 排序。分类阶段的 labels 与 badges 是合并贡献，空列表不移除其他命中分类的贡献；树展示层的下级 display.badges 则按上表完整覆盖继承值。

仅声明 display 的既有树节点继续使用分支展示模板和继承关系；需要其 display 参与分类基础样式的优先级排序时，可显式声明 priority: 0。内联 display 支持 root/capture/meta 字段，索引加载后保留模板所属节点的上下文；聚合标题继续由 aggregate.name 控制。

classifier.when 可以引用任意完整节点 ID。绑定有 query 的节点只识别该节点自己的精确命中，包括 root、深度、prune 和 query resolver 的结果；绑定无 query 节点使用子树并集。类别和 labels 加给真实命中条目，不给虚拟组自动继承。树内标签过滤保留存在匹配成员的组。

先计算无标签依赖的节点，再生成分类标签，最后计算依赖标签的节点。classifier.when 禁止直接或间接依赖 label，包含经节点 query 的依赖，避免循环；隐式 classifier 的所属节点同样受此限制。

## resolver 与 hook

统一执行格式为 `command: [program, arg1, ...]`，可设 timeout_ms（默认 3000，最高 60000）；按 argv 启动，不经 shell 展开。工作目录为定义文件所在目录，权限为当前用户，stdout/stderr 各最多 1 MiB，超时与输出限制不构成沙箱。

| 阶段 | operation 与响应 | 失败行为 |
| --- | --- | --- |
| roots.resolver | roots → `{"paths":["/absolute/path"]}` | 程序/协议错误使查询报错；不可访问的动态来源跳过并披露 |
| 节点 resolver | select → `{"include":true,"values":{...}}` 或 `{"include":false}` | 拒绝只影响本节点；程序/协议错误使扫描报错 |
| classifier.resolver | metadata → `{"values":{...}}` | 保留条目并回退名称，错误进入提示，不充当删除许可 |
| before_trash | `{"allow":true,"state":...}`，allow 必须显式给出 | false、超时、崩溃、协议/输出错误均阻止本条移动，其他条目可继续 |
| after_undo_trash | `{}` | 原文件已恢复；保留待完成 hook，再按 u 只重试未完成阶段 |

请求均为 version=1 JSON；roots/metadata/select 的字段及 hook 的 entry、matches、metadata、state、trash_path、storage_dir 详见[完整协议](rules.md#文件操作-hook)。扫描、预览、配置加载与规则列表不执行操作 hook。只有成功原生恢复后才执行 after；每个实际移动条目的同一规则 hook 去重执行。

before/after 共享每条目、每规则独立的 0700 storage_dir，随撤回记录保留。完成标记持久化并提交撤回日志后清理；超出 100 步历史时回收关联存储。before 拒绝或 move 失败的残留存储保留并披露，后续 d 使用新目录；此类残留不自动过期，需要按错误路径恢复/清理。after 重试沿用原目录与 state。

当前不限制 storage_dir 的磁盘字节配额，也没有按时间自动回收。外部副作用与原生 Trash 移动不构成事务，备份、幂等与冲突恢复由 hook 实现。当前主操作始终是文件/目录移动，不提供“外部命令已处理、跳过原生移动”的完成模式。

远程包的 roots/select/metadata resolver 与所有嵌套 hook 同属可执行内容；每个新快照分别确认来源和执行授权。`--trust` 只确认来源，自动化另需 `--trust-resolvers`。加载与执行复核原快照授权，安装/列出规则不执行程序。详见[安装与信任](rule-packages.md#安装与信任)。

## 列表行为

| 行为 | 契约 |
| --- | --- |
| 导航 | j/k 上下，h/← 返回，l/→ 进入；Enter、右键、双击进入聚合 |
| 选择 | Space 切换当前成员/整组；Tab 保留兼容选择快捷键，l 不选择 |
| 预览 | p 打开/关闭；真实目录走原生目录预览，逻辑组生成最多 1000 行本层子组/成员快照 |
| 排序 | 默认大小降序；支持大小、展示名称、修改时间升降序，组时间取最新成员 |
| 确定顺序 | 主字段相同时按展示名小写键、真实路径/稳定聚合键排序 |
| 未知大小 | 单条未知显示 —；聚合与总计显示已知下界加 +，如 12 MiB+，全未知为 0 B+ |
| 覆盖与未知 | 已知目录覆盖内部成员；未知目录保留已知子成员的去重下界并标记 + |
| 分页 | 可视页为 max(1, 终端高度-11)，PgUp/PgDown 翻页；选择不绑定页码 |
| 返回状态 | 恢复父层光标、滚动、过滤与排序；结果变化时将光标限制到有效行 |
| 空结果 | 未命中成员或目录锚点不生成组；已命中的空目录锚点及编排祖先可保留，大小/成员数为 0 |
| 截断 | 按终端列宽处理 CJK、组合字符、ANSI，省略号为 …；原文、ID、路径不变 |

逻辑组预览临时文件随预览控制器关闭清理，预览操作仍绑定原成员。空目录锚点可正常预览，但不会因没有成员而被自动当作删除对象。规则树导航不设固定层数；查询引用、展开分支与节点数量仍受编译复杂度预算限制。
