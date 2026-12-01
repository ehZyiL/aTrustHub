# 跨端体验与统一数据格式实施方案

日期：2026-12-01。核实基线：`8f2b81f53ce022ecc748711814709ced64a9576c`。
状态：**代码实现、三轮 review 与本地测试已完成，实机验收待完成**。三轮确认的 7 项问题已修复并复测，详见 §8 的审查记录；没有标记整体验收完成。提交与验证见下表；正文保留设计约束，实际边界以进度说明为准。
当前能力与待实机范围同步见 [平台差异](../design/platform-differences.md)。

补充需求：PC 分类日志合并的代码实现、独立三轮审查与本地测试已完成，范围及验证边界见 §10；不改变文首跨端实机验收待完成的状态。

### 实施进度（2026-12-01）

| 工作包 | 当前证据 | 尚需完成 |
|---|---|---|
| P0 公共契约 | `bfb92ff`、`fd25991`、`f378030`；[library/model.go](../../internal/library/model.go)、Go/Kotlin 共读资料/URL/业务事件/搜索匹配 fixture；[portable.go](../../internal/appcore/portable.go) 白名单投影及 [portable_draft.go](../../internal/appcore/portable_draft.go) 离线转换；[两设备往返测试](../../internal/androidcore/portable_test.go) 保留网站/置顶/稳定引用及未确认指纹 | 本轮不提供正式导入/同步 UI；临时审阅对象不等同于运行时持久库 |
| P1 存储与迁移 | `bfb92ff` Go 事务与迁移器；PC 启动迁移；Android [UserLibrary.kt](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/UserLibrary.kt) 只读预览/分页，Service 唯一核心写入、多点置顶、旧源备份、失败重试；原 Kotlin 写入方已移除 | Android 设备升级/旋转/恢复验收；迁移中断真实设备验证 |
| P2 PC 入口 | `dcc0251` 多点置顶；`122b283` 首页收藏/最近、完整分页、编辑/删除/清空、成功启动统一记最近；本机项目候选匹配和显式关联；Linux 原生窗口与真实 Chrome 的隔离冒烟通过，见下方环境记录 | Windows/macOS 窗口与浏览器；三平台完整交互及真实网关验收 |
| P3 统一搜索 | [catalog.go](../../internal/catalog/catalog.go) 纯索引；[catalog_view.go](../../internal/desktop/catalog_view.go) 后台构建/版本失效/分页；简单模式入口与多来源服务详情、启停、明确 TCP 检查；[视图测试](../../internal/desktop/catalog_view_test.go)、最小窗口与 race 通过；Kotlin 共读 [匹配样例](../../internal/catalog/testdata/matching-contract.json)；Linux 原生窗口确认收藏/服务合并展示 | Windows/macOS 原生窗口，以及大量资源和真实输入/滚动验收 |
| P4 业务失败 | [accesslog](../../internal/accesslog/event.go) 共同终态、200/50 分桶缓存/48 KiB 分页/淘汰水位；路由重试合并、DNS 错误响应、映射/限额采集；[Android 页面](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/AccessFailuresPage.kt) 摘要/详情/当前状态操作/脱敏导出；Go/Kotlin 共读事件 fixture | 实际 TUN 失败、前后台/重启/清空与导出设备验收；没有可信 serviceId 时不提供历史事件直接探测 |
| P5 验收 | 三轮 Standards / Spec 审查及修复复核通过；Go 完整单测、build/vet、内核测试、协议生成与格式检查通过；`accesslog/library/appcore/catalog/androidcore/workeripc/vpn/desktop` race 通过；Windows amd64/macOS arm64 交叉编译通过；Android 脚本 20 项；标准 `android.sh test --variant all --development` 的 102 项 JVM 测试（0 失败/错误/跳过）、两种 lint（0 错误）、debug/unsigned release APK、测试 APK、双层收据校验通过；补充 Linux 原生窗口/Chrome 隔离冒烟 | 当前仅 development 来源，非发行批准；ADB 未连接设备，升级/旋转/真实 TUN/导出及桌面完整用户流程仍待实机验收 |

当前实施补充：最近项增加 `actionId` 以保证打开动作重试幂等；迁移记录保存源摘要、源 ID 与跳过原因；
PC 增加本机 `launch.bind` 意图，服务端复核当前项目 URL/点与网站相符后才关联，不改变项目配置；
`library.retry` 显式重试资料库读取和配置协调。实际迁移命令使用 `library.import_legacy`（遵循现有小写 operation 校验）；
下文原规划的 `library.importLegacy` 不作为线上命令。旧 schema/未知持久字段拒绝写回，不覆盖原文件。
功能界面、核心采集与离线投影转换已接入，本地构建门禁通过；设备验收仍待完成，不能视为发行批准。

离线转换边界：`PreparePortableImport` 只生成配置/资料副本与待确认资料，必须显式给定稳定引用、本机 ID 和平台校验器；不会保存文件或连接网络。
已有点只有显式选择、可移植字段匹配，且尚未绑定稳定引用或已使用相同 `pointRef` 时才可关联。
字段相同但已各自建立不同 `pointRef` 的两点不会自动合并身份；当前返回冲突并保留原网站/置顶/绑定。
合并两个既有身份涉及关联资料的重新归属，不在本轮离线转换范围内。其他冲突和 Android 64 点超限也整体拒绝。
`ExportPortableDraft` 可将审阅对象往返转换，保留证书提示与未配对 relay 描述；运行配置不写入这些信任信息。
待确认资料仅在该离线审阅对象中保留，不新增第二份可编辑配置文件，也不宣称 `config.json` 与资料库有跨文件原子导入。
两临时目录的 PC→Android→PC 往返、平台限制、重复字段/未知 schema、资料与权限边界有回归测试。

P4 提交 `fd25991`；后续 `0699797` 区分指定浏览器入口中的公网失败，并验证主动取消不显示会话失败。
Go 终态、DNS 响应/取消、分页/隐私/并发用例通过；Kotlin 的共享事件/搜索 fixture、默认脱敏、清空/重启/缺口、零时间旧最近记录和详情动作测试通过。
早期隔离缓存 Kotlin 验证已由标准 Gradle 测试与两种 lint 补齐；三轮审查后的最终报告为 102 项测试通过。`3e5669a` 修复 lint 检出的 Android 29 网址解码 API 兼容问题。

搜索基准（2026-12-01，当前 Linux / AMD Ryzen 7 8845HS；`go test ./internal/catalog -run '^$' -bench . -benchtime=100ms`）：
16,384 条服务索引构建约 43.9 ms/op、累计分配 39.5 MB/op；查询约 0.565 ms/op、49.7 KB/op。
这是纯逻辑基准，不证明实际窗口不卡顿；后续界面必须后台构建并按 revision/generation/version 复用索引。

## 1. 目标与实现顺序

本轮交付四项结果：

1. PC 有收藏、最近使用的网站入口，以及离线仍可见的常用接入点置顶。
2. PC 在同一处搜索已保存网站、最近打开的网站与网关发布的服务。
3. Android 可查看实际访问的失败原因、出口尝试和处理入口。
4. 两端使用同一份用户资料模型、JSON 字段和读写规则，为后续同步准备稳定身份、删除记录与迁移接口。

建议先完成公共数据层与迁移，再接 PC 展示；业务失败采集使用独立工作包。
本轮完成同步所需的数据契约与离线转换验证；账号、同步服务、自动上传、端到端加密及同步冲突 UI 留到同步功能立项。
“最近使用”本轮指网站打开记录，常用接入点由用户主动置顶，不根据连接频次自动调整。

## 2. 实施前基线与接入位置

本节记录制定方案时的结构与改造原因；实施后的资料库、搜索与采集器状态见文首进度表及平台差异文档。

| 实施前事实 | 接入位置 | 对本方案的影响 |
|---|---|---|
| 两端共用 `Config`，顶层 `version/settings/points/localApps`；Android 有独立合法性校验 | [model.go](../../internal/model/model.go)、[control.go](../../internal/androidcore/control.go) `validateMobileConfig` | 保留运行配置与平台校验；不能把桌面配置文件直接当移动端同步包 |
| 配置写入会推进 revision 并通过应用服务发布给 Manager | [store.go](../../internal/store/store.go) `Commit`、[appcore/config.go](../../internal/appcore/config.go) | 收藏与最近记录使用独立事务，避免一次打开网站引起运行配置重新应用 |
| Android 网站独立存于 `website-shortcuts.json`；置顶一个点存于 SharedPreferences | 旧写入方 `SiteStore.kt` 已移除；现由 [UserLibrary.kt](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/UserLibrary.kt) 读取旧源、[CoreController.kt](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreController.kt) 请求迁移 | 迁移文件与偏好，并将 Kotlin 写入改为核心命令 |
| Android 已有统一服务搜索、收藏和打开后更新最近记录 | [ServicesPage.kt](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/ServicesPage.kt)、[WebsiteLauncher.kt](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/WebsiteLauncher.kt) | 保留操作习惯，替换数据来源；最近记录仍只表示浏览器打开动作成功 |
| PC 网站项目属于 `LocalAppBrowser`，还包含本机执行路径、参数与工作目录 | [localapp.go](../../internal/model/localapp.go)、[desktop/localapps.go](../../internal/desktop/localapps.go) | 提取网站元数据，保留本机项目及其启动语义 |
| PC 简单模式已有最多 8 个网站磁贴，完整模式快捷区展示在线点与运行中项目 | [dashboard_simple.go](../../internal/desktop/dashboard_simple.go)、[shell_launcher.go](../../internal/desktop/shell_launcher.go) | 扩展现有入口和排序，无须增加一个顶级页面 |
| PC 当前资源查询只覆盖在线点的发布应用 | [apps_view.go](../../internal/desktop/apps_view.go) `allApps/appMatches` | 合并用户网站来源，离线仍能搜到自己的收藏 |
| PC `appOpenURL` 会对单一后端地址猜测 HTTPS，Android 只接受明确 HTTP(S) 地址 | [browser.go](../../internal/desktop/browser.go)、[resources.go](../../internal/androidcore/resources.go) `publishedWebURL` | 新统一搜索明确区分网站与非 Web 服务，不能把数据库等结果全部做成“打开网页” |
| `logRoute` 记录单次候选出口的结果；`LogBus.Upsert` 按文案去重 | [routing.go](../../internal/vpn/routing.go)、[route_events.go](../../internal/vpn/route_events.go)、[logbus.go](../../internal/vpn/logbus.go) | 新增独立结构化终态事件，不能解析现有中文日志作为契约 |
| Android 应用服务构造 Manager 时没有接入桌面 LogBus | [appcore/service.go](../../internal/appcore/service.go) `Start`、[androidcore/control.go](../../internal/androidcore/control.go) `RunControl` | 需要实际接入采集器；仅增加一个 Kotlin 详情页面没有数据来源 |
| DNS、映射地址与流量限额会在拨号前失败 | [dns.go](../../internal/androidcore/dns.go)、[captured.go](../../internal/vpn/captured.go)、[dataplane.go](../../internal/androidcore/dataplane.go) | 失败采集必须覆盖这些入口，不能只包住 `dialRoute` |
| Worker 已有结构化 `FlowResult` 与校验 | [workeripc/flow.go](../../internal/workeripc/flow.go)、[vpn/flow.go](../../internal/vpn/flow.go) | 优先消费现有错误类别；首版以主模块改造为主，不预设需要升级内核协议 |

