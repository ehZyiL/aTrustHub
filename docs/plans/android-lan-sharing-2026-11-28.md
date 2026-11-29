# Android 局域网分享设计与任务划分（第 3 版）

日期：2026-11-28，修订：2026-11-29。代码核对基线：`8454dc1`。
状态（2026-11-29 更新）：设计 + **T01–T11 的代码全部实施**（主机侧 T01–T08、接收端 T10 的 v1 导入 +
发现浏览 + v2 配对、T11 复用映射 DNS 与严格拨号）。真机已验证：主机监听与 v1 口令跨设备业务链路、
mDNS 发现、Linux 桌面 v2 配对、**Windows 主机 → Android 接收端业务**、接收端历史/凭据作用域/TUN 资源、
覆盖升级一致性、锁屏与 Doze。**T09/L5 发布矩阵（Android 10/16、4/16 KiB、外部签名、干净来源）、
Android → Windows 接收端与域名映射 DNS 样例仍未执行**，属测试项而非功能缺口。实施落点、门禁与
待实机清单见 [review/android-lan-sharing-2026-11-29.md](../review/android-lan-sharing-2026-11-29.md)。
下文的阶段通过标准仍按"实机结果"判定，不能因代码已接线或本地测试通过而记 L0–L5 完成。
前置工作见 [Android 易用性与设备验证](android-usability-2026-11-28.md)。

> 阅读提示：本文保留设计时的"当前代码事实"（基于 `8454dc1`）。首批实现后，以下条目已变化：
> `validateMobileConfig` 已放开 `LANShare.Enabled` 与 `lan_relay` 接收端节点、`forbiddenAndroidDependency`
> 已对 `./cmd/app-core` 逐包放开进程内 relay 包、Android store 已使用分享专用 FileSecrets、
> Kotlin 已有 `SharePage`/`LanMonitor`/`share.*` IPC。以[实施记录](../review/android-lan-sharing-2026-11-29.md)为准。

目标：手机把一个已经登录的网关分享给同一局域网中的 Connect Hub 设备。首批范围收窄为**手机作主机、Windows 作接收端**；手机作接收端与热点转发另行交付。

第 3 版保留 **app-core 进程内复用**、**v1 口令先打通 Windows** 的范围，修正五项审查发现：启动恢复策略、LAN 变化撤销、接收端映射 DNS、发现设置 IPC、文件秘密存储与验收的一致性。补入 Android 依赖门禁、发现后端的设备验证和第十一节的任务、依赖及完成条件。

## 一、本次代码核对结论

以下区分现有组件事实与 Android 需要补上的接线。

| 核对项 | 当前代码事实 | 处理 |
|---|---|---|
| “已配对设备可重命名” | `internal/relay/pairing_state.go:162-246` 只有 `list/create/cancel/approve/reject/revoke/revoke-all`，**没有 rename** | 从首批删除；如要保留，单列为新增功能（store 原子重写 + UI） |
| “最多批准 5 台” | `InviteCapacity=5` 是**单次邀请**容量；设备总量 `MaxPairedDevices=128`（`contract/pairing.go:12,15`） | 写清两个上限 |
| 未提及 | 存在 `revoke-all`（`pairing_state.go:240`） | 补进“撤销全部设备”，并保留其“旧 v1 口令仍有效”的提示语义 |
| Android 配置限制 | `internal/androidcore/control.go:496` 拒绝 `Settings.LANShare.Enabled`，`:504` 拒绝 `lan_relay` 点 | L0 最小装配放开主机分享设置，L1 补齐配置同步；接收端类型校验到 L4 再放开 |
| 未提及证书有效期 | `contract/protocol.go:42` `CertificateLifetime = 365 * 24h`；证书绑定监听地址（`controller.go:776-786`），地址变化要求关闭后重新开启 | 单列验收项：DHCP 换地址后必须重新分发口令 |
| “`internal/relay/process/` 含 TLS LAN 监听” | TLS 监听在 `internal/relay/listener.go` + `server.go:190`（`net.ListenConfig.Listen("tcp4", addr:port)`）；`process/` 只是可选进程边界 | 归类修正，不影响结论 |
| “与 Windows 一样，重启不恢复监听” | `controller.go:319` 的 `Restore` 恢复 Enabled 意图；`desktop/lanshare.go:81` 启动时调用它 | Android 新 core 启动先转暂停态，再允许用户手动恢复，见第四节 |
| “网络 epoch 变化已由 Source 与 reconcile 处理” | `relay_share.go:320` 的 Changes/Done 对应资源/会话；`controller.go:610` 不监视 LAN 候选 | 新增持续 LAN 观察与失效处理，见第六节 |
| “relay 接收端缺少映射 DNS” | `557e0ae` 已增加 `adapter/capture.go:62` 的客户端映射，并解除桌面接管与 LocalAppConnection 的 relay 排除 | L4 复用现有映射；不再要求 B1/B2 协议方案 |
| “交叉编译通过即可进入 Android 装配” | `scripts/buildtool/android.go:148` 当前只允许 `relay/contract`，其他 relay 包被 Android 依赖审计拒绝 | L0 先明确移动复用的依赖边界与门禁契约；保留实际入口审计 |

