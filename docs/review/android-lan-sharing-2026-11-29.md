# Android 局域网分享：实施记录与验证边界

日期：2026-11-29。代码基线：`8ce2663` 之上的未提交工作树（实现计划
[plans/android-lan-sharing-2026-11-28.md](../plans/android-lan-sharing-2026-11-28.md) 的 T01–T08）。
状态：**首批主机分享（L0–L3）代码已接线，自动化门禁通过；实机矩阵未执行**。
接收端（L4/T10–T11）按计划仍为后置立项，本次没有放开 `lan_relay` 接入点，也没有新增导入/配对 UI。

本文只记录代码能证明的结论与本次实际跑过的门禁。没有设备、没有 Windows 接收端参与的结论一律
不写成"已通过"。

## 一、实施范围与落点

| 任务 | 落点 | 行为 |
|---|---|---|
| T01 移动依赖边界 | `scripts/buildtool/android.go`、`android_test.go` | `./cmd/app-core` 允许进程内复用 `relay`/`adapter`/`discovery`/`client`/`contract`/`ctxlock`；`relay/process`、`relay/firewall`、`desktop`、`capture`、`wincapture`、`localapps`、`cleanup`、`mygo`、`purego`、内核 TUN 栈对所有 Android 入口仍拒绝。probe/worker 只保留 contract。FD 传输拆到叶子包 `internal/androidfd`，避免探针因 `internal/androidcore` 间接链接分享运行时。 |
| T02 分享身份存储 | `internal/store/share_secrets.go`、`internal/androidcore/share_identity.go` | 分享证书私钥与 v1 token 落在 `<data-dir>/lan-share/secrets.json`（目录 0700、文件 0600，随 app-core 数据目录位于 `noBackupFilesDir`）；其它密钥仍走内存 scope。文件损坏 = 启动失败，不静默重建。启动转暂停在任何 `Restore`/reconcile 之前写盘；写入失败则 core 拒绝启动。 |
| T02 关闭删除失败 | `internal/relay/controller.go`、`internal/relay/contract/controller.go` | `Disable` 删除密钥失败不再被忽略：`View.SecretDeletionPending=true`、`FailureCode="secrets"`，新增 `RetryDropSecrets()`；重试不会重新监听。 |
| T03 LAN 观察与代次 | `internal/androidcore/share_network.go`、`android/.../network/LanMonitor.kt` | Kotlin 只观察 Wi-Fi/以太网、`NOT_VPN` 网络，每网卡取一个 RFC1918 IPv4，带 `networkHandle`、网卡名、前缀与单调代次；Go 再校验 RFC1918/非回环/子网与广播地址、handle>0、前缀、唯一性、8 条上限、runID 与代次单调，迟到/回放/跨 run 快照返回 `stale`。 |
| T03 失效处理 | `internal/androidcore/share.go` | 代次变化先让旧候选从 provider 消失，再暂停仍在启用且未暂停的实例（Running/Starting/Waiting 都停），置 `lanInvalidated`；恢复必须显式 `share.resume`，地址变化则以 `lan_changed` 拒绝并提示关闭后重开。 |
| T04 主机最小闭环 | `internal/androidcore/control.go`、`share.go`、`share_commands.go`、`cmd/app-core` | 进程内 `relay.NewController`（不调用 `SetServerFactory`，不构建 sidecar）；`share.enable/pause/resume/disable/code/retry`；hello 增能力位 `lan_share`；`validateMobileConfig` 放开 `LANShare.Enabled`，仍拒绝 `lan_relay`、聚合代理、本地应用、TUN、自动重连。 |
| T05 完整 IPC 与配置 | `internal/androidcore/share_commands.go`、`android/.../core/{CoreProcess,CoreController,CoreStatus}.kt`、`android/.../core/ShareStatus.kt`、`ShareStatus.kt` | `share.enable/pause/resume/disable/code/retry/pair/discovery.update/discovery.retry/candidates`；`snapshot.get` 内嵌 `share`（无 token/PIN）；`config.update` 保留 `Settings.LANShare`（分享身份/开关/发现偏好只由 `share.*` 写）；Kotlin 把 `lan_share` 当**可选**能力，缺失时隐藏入口而不是 incompatible。错误映射为稳定码：`lan_unavailable`、`lan_changed`、`resume_required`、`not_retryable`、`not_running`、`discovery_persist`、`invalid_request`、`stale`。 |
| T06 主机页面 | `android/.../ui/SharePage.kt`、`ConnectionCard.kt`、`ServicesPage.kt`、`HubScreen.kt` | 连接卡「更多」与内网服务页都可进入分享页；地址/接入点/发现开关+名称/高级端口；暂停、恢复、关闭分离，关闭需二次确认并说明口令与设备一并失效；口令只在 Running 且显式点击后显示、仅内存保存、带"等同授权"提示；证书到期、活跃客户端、实际地址端口来自快照。 |
| T07 发现发布 | `internal/androidcore/share.go`、`android/.../network/LanMulticast.kt`、`AndroidManifest.xml` | 复用 `internal/relay/discovery`（同一套 mDNS/TXT/`pair=` 能力位），不引入第二套实现；只有 Running 且未暂停才发布，暂停/关闭/换网/绑定网卡不在候选内都撤销；发布失败不影响分享。`CHANGE_WIFI_MULTICAST_STATE` 已在 Manifest 声明，MulticastLock 只在实际广播期间持有，停止/失败释放。 |
| T08 配对与设备管理 | `internal/androidcore/share_commands.go`、`SharePage.kt` | 邀请（8 位 PIN 只在 create 响应出现，列表/批准不回传）、请求批准/拒绝、逐台撤销、全部撤销（二次确认）、暂停保授权、关闭清身份；`revoke`/`revoke-all` 不使 v1 口令失效的语义在界面写明。 |

