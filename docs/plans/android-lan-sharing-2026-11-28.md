# Android 局域网分享设计

日期：2026-11-28。状态：设计，未实施。前置工作见 [Android 易用性与设备验证](android-usability-2026-11-28.md)。

目标：手机把一个已经登录的网关分享给同一局域网中的 Connect Hub 设备。建议先实现 Android 分享给 Windows，再实现 Android 接收分享；热点透明转发独立评估。

## Windows 对照与边界

| 当前代码 | Android 复用方式 |
|---|---|
| `internal/desktop/lanshare.go`、`lanshare_view.go` | 单网关分享、真实运行阶段、邀请与设备管理流程，适配手机全屏页面 |
| `internal/desktop/relay_assembly.go` | 仅装配；Manager、授权和配置留在 core，relay 按需启动 |
| `internal/relay/controller.go`、`contract/controller.go` | Enabled 意图与 Running 事实分开，沿用停止预算和 cleanup_pending |
| `internal/relay/process/` | 版本化本机控制、TLS LAN 监听、导入会话、DNS-SD 和流回收 |
| `internal/relay/contract/pairing.go`、`process/pairing.go` | OPAQUE / Ed25519 v2：8 位邀请、5 分钟有效、最多批准 5 台，单独批准与逐设备撤销 |
| `internal/vpn/relay_share.go`、`relay/adapter/source.go` | 严格 Source 绑定网关、会话代次与资源版本，拒绝 direct、未知目标和其他网关归属 |
| `internal/store/relay_share.go`、`relay_devices.go` | 原子配置/设备表，秘密单独存储；保存失败不能报告批准成功 |

Windows 已使用可选 `connect-hub-relay` 子进程，不是早期的进程内实现。Hub 保留 Manager、秘密、配置和防火墙，relay 处理分享/导入和发现。参考 [P5 记录](p5-relay-process-2026-11-27.md)、[配对方案](lan-invitation-pairing-2026-11-27.md)。系统代理、UAC 和桌面防火墙助手不移植到 Android。

## 使用流程

### 手机作为主机

1. 在线连接卡的“更多”和内网服务页提供“分享此连接”，默认选中当前网关。
2. 选择实际 LAN 网卡；只有一项时预选，多项时明确选择。页面解释将分享此网关当前有效的全部 TCP 资源，包含用户停用应用后的结果。端口和发现名称放高级设置。
3. 点击“开始分享”，只在监听和严格 Source 都就绪后显示“正在分享”、实际地址和连接设备数。离线网关、无 Wi-Fi、端口冲突和组件不兼容有对应处理动作。
4. “邀请设备”临时展示邀请码与倒计时。另一台 Connect Hub 输入地址和邀请码，双方核对信息后在主机逐台批准。二维码作为后续便利入口，沿用已有协议，不包含网关密码或长效私钥。
5. 已配对设备可重命名、撤销；通知和运行页均能停止分享。停止终止全部分享流，手机本身的网关连接保留。

分享默认关闭。首版不在 Service 整体退出或手机重启后自动监听；保留网关/网卡偏好与配对身份，再次分享需点击开始。网关重连关闭旧流，重新取得 Source 后才能恢复服务。打开页面不启动分享。

### 手机作为接收端

连接页“添加”中选择“加入局域网分享”，先支持手工地址与邀请码，再增加发现。核对主机身份、等待批准后形成普通连接卡；显示来源主机、真实阶段和被撤销原因。

配对与手机应用接管分别验收。当前 `internal/androidcore/control.go` 拒绝 `lan_relay` 配置，`internal/vpn/localdial.go` 返回 `ErrRelayNotCapturable`。仅注册 connector 或展示配对成功不能提供 Android TUN 接管；必须单独实现严格 TUN、映射 DNS、资源撤销和历史保护。

## 架构

```mermaid
flowchart LR
    UI[手机页面] --> Service[Android Service：生命周期、网络、设备密钥]
    Service --> Core[app-core：Manager、配置、分享控制器]
    Core --> Worker[已有网关会话 / EasyConnect Worker]
    Core --> Relay[按需 relay 子进程]
    Relay --> LAN[指定 LAN 地址上的 TLS 监听]
    LAN --> Peer[已配对 Connect Hub 设备]
    Relay --> Broker[私有本机 broker：严格 Source]
    Broker --> Core
```

### 进程与生命周期

- 评估将 `cmd/app-relay` 构建为可选 `libconnect_hub_relay.so` PIE，通过 APK 原生目录执行。当前 Android 有 probe / core / Worker 三个原生产物；新增组件必须同步 buildtool、依赖审计、版本握手、摘要收据和安装后 exec / EOF 测试。
- 沿用 Windows 进程隔离；缺组件或握手失败明确报错，不静默回退进 core。Manager、网关凭据和配置留在已有边界；relay 仅获得必要参数和受限 broker 能力。
- 初期由现有 VPN 前台 Service 管理，只在有效网关会话存在时启动分享。Activity 退出不停止用户已开启的分享。系统撤销、Service/core 死亡、停止全部时关闭监听、存量流并回收子进程。
- share 操作绑定 operation / instance / generation / revision。迟到启动、批准、发现回调不可复活旧实例。清理超时保持 cleanup_pending，旧实例回收前不能重启。
- 不直接增加常驻唤醒锁。先测锁屏、Doze 和厂商后台策略；如确需锁，限定生命周期并验证释放与电量成本。

### LAN 与严格转发

