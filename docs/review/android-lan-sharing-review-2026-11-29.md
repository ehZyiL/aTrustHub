# Android 局域网分享：第三轮审查（2026-11-29）

代码基线：本轮联调后的工作树（分享主机 + 接收端 v1/v2/发现）。审查给出 12 项（P1×3、P2×9），
覆盖规范与可靠性、设计符合性、方案符合性（Spec）与规范（Standards）。本文逐项给出判断与处理，
处理完成后在“状态”列回填证据。

## 一、判断与处理

| # | 等级 | 结论 | 理由 | 状态 |
|---|---|---|---|---|
| A1 | P2 | **修复** | `syncDiscovery` 的“读取运行快照 → 发布”与 `SetDiscovery(false)`/`Disable` 的“抑制 + 撤销”没有共同顺序，迟到的同步会把已撤销的公告重新登记。用同一把锁把“判定 + 发布”与“关闭 + 撤销”串行化，并在锁内复核抑制标记 | 已修复 |
| A2 | P2 | **修复** | `FileSecrets.Set/Delete` 先改内存再写盘，写盘失败不回滚；重试时条目已不在内存，直接返回成功而磁盘仍保留秘密。改为写盘失败回滚内存并返回错误 | 已修复 |
| B1 | P2 | **修复** | `RelayDiscovery.Start` 只拒绝终止性 `Close`，期间发生的 `Stop` 不会被识别；启动完成后仍会登记浏览器。改用“代次”校验：`Stop` 递增代次，迟到的启动发现代次已变就关闭 | 已修复 |
| B2 | P2 | **修复** | 已批准、尚未“完成并添加”的配对可被第二次 `Start` 覆盖，旧连接不关闭。改为 `pending`/`approved` 都拒绝新开始，必须先完成或取消 | 已修复 |
| B3 | P2 | **修复** | 公开名称在配对入口按 80 字节限制，而 `lanname` 允许 40 字符/160 字节；27 个汉字的合法名称被拒。统一走 `lanname.Valid`，上限 160 字节 | 已修复 |
| B4 | P2 | **修复** | 分享页“修改公开名称”固定调用 `shareDiscovery(true, …)`，会把用户关闭的发现重新打开。改为传当前开关状态 | 已修复 |
| C1 | P2 | **修复** | `androidShareReuse` 用前缀匹配放行了整个 `internal/relay` 子树（未列出的新子包也会进 app-core），违反 T01 的最小边界。改为**逐包精确匹配**，并补反例测试 | 已修复 |
| C2 | P2 | **修复** | 关闭 A 删除失败后开启 B、关闭 B 成功会清空 `dropPending`，A 的两个秘密永久残留且无提示。改为在待删除未完成时**拒绝重新启用**，并保留重试入口 | 已修复 |
| D1 | P1 | **已修复（本轮补回归测试）** | 当前 `saveRelaySnapshot` 已按桌面语义处理 `Incomplete`（`SeedRelayKnownIncomplete`）、写 `HistoryInitialized` 并清除 v2 的 `pairingUnconfirmed`；审查所依据的应是上一版。补“缓存丢失 → 空快照 → 重启仍保持历史门”的回归测试 | 已修复 |
| D2 | P1 | **修复** | `Finish` 先 `Ack` 再返回凭据，Kotlin 之后才写密钥库；保存失败时主机已授权、客户端无法重试。改为 `Finish` 只取凭据（不 Ack），宿主保存成功后再 `relay.pair.ack`；失败保留 approved 状态可重试 | 已修复 |
| D3 | P1 | **修复** | LAN 变化时先推进代次再执行可被取消的暂停；暂停被取消后重复快照因“无变化”不再处理，旧实例继续服务。改为用**游离上下文**执行暂停、失败则 `Suspend` 兜底并保留待处理标记，下一次快照继续尝试；宿主侧上报失败（非 stale）按方案走终止/回收 | 已修复 |
| D4 | P2 | **修复** | 组播锁只按主机分享状态获取，接收端浏览时不持锁。把 `relay.discovery.browsing` 纳入持锁条件 | 已修复 |

**结论：12 项中 11 项需要修复，1 项（D1）在当前代码里已修复，只需补回归测试证明。没有可以直接忽视的项。**

## 二、修复证据（按项）