沿用的仓库模式：[配置事务](android-r3-appcore-2026-11-27.md)、
[Android 体验与持久化边界](android-usability-2026-11-28.md)、
[桌面视图职责拆分](p6-desktop-followup-2026-11-27.md)。

## 3. 统一什么数据

### 3.1 三类数据与归属

| 类别 | 共同格式与真源 | 后续同步边界 |
|---|---|---|
| 运行配置 | 继续使用 `model.Config` / `config.json`，由现有配置服务管理 | 同步适配器显式选字段，目标平台校验后生成本机配置 |
| 网站、收藏、接入点置顶 | 新增共享 Go 用户资料库；两端同一 schema | 可成为同步内容，使用稳定 ID、变更标记和删除记录 |
| 最近打开记录 | 同一 Go 模型，用户资料库的 `local.recents` | 首版只在本机；未来可显式选择同步，不随收藏默认上传浏览历史 |
| 浏览器/程序路径、启动参数、Android 包名范围、自动恢复意图 | 继续由各平台原有存储管理；用户资料库只保存本机关联 ID | 不在默认同步投影中；换设备需重新绑定或选择 |
| 网关运行资源、在线状态、业务失败事件 | 同一事件/摘要契约，运行时缓存 | 不作为用户资料同步；历史资源不能授予新设备访问权限 |
| 密码、TOTP、会话、relay token/私钥、证书信任操作 | 沿用各自安全存储及授权流程 | 不放进通用资料库；Android Keystore 密文不能直接给 PC 使用 |

统一格式不是要求所有平台产生相同配置值，也不是目录互拷。目标是同一类用户数据只定义一套字段和操作语义。
网站 URL、内网地址和用户名虽然不是密码，仍属于用户数据；未来同步必须有明确范围与保护方式。

### 3.2 用户资料库：独立文件，Go 单一写入方

拟新增 `internal/library/`，负责类型、校验、原子存储、迁移与纯数据合并。
桌面文件为 `<数据目录>/user-library.json`；Android 为 `noBackupFilesDir/app-core/user-library.json`。
文件保留 `shared` 与 `local` 两个区，便于同一事务提交资料和本机身份映射；未来导出只读取显式白名单投影。

拟定落盘示例（示例地址与 ID 为虚构）：

```json
{
  "schemaVersion": 1,
  "revision": 1,
  "shared": {
    "sites": [{
      "id": "5b6f8d2031a947b4b1e9023466d4c087",
      "name": "工作门户",
      "url": "https://portal.example.test/",
      "pointRef": "e65f4d3249744a858da589ea6befa420",
      "favorite": true,
      "createdAt": 1796054400000,
      "updatedAt": 1796054400000,
      "stamp": {"counter": 1, "actorId": "b8060d54d14e480caa30c0fd179d668d"}
    }],
    "pointPreferences": [{
      "pointRef": "e65f4d3249744a858da589ea6befa420",
      "pinned": true,
      "pinnedAt": 1796054400000,
      "stamp": {"counter": 2, "actorId": "b8060d54d14e480caa30c0fd179d668d"}
    }],
    "tombstones": []
  },
  "local": {
    "actorId": "b8060d54d14e480caa30c0fd179d668d",
    "nextCounter": 3,
    "pointBindings": [{"pointRef": "e65f4d3249744a858da589ea6befa420", "localPointId": "a1b2c3d4e5f6"}],
    "launchBindings": [{"siteId": "5b6f8d2031a947b4b1e9023466d4c087", "localAppId": "browser-project-1"}],
    "recents": [{
      "id": "a845781d10744534a02bda07a9225d85",
      "siteId": "5b6f8d2031a947b4b1e9023466d4c087",
      "name": "工作门户",
      "url": "https://portal.example.test/",
      "pointRef": "e65f4d3249744a858da589ea6befa420",
      "lastOpenedAt": 1796054400000
    }],
    "migrations": {}
  }
}
```

字段与规则：

- 新实体和 `actorId` 使用密码学随机的 128 位 ID；随机源失败则报告保存失败。现有 Android 网站 ID 保留，校验允许其 UUID 格式；运行配置的点 ID 不重写。
- `pointRef` 是跨设备逻辑引用，`localPointId` 是当前 `config.points[].id`。两者通过本机映射关联；不能假设独立创建的同名点具有同一 ID。
- 点绑定可增加 `profileHash/profileStamp`，跟踪可移植接入点字段的变化。hash 仅检测字段变化，不用作身份或信任证明；`ConnectionProfile` 导出该 stamp，用于未来接入点元数据的合并。
- 新设备导入时保留 `pointRef`、分配本机 ID。按协议/地址/账号等找候选只能提出匹配建议；重复候选由用户确认，不按名称自动合并。映射与网站一起迁移。
- `pointRef` 用于归类和展示，不强制出口、不授予权限。它为空或尚未绑定时显示“未关联本机接入点”；禁止默默选第一个点。启动绑定另走本机逻辑。
- `shared.sites` 保存用户主动添加/收藏的记录。临时打开只产生 `local.recents`；取消收藏保留已保存网站，删除网站产生 tombstone 并清除本机对应最近记录与启动关联。
- 新增/收藏时以规范化 URL + `pointRef` 检查重复。规范化只处理协议/主机大小写、默认端口等明确等价项，不重排 query、不删除 fragment、不改变路径大小写。不同接入点的相同 URL 不自动合并。
- 网站只接受合法 HTTP(S)，缺协议补 HTTPS，拒绝 userinfo、控制字符和超长输入。统一 Go 校验是最终依据；Kotlin 的即时提示使用同一组契约样例验证。
- 时间统一为 UTC Unix 毫秒，字段使用 lowerCamelCase；`createdAt/updatedAt` 用于展示，不能用设备时钟决定同步胜负。
- 置顶首版支持多个点，按 `pinnedAt` 降序、`pointRef` 稳定打破同时间并列；非置顶保持原配置顺序。Android 旧的单一置顶转为一条记录。不增加拖拽排序。
- 最近记录按 `lastOpenedAt` 降序；对同 URL + `pointRef` 更新一条。全量保留最多 100 条，淘汰最旧最近记录，不淘汰收藏。清空最近不清空收藏与置顶。
- 最近项只携带可空 `siteId`，没有对应保存网站时展示自身的标题/URL 快照；收藏最近项时复用或创建共享网站，不把全部浏览历史批量变成收藏。
- 建议首版上限：已保存网站 1,000 条、URL 4,096 字节、名称 256 个 Unicode 码点、文件 4 MiB。迁移超限返回明细并保留源文件，不能截断用户收藏。IPC 仍独立遵守 64 KiB 消息限制。

`revision` 是本机资料库事务版本，与配置 revision、同步变更标记分别处理；资料库命令还校验核心实例 ID。
写入采用锁内复制 → 校验 → 临时文件写入/同步/原子替换 → 发布快照，保存失败不改变内存快照。
不得读取失败后覆盖空文件；未知 schema 保留文件、只读提示升级。
schema 1 内不随意新增会在旧程序写回时丢失的持久字段，新增持久字段需保留未知字段或升级 schema。

### 3.3 为同步预留的最小契约

本轮实现格式和纯函数验证，不实现后台同步任务：

1. 每条共享实体记录 `stamp={counter,actorId}`。本机修改递增逻辑计数；合并时先吸收远端最大计数，下一次本机写入再递增。按 counter、actorId 确定整条记录的顺序，合并具备幂等、交换与结合性。
2. 同一条记录的并发修改采用整条记录的确定性胜出规则，首版不做字段级合并。未来同步 UI 必须能说明覆盖结果；这不是无损保存所有并发编辑。
3. 删除保存 `{kind,id,deletedAt,stamp}`。同 ID 一旦删除，不接受旧设备的活动记录将它复活；用户恢复时创建新 ID。置顶取消使用 `pinned=false`，不删除偏好记录。
4. 无同步确认机制前不自动回收 tombstone。达到容量限制时明确报告维护需求，不静默丢弃删除记录；后续由同步检查点决定回收。
5. 最近记录采用同样字段定义，首版只在本机。以后启用同步需增加设备来源与清除历史的语义；不能仅按时间取最大值，否则清除后旧设备会把历史带回来。
6. `local.actorId/bindings/launchBindings/migrations/recents` 不进入默认共享投影。复制整份库不是受支持的跨设备导入方式；新安装生成自己的 actorId。

接入点元数据本身继续以 `config.json` 为真源，资料库不复制第二份可编辑地址/账号。
拟在 `internal/appcore/portable.go` 定义 `ConnectionProfile` 投影与双向转换：
`id=pointRef`，显式包含名称、协议、服务器、端口、用户名、认证方式、登录域、远端 DNS、内网域与健康检查目标等可移植元数据。
转换在同一应用命令序列中获取配置与资料库快照；并发变化时重新获取，避免导出错位引用。
配置提交成功后协调更新点绑定的 profileHash/profileStamp；若第二个文件保存失败，配置仍按原事务结果生效并提示资料更新失败。
导出前必须将当前可移植字段与 hash 对齐，完成或重试该协调；未完成时拒绝导出，不能把新内容配上旧 stamp。
因此这里不宣称 `config.json` 与资料库具有跨文件原子事务。启动补偿与故障注入必须验证中途退出的恢复。

不直接序列化整个 `AccessPoint/Settings`：本机端口、自动连接、捕获方式、程序路径、恢复意图不得跟着导入；
已有证书指纹只能作为待确认信息，不能自动建立信任；`lan_relay` 只能提示需重新配对，不能转移设备私钥或已授权状态。
目标平台继续执行现有数量、字段与功能校验，例如 Android 最多 64 个接入点；失败需反馈明细，不截断成“成功”。
路由策略虽然已有共同模型，涉及本地点 ID、默认出口与授权影响，后续同步需单独映射和确认，本轮不默认导入生效。
本轮用两个临时数据目录测试这些转换和稳定引用，不增加正式导入/同步 UI，也不自动连接网关。

### 3.4 读写接口与生命周期

