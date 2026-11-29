# Android 局域网分享设计（第 2 版）

日期：2026-11-28，修订：2026-11-28。状态：设计，未实施。前置工作见 [Android 易用性与设备验证](android-usability-2026-11-28.md)。

目标：手机把一个已经登录的网关分享给同一局域网中的 Connect Hub 设备。首批范围收窄为**手机作主机、Windows 作接收端**；手机作接收端与热点转发另行交付。

第 2 版的变化：按代码逐条核对了第 1 版的复用声明，修正 5 处事实错误；把 relay 从"新增第 4 个原生产物"改为**app-core 进程内复用**；把首批互通路径从"手工地址 + 邀请码配对"改为**v1 分享口令**（因为 Windows 接收端没有手工地址入口）；补上秘密持久化这个第 1 版遗漏的硬前置。

## 一、本次代码核对结论

第 1 版的复用表方向正确，但有事实错误必须改，否则实施时会走进死路。

| 第 1 版说法 | 代码事实 | 处理 |
|---|---|---|
| “已配对设备可重命名” | `internal/relay/pairing_state.go:162-246` 只有 `list/create/cancel/approve/reject/revoke/revoke-all`，**没有 rename** | 从首批删除；如要保留，单列为新增功能（store 原子重写 + UI） |
| “最多批准 5 台” | `InviteCapacity=5` 是**单次邀请**容量；设备总量 `MaxPairedDevices=128`（`contract/pairing.go:12,15`） | 写清两个上限 |
| 未提及 | 存在 `revoke-all`（`pairing_state.go:240`） | 补进“撤销全部设备”，并保留其“旧 v1 口令仍有效”的提示语义 |
| “当前 `androidcore/control.go` 拒绝 `lan_relay`” | 同一函数 `control.go:496` 还拒绝 `Settings.LANShare.Enabled`，`control.go:504` 拒绝 `lan_relay` 点 | 两处都要放开，第 1 版只写了一半 |
| 未提及证书有效期 | `contract/protocol.go:42` `CertificateLifetime = 365 * 24h`；证书绑定监听地址（`controller.go:776-786`），地址变化要求关闭后重新开启 | 单列验收项：DHCP 换地址后必须重新分发口令 |
| “`internal/relay/process/` 含 TLS LAN 监听” | TLS 监听在 `internal/relay/listener.go` + `server.go:190`（`net.ListenConfig.Listen("tcp4", addr:port)`）；`process/` 只是可选进程边界 | 归类修正，不影响结论 |

另有一条第 1 版**低估**的风险，见第五节：Android 上 relay 的密钥无处可存。

反方向的收获：第 1 版列为 L0 待验证的“relay 交叉构建/安装执行”其实**今天就能通过**：

```
GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./internal/relay/... ./internal/vpn/... ./internal/store/... ./cmd/app-relay
→ exit 0；file: ELF 64-bit LSB pie executable, ARM aarch64, interpreter /system/bin/linker64
```

`relay`、`relay/process`、`relay/discovery`、`relay/firewall`、`vpn`、`store` 全树可编译到 android/arm64，`build/android/core` 里也已有三个 PIE 先例。L0 的“能不能构建”这一项已经不用再验。

## 二、架构决策：进程内复用，不新增原生产物

第 1 版照搬 Windows 的 relay sidecar。但 Windows 之所以需要 sidecar，前提是“Hub 只有一个进程（UI+core 同体）”；Android 的信任边界**已经是** Kotlin UI ↔ `app-core` 两个进程。多造一个常驻进程要付出：第 4 个 PIE 产物、buildtool 新 profile、依赖审计、`--protocol-version` 握手、loopback broker、摘要回执、安装后 exec/EOF 测试、独立资源与退出回收验收。而 `relay.NewController` 的默认工厂本来就是进程内 `StartServer`（`controller.go:76-84`），`SetServerFactory` 只是可选叠加。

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

代价与结论：监听器崩溃会带走 VPN 会话。P5 的实测是 sidecar 反而多约 51 MiB 私有内存、吞吐 461→115 MiB/s、P95 延迟 0.56→1.07 ms（本机合成回显，不代表真实 VPN）。手机内存更紧张，进程内先跑；崩溃隔离只在 L3 出现真实事故后才评估，届时用 `SetServerFactory` 接入，不改业务代码。

