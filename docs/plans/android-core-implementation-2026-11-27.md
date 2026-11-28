# Connect Hub 最小重构与 Android 详细实施方案

日期：2026-11-27；进度更新：2026-11-28。状态：**W00–W12 功能已接入，W13 候选打包、收据与 CI 已实现，W14 阶段评估记录已完成；G0–G6 均未整体通过**。功能包括 R1–R5、Android 宿主、TUN、双协议映射 DNS、保护清单、应用选择、密文保存、恢复协调及 [W12 界面](android-w12-ui-2026-11-27.md)。已有 Go/桌面回归和 Android 14 基础设备结果见 [W13 记录](android-w13-delivery-2026-11-28.md)，静态采样及后续重构边界见 [W14](android-w14-refactor-evaluation-2026-11-28.md)；真实网关、完整设备/故障矩阵、签名发行和资源曲线仍待验。用户最新要求“先不进行测试，先实现后续任务”，本次仅收尾实现/文档和 W14 评估，不继续构建、安装或测试。以下接口草案保留规划语义，现有代码与阶段记录才是实现事实。

执行顺序：**A0 平台实证 → A1a 必要核心重构（R1–R5）→ A1b 无头核心与 Android 接入 → A2 数据面 → A3 恢复与安全保存 → A4 完整界面与认证 → A5 发布验收**。R8–R10 在 Android MVP 后单独决策。

本文细化 [Android 主方案](android-support-2026-11-26.md) 与 [参考项目分析](android-reference-projects-2026-11-27.md)。主方案维护目标架构、产品范围和既有验证结果；本文维护工作包、接口草案、提交顺序和完成门禁。三份文档有冲突时先修正文档，不凭编号把目标视作现状。

## 1. 关联文件与核实基线

### 1.1 已有文件

以下是实现前需要继续使用的代码依据，均为现有路径；未列出的拟定新文件见 §3。既有方案中的代码索引仍可用于追溯更完整的分析范围。

| 文件 | 已核实的事实 / 实现时用途 |
|---|---|
| [主方案](android-support-2026-11-26.md)、[参考分析](android-reference-projects-2026-11-27.md)、[文档索引](../README.md) | A0–A5、R1–R10 和产品能力边界 |
| [P1](p1-lifecycle-2026-11-26.md)、[P2](p2-contracts-2026-11-26.md)、[P4](p4-kernel-2026-11-26.md) | 沿用按需生命周期、独立契约、固定内核及逐阶段记录的模式 |
| [cmd/connect-hub](../../cmd/connect-hub/main.go)、[desktop/app.go](../../internal/desktop/app.go)、[desktop/README](../../internal/desktop/README.md) | 桌面入口与装配；移动入口不能依赖 MyGo |
| [desktop/config.go](../../internal/desktop/config.go)、[config_snapshot_test.go](../../internal/desktop/config_snapshot_test.go) | UI 线程发布配置、后台克隆读取和重新加载 |
| [desktop/credentials.go](../../internal/desktop/credentials.go)、[authentication.go](../../internal/desktop/authentication.go)、[authentication_test.go](../../internal/desktop/authentication_test.go) | 凭据选择和交互适配；桌面浏览器机制保留在宿主 |
| [desktop/relay_assembly.go](../../internal/desktop/relay_assembly.go)、[component_boundaries_test.go](../../internal/desktop/component_boundaries_test.go) | 可选连接器显式注册、应用装配及真实依赖图测试 |
| [vpn/zju.go](../../internal/vpn/zju.go)、[zju_login.go](../../internal/vpn/zju_login.go)、[easyconnect.go](../../internal/vpn/easyconnect.go) | 上行创建、认证发现、直接会话文件和 Worker 启动 |
| [vpn/manager.go](../../internal/vpn/manager.go)、[contract/session.go](../../internal/vpn/contract/session.go) | 会话真源、登录/断开/登出、持久化、现有交互与能力接口 |
| [vpn/routing.go](../../internal/vpn/routing.go)、[captured.go](../../internal/vpn/captured.go)、[route_events.go](../../internal/vpn/route_events.go)、[resources.go](../../internal/vpn/resources.go) | 严格出口、可信原出口、历史归属及只读资源快照 |
| [vpn/dns.go](../../internal/vpn/dns.go)、[dns_route.go](../../internal/vpn/dns_route.go)、[dns_alias.go](../../internal/vpn/dns_alias.go)、[localdial.go](../../internal/vpn/localdial.go) | DNS 会话选择、现有 Worker 映射与发布确认接口 |
| [dnsmapping/pool.go](../../internal/dnsmapping/pool.go)、[netpolicy/prefixes.go](../../internal/netpolicy/prefixes.go)、[packetstack/stack.go](../../internal/packetstack/stack.go) | 地址池保留、前缀容量、IPv4 包栈与先关设备的关闭约定 |
| [model/model.go](../../internal/model/model.go)、[store/store.go](../../internal/store/store.go)、[session_secrets.go](../../internal/store/session_secrets.go) | 配置模型、SecretStore、内存回退；Update 与 Save 当前是两个步骤 |
| [localapps/takeover/controller.go](../../internal/localapps/takeover/controller.go)、[components/contract.go](../../internal/components/contract.go)、[workeripc/protocol.go](../../internal/workeripc/protocol.go) | 所有权、取消和有界消息模式；不直接移植桌面运行时 |
| [内核 client.go](../../third_party/zju-connect/client/client.go)、[underlay/dialer.go](../../third_party/zju-connect/underlay/dialer.go)、[atrust/client.go](../../third_party/zju-connect/client/atrust/client.go)、[atrust/hub.go](../../third_party/zju-connect/client/atrust/hub.go) | 已有 UnderlayDialer；认证发现及保存会话探测仍自行创建上行 |
| [内核 Worker main](../../third_party/zju-connect/cmd/connect-hub-worker/main.go)、[run.go](../../third_party/zju-connect/internal/desktop/run.go)、[capture_alias.go](../../third_party/zju-connect/internal/desktop/capture_alias.go)、[capture_dns.go](../../third_party/zju-connect/internal/desktop/capture_dns.go)、[flow.go](../../third_party/zju-connect/internal/desktop/flow.go) | Worker 的进程边界、上行、捕获 DNS 与严格数据通道 |
| [内核 resolve/exchange_chain.go](../../third_party/zju-connect/resolve/exchange_chain.go) | 内部 CNAME 查询不转交公共解析器 |
| [build-inputs](../../packaging/build-inputs.json)、[buildtool](../../scripts/buildtool/main.go)、[buildtool 测试](../../scripts/buildtool/main_test.go)、[CI](../../.github/workflows/build.yml) | 单一版本锁、来源校验、当前仅支持桌面 OS 的统一构建入口 |

### 1.2 固定基线与适用条件

- 本文分析基线为产品提交 `b9f1363`；业务代码仍基于 `4e27f0e87fa54c65ec450c528def580d305674d5`，前者仅更新 Android 分析文档。
- 内核固定为 `third_party/zju-connect@5929e30fd988f7e3efd3fbbbfffc7a7087e26f44`；构建输入 Go `1.27.4`。执行时重新记录实际提交及工具链，不能将这里的 SHA 当成未来版本锁。
- Kotlin/Compose + VpnService + 独立 Go app-core 为候选 B；A0 真机门禁通过才锁定。aTrust 留在 Manager 进程，EasyConnect 继续每会话一个 Worker。
- 首批 minSdk 29、arm64-v8a；compileSdk/targetSdk 以 API 36 开始验证。SDK、AGP、Gradle、Kotlin、Compose、JDK 的精确组合由 A0 实际构建后锁定，不在规划中虚填版本。
- A0 需要 Android 10 和至少一台 Android 14+ arm64 真机；16 KiB 页设备/模拟器另列。A1/A2 需要可使用的两种协议账号、至少两个可并发接入点、TCP/UDP/DNS 测试目标。
- SDK、设备或网关暂不可用时，可以继续无依赖的宿主测试；对应平台门禁保持未完成，不把模拟器、交叉编译或替代网关当作真机证据。