拟新增 `internal/appcore/library.go` 作为应用命令入口；桌面直接调用，Android 通过 `internal/androidcore/library.go` 转发。
纯资料读取和保存不调用 Manager.Apply，不触发 VPN 授权、不自动恢复网络、不新建第二个 Manager。
Android 核心尚未就绪时可以读取同文件的只读预览；写入等待 Service 的唯一核心就绪，不能退回 Kotlin 独立写文件。
资料库损坏或迁移失败只使收藏/置顶编辑不可用并提供重试，不阻止原配置的连接、断开和停止操作。

拟定能力 `user_library_v1`，命令：

| 命令 | 行为与边界 |
|---|---|
| `library.page` | 按集合分页，默认 32、最多 64 项；同时按编码字节截到 48 KiB 内，返回 revision/cursor/hasMore；跨页版本变化重新读取 |
| `library.mutate` | `site.upsert/site.delete/point.pin/recent.opened/recent.clear`；校验 instanceId 与 expectedLibraryRevision；服务端按命令修改，UI 不覆盖整份旧快照 |
| `library.importLegacy` | 一次性导入受限旧 Android 对象，复用现有 object chunks；只有验证并保存后才返回迁移完成 |

重复请求使用稳定实体 ID 与打开动作 ID/时间实现幂等；冲突返回最新版本，UI 重读后重试用户动作。
迁移 source marker 与结果同一事务保存，不能出现“已标成功但没有数据”。
coreipc 当前 v1 与 64 KiB/2 MiB 对象上限见 [protocol.go](../../internal/coreipc/protocol.go)。
新增可选命令走能力协商；旧核心缺能力时显示不可用且禁止启动旧写入路径。若实施中改变现有消息语义，再同时升级两端协议及对应门禁，不能放宽检查。

## 4. 旧数据迁移与回退

### Android

1. Kotlin 仅在迁移期间读取旧 `website-shortcuts.json` 与 `hub-presentation/pinned-point`，以受限对象传给 Go；只传置顶键，不复制整个 SharedPreferences。
2. Go 在同一资料库事务内创建点引用映射：`favorite=true` 迁到共享网站；有 `lastOpened` 的记录生成最近记录；旧非收藏记录作为最近历史保留。ID、标题、URL、关联点和时间不重建为“现在”。
3. 旧点已删除时保留网站及未绑定引用，不自动转移给其他点。原单置顶变为一条偏好；失效置顶不显示为可连接入口。
4. 用 `android-sites-v1` 来源标识、源摘要与旧记录 ID 建幂等迁移记录；Go 持久化成功后切换到新库。进程在响应前退出，重试只会确认已有结果。
5. 旧文件留作迁移备份，不再作为活动写入源；升级后的 Activity 重建、Service 重启均读新库。读坏文件时保留源文件并提供重试，不展示假成功。

Android 首页的单一 `pinnedPoint` 状态同时改为多条偏好查询，切换某个点时不再清除其他点的置顶；两端排序规则一致。

### PC

1. 只提取 `LocalAppBrowser` 中合法、非空 HTTP(S) 地址，生成网站记录并标记收藏；不搬迁 TCP 转发、软件接管项目。
2. 保存 `localAppId → siteId` 迁移来源和 `launchBindings`；同一 URL/点的多个项目可关联同一网站，但保留所有项目，启动存在多种设置时让用户选择本机项目，不随意采用其中一个。
3. 旧项目没有使用时间，保持最近时间为空；不得按文件修改时间或迁移时刻伪造“最近使用”。非法/不适用地址保留在原项目，迁移报告跳过原因。
4. 原 `LocalApps` 继续负责项目自身的名称、目标和本机启动配置；网站是独立用户记录，迁移仅发生一次。网站编辑不静默改项目，项目修改不覆盖用户已编辑的网站。
5. 启动前比较绑定项目的当前 URL/点与网站：仍匹配才沿用项目设置；已变化时展示“本机启动配置已变化”，提供重新关联或普通网站打开。删除项目只清除本机绑定，不删除收藏。

共同边界：不重写原点 ID，不修改凭据，不删除旧源文件。
首次运行先提交核心配置，再建立新点引用；若两步间退出，下次以现有点 ID 幂等补建映射。
删除本机接入点后，网站保留为未关联；置顶不再显示。未来“从所有设备删除”需独立动作，不能把本机清理隐式扩散到其他设备。

回退到旧程序只能读迁移前的旧资料，无法看到升级后新增的收藏/置顶；保留新库使再次升级可恢复。
不能在降级后自动重跑全量旧数据导入覆盖新库。升级/降级/重升测试必须覆盖这一点。

## 5. PC：最近使用与常用接入点

### 用户行为

- 接入点卡片增加“置顶/取消置顶”。置顶列表与快捷区离线可见，按钮随状态显示“连接/处理中/断开”；点击卡片仍可定位详情。
- 快捷区保留正在运行的本机项目动作；置顶且在线的点只显示一次。
- 首页「常用网站」无筛选，最多 8 项：收藏优先，再按最近打开时间排序；未打开记录按名称与 ID 稳定排序。内网服务页「收藏与最近使用」管理完整资料，按 32 条分页；最终界面规范见 §11。
- 从首页、统一搜索、网关 Web 服务和本机浏览器项目成功启动浏览器后，都经过同一个 `RecordOpened` 入口。
- “启动成功”取 `openProxyBrowser` 或浏览器项目启动返回成功之后；缺浏览器、代理未就绪、取消、启动报错均不更新最近时间。已有进程不支持再次打开时，不伪造使用记录。
- 记录保存失败时告知“已打开，但最近记录未保存”，保留打开结果，不为了记历史再次启动浏览器。
- 收藏离线可查、可编辑；打开前解析本机启动配置并检查实际代理/接管状态，缺条件时给出明确入口。

### 实现落点

拟新增 `internal/desktop/library_view.go`、`library_actions.go`，将排序、过滤与状态推导留在可测试函数。
接入 [dashboard_simple.go](../../internal/desktop/dashboard_simple.go)、[shell_launcher.go](../../internal/desktop/shell_launcher.go)、
[access_view.go](../../internal/desktop/access_view.go) 与现有浏览器动作。
保留简单模式统一代理、指定点浏览器项目的不同语义；不根据收藏 pointRef 偷换代理路径。

## 6. PC：网站和网关服务统一搜索

将现有“网关资源”页面扩展为“内网服务”，包含一个搜索框和与 Android 一致的“全部/收藏/最近/已启用”筛选，只保留“收藏与最近使用”“网关发布”两个内容区（按 §11 修正）。
首页提供进入同一搜索页的入口；“本机软件”保留程序、进程接管与转发管理。
简单模式可以打开同一搜索面板，无须切换模式后才能搜索。

拟新增共享纯逻辑 `internal/catalog/`：输入资料库与网关服务快照，输出可展示结果；不执行 DNS、探测、登录或拨号。
Android 首轮保留现有服务分页 UI；公共 DTO、URL 判定和匹配样例可共用，避免为了 PC 搜索同时重写 Android 页面。

| 结果来源 | 搜索内容 | 主操作 |
|---|---|---|
| 保存的网站 / 最近网站 | 名称、URL、关联点名称 | 打开、收藏/取消收藏、编辑；缺本机配置时引导选择 |
| 网关发布的 Web 服务 | 名称、描述、发布地址、标签、点名称 | 详情、启停、检查、打开、收藏 |
| 非 Web 网关服务 | 名称、明确目标地址/端口、标签、描述 | 详情、复制地址、检查、启停；不猜测为网站 |

展示与正确性规则：

1. 搜索忽略大小写与首尾空白，关键词匹配以上字段。网站沿手机排序：一般按收藏、最近时间、名称、ID；最近筛选按时间、ID。发布服务名称精确/前缀匹配优先，再按名称与稳定身份排序。首版不引入全文搜索引擎或模糊搜索依赖。
2. 已保存网站和绑定最近记录按同一网站身份展示一次，recent-only 单独保留。发布服务不与网站或其他服务合并；同 URL 的不同 serviceId 各自显示名称、详情与启停动作。
   迁移/合并保留的多个网站 ID 各自显示并独立操作。服务收藏若遇到多个相同地址的保存身份，仍明确选择目标；旧动作读取当前元数据并使用同一 revision，地址或关联变化时拒绝旧动作。
3. 网站的保存身份不依赖临时 serviceId。可记录来源提示，但网关资源换版本或重新编号后，收藏 URL 仍保留；每次操作重新查当前权威资源。
4. 对网站与网关服务分别显示“已保存/最近打开/网关发布”“未关联/离线/未启用”等状态；来源不是授权标识。已保存网站即便关联已禁用服务，也不能通过另一条按钮绕过现有路由校验。
5. 新搜索的 Web 操作只使用合法的明确发布地址或用户保存 URL，采用 Android `publishedWebURL` 的语义；PC 旧的猜测地址行为作为兼容差异单独检查，不能直接复用 `appOpenURL` 作为统一分类器。
6. 页面刷新不触发连接或探测。显示版本对应点 ID、generation、resourceVersion；点击启停/检查/打开时重新验证，过期提示刷新，不对同名新服务执行旧动作。
7. 离线时保留用户资料；动态服务只展示当前已加载的快照。加载未完成或摘要字段被截断时显示“不完整”，不能把搜索零结果写成“网关没有此服务”。
8. 索引随资料库 revision 或资源 generation/version 改变重建；在后台计算、UI 线程发布结果。限定缓存大小并分页渲染，避免每次绘制遍历全部资源。

验收数据规模沿用 Android 已有上限作为测试负载：每点 4,096、合计 16,384 条服务摘要；
确定性单测覆盖截断标记，基准测试记录查询耗时与内存，真实窗口验证输入和滚动不会被构建索引阻塞。

## 7. Android：业务失败详情

### 7.1 能准确回答什么

首版回答：“哪个域名/IP 的网络访问失败、发生在哪一步、尝试了哪些接入点、最后结果是什么、下一步能做什么”。
这与“连接接入点失败”“保存设置失败”等操作诊断分开。

能从当前路径扩展获得：DNS 归属/解析失败、路由阻断、网关离线、映射失效、连接超时/拒绝、资源变化、并发限额。
不能据此声称获得：访问的完整 URL、HTTP 403/500、TLS/网页登录结果、每次 TUN 流量所属 Android 包名。
TCP 建立只表示连接建立；UDP 通道就绪不等于有业务应答。
浏览器在接管范围之外导致完全未进入核心的流量，也不会凭空产生业务失败事件。

### 7.2 公共结构化事件

拟新增 `internal/accesslog/` 定义事件、白名单错误类别与有界缓存，由 `vpn.ManagerOptions` 注入观察接口。
桌面与 appcore 都能装配同一采集器；现有 LogBus 文本日志继续保留。
事件观察器只能收取有界内存数据，不能在拨号路径做磁盘写入、IPC 或 UI 回调。