Android 现有 Store 使用内存秘密后端，不能直接承接持久分享身份，见第五节。

第 2 版曾记录以下普通 Go 包交叉编译成功；本次没有重跑这条历史命令：

```
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./internal/relay/... ./internal/vpn/... ./internal/store/... ./cmd/app-relay
→ 当时记录 exit 0
```

该命令同时指定多个包，没有给出可供 `file` 检查的输出路径，不能据此证明 APK 内原生产物、安装后执行或 mDNS 可用。L0 仍须经 `android-core` 构建入口审计实际 app-core 依赖、生成收据并安装验证；普通包交叉编译不能替代这些门禁，也不代表 Android 需要分发 `cmd/app-relay`。

## 二、架构决策：进程内复用，不新增原生产物

桌面 relay sidecar 提供与 UI/core 的生命周期和故障隔离；Android 已有 Kotlin UI ↔ `app-core` 进程边界，但它没有隔离 app-core 内的 VPN 与 relay。再加 sidecar 会增加第 4 个 PIE 产物、buildtool profile、版本握手、loopback broker、摘要回执及安装/退出验收。`relay.NewController` 的默认工厂则可直接进程内 `StartServer`（`controller.go:76-84`）。首批选择这一已有实现，接受下述共享进程的代价。

因此：

```mermaid
flowchart LR
    UI[Compose 页面] -->|coreipc: share.*| Core[app-core]
    Core --> Mgr[vpn.Manager 已有会话]
    Core --> Ctl[relay.Controller 进程内]
    Ctl -->|relay.Source| Mgr
    Ctl --> Srv[relay.Server: TLS 监听 + 配对 + CONNECT]
    Srv --> LAN[选定 LAN 地址]
    LAN --> Peer[已配对 / 持口令的 Connect Hub]
```

- 不调用 `SetServerFactory`，relay 跑在 `app-core` 内；接口保留，将来若需要崩溃隔离再接入。
- `cmd/app-relay`、`relay/process/`、broker、版本握手在 Android 侧**一律不使用**，也不构建。
- 复用面：`relay.Controller`（含 Enabled/Running 分离、停止预算、`cleanup_pending`、`Suspend`/`PauseSharing`）、`relay.Server`（TLS + 限流 + CONNECT + DNS）、`relay/pairing_state.go`+`pairing_wire.go`（OPAQUE/Ed25519 v2）、`relay/adapter.SourceAdapter`、`vpn.RelayShareSource`、`store.RelayShareStore`、`store/relay_devices.go`、`store/relay_known.go`、`relay/discovery`。
- 目前 `scripts/buildtool/android.go:148` 的依赖边界尚不允许上述 relay 实现进入 Android。L0 必须先审计真实入口依赖并确定最小移动复用边界；任何允许范围变更都属于架构契约变更，要配套正反例测试，不能为让构建通过直接删掉 relay 或桌面运行时拒绝规则。桌面 UI、提权组件、sidecar 与平台防火墙继续不得进入 Android 产物。

进程内 relay 的未恢复 panic 或进程级故障可能终止 VPN 会话；普通 listener 返回错误不等于进程崩溃。已有 [P5 测量](p5-relay-process-2026-11-27.md)记录 sidecar 多约 51 MiB 私有内存、吞吐 461→115 MiB/s、P95 延迟 0.56→1.07 ms，均为本机合成回显，不能外推手机或真实 VPN。L0–L3 测实际内存与故障恢复；出现隔离需求再评估 `SetServerFactory`，届时仍需单独完成 Android sidecar 的打包和生命周期设计。

## 三、与 Windows 的功能对照（修正版）

| 能力 | Windows 实现 | Android 做法 |
|---|---|---|
| 单网关整点分享 | `desktop/lanshare.go` | 复用 `relay.EnableOptions`/`View`，Compose 重写页面 |
| 运行状态机 | `relay/controller.go` `off/waiting/starting/running/blocked/stopping/cleanup_pending` + `View.Paused` | 复用；另加 Android 启动与 LAN 失效策略 |
| 暂停 / 关闭 | `PauseSharing` 保身份、保设备授权；`Disable` 清 `ShareID`+Fingerprint+尝试删秘密 | 复用领域语义；补存储删除失败反馈，见第四、五节 |
| 邀请与设备管理 | `pairing_state.go`：8 位、5 分钟、单邀请 5 台、总量 128、`revoke`/`revoke-all` | 原样复用；**不做重命名** |
| v1 分享口令 | `controller.ShareCode()` 生成含 token 的口令；Windows 接收端粘贴导入 | L0/L1 首条互通路径；L2/L3 增加发现配对 |
| 发现 | `relay/discovery`（自研 mDNS：PTR/SRV/TXT/A、cache-flush、TTL-0 goodbye、TXT 分片拼接） | 复用协议实现；补锁、权限、socket 平台验证；不并存第二套 mDNS |
| DNS-SD 能力位 | `names.go:69` TXT 带 `pair=opaque-ed25519-v2` | 发布时必须带上，否则 Windows 不会显示“配对” |
| 严格转发 | `vpn/relay_share.go` 拒绝 direct/未知/他网关 | 原样复用 |
| 设备表持久化 | `store/relay_devices.go`，原子替换，写失败不得报批准成功 | 原样复用（store 目录在 app 私有空间，可用） |
| 秘密持久化 | `store.RelayShareStore` → `Store.sec`（桌面 keychain / 文件） | **Android 现状不可用**，见第五节 |
| 防火墙 | `relay/firewall` Windows 专用 | 不移植 |
| 系统代理 / UAC / 桌面助手 | — | 不移植 |
| 入口诊断 | `relay.Diagnose` + `FormatReport` + 防火墙规则检查 | 复用 `Diagnose`；无防火墙步骤 |
| 客户端展示 | 去掉分项资源、只显示整点 | 同 |