2026-11-28 实施基线补充：产品在 `feature/android-support`，W12 为 `cde7cdf`；内核与 build-inputs 均固定 `ad9e76b9f8088b11e763e2bbdf192f5446cec9f0`。Android 工具链已锁定并有本地开发构建证据。用户授权先完成实现、集中验收后置，因此继续实现不代表 G0 候选路线已对全部目标设备锁定。现有 Android 14 / 4 KiB 证据不能替代 Android 10、16 KiB 或实网矩阵。

## 2. 阶段依赖、工作量与交付点

```mermaid
flowchart TD
    A0[A0 安装 exec fd 与平台验证] --> R[A1a R1–R5 最小核心重构]
    R --> A1[A1b app-core 与 Android 宿主接入]
    A1 --> A2[A2 TUN DNS 路由与应用选择]
    A1 --> A3[A3 加密存储与恢复]
    A1 --> A4[A4 原生 UI 与完整认证]
    A2 --> J[设备联调]
    A3 --> J
    A4 --> J
    J --> A5[A5 构建发布与资源验收]
    A5 --> L[R8–R10 独立测量与后续决策]
```

| 阶段 | 人日 | 可演示交付点 | 继续条件 |
|---|---:|---|---|
| A0 | 3–5 | 安装后的探针 APK 能运行 Go 探针及现有 Worker、复制/关闭 TUN fd，产出设备报告 | G0：目标设备承载路线成立 |
| A1a | 6–9 | 桌面使用兼容默认适配；替代宿主能注入上行、会话存储和认证交互 | G1：桌面回归、平台隔离与公共契约通过 |
| A1b | 3–4 | Android 调试页控制真实 app-core；双会话、取消、UI 重接和进程退出可观察 | G2：无头核心可控制，缺失能力明确失败 |
| A2 | 6–9 | 选定应用经一个 TUN 访问两个网关，DNS 与出口一致，撤销/故障保留保护 | G3：设备数据面及失败注入通过 |
| A3 | 4–6 | 密码/会话加密，Wi-Fi/蜂窝及认证等待恢复，Always-on 入口有结果 | G4：安全保存与恢复矩阵通过 |
| A4 | 4–6 | 接入点管理、资源、日志、应用选择及协议对应认证流程可使用 | G5：完整操作链与认证矩阵通过 |
| A5 | 3–5 | 签名测试 APK、来源收据、设备验收、资源曲线和回退材料 | G6：可交付测试版本 |

合计 **29–44 人日，约 6–9 个工作周**，以一名熟悉 Go/Kotlin 的开发者为前提。原主方案 24–37 人日的 A1 仅给了 4–6 日；补全认证预探测、Manager 全部会话存储调用点、配置提交和 Worker 生命周期后，A1 细化为 9–13 日，其他阶段估算保持。此估算已包含 R1–R5，不再另加一次“Hub 重构”。

若需要排期承诺，另留约 20% 风险余量，预算约 **35–53 人日**；设备/账号等待、特殊网关 SSO 兼容和承载路线改选不包含在净开发人日内。A3/A4 在接口固定后可穿插，单人实施不能据此减少工作量；未指定日历截止日期。

## 3. 目标目录与职责

**本节保留规划时的目标职责和示例文件名。android/、cmd/android-probe/、cmd/app-core/、internal/appcore/、internal/coreipc/ 与 internal/androidcore/ 均已实现；实际文件与职责见 W00–W13 阶段记录。** 文件可按实现复杂度合并，不能为凑目录拆空壳。

```text
cmd/android-probe/                  A0 临时平台探针，验证结束可保留为诊断目标
cmd/app-core/main.go                 生产无头入口：装配、管道、退出
internal/appcore/
    service.go                      单个应用服务及显式 Start/Close
    config.go                       受控配置更新、revision 和能力校验
    credentials.go                  协议/认证模式到宿主交互的桥接
    snapshot.go                     配置/会话/故障的只读 DTO
internal/coreipc/
    protocol.go                     独立 v1 消息和校验
    transport.go                    单 reader/writer、有界队列、宿主请求
internal/androidcore/
    underlay.go                     UID 绕过策略、显式 DNS 和网络代次
    controller.go                   TUN 事务、保护历史和关闭顺序
    handler.go                      TCP/UDP 到 Manager 的适配
    dns.go                          虚拟 DNS 入口、内部/公共解析分派
    fd_android.go                   SCM_RIGHTS、nonblocking、CLOEXEC、Device
android/
    app/src/main/AndroidManifest.xml
    app/src/main/java/<待定包名>/
        vpn/HubVpnService.kt         系统 VPN、前台通知、原始 TUN fd
        core/CoreProcess.kt         子进程与控制通道
        core/CoreClient.kt          协议 DTO、快照与请求关联
        core/FdBroker.kt            一次性 fd 交付
        security/SecretVault.kt      Keystore 加密适配
        recovery/RecoveryCoordinator.kt
        network/UnderlayMonitor.kt
        ui/                         Compose 与 ViewModel
    app/src/main/jniLibs/arm64-v8a/   构建时放入的 core/Worker，不提交生成二进制
```

R1/R2 的中立接口放 `internal/vpn/contract`，桌面默认适配可留在 vpn 包，避免 contract 反向依赖 store。Android 不导入 desktop，也不导入 capture、resolved 或 localapps 的系统实现。LAN 分享注册留在桌面装配，不随 appcore 搬入移动依赖图。

Service 是 Android 系统资源的唯一所有者，appcore 是应用命令入口，Manager 是会话、授权与路由决策真源。Kotlin 只保存配置展示副本和平台设置，不重新实现网关选择算法。

## 4. A0：先证明平台路线

### 4.1 A0.1 最小 APK 与构建输入

1. 新建最小 Compose 调试页、VpnService 和通知通道；Manifest 声明 VPN 绑定权限、服务入口、前台服务类型及对应权限。先采用主方案的 specialUse 验证，不据此声明商店审核或所有 ROM 都通过。
2. Go 探针和现有 Worker 使用固定工具链交叉编译，分别以拟定 `libapp_core.so`、`libconnect_hub_worker.so` 名称进入 ABI 目录。这是待执行的 PIE 程序，不能拿 JNI 加载成功代替 exec 验证。
3. 明确启用所需的原生库提取配置，安装后从 `ApplicationInfo.nativeLibraryDir` 取绝对路径；检查 APK 内容、提取结果、执行权限、ELF 和实际启动结果。禁止复制可执行文件到可写数据目录后 chmod 作为正式路线。
4. 现有 buildtool 目前拒绝 `-os android`。A0 先增加显式 probe/Android 构建分支和测试，再使用新参数；不能把不存在的 CLI 当成当前可运行命令。沿用 `packaging/build-inputs.json` 的内核与 Go 锁，扩展移动工具链字段。
5. 保存 debug APK hash、Go 产物 hash、合并 Manifest、JDK/SDK/Gradle/AGP/Kotlin 版本和安装命令。签名密码、私钥和账号不入收据。