T09（主机交付验收）与 T10/T11（接收端）没有在本次完成：T09 需要实机矩阵，T10/T11 按计划是首批交付后的
独立立项，本次保留 `lan_relay` 校验与"禁止再分享"的既有拒绝。

## 二、本次实际执行的门禁

环境：Fedora 宿主，官方 `go1.27.4`（`GO=/home/ehzyil/sdk/go1.27.4/bin/go`）、
JDK 17（`JAVA_HOME=/usr/local/jbr_jcef-17.0.14-linux-x64-b1367.22`）、
Android SDK（`platforms/android-36`、`build-tools/36.0.0`）。

| 命令 | 结果 |
|---|---|
| `go build ./...` / `go vet ./...` | 通过 |
| `GOWORK=off go test -mod=readonly ./...` | 37 个包通过；`internal/desktop` 仅有 1 项**与本次改动无关**的本机网卡相关失败（`TestLANSharePanelRecommendsTheReachableAdapter`，在基线 `8ce2663` 清空本地改动后同样失败，原因见下） |
| `go -C third_party/zju-connect test -mod=readonly ./...` | 通过 |
| `GOWORK=off go test -race -mod=readonly ./internal/workeripc ./internal/vpn` | 通过，无 DATA RACE |
| `gofmt -l $(git ls-files '*.go' \| grep -v '^third_party/')` | 无输出 |
| `go run ./internal/workeripc/cmd/protogen -check …` | `protocol.go is up to date` |
| `go run ./scripts/buildtool -os android -arch arm64 -profile android-core -out … -development` | 成功，生成 `build-manifest.json` 与 `android-dependencies.json`；审计显示 `./cmd/app-core` 只引入允许的 relay 包，`./cmd/android-probe` 与 `./cmd/connect-hub-worker` 无 relay 依赖 |
| `python3 -m unittest discover -s scripts -p test_android.py -v` | 15/15 通过 |
| `./scripts/android.sh test --variant all --development` | 通过：JVM 单测 **54/54**（13 个测试类，0 失败 0 跳过）、`lintDebug`/`lintRelease` 通过、debug 与 unsigned release 候选及测试 APK 生成并经 `android.py` 收据校验 |
| `go test ./internal/androidcore/ ./internal/relay/ ./internal/store/ ./scripts/buildtool/` | 通过（含本次新增的 `share_*_test.go`、`secret_deletion_test.go`、`share_secrets_test.go`、`android_test.go`） |

本机基线失败说明：宿主机存在 Docker 网桥 `172.18.0.1`，桌面测试要求"推荐网卡不得是虚拟网卡"，
而该主机除 docker 网桥外没有其它可推荐 LAN 地址。清空改动后在同一台机器上复现同样的失败
（`the picker does not mark a recommendation`），因此不作为本次回归。

## 三、自动化测试覆盖（代码可判定部分）

- **LAN 快照**：合法私有地址接受；公网/回环/0.0.0.0/组播/IPv6/网络地址/广播地址/前缀越界/handle=0/
  非法网卡名/重复网卡/重复地址/超过 8 条一律拒绝且不改变既有状态；跨 run、旧代次、同代次不同内容返回
  `stale`；空列表合法（LAN 丢失）；同代次重复快照是 no-op。
- **启动策略**：启用中的分享在新 core 启动时转 `Paused=true` 并保留 ShareID/指纹/BoundPort；已暂停或未启用的
  配置不改写（revision 不变）；存储不可用时报错。
- **身份存储**：目录 0700、文件 0600、重开 core 可读回、损坏文件拒绝启动、相对路径拒绝；share scope 拒绝
  网关密码/TOTP/session 键，这些键仍写入内存 scope。
- **控制器**：关闭时删除密钥失败返回错误、`SecretDeletionPending=true`、重试成功且不重新监听；构建带
  已持久化启用意图的 controller 报告 `waiting` 而不是空状态。
- **主机策略**：无 LAN 拒绝启用；离线接入点启用为 `waiting` 且不产生口令；代次变化（含同 IP 新 handle）
  暂停并置 `lanInvalidated`，`share.retry` 被拒绝；地址变化时恢复被拒绝；暂停保留身份；关闭清空身份；
  启动暂停不可被 retry 绕过；跨 run 候选返回 `stale`；非法配对操作/超长输入被拒绝。
- **快照与秘密**：`ShareStatus` 序列化不含 `token`/`pin`/证书/identity 字段；非 create 的配对响应 PIN 恒为空；
  v1 口令只在 Running 的 `share.code` 响应出现。
