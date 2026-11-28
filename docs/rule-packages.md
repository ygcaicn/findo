# 规则包、来源与版本

findo 将文件类型和通用项目识别保留在核心中，应用缓存等规则通过 YAML/JSON 包独立分发。程序版本与规则版本分别管理，日常查找只读取本地快照。

## 命令

```sh
findo rule list                   # 按 URL / 本地文件分组显示规则与扫描范围
findo rule sources                # 只显示订阅 URL、namespace、版本、启用/禁用及跟随/固定状态
findo rule add https://example.com/team.yaml
findo rule del https://example.com/team.yaml
findo rule update                 # 更新所有已订阅来源；没有来源时安装官方包
findo rule update official        # 更新指定 namespace 及其继承来源
findo rule update https://example.com/team.yaml  # 按已订阅 URL 更新
findo rule disable official       # 停用 namespace，保留版本与订阅
findo rule enable official        # 重新启用
findo rule history official
findo rule rollback official 1.0.0
findo rule update --unpin official
```

`rule list` 同时列出核心、订阅包和本地文件；`rule sources` 只列网络订阅的基本信息，不展开规则，也不联网。`--list-rules` 已移除。查看额外本地文件可用 `findo rule list --rules-file ./team.yaml`。

## 安装与信任

官方来源为：

```text
https://raw.githubusercontent.com/ygcaicn/findo/main/rules/official.yaml
```

固定官方 URL、对应 namespace（`official` 或 `macos`）及其更新 URL 均匹配时，纯数据规则默认信任，不显示风险确认，也不需要 `--trust`。含可执行 resolver 的新快照仍需下述双重确认。curl、Homebrew、`make install` 及 `findo update` 都会安装或刷新官方规则；程序已经是最新版本时，`findo update` 仍会刷新规则。

安装器优先取得线上最新版；网络不可用时使用随包快照，并保留已有较新版本与手动固定版本。首次安装在无交互终端中也能完成官方规则准备。

第三方来源在安装前展示 namespace、版本、更新 URL、继承来源、规则表达式和扫描路径，并询问是否信任，默认 `N`。其他 URL 不会因为声明 `namespace: official` 就获得默认信任。官方包新增的第三方继承来源也需要确认。

已信任第三方来源的纯数据版本更新沿用信任；新继承来源或变化后的 `update_url` 会重新询问。自动化可显式传入 `--trust` 代替来源确认，仍会输出披露信息。

远程规则包也可定义 `roots.resolver`、递归节点的 query resolver、`classifiers.<id>.resolver` 及规则的 `hooks.before_trash`、`hooks.after_undo_trash`，任意层的声明都会披露。安装含 resolver 或 hook 的新快照时，先确认来源，再单独确认执行授权，两次默认均为 `N`。确认前展示 namespace、版本、来源、快照 SHA-256、每个程序的完整 argv、工作目录和超时。这些程序以当前用户权限运行，可读写文件或访问网络；超时和输出限制不构成沙箱。

执行授权绑定具体快照，官方包和继承包也适用。含 resolver/hook 的每个新版本都重新进行双重确认，即使命令文本未改变；重复安装相同快照、回滚或重新选择已经确认过的历史快照不再询问。任一次拒绝均保留原有激活版本。安装、规则列表和配置校验不会执行这些程序；resolver 可在查询、`--explain` 或刷新时执行，hook 只在文件操作时执行，加载与 hook 执行时也会核对授权。

自动化必须同时提供两个独立授权参数，`--trust` 单独使用仍需交互确认 resolver/hook；`--trust-resolvers` 同时涵盖包内的文件操作 hook：

```sh
findo rule add https://example.com/team.yaml --trust --trust-resolvers
findo rule update team --trust --trust-resolvers
```

协议与本地 resolver 相同。`roots.paths` 在有 resolver 时是相对返回根的 glob 后缀，例如 `["*"]`；固定来源的路径仍须使用绝对路径或 `~`。远程包是单个 YAML/JSON 快照，不会顺带下载命令引用的脚本或运行时；命令可使用已安装的程序及内联代码。其工作目录为本地快照所在的 `rule-packs/objects/`，不同于手工保存的本地配置所在目录。

源码运行可以直接用仓库快照完成首次安装，不要求 URL 已经发布：

```sh
./bin/findo rule update official --file rules/official.yaml
```

`official` 通过 `extends` 自动安装 [macos-caches.yaml](../rules/macos-caches.yaml)，使用 `namespace: .` 将其中的规则纳入 `official` namespace；来源仍以 `macos` 单独管理版本与更新。`rule:cleanup` / `rule:cleanup@official` 合并应用缓存、日志、CoreDevice 安装缓存与开发构建产物；只查应用缓存与日志可用 `rule:macos-caches@official`。