拟定字段：

| 字段 | 语义 |
|---|---|
| `schemaVersion/runId/sequence/eventId` | 契约版本、核心运行身份、单调序号与事件唯一身份 |
| `startedAt/finishedAt/elapsedMs` | 墙钟时间用于展示，耗时用单调时钟计算 |
| `kind/entry/outcome/stage/errorCode` | DNS/连接/UDP 准备，入口枚举、最终结果、失败阶段与稳定码；不传中文日志作为协议字段 |
| `target` | 域名或 IPv4、端口、协议；已验证映射时还原原域名；没有可靠域名时明确显示 IP |
| `managed/ruleId/plannedPointIds/actualPointId` | 是否属于受管访问、规则与计划/实际出口；这里的 pointId 是本机运行配置 ID |
| `attempts` | 各次候选点、generation、resourceVersion、结果、错误码和耗时；限长并返回总尝试数与省略标记 |
| `networkEpoch/tunEpoch` | 由知道这些值的宿主填入，区分换网与 TUN 重建；共享核心不猜测 |

采集原则：

1. 每次 DNS 查询或一次拨号操作有唯一事件，不将它伪称为一次完整网页访问。一次拨号的多出口尝试归为一条终态事件。
   主动服务检查、TUN 和浏览器入口使用可信调用方注入的 entry 枚举，手动探测不伪装成用户真实访问；保留原有中文入口文案仅供日志展示。
2. 第一个出口失败而后续成功，标为“切换出口后连接已建立”，不能计入最终失败；用户主动停止导致的 canceled 不加入红色失败列表。
3. `dialRoute` 的所有返回路径都能完成终态；`DialCaptured` 中提前返回的映射/会话错误由外围补齐，通过同一操作上下文保证只完成一次。
4. Android `mobileDNS.exchange` 要覆盖返回 SERVFAIL/REFUSED/NXDOMAIN 但 Go `err=nil` 的路径，记录具体阶段。正常无记录、受限查询类型、主动取消不能笼统显示成“网关断线”。
5. `dataPlane.acquire` 的流量限额失败单独记录；堆栈退出类问题仍归操作诊断。合法公网请求的错误不挤占首页内网失败摘要。
6. Worker 提供的结果经 `ValidFlowResult` 校验后映射；共享路由判定补稳定 reasonCode，已有 Go 错误用类型/`errors.Is/As` 分类；无法可靠分类时使用 `connect_failed`，不按中文子串猜测。
7. 包名或 serviceId 无可信来源时为空。域名/端口匹配服务只能提示“可能相关”；多个候选不能强行归给第一项。历史 generation/version 与当前不同时，不能反向用新资源解释旧事件。
8. 内存建议保存最近 200 条失败与 50 条发生出口切换后建立连接的事件，每条最多 4 KiB、最多 8 个尝试摘要，总缓存受字节上限约束。普通成功流量不挤掉失败历史；运行结束不持久化访问目标。
   Go 缓存与 Kotlin 已读取缓存均按上述额度优先保留受管事件，超限先淘汰最旧公网记录；没有公网记录才淘汰最旧受管记录。新公网记录可能立即被回收，但淘汰水位仍推进。

### 7.3 IPC 与页面

拟定能力 `business_events_v1`，接口 `access.page/access.clear`。
分页使用 `(runId, cursor, clearEpoch)`；响应带 nextCursor、范围与 gap/reset 标记，按编码字节限制在 48 KiB 内。
过滤后也要推进扫描游标；缓存淘汰、清空、核心重启明确通知 UI，不能留下旧失败假装来自新会话。
失败/切换成功分别限额时记录淘汰序号水位，不能仅看最早保留序号就宣称游标之后的记录完整。
Service 可在内存保留已经拉取的上一 run 记录，标为“上次连接”；新 run 单独分页。应用进程退出后不保证保留，未拉取即被回收的记录如实显示缺口。
UI 只在前台需要摘要或打开详情时拉取，沿用控制器调度并限制频率；不为每条连接推送控制消息。

Android 页面安排：

- 连接页或内网服务页显示最近 3 条受管访问失败摘要，入口为“访问失败详情”。
- 详情先显示目标、失败原因、时间和下一步，再展开规则、计划/实际出口、各次尝试及版本。
- “查看接入点”“重新连接”“网络规则与诊断”“检查服务”复用现有动作；点击时重新读取当前状态，不沿用历史 generation 发命令。
- “检查服务”仅在明确关联到当前服务时出现，并继续说明它是 TCP 检查。不能把当前探测通过写成过去那次访问已经成功。
- 同目标/错误/点/阶段的近邻失败可在 UI 聚合为 ×N；原事件保留计数和时间，不使用 `LogBus.Upsert` 消除证据。
- 现有操作诊断导出继续保持“不包含资源与账号”的承诺。业务详情独立复制/导出：默认去除目标名称与地址，可显式勾选包含目标用于排障；始终排除密码、token、Cookie、认证返回和原始异常文本。

拟新增 `ui/AccessFailuresPage.kt` 与事件展示模型；接入 `CoreController.kt/CoreStatus.kt/HubScreen.kt/ServicesPage.kt`。
不把业务事件混入 `SafeDiagnostic(operation,code)`，也不把大批事件放进每轮全量 `CoreSnapshot` 的 IPC 响应。

## 8. 工作包与验收

| 顺序 | 工作包 | 主要交付 | 完成条件 |
|---|---|---|---|
| P0 | 公共契约 | `internal/library` 类型、URL/ID 规则、JSON 样例；接入点投影；事件 schema | Go/Kotlin 读取同一 fixture；旧 schema、未知版本、容量与非法 URL 有确定结果；无运行行为变化 |
| P1 | 存储与两端迁移 | Go 原子库、appcore/Android IPC、Android 只读预览与迁移、PC 项目映射 | 迁移可重复；失败不丢源数据；迁移后只剩一个活动写入方；收藏更新不改变配置 revision 或重启网络 |
| P2 | PC 常用入口 | 多点置顶、收藏/最近、全部浏览器打开入口记最近 | 简单/完整模式一致；离线置顶可见；启动失败不记历史；取消收藏、删除、清空最近语义独立 |
| P3 | PC 统一搜索 | 公共目录模型、服务页、四种筛选与两个内容区（§11 修正） | 同一搜索条件匹配网站与服务；重复项不丢动作；离线收藏可查；非 Web 无错误打开按钮；过期快照不执行动作 |
| P4 | 业务事件与 Android 详情 | 终态采集、DNS/映射/限额覆盖、有界分页、中文详情及独立导出 | 出口切换后成功不误报；无 HTTP/包名误归因；重启清空与丢事件提示正确；排障动作重新校验状态 |
| P5 | 集成与迁移验收 | 两设备格式转换 fixture、桌面/Android 回归、文档同步 | 标准门禁通过；指定设备用户流程通过；保留各平台待实机边界，不把编译成功记为实机通过 |

依赖：`P0 → P1 → P2 → P3`；`P0 → P4`；最终汇入 `P5`。
P4 的终态归类和 P1 的迁移是主要风险，应各自形成可回退提交，避免与 UI 大改混成一次提交。
资料层不自动同步配置到网络层；事件层不改变路由、拨号预算或重试策略。

### 必须覆盖的测试

| 范围 | 有意义的验证 |
|---|---|
| 数据与转换 | Go 写/Kotlin 读、Kotlin 旧数据/Go 迁移；字段语义一致；PC → 移动投影 → PC 保留可移植信息；本地 ID 不同仍正确关联；不导出路径、凭据和恢复意图 |
| 合并 | 重放幂等、交换/结合性、逻辑计数提升、并发编辑确定性、删除后旧设备不能复活、URL 相同但点不同不误合并；同步未启用时无网络任务 |
| 原子存储 | 写入失败、磁盘满模拟、保存中重启、revision 冲突、未知 schema、损坏文件；内存与文件均不被空快照覆盖 |
| 配置协调 | 配置已保存而点绑定更新失败时连接仍可操作；重启能补齐 profileHash/stamp；导出不产生新内容配旧版本或错位点引用 |
| 迁移 | Android 收藏/非收藏最近/旧置顶；PC 多项目同 URL、无 URL、失效点和自定义浏览器；成功响应丢失后重试；降级再升级；超限和部分非法项明确报告 |
| PC 操作 | 所有浏览器入口各更新一次最近；重复/失败启动不误记；自定义项目不被改写；网站/项目分别编辑后的绑定失效可见；快捷区在线点不重复 |
| 搜索 | 中文/大小写/空词、同名多网关、重复 URL、非 Web、离线、禁用、加载不完整、资源换代；大量摘要下不阻塞 UI |
| 业务事件 | DNS 错误响应、超时、拒绝、离线、策略阻断、过期映射、限额、总预算耗尽、取消、出口切换成功；每个操作只有一条终态；主动服务检查与真实访问可区分 |
| IPC/隐私 | 游标跨重启、清空、淘汰缺口、分页并发、最大消息、未知能力、历史操作状态过期；凭据与 URL query 等敏感样例不进入业务事件或默认导出 |

实施后按 [AGENTS.md](../../AGENTS.md) 执行 Go build/vet/完整单测、内核测试、IPC/vpn race、格式和协议生成检查；
新增共享库与事件缓存也纳入 race。Android 执行脚本单测和 `./scripts/android.sh test --variant all`。
设备测试只走 `./scripts/android.sh device-test` 备份流程，覆盖升级、旋转、后台恢复、打开浏览器与实际失败详情。
桌面 Windows/Linux/macOS 各验收资料与浏览器体验；网络能力按各平台原有边界分别验证。

### 本地验证环境与剩余前置项

桌面既有 `TestLANSharePanelRecommendsTheReachableAdapter` 失败已定位为隧道与 Docker 网桥共享 IPv4 时按地址误选。
`587d3c1` 改为同时匹配接口名与地址，识别 sing-box 虚拟接口，新增确定性重复地址用例；原面板测试与全量 Go 测试通过。
未修改断言、工具链锁、协议或收据门禁。

本次下载并按官方元数据 SHA-256 校验 Go 1.27.4，使用 JDK 17 与 SDK 36 / build-tools 36.0.0。
在这些环境变量下执行 `./scripts/android.sh check` 和 `./scripts/android.sh test --variant all --development`。
development 原因是工作区已有 `.unipi/config/settings-version.json` 未跟踪工具文件；没有删除或提交该文件。
原生收据标记 `development=true`，APK 收据维持 `release_approved=false`。APK 位于
`android/app/build/outputs/apk/debug/app-debug.apk` 与 `android/app/build/outputs/apk/release/app-release-unsigned.apk`。

