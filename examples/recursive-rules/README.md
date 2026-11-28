# 递归规则完整案例

这些案例可直接加载，使用当前[规则规范 v1](../../docs/rule-spec.md)。新规则的编写步骤见[编写指南](../../docs/rule-authoring.md)。

| 案例 | 配置 | 展示与操作 |
| --- | --- | --- |
| Applications | [applications.yaml](applications.yaml) | .app → Contents → so；目录锚点、独立 query、嵌套 app 剪枝 |
| Chrome | [chrome-cache.yaml](chrome-cache.yaml) | 按 Chrome/Chrome2 根分组，临时文件 → 7/14 天分支 → 实际成员 |
| Chrome hook | [chrome-cache-hooks.py](chrome-cache-hooks.py) | 删除前复核，before/after 使用同一条目存储 |

## 运行

```sh
make build
./bin/findo --rules-file examples/recursive-rules/applications.yaml \
  -q 'rule:applications@applications-example' --explain
./bin/findo --rules-file examples/recursive-rules/chrome-cache.yaml \
  -q 'rule:chrome-cache@chrome-example label:cleanable' --explain
```

移除 --explain 进入列表。j/k 移动，Space 选择，l/→ 或 Enter、右键、双击进入分组，h/← 返回。p 单独负责预览：目录锚点走普通原生目录预览，逻辑组展示本层子组/成员快照。

Applications 用于查找与浏览应用库，不声明这些库可以作为缓存删除。Chrome 示例的 hook 脚本与 YAML 须保持在同一目录；需要 Python 3，并在实际操作时复核进程与目标。清理/撤回验证使用专门创建的临时文件。

## Applications：完整 query 与目录锚点

```text
app       = maxdepth:10 type:d path:*.app
contents  = maxdepth:10 type:d path:*.app/*Contents
libraries = maxdepth:10 type:f path:*.app/*Contents/* iname:*.so
```

三个 query 在 /Applications 下独立匹配，构建时 OR，不追加父 query 或父路径。app 与 contents 的 aggregate.id 使用 entry.path，按完整路径段关联最近的匹配祖先：

```text
Foo.app
└─ Contents
   ├─ liba.so
   └─ libb.so
Bar.app
└─ Contents
   └─ libc.so
```

root 上的 `prune: "type:d path:*.app/*.app"` 会访问嵌套应用目录本身，不再向内发现候选。目录测量与整目录操作仍面向完整目录；prune 不保护删除目标内部的内容。

本例只有 libraries 为操作叶子。选择 Foo.app 或 Contents 只打包其后代 so 成员，锚点目录本身不会自动移动。a1.app、a1、a1-contents 按完整身份区分，不做名称前缀匹配。

## Chrome：重叠视图与动态根名

```text
temporary-files = type:f match:*/Cache/Cache_Data/* (mtime:+7d or mtime:+14d)
older-than-7    = type:f match:*/Cache/Cache_Data/* mtime:+7d
older-than-14   = type:f match:*/Cache/Cache_Data/* mtime:+14d
```

每层完整写出路径、类型和时间条件，三个 query 在各实际 root 下独立 OR。root.name 来自 glob 展开后的末级目录名，因此 Chrome2 的聚合标题自然使用 Chrome2。

| 文件 | 大小/年龄 | 命中 |
| --- | --- | --- |
| Chrome1/Default/Cache/Cache_Data/a.cache | 10 MiB，10 天 | 临时文件、7 天 |
| Chrome1/Default/Cache/Cache_Data/b.cache | 20 MiB，20 天 | 临时文件、7 天、14 天 |
| Chrome1/Default/Cache/Cache_Data/recent.cache | 5 MiB，2 天 | 不命中 |
| Chrome1/Other/outside.cache | 90 MiB，30 天 | 不命中 |
| Chrome2/Default/Cache/Cache_Data/c.cache | 40 MiB，16 天 | Chrome2 的临时文件及两个时间分支 |

Chrome1 的两个时间分支分别显示 30 MiB、20 MiB，父行仍为 30 MiB。相同文件可出现于多个视图，底层只保存一份，实际移动一次。两个 root 下的相同局部 aggregate.id 互不合并。

Chrome 根节点直接声明 priority/category/labels/display，自动绑定 `chrome-cache` 的子树并集，将 cleanable、rebuildable、cache.browser 标签赋给真实命中条目，不需要单独写 classifier 或 when；树内 label 过滤根据成员保留组。7 天聚合标题同时提供中英文映射，语言不参与聚合 ID。

顶层配置的 🧭🧹 会显示在 Chrome、临时文件、7/14 天这些聚合行及真实成员上。display 逐字段向后代传递；下级声明的同名字段覆盖继承值，例如 `display: {icon: "📦", badges: []}` 改为 📦 并清空继承标记。聚合标题保持 aggregate.name 的结果，成员数继续显示。

## 名称、外部程序与操作边界

名称优先使用 entry.name/root.name 或常量。需要从路径提取一部分时使用进程内命名正则：

```yaml
capture:
  from: root.path
  regex: '/Google/(?P<browser>Chrome[^/]*)(/|$)'
aggregate:
  id: "{root.path}"
  name: "{capture.browser}"
```

外部 resolver 用于动态来源、系统查询或候选精筛；命名模板不执行任意表达式。清理保护写在 before_trash，备份先存入每条目/每规则独立的 storage_dir，恢复放入 after_undo_trash。公共祖先的同一 hook 不因成员命中多个分支重复执行。

before 超时、崩溃、拒绝或协议错误时跳过该条移动。after 失败时文件已恢复，再按 u 仅重试未完成的 hook。before 或 move 失败保留存储并披露路径；storage_dir 当前没有磁盘字节配额或按时间自动回收，完整契约见[规范](../../docs/rule-spec.md#resolver-与-hook)。

排序、分页、未知大小下界、目录覆盖、ID 重命名稳定性及空锚点行为统一以[列表与操作规范](../../docs/rule-spec.md)为准，案例不另定义一套语义。