## 四、使用流程（含 Pause / Disable 区分）

### 手机作为主机

1. 在线连接卡的“更多”（`ConnectionCard.kt:52` 已有菜单）和内网服务页提供“分享此连接”，默认选中当前网关，禁止选择 `lan_relay` 点（`openLANShare` 同款规则）。
2. 选择实际 LAN 地址；候选由系统给出（见第六节），只有一项时预选。端口、发现名称放高级设置。
3. 暂停、恢复、关闭三个动作分别暴露，领域操作沿用控制器：
   - **暂停分享** = `PauseSharing`：停监听、删临时邀请码、**保留设备授权与分享身份**，重启后仍是暂停态，点“恢复”即回到原地址/端口。
   - **恢复分享** = 检查当前 LAN 选择与身份后调用 `ResumeSharing`；原地址已变化时拒绝恢复，提示关闭后重新开启。
   - **关闭分享并删除身份** = `Disable`：清 `ShareID`、指纹、token，所有 v1 口令与已配对设备一并失效；需二次确认，并说明“下次分享要重新分发口令”。
4. “邀请设备”临时展示 8 位码与倒计时（PIN 只存在于创建响应与页面内存，`PairView.PIN` 带 `omitempty`，不进通知/日志/快照/Bundle）。二维码后续再做。
5. 运行页显示实际地址、端口、活跃客户端数（`View.Clients`）、证书到期日（`View.CertExpiry`）；发现名称可就地修改（`SetDiscovery`）。
6. 分享默认关闭；打开页面不启动监听；只有未暂停且真实运行的实例才显示“正在分享”。口令仍通过 `ShareCode()` 获取，以其服务实例检查为准，不能只根据 Enabled 或保存的配置生成口令。

### 启动与恢复策略（Android 新增接线）

现有 Windows 在 `desktop/lanshare.go:81` 调用 `Restore`，会恢复 Enabled=true 且未暂停的分享。`controller.go:52` 的 `restoreSuppressed` 只存在于当前实例，不能表达“所有新进程都不自动监听”。Android 首批明确采用以下更保守的策略：

| 触发条件 | 计划行为 |
|---|---|
| 首次启用 | 用户显式选择网关/LAN 后启用，身份、启用意图与实际绑定地址/端口保存成功后才提供口令；Running 只表示运行态，不落盘 |
| 新 core：首次启动、正常退出后启动、进程崩溃恢复、Service 重建、手机重启、underlay 变化后的 core 重建 | 在任何 Restore/后台 reconcile 启动前，将已有 Enabled 分享转为 Paused=true 并保存；保留 ShareID、证书、token 与设备表，等待用户点击恢复 |
| Activity 重建、页面重开，core 仍存活 | 只读取快照，不更改分享意图，不启动新监听 |
| 同一 core 内 VPN 会话断开，选定 LAN 身份与代次不变 | 复用 Source.Done → waiting；重新取得 Source 后允许自动恢复 |
| 选定 LAN 消失、地址/网卡/网络 handle 或代次变化 | 按第六节先使旧实例失效，转暂停/待处理；不得透明迁移 |

启动转暂停的写入失败时必须保留监听禁用状态并报告持久化错误，不能随后调用 Restore。此策略由 Android 装配层与宿主协调器接入，不改变桌面默认恢复。`share.resume`/`share.retry` 都须检查当前 runID、LAN 快照和启动策略，不能用通用 Retry 绕开人工恢复。网关恢复与 core 重建的边界分别测试。

### Windows 作为接收端（首批验收路径）

现有 Windows 客户端只有两条入口，必须按其事实设计：

- **粘贴 v1 分享口令**（`desktop/import_relay.go`，含解析→预览→指纹校验→去重→保存秘密→连接）；
- **发现列表点“加入”**（`lan_discovery_view.go:270-278`），仅当 TXT 带 `pair=` 时进入 v2 配对页。

桌面产品 UI 的 `PairTarget` 构造位于 `pairing_view.go:263`，其 `Host/Port/ShareID` 来自发现候选（`d.pinned`）；测试中另有构造。**Windows 没有“手工输入地址 + 邀请码”的 UI 入口**。所以：