- **发现**：默认名称由 share ID 派生、配对能力位保留、用户名称去空白；不可发布实例（公网地址、缺代次/ID/端口/版本、
  非法名称、无网卡）全部拒绝；"关闭发现但保存失败"的抑制只属于当前分享实例，新实例自动解除。
- **Kotlin**：`ShareStatus` 解析/边界/未知字段拒绝；`newerShare` 保证旧快照不能覆盖较新的分享操作；
  `SharePage` 渲染（旧 core 隐藏入口、无地址不可启用、暂停/换网提示、运行地址与口令显隐、关闭二次确认、
  发现保存失败重试、改名、中继接入点不出现）；LAN 地址过滤与每网卡选点。

## 四、仍未验证（必须实机或跨设备）

以下项目在计划中的完成条件都是"实机结果"，本次没有设备与 Windows 接收端，故**不计为通过**：

| 项目 | 需要 |
|---|---|
| Android 主机 → Windows v1 口令导入后的实际 TCP 访问、未授权/直连目标拒绝 | 手机 + Windows 接收端同网段 |
| TUN 与 LAN 监听并存时的严格拨号、资源撤销与关闭互不影响 | 真实网关 + 手机 |
| 退出/换网/进程崩溃后旧流撤销、新 core 不自动监听 | 实机 |
| Windows 能否发现、TXT `pair=opaque-ed25519-v2` 是否正确、顺序/名称冲突、正常 goodbye 与异常 TTL | 双机 |
| `net.InterfaceByName` + `ListenMulticastUDP` 在应用 UID 下、MulticastLock 生命周期 | 实机（失败则另立 Android socket 适配，不换协议） |
| 配对错误 PIN/到期/限流/取消、写失败不批准、撤销终止对应流 | Windows 实机 |
| Android 10/14/16、4 KiB/16 KiB 页、锁屏/Doze/厂商后台、升级与故障矩阵（T09/L5） | 多设备 |
| 分享口令不进入通知/日志/Bundle、锁屏可见性 | 实机检查 |

本地测试未覆盖的代码路径（不是"已验证"，仍需设备或专项用例）：

- Kotlin 的 `ConnectivityManager` 回调注册/注销与 `LanMonitor` 代次递增只有纯函数级测试
  （地址过滤、每网卡选点），没有用 Shadow 回调模拟"断网/换 handle"；Go 侧的快照拒绝已覆盖。
- `share.candidates` 的 IPC 失败路径（core 停止、队列满）只做了代码审查；没有专门的注入测试。
- `MulticastLock` 的获取/释放没有 Robolectric 覆盖，`LanMulticast.failure` 的错误码只在代码里定义。
- 配对错误 PIN/限流/到期/取消依赖既有 `internal/relay` 测试，本次只测了操作名校验与 PIN 不外泄。

## 五、与计划文档的差异

- 计划 §7 的 `share.retry` 只列"按 failure code 重试"；实现新增了 `share.discovery.retry`
  （单独重试失败的发现偏好写入），因为 `share.retry` 在"已关闭且偏好保存失败"场景下语义不清晰。
- `ShareStatus` 使用 Android 专用 DTO（`internal/androidcore/share.go` 的 `ShareView`/`SharePairView`），
  而不是直接序列化 `relay/contract` 的 `View`/`PairView`：后者没有 JSON 标签，且其形状属于
  `relay-process-v2` 边车协议，不应被移动端固化。
- 计划 §4 的"暂停 = `PauseSharing`"与 §6 的"LAN 变化 → 暂停/待处理"合并为同一条路径：
  LAN 代次变化直接调用 `PauseSharing` 并置 `lanInvalidated`，避免出现"已暂停但仍在 Running"的中间态。

## 六、设备结果（2026-11-29，NX721J / Android 14 / SDK 34）

设备：`NX721J`（PQ83A01），Android 14（API 34），Wi-Fi `wlan0 192.168.1.101/24`，
开发机同网段 `192.168.1.104`（可 ping 通手机）。**没有启动本应用的 VpnService**，也没有动用户当时
使用的第三方 VPN（`com.v2ray.ang`），因此本节结论不涉及我们自己的系统 VPN。

| 用例 | 命令 | 结果 |
|---|---|---|
| 既有设备回归（`core.AndroidBoundaryTest`、`ui.AuthenticationUiTest`、`ui.ConnectionFlowUiTest`） | `./scripts/android.sh device-test --development --serial <设备号>` | **31/31 通过，0 跳过**（新构建覆盖安装，数据未丢） |
| 真实 LAN 观察 | `--class io.github.ehzyil.connecthub.network.LanShareNetworkTest` | **2/2 通过** |
| 真实 app-core 的分享策略 | `--class io.github.ehzyil.connecthub.core.LanShareHostTest` | **2/2 通过** |

`LanShareNetworkTest` 证明了（真机、真实 `ConnectivityManager`）：

