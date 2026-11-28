# 编写规则

新规则使用递归 `rules` 映射。字段与边界以[规则规范 v1](rule-spec.md)为准；[配置参考](rules.md)包含旧配置、展示、resolver 与 hook 的详细协议。

## 先确定来源和操作单位

roots.paths 决定从哪里发现候选；叶节点 query 决定实际移动哪些文件或目录。选择整个目录意味着包含其内部全部内容，排除某个子文件的查询并不能在移动父目录时保留它。需要逐个确认内部内容时，叶节点直接匹配文件/子目录。

先用一个文件完成最小规则：

```yaml
version: 1
namespace: personal
rules:
  app-cache:
    roots:
      paths: ["~/Library/Caches/Example*/"]
    query: "type:f path:*/Cache/Cache_Data/* mtime:+7d"
```

```sh
findo --rules-file ./cache.yaml -q 'rule:app-cache@personal' --explain
findo --rules-file ./cache.yaml -q 'rule:app-cache@personal'
```

explain 展示来源与等效 find 参数；动态 roots resolver 也会执行，操作 hook 不执行。列表启动后 j/k 浏览、Space 选择、p 预览。先用临时目录中的已知文件验证候选清单，再验证 d/u 的实际操作。

## 增加聚合层，每个 query 继续写完整

```yaml
version: 1
namespace: personal
rules:
  app-cache:
    roots:
      paths: ["~/Library/Caches/Example*/"]
    priority: 200
    category: cache.browser
    labels: [cleanable, rebuildable]
    display:
      icon: "🧭"
      badges: [rebuildable]
      name: "{entry.name}"
    aggregate:
      id: "{root.path}"
      name: "{root.name}"
    rules:
      temporary-files:
        query: "type:f path:*/Cache/Cache_Data/* mtime:+7d"
        aggregate:
          id: temporary-files
          name: "{root.name}临时文件"
        rules:
          older-than-7-days:
            query: "type:f path:*/Cache/Cache_Data/* mtime:+7d"
            aggregate:
              id: older-than-7-days
              name:
                zh-CN: "{root.name}7天以前临时文件"
                en: "{root.name} temporary files older than 7 days"
          older-than-14-days:
            query: "type:f path:*/Cache/Cache_Data/* mtime:+14d"
            aggregate:
              id: older-than-14-days
              name: "{root.name}14天以前临时文件"
```

导航为 Example1 → 临时文件 → 7天/14天 → 实际文件；Example2 有独立的 root 身份。父 query 不会加到子 query 上；根节点没有 query，不增加扫描条件。两个时间分支允许重叠，父组按实际文件去重统计、选择和移动。

priority/category/labels 可以直接写在 rule 上，不需要 when；本例的编排根会给子树命中条目添加标签与展示。独立 classifier 仍可绑定同一节点，用于统一覆盖展示或补充其他识别逻辑；同优先级时外部绑定后应用。

聚合 id 写稳定的业务值或完整路径，名称写给人看的文字，不要从长标题推导归属。内部身份已包含完整父组、节点实例和实际来源，局部 ID 在不同父组下重复不会串组。要从长路径提取短名，使用 `root.name` 或 capture 的命名正则；不需要为简单字符串匹配启动 resolver。

`h`/`←` 返回，`l`/`→`、Enter 或右键进入分组；Space 选择整组，l 不再用于选择。p 预览真实目录或逻辑组成员快照。

顶层 display 的 🧭🧹 也会显示在每层聚合行，并向后代传递。子节点可以只写需要修改的字段，例如 `display: {icon: "📦", badges: []}` 会替换图标并清空继承标记，其余展示字段继续继承；聚合标题始终由 aggregate.name 控制。

## 需要时再加扩展

| 需求 | 写法与示例 |
| --- | --- |
| 目录成树 | 每层独立匹配真实目录，aggregate.id 用 entry.path；见 [Applications](../examples/recursive-rules/applications.yaml) |
| 跳过嵌套应用内部 | roots.prune 写 `type:d path:*.app/*.app`；prune 不是整目录删除保护 |
| 路径/名称提取 | capture.from + Go 命名 regex；字段以 capture.FIELD 引用 |
| 动态发现根 | roots.resolver，返回绝对字面路径；roots.paths 再套相对 glob 后缀 |
| 候选精筛 | 节点 query + resolver，响应 include 与 values |
| 标签、类别、展示 | 直接在 rule 声明 priority/category/labels/display；也可用 classifier.when 独立绑定 |
| 应用归属或项目识别 | classifiers 中配置 metadata resolver / project |
| 跨来源编排 | 无 roots/query 的父节点 aggregate，子节点用 ref 挂载完整规则 |
| 删除前保护与额外动作 | before_trash 显式 allow；恢复写 after_undo_trash，备份/state 保存在 storage_dir |
| 多语言 | aggregate.name、display 文本字段和 description 使用语言映射；ID 保持非本地化 |
| 远程分发 | [规则包](rule-packages.md)；可执行程序与 hook 共享双重确认 |

label、图标、名称、metadata 不是实时删除许可。进程运行状态、文件是否被业务使用等操作时条件，放在 before_trash 重新复核。roots/metadata/select resolver 负责发现与识别，适合重复调用；不要在扫描阶段执行清理。

## 完整可运行案例与验证

- [Applications](../examples/recursive-rules/applications.yaml)：.app → Contents → so，独立 query、目录锚点与 prune。
- [Chrome](../examples/recursive-rules/chrome-cache.yaml)：按实际根分组、7/14 天重叠分支、子节点分类、多语言与操作 hook。
- [案例说明](../examples/recursive-rules/README.md)：运行命令与预期成员。
- [hook 脚本](../examples/recursive-rules/chrome-cache-hooks.py)：操作时检查及每条目存储示例。

每条规则至少确认：来源/glob 无匹配时为空；每个 query 可独立解释；相似目录名与不同根不混组；父组只包含预期叶成员；目录/文件重叠按覆盖移动；prune 不再产生后代候选；resolver 失败或 before 拒绝时行为符合规范；u 恢复文件并能重试未完成的 after。

维护仓库中的规则和扩展实现时运行 `make check`。不要把业务中的缓存目录视为测试夹具；文件操作验证使用专门创建的临时文件。