- L0/L1 互通路径 = 手机展示 v1 口令 → Windows 粘贴导入。Windows 入口已存在，Android 主机已在 T04 接线（实机以 Linux 客户端验证，见[实施记录](../review/android-lan-sharing-2026-11-29.md) §六点一）；Windows 实机端到端仍待补。
- 手工地址配对只在“Android 作接收端”一侧成立（自己写 UI），不能作为 Windows 接收端的验收条件。
- v1 口令是**长效 bearer token**（`controller.ShareCode()` 里 `Token: c.token`）：拿到即可全量访问、不能按设备撤销。这是 Windows 现有产品行为，不是新引入的风险，但 Android 侧要：只在 `Running` 时显示、只允许显式点击复制、明确写“等同授权，请通过可信渠道发送”、不进通知。v2 配对上线后把 v1 归为兼容路径。

## 五、秘密持久化：首批采用应用私有文件

`RelayShareStore` 依赖 `store.Store` 的 `GetSecret/SetSecret/DeleteSecret`，桌面接的是 keychain 或 `NewFileSecrets`。Android 的 `app-core` 走的是 `store.Open(dir, store.NewMemorySecrets())`（`androidcore/control.go:61`）：秘密**只在内存**。Kotlin 侧的 `MemoryHost` 只实现 `secret.get`（`MemoryHost.kt:232`），没有写入操作，写入是 `updateCredentials` 内部行为。

直接复用内存后端会使 Go 秘密在 core 退出时丢失；后续恢复在 `loadIdentity` 处进入 `blocked/identity`，需要重建身份。因此“重启身份保留”必须先补持久化。

首批 L0–L3 固定采用原 A 方案，统一“持久身份”验收，不承诺应用层密文：

- `store.NewFileSecrets(dir)` 只承接分享证书私钥与 token，落在 `noBackupFilesDir` 下的分享专用子目录，文件 0600。`internal/store/store.go:383` 实际保存明文 JSON，应用沙箱和系统存储保护不能写成 Keystore 加密。现有 `CoreController.kt:58` 已把 app-core 数据目录放在 noBackupFilesDir，实施时仍需验证最终路径、权限与备份排除。
- 为分享配置受限的秘密后端，只允许合法 ShareID 的 `IdentitySecretKey`/`ShareTokenKey`；网关密码、TOTP 和认证会话继续走 `MemoryHost`/`SecretVault`，不得因改用文件后端而改变已有凭据保存策略。
- 写入失败不得报告启用成功（`ensureIdentityLocked` 已上抛 SetSecret 错误）。还要覆盖文件损坏、重启读回、关闭后删除失败；`dropSecretsLocked` 当前忽略删除错误，Android 的“删除身份完成”回执需要补错误处理和重试，不能声称所有清理已经成功。
- 后续若要求应用层密文，再单独接入 share scope 的 Keystore 存取；现有 SessionKey 不适用于分享身份。届时必须设计明文迁移、加密写后读回、失败回滚与旧副本清理，并保持 ShareID/证书/token 不变。首批没有这项迁移，不把它隐含在 L3。

设备表（`store/relay_devices.go`）保存设备公钥授权，走文件且不依赖秘密后端；复用原子替换与失败反馈。主机首批没有接收端设备私钥；L4 接收端凭据存取须另按其作用域接线。

## 六、网络与监听

现有 `NetworkProvider` 只有 `LANCandidates()`（`internal/relay/contract/controller.go:71`）；`reconcileTick` 运行态只检查 Source.Done/Server.Done（`controller.go:610`）。`RelayShareSource.Changes` 是资源变化，Done 是会话终止（`relay_share.go:320`），不能据此声称 LAN 网络变化已被覆盖。

计划补齐以下宿主适配：

1. Kotlin 持续观察 Wi-Fi/以太网、非 VPN 的 LAN 网络与 LinkProperties。候选必须携带网络 handle、网卡、IPv4/前缀及单调 LAN 代次，通过有界 `share.candidates` 上报完整快照，允许空列表表示 LAN 已丢失。限制数量、字段长度与 JSON 大小；Go 检查 RFC1918、非回环、候选归属及当前 runID/代次，启用/恢复前再次检查所选地址仍存在。私网地址本身不能证明是 Wi-Fi，不能把蜂窝 10/8 地址当作 LAN。
2. 现有 `UnderlayMonitor.kt:73` 观察供 VPN 使用的物理 Internet 网络，并不是所有可分享 LAN 的枚举器。VPN underlay 与选定 LAN 可能不同；LAN 观察必须覆盖后者，避免只在默认网络切换时更新。保留 underlay epoch 与 LAN 代次的区分。
3. LAN 地址、网卡、handle/代次变化时，先使旧代次失效并禁止新启用/拨号，再停止旧广播与 listener、撤销租约及关闭旧流，最后发布暂停/待处理状态。取消在途启动，丢弃迟到候选与发布完成回调；新网络不能继承旧实例。普通更新走有界 IPC，传递失败或 core 失联则由宿主现有终止/回收路径关闭旧 core，不能让 UI 已显示停止而旧进程继续监听。失效、清理截止时间和回执属于新增接线的测试要求。
4. `RecoveryCoordinator.kt:86` 已在 underlay 变化时 abort、关闭并重建 core；分享必须接入这一关闭顺序，并按第四节使新 core 保持暂停。LAN 单独变化但 underlay 未变时，也必须触发第 3 项。`Suspend`/`Wake` 本身不能当作禁止自动重启的闸门，暂停/失效状态须明确阻止 reconcile 恢复。
5. 监听复用 `ListenConfig.Listen("tcp4", JoinHostPort(addr, port))`，绑定具体地址，禁止通配。证书绑定地址，地址变化必须关闭并重新开启、重新分发口令；同 IP 但 handle/代次变化也要先撤销旧实例，经用户确认和重新验证后才恢复，不能把 IP 相同等同于同一可信网络。