Linux 补充冒烟（源码 `c5e9414`，仅文档较代码提交 `0699797` 更新）：使用仓库外 Go overlay 诊断入口，
在实际图形会话创建 mygo 原生窗口，调用生产资料/搜索/浏览器方法。`CONNECT_HUB_HOME`、框架窗口状态、
`XDG_CONFIG_HOME` 和浏览器临时资料均隔离，未启动提权助手或改变系统网络。
使用固定测试连接器提供两个接入点和服务摘要，实际 Chrome 访问回环 HTTP 测试页；因此不证明真实网关认证、隧道转发或人工点击流程。

- 880×600 窗口展示两个离线置顶入口；720×520 简单模式窗口正常渲染。
- 搜索 `portal` 得到一条同时保留收藏和发布服务来源的结果，截图确认对应操作可见。
- 通过 `openLibraryWebsite` 实际启动 Chrome，测试 HTTP 服务收到目标请求；共同资料库只增加一条绑定网站的最近记录。
- 清空最近不删除两个已保存网站；重新打开资料服务后两个置顶保持。
- 四张窗口截图已逐一检查；浏览器通过其独立调试连接正常关闭，临时浏览器资料和测试进程均已清理。

临时诊断源码、overlay 与四张截图保留在 `/tmp/connect-hub-linux-experience-s1Ma8J/`，不属于发行产物，
该目录可能被系统清理。此项补充了 Linux 窗口/浏览器的实际运行证据，不替代全部用户流程和跨平台验收。

剩余验收需连接 Android 测试设备，并提供 Windows/macOS 运行环境及测试网关。当前 `adb devices` 没有设备。
设备流程仍必须使用 `scripts/android.sh device-test` 的备份路径；没有执行卸载或修改用户数据。
真实设备结果缺失时，不将构建成功、JVM 测试或交叉编译写成实机通过。

### 三轮 review 与测试记录（2026-12-01）

固定范围：`git diff 718ac40f543d3049147ae91de9f70dd6620706e7...5a02773`；
需求使用该基线提交中的原方案及用户追加的“三轮 review + 测试”，规范使用仓库 `AGENTS.md`。
每轮均独立进行 Standards（规范/兼容性）与 Spec（需求/行为）审查，修复后复核与测试。
下面保留两个维度的发现，不将两者的重合发现重复计为缺陷。

| 轮次 | Standards 发现与修复复核 | Spec 发现与修复复核 | 修复提交与本轮测试 |
|---|---|---|---|
| R1：共同格式、迁移、离线转换 | 1 项：等价 URL 迁移后保留多个 ID，却不能按 ID 编辑；现允许原键不变的独立编辑，继续拒绝新重复与隐式歧义 | 2 项：上述编辑问题；Android 额外的 16,384 行限制拒绝 Go 合法资料。现按共同 4 MiB 预算读取，16,385 条历史绑定回归通过。独立 `pointRef` 不自动重绑作为明确边界补入注释及回归 | `daff293`；`library/appcore/catalog/androidcore` 的 `-race -count=1` 通过；标准 Android 门禁通过（当轮 JVM 101 项） |
| R2：PC 入口、搜索与操作 | 3 项：旧搜索条目配新 revision 覆盖资料；合并结果操作固定首个网站 ID；打开方式过长使取消按钮越界。全部修复并静态复核 | 2 项：最近取消收藏回写旧名称；多保存身份的按钮状态与实际目标不一致。原复现及新增回归通过 | `ec054fe`；`desktop/catalog/library/appcore` 的 `-race -count=1` 通过；20 接入点/项目、720×520 滚动与取消测试通过 |
| R3：Android 失败采集、缓存与处理 | 1 项：relay 类型错误未映射，明确的超时/权限/会话错误退化为 `connect_failed`。现按稳定码分类，未知码及笼统上游失败仍保留通用分类，消息不进入事件 | 1 项：公网失败可在 Go 与 Kotlin 两层挤掉受管失败。两端均在原额度内优先保留受管记录；真实路由复现、跨页及跨 run 回归通过 | `5a02773`；最终 8 包 `-race -count=1`、Go 全量及标准 Android 门禁通过；两位审查者修复复核通过 |

Standards 共确认 5 项，最严重为旧快照覆盖当前用户资料；Spec 共确认 5 项，最严重同为网站数据回退。
去重后共 7 项，均已修复，没有遗留已确认的代码问题。这个结论只覆盖本次审查范围，不等于设备或发行验收通过。

回归证据与实现位置：

- [迁移与等价网址编辑](../../internal/library/migrate_test.go)、[变更规则](../../internal/library/mutate.go)、[Android 分页/迁移测试](../../android/app/src/test/java/io/github/ehzyil/connecthub/ui/SiteStoreTest.kt)、[只读投影](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/UserLibrary.kt)。
- [离线身份边界](../../internal/appcore/portable_draft.go)、[两设备转换及冲突不写回测试](../../internal/androidcore/portable_test.go)。
- [网站旧快照与长列表测试](../../internal/desktop/library_sites_test.go)、[搜索来源测试](../../internal/desktop/catalog_view_test.go)；修复位于 [library_sites.go](../../internal/desktop/library_sites.go)、[catalog_view.go](../../internal/desktop/catalog_view.go)、[catalog_actions.go](../../internal/desktop/catalog_actions.go)。
- [错误分类/缓存/隐私测试](../../internal/accesslog/store_test.go)、[真实路由调用链](../../internal/vpn/access_events_test.go)、[主动探测授权事件](../../internal/androidcore/usability_test.go)、[Kotlin 跨页跨 run 缓存测试](../../android/app/src/test/java/io/github/ehzyil/connecthub/core/AccessEventsTest.kt)；修复位于 [event.go](../../internal/accesslog/event.go)、[store.go](../../internal/accesslog/store.go)、[AccessEvents.kt](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/AccessEvents.kt)。

最终测试口径（以下 `go` 均指 `/tmp/connect-hub-official-go-1.27.4/go/bin/go`；没有放宽工具链或内核锁）：