## 三、与 Windows 的功能对照（修正版）

| 能力 | Windows 实现 | Android 做法 |
|---|---|---|
| 单网关整点分享 | `desktop/lanshare.go` | 复用 `relay.EnableOptions`/`View`，Compose 重写页面 |
| 运行状态机 | `relay/controller.go` `off/waiting/starting/running/blocked/stopping/cleanup_pending` | 原样复用 |
| 暂停 / 关闭 | `PauseSharing` 保身份、保设备授权；`Disable` 清 `ShareID`+Fingerprint+删秘密 | 原样复用，二者都要有，见第四节 |
| 邀请与设备管理 | `pairing_state.go`：8 位、5 分钟、单邀请 5 台、总量 128、`revoke`/`revoke-all` | 原样复用；**不做重命名** |
| v1 分享口令 | `controller.ShareCode()` 生成含 token 的口令；Windows 接收端粘贴导入 | 原样复用，作为首批唯一互通路径 |
| 发现 | `relay/discovery`（自研 mDNS：PTR/SRV/TXT/A、cache-flush、TTL-0 goodbye、TXT 分片拼接） | 复用同一实现 + `MulticastLock`；**不用 NsdManager** |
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
3. 三种停止语义必须分别暴露，语义直接沿用控制器：
   - **暂停分享** = `PauseSharing`：停监听、删临时邀请码、**保留设备授权与分享身份**，重启后仍是暂停态，点“恢复”即回到原地址/端口。
   - **恢复分享** = `ResumeSharing`。
   - **关闭分享并删除身份** = `Disable`：清 `ShareID`、指纹、token，所有 v1 口令与已配对设备一并失效；需二次确认，并说明“下次分享要重新分发口令”。
4. “邀请设备”临时展示 8 位码与倒计时（PIN 只存在于创建响应与页面内存，`PairView.PIN` 带 `omitempty`，不进通知/日志/快照/Bundle）。二维码后续再做。
5. 运行页显示实际地址、端口、活跃客户端数（`View.Clients`）、证书到期日（`View.CertExpiry`）；发现名称可就地修改（`SetDiscovery`）。
6. 分享默认关闭；打开页面不启动监听；只有真实 `Running` 才打印口令/显示“正在分享”。首版不在进程退出或手机重启后自动监听（与 Windows 的 `restoreSuppressed` 语义一致）；网关断开时进入 `waiting`，重新拿到 Source 后自动恢复服务。

### Windows 作为接收端（首批验收路径）

现有 Windows 客户端只有两条入口，必须按其事实设计：

- **粘贴 v1 分享口令**（`desktop/import_relay.go`，含解析→预览→指纹校验→去重→保存秘密→连接）；
- **发现列表点“加入”**（`lan_discovery_view.go:270-278`），仅当 TXT 带 `pair=` 时进入 v2 配对页。

`PairTarget` 在全仓只有一个构造点 `pairing_view.go:263`，其 `Host/Port/ShareID` 全部来自发现候选（`d.pinned`）。**Windows 没有“手工输入地址 + 邀请码”的入口**。所以：

- 首批互通 = 手机展示 v1 口令 → Windows 粘贴导入。这条路今天就能端到端跑通，无需改 Windows。
- 手工地址配对只在“Android 作接收端”一侧成立（自己写 UI），不能作为 Windows 接收端的验收条件。
- v1 口令是**长效 bearer token**（`controller.ShareCode()` 里 `Token: c.token`）：拿到即可全量访问、不能按设备撤销。这是 Windows 现有产品行为，不是新引入的风险，但 Android 侧要：只在 `Running` 时显示、只允许显式点击复制、明确写“等同授权，请通过可信渠道发送”、不进通知。v2 配对上线后把 v1 归为兼容路径。

## 五、秘密持久化：L1 的硬前置（第 1 版遗漏）

`RelayShareStore` 依赖 `store.Store` 的 `GetSecret/SetSecret/DeleteSecret`，桌面接的是 keychain 或 `NewFileSecrets`。Android 的 `app-core` 走的是 `store.Open(dir, store.NewMemorySecrets())`（`androidcore/control.go:61`）：秘密**只在内存**。Kotlin 侧的 `MemoryHost` 只实现 `secret.get`（`MemoryHost.kt:232`），没有写入操作，写入是 `updateCredentials` 内部行为。