现有 `HubVpnService.kt:157` 在排除模式显式排除本应用，在仅选择模式通过选择校验排除自身；`internal/androidcore/underlay.go:24` 要求 UID 排除已确认。首批沿用此出口模型，不增加进程全局网络绑定；目标是 app-core socket 绕过自身 TUN，是否满足真实设备上的 LAN 收发仍由 L0/L2 验证。

`RelayShareSource` 的 `ep.tunServed` 检查属于旧桌面全局 TUN 所有权（`relay_share.go:64`）；当前 Android 路径没有调用 `SetTunServed`。这与 UID 排除是两个不同条件。L0 必须实测同一会话同时处理 `DialCaptured` 与 LAN 的严格拨号，确认路由决策、资源撤销和关闭互不干扰。

## 七、协议、秘密与配对

- `coreipc` 保持 v1 与 64 KiB 消息 / 2 MiB 对象上限（`coreipc/protocol.go:16-23`），`workeripc` 保持 v7；新增操作名 `share.*`（合法字符集允许 `.`，`protocol.go:92`）。
- 控制器业务操作参考 `relay/client/share.go`；LAN 候选与代次是额外的 Android 宿主适配，不能称为既有方法的一一映射。分享状态并入 `snapshot.get`，不新增独立快照轮询。计划操作如下：

  | 操作 | 接线与约束 |
  |---|---|
  | `share.enable` / `share.pause` / `share.resume` / `share.disable` | 包装领域动作；校验当前 runID、网关与 LAN 代次；开启成功前持久化身份，关闭失败如实回报 |
  | `share.retry` | 按 failure code 重试；关闭持久化失败对应 `RetryPersistDisable`，不一律调用 Restore，不绕过启动/换网暂停 |
  | `share.code` | 只返回当前真实运行实例的口令；不写快照、通知或日志 |
  | `share.pair` | 有界 PairCommand；PIN 仅在创建响应出现，列表与批准响应不回传旧 PIN |
  | `share.discovery.update` | 包装 `SetDiscovery(enabled, name)`；名称规范沿用 lanname；成功后重新发布，失败保持可重试的状态 |
  | `share.candidates` | 宿主持续上报 LAN 完整快照与代次；空快照触发失效，旧 runID/代次不得覆盖当前状态 |

- 发现设置不能通过重复 `share.enable` 更新：`Enable` 在 Running/Starting 时直接返回。关闭发现时先取消当前发布再保存偏好；保存失败显示“当前已停止发布、偏好保存失败”，在本次运行禁止自动重发并提供重试，参考 `desktop/lan_discovery.go` 的处理。名称修改失败保留实际旧名称，不显示虚假成功。
- hello 能力位新增 `lan_share`；**Kotlin 侧按可选能力处理**（缺失则隐藏入口），不要把新能力加进 `CoreProcess.kt:129` 的 `containsAll` 必需集合，否则旧 core 直接 `incompatible`。
- `Settings.LANShare` 已在 `model.Config` 里（`model.go:422-424`），`CoreController.kt:292` 编辑接入点时复制完整配置 JSON。L0 装配即须放开 `validateMobileConfig` 对 `LANShare.Enabled` 的拒绝，否则保存分享后新 core 无法启动；其他桌面能力与 `lan_relay` 接收端限制仍保留。L1 补齐通用 `config.update` 的分享设置所有权，不能绕过 `share.*` 修改身份、开关或发现偏好；分享写入与配置 revision/快照同步，测试编辑接入点与分享操作并发时的冲突，不把落盘成功误报为运行态已更新。
- 口令/邀请码只走创建响应与临时页面内存；`View` 结构本身不带 token（已有约束）。
- 复用 v2 配对（OPAQUE + Ed25519 + TLS 指纹绑定 + 按 IP/全局限流），不加手机专用 PIN 或长期通用 token；设备键在 store，私钥类秘密按第五节方案。

## 八、发现