### 4.2 A0.2 进程、fd 与系统行为探针

- Service 启动 Go 探针，完成有界 ping/退出；实际启动固定 Worker，关闭其 stdin 后确认退出。后一个用例只证明 Worker 可执行和 EOF 路径，不证明登录或网络可用。
- 完成系统 VPN 授权后建立仅捕获测试地址的 TUN，明确 `setBlocking(false)`。通过 SCM_RIGHTS 复制给 Go，读一份测试包，关闭接收副本并验证读循环退出；Service 原始 fd 仍可用，最后显式关闭。
- 测试错误令牌、错误 peer、零个/多个 fd、超时、重复交付、取消后晚到 fd。探针也采用正式所有权和截止时间约束，避免正式实现再换一套语义。
- 区分关闭 Activity、杀 Go core、杀 Worker、停止 Service、系统撤销和强制停止 App；记录进程树、fd、通知与 TUN 的实际变化。
- 测试通知权限拒绝、Android 14+ FGS 启动、从前台手动启动和系统 Always-on 入口。Always-on 的完整恢复在 A3 完成，A0 只验证入口条件和失败表现。
- Android 10、14+ 真机分别至少十轮启动/停止；16 KiB 环境执行安装和两个 Go 产物启动，不能只检查 ELF 对齐。
- 以 `GOOS=android go list` 记录实际选入的 Linux 文件与依赖；逐项分成可复用、需注入、必须排除，而非批量改 build tag。

### 4.3 G0 决策

- **通过 B**：两台目标真机安装、nativeLibraryDir 执行、Worker EOF、TUN fd 关闭与 FGS 用例通过；设备和 ROM 写入证据。
- **B 尚不能确定**：设备缺失或某项未测，只继续宿主边界工作，不把 B 标成锁定，也不开始大面积 Android 专用装配。
- **B 确认不适用**：保存可复现失败，另做固定 x/mobile 的小型 AAR 探针，再比较承载方式。AAR 仍保留 EC Worker 时也依赖 exec；若目标设备禁止 Worker，必须另提取 EC session 库，重新估算，不把它混入 A0 修补。

产物：拟定 `docs/plans/android-a0-evidence-<实施日期>.md`，附环境、命令、结果、原始证据位置和路线决定。原始输出存忽略的 `build/android/a0/`，文档保存必要摘要与产物 hash。

## 5. A1a：只做 Android 必需的核心重构

### 5.1 R1 上行注入，同时覆盖认证和 Worker

拟定契约轮廓，标识符和签名尚未实现：

```go
type Underlay interface {
    DialContext(context.Context, string, string) (net.Conn, error)
    ExcludeIP(net.IP)
    Close() error
}

type UnderlayFactory func(context.Context, model.AccessPoint) (Underlay, error)
```

迁移步骤：

1. `ZJUOptions` 新增工厂，默认封装当前 `underlay.New` 行为；`zjuSession.underlay` 改依赖接口。一次连接拥有一个 Underlay，失败阶段与 session.Close 都只释放自己的实例。
2. 给 `zjuLoginMethod`、auto/external 登录及 `authInfoList` 传受控上行。现有 `GetAuthInfoList` 内部创建桌面 underlay 且 Hub 只取消等待；在内核增加接收 context/UnderlayDialer 的公共方法，旧方法作为兼容入口。取消必须中止请求，不能仅留下后台 goroutine。
3. 同样为内核 `CheckSavedOnline` 增加 context/上行入口，迁移 Manager 保存会话探测；`DetectAuthMethods` 保留桌面兼容包装并提供可注入版本。审计其他可达认证、证书探测、DNS 和重连入口，不把未接线的接口算作完成。
4. Worker 的 `serve` 改为使用可注入工厂，由平台入口选择。Android 的 immutable 启动选项传显式物理 DNS/网络 epoch；可用平台参数传递非秘密 IP 和 epoch，密码/cookie 仍只走继承管道。Worker v7 的 JSON 字段和生成文件不因平台选网而变更。
5. Android 首版工厂采用已验证的自身 UID 绕过，不做 Linux 自动选接口或 SO_BINDTODEVICE。工厂必须在 UID 绕过策略未建立、DNS 不可用或网络代次失效时拒绝拨号；`ExcludeIP` 不得把它带回桌面绑定路径。
6. 公网 DNS 使用物理网络提供的明确服务器，经同一上行拨号；不要在 TUN 启用后读取系统虚拟 DNS。首版不要求绑定某一物理 Network 的每个 socket，网络变化时整代重建；若设备不能满足该策略，另做真实 fd protect/绑定，不隐式降级。

内核变更先在 fork 独立提交并通过测试，再由产品提交一起更新 gitlink 与 build-inputs 的 kernel_commit；不能留下长期脏子模块、复制内核源码或吞掉补丁错误。实际工厂接线完整后，执行原 Worker v7 生成一致性检查。

R1 验收：替代拨号器断言 aTrust 登录/认证发现/探测/DNS 和 Worker 上行经过指定实例；取消收敛；故障不改走默认 net.Dialer；桌面默认行为及 Worker e2e 通过。Android 权限和回环结论仍由设备验证。

### 5.2 R2 会话状态存储覆盖全部调用点

拟定契约轮廓：

```go
type SessionKey struct {
    PointID, Protocol, Server, Username, LoginDomain string
    Port int
}

type SessionStateKind string // 仅允许 auth、resource 两种用途

type SessionStateStore interface {
    Load(context.Context, SessionKey, SessionStateKind) ([]byte, error)
    Save(context.Context, SessionKey, SessionStateKind, []byte) error
    Delete(context.Context, SessionKey) error
}
```

分别保存认证数据与资源缓存，避免刷新 cookie 时覆盖资源内容。身份按规范化协议、主机/端口、账号与认证域绑定；不使用未经校验的字符串拼路径。数据大小、schema、来源校验在适配器入口完成，不能把“文件存在”视作可恢复会话。

| 当前调用点 | 迁移要求 |
|---|---|
| `connectZJU` 的 read/writeClientData、read/writeResourceDump | 同一注入存储，分别处理 auth/resource；读取错误和保存失败有稳定结果 |
| `Manager.SaveSessionJSON` | 外部登录导入走同一 scope 与存储；不继续直接写 JSON |
| `probeSavedSession` | 通过存储加载认证材料，再经 R1 受控上行探测 |
| `persistSession`、`Disconnect`、`DisconnectAll`、`PersistSessions` | 同一存储与每接入点写入序列；I/O 不持 Manager 全局锁 |
| `Logout` | 先废止当前登录/保存代次并等在途写入收敛，再 Delete；晚到保存不能复活已登出的会话 |
| `SetDataDir`、桌面 globaltun 的 PersistSessions(dir) | 保留兼容包装，默认映射为旧文件适配；Android 显式注入优先，传 dir 不得覆盖它 |
| 接入点删改服务器/账号/协议/认证域 | 使旧 scope 失效，删除/隔离旧状态；失败不悄悄将旧 cookie 带给新端点 |

桌面 FileSessionStateStore 继续使用现有文件布局和原子写模式，保持旧 global TUN helper 可读。旧桌面 JSON 没有完整来源元数据，不能声称已具备 Android 密文记录的来源保证，也不能自动导入 Android 恢复会话。Android 适配由 Service 加密读写，A1b 先使用仅内存实现，不引入明文落盘过渡版。