结果：如果直接复用 `Controller`，TLS 身份与分享 token 写进内存即丢失，重启后 `loadIdentity` 失败 → 永久 `blocked/identity`，“重启身份保留”的验收不可能通过。

L1 必须二选一，建议 A：

- **A（建议）**：`app-core` 用 `store.NewFileSecrets(dir)` 承接分享身份与 token，文件落在 app 私有无备份目录、0600，与桌面 `SecretStoreFile` 回退一致。改动小、可测试，风险是明文落盘（Android 上已有全盘加密 + 应用沙箱）。
- **B**：给 coreipc 增加受限的 `secret.put/delete`（仅 `share` scope、键长与字节数设上限），由 Kotlin `SecretVault` 用 Keystore 加密。更安全，但要动 `MemoryHost` 的 scope 模型（现有 `SessionKey` 以 pointID+protocol+server+port+username+domain 为键，分享身份不属于任何 point），属于新的 IPC 面。
- 无论 A/B，都要补一条验收：**写失败不得报告成功**（`ensureIdentityLocked` 已经把 `SetSecret` 错误上抛，保持这一点）。

设备表（`store/relay_devices.go`）走的是文件、不依赖秘密存储，Android 可直接用。

## 六、网络与监听

- 新增 Android 侧 `relay.NetworkProvider`：候选地址由 Kotlin `ConnectivityManager` 给出（`TRANSPORT_WIFI` / `TRANSPORT_ETHERNET`、`NOT_VPN`），通过一次有界 IPC 传给 core；Go 侧仍做 RFC1918（`model.RFC1918`）+ 非回环 + 非 TUN 复核，并对用户选定地址再次确认“当前仍存在”。理由：蜂窝也用 10/8，纯 Go `net.Interfaces()` 无法区分传输类型，第 1 版的“仅 Go 枚举”方案守不住“禁止蜂窝监听”。
- 监听用 `relay.Server` 现成路径：`ListenConfig.Listen("tcp4", JoinHostPort(addr, port))`，绑定到具体地址，禁止通配。
- 不需要 `bindProcessToNetwork`，也不需要 `protect()`：应用自身已在 VPN 排除名单里（`HubVpnService.kt:134/161/167` 的 `addDisallowedApplication(packageName)`），app-core 的 socket 天然走物理网络。第 1 版的“原生 fd 绑定”不再需要。
- 该 UID 排除同时是 `vpn.RelayShareSource` 的前提：`RelayShareSource` 拒绝 `ep.tunServed`（`relay_share.go:64`），而 `SetTunServed` 全仓只在 `desktop/globaltun.go` 调用，**Android 上永远为 false**。这既意味着“分享被 TUN 抢走”的冲突不会以 Windows 那种形式出现，也意味着没有现成护栏可用——L0 必须实测“同一会话同时供 TUN 捕获（`DialCaptured`→`dialRoute`→`session.DialVPN`）与 LAN 分享（`PreviewRoute`+绑定网关）并存”，确认两者只在 flow 层并发、不互相改写路由决策。
- 地址、网卡、网络 epoch 任一变化：撤销旧实例与广播，旧流失败（`RelayShareSource.Changes/Done` + `reconcileTick` 已实现），不做透明迁移；证书绑地址，换地址要求重新开启。

## 七、协议、秘密与配对

- `coreipc` 保持 v1 与 64 KiB 消息 / 2 MiB 对象上限（`coreipc/protocol.go:16-23`），`workeripc` 保持 v7；新增操作名 `share.*`（合法字符集允许 `.`，`protocol.go:92`）。
- 建议的有界操作集（与 `relay/client/share.go` 一一对应，不新增领域概念）：
  `share.snapshot`（并入 `snapshot.get`，避免新轮询）、`share.enable`、`share.disable`、`share.pause`、`share.resume`、`share.retry`、`share.code`、`share.pair`（`PairCommand` 包装）、`share.candidates`（Kotlin 上报 LAN 候选）。