- 复用 `internal/relay/discovery` 的 TXT（`dv/pv/sid/name/pair=`）、SRV/PTR/A、cache-flush、TTL-0 goodbye、分片拼接、名称冲突和候选限制。协议编码与状态机已存在；Android socket 路径仍待实机。
- 由 Service 在“发布中 / 浏览中”持有 `MulticastLock`，停止/失败释放，并补所需 Manifest 权限审计，包括 `CHANGE_WIFI_MULTICAST_STATE`。仅有 `INTERNET` 声明不等于锁与广播生命周期已接线；不同时引入另一套 mDNS 协议实现。
- `discovery/mdns.go:416` 仍调用 `net.InterfaceByName`，然后 `net.ListenMulticastUDP`。Kotlin 提供候选并未替换这一原生查询。L2 要在真实应用 UID 下验证网卡查找、指定网卡收发、组播加入与锁释放；若失败，保持发现协议层，单独设计 Android socket 适配，不能把交叉编译成功记为发现可用。
- 只对仍有效的 Running 实例发布；`pair=` 与实际配对能力一致。停止/换网先撤销发布，链路尚在时尝试 goodbye；链路已断或进程已死亡时不能保证 goodbye 到达，接收端应按既有 TTL 过期，验收区分这两种情况。迟到发布必须立即回收，不得复活旧广播。
- L2 只发布；L4 加入页面才浏览，页面退出撤销。发现关闭、名称修改、保存失败与重试走第七节 IPC。
- 当前锁定 target/compile SDK 为 36（`packaging/build-inputs.json:7`），Manifest 尚无新增 LAN/组播权限接线。第 2 版关于 target 36/37 局域网权限的结论本轮未能重新取得官方页面验证；实施前核对目标系统与 target SDK 的权限矩阵，覆盖允许、拒绝、撤销与停止清理。权限验证和升级 SDK 是显式任务，不把未来版本规则写成当前保证。

## 九、Android 作为接收端（L4 后置，复用现有映射）

2026-11-29 的 `557e0ae` 已实现 relay 接收端的本地映射；第 2 版的 B1/B2 必选前置撤销。share wire 仍返回原始 DNS 应答，但接收端可以在本地改写，不需要由主机发布合成地址。

已存在的链路：

1. `internal/relay/adapter/capture.go:62` 的 `ExchangeMappedDNS` 调用普通 `ExchangeDNS`，验证应答后由 `capturealias.Mapping` 在平台分配的合成网段改写 A 记录，返回 DNSAliases。
2. `adapter/connector.go:219` 实现 `MappedDNSExchanger`；`vpn/localdial.go:100` 暴露 `connection.MappedDNS` 并沿用别名发布/确认边界。旧 `ErrRelayNotCapturable` 排除已删除。
3. `adapter/connector.go:236` 拨号前经 `dialTarget` 把合成地址还原为域名或授权 IP，再通过 relay 严格拨号；原始目标与 generation/资源撤销约束继续生效。
4. `desktop/resource_tun.go:97` 已允许 relay 网关进入接管；`vpn/relay_e2e_test.go:265` 覆盖映射应答、别名确认和按原始域名拨号。

Android 仍缺少以下接线，不能据上述公共代码宣称接收端已实现：

- 注册 `relay/adapter.NewConnector`，绑定 Android 已确认的物理出口；接入 SaveSnapshot 与启动时 RelayKnown 历史校验，持久化失败不得发布新授权。
- 放开 `validateMobileConfig` 对 `lan_relay` 点的限制；主机 LANShare.Enabled 限制已在 L0 处理，不重复列为 L4 工作。
- v1 导入与 v2 发现/配对 UI、临时认证状态、token/设备私钥存取及 scope 需要 Android 专属接线；仍禁止再分享 relay 点。
- 沿用 `androidcore/tun_controller.go:135` 与 `dns.go:71` 的映射 DNS 要求，实测多网关地址重叠、域名资源、旧 alias 失效、资源撤销与历史保护；不增加绕过映射的通路，也不为此修改 share 协议。

## 十、阶段与验收

| 阶段 | 范围 | 通过标准 |
|---|---|---|
| L0 可行性 | 移动依赖边界；进程内 Controller；启动暂停；持续 LAN 候选/失效；分享专用 FileSecrets；最小控制入口 | 经正式构建入口生成开发 APK；Android 主机 → Windows v1 授权 TCP；未授权/直连目标拒绝；TUN 并存；退出/换网撤销旧流；新 core 不自动监听，均待实机 |
| L1 主机分享 | 完整 share IPC、配置所有权、启用/暂停/恢复/关闭与 Compose 页面 | v1 实机端到端；十轮启停资源回收；身份/设备表读回；启动、存储失败、迟到命令和配置并发回归 |
| L2 发现发布 | 复用协议；MulticastLock/权限/socket 适配验证；发现设置 IPC | Windows 可发现且能力位正确；名称修改与冲突；正常停止 goodbye、异常断网 TTL；锁与任务释放；非 Running 不发布，均待实机 |
| L3 配对与设备管理 | v2 邀请、核对、批准、逐台/全部撤销；文件身份与公钥表持久化 | 错误 PIN/到期/限流/取消；写失败不批准；撤销对应流；暂停保授权、关闭清身份与删除失败反馈；Windows 实机配对 |
| L4 Android 接收端 | 后置：connector、导入/配对、凭据/历史、现有客户端映射与 Android TUN 接线 | Windows→Android、Android→Android；应用范围；重叠网段与域名；旧 alias/授权撤销后无直连泄漏；禁止再分享，待实机 |
| L5 交付 | 对已选交付范围做升级/签名、兼容、故障与资源验证 | Android 10/14/16、4 KiB/16 KiB、锁屏/Doze、升级与故障矩阵逐项记录；失败/跳过不能计为通过 |