`rule update official --file` 按 `extends.path` 读取依赖包的本地快照。路径相对声明该依赖的 YAML 文件解析，嵌套依赖逐层解析，适用于所有来源。二进制安装包及 Homebrew 均携带这两个文件。该命令将本地快照作为离线后备，同时尝试刷新线上版本；不会降级或解除手动固定。安装器每次安装或升级都会执行这一步。`rule add --file` 仍可用于显式安装本地初始快照。

## YAML 格式与继承

```yaml
schema_version: 1
namespace: team
version: 1.2.0
min_findo_version: 0.10.0
description:
  zh-CN: 团队清理规则
  en: Team cleanup rules
update_url: https://example.com/team.yaml
extends:
  - https://example.com/base.yaml

config:
  version: 1
  rules:
    clean:
      name: 团队清理候选
      description:
        zh-CN: 合并团队基础缓存与开发工具缓存。
        en: Combine team caches with development caches.
      query: "rule:clean@base or rule:dev-cache@official"
  classifiers:
    team-clean:
      when: "rule:clean"
      labels: [review]
```

`schema_version` 是包协议版本，`version` 是该 namespace 独立的稳定版本号 `X.Y.Z`；`config.version` 仍是现有规则配置的结构版本。JSON 使用同样字段。

`extends` 递归安装父包，支持字符串与对象两种写法。对象可同时声明 `url` 与 `path`：`url` 标识订阅来源，`path` 指定本地快照。字符串或省略 `namespace` 的对象保留父包的 namespace；对象中的 `namespace` 可指定其他名称，`.` 表示当前文档加载时的 namespace：

```yaml
namespace: team
extends:
  - https://example.com/base.yaml        # 保留父包 namespace
  - url: https://example.com/tools.yaml
    namespace: tools                    # 覆盖为 tools
  - url: https://example.com/cache.yaml
    path: ./bundled/cache.yaml           # 与 URL 共存的本地快照
    namespace: .                        # 纳入 team
```

本地配置使用同样语法，也可只写 `{path: ./base.yaml}`。原有字符串和 `{source: ...}` 写法继续兼容；不要同时提供表示同一类位置的 `source` 与 `url` / `path`。订阅规则包中的依赖必须声明 HTTPS URL，`path` 为可选本地后备，依赖包仍有自己的版本和更新 URL。

通过 `rule add --file` 或 `rule update official --file` 安装时，`path` 相对声明它的本地 YAML 文件解析，也支持绝对路径和 `~/`。每层依赖都使用自己的文件位置解析下一层路径；有本地快照、已安装缓存、线上快照时选择较新版本，固定版本保持不变，同版本不同内容会拒绝安装。文件缺失可使用 URL 或已安装缓存；文件存在但内容无效会报错。直接从 URL 下载且没有本地声明文件时不读取 `path` 指向的本机文件；仍使用 URL 及已安装快照。不会根据 URL 文件名推测本地路径。

普通启动加载本地配置时不联网：同时声明 `url + path` 时优先加载存在的本地路径，否则引用已订阅 URL 的快照。已安装规则包始终使用保存的不可变快照，不依赖原始本地文件继续存在。

`.` 沿用当前有效 namespace，因此嵌套继承也会跟随外层映射；当前文档未设置 namespace 时，导入到原有无 namespace 的配置作用域。显式 namespace 不能为空或使用保留名称 `core`。

映射作用于该文档的规则、别名、识别器与自定义 badge；裸引用和显式指向自身旧 namespace 的 `rule:` / `ref` 引用随之调整，其他 namespace 的引用保持原样。父包自己的 `extends` 各自按其声明处理，省略映射的祖先保留原 namespace。相同来源与有效 namespace 组合只加载一次，映射到多个 namespace 时分别加载；同一 namespace 内出现同名规则仍需子规则显式 `override: true`，否则拒绝变更。

来源自身的 namespace、版本、信任、更新 URL 与历史不因映射而改变，父包仍可独立更新或回滚。仅作为依赖的包按照继承声明加载，不额外在原 namespace 重复加载；没有继承关系的已订阅来源照常独立加载。本地文件引用已订阅 HTTPS 来源时，另外加载指定映射视图，订阅来源仍按原有关系加载。resolver/hook 的授权及工作目录仍绑定原始来源快照。

包内裸引用优先匹配当前有效 namespace；跨 namespace 可显式写 `rule:clean@base`。循环继承、缺失父包、冲突来源与无效引用会阻止变更，当前版本保持有效。继承最多 16 层。

新增包按 URL 下载一次后，后续更新跟随其 `update_url`，因此下载入口和更新地址可以不同。`rule del` 接受最初登记的 URL 或当前更新 URL；仍有继承关系或用户规则引用时，移除会被拒绝。

## 简单的多语言描述