- 快照只包含 `wlan0 192.168.1.101/24`：`handle>0`、前缀合法、每网卡一条、最多 8 条；
  蜂窝 `rmnet*`、VPN `tun0`、`lo` 全部不在候选里（这正是"蜂窝 10/8 不能当 LAN"的落脚点）。
- `CHANGE_WIFI_MULTICAST_STATE` 权限与 `LanMulticast` 生效：持有锁时在 `wlan0` 上加入
  `224.0.0.251:5353`、TTL 255，发出的组播数据报在同一个套接字上收到，源地址是
  `192.168.1.101`（证明走了指定网卡）；释放锁后退出。
  这与 Go `mdns` 后端使用的 `net.ListenMulticastUDP` + TTL/loopback 是同一组前置条件。

`LanShareHostTest` 直接启动真实的 `libapp_core.so`（临时数据目录、真实 LAN 快照、离线接入点；
不经过 VpnService），证明：

- `share.candidates` 接受真实地址；`share.enable` 持久化身份后进入 `waiting`（接入点未登录），
  `share.code` 返回 `not_running`；
- 分享身份落在 `<data>/lan-share/secrets.json`：目录 `700`、文件 `600`、`config.json` `600`；
- LAN 代次变化（同网卡换地址）→ `lanInvalidated=true` + `paused=true`，此时 `share.resume` 返回
  `lan_changed`，身份仍保留；
- 关闭 core 再启动：配置里 `enabled=true`、`paused=true`、`shareId`/`port` 不变，快照仍为
  `paused`（**新 core 不会自动监听**），`share.resume` 回到 `waiting`；
- 另一个 core 的 runID 上报候选 → `stale`，快照里没有任何地址；
- `share.disable` 清空 `shareId`/`paused`，`secrets.json` 里不再有 `lan-share:` 密钥。

### 六点一、接入点在线后的真实分享（同日 20:00 后）

用户在手机上登录网关并开启分享后，以下项目在真机上完成：

| 项目 | 证据 |
|---|---|
| 分享真实监听 | `192.168.1.101:34355`，`/proc/net/tcp` 有对应 LISTEN，连接页显示“正在分享”，活跃客户端计数非零 |
| v1 口令跨设备业务链路（Linux 客户端 → Android 主机） | 开发机（`192.168.1.104`）用仓库客户端跑完整 `Diagnose`：口令/TCP/证书指纹/认证/资源（29 条规则）/业务目标五段全绿；随后在分享上 CONNECT 到 `192.168.61.38:8080` 并收到 `HTTP 403 + Jetty(12.0.18)` 与 `/login` 跳转，即 Jenkins 未登录时的正常响应 |
| Windows 式导入路径 | 同一 `relay.NewClient`/`Diagnose` 是桌面导入使用的代码；本次用 Linux 客户端执行，Windows UI 未参与 |
| v2 配对（Linux → Android） | 桌面成功配对“测试安卓”（设备表有“我的设备fedora”），分享页显示已配对设备并可撤销 |
| 未授权拒绝 | 带协议头但不带 Bearer 的 `GET /v1/status` → `401 invalid_credentials`；无协议头 → `426 protocol_unsupported` |
| 越权目标拒绝 | 已认证会话对 `8.8.8.8:443` 发起 CONNECT → `resource_denied: 指定网关未授权该目标`；授权目标 `192.168.61.38:8080` → 200 隧道 |

真机发现的两处缺陷与本轮修复：

1. **发现发布失败：`route ip+net: netlinkrib: permission denied`**。`net.InterfaceByName` 通过 NETLINK_ROUTE 读取链路表，在本机 Android 14 的应用沙箱下被拒绝。用同一 UID 运行探针确认：`net.Interfaces`/`net.InterfaceByName` 都返回该错误，而 `ioctl(SIOCGIFINDEX)` 取到 `wlan0=25`，按序号加入 `224.0.0.251` 并收发组播成功；开发机也收到了手机发出的组播包。
   修复：`internal/relay/discovery/mdns_socket_linux.go`（Linux/Android）改用 `SIOCGIFINDEX` + `IP_ADD_MEMBERSHIP`/`IP_MULTICAST_IF`（`IPMreqn`），`mdns_socket_other.go` 保留原 `net.ListenMulticastUDP` 路径；协议层不变。宿主机 `TestLiveMulticastRoundTrip`/`TestLiveDiscoveryLatency` 在新路径上通过。
2. **发现显示“未广播：公告不可用：缺少发布代次”**。`ResumeSharing` 不递增 `opID`，而 Android 启动策略把分享置为暂停不经过控制器操作，于是恢复后 Running 实例的 `opID` 仍为 0，公告 `Generation=0` 被发布边界拒绝，组播套接字因此从未打开。
   修复：`ResumeSharing` 递增代次，`reconcileLocked` 对“从持久意图直接进入运行”的实例兜底递增；新增 `TestRestoredSharePublishesWithANonZeroGeneration` 与 `TestResumeAfterPauseBumpsTheAnnouncementGeneration`。修复后同一真机会话里 app-core 出现 5353 套接字，开发机用仓库 mDNS 浏览器看到：

   ```
   name="测试安卓" instance="CH-UvQt9Exo17lFKpXsxeDLnQ._connecthub._tcp.local."
   address=192.168.1.101:34355 iface=wlp2s0 pairing=true shareID=UvQt9Exo17lFKpXsxeDLnQ pv=1 dv=1
   ```