首批功能范围 L0–L3（手机分享给 Windows，口令 + 发现 + 配对），发布仍须通过对应 L5 门禁；L4 单独立项并在完成后另做接收端交付验收。阶段通过必须附测试命令、代码基线、开发/发布收据属性及实机结果；公共 Go 测试通过不等于 Android/Windows 互通通过。

## 十一、任务划分与依赖

以下任务均为**待实施**。每项是可独立审查的提交单元；存在同文件接线时按依赖顺序推进。任务中的路径是拟修改范围，最终以实际依赖和现有风格为准，不为任务拆分预造抽象层。

| 任务 | 阶段 / 依赖 | 实施范围与产物 | 完成条件 |
|---|---|---|---|
| T01 移动依赖边界 | L0 / 无 | 审计 `cmd/app-core`、`internal/relay`/`adapter`/`discovery` 的真实依赖；确定最小复用边界。涉及 `scripts/buildtool/android.go` 的契约变更须说明允许理由并保留拒绝项 | 设计明确允许/拒绝包；正反例测试证明桌面 UI、sidecar、提权/平台实现仍被拒绝；集成后的 android-core 实际入口审计须在 T04 再通过 |
| T02 分享身份存储 | L0 / T01 | `internal/androidcore` 装配、`internal/store` 适配；分享专用目录与受限秘密后端，启动转暂停所需持久化，删除失败反馈 | 重启读回身份相同；文件损坏/写失败不启动；权限与目录正确；关闭失败可重试；网关凭据保存路径不变 |
| T03 LAN 观察与代次 | L0 / T01 | `android/.../network`、`core`、`recovery`、`vpn/HubVpnService.kt`；Go NetworkProvider/候选校验；持续快照和失效通知 | Wi-Fi/以太网筛选，蜂窝/VPN/通配拒绝；空候选、同 IP 换 handle、旧 runID/代次拒绝；网络回调与 IPC 失败路径有测试 |
| T04 主机最小闭环 | L0 / T02、T03 | `internal/androidcore/control.go` 装配 Controller/SourceAdapter，允许主机分享配置；最小 enable/pause/resume/disable/code 开发验证入口，关闭次序与新 core 暂停 | android-core 门禁/开发 APK；手动 v1 Windows TCP；TUN 并存；换网/进程退出回收；每次 core 重建需手动恢复。实机证据缺失则 L0 不通过 |
| T05 完整 IPC 与配置 | L1 / T04 | `internal/androidcore`、`CoreProcess.kt`、`CoreController.kt`、`CoreStatus.kt`；可选能力、统一快照、retry、pair、discovery.update；配置 revision/所有权 | 旧 core 缺能力时隐藏入口；命令取消与迟到结果不复活旧状态；编辑接入点不覆盖分享设置；快照无 token/PIN；失败回执有测试 |
| T06 主机页面 | L1 / T05 | `android/.../ui/ConnectionCard.kt`、连接/内网服务页及分享页面；临时口令展示与显式复制、关闭确认、错误重试 | UI 状态来自当前快照；旋转/重开不启动监听；暂停/恢复/关闭语义明确；口令不进 Bundle/通知；十轮启停与基本 VPN 回归 |
| T07 发现发布 | L2 / T05、T06 | `internal/relay/discovery` 平台边界、Android Service/Manifest、发现设置 UI；锁、权限、发布代次与失败重试 | 目标设备实际网卡查询/组播成功；Windows 发现与 pair 能力正确；名称更新、正常 goodbye/异常 TTL、换网迟到发布及锁释放全部验证 |
| T08 配对与设备管理 | L3 / T06、T07 | Android 邀请/请求核对/批准/拒绝/撤销 UI，复用 pairing 与 relay_devices，文件持久身份 | Windows 配对到业务流；PIN 到期/错误/并发限流；写失败不批准；单台与全部撤销终止对应流；明确 v1 口令不随设备撤销失效 |
| T09 主机交付验收 | L5 主机 / T04–T08 | 使用既有 Android 构建/设备脚本；补兼容、异常、资源、签名/升级矩阵，在现有阶段文档记录证据 | Android 10/14/16、4/16 KiB、锁屏/Doze、断网/崩溃/存储失败逐项有结果；干净来源/签名/升级验证与开发收据区分；缺项不得标发布通过 |
| T10 接收端核心与导入 | L4 后置 / 首批交付后立项 | `relay/adapter.NewConnector`、`androidcore/control.go`、Android 凭据/导入与发现配对页面；SaveSnapshot/RelayKnown 接线 | token/私钥与作用域可恢复；历史写失败拒绝新授权；仅到此时放开 lan_relay 类型；禁止再分享；不改 share wire |
| T11 接收端 TUN 与交付 | L4 + L5 接收端 / T10 | 复用 MappedDNS、alias 发布/确认和严格拨号；Android 应用范围与失效回归 | Windows→Android、Android→Android 实机；重叠地址/域名/旧 alias/资源撤销无泄漏；完成接收端兼容与资源验收 |