错误至少区分 notFound、locked、corrupt、scopeMismatch、notPersisted；只有 notFound 允许当作无历史会话。主动登录成功但保存失败时，可继续当前会话并显示“本次有效，未保存”；后台恢复遇到解密/来源错误进入等待，不自动覆盖原密文或无声重新认证。

每接入点保存采用独立序列/存储 epoch：先获取会话快照，再校验 epoch 并执行写入；Delete 与写入串行。登出/删除完成前清空或取消旧请求，测试阻塞 Save 后登出的竞态。不要持 Manager 全局锁等待宿主 RPC。

R2 验收：桌面旧会话 fixture 可读；所有列出的调用点走替代存储；断开保留、登出删除；scope 变化拒绝；坏文件/只读/取消有结果；logout 后晚到写不恢复 cookie。产品范围还要回归旧 global TUN helper 的复用流程。

### 5.3 R3 提取应用服务，防止出现第二套配置真源

第一批只提取配置命令、凭据策略、认证宿主调用和只读快照；不搬页面、托盘、系统代理、LAN 服务和浏览器实现。appcore 构造不启动 goroutine，Start 显式运行 Manager；Close 幂等并等待自己创建的任务。

1. 配置仍以 `store.Store` 为真源。当前 `Update` 修改内存、`Save` 再持久化，不能直接宣称两者是事务。新增有测试的提交操作：克隆 → Normalize/Validate → 持久化成功 → 发布 Store 配置 → Manager.Apply → 发布 revision/结果；失败保留旧配置。
2. appcore 串行处理配置修改，命令带 expectedRevision，旧 UI 修改返回 conflict。配置已经持久化但运行资源启用失败时，区分 desired revision 与 applied/failed 状态，不声称跨文件、密钥与网络资源整体原子成功。
3. Android 配置编辑只走 appcore；Kotlin 不另写 config.json。应用包选择等平台设置使用独立版本化宿主设置，通过已确认快照参与 TUN 事务。
4. 桌面先迁移凭据策略和受控配置提交调用，保留 `setConfig`/UI invalidate 适配。UI 仍在 UI 线程从 Store 重读；不能把后台快照直接赋给 `a.cfg`，也不能让旧 saveConfig 再重复 Manager.Apply。
5. 对 `mutateConfig`、Store.Update/Save 和后台 reload 写点逐个列调用清单，迁移相关持久化写点。保留纯 UI 临时状态，不在这一阶段全面改写桌面页面。
6. 认证以宿主回调适配现有 Credentials.Challenge/PromptCode/ExternalLogin；策略代码共享，桌面 CDP/企业微信桥留在 desktop，Android 由 Service 发结构化 challenge。
7. 快照包含服务状态、接入点/会话状态、能力、配置 revision、待处理 challenge 和首次根因，不含密码/TOTP/cookie。资源详情分页读取，Manager 继续负责授权判断。

R3 验收：替代宿主覆盖密码/外部认证/取消；磁盘保存失败无配置分裂；两个旧 revision 编辑互斥；UI 重订阅不重复 Connect；桌面 config/authentication/可选组件装配回归通过。

### 5.4 R4/R5 进程注入与平台隔离

- 新增接受明确 WorkerOptions 的构造入口，包含 Worker 绝对路径和 R1 的非秘密平台选项；旧 `NewProtocolConnector` 保留包装。Android 显式装配 aTrust/EC，不扫描 `core/`、PATH 或环境变量覆盖路径。
- core 和 Worker 必须来自同一 APK/构建收据，握手分别检查 coreipc v1、Worker v7。任一缺失/不兼容在登录前失败，不退回旧 Worker 或其他协议。
- Android 入口与 Worker 的真实依赖图加入 CI；禁止 MyGo/purego、桌面 capture/wincapture/resolved、localapps 系统运行时、cleanup service、relay 服务及进程装配实现。允许轻量 contract，不靠字符串误伤同名子包。
- `_linux.go` 在 Android 下可能被选中，只对实际进入移动依赖图的桌面专属实现补 `linux && !android` 和配对实现。保留可用的 Linux syscall/clock；不新增 desktop/platform_android.go 空实现掩盖依赖。
- 监管退出覆盖启动失败、认证取消、正常 Stop、stdin EOF、core 被杀和 Service 被杀；父进程正常关闭不够证明父进程强杀后的 Worker 回收。先验证 Worker stdin 无意外继承；需要父死亡信号时单独实现 Android 平台路径并测启动竞态。

G1 要求 R1–R5 每项接线和宿主回归通过。Android 无头入口还未完成时用明确核心包集合构建，A1b 后以 `cmd/app-core` 为最终门禁，不再使用 `./internal/...` 作为 Android 可用性证明。

## 6. A1b：coreipc、进程宿主与最小调试页

### 6.1 独立 coreipc v1 草案

下列消息名、数值预算是**拟定的新协议**。不改 Worker v7 或 components v1 的含义。

| 内容 | 草案要求 |
|---|---|
| framing / 握手 | UTF-8 单行 JSON；首轮 hello 声明 protocolVersion、core instanceId、宿主 run 标识和精确能力；未知主版本拒绝 |
| 公共字段 | instanceId、requestId、operation、sequence、timeoutMs；会话操作另带 pointId/attemptId/gatewayGeneration，资源事件带 resourceVersion |
| 版本域 | configRevision、networkEpoch、tunEpoch 分开，不能拿 Manager 会话 generation 替代 TUN 代次；单调 sequence 按发送方向校验 |
| 命令 | config.get/update、point.connect/disconnect/logout、auth.answer/cancel、snapshot.get、resources.page、vpn.prepare/commit/abort、network.changed、core.stop |
| 宿主请求 | secret.get/set/delete、session.load/save/delete、TUN 建立/交付；全部关联请求、scope 与截止时间，不能进入普通日志或快照 |
| 结果 | accepted 表示接收，completed/failed/canceled 才是终态；取消确认不代表资源已经回收 |
| 错误 | 稳定 code、cause、retryable、scope 和可展示 detail；示例 incompatible、busy、stale、needs_auth、storage_locked、tun_failed、worker_exited |
| 消息预算 | 单行含换行最多 64 KiB；detail 最多 4 KiB；未知操作拒绝，校验完整后才执行 |
| 大对象 | 每块原始数据 ≤32 KiB，单对象 ≤64 块/2 MiB，最多 2 个在途重组、30 秒总期限；摘要和总长度校验后使用，base64 后仍满足单行上限 |
| 大快照 | 超过单对象预算按接入点/游标分页，页绑定同一 revision；版本变化重取，不截断资源后继续运行 |
| 队列 | 控制初始预算 32 条且总计 ≤256 KiB；日志 256 条且 ≤512 KiB，可丢旧日志并报告 dropped；预算后续用 A0/A1 数据调整 |
| 超时 | 普通宿主请求初始 15 秒；fd 30 秒；登录沿用受控总期限，交互验证码初始 3 分钟；单独取消不等到总登录超时 |

reader 必须持续读取响应，业务命令与宿主 RPC 不在 reader 中同步等待。单 writer 写 stdout，原第三方日志进入已脱敏 stderr/日志事件，未经脱敏输出直接丢弃。控制队列满时明确 busy；关键结果无法投递则使通道失败、取消任务并重同步，不能阻塞 Manager 或只丢掉停止/认证终态。

快照和增量使用 cursor：订阅时先注册有界事件缓冲，获取带 cursor 的一致快照，再发送 cursor 之后的事件；若溢出返回 resyncRequired，UI 重读。日志可以跳过，认证待办/首次根因必须在快照中可恢复。

