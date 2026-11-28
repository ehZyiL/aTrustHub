# Android 参考项目分析与 Connect Hub 重构建议

日期：2026-11-27。对应 [Android 实施计划](android-support-2026-11-26.md)。

范围：分析 Cedar17/zju-connect-android 与 Taocrypt/PureConnect 的实际源码，回答“采用什么、如何接入、什么不能照搬”。本次只修改规划文档，不实施 Android 功能或桌面重构。

## 1. 固定版本与比较前提

| 仓库 | 本次读取的固定提交 | 形态与范围 |
|---|---|---|
| Connect Hub | `4e27f0e87fa54c65ec450c528def580d305674d5` | MyGo 桌面 UI，多 aTrust/EasyConnect 并发，Manager 统一路由/DNS，EasyConnect 独立 Worker，relay 可选进程 |
| Cedar17/zju-connect-android | [a4d2d20f91a47bbd947b265a9bd4a21e9a4ce46d](https://github.com/Cedar17/zju-connect-android/tree/a4d2d20f91a47bbd947b265a9bd4a21e9a4ce46d) | Kotlin/Compose + gomobile；一个活动 aTrust 账号，支持其定制/自定义服务端流程；明确不做 EasyConnect |
| Taocrypt/PureConnect | [ed4499b67f4296fb3e7db4d32a437df37e8e7a24](https://github.com/Taocrypt/PureConnect/tree/ed4499b67f4296fb3e7db4d32a437df37e8e7a24) | Flutter + Go 进程，覆盖四平台、两种协议、多配置及 Android TUN；当前 engine 以一套活动连接为中心 |

参考仓库检出在仓库外临时目录，不作为产品依赖引入。结论基于上述提交，不承诺后续分支仍保持相同行为，也不把参考项目维护者的设备验收当作本项目验收。

Cedar17 锁定的上游是 `c19eb4ed34b9cf6e8e8ea3315fe9973c8411eb63`；PureConnect 的 core/build.sh 默认上游是 `8576e7a16076c4175d6dbe276573a353cf7260be`；本项目固定 fork 是 `5929e30fd988f7e3efd3fbbbfffc7a7087e26f44`。版本和 API 并不相同，任何适配都先核对当前 fork 公共接口，不能直接复制整个 bridge 或换成参考项目的上游。

## 2. Cedar17：最值得借鉴的是所有权和恢复模型

关键证据：

- [架构说明](https://github.com/Cedar17/zju-connect-android/blob/a4d2d20f91a47bbd947b265a9bd4a21e9a4ce46d/docs/architecture.md)、[认证恢复说明](https://github.com/Cedar17/zju-connect-android/blob/a4d2d20f91a47bbd947b265a9bd4a21e9a4ce46d/docs/authentication-recovery.md)、[AAR 构建说明](https://github.com/Cedar17/zju-connect-android/blob/a4d2d20f91a47bbd947b265a9bd4a21e9a4ce46d/docs/gomobile-bridge.md)。
- Kotlin 的 RealVpnService.kt、RealVpnLifecycle.kt、RealVpnRecoveryCoordinator.kt、UnderlayNetworkMonitor.kt、RealVpnStartPolicy.kt。
- Go 的 bridge.go、real_vpn.go、real_vpn_preparation.go、underlay_android.go、tun_fd_android.go。
- AuthSessionStore.kt、SavedCredentialStore.kt、AuthenticationRecovery.kt、Diagnostics.kt。
- tools/gomobile.lock.json、scripts/build-gomobile-aar.ps1、app/build.gradle.kts、AndroidManifest.xml。

上述 Kotlin 文件均在 `app/src/main/kotlin/io/github/cedar17/zjuconnect/`，Go 文件均在 `go/bridge/`。

### 2.1 连接分阶段，资源只有一个明确所有者

参考实现区分认证中、已准备客户端、活动 TUN；real_vpn_preparation.go 用 owner + CloseOnce 处理取消和迟到 setup 结果，real_vpn.go 在开始、丢弃准备结果、停止活动会话之间转移所有权。Android 用 attempt、Service 生命周期与桥接代次共同拒绝旧回调。

本项目已有 Manager 的 generation、components.Cursor、takeover 控制器，不必再建一套全局“连接布尔值”。应补的是 **跨边界所有权**：

| 资源 | 拟定所有者 | 收尾与验证 |
|---|---|---|
| 用户登录 attempt / challenge | appcore；UI 只提交答案 | 取消后旧答案不能登录另一个接入点 |
| 系统授权和前台通知 | VpnService | 首次授权、拒绝、后台入口分别验证 |
| TUN 原始 fd / Go fd 副本 | Service / androidcore 各持一份 | 每份关闭一次，超时/重复接收全部回收 |
| 会话及资源授权 | vpn.Manager | 代次/版本变化撤销拨号与映射 |
| 网络恢复任务 | Service 编排，Manager 管单会话重试 | 停止先撤销恢复任务，再释放连接；不双重无限重试 |

收益是取消/停止可判定，Activity 重建不再等于断开；这同样适用于桌面异步认证与捕获装配。验收复用现有旧事件/取消测试，再新增真实 fd/进程故障测试。

### 2.2 认证状态分层，避免“任何失败都删 cookie 或重试密码”

它区分进程内认证结果、加密会话快照、已保存凭据、记住的账号和一次性 challenge；网络超时、凭据拒绝、会话失效有不同处置。后台恢复需要人工输入时等待前台，避免 Service 变成第二个交互登录协调器。

本项目的改进点：

- 保留 `vpn.Credentials` 已有的 Challenge/PromptCode/ExternalLogin 回调，在应用服务层映射成结构化请求；桌面和 Android 共享语义，各实现自己的输入界面。
- 以接入点 ID、协议、规范化服务端和账号作用域隔离恢复材料；成功认证过 A 网关的密码/会话不能自动提交到 B 网关。
- disconnect、logout、会话过期、明确拒绝、超时、存储不可用分别列状态转移与测试。按项目的多网关语义制定表，不照搬参考项目全局单账号切换清空。
- 按当前 fork 支持的认证 API 实现；参考 bridge 的某些 Session/LoginResult/上下文接口必须先对照，不能用“同样 zju-connect”推断兼容。

Cedar17 的文档存在账号切换对 credential vault 的表述差异：正文说保留，invalidation matrix 行说清空。因此可以采用“分层失效”的思路，不能直接当作本项目完整规格；实施时以明确的产品表和测试为准。

### 2.3 密钥与密文分开，保护的不止密码

AuthSessionStore.kt 与 SavedCredentialStore.kt 使用 Android Keystore AES-GCM 密钥、AtomicFile 和 noBackupFilesDir。bridge 导出的认证快照有版本和端点作用域，避免把整个协议客户端对象持久化。

本项目已有 `store.SecretStore`、`SessionSecrets` 和原子配置保存；缺口是 `vpn/zju.go` 的 clientData 直接保存到 atrust/<id>.json。只接入 Android SecretStore 会留下会话 cookie 明文。

建议增加极小的会话状态读写接口，和密码存储分别适配；桌面先维持原有文件实现，Android 用 Keystore 宿主加密实现。将错误分为可重试 I/O、不可解密数据、服务端拒绝及持久化失败，并保留 ErrSecretNotPersisted 的告知语义。不要为此重写整个 store。

### 2.4 网络恢复按“实际相关上行变化”触发

UnderlayNetworkMonitor 观察非 VPN Internet 网络，RecoveryCoordinator 按指纹/修订号、1.5 秒去抖和 generation 做重建；备用网络变化不应影响仍可用的活动上行。Always-on、手动启动和 Quick Settings 有不同启动/恢复策略。

适配本项目时 Service 决定“物理网络变了，需要重建哪个代次”，Manager 决定会话的错误/重试和资源有效性。内部 L3 重连仍属于协议内核，避免外面另起定时器同时重新登录所有网关。无网络时停留等待状态，验证码不能在后台刷重试。

1.5 秒只是参考初值；以真实设备网络切换事件和恢复耗时验证，不能将定时器常量视为平台保证。

### 2.5 小接口、固定输入与可分享的诊断

Cedar17 的 Kotlin–Go 边界只暴露 JSON、byte[] 和回调，包数据走 fd。锁文件 pin Go/x/mobile/上游/NDK/ABI，生成 AAR SHA-256 收据；R8 保留 JNI/回调入口。Diagnostics 只保留最多 100 条白名单记录，不直接导出完整日志。

本项目可采用版本化快照和错误码，构建收据扩充现有 build-inputs，而非引入其独立的第二套版本真源。需要注意：

- 脚本明确拒绝 zju-connect replace 是项目规则，不是 gomobile 工具硬限制；本项目实际 AAR 构建尚未验证。
- 它的 Gradle verifyGoCoreAar 只检查文件存在，文档明确 CI 不保留 R8 mappings；若选 A，需把收据 hash 核对与 mappings 归档真正加入发布门禁。
- 它的 TUN Builder 设置阻塞后由 Go 改非阻塞；本项目应直接显式非阻塞，并保留接收端校验。
- 它的 underlay 在 protector 为 nil 时允许普通 dial，以配合建 TUN 前准备；不能直接复制为“缺 protect 也允许连接”的长期策略。本项目要明确未建 TUN/已建 TUN 的出口前提。
- 单例 realVpnState 和单账号缓存不适合替换 Manager 的多接入点模型。

## 3. PureConnect：最值得借鉴的是核心承载和可重新连接的 UI

关键证据：

- [工作原理与构建说明](https://github.com/Taocrypt/PureConnect/blob/ed4499b67f4296fb3e7db4d32a437df37e8e7a24/README.md)。
- [Android fd 通道](https://github.com/Taocrypt/PureConnect/blob/ed4499b67f4296fb3e7db4d32a437df37e8e7a24/core/bridge/tun_android.go)、[核心构建](https://github.com/Taocrypt/PureConnect/blob/ed4499b67f4296fb3e7db4d32a437df37e8e7a24/core/build.sh)、[attach 实现](https://github.com/Taocrypt/PureConnect/blob/ed4499b67f4296fb3e7db4d32a437df37e8e7a24/core/bridge/attach.go)。
- `android/app/src/main/kotlin/com/taocrypt/pureconnect/CoreService.kt`、`android/app/build.gradle.kts`、`android/app/src/main/AndroidManifest.xml`。
- `core/bridge/main.go`、`protocol.go`、`engine.go`、`session_guard.go`、`lib/core/protocol.dart`。

### 3.1 独立核心 + nativeLibraryDir + fd 传递

CoreService 用 ProcessBuilder 执行 nativeLibraryDir/libzjuconnect_core.so；Gradle 用 useLegacyPackaging=true 使安装时提取。Go 收到 tun_request 后通过抽象 Unix socket 接收 SCM_RIGHTS；双方设置约 30 秒等待/关闭路径。

这证明已有可参考的产品形态，不证明我们的 APK 在目标 ROM 上必然可运行。本项目还须补齐：

- 两个构建产物：app-core 及现有 EasyConnect Worker；每个 ABI 都有对应版本，路径由 ApplicationInfo.nativeLibraryDir 注入。
- core 与 Worker 的上行策略；UID 排除能避免 TUN 回环，但不自动消除内核 BindToDevice 的权限需求。
- fd 握手加 peer UID、随机令牌、实例/代次、一份 fd 的校验及迟到关闭。其 receiveFD 直接取第一个 fd，不能直接作为我们的资源安全实现。
- fd 接收失败后的客户端/描述符回收；Service 保留 TUN 时区分准备失败、运行失败和用户明确停止。
- 其他 ABI 与 NDK 分开验证：该脚本 arm64 用 CGO=0，armv7/x86_64 用 NDK/cgo。不能把“arm64 无需 NDK”扩大成所有 ABI 无需 NDK。

### 3.2 UI 可以退出再接回，状态不属于页面

attach.go 用 token 认证本地 loopback 连接，缓存状态/session 等 sticky 事件，积累最多 500 条未送日志，attach 时先按顺序重放，再切到实时事件；握手和写入有 deadline，token 使用常量时间比较。

可借鉴的第一步是 Android Activity 重新 bind 到存活的 Service，读取完整快照，再接增量。Service 继续拥有 core 管道，这一步不需要再开放 TCP 端口。

桌面后续可以评估“UI 退出、连接核心独立存活”，但这不是当前 P5 已有能力：当前 Manager 仍在 GUI 内、relay stdin EOF 会退出。若实施，必须先转移配置、凭据、会话、系统代理/捕获恢复、防火墙和授权 broker 的所有权，再加认证 attach；不能只删掉 EOF 清理或让 relay 自行孤儿化。

attach 缓冲应同时限制条数与总字节，并有 epoch/cursor，处理快照与实时事件衔接。参考代码做同步重放时持有 emitter 锁，虽然设有写期限，仍可能暂停事件发布；本项目宜采用每客户端有界输出队列，慢消费者断开后重读快照。

### 3.3 双协议桥接、结构化挑战和故障分类

protocol.go 将 hello、state、challenge、session、tun_request、traffic 等分开；main.go 保证原始输出不污染 JSON 通道。session_guard.go 区分隧道关闭与被挤下线，避免不合适的自动重登。

本项目已有更丰富的 Manager、严格拨号和认证契约。应保留这些语义，只新增应用服务的 DTO 和宿主交互；不要复制整个 PureConnect engine 形成第二个路由/资源真源。

具体可优化：认证错误使用稳定 code/cause/retryable，取消和账号拒绝不会进入网络恢复循环；UI 用结构化状态显示等待验证码/网络/权限，日志只作诊断；core stdout 仅有协议，第三方日志进入 stderr 或专用有界事件。

### 3.4 构建补丁与平台逻辑中不能照搬的部分

| 参考做法 | 本项目处理 |
|---|---|
| 将 bridge Go 文件复制进上游 cmd，以访问 upstream/internal | 本项目已有可维护 fork 和公共接口；在产品模块实现 app-core，确需改内核时在 fork 正式提交并锁定 gitlink |
| build.sh 对 git apply 失败使用 `|| true` | 不照搬；本项目保留固定来源、干净树与构建失败门禁，必要补丁未应用必须失败 |
| 多配置 + 一套活动 engine | 不能替换多会话 Manager；多网关同时在线、冲突归属和历史离线保护属于首版要求 |
| Android 自身包与排除应用走 addDisallowedApplication | 可作为明确首版策略；支持 allowlist 时不能混入 disallowlist，接管自身需另做精确 protect |
| Builder 对部分 addRoute 错误只记录再继续 | 不照搬；漏路由可能丢失捕获/离线保护，本项目须使准备事务失败 |
| 为前置代理启用 full-takeover | 不照搬；它的未知目标/前置代理策略与本项目严格资源出口并非相同授权模型 |
| START_NOT_STICKY、空请求停止 | 适合其手动连接路径；本项目 Always-on 的空 intent 必须另作系统入口 |
| detach 让核心持续运行 | 仅在所有权已迁移且认证重接完整时使用，不能更改现有可选组件按需退出约定 |

## 4. 两者与本项目的能力取舍

| 问题 | Cedar17 的参考价值 | PureConnect 的参考价值 | 本项目决策 |
|---|---|---|---|
| Android UI | 原生 Compose、权限与 Service 职责清楚 | Flutter 跨端页面 | 新建 Compose 壳，桌面保留 MyGo |
| 核心承载 | AAR 小接口、直接 protect | 进程隔离、JSON lines、fd RPC | B 为建议；A0 锁定设备可用性 |
| 会话模型 | 单账号 prepared/active 所有权 | 独立 engine 与断开重启 | 复用多网关 Manager 和现有 Worker，不复制单会话全局状态 |
| 恢复 | 认证分层、网络指纹、Always-on | 核心存活与 UI attach | Service 拥有系统路径；appcore/Manager 拥有会话授权 |
| 路由与 DNS | 单 aTrust 的资源/L3 通道 | 系统 TUN 与前置代理 | 继续用 Hub 的严格归属、映射发布、撤销和历史保护 |
| 凭据 | Keystore、会话/密码分库 | 配置/备份功能面广 | 先补本项目会话加密接口，MVP 不引入云备份 |
| 内存 | AAR 不等于自动少 runtime | UI 可以脱离内核 | 量完整进程树；不从架构图推断节省量 |
| 构建 | pin + 收据 + R8 | 固定上游 + 多 ABI | 延伸现有 buildtool 单一输入锁；不复制吞错补丁流程 |

## 5. 可执行的优化 / 重构清单

这些建议的具体执行顺序、接口草案、调用点迁移与提交门禁，见 [最小重构与 Android 详细实施方案](android-core-implementation-2026-11-27.md)。先完成 A0 平台实证，再做 R1–R5 必需边界，继而交付 Android MVP；R8–R10 不作前置条件。

优先级按“Android 必要性、桌面收益、改动风险”排序。下表保留 2026-11-27 分析时的问题与建议落点，不代表当前全部未实现。2026-11-28 已推进 R1–R5、R6 的移动状态/诊断和 R7 的构建/收据/CI；完整验收与未测项见 [W13](android-w13-delivery-2026-11-28.md)。[W14 记录](android-w14-refactor-evaluation-2026-11-28.md) 保存 R8–R10 的阶段评估：静态数据不足以批准统一栈/进程或桌面常驻改造，完整资源归因与独立试验仍待后续立项。

| 编号 / 优先级 | 问题与代码事实 | 最小改动与收益 | 验证与范围 |
|---|---|---|---|
| R1 / P0 | `vpn/zju.go` 的 ZJUOptions/会话耦合具体 underlay；Worker run.go 同样直接创建 | 增加上行工厂/生命周期边界和 Android 实现，桌面默认保持；支持移动网络、受控解析/保护 | 覆盖 aTrust + Worker + DNS + 重连；禁止绕过失败；A0/A1 必需 |
| R2 / P0 | 密码已有 SecretStore，clientData 仍直接 JSON 文件 | 抽取接入点作用域的 SessionStateStore，Android 宿主加密；保留桌面文件适配 | 明文扫描、错误分类、跨端点拒绝、logout、密钥失效；A1/A3 必需 |
| R3 / P0 | 配置/credentials/认证编排仍在 desktop 装配；Android 不应复刻 | 只提取必要应用服务、命令与快照，保留 Manager 作为业务真源 | 用替代认证宿主测试；桌面功能回归；A1 必需，逐调用点迁移 |
| R4 / P0 | 新 core、Worker、TUN 同时存在，旧方案遗漏 Worker 路径和生命周期 | 独立 coreipc v1 + 原有 Worker v7；路径注入；进程/fd 所有权表 | hello/版本/EOF/取消/崩溃/旧事件；A1/A2 必需 |
| R5 / P0 | `internal/capture`、`resolved` 的 Linux 实现会被 Android 选中 | 按移动入口依赖图封边；只给真正共享的桌面实现补 linux && !android | Android core/Worker 构建 + 依赖门禁 + Windows/Linux 回归；不先大改整个桌面包 |
| R6 / P1 | 连接/认证状态、日志已有契约，但跨 UI 的呈现与恢复尚未统一 | 稳定错误码、可重试分类、attempt/sequence、脱敏诊断导出；UI 消费有界快照 | 旧响应不覆盖新会话；慢 UI 不阻塞；A1/A4 部分必需，桌面逐步采用 |
| R7 / P1 | 当前固定输入只面向桌面/Worker，移动还有 SDK/ABI/Manifest/产物匹配 | 扩充 build-inputs/buildtool，生成 core/Worker/APK 或 AAR 收据；检查遗漏 ABI、脏树、签名和 hash | 干净检出可复现；安装验证；不要新建冲突的内核版本锁；A0/A5 必需 |
| R8 / P2 | VPN 和捕获 packetstack 引入两个不同 gVisor 模块 | 先统计两套依赖对 binary/堆/CPU 的实际贡献，再做单独统一栈 spike | 比较 TCP 半关闭、UDP、DNS、吞吐、取消和泄漏；不为减少目录直接换栈 |
| R9 / P2 | aTrust 在 GUI、EasyConnect 在 Worker，能力和生命周期实现分散 | appcore 稳定后评估统一协议 session factory，再决定是否统一进程隔离 | 不丢 aTrust 会话恢复、企业微信、EC 指纹校验、严格 TCP/UDP；不作为首版前置大重写 |
| R10 / P2 | 桌面 UI 退出会释放 Manager；当前 relay 不能无 GUI 长期存活 | 单独设计常驻连接服务 + 认证 attach；先做资源/退出所有权评估 | GUI 重启、配置一致性、提权恢复、授权撤销、进程树资源；Android MVP 后再决策 |

P0 建议对应提交：

1. 固定构建/设备探针与平台审计清单，形成 A0 证据。
2. 上行工厂与 SessionStateStore 接口、桌面默认适配及测试；内核变更独立提交。
3. appcore/coreipc 与主机替代客户端，不引入 Android UI 依赖。
4. Android app-core / Worker 包装、VpnService fd 通道与数据面。
5. 凭据恢复、完整认证/UI、发行验证分别提交。

这些工作可以递进实施；不需要同时重写 MyGo、换 Flutter、换网络栈或引入通用插件系统。P6 已有桌面整理成果继续使用，Android 只要求与业务核心的必要边界。

## 6. 采用边界、证据与未验证项

两个参考仓库及本仓库都包含 AGPL-3.0 许可文件；Cedar17 的依赖声明和 PureConnect 的 notices 另有组件来源。默认独立实现并注明设计参考，若移植代码则按实际来源保留相应声明，发行时提供匹配固定提交的源码与构建材料。不能因顶层许可相同而忽略第三方子组件。

本次未编译/运行两个参考项目，也没有执行 Android SDK、AAR、APK 或真机网关验证。它们的源码说明可采用的机制；设备可用性、ROM 限制、后台保活、认证兼容和内存结果仍由本项目 A0–A5 门禁证明。

本项目的实际构建/10 个包测试结果、预期失败的桌面 Android 构建及 ELF 观察，集中记录在 [主计划 §9](android-support-2026-11-26.md#9-本次实际验证与状态)，不重复声称为已支持 Android。

### 本地分析文件索引

以下相对路径均为现有文件；表中“包内文件”仅列本次用于判断边界或验证的源码/测试，不将未来路径算作现状。参考项目实际阅读路径已在 §2/§3 列明，固定链接可用于复核。

| 文件或包内文件 | 分析用途 |
|---|---|
| [README](../../README.md)、[go.mod](../../go.mod)、[.gitmodules](../../.gitmodules)、[build-inputs](../../packaging/build-inputs.json) | 产品范围、模块/子模块、固定工具链与内核 |
| [docs 索引](../README.md)、[architecture](../design/architecture.md)、[组件边界计划](component-boundaries-2026-11-26.md)、P2/P4/P5 阶段记录 | 文档风格、当前进程边界、已完成与未完成状态 |
| [desktop/README](../../internal/desktop/README.md)、platform_linux.go、tray_linux.go、resource_tun.go、credentials.go | P6 后路径、平台能力、认证宿主与桌面隔离 |
| [vpn/zju.go](../../internal/vpn/zju.go)、zju_login.go、easyconnect.go、manager.go | 协议装配、上行硬编码、会话持久化与 Worker 路径 |
| [vpn/captured.go](../../internal/vpn/captured.go)、dns_route.go、[contract/session.go](../../internal/vpn/contract/session.go) | 可信原出口、严格授权、DNS 与 challenge 契约 |
| [workeripc/protocol.go](../../internal/workeripc/protocol.go)、[components/contract.go](../../internal/components/contract.go) | 版本/消息大小/实例/游标，区分控制 JSON 与数据 framing |
| [packetstack/stack.go](../../internal/packetstack/stack.go)、datagram.go、[netpolicy/prefixes.go](../../internal/netpolicy/prefixes.go) | IPv4、MTU、Device 接口、CIDR 与容量限制 |
| [store/store.go](../../internal/store/store.go)、session_secrets.go | SecretStore、原子写、仅会话保留与持久化错误 |
| [localapps/system_linux.go](../../internal/localapps/system_linux.go)、preflight_linux.go、[capture/system_runtime_linux.go](../../internal/capture/system_runtime_linux.go) | 共享授权/映射与桌面捕获实现边界，避免直接移植 |
| [relay/process/process.go](../../internal/relay/process/process.go)、streams.go | 进程监督、按行控制、受限本机数据通道、EOF |
| [cmd/easyconnect-check](../../cmd/easyconnect-check/main.go)、[CI](../../.github/workflows/build.yml) | 无 GUI 集成入口、现有构建门禁 |
| [内核 client.go](../../third_party/zju-connect/client/client.go)、underlay/dialer.go、internal/platformdialer/dialer.go、bind_linux.go | UnderlayDialer 公共接口与桌面绑定路径 |
| [内核 Worker run.go](../../third_party/zju-connect/internal/desktop/run.go)、mobile/mobile_android.go、stack/tun/stack_android.go、内核 go.mod/PATCHES.md | Worker 上行、既有 Android 栈适用范围与内核来源 |
| components/contract_test.go、workeripc/protocol_test.go、packetstack/stack_test.go、store/session_secrets_test.go | 已有边界/泄漏相关测试和本次执行结果 |
| vpn/captured_test.go、strict_test.go、strict_flow_test.go、dns_route_test.go、mapping_test.go、resource_lifecycle_test.go | 严格出口、旧代次、DNS 与资源撤销的可复用回归 |