| 检查 | 命令与实际结果 |
|---|---|
| Go 主模块 | `GOWORK=off go test -count=1 -mod=readonly ./...`、`go build -mod=readonly ./...`、`go vet -mod=readonly ./...` 全部通过；包含真实 worker 的 `tests/e2e` |
| 核心竞态 | `GOWORK=off go test -race -count=1 -mod=readonly ./internal/accesslog ./internal/vpn ./internal/androidcore ./internal/workeripc ./internal/desktop ./internal/catalog ./internal/library ./internal/appcore` 全部通过 |
| 内核模块 | `GOWORK=off go -C third_party/zju-connect test -count=1 -mod=readonly ./...` 通过；内核未修改 |
| 平台编译 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -mod=readonly ./...` 与 `GOOS=darwin GOARCH=arm64` 同命令通过；编译不能替代平台运行测试 |
| 工程门禁 | `bash scripts/build.sh -development -action check`、协议 `protogen -check`、受管 Go 文件 `gofmt -l`、`git diff --check` 均通过 |
| Android 脚本 | `python3 -m unittest discover -s scripts -p test_android.py -v`：20 项通过 |
| Android 标准流程 | `./scripts/android.sh test --variant all --development`：21 个 JVM 测试类、102 项测试，0 失败/错误/跳过；debug/release lint 均 0 错误（分别 6/5 项 warning）；debug APK、unsigned release APK、测试 APK、原生与 APK 收据校验通过 |

Android 使用 `JAVA_HOME=/usr/local/jbr_jcef-17.0.14-linux-x64-b1367.22`、
`ANDROID_HOME=/home/ehzyil/android-sdk` 与上述 `GO`。第三轮标准流程测试的是含 `5a02773` 全部修复的工作树，收据如实标记 development；不作为干净发行来源。
测试报告位于 `android/app/build/test-results/testDebugUnitTest/` 与 `android/app/build/reports/lint-results-{debug,release}.xml`，均为忽略的本地产物。
最终再次检查 `adb devices` 仍为空，未执行设备测试；Android 升级/旋转/真实 TUN/导出，以及 Windows/macOS 真实交互仍保留待验，P5 整体验收未完成。

## 9. 收尾文档与完成定义

实施完成后更新现有 [平台差异](../design/platform-differences.md)、[文档索引](../README.md)、
[产品说明](../../README.md)、对应桌面快速入门及 [Android 说明](../../android/README.md)。
把本文件工作包逐项标记实施提交与实际验证结果；功能未完成前不修改现状表为“已支持”。

最终验收场景：PC 能从收藏/最近找到网站，常用离线点一键进入连接；一处搜索同时找到个人入口和网关服务；
Android 在一次真实网络失败后能看到可靠的阶段、出口尝试和处理入口；两端使用同一资料格式，
测试中互换可移植投影能保留网站、置顶和接入点关系，并要求新设备重新建立本机启动与授权条件。

## 10. PC 日志合并补充需求（2026-12-01）

基线：`8802adce52a7700b90c127acaee60064b1761a33`；实现提交：`dc11c547b98784d78b093fe9b3cf4fda7757a5bb`。
状态：**此次日志合并的代码实现、三轮审查与本地测试已完成**。Windows/macOS 原生交互与真实特权 TUN 验证仍待实机；不作为发行批准，也不将原跨端 P5 实机验收标记完成。

用户要求将独立的访问日志页面、设置中的运行日志和 TUN／接管日志合并，并按日志类别查看。
本节是此次增量的 Spec；不改变前述跨端资料格式和 Android 设备验收状态。

验收要求：

1. 完整模式主导航保留接入点、内网服务、本机软件；日志统一进入「设置 → 日志」。简单模式、首页最近失败及接管状态栏的日志入口仍可用。
2. 提供「全部、访问、运行、TUN／接管」分类；访问类别保留成功／失败筛选与现有路由详情。分类由明确的来源标记决定，不解析中文消息猜类别。
3. 记录按最新优先，单页最多 60 条，能翻页查看全部缓存。复制与清空作用于当前分类及结果筛选的所有页，不能误删其他分类；清空不删除磁盘日志。明确显示本次运行缓存边界。
4. 应用接管的启动、失败、恢复与清理消息显示于接管分类，不依赖 `tun.log` 存在。普通登录、浏览器、托盘等消息继续属于运行分类。
5. 旧全局 TUN 助手的 `tun.log`、`tun-launch.log` 与 `tun-access.log` 接入统一视图；启动时跳过原有文件内容，后续诊断归入接管、连接结果归入访问。文件缺失不报“尚无日志”而阻断已有接管记录。读取支持完整行、文件替换/截断、有界工作量、停止信号和可见的读取错误。
6. 保留 `app.log` 文件记录，所有新日志入口在 720×520 最小窗口可操作；日志页可见时保持合并刷新，离开后降频。
7. 至少三轮 Standards / Spec 独立审查与测试，修复发现的问题并复测；运行仓库要求的构建、单测、竞态、协议和格式门禁。测试未通过不得标记完成。

已复现的根因：旧 `openTUNLog` 只打开 `<数据目录>/tun.log`，而当前应用接管把状态写到 `LogBus` 的 `app` 来源。实际已有记录却显示“尚无 TUN 日志”。
回归 `TestCaptureLogShortcutShowsRecordedFailure` 在修复前失败并返回该提示。旧访问文件读取还会消费 EOF 前的半行；文件截断后在两次读取之间增长到旧大小以上时也会从行中部读取。
使用临时文件及无特权控制器/拨号替身验证，不操作用户配置或真实系统网络。

实现位置：[分类界面](../../internal/desktop/logs_unified.go)、[文件读取](../../internal/desktop/tunlog_tail.go)、[回归测试](../../internal/desktop/logs_unified_test.go)。

| 轮次 | Standards | Spec | 修复与测试证据 |
|---|---|---|---|
| R1：来源与读取 | 1 项：启动跳到 EOF 后将旧半行残片发布为新日志；修复后原 overlay 与正式回归通过 | 2 项：同一旧半行问题；软件 TCP 接管失败仍归入运行。均先复现再修复 | `TestLogFileTailStartupSkipsExistingPartialLine`、`TestSoftwareCaptureFailureReachesCaptureCategory`；`desktop/vpn/workeripc` 完整 `-race -count=1` 通过；主模块全量、内核、build/vet 与 Windows amd64/macOS arm64 交叉编译通过 |
| R2：界面与导航 | 1 项：长路由详情在最小窗口挤掉关闭按钮；滚动正文修复后原复现通过 | 同一长详情问题；分页/筛选后滚动、Escape 与 Cmd+3 独立回归通过 | `TestUnifiedLogLongRouteDetailsRemainClosable` 先红后绿，移除修复的 overlay 再次失败；沿实际先渲染日志页再打开详情的路径验证。桌面整包 race、build/vet 通过；额外补齐系统代理失去管理权的接管分类，Windows/macOS 桌面测试程序交叉编译通过 |
| R3：集成与最终回归 | 0 项新增；独立 overlay 验证读取错误去重、恢复后续读、再次出错提示与停止后不再发布；前两轮问题复核通过 | 0 项新增；逐项核对本节需求、三文件装配和关闭顺序，独立 overlay 验证启动输出、读取错误、分段 JSON 与文件落盘 | 固定审查 `8802adc...dc11c54`；两轴补测及最终 `desktop/vpn/workeripc` 完整 race 均通过；全量单测、内核、build/vet、交叉编译与工程门禁见下表 |

Standards 累计确认 2 项，Spec 累计确认 3 项；去重后为 3 项，均已修复并复测，没有遗留已确认的代码问题。
审查过程中额外补齐 Windows 系统代理被其他软件替换时的来源分类及现有测试断言；本机只交叉编译该平台测试程序，不将它记为 Windows 运行通过。

最终验证针对 `dc11c54`；以下 `go` 均使用 `/tmp/connect-hub-official-go-1.27.4/go/bin/go`，设置 `GOWORK=off`，未改动工具链、内核锁或门禁：

| 检查 | 命令与实际结果 |
|---|---|
| 主模块与内核 | `go test -mod=readonly ./... -count=1`、`go -C third_party/zju-connect test -mod=readonly ./... -count=1` 通过；主模块含真实 worker 的 `tests/e2e` |
| 构建与静态检查 | `go build -mod=readonly ./...`、`go vet -mod=readonly ./...` 通过 |
| 最终竞态 | `go test -race -mod=readonly ./internal/desktop ./internal/vpn ./internal/workeripc -count=1` 通过，分别耗时 67.322 / 51.838 / 1.010 秒 |
| 跨平台编译 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -mod=readonly ./...` 与 `GOOS=darwin GOARCH=arm64` 同命令通过；两平台 `go test -c -mod=readonly ./internal/desktop` 通过，仅编译未运行 |
| 工程门禁 | 指定上述 `GO` 执行 `bash scripts/build.sh -development -action check` 通过（含内核/工具链/模块/协议校验）；受管 Go 文件 `gofmt -l` 无输出，`git diff --check` 通过 |
| 界面回归 | 分类/结果筛选、全缓存分页/复制/选择性清空、路由详情、导航、简单模式与 720×520 控件边界测试通过；`EASYCONNECT_SHOTS=1 go test -mod=readonly ./internal/desktop -run '^TestLayoutShots$' -count=1` 通过 |
| 日志文件回归 | 完整行/旧半行、截断后重增长、文件替换、缺文件、超长行和读取预算、错误去重/恢复、停止/关闭顺序，以及磁盘日志保留测试通过；R3 两轴额外 overlay 补测均以 race 运行通过 |

本次未改 Kotlin、Android 协议或移动端行为，没有重复执行 Android Gradle 门禁；§8 的 Android 结果仍属于原跨端工作，不替代设备测试。

Linux 原生窗口补充检查使用仓库外 overlay 和隔离目录，实际调用生产 `a.view`、`startTUNLogTail` 和 `LogBus`。
用模拟助手文件及无特权拨号替身生成日志，没有访问真实网关、启动特权助手或操作用户数据。
五个场景分别创建 720×520 原生窗口，截图逐一确认：全部类别、TUN／接管、访问失败、可滚动长详情及可见关闭按钮、简单模式日志。
最初连续截图复用了未更新的首帧，已弃用；最终按场景新建窗口并检查图片不同，避免把旧帧当作切换证据。
这项证据覆盖各场景的原生初始渲染；分类切换、翻页、关闭等交互由上述视图测试验证，不声称完成了真实鼠标流程。
最终截图和隔离数据位于 `/tmp/connect-hub-log-native-final-7DW0Ya/`，诊断源码/overlay 位于 `/tmp/connect-hub-log-native-L1WcP5/`；均可能被系统清理，不属于发行产物。

本节验收核对：

1. 统一入口及导航：已完成；[pagenav.go](../../internal/desktop/pagenav.go)、[settings_view.go](../../internal/desktop/settings_view.go)、[shell_launcher.go](../../internal/desktop/shell_launcher.go)。
2. 分类及访问详情：已完成；[logs_unified.go](../../internal/desktop/logs_unified.go)、[view.go](../../internal/desktop/view.go)。
3. 分页/复制/选择性清空：已完成；[界面回归](../../internal/desktop/logs_unified_test.go)、[并发清空与磁盘保留回归](../../internal/vpn/logbus_test.go)。
4. 接管来源：已完成；[capture_mode.go](../../internal/desktop/capture_mode.go)、[resource_tun.go](../../internal/desktop/resource_tun.go)、[localtraffic.go](../../internal/desktop/localtraffic.go)、[systemproxy_ownership.go](../../internal/desktop/systemproxy_ownership.go)。
5. 旧助手日志接入：已完成；[tunlog_tail.go](../../internal/desktop/tunlog_tail.go)、[文件回归](../../internal/desktop/tunlog_tail_test.go)、[window_lifecycle.go](../../internal/desktop/window_lifecycle.go)。
6. 文件保留、最小窗口与刷新：本地验证完成；[logsview.go](../../internal/desktop/logsview.go)、[logs_unified_test.go](../../internal/desktop/logs_unified_test.go) 及上述 Linux 初始渲染证据；Windows/macOS 原生与真实特权网络待验。
7. 三轮审查与测试：已完成；两轴最终均通过，所有本次要求的本地门禁通过后才更新此状态。

## 11. PC 网站与内网服务对齐手机（2026-12-01）

基线：`21b356628d29c609f7ebf538d5238ffab85c7eda`；实现：`73f6aba`、`b1879c1`。状态：**本次 PC 界面修正、三轮独立审查和全部要求的本地测试已完成**。此状态在测试通过后更新；不替代原跨端设备验收。
本节取代此前 PC「我的网站」切换、混合来源列表和两套筛选的界面设计，不改变持久资料格式或 Android 行为。

用户反馈：手机叫「常用网站」且无筛选；PC 筛选需与 Android 一致；内网服务页只保留「收藏与最近使用」「网关发布」。

验收要求：

1. PC 简单/完整首页均使用「常用网站」，最多 8 个网站，收藏优先、再按最近时间排序；不提供收藏/最近切换。完整管理从「查看全部内网服务」进入。
2. 内网服务只保留两个内容区、一个统一搜索框与「全部／收藏／最近／已启用」筛选；删除来源/状态双套筛选和「按接入点管理」二级入口。
3. 筛选与 Android `ServicesPage.kt` 一致：全部显示网站及发布服务；收藏、最近只显示对应网站；已启用保留个人网站，发布服务只显示已启用项。最近按时间排序，合法零时间历史仍算最近。
4. 网站保存身份与绑定最近记录只显示一次，recent-only 保留；同 URL 的不同网站和不同服务不吞身份。网站保留收藏/编辑/删除、清空最近与独立分页，首页不受服务页筛选影响。
5. 网关发布直接按接入点分组，保留折叠、整组/单项启停、详情、TCP 检查和网络规则入口；动作拒绝过期连接/资源快照。长名称及 720×520 窗口可滚动操作。
6. 至少三轮 Standards / Spec 独立审查与测试；修复后复测并执行仓库构建、全量测试、竞态、协议和格式门禁。通过后重新构建 Linux 包，保留旧包。

已复现：`TestCommonWebsitesFollowAndroidHome`、`TestServicesPageFollowsAndroidSectionsAndFilters` 修复前失败，分别指出首页标题/切换不符与服务页额外过滤器/二级分组入口。根因是将统一搜索实现为混合来源结果，并额外引入来源与启用状态筛选。

实现依据：[网站区](../../internal/desktop/library_sites.go)、[服务页](../../internal/desktop/catalog_view.go)、[网关分组](../../internal/desktop/apps_view.go)、[服务身份索引](../../internal/catalog/catalog.go)、[交互回归](../../internal/desktop/services_parity_test.go)；手机参考 [首页](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubScreen.kt)、[服务页](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/ServicesPage.kt)。