推进顺序：T01 → T02/T03 → T04 → T05 → T06 → T07 → T08 → T09。T02、T03 可在依赖契约确定后分别推进，T04 负责集成。T10/T11 不阻塞首批主机交付，不提前以放开接收端校验代替实现。

每项实施至少提交：变更文件、行为与失败语义、对应自动测试、需要的实机用例及结果。代码改动按仓库 `AGENTS.md` 跑 Go 构建/vet/单测、内核测试、workeripc/vpn race、gofmt 和协议检查；Android 改动另跑脚本单测与 `./scripts/android.sh test --variant all --development`。设备只走 `./scripts/android.sh device-test` 的备份路径；实网手动验收单独记录，不把有跳过或零通过的设备测试计入完成。

## 十二、明确不做 / 后续

- 不做：防火墙助手、系统代理、UAC、桌面 UIA、配对设备重命名、二维码（后续便利入口，沿用既有协议，不含网关密码或长效私钥）。
- 不做：`cmd/app-relay` 在 Android 侧的构建与分发；不做 relay sidecar（除非 L3 出现真实崩溃隔离需求）。
- 不做：常驻唤醒锁。先测锁屏/Doze/厂商后台策略，确有需要时限定生命周期并记录释放与耗电。
- 热点转发没有接线和验收依据，不能由 VpnService 或 local-only hotspot 的创建推断热点流量会经 VPN。UDP/IPv6 分享、公网中继、跨网段发现、资源子集另立方案。

## 十三、依据与验证边界

本次主要代码依据：

- 生命周期：`internal/relay/controller.go:52,179,319,610`、`internal/relay/pairing_controller.go`、`internal/desktop/lanshare.go:81`。
- 身份与配置：`internal/androidcore/control.go:61,496,504`、`internal/store/store.go:338,383`、`internal/store/relay_share.go`、`internal/store/relay_devices.go`。
- 网络与发现：`internal/relay/contract/controller.go:71`、`internal/vpn/relay_share.go:320`、`internal/relay/discovery/mdns.go:415`；Kotlin `network/UnderlayMonitor.kt:73`、`recovery/RecoveryCoordinator.kt:86`、`vpn/HubVpnService.kt:157`。
- 接收端映射：`internal/relay/adapter/capture.go:62`、`internal/relay/adapter/connector.go:219,236`、`internal/vpn/localdial.go:100`、`internal/desktop/resource_tun.go:97`、`internal/androidcore/tun_controller.go:135`。
- 构建/IPC：`scripts/buildtool/android.go:148`、`internal/coreipc/protocol.go:16`、`internal/workeripc/protocol.go:12`、Kotlin `core/CoreProcess.kt:129`。本节 Kotlin 路径均相对 `android/app/src/main/java/io/github/ehzyil/connecthub/`。

2026-11-29 审查时执行的 8 项既有 Go 测试通过：`TestEnableRestartRestore`、`TestRestoreWaitsForVPN`、`TestPairPauseRestartResumePreservesDevicesAndLegacyDisable`、`TestAddressChangeIsBlocked`、`TestRelayPointFeedsAppCapture`、`TestHeadlessLanRelayEndToEnd`、`TestCapturedMappingsKeepGatewayGenerationAndOriginalDomain`、`TestPrepareKeepsGatewayUnderscoreNamesWithoutBlockingCapture`。它们证明公共组件行为，不证明 Android 分享已接线。

同次临时 overlay 复现确认：清空 LAN 候选后执行 reconcileTick，既有分享仍为 Running 且可读取原口令。此结果证明第六节的适配尚需实现；临时探针没有提交为产品测试，正式失效行为测试由 T03/T04 补齐。

本次文档修订另完成现有代码回归：官方 `go1.27.4` 下主模块 build/vet/全量测试、内核全量测试、workeripc/vpn race、gofmt 与协议生成检查均通过；Android 脚本单测 15 项通过，`./scripts/android.sh test --variant all --development` 的本地单测、debug/release lint、测试 APK 与两种候选收据校验通过。文档链接、表格、任务编号及 `git diff --check` 通过。本轮未执行设备测试；开发构建结果不构成发布证据，也不代表 L0 已完成。

第 2 版曾记录通过 Context7 核对 Android Network、VpnService、局域网权限、Manifest、WifiManager 与 NSD 文档；本轮网页查询未取得可用结果，直接抓取也曾超时，因此不将该历史记录升级为当前平台验证。权限矩阵、原生网卡/组播限制、Android/Windows 实机互通、Doze 与厂商后台行为均待实机或官方文档复核。

本次只修订设计、任务划分及验证边界；L0–L5 没有因文档修订而完成，不新增 LAN 监听、配对接口、分享开关或原生产物。