3. **分享写入与接管 revision 的竞争**（代码修复，未在真机复现到独立日志）：每次 `share.*` 都会提交配置，使 applied revision 短暂落后；自动接管在同一轮准备计划会得到 `stale` 并被永久记为“已失败”，页面停在“内网接管尚未就绪”。修复：只在 `state=applied` 且 `applied/desired/本地 revision` 三者一致的轮次尝试自动接管；`stale` 不再抑制自动重试。JVM 测试通过；真机复测依赖下一次安装。

仍未验证：Windows 接收端的发现/配对 UI、真实 TUN 与分享监听并存时的严格拨号回归、配对限流与撤销断流、Android 10/16 与 4/16 KiB 矩阵。

另记一条**不是 Android 侧缺陷**的现场：用户在同一台 Linux 桌面同时有两个在线分享点（`河投测试` 与 `测试安卓`）且资源快照完全相同，统一入口按设计拒绝猜测，日志为
`资源归属冲突，请指定网关或配置同业务出口`。给单点设 SOCKS 端口、停掉其中一个或加路由策略即可；本次直接客户端测试证明手机分享侧业务链路正常。

## 七、接收端 T10：v1 导入（2026-11-29 深夜）

计划把接收端放在首批交付之后（T10/T11）。本轮实现了 T10 的 **核心 + v1 导入**，v1 之外的
发现浏览/配对 UI（T10 的另一半）与 T11 的交付矩阵仍未实现。

实现落点：

| 点 | 行为 |
|---|---|
| `internal/androidcore/relay_receive.go` | `relay.parse` 只接受 v1 口令、RFC1918 IPv4 主机、22 位分享 ID、64 位指纹与合法 token；`relayRegistration` 注册进程内 `relay/adapter.NewConnector`，复用严格拨号与映射 DNS；`SaveSnapshot` 写 `store.SaveRelayKnown`，写失败即拒绝新授权；启动时 `seedRelayHistory` 先灌入历史，缺失/损坏则 `BlockRelayAutoConnect` |
| `internal/androidcore/control.go` | `validateMobileConfig` 放开 `lan_relay`（仍要求 `Relay` 身份）；hello 新增 `lan_relay` 能力（Kotlin 当可选能力处理） |
| `internal/store/relay_share.go` | 新增 `ApplyShareSettings`，桌面/Android 共用同一映射 |
| Android 分享写入 | 改为经 `appcore.Service.Commit`（同步 apply），并发冲突重试；修复“连接信息已更新”的 revision 落后 |
| Kotlin `core/RelayImport.kt`、`CoreController.importRelay` | 解析结果只把 token 交给设备密钥库；按 `shareId` 去重更新；不写配置/日志/快照 |
| Kotlin `ui/RelayImportPage.kt` 等 | 连接页“接收同事的分享 → 导入分享口令”；分享节点显示“局域网分享”、不可编辑；凭据丢失时提示重新导入 |
| Kotlin `MemoryHost`/`SessionKey` | 凭据 scope 接受 `lan_relay`，token 走与网关密码相同的 Keystore 策略 |

自动化证据：Go `relay_receive_test.go`（口令接受/公开地址/版本/指纹/去重/配置放行）、`share_persistence_test.go`
（写入经配置服务、revision 前进、无服务时回落直写）；JVM `RelayImportTest`（解析/去重/边界/scope）、
`RelayImportPageTest`（按钮状态、失败与成功文案）、`ServicesPageTest`（`stale` 不再画成永久红色）。
当前 JVM 共 **69/69**，Go 37 个包通过，lint/两种 APK 通过。

真机：在 NX721J / Android 14 上跑 `LanShareHostTest.receiverConnectsToTheRunningShareOfThisDevice`，
口令解析、配置写入、`updateScopes`（真实 `lan_relay` scope）、`updateCredentials`、`passwordAvailable`
全部通过；最后的网络连接在测试进程内无法完成——instrumentation 会重建应用进程，启动策略随即把分享置为暂停，
本机没有第二个分享主机可连。该用例现在会先探测监听端口，不可达时 skip 并注明“需要另一台设备提供分享”。
换言之：接收端的“本机配置/凭据/scope”已真机验证，“跨设备导入并在线”仍需第二台主机（Windows 或手机）。

同时修复（真机反馈）：内网服务页红色“连接信息已更新，请重试”——根因是分享写入绕过 `appcore.ConfigService`，
`applied/desired revision` 落后于存储 revision，`resources.page` 被判 `stale` 且被页面当成永久错误。
现改为：写入经配置服务、读取遇 `stale` 自动刷新并重试一次、页面不再把 `stale` 画成红色，只保留“重试读取服务”。

### 七点一、接收端的发现浏览与 v2 配对（同日继续）