| 轮次 | Standards | Spec | 测试与修复 |
|---|---|---|---|
| R1 | 1 项：打开的网站菜单随列表重排错绑到另一身份 | 3 项：空组丢失操作、离线引导未退出搜索、最近同时间排序不同 | 四项均先用回归复现；为网站/服务/网关添加稳定 key，保留空组，用 `goTab` 返回，同时间按 ID 排序；正式回归与两轴原 overlay 均以 race 通过 |
| R2 | 0 项新增；菜单重排、保存/最近 ID 命名空间、长名称弹窗、编辑冲突重载、删除末页回退均通过 | 0 项新增；720×520 菜单完成收藏/编辑/删除，40 网站与 65 长名称服务的独立分页及筛选重置通过 | 两轴独立 overlay 均以 race 通过，Standards 四项 3.294 秒、Spec 两项 1.936 秒；R1 原问题复核通过 |
| R3 | 0 项新增；断线后不发布旧目录、浏览与筛选不写持久资料、recent-only 重载及前两轮回归通过 | 0 项新增；逐项符合 §11.1–5；简单/完整 × 0/1/3 接入点往返、同 URL 独立服务启停、别名停用与过期/断线拒绝通过 | Standards 集成 race 7.246 秒；Spec 原 R1/R2 与新 R3 race 分别 1.782 / 2.045 / 2.862 秒；主任务全量及最终门禁通过 |

Standards 三轮累计确认 1 项问题，Spec 累计确认 3 项；四项均已修复，无遗留已确认问题。
独立复现及补测源码分别位于 `/tmp/services-r1-standards-B8P5JS/`、`/tmp/services-r2-standards-wxXeKh/`、`/tmp/services-r3-standards-9LsyAT/` 和 `/tmp/connect-hub-parity-spec-r1-SdCdw2/`、`/tmp/connect-hub-parity-spec-r2-DbTKh5/`、`/tmp/connect-hub-parity-spec-r3-a5AFgA/`。正式回归在 `services_parity_test.go`；临时目录可能被系统清理。

本轮验证针对代码提交 `b1879c1`；工具链为 `/tmp/connect-hub-official-go-1.27.4/go/bin/go`，`GOWORK=off`：

| 检查 | 实际证据 |
|---|---|
| 主模块 | `go test -mod=readonly ./... -count=1` 全部通过，包含真实 worker 的 `tests/e2e`；desktop 17.002 秒，e2e 2.137 秒 |
| 内核 | `go -C third_party/zju-connect test -mod=readonly ./... -count=1` 通过；子模块与锁定提交未变 |
| 构建与静态检查 | `go build -mod=readonly ./...`、`go vet -mod=readonly ./...` 通过 |
| 跨平台编译 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -mod=readonly ./...` 与 `GOOS=darwin GOARCH=arm64` 同命令通过；仅编译，不记为平台实机通过 |
| 竞态 | `go test -race -mod=readonly ./internal/desktop ./internal/catalog ./internal/vpn ./internal/workeripc -count=1` 通过，73.361 / 1.453 / 51.918 / 1.012 秒 |
| 工程门禁 | `bash scripts/build.sh -development -action check`、protogen、受管 Go 文件 gofmt、`git diff --check` 通过，未改变工具链或协议校验 |
| 截图 | `EASYCONNECT_SHOTS=1 go test -mod=readonly ./internal/desktop -run '^TestLayoutShots$' -count=1` 通过；已查看浅/深色和最小窗口截图 |
| Linux 原生渲染 | 仓库外 overlay 调用生产 `a.view`，模拟网关；每场景新建窗口并检查截图不同。全部/收藏/最近/已启用、720×520 长网关名称搜索、首页常用网站六场景均通过并逐图查看。证据 `/tmp/connect-hub-services-native-E1LKUj/final-b1879c1/`；只代表原生初始渲染，交互由生产视图事件测试验证 |

本轮仅改 PC 展示、桌面搜索索引与测试。`catalog.Build` 的生产调用只有桌面；Android 共用的 `Matches`、URL 契约、持久资料字段及 Kotlin 均未修改，因此没有重复执行 Android Gradle。原跨端 Android 设备验收仍维持 §8 状态；Windows/macOS 原生操作及真实网关链路待实机。

## 12. Linux 交付包无窗口的验收更正（2026-12-01）

用户实际启动 `connect-hub-linux-amd64-20261201-services-b1879c1/connect-hub` 时一直没有窗口。
§11 的自动化测试和 fixture 原生渲染通过，但没有直接启动最终交付包；此前将其作为完整交付验收存在缺口。
本节单独补齐最终产物的启动验收，不把旧的视图测试描述为交付包运行证据。

根因：GTK 本地图标解码清理临时文件，通过无响应的 GVFS 元数据服务同步请求卡住主线程。
同一原包、隔离配置对照：默认环境出现四次约 25 秒超时，101.6 秒才就绪；仅设置 `GIO_USE_VFS=local` 后 5 秒内就绪。
gdb 原生栈确认 `g_dbus_proxy_call_sync → meta_lookup_cache_lookup_path → g_local_file_delete → gdk_pixbuf_loader_close`。
证据 `/tmp/connect-hub-startup-compare-w7p1xsvp/`，未操作用户配置或真实网关。

修复：`ae867fb`、`f89356a`、`2a861e0`。
[环境准备](../../internal/desktop/runtime_environment.go) 在 Linux 且用户未显式设置时，临时选择 GIO 本地后端；
[启动入口](../../internal/desktop/app.go) 的辅助进程分派不受影响，
[窗口生命周期](../../internal/desktop/window_lifecycle.go) 在窗口创建后、连接启动前恢复环境，另有 defer 兜底。
GIO 缓存本地后端，外部浏览器不继承默认值；用户显式空值、local、gvfs 均保留。
Android、资料 schema 和 §11 已接受的 PC 页面未改。

正式回归：[环境测试](../../internal/desktop/runtime_environment_test.go)、[最终包启动脚本](../../scripts/test-linux-startup.py)。
脚本不设置 `GIO_USE_VFS`，隔离资料、日志和单实例锁，按 PID 要求实际映射至少 720×520 的窗口，再正常关闭并要求退出码 0。
简单模式使用临时回环端口，完整模式关闭代理监听。旧交付包在 8 秒内未映射，脚本实际失败；修复临时构建实际通过。

| 轮次 | Standards | Spec | 修复与测试 |
|---|---|---|---|
| R1 | 0 项；纯 Go 实际调用 GLib，确认环境同步和本地后端 | 1 项：永久环境默认会被外部浏览器继承 | 改为窗口初始化后恢复，环境回归和 race 通过；原生实际映射与正常退出通过 |
| R2 | 2 项：脚本继承自定义日志路径；简单模式实际恢复默认 1080 监听 | 1 项，与前述自定义日志问题相同；R1 环境泄漏复核已修 | 强制测试日志路径、临时回环端口，修正文案；外部日志哨兵和预占 1080 下两模式均 0.22 秒映射并正常退出，外部日志未变；原隔离回归由红转绿 |
| R3 | 0 项新增；按 PID 检查真实监听和关闭后的端口释放，外部日志不变、超时失败无残留 | 0 项新增；环境恢复、显式值、辅助入口、脚本隔离均复核通过，PC/Android 页面未变 | 两轴纯 Go 原生 GIO 补测 0.008 / 0.020 秒；环境 race 1.038 秒；两模式均实际映射 880×600 并正常退出 |

Standards 累计确认 2 项，Spec 累计确认 2 项；去重后为 3 项，均已修复并复测。
R3 独立证据 `/tmp/startup-r3-standards-MlWZs4/evidence.json` 和 `/tmp/connect-hub-startup-spec-r2-ZwzbOY/`；
前者在占用 1080 时确认 simple 只监听分配端口、full 无 TCP 监听，正常关闭后立即重绑定成功。

针对最终生产启动逻辑（`f89356a`，`2a861e0` 仅进一步隔离测试脚本），使用官方 Go 1.27.4、`GOWORK=off`：

| 检查 | 实际结果 |
|---|---|
| 主模块与内核 | 两模块 `go test -mod=readonly ./... -count=1` 通过；主模块 desktop 17.721 秒、真实 worker e2e 2.101 秒 |
| 构建与静态检查 | `go build -mod=readonly ./...`、`go vet -mod=readonly ./...` 通过 |
| 竞态 | `go test -race -mod=readonly ./internal/desktop ./internal/catalog ./internal/workeripc ./internal/vpn -count=1` 通过，78.798 / 1.580 / 1.013 / 51.957 秒 |
| 跨平台编译 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64`、`GOOS=darwin GOARCH=arm64` 的全模块 build 通过，仅编译未运行 |
| 工程门禁 | `bash scripts/build.sh -development -action check` 通过，工具链、内核、协议与模块锁未改变 |
| 默认 Wayland 补测 | 临时离线实例 0.30 秒完成 `xdg_toplevel` 创建、configure 确认和首个窗口 buffer 提交；证据 `/tmp/connect-hub-wayland-startup-pe2zy3e8/`。该补测不替代 XWayland 的正常关窗验收 |

最终交付包：`build/connect-hub-linux-amd64-20261201-startup-67daf5d/` 及同名 `.tar.gz`。
由官方 `scripts/package-linux.sh` 一次构建全部组件，源码提交 `67daf5dbf402d3b0a532952bf5ef3b04c70507e5`，
内核仍锁定 `ad9e76b9f8088b11e763e2bbdf192f5446cec9f0`；manifest 为 `development: true`，原因是保留未跟踪工具状态 `.unipi/`。
旧交付包保留，不混用或替换其中组件。

| 最终包验收 | 实际结果 |
|---|---|
| 简单模式 | 对最终包执行 `test-linux-startup.py --timeout 8 --mode simple`：0.34 秒映射 880×600 窗口，正常关窗、退出码 0 |
| 完整模式 | 同脚本 `--mode full`：0.27 秒映射 880×600 窗口，正常关窗、退出码 0 |
| Wayland | 对最终主程序使用隔离离线配置，0.50 秒完成原生窗口 configure 和首帧 buffer 提交；证据 `/tmp/connect-hub-wayland-final-laq7qsnv/`。该补测结束清理的是自建离线进程，不作为正常关窗证据 |
| 组件和归档 | `sha256sum -c SHA256SUMS` 全部通过；tar 中所有文件逐一与目录内容比对一致，worker IPC 自检通过 |
| 页面与环境回归 | 最终源码执行 `go test ./internal/desktop -run 'Test(CommonWebsites\|Services\|RecentWebsite\|WebsiteMenu\|GatewayRows\|ServiceSearch\|EnabledFilter\|DesktopRuntime)' -count=1` 通过，0.420 秒 |

压缩包 SHA-256：`debb3366bf38cf25dfbdce10494d276c9a2ac09431d39e996a9776c451f688b5`。
额外尝试的原生页面自动操作连续三次未能从同一窗口截帧确认页面变化，按三次失败规则停止该验证路径，**不记为通过**；
页面行为证据仍为 §11 及本节的生产视图事件测试。窗口实际显示、正常退出则使用上述最终包独立测试，不依赖截帧变化。