- hello 能力位新增 `lan_share`；**Kotlin 侧按可选能力处理**（缺失则隐藏入口），不要把新能力加进 `CoreProcess.kt:129` 的 `containsAll` 必需集合，否则旧 core 直接 `incompatible`。
- `Settings.LANShare` 已在 `model.Config` 里（`model.go:422-424`），Kotlin 每次 `config.update` 是把整份 JSON 读回再写回，未知字段不丢；但 `validateMobileConfig` 必须放开 `LANShare.Enabled`，否则“开启分享后任意一次编辑接入点”都会 `ErrProtocol`。
- 口令/邀请码只走创建响应与临时页面内存；`View` 结构本身不带 token（已有约束）。
- 复用 v2 配对（OPAQUE + Ed25519 + TLS 指纹绑定 + 按 IP/全局限流），不加手机专用 PIN 或长期通用 token；设备键在 store，私钥类秘密按第五节方案。

## 八、发现

- **复用 `internal/relay/discovery`**：TXT 格式（`dv/pv/sid/name/pair=`）、SRV/PTR/A、cache-flush、TTL-0 goodbye、分片拼接、名称冲突、候选上限全部现成，且已验证可编译到 android/arm64。
- 需要新增的只有 `MulticastLock`：Go 拿不到 `WifiManager`，由 Service 在“发布中 / 浏览中”期间持有，停止时释放。这是**一个锁的接口**，不是第二套 mDNS 实现，符合“不并存两套实现”。
- 发布只在真实 `Running` 时进行；`pair=` 必须与配对能力一致；浏览只在加入页面运行；退出/停止/换网撤销任务，防迟到回调。
- target 36 下 LAN 访问由 `INTERNET` 隐含授予，不提前声明 `ACCESS_LOCAL_NETWORK`；升 37 时一并做运行时申请与拒绝清理。

## 九、Android 作为接收端（后置，且工作量被低估过）

第 1 版写“必须单独实现严格 TUN、映射 DNS、资源撤销和历史保护”。核对后：严格 TUN、`dnsmapping`、`RelayKnown` 历史保护、`relaySession` 的 `DialVPN/StrictSession/ExchangeDNS`、`adapter.Options.SaveSnapshot` 都已存在，真正的缺口是**映射 DNS 在 share 协议上根本不存在**：

- `relay.Source` 只有 `ExchangeDNS`（`contract/interfaces.go:30-47`），宿主侧 `RelayShareSource.ExchangeDNS` 也只回原始应答，没有别名发布。
- Android TUN 的 `tun_controller.go:135-137` 要求每个在线网关上 `connection.MappedDNS != nil`，`mobileDNS.exchange`（`androidcore/dns.go:71-85`）同样依赖它；缺一个就是整份 TUN plan 的 `dns_unavailable`。
- 桌面是有意绕开的：`desktop/resource_tun.go:110` 直接把 `lan_relay` 点从应用接管里排除，改走系统代理。**Android 没有系统代理这条退路**，所以 L4 不能沿用“跳过中继”。

两条路线，L4 开工前二选一并写进验收：

- **B1（建议，改动小）**：允许“无映射网关”——`tun_controller` 对没有 `MappedDNS` 的网关不装合成网段，直接用资源快照里的真实前缀装路由；DNS 走 `connection.DNS`（即 `ExchangeDNS`）返回原始应答，靠真实 IP 路由。仅当该网关资源与其他网关前缀**无重叠**时允许，否则拒绝并提示。适用于“只接收一台主机的分享”这个主场景。
- **B2（通用，改动大）**：给 share 协议加映射 DNS/别名发布（host 侧把应答改写到合成网段并发布 alias），客户端补 `ExchangeMappedDNS`。跨版本协议升级，需与 v2 配对一并排期。

其余 L4 缺口是确定且小的：`localdial.go:50` 的 `ErrRelayNotCapturable`、`control.go:496/504` 的两处校验、`relay/adapter.NewConnector` 注册进 Android 的 connector 集（`vpn.NewProtocolConnectorWithWorker(..., optional ...Registration)` 已支持）。

## 十、阶段与验收