| 落点 | 行为 |
|---|---|
| `internal/androidcore/relay_discover.go` | `RelayDiscovery` 只在页面打开期间浏览：网卡**由宿主上报**（复用 `share.candidates` 的候选，core 自己不做 `net.Interfaces`，避开 Android 的 netlink 限制）；只列出私网地址、22 位分享 ID、协议版本有效的候选；**过滤本机自己的分享**；最多 16 条 |
| `RelayPairing` | 单实例 v2 配对：8 位纯数字邀请码 → `relay.StartPair`（OPAQUE/TLS 指纹绑定）→ 轮询批准 → 页面显示核对码 → 批准后 `relay.pair.finish` 取回 v2 口令并 `Ack`；取消/拒绝/超时都会落成终止态；PIN 不落盘、不进日志 |
| IPC | `relay.browse.start/stop`、`relay.pair.start/cancel/finish`；`snapshot.get` 增加 `relay{discovery,pair}`；所有输入有界 |
| Kotlin | `RelayState` 解析（候选/配对进度，超界拒绝）；`RelayDiscoveryPage`：候选列表（可配对/仅口令）、邀请码对话框、核对码与批准进度、完成后按分享身份 upsert v2 节点（`pairingUnconfirmed`）并保存凭据；连接页入口“发现同事的分享” |

测试：Go `relay_discover_test.go`（只接受宿主上报的私网网卡、拒绝回环/公网候选、过滤本机分享、邀请码与目标校验、取消终止）；
JVM `RelayStateTest`（解析与超界）与 `RelayDiscoveryPageTest`（候选/仅口令/等待核对码/已批准/空搜索结果）。
当前 JVM **77/77**。

未验证：真机上的“发现同事分享 → 配对 → 加入并在线”（需要第二台仍在分享的设备在附近，且本机 instrumentation
会重建宿主进程），以及 T11 的 MappedDNS/alias/重叠网段矩阵。

测试事故与加固（同日）：接收端设备用例最初直接使用应用的 `SecretVault` 配上临时配置，
`updateScopes`/`reconcile` 会删除“当前配置里不存在的作用域”的密文与策略条目，结果把用户已保存的网关密码
清空了（现象：点“连接”进入编辑接入点）。恢复方式：`./scripts/android.sh device-test` 在安装前会自动
`run-as tar` 备份私有目录，用最近一次备份里的 `no_backup/secret-vault/{policy.json,*.password.bin,installation.bin}`
覆盖回去即可（Keystore 主密钥未删除，密文仍可解）。加固：`LanShareHostTest` 改为给每个用例一个独立的
`noBackupFilesDir`（`ContextWrapper`）承载 vault，禁止任何测试用真实 vault 去 reconcile 临时配置。
规则：**同一个应用里跑第二个 app-core 时，绝不能共用真实 secret-vault。**

## 八、实施完成度与合并测试清单

按计划的任务表，**T01–T11 的代码已全部落地**；T09、T10 的跨设备在线验收、T11 的映射 DNS/重叠网段矩阵
属于测试矩阵，等合并测试时一次跑完。逐项状态：

| 任务 | 代码 | 已跑过的证据 |
|---|---|---|
| T01 移动依赖边界 | ✅ | 单测 + `android-dependencies.json` 入口审计 |
| T02 分享身份存储 | ✅ | 单测（权限/读回/损坏/删除失败重试）+ 真机 app-core |
| T03 LAN 观察与代次 | ✅ | 真机 `LanShareNetworkTest` + 单测（拒绝矩阵）+ 真机换网失效 |
| T04 主机闭环 | ✅ | 真机监听 + Linux 客户端五段全通 + 未授权/越权拒绝 |
| T05 完整 IPC 与配置 | ✅ | JVM + Go；快照无 token/PIN；配置所有权；`stale` 重试 |
| T06 主机页面 | ✅ | UI 单测；十轮启停 Go 测试 |
| T07 发现发布 | ✅ | 真机修复 netlink/代次后，Linux 侧看到 `测试安卓` + `pair=` |
| T08 配对与设备管理 | ✅ | Linux 桌面 v2 配对成功；UI 单测（邀请保留/请求实时） |
| T09 主机交付验收 | ⏳ 测试项 | 需要 Android 10/16、4/16 KiB、锁屏/Doze、升级/签名材料 |
| T10 接收端 | ✅ | v1 导入/发现浏览/v2 配对；真机验证解析/配置/scope/凭据；跨设备在线待测 |
| T11 接收端 TUN 与交付 | ⏳ 测试项 | 代码复用映射 DNS/严格拨号；Windows→Android、Android→Android 与 alias 矩阵待测 |

合并测试建议顺序（一次性做完，失败即停）：

1. **主机**：登录网关 → 开启分享（地址/发现/端口）→ 运行页字段与“显示分享口令”；暂停→恢复→关闭（二次确认）；
   重启应用后保持暂停→手动恢复；断 Wi-Fi/换网 → 自动暂停 + 换网提示；十轮启停后无残留监听。
2. **发现**：另一台设备能看到公开名称与 `pair=`；改名即时生效；关闭发现后立即撤销；停止后 app-core 无 5353 套接字。
3. **配对（主机）**：邀请 → 8 位码；另一台申请 → 2 秒内出现 → 批准 → 对方在线；撤销单台/全部 → 对方断流；
   暂停保设备表；关闭清身份；确认 v1 口令不随设备撤销失效。