本次修改文件：`internal/desktop/app.go`、`internal/desktop/window_lifecycle.go`、
`internal/desktop/runtime_environment.go`、`internal/desktop/runtime_environment_test.go`、
`scripts/test-linux-startup.py`、`README.md`、`docs/LINUX-QUICKSTART.md`、`docs/DEVELOPMENT.md` 及本文件。
同时核对了 `internal/desktop/catalog_view.go`、`library_sites.go`、`services_parity_test.go`、`pagenav.go`、`view.go`、
`settings_view.go`、`tray_shared.go`，Android 的 `HubScreen.kt`、`ServicesPage.kt`，以及 `internal/model/model.go`、
`internal/store/store.go`、`internal/library/model.go`、`internal/vpn/manager.go`、`scripts/package-linux.sh`、`AGENTS.md`。

当前状态：**Linux 启动阻断修复、三轮审查、要求的自动化测试和最终包窗口验收已完成**。
原生页面点击补测未完成；真实网关、Android 设备和其他桌面系统原生验收仍沿用此前待验边界。

## 13. 网站菜单仅保留下拉箭头（2026-12-01）

用户明确要求「让你移除 .. 没让你移除箭头符号」。最终需求是仅去掉 PC 网站行菜单按钮上的「⋯」文字，
保留下拉箭头与原有收藏／取消收藏、编辑网站、删除网站菜单。之前误改为直接操作按钮的实现已纠正，
其审查结果不作为本节最终需求的验收证据。

正确菜单基线 `804be31`，本次修正基线 `b0cb05c`；[网站行](../../internal/desktop/library_sites.go)、
[正式回归](../../internal/desktop/services_parity_test.go)。相对正确菜单基线，生产代码仅把
`ui.PopoverMenuButton(c, "⋯", ...)` 的标签改为 `""`；MyGo v0.7.3 的 `ui/widgets.go` 中 `menuButton`
在标签为空时仍渲染 `chevron(c)`。保留行身份键与长名称、URL 的文本省略。

`TestWebsiteActionsUseArrowMenu` 在误实现上实际失败，提示 `website actions must retain the dropdown trigger`；
恢复菜单后通过。正式回归同时覆盖菜单项、收藏状态、删除确认、小窗口长文本与菜单操作、历史重排身份、
按下后重排释放，以及网站分页操作。参考原网站菜单、原身份重排回归与框架菜单实现，不增加新控件或依赖。

| 轮次 | Standards | Spec | 测试证据 |
|---|---|---|---|
| R1 | 0 项；同名网站重排、最近项菜单与箭头渲染正确 | 0 项；浅深箭头可见，保存与最近项、首页范围正确 | 正式 race 2.729 / 3.056 秒；独立 overlay race 1.737 / 2.475 秒 |
| R2 | 0 项；分页、搜索、筛选、写盘一致 | 用户追加滚动问题后转入 §14 综合复核 | 独立分页与持久化集成 race 1.701 秒 |
| R3 | 转入 §14 | 转入 §14 | 不把箭头单项结果当作新滚动问题通过 |

修改文件为 `library_sites.go`、`services_parity_test.go`、`README.md`、三平台 `docs/*-QUICKSTART.md` 及本文件。
箭头实现 `499c091` 的主模块、内核、build/vet、完整 desktop/workeripc/vpn race、跨平台编译及构建门禁通过。
浅深和最小窗口截图已核对；该包简单／完整模式窗口在 0.38 / 0.22 秒显示并正常关闭。
随后用户报告滚动条重叠，最终验收转入下一节，**不以本节单项结果标识任务完成**。

## 14. 内网服务滚动条与功能区分离（2026-12-01）

用户报告「内网服务的滚动条和功能区重叠了，这是新改出来的问题」。
在 720×520 完整服务页实际复现：悬停后点击网站箭头右边缘 `(692, 249.5)`，原本位于
`{X:653 Y:237.5 W:40 H:24}` 的按钮被滚动条截走点击，菜单无法打开。
新增正式回归 [services_scroll_test.go](../../internal/desktop/services_scroll_test.go) 在修正前失败，修正后通过。

原因是 [appsSection](../../internal/desktop/catalog_view.go) 的滚动内容未像首页和本机软件列表那样预留右侧空间；
框架浮动滚动条的拖动命中区域覆盖了卡片右缘。仅在内层内容列加入 18 DIP 右边距，
为滑块和拖动区域留出空隙，保持搜索、四筛选、底部状态区固定；两内容区、原菜单与箭头继续保留。
没有修改框架或其命中判断。

新增测试覆盖三种窗口（720×520、880×560、1120×780）和浅深主题中，悬停显示滚动条后点击网站菜单右边缘；
另用实际滑块拖动到列表底部，检查搜索、筛选、状态区坐标不动、网关按钮位于状态区之上且右边缘仍可操作。
定向测试通过（0.297 秒）。拖动探针首次点到轨道而非滑块，已调整到滑块起点后验证通过。
综合回归发现多网关测试取目录首项时可能选中屏幕外的零面积控件；根任务与两轴独立复核均得到
`{X:621 Y:192 W:0 H:0}` 的证据。正式测试改为选择当前视口内正面积、最靠下的服务按钮，
再按其 `PointID/ID` 核验操作结果；生产修正未变。三窗口／浅深主题及拖动回归重复 30 次全部通过（6.593 秒）。

最终审查同时覆盖 §13 箭头修正和本节布局修正，先前箭头单项审查不抵扣三轮综合审查。

| 轮次 | Standards | Spec | 测试证据 |
|---|---|---|---|
| R1 | 生产代码 0 项；发现测试误选屏外目标，已修复且无遗留 | 生产功能 0 项；完整／简单模式拖到底部及菜单正确 | 独立视觉＋事件 race 7.900 秒，正式综合 race 5.359 秒；Spec 独立 7 组 race 5.545 秒、正式综合 race 8.491 秒 |
| R2 | 0 项；分页／搜索／筛选后的菜单右缘和身份正确，搜索及已启用场景实际拖动后可操作指定服务 | 0 项；四筛选、分页、搜索、空结果恢复及菜单身份正确 | Standards 独立集成 race 8.360 秒；Spec 独立 3 组 race 4.170 秒、正式定向 race 4.929 秒 |
| R3 | 0 项新增、0 项遗留；复跑前两轮探针和正式回归，最终改动符合规范，未扩展场景 | 0 项；复跑前两轮独立探针与正式回归，最终 Linux 包源码、锁和文件哈希一致 | Standards R1／R2 探针 race 7.942 / 8.833 秒、正式综合 race 5.030 秒；Spec R1／R2 独立 race 5.511 / 4.105 秒、正式定向 race 7.435 秒 |

R1 独立证据：`/tmp/services-scroll-r1-standards-KGbakT/`、`/tmp/connect-hub-combined-spec-r1-iOpNSn/`。
三窗口／浅深像素检查显示悬停滑块宽 6 像素、拖动加宽至 8 像素，拖动时距卡片仍有 5 像素、距网站按钮 16 像素。
已核对悬停、拖动和底部截图；这些图证明生产视图渲染与事件测试，不当作原生鼠标操作验收。

R2 独立证据：`/tmp/services-scroll-r2-standards-X9vBBd/`、`/tmp/connect-hub-combined-spec-r2-4yYJHD/`。
Standards 新探针复用搜索前的筛选栏坐标，实际点击在滑块起点上方，连续三次失败后已停止该路径，未记为通过。
根任务给出明确修正方案：每阶段重新读取当前正面积的搜索、筛选及底部状态区坐标，再定位滑块起点。
替代探针单次通过；搜索、已启用两场景都实际拖到底并核验指定 `PointID/ID` 的启停结果，固定控件不移动，
取消编辑和网关切换均不改变用户资料格式或网站数据。该失败属于测试坐标假设错误，没有确认新的生产缺陷。
Spec 同时发现搜索会保留原滚动位置；用 `499c091` 的原布局覆盖对照，行为一致（独立测试 1.638 秒），
向上滚动可访问匹配网站，属于既有行为，本次未扩大修正范围。

R3 复用上述两轮探针，没有新增测试假设。Standards 确认相对正确菜单基线 `804be31`，
生产差异只有网站菜单标签由「⋯」改为空及服务滚动内容列右边距；稳定身份键、文本省略、原菜单、两区四筛选保留。
Spec 独立核对最终包的源码与内核提交、锁文件摘要、manifest 六项哈希、`SHA256SUMS` 全部 45 项，均一致；
manifest 中仅 `.unipi/` 工具状态标脏，`development: true` 如实保留。

最终实现提交 `995737b`、正式测试修正 `662c971`。主模块全量通过（desktop 17.355 秒、vpn 37.511 秒、真实 worker e2e 1.910 秒）；
内核全量、build/vet、Windows amd64 和 macOS arm64 全模块交叉编译通过。
完整 desktop race 77.204 秒、workeripc race 1.017 秒、vpn race 51.991 秒通过；
gofmt、协议单源检查、官方构建门禁、视图截图生成通过。

Linux 候选由官方脚本构建，目录 `build/connect-hub-linux-amd64-20261201-scroll-662c971/`。
使用隔离资料和运行目录，实际简单／完整模式在 0.42 / 0.21 秒映射 880×600 原生窗口，均通过窗口关闭正常退出 0。
`SHA256SUMS`、manifest 组件哈希与归档逐文件核对通过。
归档 SHA-256：`5138e7c5bd8d1a29c76e5fad224fc7df0544e36cec69f47d8a3f534021870d48`。
manifest 记录源码 `662c971`、内核锁 `ad9e76b9f8088b11e763e2bbdf192f5446cec9f0`、`development: true`，
这是本地测试包；旧包保留，不混用组件。

本次修改文件：`internal/desktop/catalog_view.go`、`internal/desktop/library_sites.go`、
`internal/desktop/services_parity_test.go`、新增 `internal/desktop/services_scroll_test.go`、`README.md`、
`docs/LINUX-QUICKSTART.md`、`docs/WINDOWS-QUICKSTART.md`、`docs/MACOS-QUICKSTART.md` 及本文件。
参考布局与菜单模式来自 `internal/desktop/dashboard_simple.go`、`internal/desktop/localapps.go`、
MyGo v0.7.3 `ui/widgets.go`；核对了 `internal/desktop/apps_view.go`、`internal/desktop/catalog_actions.go`、
`internal/library/model.go`、`internal/library/store.go`、`scripts/package-linux.sh`、`packaging/build-inputs.json`、
Android `ui/HubScreen.kt` 和 `ui/ServicesPage.kt`。Android 与资料 schema 未修改。

状态：**本次箭头与滚动条回归修复已完成，三轮综合审查、要求的自动化测试和最终 Linux 包实际窗口启动／正常关闭验收均通过**。
页面交互由生产视图事件及像素测试验证；原生页面鼠标操作、真实网关链路与其他平台实机验收仍沿用此前待验边界。