### 6.2 宿主所有权和退出

| 对象 | 所有者 | 释放条件 |
|---|---|---|
| Activity / ViewModel | Android UI | 销毁只取消订阅，不停止 VPN |
| CoreProcess、stdin/stdout、FdBroker | VpnService | 显式停止、撤销或 Service 退出；core 崩溃单独进入保护/恢复 |
| Manager / aTrust sessions | appcore | core.stop/EOF/进程退出；先停止新任务，再保存/取消/关闭 |
| EC Worker 与私有代理连接 | 对应 processSession | 会话关闭、认证失败、core 退出；Wait 完成后才能报告释放 |
| 原始 TUN ParcelFileDescriptor | VpnService | 用户停止/撤销/系统退出；core 单独失败时保留 |
| Go TUN fd 副本 / packetstack | androidcore | 代次废止或数据面关闭；先 close Device，再 Stack.Close |
| 密钥 / 密文文件 | Service 的 SecretVault | 密钥不跨进程，密文按用户保存/登出策略处理 |

正常停止初始总预算 15 秒：拒绝新任务 → 取消认证/重试 → 尝试保存允许保存的会话 → 关闭数据面及 session/Worker → completed → 退出。Service 超时后终止仍存活的子进程并记录清理结果，不能无限等待。在 core 失败路径中不能顺手关闭 Service 持有的 TUN。

最小调试页只需列核心/会话/故障、连接两个接入点、回答 challenge 和停止；先使用只在内存中的宿主 SecretStore/SessionStateStore。配置可持久化为非秘密配置，生产加密保存由 A3 接入。

G2：宿主替代客户端验证版本、超限、乱序、旧实例、取消、超时、慢消费者、EOF 和子进程退出；Android UI 旋转/退出重开仍只有一个 core；至少两个真实接入点可并发建立会话。没有真实账号时，替代测试通过与实网待验分开记录。

## 7. A2：VpnService 数据面与严格路由

### 7.1 Prepare → establish → commit 的真实边界

1. core 生成 RoutePlan：独立虚拟接口地址、MTU=1400、虚拟 DNS、当前与历史保护前缀、映射池、应用选择、各版本与 hash。由 ResourceGateways 等现有快照派生，Kotlin 不重新计算所有者。
2. 校验 IPv4 地址、物理 LAN/网关资源冲突、ResourcePrefixes 容量及已退役映射池。现有每范围 1,048,576 地址、总 2,048 CIDR 等限制按源码保留；聚合历史/路线超预算整体失败，不截断。
3. Service 验证计划与包列表，在调用 establish 前应用全部 Builder 参数；任一路由/应用项失败则放弃计划。先建立好接收通道并准备数据面，再进入系统接口切换。
4. establish 失败/返回 null 时不提交，按实际授权/旧接口状态报告。**新接口建立成功会停用旧接口**；即使旧 fd 仍打开，也不能把它当作可自动回滚的活动接口。
5. Service 保留新的原始 fd，经认证的一次性 fd 通道交付副本。Go 验证/设置 nonblocking、CLOEXEC，再包装 os.File/Device；校验计划和 tunEpoch，只有一个当前读取者。
6. core 确认 handler、DNS、映射和目标会话版本就绪后 commit；显示运行中。fd 已收到不等于 VPN 已就绪。
7. 成功建立新接口后传 fd/启动栈失败：保留**新接口**作为捕获保护，进入 failedProtected；有界重试把新副本交给新 core，或按已验的重建旧配置流程显式恢复。不能关闭新接口后声称旧接口仍保护流量。
8. 旧栈停止读写、排空并关闭旧 fd；重复/晚到 commit/abort 按 epoch 拒绝并关副本。资源撤销先在 Manager 禁止新授权/撤销相应流，随后协调路由；新资源在捕获和映射就绪前不发布 DNS。

SCM_RIGHTS 通道约束：peer UID 等于宿主 UID；随机单次令牌；绑定 core instance/request/tunEpoch/plan hash；仅一份 fd；30 秒总 deadline；收到任何 fd 后，无论认证是否通过都明确关闭未接纳的描述符。控制管道不传一个整数来假装完成跨进程 fd 交付。

### 7.2 TCP/UDP handler

- `packetstack.Device` 新适配只处理整包 IPv4，Close 唤醒读写，不忙轮询。按照包栈现有约定先关设备再等栈退出，测试半关闭、写入失败和重复 Close。
- TCP 通过 `Manager.DialCaptured`；上下文只由可信 handler 注入 `WithOriginalDial` 和 `WithCapturedOwnership`。Android 公网原出口走 R1 工厂，不向普通代理客户端开放这个能力。
- UDP 通过 `DialCapturedUDP` 及现有 StrictUDPSession；当前 routing.go 明确拒绝 direct UDP 分支，即便有 originalDial 上下文也不能据此声称公网 UDP 已开放。首版保持拒绝，虚拟 DNS 自己处理；普通公网应用流量按系统未捕获路由走原网络。
- IPv4 TCP 和受能力支持的 IP 资源 UDP 是首版验收项；EC TCP-tunnel 模式等缺失 UDP 的场景明确显示 unsupported。域名映射 UDP 单列能力和用例，现有捕获别名路径不能自动视为已支持；未完成授权/映射适配时明确拒绝，不借机降级到真实 IP 或 TCP。
- 并发连接、UDP 会话与队列有上限、超时和取消。沿用现有授权粒度，测试错误端口、错误协议、同 IP 不同域名、重叠网关和资源撤销；TUN 捕获路由不是访问许可。

### 7.3 虚拟 DNS 与别名发布

1. 在 TUN 虚拟地址处理 TCP/UDP 53，并把该地址显式加入捕获路由。TCP framing、UDP 截断/TCP 重试、并发 16 个查询的初始预算和总超时单独测试；不绑定系统 53 端口。
2. `PreviewDNS` 决定域名是否属于某会话；唯一且有效才请求内部 DNS。归属冲突、已知离线、撤销或存储历史未就绪时，返回明确失败；仅明确公共域名走物理 DNS，不能以“内部查询报错”为公共回退条件。
3. 复用 `SelectMappedDNS`、LocalAppConnection 的发布与映射生命周期。EasyConnect 使用既有 ExchangeMappedDNS；**aTrust 当前仅有原始资源 DNS 查询，没有同等的捕获映射方法**，需补 UI 无关适配并测试，而非直接把原始 A 应答给透明应用。
4. aTrust 适配在产品侧将内部原始解析结果绑定原域名、会话和资源版本，分配独立别名；通过窄接口向共享 Registry Stage/Confirm，拨号恢复原始域名并再次校验授权。不得从内核 internal 包复制实现，也不得复用 Resolver.IPPool 的真实 IP→域名关联来混淆共享 IP 的不同资源。
5. 发布顺序为保留冲突检查过的池 → stage aliases → 确认 TUN 路由/handler 就绪且版本仍当前 → ConfirmAliases → 返回 DNS。任一步失败不返回可缓存的成功应答。
6. CNAME/DNAME、附加 A/AAAA、HTTPS/SVCB hints、缓存、负应答和 Private DNS/DoH 单列验收；内部 CNAME 不转交公共解析。IPv4 MVP 不开放 IPv6 fall-through，不调用 allowFamily(AF_INET6)，不宣传可强制接管应用自带 DoH。

### 7.4 历史保护、更新与应用选择