4. **接收端**：发现列表（过滤自己、仅口令项提示）；邀请码配对 → 核对码 → 批准 → 完成 → 节点在线；
   v1 口令导入 → 在线；业务目标（`http://192.168.61.38:8080/` 应返回 Jenkins 登录页 200）；
   域名资源经映射 DNS 可用；撤销/关闭后无直连泄漏。
5. **故障**：断网/重启/崩溃/存储写失败；口令与 PIN 不进通知、日志、Bundle；诊断页无异常码。
6. **跨平台**：Windows 粘贴导入与“发现→加入”配对；Windows 防火墙下的发现。
7. **发布矩阵（T09/L5）**：Android 10/14/16、4 KiB/16 KiB 页、锁屏/Doze/厂商后台、覆盖升级、外部签名与干净来源收据。

### 八点一、真机联调后的最后一轮修复（2026-11-29）

用户在真机上完成主机分享、发现、配对与接收端导入后，按现象修掉的问题：

| 现象 | 根因 | 修复 |
|---|---|---|
| 点“发现同事的分享”打不开（一闪即关） | 上次配对成功的 `relay.pair.finish` 结果仍留在操作历史里，新页面挂载即被当成“刚完成”关闭 | 页面只认自己发起的那次操作（按操作 id）；导入页同理 |
| 配对后的节点名是 IP，对方请求列表显示的是对方自己的名字 | `HostName`（写进口令的分享名称）传了 IP，`Name`（本机设备名）传了对方的分享名 | `HostName` = 发现名称；`Name` = 手机型号（`Build.MODEL`） |
| v1 口令能覆盖 v2 配对节点 | 缺少版本判断，导入同时把设备私钥换成了分享级令牌 | `relayImportDowngrades`：v1→v2 拒绝（`already_paired`）；v1→v1 更新、v2→v1/v2 允许（升级/更新）；发现列表与预览都提示 |
| 导入成功后页面不关、重复导入无提示 | 页面停在成功提示上；粘贴时不做任何检查 | 解析预览（名称/地址/凭据类型/指纹）+ 自动关闭 + 已添加提示/配对节点禁止覆盖 + 按钮文案区分 |
| 连接前出现红色“自动更新接管失败：stale” | 配对/导入提交配置后 revision 前移，自动接管用旧 revision 准备被判 `stale` | `stale` 视为自愈竞争：不记诊断、不显示，下一轮自动重试；真失败仍提示 |
| 重新导入/配对丢失 `pairingUnconfirmed`/`historyInitialized` | 重建 `relay` 对象覆盖了旧标志 | 保留已有标志；只有全新的 v2 节点才标记未确认 |

当前门禁：Go 38 个包通过（含 androidcore 的发现/配对/导入/写入路径测试），JVM **90/90**，lint 与两种 APK 通过。
仍未执行的是 T09/L5 发布矩阵、Windows 侧互通与 T11 的映射 DNS/重叠网段实机验收。

### 八点二、最终设备验收（2026-11-29 深夜，NX721J / Android 14）

同一次会话里完成了主机侧与接收端的实机验证：

| 项目 | 证据 |
|---|---|
| 主机监听 + 业务链路 | 分享 `192.168.1.101:34355`；Linux 客户端 `relay.Diagnose` 五段全绿（29 条资源，业务目标可达），`GET /login` 返回 200（Jenkins 登录页），`GET /` 为 403 + 跳转 |
| mDNS 发现（开发机接收） | 开发机同时看到 `测试安卓 1`（本机手机，`pair=true`）与 `申万测试`（另一台主机，`pair=true`），地址/端口/分享 ID 正确 |
| 接收端在线（手机 → `192.168.1.100`） | 已配对的 v2 节点点击连接后进入“内网接管已启用”；`relay-known/<id>.json` 写入；配置中 `pairingUnconfirmed` 被清除、`historyInitialized=true`；诊断仅 `point.connect · accepted` |
| 接收端 TUN（T11 核心链路） | `ip route` 中 `tun1` 承载 **2161 条**来自分享的资源路由（table 1620），说明接收端会话的资源进入 VpnService 捕获计划 |
| Windows 主机 → Android 接收端业务（T11） | `申万测试` 的分享主机是 **Windows**（`192.168.1.100:58033`，v2 配对）。手机连上后，浏览器经 `tun1` 打开该分享授权的内网页面 `http://192.168.132.16:9011/epspi/login`（该地址在分享的 77 条 IP 规则内、`ip route get` 指向 `tun1 table 1620`），登录页正常渲染 |
| 附注 | `192.168.61.38`（Jenkins）**不在**该 Windows 分享的资源里，经手机访问时不属于这条分享的授权范围；此前的主机侧 Jenkins 验证走的是手机自己的 EasyConnect 网关 |
| 设备回归 | 默认 3 类 **31/31，0 跳过**；分享/网络类 **4 通过 + 1 跳过**（跳过项需要另一台主机同时在分享） |
| 启动诊断 | 新进程 **0 条**（已修：LanMonitor 初始代次 0 不再上报） |