- **A1**（已修复）：`ShareHost.discoveryMu` 串行化“判定+发布”与“关闭+撤销”，`SetDiscovery(false)`/`Disable` 在同一把锁内完成抑制与撤销；测试覆盖抑制归属与新实例解除
- **A2**（已修复）：`FileSecrets.Set/Delete` 写盘失败回滚内存并返回错误；`TestFileSecretsRollBackAFailedWrite`（只读目录）验证重试仍报错、磁盘仍保留、恢复可写后删除真正生效
- **B1**（已修复）：`RelayDiscovery` 增加 `epoch`，`Stop` 递增，迟到的启动发现代次不符即关闭；`TestRelayDiscoveryDropsAStartThatFinishedAfterStop`（阻塞 backend）验证 browsing 不复活且迟到浏览器被关闭
- **B2**（已修复）：`RelayPairing.Start` 拒绝 `pending` 与 `approved`；`TestRelayPairingRefusesASecondStartWhileApproved`
- **B3**（已修复）：配对名称统一走 `lanname.Valid`（40 字符/160 字节），Kotlin 与 IPC 上限同步为 160 字节；`TestRelayPairingAcceptsALannameSizedAlias`（27 个汉字通过、41 字符拒绝）
- **B4**（已修复）：“修改公开名称”改为传当前 `discoveryEnabled`，不再强制打开发现
- **C1**（已修复）：`androidShareReuse` 改为逐包精确匹配；`scripts/buildtool` 测试新增 `relay/unreviewed`、`relay/discovery/unreviewed` 反例，`relay/discovery/contract` 显式列入
- **C2**（已修复）：`Controller.Enable` 在 `dropPending` 时拒绝新启用并提示先重试删除；`TestDisableReportsFailedSecretDeletion` 增加该断言
- **D1**（已修复（补回归））：当前 `saveRelaySnapshot` 已 seed `Incomplete`、写 `HistoryInitialized`、清 `pairingUnconfirmed`；`TestRelaySnapshotKeepsTheGateWhenTheCacheWasLost` 复现“丢失缓存→空快照→重启”，验证 `RelayAutoConnectBlocked` 与 `incomplete` 均保持
- **D2**（已修复）：`Finish` 只返回凭据不 Ack；Kotlin 先保存节点与密钥再 `relay.pair.ack`；保存失败保留 approved 可重试；`TestRelayPairingRefusesASecondStartWhileApproved` 同时验证 Finish/Ack 的前置条件
- **D3**（已修复）：LAN 变化用 10 秒游离上下文执行暂停，失败回退 `Suspend` 并保留 `pausePending` 在下一次快照重试；宿主侧 `share.candidates` 非 stale 失败改为 `fail()` 终止旧 core；`TestShareHostLANChangeStopsEvenWhenTheCallerIsCancelled` 覆盖取消场景
- **D4**（已修复）：组播锁条件抽成 `multicastWanted(share, browsing)`，包含 `relay.discovery.browsing`；`ShareStatusTest.theMulticastLockFollowsPublishingAndBrowsing` 覆盖发布/浏览/暂停/关闭四种输入

**结论：12 项全部处理完毕（11 项修复、1 项确认已修复并补回归），无“可忽视”项。**

门禁：`go build/vet`、全量 Go 测试、`gofmt`、`protogen -check`、Android JVM 单测、lint、两个 APK 与收据、脚本单测均在修复后重跑通过。

## 三、修复后的验证

| 门禁 | 结果 |
|---|---|
| `go build ./...` / `go vet ./...` | 通过 |
| `GOWORK=off go test ./...` | **38 个包通过，0 失败** |
| `gofmt -l`（排除 third_party）与 `protogen -check` | 干净 / 已是最新 |
| Android JVM 单测 | **90/90**（新增 store 回滚、浏览代次、配对拒绝、名称规则、组播条件、历史门、诊断文案/聚合回归） |
| `android.sh test --variant all --development` | lintDebug/lintRelease、debug + unsigned release APK 与收据通过 |
| 脚本单测 | 15/15 |
| 设备回归（最终构建） | 默认 3 类 **31/31**；分享/网络类 **4 通过 + 1 跳过**（跳过项需另一台主机在分享） |

修复过程中额外发现并修掉的一处回归：`Candidates` 曾对“分享尚未启用时的首次 LAN 快照”误置 `lanInvalidated`，已改为只在确实需要停止实例时置位；设备用例复测通过。

## 四、本轮优化（审查后）

按审查的 Standards 轴清掉了下面几处，行为不变：

| 项 | 处理 |
|---|---|
| 遗留探针文件 `.lanbrowse/main.go` | 删除（提交前不应留在工作树） |
| `RelayPairing.closing` 死字段 | 删除；`Close` 直接 `Cancel` |
| `ShareHost.Candidates(ctx, …)` 忽略 ctx | 去掉该参数，避免让人误以为取消会被响应；暂停本来就跑在独立预算上 |
| `store.ShareSecretKey` 过宽 | 改用 `model.ValidShareID`（16 字节 base64url），测试改用真实分享 ID 并补短 ID 反例 |
| `controlCommand` 10 个位置参数 | 收进 `controlDeps` 结构体，函数体用解构保留原变量名；加组件不再改所有调用点 |
| 浏览代次测试依赖 `time.Sleep(20ms)` | 改为 fake backend 的 `entered` 通道，慢机器不再抖动 |

Spec 轴记录、暂不改变实现的两处（已写入设计边界）：

- **§9 “绑定 Android 已确认的物理出口”**：接收端复用默认 dialer，依赖 VpnService 对自身 UID 的排除（§6 的出口模型），代码注释已写明；若将来要求“显式绑定 Network”，需要新增 dialer 注入，不影响现有行为。
- **§11 T04/T06 “十轮启停”**：目前是控制器/Go 单测层的十轮 enable/pause/resume/disable；真实监听器的十轮启停在设备上仍待执行（T09 矩阵项）。

优化后门禁：`go build/vet`、38 个包测试、`gofmt`、`protogen`、Android JVM 90/90、lint、两种 APK 与收据、脚本单测与设备回归（31/31 + 4/5）全部重跑通过。