| 阶段 | 范围 | 通过标准 |
|---|---|---|
| L0 可行性 | app-core 内挂 `relay.Controller`；Android `NetworkProvider`；绑定具体 LAN 地址；与 TUN 并存；`NewFileSecrets` 落盘 | Android 主机 → Windows 客户端用 v1 口令连一条授权 TCP 流；公网/未授权目标被拒；分享过程中 TUN 捕获正常、无路由串改；进程退出后无残留监听 |
| L1 主机分享 | 启用/暂停/恢复/关闭、口令、状态与 IPC、Compose 页面 | 手工口令完成端到端；停用/断网/进程死亡使新旧流失败；十轮启停 fd/goroutine 归还；重启后身份与设备表保留（第五节）；VPN 连接回归 |
| L2 发现发布 | 复用 `relay/discovery` + `MulticastLock`，只发布不浏览 | Windows 发现列表出现分享且显示“配对”；停止后 goodbye 生效、无残留；名称冲突与换网处理正确；不发布非 Running 实例 |
| L3 配对与设备管理 | v2 邀请、核对、批准、逐台/全部撤销、密文身份 | 到期/取消/错误 PIN/并发限流；写失败不批准；撤销终止对应流；暂停保授权、关闭清身份两条路径都验 |
| L4 Android 接收端 | 按第九节选定 B1/B2；connector 注册；两处校验放开；复用 RelayKnown | Windows→Android、Android→Android 分别验证；仅选择应用；撤销后内网不泄漏；禁止再分享 |
| L5 交付 | 升级/签名、兼容与资源曲线 | Android 10/14/16、4 KiB/16 KiB、故障矩阵，逐项记录通过/失败/跳过 |

首批交付 L0–L3（手机分享给 Windows，口令 + 发现 + 配对）。L4 单独立项，B1/B2 决策在 L4 启动时补一份短设计。

## 十一、明确不做 / 后续

- 不做：防火墙助手、系统代理、UAC、桌面 UIA、配对设备重命名、二维码（后续便利入口，沿用既有协议，不含网关密码或长效私钥）。
- 不做：`cmd/app-relay` 在 Android 侧的构建与分发；不做 relay sidecar（除非 L3 出现真实崩溃隔离需求）。
- 不做：常驻唤醒锁。先测锁屏/Doze/厂商后台策略，确有需要时限定生命周期并记录释放与耗电。
- 热点：`VpnService.Builder.establish` 只返回应用读写的数据包接口，不提供热点 NAT；`startLocalOnlyHotspot` 无互联网，不能据此承诺热点流量自动经 VPN。UDP/IPv6 分享、公网中继、跨网段发现、资源子集另立方案。

## 十二、依据与状态

2026-11-28 经 Context7 核对官方文档：`developer.android.com/reference/android/net/Network`、`reference/android/net/VpnService`、`privacy-and-security/local-network-permission`、`reference/android/Manifest.permission`、`reference/android/net/wifi/WifiManager`、`develop/connectivity/wifi/use-nsd`。

本次修订依据的代码位置（均按当前工作区核对）：`internal/relay/controller.go:76-84,346-398,402-489,585-760,881-921`、`internal/relay/contract/pairing.go:8-23`、`internal/relay/pairing_state.go:147-246`、`internal/relay/pairing_wire.go:390`、`internal/relay/server.go:190`、`internal/relay/discovery/names.go:62-73`、`internal/relay/discovery/mdns.go:41,415`、`internal/relay/adapter/connector.go:29-107,274-289`、`internal/vpn/relay_share.go:41-110,146-215,266-317`、`internal/vpn/captured.go:43-95`、`internal/vpn/localdial.go:44-53`、`internal/vpn/routing.go:25-60`、`internal/androidcore/control.go:61,496,504`、`internal/androidcore/tun_controller.go:130-145`、`internal/androidcore/dns.go:60-100`、`internal/store/store.go:26-30,57-68,338,366`、`internal/desktop/import_relay.go:44-330`、`internal/desktop/pairing_view.go:263`、`internal/desktop/lan_discovery_view.go:245-278`、`internal/desktop/resource_tun.go:110`、`android/.../HubVpnService.kt:134,161,167`、`android/.../MemoryHost.kt:232`、`android/.../CoreProcess.kt:129`。

本次仅交付设计与代码核对，未增加 LAN 监听、配对接口、分享开关或原生产物。