- 新增 LAN 候选观察器。现有 `UnderlayMonitor` 选择最佳物理 Internet 网络，不能直接当 LAN 列表；局域网与网关上行可能是 Wi-Fi / 蜂窝两个不同网络。
- 首版仅接受非 VPN 的 Wi-Fi / 以太网 RFC1918 IPv4，绑定用户选择的具体地址，禁止通配、回环、蜂窝和 TUN 监听。沿用来源校验；路由器客户端隔离导致不可达时提示诊断，不修改系统路由。
- 监听绑定具体地址；接收端连接和发现按选定 Network，在连接前绑定 socket。禁止进程级 bindProcessToNetwork 把网关上行一同切走。自身 UID 排除继续保留；需要 protect 时核对返回值。原生 fd 绑定可行性在 L0 实测。
- Network handle、接口或地址变化均撤销旧实例与广播、关闭旧流；相同 IP 换网络也不能复用旧网络代次。
- 所有内网目标经 `AcquireRelayShareSource` 的 Snapshot / DialVPN / ExchangeDNS。复用拨号前后授权检查和资源更新撤销；禁止 direct、未知目标、其他网关和 relay 再分享，不产生公网出口或转发环。

### 协议、秘密与配对

- coreipc 保持本机 v1 / 64 KiB 与 2 MiB 对象，Worker 保持 v7；增加有界 share 状态、启停、邀请、批准、撤销命令。业务字节流不进入轮询 JSON。
- relay 独立版本协议和私有 loopback broker 保持；每进程随机能力令牌不暴露 LAN。只有 TLS 分享端口绑定 LAN。
- 配置存偏好、公钥设备表和身份引用；TLS 私钥、接收端 Ed25519 私钥由现有 SecretVault 加密保存，明确独立 scope 和配额，不假设所有 Android Keystore 原生支持 Ed25519。
- 新建配对仅用已有 v2、TLS 指纹绑定及限流，不增加手机专用明文 PIN 或长期通用 token。v1 历史导入策略另行处理。
- 邀请码只在显式创建响应与短期页面内存存在，不进入通知、诊断、Bundle、广播或一般快照。到期/取消/容量耗尽停止批准；设备记录持久化成功后才能报告批准成功。

### 发现与权限

- 首批手工地址配对即可完成闭环。后续用 Android NsdManager 对接 Windows 现有 DNS-SD 类型与 TXT 格式，广播仅含公开别名、ShareID、协议版本和地址。
- 浏览仅在加入页面运行；发布只跟随真实 Running。退出、停止、网络切换撤销对应任务，防迟到回调和名称冲突。若改用原生 mDNS，另行评估 MulticastLock，不并存两套实现。
- 当前 target SDK 36。Android 官方文档规定 target < 37 由 INTERNET 隐含授予 LAN 访问，不提前声明/请求 ACCESS_LOCAL_NETWORK；升到 target 37 时一起实现运行时申请、拒绝/撤销及监听清理。

## 阶段与验收

| 阶段 | 实现范围 | 通过标准 |
|---|---|---|
| L0 可行性 | relay 交叉构建/安装执行、指定 LAN socket、严格 Source 与当前 TUN 并存 | Android 14 → Windows 一条授权 TCP 流；公网/未授权目标拒绝；整个进程树资源基线和退出回收。底层所有权冲突必须先解决 |
| L1 分享主机 | 控制器、Service、监听、broker、状态和启停 IPC | 手工地址互通；停用/断网/进程死亡使新旧流失败；十轮启停 fd/任务归还；手机 VPN 回归 |
| L2 配对管理 | v2 邀请、核对、批准、密文身份、设备表、撤销、通知停止 | 到期/取消/错误 PIN/并发限流；写失败不批准；撤销终止对应流；重启身份保留且监听关闭 |
| L3 发现与日常体验 | NSD 互通、名称冲突、换网、锁屏、大字体 | 手工和发现都可加入；网络代次不混用；停止无残留广播；锁屏/蜂窝切换证据单列 |
| L4 Android 接收端 | connector、配置/秘密 scope、严格 TUN 与映射 DNS | Windows → Android、Android → Android 分别验证；全部/仅选择应用访问；撤销后内网不泄漏；禁止再分享 |
| L5 交付 | 升级/签名、兼容系统、资源/功耗曲线 | Android 10/14/高版本、4 KiB/16 KiB 与故障矩阵，记录每项通过/失败/跳过 |

首批建议交付 L0–L2：手机在已有 Wi-Fi 上向 Windows 分享单网关，手工邀请、批准、撤销与停止形成闭环。发现和 Android 接收端分别交付。

## 热点与其他后续项

VpnService.Builder.establish 返回应用读写的数据包接口，不提供热点 NAT 或其他设备流量透明接管。WifiManager.startLocalOnlyHotspot 创建的本地热点没有互联网访问，不能据此承诺系统热点流量自动经 VPN。

以后可单独验证“接收设备连手机热点，再运行 Connect Hub 加入分享”；自动创建热点涉及权限、机型并发能力及关闭行为。无需客户端的透明热点转发、UDP/IPv6 分享、公网中继、跨网段发现和资源子集均另立方案。

## 依据与状态

2026-11-28 经 Context7 核对官方文档：`developer.android.com/reference/android/net/Network`、`reference/android/net/VpnService`、`privacy-and-security/local-network-permission`、`reference/android/Manifest.permission`、`reference/android/net/wifi/WifiManager`、`develop/connectivity/wifi/use-nsd`。API 存在不代表本应用已兼容，设备结果由阶段验收确认。

本次仅交付代码对照、产品路径、架构和验收设计，未增加 relay 产物、LAN 监听、配对接口或分享开关。