- 资源下线/删除不删除已经捕获的保护前缀；应用只有明确停止 VPN 后才退出这次接管。Service 维护当前计划和历史保护快照，core 重启前先恢复拒绝规则，再允许拨号。
- 新增 Android 专用的非授权 GuardManifest，记录已确认的保护前缀、接入点/资源版本和退役映射池；它只增加阻断，不能恢复授权。写入完成后才发布对应 DNS/路线成功，原子保存到 noBackup 目录；损坏或超预算使恢复失败并保留当前 TUN，不能丢弃历史后继续直连。
- 不复用已发布旧别名给另一业务身份。单次 Service/VPN 生命周期内，core 崩溃导致映射详情丢失时将旧池退役，保留捕获并拒绝旧地址；池耗尽明确失败，不能重绑。全 Service 重启也读取 GuardManifest 中未明确结束的保留项。
- 应用全量/排除模式：仅使用 disallowed 列表，包括自身包名；选定模式：仅使用 allowed 列表并排除自身。禁止同一 Builder 混用两种列表，选定列表去掉自身后为空时拒绝启动，不能变成默认全应用。
- 包卸载/共享 UID/工作资料逐项展示实际 scope；更新失败整体拒绝，不能忽略缺包而扩大接管范围。自身绕过对内置网页/探测的影响在设置中说明。
- 自身需要被接管时另加真正的 socket fd protect RPC：Go 先传实际 socket，Service protect 成功确认后才 connect。首版不因为名字叫 protector 就声称完整覆盖。

G3：在 Android 10 与 14+ 真机验证两个并发网关、TCP、支持的 UDP、TCP/UDP DNS、重叠资源、旧别名、撤销/删除、更新失败、core 崩溃、错误 fd；抓取测试目标与物理出口侧证据，验证失败请求没有改走公共出口。整个 Service 死亡后的保护仍是系统边界，单独记录，不能归功于持有一个已消失的 fd。

## 8. A3：加密保存、网络恢复和后台入口

### 8.1 SecretVault 与数据迁移

- Keystore 保存不可导出的 AES-GCM 密钥，密文写 noBackupFilesDir；每次保存用新 nonce，AAD 包含 schema、规范化 SessionKey、用途和版本。认证会话、密码/TOTP、资源缓存和保护历史分用途，避免整文件混成一把无范围的 blob。
- Kotlin 独占密钥，Go 通过有界宿主 RPC 取登录期间必要明文；同步 SecretStore 适配也必须有截止时间，不能堵 reader 或持 Manager 锁。Go 无法保证所有字符串副本立即从堆清零，承诺为不落明文持久化、不输出和尽早释放引用。
- 锁屏/尚未解锁、密钥失效、密文损坏和用户取消分别显示；不自动删密钥重建后覆盖旧文件。不配置必须每次生物认证才能后台读的密钥策略，除非产品明确改为仅前台恢复。
- A1 的内存凭据只在用户选择保存时写入密文；配置导入默认不含秘密，会话 JSON 不直接导入。若增加显式旧数据导入：校验来源 → 加密原子写 → 读回验证 → 再经用户选择清除原副本，不能回落到明文文件。
- 运行中 core 不能直接读取旧 `atrust/*.json` 或 FileSecrets；用带唯一标记的测试秘密扫描 App 私有文件、备份/导出、logcat、进程参数和收据，预期没有明文。
- 登出清认证材料，断开保留恢复材料；删除接入点清密码/会话但保留当前 VPN 的 GuardManifest 阻断归属，直到明确停止/重置接管。测试保存失败与删除后晚到响应。

### 8.2 一个恢复协调器和三个代次

Service 的 RecoveryCoordinator 统一处理有效物理网络和 core/TUN 恢复，appcore/Manager 负责各网关会话恢复。网络切换期间暂停 Manager 自主自动重连或由同一协调令牌授权，禁止两层同时重启同一接入点。

1. 监听物理网络能力/链路/DNS，过滤自身 VPN；以网络标识、地址、路由和 DNS 生成指纹，初始稳定窗口 1.5 秒。相同指纹事件合并，无网络进入 waitingForNetwork。
2. 有效网络变化递增 networkEpoch，取消旧拨号/认证外的恢复请求；清公共 DNS 状态，保留 TUN 和历史保护。更新物理 DNS 后重建受影响的 session/Worker。
3. 每接入点保持 gatewayGeneration/attemptId，TUN 更新另有 tunEpoch。旧 epoch 查询、旧验证码、旧 Worker 结果和旧 commit 均不得覆盖新状态。
4. 初始重试预算可用 1/2/4/8/15/30 秒加抖动，连续失败最多 6 次进入可见失败等待；网络再次变化或用户重试开启新预算。认证拒绝、被挤下线、用户取消、存储错误按类型处理，不无条件归类为网络重试。
5. core 意外退出最多自动恢复 3 次/5 分钟，Service 保留 TUN；超预算进入 failedProtected，用户可重试或明确停止。首次根因保留，普通 stopped 不覆盖。
6. 后台出现验证码/SSO 时发布待处理 challenge 和通知，UI 到前台后绑定原 attempt。Activity 重建重新读待办，过期/已取消答案拒绝。

手动启动先完成 VPN 授权再启动/前台化 Service，采用明确的手动标记；Always-on/系统重启入口只读取用户已保存的恢复意图，不把“空 intent”当成手动连接。首次解锁前无法读密钥时等待解锁或前台处理，避免不断创建 core。手动停止、onRevoke、系统销毁和 core 故障分别处理。

G4：Wi-Fi↔蜂窝、网络短抖/长断、休眠/唤醒、UI 离开、core 崩溃、Service 重启、设备重启、密钥失效、后台 challenge 和 Always-on 冷启动均有记录。Always-on + lockdown 与资源分流/应用排除单独验证；未验证或存在不兼容时不标为支持，不把系统强制停止恢复包装成应用保证。

## 9. A4：产品界面和完整认证

| 页面/流程 | 实现内容 | 验收重点 |
|---|---|---|
| 接入点列表/编辑 | 双协议 CRUD、连接/断开/登出、并发状态、显式重试、保存密码选择 | 不强制单活动网关；编辑 origin 后旧会话失效 |
| VPN 总状态 | 系统授权、准备、运行、waiting、failedProtected、停止；真实能力说明 | “会话在线”与“TUN 正在接管”区分；失败显示首个根因 |
| 资源与出口 | 每网关资源、重叠冲突、归属/资源版本、已停用应用、路由预览 | 调用 Manager/appcore 查询，Kotlin 不推断网关 |
| 应用选择 | 全应用、排除、仅选定；自身绕过说明和包变化处理 | 空 allowlist、卸载和共享 UID 不扩大范围 |
| 密码/验证码 | 图片、短信/TOTP/RADIUS、倒计时、取消与重发策略 | 绑定 point/attempt/challenge，日志不记录答案 |
| 企业微信/SSO | 按网关回调能力选择 Custom Tabs/App Links/受限 WebView | 不复制桌面 CDP 或 PC 本地桥；逐网关列实测结果 |
| 日志与诊断 | 脱敏、过滤、有限日志窗口、明确导出操作 | 不依赖日志文字驱动业务状态；不导出 cookie/验证码 |

外部认证先调查真实网关回调契约：固定允许的 host/scheme/回调目标，state/attempt 一次性关联；没有可返回的移动回调时明确列为该方式未支持，不能让 WebView 全局接受任意跳转。取消关闭认证宿主并终止对应任务；应用返回前台不自动重复提交密码。