同轮修复（均已安装并有单测）：

1. `saveRelaySnapshot` 现在与桌面一致：写入历史后 **即时 seed 保护门**、持久化 `historyInitialized` 并清除 v2 的 `pairingUnconfirmed`；历史写失败/来源过期按桌面语义处理（block 或丢弃）。
2. `appcore.Service.SyncConfig()` 接到 `snapshot.get`：宿主侧适配器（历史标记等）直接写存储后，applied revision 会在下一次快照追平，否则接管会一直卡在“未就绪/已更新”。
3. `stale` 接管竞争静默重试（不记诊断）；`share.candidates` 的初始代次 0 不再上报。

仍未执行：T09/L5 发布矩阵（Android 10/16、4/16 KiB、Doze、升级/签名）、Windows 侧互通、T11 的域名/映射 DNS 与重叠网段实机矩阵。

### 八点三、T09/L5 部分矩阵（2026-11-29，NX721J / Android 14，4 KiB 页）

可本机执行的部分：

| 项 | 方法 | 结果 |
|---|---|---|
| 覆盖升级数据一致性 | `adb install -r` 同一构建前后对 `no_backup/app-core` 与 `no_backup/secret-vault` 全文件做 SHA-256 对比 | 8 个文件（配置、分享身份、设备表、归属历史、两个 Keystore 密文、策略、安装标识）**逐一相同**；升级后启动按策略把分享置为暂停，身份/端口/设备保留 |
| 息屏 90 秒 | 接收端在线时息屏（`Dozing`）后检查 | app-core 存活、`tun1` **2161 条**路由仍在、到 Windows 主机 `192.168.1.100:58033` 的会话仍为 ESTABLISHED |
| 强制深睡（Doze IDLE） | `dumpsys deviceidle force-idle` → 20 秒后检查 → `unforce` | 同上三项全部保持；前台服务仍为 `isForeground=true foregroundId=1` |
| 锁屏启动 | 设备带安全锁；core 在锁屏时停在“等待解锁手机”（`waitingForUnlock`），解锁后才启动 | 符合设计，不自动越过锁屏 |

本机无法执行、需另备条件：

| 项 | 缺什么 |
|---|---|
| Android 10 / 16 | 只有一台 Android 14 设备；模拟器跑不了只有 arm64 的 APK |
| 16 KiB 页 | 设备是 4 KiB 页 |
| 外部签名候选与签名校验 | 需要仓库外的 keystore 四件套 |
| 干净来源收据 | 当前工作树未提交，只能用 `-development` 收据（不等于发布证据） |
| 主机侧息屏（分享监听 + mDNS 在 Doze 下保持） | 见下方 2026-11-29 22:46 的补充测量（已执行） |

#### 主机侧息屏与 Doze（2026-11-29 22:46，分享运行中）

| 场景 | 监听 + 业务（开发机 `relay.Diagnose`） | mDNS 发现（开发机浏览 4 秒） |
|---|---|---|
| 亮屏基线 | TCP/TLS/认证/资源 全绿 | 看到 `测试安卓 1`（`pair=true`） |
| 息屏 90 秒（`Dozing`，light） | 全绿；手机侧 34355 仍 LISTEN、5353 套接字仍在 | 仍能看到 `测试安卓 1` |
| 强制深睡（`deviceidle force-idle`，`mState=IDLE`） | **全绿**（TCP/TLS/认证/资源均成功） | **0 个候选**（4 秒窗口内未收到通告） |
| 亮屏恢复 | 分享仍在运行（`paused=false`、端口不变、5353 仍在） | — |

结论：前台服务让**监听与业务在深睡下继续可用**；但**深睡时组播通告不可靠**，发现列表不可作为“对方一定在线”的依据。这与计划“不做常驻唤醒锁”的取舍一致：接收端应按 TTL 过期处理，并用分享口令作为兜底；不为此增加唤醒锁。锁屏 30 分钟内的 light Doze 下发现仍可用。

### 八点四、发布前检查表（T09/L5 汇总）

| 项 | 结论 | 证据/缺口 |
|---|---|---|
| 覆盖升级数据一致性 | 通过 | 8 个私有文件升级前后 SHA-256 逐一相同 |
| 接收端息屏 90 秒 / 深睡 | 通过 | 核心、2161 条路由、到 Windows 主机会话均保持 |
| 主机侧息屏 / 深睡 | 通过（业务），发现降级 | 监听与 Diagnose 全绿；深睡下 mDNS 通告收不到（不增加唤醒锁） |
| 锁屏启动 | 通过 | core 停在“等待解锁”，不越过锁屏 |
| Windows 作接收端 | 用户实机确认 | 未在本仓库设备上复现，按用户结论记录 |
| Android 10/16 | 不适用（缺设备） | 仅 Android 14；arm64-only 无法用模拟器 |
| 16 KiB 页 | 不适用（缺设备） | 设备为 4 KiB |
| 外部签名 / 干净来源收据 | 待材料 | 缺仓库外 keystore；工作树未提交，仅 `-development` 收据 |
| 域名 + 映射 DNS | 不适用（无样例） | 现有分享没有域名资源 |

