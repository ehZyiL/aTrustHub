# 桌面与 Android：功能、体验与数据格式差异

核查日期：**2026-12-01**；初次源码基线：`9ab874fae180d41174f055497716d7f0b43128a4`；PC 界面对齐更新至 `b1879c1`，审查范围见[实施记录 §11](../plans/cross-platform-experience-data-2026-12-01.md#11-pc-网站与内网服务对齐手机2026-12-01)。
本文维护当前实现的对照，后续功能变化应直接更新对应行，不追加另一份重复记录。

“已实现”表示存在代码与入口；“有实机记录”只适用于记录中的设备、协议和链路；两者均不等于完整发布验收通过。
验收证据见 §7。§8 逐项标记体验改进的实施状态，未完成项不属于当前功能。

## 1. 共用核心与宿主边界

两端共用协议、授权、路由与 DNS 的 Go 实现；差异还包括宿主进程、交互流程、持久化策略和验证程度，不能全部归因于权限模型。

| 项目 | Windows / Linux / macOS | Android |
|---|---|---|
| 界面与宿主 | `cmd/connect-hub` + `internal/desktop`，mygo 原生窗口 | Kotlin + Compose + `HubVpnService`；Go 宿主为 `cmd/app-core` |
| 共用实现 | `vpn`、`appcore`、`routing`、`netpolicy`、`dnsmapping`、`workeripc` 等 | 同左，增加 `androidcore` 与 Kotlin 宿主适配 |
| aTrust | GUI 进程内的 `NewZJUConnector` | app-core 进程内的同一连接器 |
| EasyConnect | `connect-hub-worker` 子进程 | `libconnect_hub_worker.so` 子进程；同一内核源码，平台参数不同 |
| 宿主控制通信 | 直接调用 Go 服务；桌面入口不依赖 `coreipc` | Kotlin ↔ app-core 使用 `coreipc`；它与 worker IPC 是两个边界 |
| 原生交付 | 各平台主程序及配套组件 | arm64 的三个 Go PIE 可执行文件以 `.so` 放入 jniLibs；不是 JNI 库，无 cgo / NDK |
| relay | 独立边车进程 | app-core 内的 Controller / 客户端 |

依据：[协议分派](../../internal/vpn/easyconnect.go#L71)、[aTrust 连接器](../../internal/vpn/zju.go#L46)、
[桌面装配](../../internal/desktop/app.go#L397)、[Android 装配](../../internal/androidcore/control.go#L134)、
[桌面 relay](../../internal/desktop/relay_assembly.go)、[Android relay](../../internal/androidcore/share.go#L246)、
[Android 构建边界](../../android/README.md#2-架构)。

## 2. 网络接管与恢复

### 2.1 平台矩阵

| 能力 | Windows | Linux | macOS | Android |
|---|---|---|---|---|
| 用户 SOCKS5 / HTTP 端口、统一入口 | 有 | 有 | 有 | 当前配置显式禁用 |
| 系统代理托管 | 有 | 无 | 有；切换需管理员授权 | 无对应产品入口 |
| 历史“全局 TUN”档位 | 仅 aTrust；依赖 multitun 助手 | 无 | 仅 aTrust；默认发行包不含所需助手 | 无此桌面档位；使用 VpnService |
| 应用接管 | 进程 / Job Object | cgroup | 无 | 包名 / UID 范围 |
| 启动后恢复系统代理 | 有 | 无 | 不自动恢复 | 不适用 |
| 启动后恢复应用接管 | 不支持；助手启动需 UAC | 有；systemd socket 按需启动助手 | 无应用接管 | 显式恢复意图、网络稳定窗口、有限退避重试 |

依据：[平台矩阵](../README.md#平台能力矩阵已核实)、[档位判定](../../internal/desktop/capture_mode.go)、
[资源接管支持范围](../../internal/desktop/resource_tun.go#L175)、[Linux 恢复](../../internal/desktop/auto_capture_linux.go)、
[其他桌面平台恢复限制](../../internal/desktop/auto_capture_other.go)、[macOS 默认包](../MACOS-QUICKSTART.md#3-接管方式只有两档--一个历史选项)、
[Android 恢复协调](../../android/app/src/main/java/io/github/ehzyil/connecthub/recovery/RecoveryCoordinator.kt)。

### 2.2 Android 的准确边界

- 应用范围有 **全部、仅选择、排除选择**三种，对所有已连接网关共同生效；共享 UID 一起选择。工作资料需单独配置，当前选择器不提供跨资料统一管理。
- “全部应用”只说明应用范围。TUN 路由来自资源与保护历史、映射地址和 DNS，不能据此宣称全部互联网流量都会进 VPN。
- 配置最多 64 个接入点；Manager 与路由计划支持多个网关。这个数量不是已验证的并发容量，也不是“一个 VPN 接口只能连接一个网关”。
- `validateMobileConfig` 禁止用户代理端口、聚合监听和桌面本机软件项目。这是当前产品边界；worker 本身仍会监听回环 TCP，分享主机也会监听 LAN 端口，不能解释成 Android 禁止普通应用监听端口。

依据：[应用范围界面](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/CapturePage.kt#L38)、
[应用选择器](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/ApplicationPicker.kt#L37)、
[路由计划](../../internal/androidcore/tun_plan.go#L118)、[移动配置校验](../../internal/androidcore/control.go#L604)、
[worker 监听](../../third_party/zju-connect/internal/desktop/run.go#L202)。

| Android 数据能力 | 当前实现 |
|---|---|
| IPv4 TCP | 资源捕获与严格拨号已接入 |
| DNS TCP / UDP | 均有独立处理路径 |
| 非 DNS 的内网 IPv4 UDP | 有 `DialCapturedUDP` 路径；EasyConnect 需 L3 会话及 `strict_udp_ready` 能力，不能标成全部 UDP 都不支持；实网可用性需单独验收 |
| aTrust UDP | 尚未支持 |
| 公网 UDP 原出口 | 未支持；被捕获的 UDP 不能直接回退原网络，不代表未捕获的公网 UDP 全部被手机禁用 |
| IPv6 / IPv6-only / Private DNS | 当前不支持；物理网络缺少 IPv4 或启用了 Private DNS 时，上行监测会拒绝就绪 |

依据：[Android 数据面](../../internal/androidcore/dataplane.go#L79)、[捕获 UDP 边界](../../internal/vpn/captured.go#L50)、
[worker 能力](../../third_party/zju-connect/internal/desktop/run.go#L171)、
[上行限制](../../android/app/src/main/java/io/github/ehzyil/connecthub/network/UnderlayMonitor.kt#L80)、[Android 行为说明](../../android/README.md#6-上手须知行为细节)。

## 3. 资源、网站与诊断

| 能力 | 桌面 | Android |
|---|---|---|
| 网关资源 | 「内网服务」只含收藏与最近使用、网关发布两个区；统一搜索和全部/收藏/最近/已启用筛选，发布服务直接按接入点分组，保留单项/整组启停和详情 | 同一套筛选；发布应用分页、搜索、启停，另有 IP / 域名 / DNS 等规则快照 |
| 服务连通性检查 | 资源详情提供测试 | 已有“检查服务 TCP 连接”，最多 4 个明确目标；不验证 HTTP、登录权限或 Android 应用接管是否生效 |
| 路由预览 | 路由 / DNS 视图及策略管理 | 开发工具中可查 TCP / UDP / DNS，显示动作、目标、原因和归属 |
| 出口组、DNS 默认归属、拨号预算 | 有编辑入口 | 没有完整配置展示与编辑入口；仍复用共享路由引擎，不能写成核心完全没有策略能力 |
| 网站入口 | 首页「常用网站」无筛选、最多 8 项；内网服务页完整管理并分页，多个本机启动项目可选择 | 首页同名无筛选；收藏、最近使用、临时地址；数据来自共同资料库 |
| 浏览器 | 启动本机 Chrome / Edge / Chromium，使用代理和独立配置目录 | 用户选择外部浏览器；校验实际接管范围，允许明确确认后调整范围并打开 |
| 业务访问记录 | 原有成功 / 失败筛选、实际出口和路由详情；另装配共同结构化采集器 | 连接页最近三条受管失败、完整详情与切换后成功记录；内存有界缓存、清空/重启/缺口提示、当前接入点操作；不推断 HTTP、TLS 或包名，待设备验证 |
| 操作诊断 | 设置内统一分类日志：全部/访问/运行/TUN 与接管；按筛选复制或清空窗口缓存，保留文件日志 | 最多 200 条，中文说明、聚合、严重级、失败筛选；导出原始 `time/operation/code` 到下载目录 |

依据：[桌面资源](../../internal/desktop/apps_view.go)、[策略界面](../../internal/desktop/routeview.go)、
[桌面磁贴](../../internal/desktop/dashboard_simple.go#L93)、[代理浏览器](../../internal/desktop/browser.go#L22)、
[分类日志与路由详情](../../internal/desktop/logs_unified.go)、[Android 资源快照](../../internal/androidcore/resources.go#L50)、
[服务检查](../../internal/androidcore/service_probe.go)、[预览字段](../../internal/androidcore/preview.go)、
[服务页面](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/ServicesPage.kt)、
[浏览器范围调整](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/WebsiteLauncher.kt)、
[操作诊断](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/Diagnostics.kt)、
[共同终态契约](../../internal/accesslog/event.go)、[有界分页](../../internal/accesslog/store.go)、
[Android 业务详情](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/AccessFailuresPage.kt)。业务记录独立复制/导出，默认去除目标；现有操作诊断不增加资源或账号。

## 4. 认证、安全与分享

| 能力 | 桌面 | Android |
|---|---|---|
| 密码与二次认证 | 密码、图片验证码、短信、动态口令等共享认证流程 | 同类流程；待办认证可稍后处理，弹窗有时限和防截屏标志 |
| 企业微信 | 专用扫码窗口、Go 轮询与客户端确认路径；部分失败交给真实浏览器 | 有 wecom 配置及 external 回填路径；没有同等专用闭环，真实流程仍需验收 |
| CAS / IDaaS 等 SSO | 真实浏览器完成，CDP 接回授权结果 | 外部浏览器 + 手工粘贴返回结果，属于实验路径 |
| 网关证书指纹 | 手动探测与信任入口限 EasyConnect | 同样限 EasyConnect；两端 aTrust 均不能宣称已强制执行此指纹 |
| 网关密码 / TOTP | 默认系统凭据库，写入失败仅保留内存；兼容显式选择的旧文件后端 | 默认 Service 内存，显式保存时用 Keystore 中的密钥加密，密文落应用私有文件 |
| 会话持久化 | 有独立 JSON 文件存储 | 内存默认；与凭据分开选择是否加密保存 |
| LAN 分享主机 / 接收端 | 两侧均有，支持口令、发现、配对与撤销 | 两侧均有，资源进入 VpnService；导入的 `lan_relay` 不能再次分享 |
| 分享主机恢复 | 桌面有恢复分享的路径 | 启动时把已有分享置为暂停；保留身份，等待明确恢复；换网也会暂停 |
| 防火墙与组播 | Windows 配置分享防火墙规则，公用网络类别不适用；其他桌面平台仍需网络环境允许 | 不配置桌面防火墙规则，Wi-Fi 发现使用 MulticastLock；不能据此保证任意网络都可达 |

依据：[桌面认证](../../internal/desktop/credentials.go#L29)、[企业微信](../../internal/desktop/wecom_static_qr.go)、
[Android 认证](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/AuthenticationPrompt.kt)、
[指纹执行边界](../../internal/model/model.go#L156)、[默认及旧凭据后端](../../internal/desktop/app.go#L331)、
[桌面会话文件](../../internal/vpn/session_state.go#L181)、[Android 密钥与密文](../../android/app/src/main/java/io/github/ehzyil/connecthub/security/SecretVault.kt)、
[分享暂停策略](../../internal/androidcore/share_identity.go#L33)、[桌面分享](../../internal/desktop/lanshare.go)、
[组播锁](../../android/app/src/main/java/io/github/ehzyil/connecthub/network/LanMulticast.kt)。

Android 分享主机的证书私钥与 v1 token 是单独的存储类别：
`OpenShareSecrets` 使用 `noBackupFilesDir/app-core/lan-share` 下的私有文件后端，
不能套用“所有秘密均由 Keystore 加密”的描述。分享接收端导入的凭据则经过 `MemoryHost/SecretVault` 保存。
见 [主机身份](../../internal/androidcore/share_identity.go#L17)、[私有文件写入](../../internal/store/store.go#L407)、
[接收端凭据保存](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreController.kt#L557)。

## 5. 界面与日常使用

| 能力 | 桌面 | Android |
|---|---|---|
| 主导航 | 完整模式三页（接入点/内网服务/本机软件），日志合并至设置；另有简单模式 | 连接 / 内网服务 / 设置三页 |
| 设置 | 通用、网络与接管、日志、关于；Windows 额外提供维护 | 连接与恢复、外观、诊断、开发工具入口 |
| 本机软件项目 | 代理浏览器、TCP 转发；Windows / Linux 额外支持软件 TCP 接管 | 不提供桌面软件启动与端口转发项目 |
| 常用接入点置顶 | 多个置顶；离线快捷连接，在线去重；视图测试通过，实机待验 | 已接入多个置顶，旧单置顶自动迁移；核心保存、界面按共同规则排序，实机待验 |
| 外观 | 跟随系统 / 浅 / 深，三种配色 | 浅 / 深，持久化选择 |
| 桌面运维 | 托盘、单实例、更新检查、内存策略；清理器仅 Windows | 无对应桌面入口；使用 Service、通知、停止全部与恢复状态 |

依据：[桌面导航](../../internal/desktop/pagenav.go)、[设置分区](../../internal/desktop/settings_view.go#L55)、
[清理器平台](../../internal/desktop/cleanup.go#L23)、[本机软件](../../internal/desktop/localapps.go)、
[Android 首页](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubScreen.kt)、
[Android 设置](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubSettingsPage.kt)。
桌面的 128 MiB 是 Go 运行时软内存上限，不是主程序与全部子进程的内存硬上限，见 [内存策略](../../internal/desktop/memory.go#L10)。

## 6. 数据格式是否一致

**核心配置与网站/置顶/最近资料已经共用格式；整套用户数据仍有平台差异，不能把数据目录或 config.json 直接互拷当作受支持的迁移方式。**

| 数据类别 | 桌面 | Android | 一致性与迁移边界 |
|---|---|---|---|
| 核心配置 | 数据目录 `config.json` | `noBackupFilesDir/app-core/config.json` | 共用 `model.Config` 与 `store.Open`，当前 `version=1`，顶层为 `version/settings/points/localApps`；允许的值与默认值不同 |
| 接入点元数据 | `points[]` | 同一结构 | 名称、协议、地址、账号、认证方式、DNS、证书指纹等字段共用；移动端另有限长、ID、数量与功能校验；不含网关密码/TOTP |
| 路由策略 | `settings` 中的出口组、规则、DNS 绑定、预算 | 同一配置模型，缺少桌面的编辑界面 | 数据结构共用不等于有同等 UI，也不表示存在已验收的导入流程 |
| 网站与收藏 | `user-library.json` 记录收藏和本机最近，原 `localApps` 保留项目启动配置 | 同一文件/schema，Kotlin 通过核心命令写入；旧 `website-shortcuts.json` 仅作为迁移源和备份 | 相同共享字段、同一 Go 写入规则；最近仍限本机，没有同步功能 |
| 外观 / 常用点 | 外观在 `settings.appearance/theme`；多个置顶存于 `user-library.json.shared.pointPreferences` | 外观仍为 `hub-presentation/dark-theme`；旧单置顶迁入同一 `pointPreferences`，可置顶多个点 | 置顶格式/排序一致，外观设置保持平台差异 |
| 自动恢复 / 应用范围 | 桌面配置中的相关开关与本机项目 | `recovery-intent.json`，含恢复意图、接入点 scope、包名范围 | 不同；Android 包名与桌面进程路径不可直接替代 |
| 网关凭据 | 系统凭据库；兼容旧 `secrets.json` | 内存或 `secret-vault/*.bin` 加密文件 | 不同；Android 密文依赖本机 Keystore、安装标识和接入点 scope，拷文件不能在 PC 解密 |
| 会话与资源网关状态 | `atrust/<id>.json`、`.resource.json`、scope 元数据 | 相同核心状态的宿主存储适配，持久化时为 vault 密文 | 底层状态可复用，但落盘封装、授权与密钥不同，不是通用会话迁移包 |
| relay 资源历史 | `relay-known/<id>.json` | app-core 目录下同名结构 | 共用 `RelayKnown` schema 1；历史只用于保护归属，不授予访问权限，复制它不能代替配对或登录 |
| 分享主机身份 | 默认由桌面 SecretStore 保存 | `app-core/lan-share` 私有文件后端 | 后端不同；不能与分享接收端的 Keystore 密文混为一谈 |

依据：[Config](../../internal/model/model.go#L446)、[配置加载](../../internal/store/store.go#L55)、
[Android 默认配置及校验](../../internal/androidcore/control.go#L64)、[桌面浏览器项目结构](../../internal/model/localapp.go#L21)、
[Android 资料投影与旧源读取](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/UserLibrary.kt)、
[Android 外观](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/AppearanceStore.kt)、
[恢复意图](../../android/app/src/main/java/io/github/ehzyil/connecthub/recovery/RecoveryIntent.kt)、
[保护历史](../../internal/store/relay_known.go#L44)、[vault 加密与作用域](../../android/app/src/main/java/io/github/ehzyil/connecthub/security/SecretVault.kt#L114)。

例如，桌面配置常见的 `aggregateEnabled=true`、非零 `socksPort` 或非空 `localApps`
会被 Android 的 `validateMobileConfig` 拒绝；两端同为 JSON、同为 version 1 并不能消除这些限制。
局域网分享的口令/配对是连接某个分享主机的交换协议，也不是整份配置或收藏的同步功能。

已定义可移植白名单与离线转换接口，临时目录测试覆盖 PC→Android→PC 的网站、置顶与稳定引用；
待确认指纹保留在离线审阅对象，不建立运行配置中的证书信任。目标平台仍需选择接管范围、浏览器与恢复意图，
网关凭据及设备配对走各自授权流程。当前没有正式迁移 UI、后台同步或目录互拷入口，见
[离线转换](../../internal/appcore/portable_draft.go) 和 [往返测试](../../internal/androidcore/portable_test.go)。

## 7. 实机与交付状态

| 范围 | 已有证据 | 不能扩大解释的部分 |
|---|---|---|
| 桌面 | Windows / Linux 有专项记录，跨端分享另见 Android 后续记录 | macOS 未逐项实机验收；不能把三个桌面平台统一标成“全部验证通过” |
| Android 连接与分享 | 2026-11-29 的 NX721J / Android 14：Android 主机 → Linux 客户端业务、mDNS、Linux 桌面 v2 配对、Windows 主机 → Android 接收端页面访问 | 不是所有网关、所有方向、所有 Android 版本与多网关并发的完整验收 |
| 锁屏 / Doze / 升级 | 同一设备有锁屏等待解锁、升级数据一致性、息屏与强制深睡记录；主机业务保持，深睡 mDNS 发现降级 | 不能推广成所有厂商长期后台可靠 |
| Android → Windows 接收端 | 后续检查表记有用户实机确认 | 记录明确没有在仓库设备上复现，应保留证据等级 |
| 发布 | Android 候选打包、外部签名入口与收据校验已实现；`release_approved=false` | 实际外部签名与干净来源证据、Android 10/16 与 16 KiB 等完整矩阵尚缺；Always-on / 锁定模式未完成 |
| 本次跨端体验（2026-12-01） | 三轮 Standards / Spec review 共确认 7 项问题，修复复测通过；Go 全量单测/build/vet、8 包 race、Windows/macOS 交叉编译；官方锁定环境下 Android 102 项 JVM、两种 lint、两种 APK/测试 APK/收据校验通过；Linux 实际窗口与 Chrome 的隔离冒烟通过 | 使用 development 模式；Linux 冒烟采用测试连接器和回环页面，不代替真实网关及完整交互验收；ADB 无设备，Android 与 Windows/macOS 实机验收待完成 |

依据：[桌面专项](lan-relay-discovery-2026-11-24.md)、[macOS 边界](../MACOS-QUICKSTART.md#connect-hub--macos-用户快速入门手册)、
[Android 后续实机记录 §八点二至八点四](../review/android-lan-sharing-2026-11-29.md#八点二最终设备验收2026-11-29-深夜nx721j--android-14)、
[Android 当前交付边界](../../android/README.md#1-现状与边界)、[签名与收据](../../android/app/build.gradle.kts#L146)。
历史记录按具体链路和时间引用；早先“HTTP 403，原因未定”不能覆盖后续 `/login` 返回 200 或另一条分享链路的页面访问证据。

## 8. 能直接改善体验的差异

以下按减少重复操作、缩短失败后的处理路径梳理。已落地项目注明当前实现，后续建议不作为已支持能力。

已选定的 PC 最近使用、常用点置顶、统一搜索，以及 Android 业务失败详情和共同数据格式，见
[跨端体验与统一数据格式实施方案](../plans/cross-platform-experience-data-2026-12-01.md)。两端已接入同一资料库、迁移器和核心命令；PC 置顶、收藏/最近与统一搜索、Android 业务详情均已接入。[离线转换](../../internal/appcore/portable_draft.go) 与 [往返测试](../../internal/androidcore/portable_test.go) 已覆盖稳定引用及待确认指纹；尚无正式导入/同步 UI，设备验收仍待进行。依据：[PC 资料与排序](../../internal/desktop/library_view.go)、[网站管理](../../internal/desktop/library_sites.go)、[成功启动记录](../../internal/desktop/library_actions.go)、[后台搜索](../../internal/desktop/catalog_view.go)、[服务操作](../../internal/desktop/catalog_actions.go)、[交互测试](../../internal/desktop/catalog_view_test.go)、[Android 资料命令](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreController.kt)。

| 体验能力 | 现有差异 | 可借鉴方向与用户收益 |
|---|---|---|
| 收藏 + 最近使用 | 两端已使用共同资料库；PC 增加列表与项目关联，Android 自动迁移旧网站文件 | 减少重复输入网址；最近只记录浏览器成功启动，迁移与操作逻辑测试通过，真实浏览器待验 |
| 常用接入点置顶 | 两端均支持多个置顶；PC 增加离线快捷入口，Android 迁移旧单置顶 | 常用点离线也能快速找到；排序与迁移测试通过，设备与三桌面实机体验待验 |
| 首页直接打开常用网站 | 两端首页均展示最多 8 个收藏/最近网站，收藏优先、组内按最近打开时间排序 | 从首页直接访问常用入口，完整列表保留全部资料；实际窗口与浏览器待验 |
| 同一处搜索网站与网关服务 | Android 服务页已有搜索；PC 也已接入网站/最近/网关服务统一索引，本机项目管理仍独立 | 两端均减少查找入口的成本；PC 简单模式与真实窗口体验待实机 |
| 出错后就地修复 | Android 打开网站时可确认调整浏览器接管范围并继续打开；不只是拒绝访问 | 保留这种“说明原因 → 明确确认 → 修复后继续原动作”的流程，减少来回跳设置；各平台按自身接管模型实现 |
| 最近失败与业务原因 | PC 有业务失败摘要和实际出口详情；Android 已接入业务终态记录、失败建议和接入点处理入口 | 当前没有可靠 serviceId 时不显示历史服务探测按钮，不按域名猜唯一服务；逐应用归因仍需额外能力 |
| 诊断的整理与导出 | Android 有中文说明、同类聚合、严重级、下载目录导出；PC 以原始日志与复制为主 | PC 可借鉴一键导出与面向用户的原因/处理建议，减少排障沟通成本 |
| 外部认证自动完成 | PC 浏览器认证可自动接回结果；Android 仍手工粘贴 | Android 补可靠回传与取消/过期处理，减少认证过程中切换应用和手抄结果 |
| 主题跟随系统 | PC 已有，Android 仅浅/深手动选择 | Android 可补跟随系统，减少昼夜切换时的重复设置 |

依据：[Android 共同资料投影与旧源迁移](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/UserLibrary.kt)、
[首页置顶与网站](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubScreen.kt#L138)、
[服务搜索](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/ServicesPage.kt#L83)、
[浏览器就地调整](../../android/app/src/main/java/io/github/ehzyil/connecthub/ui/WebsiteLauncher.kt#L101)、
[PC 磁贴](../../internal/desktop/dashboard_simple.go#L93)、[PC 快捷入口](../../internal/desktop/shell_launcher.go#L26)、
[PC 最近失败](../../internal/desktop/access_view.go#L61)。其余认证、主题与诊断依据见 §3–§5。

收藏只保存用户入口，不授予网关权限。共同网站记录的 `pointRef` 经本机绑定解析为界面中的 `pointId`，用于整理，打开网站仍由网关授权和路由决策决定；
`local.recents[].lastOpenedAt` 记录成功发起浏览器打开动作，不证明站点可达或登录成功。两端保留这些语义，
不要把“收藏了”“浏览器打开了”显示成“已连通”。