G5 使用“协议 × 认证方式 × 网关 × 设备”矩阵，分别填写通过、不适用、缺少账号、失败。密码、图片验证码、SMS/TOTP/RADIUS、企业微信、SSO 的能力声明只开放对应已完成路径；不把替代 challenge 测试当作全部实网认证兼容。

## 10. 提交工作包、门禁与回退

每个工作包可拆为契约/实现/测试提交；下表列出完整验收要求，是否完成以 §12 和阶段记录为准。用户本轮暂停测试，收尾提交沿用此前已有构建/验证记录，不声明最终提交重新验证通过。

| 工作包 | 阶段 / 建议提交主题 | 依赖 | 完成证据 | 回退边界 |
|---|---|---|---|---|
| W00 | A0：Android 探针壳与固定构建输入 | 无 | SDK/ABI/APK 收据、核心和 Worker 安装后 exec | 删除探针目标；桌面构建结果保持 |
| W01 | A0：fd/FGS/生命周期探针与平台审计 | W00 | G0 报告、设备矩阵、十轮退出 | 未锁路线不进入完整移动装配 |
| W02 | R1：内核 context/上行入口与 Android Worker 工厂 | W01；host 契约可提前 | 内核定向测试、取消、桌面 Worker e2e | fork 提交与产品 gitlink/lock 成对回退 |
| W03 | R1：Hub 注入及全部认证/探测接线 | W02 | 替代上行覆盖所有调用点、桌面默认回归 | 旧构造包装可用，不能只回退 lock |
| W04 | R2：SessionStateStore 和调用点迁移 | W03 | 旧文件 fixture、scope/登出竞态、helper 复用 | 桌面旧布局保留；移动密文不能回退为明文 |
| W05 | R3：配置提交、凭据策略、应用快照与桌面适配 | W04 | 保存失败、revision、UI/auth 回归 | 回退应用调用与接口一起回退；配置 schema 不强改 |
| W06 | R4/R5：coreipc、Worker 路径、无头入口和依赖门禁 | W03–W05 | G1、host IPC 测试、真实入口 Android 构建 | core 能力未齐时不发布 APK |
| W07 | A1b：CoreProcess、宿主内存存储和调试页 | W06 + G0 | G2、双会话、UI 重接、EOF/强杀 | 停用测试 APK；保留桌面必要边界提交 |
| W08 | A2：fd Device、TUN 事务与 TCP/UDP handler | W07 | fd 失败矩阵、更新失败保护、包级测试 | 显式停止/恢复接管；不自动直连 |
| W09 | A2：双协议 DNS 映射、保护历史、应用选择 | W08 | G3、aTrust/EC DNS、撤销与旧别名测试 | 保留 GuardManifest 直到接管明确结束 |
| W10 | A3：SecretVault、会话密文与导入规则 | W07；联调 W09 | 明文扫描、损坏/失效/登出结果 | 旧密文保留，新格式不兼容时要求导出非秘密配置重配 |
| W11 | A3：网络与进程恢复、Always-on 入口 | W09–W10 | G4、去抖/代次/预算与设备测试 | 关闭自动恢复意图；明确当前保护状态 |
| W12 | A4：完整 Compose 页面和认证宿主 | W07；验收依赖 W09–W11 | G5、认证矩阵、UI 重建 | 按能力停用未过路径，不能更换登录方式 |
| W13 | A5：Release 打包、CI、来源与设备报告 | G3–G5 | G6、签名测试 APK/收据/资源曲线 | 旧 APK 需同签名升级；降级不支持时说明数据处理步骤 |
| W14 | MVP 后：R8–R10 评估记录 | W13 | 测量结论及单独立项边界 | 不在本轮改网络栈或桌面常驻模型 |

主干提交前保持桌面默认路径能运行。内核与产品是不同仓库，先提交可独立验证的内核，再提交产品锁定；发布构建必须能从干净检出取得该内核，不推送未授权的远端或发布版本。

## 11. 验证命令、设备矩阵与证据格式

### 11.1 当前已有目标可执行的基线命令

以下在产品根目录执行；这里只列验证方法，不表示本次制定方案又执行了它们。Android SDK/设备命令仅在相应环境存在时使用。

```bash
GOWORK=off go test -mod=readonly ./internal/vpn/... ./internal/store \
  ./internal/dnsmapping ./internal/netpolicy ./internal/packetstack \
  ./internal/components ./internal/workeripc ./internal/routing ./internal/proxy

GOWORK=off go test -mod=readonly ./scripts/buildtool ./tests/e2e

GOWORK=off go run ./internal/workeripc/cmd/protogen -check \
  -src third_party/zju-connect/internal/desktop/protocol.go \
  -out ./internal/workeripc/protocol.go

GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 \
  go build -mod=readonly ./internal/vpn/... ./internal/packetstack ./internal/store

GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 \
  go -C third_party/zju-connect build -mod=readonly \
  -o /tmp/connect-hub-worker.android.arm64 ./cmd/connect-hub-worker
```

每个修改按涉及范围运行定向测试；公共边界改动完成后跑完整相关包及支持环境的 race。Windows/Linux 桌面和 Worker 构建用现有统一入口，Windows 跑桌面测试；Linux GUI 已知环境限制要保留原始失败说明，不用 Android 包测试替代桌面回归。

### 11.2 已实现路径的新增门禁入口

```bash
# W06 已实现；这里只列方法，本次暂停执行。
GOWORK=off go test -mod=readonly ./internal/appcore/... ./internal/coreipc/...

GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 \
  go build -mod=readonly -o /tmp/connect-hub-app-core.android.arm64 ./cmd/app-core

GOWORK=off GOOS=android GOARCH=arm64 CGO_ENABLED=0 \
  go list -mod=readonly -deps ./cmd/app-core

# 从产品根目录执行；JVM task 不代替 androidTest 真机用例。
./android/gradlew -p android :app:testDebugUnitTest :app:lintDebug :app:assembleDebug
./android/gradlew -p android :app:releaseReceipt :app:assembleDebugAndroidTest

# 有 SDK、授权设备后；真实 VPN 用例另需显式 opt-in 和系统授权。
./android/gradlew -p android :app:connectedDebugAndroidTest
adb shell getconf PAGE_SIZE
```

androidcore 的纯逻辑用宿主 fake Device/fake Builder 测试；`*_android.go` 的真实 fd/系统调用放 Android instrumentation/设备测试，不在 Linux 上用空 stub 冒充通过。依赖门禁读取真实 go list -deps/-json，检查传递导入与平台文件，不能仅搜索源码 import。

### 11.3 必须新增的有意义测试

| 层 | 必测用例 |
|---|---|
| 公共核心 | R1 全拨号入口、取消退出；R2 旧文件与 scope、登出晚写；R3 配置失败/并发 revision；严格出口和资源撤销既有回归 |
| IPC | 混版本、单行边界/分块总量、乱序/重放、超时取消、reader 不死锁、stdout 污染、慢 UI、快照/增量连续性 |
| 进程 | core/Worker 正常退出、EOF、强杀父进程、取消认证、子管道继承、连续十轮无孤儿 |
| TUN/fd | 零/多 fd、peer/token/epoch 错误、晚到关闭、Close 唤醒、establish 前后各阶段失败、旧栈退出 |
| DNS/授权 | 双协议内部/公共、TCP/UDP、同 IP 多域名、CNAME、错误端口/协议、stage 后版本变化、旧别名和池耗尽 |
| Android 系统 | 两种应用列表、空选、包卸载、前台服务/通知、revoke、UI 重建、网络切换、后台认证、Always-on/重启 |
| 加密/导出 | nonce/AAD 范围、旧 scope 拒绝、密钥不可用、损坏、只读/中断写、明文扫描、日志/诊断脱敏 |