规则包、每条规则及本地配置文件都支持可选的 `description`。写普通字符串即可只维护一份描述；需要多语言时，改成语言到文本的映射：

```yaml
description: 可随时重建的开发缓存
# 或者：
description:
  zh-CN: 可随时重建的开发缓存
  zh-TW: 可隨時重建的開發快取
  en: Rebuildable development caches
```

`rule list --lang en` 和安装前的披露会选择对应描述。缺少当前语言时先使用普通描述，再回退英文、简体中文、繁体中文或首个可用翻译。不需要独立翻译文件，`name` 仍可保持一个普通名称。

## namespace 与重名

内置规则属于保留 namespace `core`，例如 `rule:photo@core`。包内的规则、别名、识别器与自定义 badge 均按 namespace 隔离。同名规则可以同时存在：

```sh
findo ~/Program -q 'rule:clean@team'
findo ~/Program -q 'rule:clean@personal'
```

规则名唯一时可省略后缀。存在歧义时，findo 提示可用的完整名称，不自动选择某个来源。包内表达式和识别器的裸引用优先在自身 namespace 中解析，因此安装另一个同名包不会改变其内部引用。

## 本地规则目录

自动加载以下位置，不需要逐次传入 `--rules-file`：

```text
~/.config/findo/rules.yaml          # 或 rules.yml / rules.json，取第一个存在的文件
~/.config/findo/rules.d/*.yaml
~/.config/findo/rules.d/*.yml
~/.config/findo/rules.d/*.json
```

设置 `XDG_CONFIG_HOME` 时以上位置改为 `$XDG_CONFIG_HOME/findo/`。目录中的文件按文件名字典序加载；不递归，不读取隐藏文件。可以自行创建 `rules.d/personal.yaml`：

```yaml
version: 1
namespace: personal
rules:
  clean:
    name: 个人开发缓存
    query: "rule:dev-cache@official"
```

之后运行 `findo ~/Program -q 'rule:clean@personal'`。`rules.d` 文件省略 namespace 时使用文件名去掉扩展名，文件名须符合小写字母、数字、连字符或下划线规则。旧 `rules.yaml` 省略 namespace 时保留原有覆盖行为；同名替换仍需 `override: true`。

本地文件可用 `extends: [./base.yaml]` 继承相对自身位置的文件。继承 HTTPS URL 时要求先用 `rule add` 安装并信任该来源，普通启动不会联网。也可用 `--rules-file` 查看包格式的本地 YAML。修改规则后重新启动 findo 生效。

加载顺序为：核心 → 已安装父包 / 子包 → 主用户配置 → `rules.d` → 显式文件。相同实际文件与有效 namespace 组合只加载一次；namespace 内同名替换需要显式 override。

## 启用与禁用

`rule disable <namespace>` 对订阅包和本地 `rules.d` 的 namespace 均有效。它只记录禁用状态，不修改用户 YAML、不移除订阅、不删除版本历史；核心 `core` 不能禁用。

禁用的规则不会参与查找，`rule list` 仍可查看其定义和禁用标记。`rule sources` 标注 URL 来源的启用/禁用状态；禁用包仍可通过全部、namespace 或原始/更新 URL 三种选择方式更新版本，更新不会自动启用它。未订阅的 URL 需先用 `rule add` 安装。

启用时重新校验当前版本与继承依赖。仍被启用的子包或用户规则引用时，禁用父 namespace 会被拒绝；可先停用子包，再停用父包。重新启用时按父包、子包的顺序操作。

官方包 1.0.1 将清理组合全部放在 `official` namespace。程序保留对旧版 1.0.0 缓存的离线兼容；已有配置中的 `dev-cache@core`、`dev-dependencies@core` 引用也可继续使用。

## 版本与发布

本地在配置目录的 `rule-packs/registry.json` 保存 URL、当前版本、信任状态、固定状态与安装历史。`objects/` 保存以 SHA-256 命名的不可变快照；更新前验证内容、兼容版本、规则与继承依赖，成功后原子切换注册表。多来源更新全部校验成功才提交，失败保留原版本。

不允许同版本换内容或自动降级。`rule rollback <namespace> <version>` 选择已下载的历史版本并固定；之后普通更新跳过该 namespace，`--unpin` 恢复跟随更新。回滚只切换所选 namespace，父包独立管理；若回滚会破坏依赖则拒绝。移除订阅后不再加载其规则，缓存对象保留在本地。

发布官方规则时修改 [rules/official.yaml](../rules/official.yaml)，提升包内 `version`，完成检查后合入主分支即可。固定更新 URL 指向主分支文件，不需要程序版本标签或二进制 Release。可额外创建 `rules-official-v1.2.0` 之类的 Git 标签留档，避免使用会触发程序发布的 `v*` 标签。首次上线需先将该文件发布到 URL；本地快照安装不依赖其在线状态。
