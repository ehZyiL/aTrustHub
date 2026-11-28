# Android 支持方案与实施计划

创建：2026-11-26。方案复核：2026-11-27；实施进度更新：2026-11-28。

状态：**W00–W12 功能已接入，W13 候选打包/收据/CI 已实现，W14 阶段评估已记录；完整验收尚未完成**。`android/`、`cmd/android-probe`、`cmd/app-core`、`internal/androidcore`、`internal/appcore`、`internal/coreipc` 已存在；`mobile/` 仅为 AAR 备选路径，未创建。Android 14 的 7 项基础设备用例与部分回归有证据，真实网关、双会话、Android 10/16 KiB、故障/恢复矩阵与测试签名仍待验，G0–G6 均未整体通过。进度以 [详细方案 §12](android-core-implementation-2026-11-27.md#12-mvp-后的重构边界与开工清单)、[W13](android-w13-delivery-2026-11-28.md) 和 [W14](android-w14-refactor-evaluation-2026-11-28.md) 为准；用户本轮暂停新增测试，继续实现收尾。

本文主体保留初次分析的基线、目标与接口草案，不将其中“拟定”当作当前未实现。具体执行顺序、R1–R5 调用点迁移、W00–W14 工作包、门禁和回退，见 [最小重构与 Android 详细实施方案](android-core-implementation-2026-11-27.md)。两个参考项目源码分析、桌面端也可采用的优化及重构优先级，见 [参考项目分析](android-reference-projects-2026-11-27.md)。既有 P2/P4/P5/P6 状态以 [组件边界计划](component-boundaries-2026-11-26.md) 为准。

## 1. 建议与交付范围

建议采用 **Kotlin + Compose 原生界面、VpnService 管理系统 VPN、独立 Go app-core 复用多网关核心**。以 PureConnect 的进程承载方式为参考，采用 Cedar17 的生命周期、认证恢复和加密存储设计。保留 gomobile AAR 作为替代承载方式，在 A0 验证 APK 安装后的 exec 能力后锁定路线。

选择独立进程的理由是现有 EasyConnect Worker、P5 组件进程和严格出口契约可继续使用，故障所有权也比较清晰。**不以减少 Go runtime 数量、降低内存或“gomobile 不支持 replace”为选型理由**；这些说法没有得到当前证据支持。

首批验收范围：

- 同时保持多个 aTrust / EasyConnect 接入点，统一资源归属和代理入口；至少验证两个并发网关及重叠资源，不缩减成单账号客户端。
- 一个 Android VPN 接口承载全部选定会话；IPv4 TCP/UDP、资源分流、域名映射、离线与撤销保护。
- 密码、验证码、短信/TOTP/RADIUS，以及现有企业微信/SSO 能力的移动交互适配；按协议和网关列明已验证的认证方式。
- 应用级选择、通知与后台服务、网络切换恢复、凭据及会话加密保存。
- 可安装的签名测试 APK、固定构建输入、测试报告和回退说明。

首版不包含桌面清理/提权助手/系统代理/托盘；LAN 分享与发现后置。IPv6 内网转发、iOS、Play 商店发行流程后置。暂不支持的能力必须在能力快照中明确返回；不得悄悄更换登录方式、协议或出口。

拟定最低 Android 10（minSdk 29），正式首包 arm64-v8a，x86_64 作为模拟器辅助目标。首轮 compileSdk/targetSdk 以 API 36 为验证基线，A0 按实际 SDK、前台服务和目标设备验证后锁定到构建输入；这里不声称 API 36 是当前最新版本，也不承诺尚未测试的低版本/32 位 ABI。

## 2. 当前代码基线与原文纠正

| 项目 | 2026-11-27 核实结果 |
|---|---|
| 产品分支 / 提交 | `refactor/component-boundaries@4e27f0e87fa54c65ec450c528def580d305674d5` |
| 内核真源 | 已初始化的固定子模块 `third_party/zju-connect@5929e30fd988f7e3efd3fbbbfffc7a7087e26f44` |
| 构建环境 | Linux/amd64，Go `1.27.4-X:nodwarf5`，`GOWORK=off`；与 `packaging/build-inputs.json` 的 Go 版本一致 |
| 桌面入口 | `cmd/connect-hub/main.go` → `internal/desktop`，根目录已无 Go 主程序 |
| aTrust | `internal/vpn/zju.go` 进程内协议客户端 |
| EasyConnect | `internal/vpn/easyconnect.go` 每会话启动独立 Worker；不是单一 Manager 内的纯进程内实现 |
| Worker / 组件 | Worker IPC v7、单行 JSON、2 MiB 读取上限；`internal/components` 是另一套 64 KiB 组件控制契约 |
| 产品成熟度 | 仓库 README 明确当前分支主要实测 EasyConnect，aTrust 尚缺实机回归；Android 两种协议均待真机 |

原文中影响实施的错误与修正：

| 原说法 | 修正及依据 |
|---|---|
| `go build ./internal/...` 全部通过 | P6 后该集合含 `internal/desktop`，本次 Android 编译实际失败于 purego；应构建明确的核心包集合及未来无头入口 |
| `go build .` 是主程序检查 | 当前应检查 `./cmd/connect-hub`；它在 Android/CGO=0 下失败，不能把 MyGo 桌面 UI 直接打成移动端 |
| AAR 因 replace 被 P4 硬阻塞 | P4 已完成固定子模块归并；Cedar17 禁止 replace 来自其自有脚本，不能视为 gomobile 的普遍限制；本项目 AAR 仍需实测本地替换和生成模块 |
| 复用“v7 长度前缀 JSON” | 实际是 `json.Encoder.Encode` + `bufio.Scanner` 的单行 JSON；二进制长度字段用于 UDP 数据帧等场景 |
| B 必有两个 Go runtime，A 只有一个 | Kotlin 本身没有 Go runtime；保留现有连接器时，两者通常都是一个 Manager runtime + N 个 EasyConnect Worker runtime |
| TUN fd 默认阻塞 | Android 官方默认非阻塞；Cedar17 主动 `setBlocking(true)` 后在 Go 里改回非阻塞。我们显式设为 false，并在接收端校验/设置 |
| 同时设置 allowlist 和自身 disallowlist | 同一个 Builder 两者互斥，会抛异常；两种应用选择模式分别设计，见 §5.2 |
| 传 socket 整数即可 protect | fd 编号只对所属进程有效；跨进程必须传真实 fd 副本并等待保护完成 |
| 核心挂掉也绝不直连 | 仅在 TUN/路由仍有效时可由应用保证丢弃；服务进程死亡、VPN 被撤销后的系统行为需要单独说明，强保护依赖系统 lockdown 模式 |

官方平台依据见 §10；参考项目的固定提交、文件位置和证据见配套分析。

## 3. 可复用边界与必须补齐的部分

| 当前代码 | Android 使用方式 / 缺口 |
|---|---|
| `internal/model`、`internal/routing`、`internal/netpolicy` | 复用配置和纯决策；不要在 Kotlin 重写网关归属。ResourcePrefixes 当前限制 IPv4、最多 1,048,576 地址和 2,048 CIDR，首版保留限制 |
| `internal/vpn.Manager`、`internal/vpn/contract` | 复用多会话、代次、资源版本、严格 TCP/UDP；增加平台依赖注入及移动生命周期装配 |
| `internal/packetstack` | 已有 Device 读写接口及 MTU=1400；新增 Android fd 设备和 DNS handler，不移动 Linux 助手实现 |
| `internal/dnsmapping`、`internal/vpn/dns_route.go`、`dns_alias.go` | 复用归属选择、合成地址、发布确认和会话失效语义；新增 TUN 内 DNS 入口和公网 DNS 出口 |
| `internal/components` | 复用握手/实例/请求/游标的约束，移动控制协议独立版本化 |
| `internal/workeripc`、`internal/vpn/easyconnect.go` | 保持 Worker v7；Android 必须额外打包 Worker 并注入绝对路径，不能继续按桌面 `core/` 相对目录查找 |
| `internal/vpn/zju.go` | 内核的 UnderlayDialer 已是接口，但 Hub 的 ZJUOptions 和 zjuSession 仍直接依赖具体 underlay；需要最小工厂/生命周期接口 |
| `third_party/zju-connect/internal/desktop/run.go` | Worker 上行也直接创建 underlay；必须另作 Android 适配并固定新的 fork 提交，不能只保护 Manager 一侧 |
| `internal/store` | 配置原子存储、SessionSecrets 可复用；Keystore 宿主桥与会话文件存储接口尚缺 |
| `internal/localapps/takeover` | 可参考控制器的启停和代次规则；不导入桌面应用启动、cgroup、systemd 等实现 |
| `internal/relay/process` | 参考进程监管、控制/数据通道分离；不直接加载整个 relay 服务做 Android 核心 |
| `internal/desktop` | 保留桌面页面。按功能提取所需应用服务，不把整个 app 状态导出给 Kotlin |

当前 `internal/packetstack` 使用 metacubex/gvisor，VPN 内核使用 gvisor.dev/gvisor；依赖图确实包含两套网络栈。是否统一必须先量化 APK/堆/吞吐成本，再单独处理，不阻塞首个连通版本。

## 4. 承载路线与目标结构

### 4.1 两条路线

| 维度 | A：gomobile AAR | B：独立 Go 进程（建议） |
|---|---|---|
| 系统接入 | Kotlin VpnService 同进程调用 Go；也可后续置于 Android 专用服务进程 | Kotlin VpnService 启动并监管 app-core |
| 控制 | 小接口 + 版本化 JSON/byte[] + 回调 | stdin/stdout 单行 JSON |
| TUN | 同进程 fd 所有权转移/复制 | Unix socket + SCM_RIGHTS 复制 fd |
| 上行保护 | 同进程可以直接调用 protect；额外 Worker 仍需要专门处理 | UID 排除可先覆盖全部同 UID 子进程；精确保护需要 SCM_RIGHTS RPC |
| 工具链 | SDK/JDK/NDK、pin x/mobile、R8/JNI 规则；replace 可行性需验证 | arm64 纯 Go 核心构建不需 NDK；Android App 仍需 SDK/JDK/Gradle，其他 ABI 单独核实 |
| EasyConnect | 继续打包独立 Worker；改为进程内连接器是另一项重构 | 继续打包独立 Worker，保持现有隔离 |
| 崩溃 | 同进程 Go 崩溃影响所在 Android 进程；独立服务进程可隔离 UI | core 崩溃不直接带走 Kotlin Service，Service 可保留 TUN |
| 主要未知 | Go 1.27.4 + 固定 x/mobile + 本仓库两处本地 replace 的真实 AAR 构建 | 目标 ROM 的 nativeLibraryDir exec、子进程监管、fd 通道、安装后权限 |
| 决策条件 | B 的 exec 无法覆盖目标设备时评估；不承诺 A 能消除现有 Worker 的 exec 需求 | A0 的安装/启动/停止门禁通过后确定为实现路线 |

如果目标设备完全禁止 Worker exec，两个承载方案都需要把 EasyConnect 的可停止 session 工厂提取为库；不能仅将 B 改成 A 就宣称解决。

### 4.2 B 的拟定结构与所有权

```text
Compose UI / ViewModel
        │ Android 本地服务接口：快照、命令、认证 challenge
        ▼
VpnService（前台通知、系统授权、TUN 原始 fd、网络回调、Keystore）
        │ stdin/stdout：core 控制协议 v1（拟定）
        │ Unix socket：TUN fd / 可选 protect fd RPC
        ▼
app-core（Go）
        ├── appcore：配置应用、登录交互、快照、生命周期
        ├── vpn.Manager：多网关归属、资源版本与严格出口
        ├── androidcore：fd Device、TUN DNS、路由快照
        ├── aTrust session：进程内
        └── EasyConnect Worker × N：独立进程、原有 v7
```

拟定路径：

```text
cmd/app-core/                    无头入口，stdout 只输出协议
internal/appcore/                UI 无关应用服务，供移动壳及未来桌面复用
internal/coreipc/                移动控制协议、边界校验与测试
internal/androidcore/            Android fd 与数据面适配，平台实现独立文件
android/                        Kotlin/Compose App、VpnService、Gradle
mobile/                         仅选择 A 时增加薄绑定层
```

core 控制协议与 Worker v7、components v1 是三个边界；复用校验模式，不把新消息塞进生成的 Worker 协议。

- 控制消息拟定包含 protocolVersion、instanceId、requestId、sequence、generation、resourceVersion；hello 声明精确能力，未知主版本拒绝。
- 常规控制上限采用 components 的 64 KiB 预算。资源快照/图片分块：拟定每块原始数据最多 32 KiB，单对象最多 64 块/2 MiB、最多两个并发重组、30 秒总期限，超限明确失败；JSON/base64 后仍须符合单消息上限。这是新协议预算，不能假定 Worker 的 2 MiB 自动适用。
- 命令包含登录/回答/取消、断开/登出、配置应用、快照、TUN 准备/提交/撤销。日志与统计采用有界队列，慢 UI 不阻塞拨号或停止。
- Service 持有控制管道；Activity 解绑不关闭 core。Service 退出后 stdin EOF 终止 core；core 退出时其 Worker 必须回收，验证父进程死亡及继承管道场景。
- 仅在启用 VPN/代理且有任务时运行；关闭后等待回收。对连接核心的停止不能套用“UI 一关就退出”的桌面任务模式。

## 5. 数据面与平台规则

### 5.1 fd、TUN 与原子更新

Service 保留 `ParcelFileDescriptor`，通过 SCM_RIGHTS 给 Go 一个副本；双方各自且仅关闭自己的描述符。Service 可在 core 崩溃时维持 TUN 和路由，使命中路由的包无法落回物理网络；恢复有界，超时保持故障状态或由用户明确停止。

fd 通道必须校验 peer UID、实例/请求/代次、一次性随机令牌、最多一个 fd、30 秒总截止时间；拒绝重复或迟到提交，关闭多余 fd。抽象 socket 名字本身不是认证。Android 设置 `setBlocking(false)`；Go 在 `os.NewFile` 前设非阻塞及 close-on-exec，验证 Close 可唤醒读写，无忙轮询。

路由准备快照包括接口地址、MTU、DNS、资源/历史保护前缀、合成地址池、应用选择和版本。Builder 参数应用失败即整体失败，不能跳过一条路由继续宣布连接。TUN ready 只表示 fd 接收成功；会话、DNS 和包处理均就绪才显示运行中。

单个系统 TUN 使用独立虚拟接口地址，不直接采用某个网关 ClientIP 作为多网关公共身份；核心为每条连接选择对应会话。接口地址、DNS 地址、合成池与物理 LAN/网关资源范围冲突时换用可用保留段或明确失败，不能靠覆盖路由掩盖冲突。

路由改变需重新 establish；先准备新快照，切换成功后排空/关闭旧 fd。新接口成功建立即停用旧接口；之后交付 fd 或启动数据面失败，需保留新接口进行捕获保护，不能假定仍持有旧 fd 就能自动回退。撤销或下线时保留已知资源的捕获路由和拒绝规则，不能简单删路由让旧资源直连。继承 `WithCapturedOwnership` 的历史归属与代次保护，详见 [详细方案 §7](android-core-implementation-2026-11-27.md#7-a2vpnservice-数据面与严格路由)。

### 5.2 应用选择与上行出口

首个 B 版本拟采用 PureConnect 使用的自身 UID 排除方案，本项目可用性仍须通过 A0/A2：

| 模式 | Builder 使用方式 | 语义 |
|---|---|---|
| 全部应用 / 排除若干应用 | `addDisallowedApplication(自身包名)`，再加用户排除项 | core 和同 UID Worker 绕过 TUN；本 App 的内置网页/探测也绕过，需明确展示 |
| 仅选定应用 | 只用 `addAllowedApplication`，不把自身加入名单 | 自身和未选应用走物理网络；不再调用 addDisallowedApplication |
| 需要接管本 App 自身 | 后续启用精确 socket protect | 必须覆盖所有上行/解析/重连入口；不能继续依赖自身排除 |

UID 排除是首版明确的策略，失败即停止准备，不作隐式 fallback。跨进程保护如实施：Go 在连接前通过 SCM_RIGHTS 复制真实 socket 给 Service；Service 对该副本 protect，返回确认后 Go 才 connect，随后各关各的副本。失败/超时拒绝该拨号；禁止把 JSON 中的 fd 数字直接交给另一进程。

上行适配覆盖 aTrust、EasyConnect Worker、网关域名解析、隧道重连、公网 DNS 和允许的直连出口。即使自身已排除，Go 的默认接口发现与 Linux BindToDevice 仍须绕开；不能沿用桌面自动探测后依赖权限碰巧成功。

`DialCaptured` 当前要求可信原出口上下文；Android handler 必须注入受控原出口，严格区分公共目标和网关所属目标。公网直连能力不得成为内网失败的替代路径；UDP 没有可信直连适配时明确拒绝该分支。

### 5.3 DNS、IPv6 与权限

DNS 采用 TUN 内虚拟地址，不绑定 Android 系统 53 端口。DNS 地址及合成池加显式路由，不能仅调用 addDnsServer。处理 UDP/TCP 53、截断响应、缓存、并发上限和超时：

1. 内网域名先由 Manager 决定唯一会话；复用 mapped DNS、发布确认和当前代次/资源版本检查。
2. 离线、冲突、已撤销内网域名返回明确 DNS 失败，不能送公共 DNS。
3. 公网域名通过显式物理网络解析器；在 VPN 建立前取得真实网络 DNS，切换后更新，禁止指回自身虚拟 DNS。
4. Fake IP 回答必须先提交映射再返回；旧地址不能跨会话代次被重新解释为其他资源。
5. MVP 仅 IPv4 栈；VPN 作用范围内暂不允许 IPv6 绕过，Builder 不调用 allowFamily(AF_INET6)。IPv6-only/NAT64/Private DNS/应用自带 DoH 单独验收；无法捕获的应用自带 DNS 不宣称可强制内网解析。

Android 每个用户/工作资料同时只有一个活动 VPN；“多网关”在 core 内复用这一个 TUN，与 Clash 等其他 VpnService 不能同时独立激活。应用选择是包/UID 级策略，不等价于桌面的可执行路径/cgroup；包卸载、工作资料和共享 UID 需独立处理。广泛包可见性权限是否需要，在实现应用选择时评估，不默认照搬 QUERY_ALL_PACKAGES。

### 5.4 前台服务、恢复与保护边界

Android 14+ 需明确 FGS 类型、权限与启动路径。两个参考项目均用 specialUse；首个测试包采用同样声明并补充 PROPERTY_SPECIAL_USE_FGS_SUBTYPE。官方也允许符合条件、已在系统设置中配置的 VPN 使用 systemExempted；不能只因继承 VpnService 就假定符合。A0 验证手动授权、通知拒绝、系统重启入口；最终类型及合并后的 Manifest 纳入构建收据。

- 手动启动先完成 prepare 授权；Service 及时前台化，网络准备在后台执行。
- 手动启动采用 START_NOT_STICKY；系统 Always-on 无手动标记入口单独恢复，符合条件时采用 START_STICKY。二者不等于保证被杀后必定恢复。
- UI 关闭/重建只重新订阅状态；onRevoke、用户停止、Service 销毁和 core 失败分别处理，首次根因不被普通 stopped 覆盖。
- 网络指纹只关注有效物理上行；1.5 秒稳定窗口作为初始可调值。无网络等待，有网络按代次重建；避免 Kotlin 和 Manager 同时各自无限重试。
- 后台恢复遇到验证码/SSO 或不可解密凭据时进入 waitingForAuthentication，通知用户到前台处理，不盲目重试。

保护承诺分层：会话失效/资源撤销且 TUN 仍在，由应用严格拒绝；单独 core 死亡由存活 Service 保留接口；整个 Service 进程死亡或系统撤销后，Android 会移除接口、恢复网络。要覆盖后者需系统 Always-on + “阻止未使用 VPN 的连接”，且需验证它与资源分流、应用排除的兼容性；首版不宣称提供已验证的 lockdown 支持。

## 6. 凭据、认证与配置

Keystore 保存不可导出的加密密钥，密码/TOTP/cookie/会话快照存入 AES-GCM 加密文件及 noBackupFilesDir；Keystore 不是任意字符串数据库。

现有 SecretStore 只覆盖密码/TOTP 等，`vpn/zju.go` 的 readClientData/writeClientData 仍直接读写 JSON。只接入 SecretStore 不足以保护会话；A1/A3 必须同时抽取会话状态存储接口，由宿主加密读写，含 EasyConnect 未来恢复材料。

- Kotlin 独占密钥操作；Go 通过有界宿主请求使用秘密/会话状态，避免在 core 复制一份明文长期缓存。登录期临时值不写参数、环境变量或日志。
- 密钥暂不可用、存储 I/O 失败、损坏密文、服务端会话失效分别处理。写入失败对齐 ErrSecretNotPersisted，允许用户知晓仅本次使用；不得静默创建明文文件。
- disconnect 保留可恢复状态，logout 删除指定接入点认证状态；不能按 Cedar17 的单账号全局清空逻辑操作多个网关。
- 配置由 core 单点归一化/写入，Kotlin 用命令修改；导入保留无法执行的桌面配置并显示原因，不启动桌面程序、不删除凭据。
- Android 认证宿主实现 Credentials 的 Challenge/PromptCode/ExternalLogin；密码、验证码先做通，再补企业微信二维码/浏览器回调。
- SSO 首先核对网关回调能力，再选 Custom Tabs/App Links/受限 WebView；桌面 CDP、本地企业微信进程/端口检测不可照搬。严格绑定接入点、attempt/challenge ID、回调目标及取消状态。
- UI 仅在用户操作时申请系统权限；不以裸协议错误或日志文字驱动页面状态。

## 7. 分阶段实施计划

估算基于一名熟悉 Go/Kotlin 的开发者、可用 SDK 和两种协议测试账号。详细方案补全认证预探测、全部会话存储调用点、配置提交和 Worker 生命周期后，将 A1 拆为 A1a/A1b，合计更新为 **29–44 人日（约 6–9 个工作周）**，已含 R1–R5 必要重构与联调，不另加一轮 Hub 重构。预留约 20% 风险余量时预算为 35–53 人日，不是承诺日期；设备/账号等待及路线改选另计。A3/A4 可在接口固定后交叠，单人实施不因此减少工作量。估算变化和工作包见 [详细方案 §2](android-core-implementation-2026-11-27.md#2-阶段依赖工作量与交付点)。

| 阶段 | 依赖 / 人日估算 | 任务与产物 | 完成门禁 |
|---|---|---|---|
| A0：路线实证与平台边界 | 无；3–5 | 最小 Android 壳；打包并运行固定 Worker/探针；fd 复制和关闭探针；SDK/FGS/16 KiB 检查；逐文件平台清单；锁定 B 或记录改选 A 的证据 | 至少 Android 10 与一个 Android 14+ arm64 真机安装/exec/停止通过；无法满足时不推进 B 为既定实现 |
| A1a：必要核心重构 | A0；6–9；无设备依赖的宿主契约可提前 | R1–R5 上行/会话存储注入、配置提交与凭据服务、Worker 路径及平台隔离；保留桌面兼容入口 | 上行覆盖认证发现/探测和 Worker；存储覆盖全部 Manager 调用点；桌面回归与平台依赖门禁通过 |
| A1b：无头应用服务与双协议接入 | A1a + A0 路线门禁；3–4 | coreipc/app-core、Android 进程监管、宿主内存存储、最小调试界面 | 宿主替代客户端验证混版本拒绝、超限/取消/EOF；真机双会话及 UI 重接；子进程退出；不依赖 MyGo 或桌面捕获包 |
| A2：VpnService 数据面 | A1b；6–9 | fd Device、packetstack handler、双协议 DNS 映射、路由事务、历史保护、两类应用选择、上行回环控制 | 真机 IPv4 TCP、能力支持的 UDP、DNS TCP/UDP、多网关重叠资源、离线/撤销拒绝、上行不回环，core 崩溃仍保护已捕获资源；缺失能力明确拒绝 |
| A3：安全保存与恢复 | A1b，联调接 A2；4–6 | Keystore + 会话密文、配置导入、网络指纹、前后台恢复、Always-on 入口和认证等待 | 无明文 cookie/密码；密钥不可用明确失败；Wi-Fi/蜂窝切换、UI 退出重进、进程死亡/重启与状态恢复通过；lockdown 若未过则不标支持 |
| A4：原生 UI 与完整认证 | 骨架在 A1b，接口后与 A2/A3 交叠；4–6 | 接入点 CRUD、并发连接、资源/路由视图、状态/日志、应用选择、验证码/企业微信/SSO | 每协议/认证方式独立列证据；后台 challenge 交前台；旋转/重开不重复登录；旧 attempt 不更新新 UI |
| A5：发布验证与资源基线 | A2–A4；3–5 | 固定构建输入、签名测试 APK、SBOM/来源与许可材料、设备矩阵、回退说明 | Release 构建/安装/升级/卸载；十轮启停无持续任务/fd 增长；目标设备网络验收；未测项显式保留 |

### A0 平台审计的实际边界

本次枚举到产品 `*_linux.go` 非测试文件共 44 个：capture 25、localapps 5、resolved 1、desktop 13；内核另有 5 个。文件后缀/标签的选择必须用 GOOS=android 的 go list 核对，不能按数量批量替换。

- [ ] 保留通用 syscall/clock 等确实适用 Android 的实现，例如核对 Worker 的 alias_clock_linux.go。
- [ ] 桌面 Linux 专属实现仅在进入共享依赖时加 linux && !android，并配套 other/android 实现与测试；避免排除 Linux 后制造缺符号。
- [ ] 对 `internal/vpn` 和 Worker 的上行选网/绑定作明确 Android 分支，不依赖 SO_BINDTODEVICE 权限。
- [ ] 移动入口依赖图不得包含 MyGo、purego、capture、wincapture、resolved、localapps 桌面运行时、cleanup service、relay 服务实现；允许需要的轻量 contract。
- [ ] 不为编译 Android 而新增 `internal/desktop/platform_android.go` 空壳。未来平台能力表在 appcore 定义，桌面 supportsResourceTUN 的改进单独处理。
- [ ] CI 增加明确核心包构建、Android Worker 构建、依赖黑名单、协议生成一致性；A1 后以真实 app-core 入口替代静态包集合。

各阶段按“契约/实现 → 验证 → 记录”独立提交。未验证的检查项不勾选；实施记录使用实际日期。业务改动、纯移动文件和桌面重构分开，均可独立回退。网络接管回退必须先明确停用/恢复，不能发生失败后自动切换直连。

## 8. 验收矩阵与资源指标

| 场景 | 必须观察的结果 |
|---|---|
| 密码/验证码取消、登录失败、混版本 | 有限时间收敛；无半准备客户端、未回收 Worker 或遗留 fd |
| 两个网关并发、重复 IP/域名 | 复用 Manager 的冲突/显式绑定语义；DNS 与连接归同一会话，不能选错网关 |
| offline / 删除网关 / 撤销权限 / 旧 Fake IP | 当前流与新连接拒绝或按现有授权语义撤销；历史保护前缀仍捕获；不退回公网/物理 DNS |
| fd 重复/超时/多余 fd/错误 peer | 拒绝、关闭副本，旧代次不能启动栈 |
| Worker/core 崩溃 | 上报准确故障；子进程回收；Service 保留 TUN 时已捕获目标不可直连 |
| Service 被杀 / 系统撤销 / 用户切换 VPN | 准确体现系统保护边界；单独验证 lockdown，未通过不得宣传全程防泄漏 |
| Wi-Fi ↔ 蜂窝、断网、休眠/唤醒、IPv6-only | 去抖、有限恢复、无上行回环；不支持场景明确错误 |
| 全应用/选定应用/排除应用 | Builder 列表合法；包卸载可恢复；未选应用按设计直连；自身绕过行为明确 |
| DNS TCP/UDP、Private DNS、DoH | 确认真实查询/数据路径；内网失败不公共回退；无法接管的加密 DNS 记录限制 |
| 后台验证码、密钥失效、Always-on 冷启动 | 通知进入前台或明确等待；不静默丢凭据、不反复自动提交 |
| UI 关闭、旋转、重开 | Service 会话连续；重新订阅快照，无第二套登录/恢复循环 |
| 安装/更新、4 KiB/16 KiB 页设备 | 实际提取路径/ABI/ELF 可运行；升级迁移不丢配置，不能只凭编译通过 |

Android 记录 App + app-core + 全部 Worker 的 PSS/RSS、Java/Go 堆、CPU、fd、线程/goroutine、APK/安装体积和电量趋势；不使用 Windows Private Bytes/句柄作为 Android 指标。分别采样从未启用、未登录、单/多网关空闲、传输、断开 60 秒后，报告稳态/峰值。

首版资源硬门禁：十轮启停后无存活任务/子进程/未归还 fd；在相同预热条件下无持续增长。内存、重连时间和电量数值预算由 A0/A1 真实设备基线确定后再锁定，不虚构低内存承诺。

## 9. 本次实际验证与状态

以下为 2026-11-27 本机验证，均不是 Android 设备运行结果。先通过 git submodule update --init --recursive 初始化固定子模块；最初模块下载网络超时，缓存补齐后重跑得到最终结果。

```bash
# 通过：可复用核心包 Android arm64 构建
GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -mod=readonly \
  ./internal/vpn/... ./internal/packetstack ./internal/netpolicy \
  ./internal/dnsmapping ./internal/store ./internal/components ./internal/workeripc

# 通过：在产品根目录执行，现有 EasyConnect Worker 交叉编译
GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 \
  go -C third_party/zju-connect build -mod=readonly \
  -o /tmp/atrusthub-worker.android.arm64 ./cmd/connect-hub-worker

# 通过：共 10 个包，沿用已有测试；本次没有新增业务测试
GOWORK=off go test -mod=readonly \
  ./internal/components ./internal/workeripc ./internal/netpolicy \
  ./internal/dnsmapping ./internal/packetstack ./internal/store
GOWORK=off go test -mod=readonly ./internal/vpn/... ./internal/routing ./internal/proxy

# 预期失败：集合含桌面 UI，purego 报 undefined: cgo.Dlopen/Dlsym/Dlclose
GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -mod=readonly ./internal/...
GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -mod=readonly ./cmd/connect-hub

# 已核对：实际选入的 Linux 文件和核心依赖
GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 go list -mod=readonly \
  -f '{{.ImportPath}}: {{.GoFiles}}' ./internal/capture ./internal/localapps ./internal/resolved
GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 go list -mod=readonly \
  -deps ./internal/vpn ./internal/packetstack ./internal/store ./internal/components
```

实际 Worker 产物位于仓库外临时目录；file/readelf 显示 Android arm64 PIE、解释器 /system/bin/linker64、LOAD 段对齐 0x10000。此 ELF 检查不能证明 APK 安装、厂商 exec 策略或 16 KiB 设备运行通过。

核心依赖图没有 MyGo 或 Linux 捕获服务，但仍选入内核 platformdialer/bind_linux.go，并包含两套 gVisor；“编译成功”与“运行时可用”仍须分开。

| 项目 | 状态 |
|---|---|
| Android 方案、两个参考项目源码分析、可复现构建/测试核对 | 已完成 |
| A0–A5 产品实现 | A0 探针代码与 debug APK 已加入；G0 未通过，后续产品功能未开始 |
| APK、AAR 构建 / Android 单元与设备测试 | debug 探针 APK 已构建；AAR、单元/设备测试未执行，见 A0 记录 |
| 真实 aTrust / EasyConnect 网关、SSO、路由与保护验收 | 未执行 |
| 桌面业务、内核、构建流程修改 | 上述方案复核时未修改；后续 A0 已扩展统一构建的 Android probe 分支 |

## 10. 外部依据与关联文档

参考项目均以 2026-11-27 获取的固定源码分析，不据 README 的“支持”字样宣称本项目已验证：

- [Cedar17/zju-connect-android@a4d2d20](https://github.com/Cedar17/zju-connect-android/tree/a4d2d20f91a47bbd947b265a9bd4a21e9a4ce46d)：AAR、生命周期、认证与 Keystore。
- [Taocrypt/PureConnect@ed4499b](https://github.com/Taocrypt/PureConnect/tree/ed4499b67f4296fb3e7db4d32a437df37e8e7a24)：独立核心、fd 传递、打包与 attach。
- Android 官方 [VPN 开发指南](https://developer.android.com/develop/connectivity/vpn)、[VpnService.Builder](https://developer.android.com/reference/android/net/VpnService.Builder)：单 VPN、应用列表、非阻塞 fd、接口/路由与地址族行为。
- Android 官方 [前台服务类型](https://developer.android.com/develop/background-work/services/fgs/service-types)：specialUse / systemExempted 的权限与条件。
- Android 官方 [Android 10 行为变更](https://developer.android.com/about/versions/10/behavior-changes-10#execute-permission)、[16 KiB 页支持](https://developer.android.com/guide/practices/page-sizes)：可执行文件位置和发行门禁。
- Go 官方 [mobile](https://github.com/golang/mobile/tree/68735029466e0b69a0c5b27f4811255254750ac3)：AAR 生成和工具链；本项目绑定可行性仍由 A0 实测。

平台 API、FGS 和 gomobile 规则通过官方文档/源码及 Context7 检索核对；未在本机执行 SDK/NDK 构建。参考代码的来源、许可声明和对应源码材料纳入发行检查，具体见配套分析 §6。