### 11.4 设备与资源证据

最少矩阵：Android 10 arm64 真机、Android 14+ arm64 真机、16 KiB arm64 环境；x86_64 只作辅助。每台报告 API/ROM/ABI/页大小、APK/core/Worker hash、账号协议及脱敏网关标识、操作步骤、期望/实际、日志与流量证据。Private DNS、DoH、IPv6-only/NAT64、工作资料、lockdown 可未支持，但必须明确填结果和影响。

资源采样包含整个 App + app-core + 全部 Worker 进程树，分别记录从未连接、单/双网关空闲、TCP/UDP 传输、断开 60 秒后的 PSS/RSS、堆、CPU、fd、线程/goroutine、APK/安装体积和电量趋势。固定预热、采样窗口、目标流量与设备温度条件，至少三轮，不能由一次空闲读数推断节省内存。

硬门禁是十轮启停无存活任务/孤儿 Worker/未归还 fd、相同条件下无持续增长；内存、恢复时间和耗电数值在 A0/A1 基线后确定并写回门禁。数据不足时保留未定，不随意承诺“低于 100 MB”等数值。

阶段证据文档统一记录：实施日期/commit/输入 → 交付范围 → 已跑命令和实际结果 → 真机矩阵 → 失败与未测 → 资源测量 → 回退方式。测试通过、交叉编译通过、安装通过和实网通过分开标注。

## 12. MVP 后的重构边界与开工清单

R8 先量两套 gVisor 对 APK/常驻堆/CPU/吞吐的贡献，再做独立替代试验；R9 评估协议 session 工厂及进程隔离，完整保留认证和已有严格 TCP/UDP 能力；R10 单独设计桌面常驻核心及认证重接，先迁移配置、提权/系统代理恢复和退出所有权。三项均不能成为 W00/W01 的开工前置条件。2026-11-28 [W14 记录](android-w14-refactor-evaluation-2026-11-28.md) 已整理实际静态采样：现有数据不足以批准三项大改，运行资源测量与独立替代试验继续后置。

以下勾选只表示实现交付，验收门禁另表维护；已有局部通过不等于整个工作包验收完成。

- [x] W00：固定构建输入、探针 APK 和原生程序；Android 14 安装后 exec/Worker EOF 有证据，见 [A0 追加记录](android-a0-evidence-2026-11-27.md)。
- [x] W01：fd/关闭/FGS 探针及 Android 实际依赖审计；真实 fd 拒绝与取消宿主测试已运行，当前 TUN fd 计数断言待设备。
- [x] W02–W04：上行及会话存储迁移、桌面适配；见 [R1](android-r1-underlay-2026-11-27.md)、[R2](android-r2-session-state-2026-11-27.md) 和 W13 结果。
- [x] W05：配置事务、凭据策略、应用服务和桌面写点迁移，见 [R3](android-r3-appcore-2026-11-27.md)。
- [x] W06：coreipc、宿主接口、app-core 和依赖门禁，见 [R4/R5](android-r4-r5-control-2026-11-27.md)；配置/关闭/重试/IPC 边界已有定向证据。
- [x] W07：Android 进程宿主、内存存储和控制页，见 [W07](android-w07-host-2026-11-27.md)；无 VPN 的真实核心十轮启停已有证据。
- [x] W08：TUN 事务、IPv4 Device、Manager TCP/UDP handler，见 [W08](android-w08-tun-2026-11-27.md)。
- [x] W09：双协议映射 DNS、保护清单和应用选择，见 [W09](android-w09-dns-2026-11-27.md)；历史 FQDN 保护修复见 W13。
- [x] W10：Keystore 作用域密文、保存策略和备份排除，见 [W10](android-w10-vault-2026-11-27.md)；nonce/scope/缺 key 等局部设备证据见 W13。
- [x] W11：恢复协调、显式意图、有限重试、资源更新和安全关停，见 [W11](android-w11-recovery-2026-11-27.md)。
- [x] W12：接入点 CRUD、资源/应用、路由预览、选择器及安全诊断，见 [W12](android-w12-ui-2026-11-27.md)；外部认证回调仍为实验入口。
- [x] W13 实现部分：debug/unsigned release 打包、外部测试签名配置/验证收据入口、CI 和边界用例，见 [W13](android-w13-delivery-2026-11-28.md)；新增签名入口未构建/运行验证，实际测试签名仍未交付。
- [x] W14 记录：基于已有静态测量形成 [R8–R10 阶段评估](android-w14-refactor-evaluation-2026-11-28.md)，列明保留决策与后续条件；完整运行资源归因和独立试验未完成，不批准网络栈/桌面常驻模型大改。

| 门禁 | 当前仍缺的证据 |
|---|---|
| G0 | Android 10、16 KiB、当前 TUN fd 断言及通知/FGS/撤销等完整目标设备矩阵 |
| G1 | 已有共享核心/桌面/Worker 回归；Windows 仅交叉编译，支持平台运行及故障覆盖仍不完整 |
| G2 | 无 VPN 核心十轮已运行；双会话、强杀/父子生命周期及 UI 重接完整矩阵待验 |
| G3 | 两协议实网、并发网关、包级 TCP/支持的 UDP/DNS、更新/撤销/泄漏与出口侧证据 |
| G4 | 网络/休眠/进程/密钥/存储完整故障、后台认证、Always-on/lockdown 与冷启动 |
| G5 | 协议 × 认证 × 网关 × 设备矩阵、UI 重建/导出/共享 UID 与工作资料 |
| G6 | 最终干净来源/内核可获取、CI 实跑、测试签名/升级回退、完整资源曲线及前述门禁 |

用户当前只具备 EasyConnect 账号；aTrust 与两个并发接入点不可因账号缺失视作通过。本轮暂停新增验证，不能以 G6 未完成为由自动开展 R8–R10 大改。

## 13. 平台依据

本文平台 API 于 2026-11-27 通过官方文档及 Context7 核对；源码依据固定在 §1。平台行为仍以本项目设备结果作为适用范围。

- Android 官方 [VpnService.Builder](https://developer.android.com/reference/android/net/VpnService.Builder)：应用名单互斥、默认非阻塞、establish 新旧接口行为和地址族规则，支撑 §4/§7。
- Android 官方 [VPN 指南](https://developer.android.com/develop/connectivity/vpn) 与 [FGS 类型](https://developer.android.com/develop/background-work/services/fgs/service-types)：授权、系统入口及服务类型，支撑 §4/§8。
- Android 官方 [Android 10 行为变更](https://developer.android.com/about/versions/10/behavior-changes-10#execute-permission)、[ABI](https://developer.android.com/ndk/guides/abis)、[16 KiB 页支持](https://developer.android.com/guide/practices/page-sizes)：可执行文件位置、打包和设备验收，支撑 A0/A5。
- Android 官方 [Keystore](https://developer.android.com/privacy-and-security/keystore)：密钥由宿主持有；具体加密实现、密钥策略和备份排除还须在 W10 对照当时 API/SDK 实测。
- 两个参考项目的固定版本、源码差异和采用边界见 [参考分析](android-reference-projects-2026-11-27.md)，不以其运行结果替代本项目门禁。
