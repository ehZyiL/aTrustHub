# Connect Hub 文档（核实版）

现状文档只收**已对源码逐条核实的结论**，不收历史过程记录。
`plans/` 单独保存方案、验收门禁及阶段实施记录；其中未完成的目标结构和任务不能作为已实现能力引用。

历史过程记录（19 份带日期的验收/实施记录）仍留在仓库外的 `easy-connect/docs/`，
它们没有搬进来，原因是：内容大量互相覆盖、协议版本号已过期、部分结论与当前代码相反。
这些记录的**每一条错误与过期项**已整理到 [review/errata.md](review/errata.md)，
需要追溯现场证据时去原始文件，需要判断"现在到底是不是这样"时看本目录。

## 核实基线

| 项 | 值 | 出处 |
|---|---|---|
| Worker IPC | **v8** | `internal/workeripc/protocol.go` `Version = 8`。验证码弹窗可用 `captcha_refresh` 请求当前会话的新图片；授权桌面版在 `start` 前依次交换 `license_begin`、`license_challenge`、`license_grant`、`license_ready` |
| Windows 提权助手 | **v7** | `internal/wincapture/protocol.go` `ProtocolVersion = 7` |
| Linux 提权助手 | **v11** | `internal/capture/protocol_linux.go` `ProtocolVersion = 11` |
| 局域网分享协议 | **v1** | `internal/relay/protocol.go` `ProtocolVersion = 1`。桌面授权版在 `internal/relay/peer_license.go` 额外要求 `/v3/runtime-license` 与 `Hub-Runtime-Channel` |
| 局域网分享边车 | **v3** | `internal/relay/process/process.go` `ProtocolVersion = "relay-process-v3"`（本地许可握手、续期及暂停） |
| 局域网发现草案 | **v1** | `internal/relay/discovery/contract/types.go` `DraftVersion = 1` |
| 清理器（仅 Windows） | **v3** + 能力 `cleanup-task-v2` | `cmd/app-cleanup/main.go` `ProtocolVersion = 3` |
| Hub 模块 | `GO 1.27.3`（构建锁 **1.27.4**） | `go.mod` 的 `go` 指令与 `packaging/build-inputs.json` 的 `go` |
| Android 工具链 | minSdk **29** / compile+target **36** / build-tools **36.0.0** / JDK **17** / Gradle **8.13** / AGP **8.13.2** / Kotlin **2.2.21** | `packaging/build-inputs.json` 的 `android` 对象；Gradle 读同一份锁 |
| 应用构建标识 | 桌面 `0.3.9`；Android `0.3.9`（versionCode `14`） | `internal/desktop/app.go` `version`/`appBuild`；`android/app/build.gradle.kts` `versionCode`/`versionName` |
| 桌面许可构建配置 | 必填 `issuer`/`clientId`/`build`/`publicKeys`；可选 `product`/`serviceId`/`audience`/`features`/`maxTtlSeconds`/`docsUrl` | `internal/license/config.go` 的 `ParseDesktopBuildConfig`、`packaging/desktop-license/README.md`；内核侧约定见 `hublicense.LeasePolicy` |

任何给出不同协议号的文档（v3/v4/v5/v8/v9 等）都已过期，不要据此排障。

**桌面端专项实机记录**（含分享链路、闭共享、口令时序）：
[design/lan-relay-discovery-2026-11-24.md §19.1](design/lan-relay-discovery-2026-11-24.md)。
该节同时列出了**仍未验证**的项（跨机发现、Windows 入站 5353、macOS 分支、规模），
引用之前先看那张表；后续桌面与 Android 的跨设备链路见下方 Android 记录。

**最近一次 Android 真机验证**：局域网分享的主机与接收端见
[review/android-lan-sharing-2026-11-29.md](review/android-lan-sharing-2026-11-29.md)（§六–§八）：
主机分享 + v1 口令跨设备业务链路、mDNS 发现、Linux 桌面 v2 配对、Windows 主机 → Android 接收端业务、
覆盖升级数据一致性、锁屏/Doze 已有指定设备的实测。Always-on / 锁定模式未完成；外部 release 签名入口
已实现，但实际签名与干净来源证据仍缺。T09/L5 的 Android 10/16、16 KiB 等完整矩阵尚未完成。旧的实网目标页记录见
[review/android-device-validation-2026-11-29.md](review/android-device-validation-2026-11-29.md)（当时 HTTP 403）。

## 目录结构

```text
docs/
├── README.md            本文件：索引、核实基线、平台能力矩阵
├── DEVELOPMENT.md       开发、测试与打包手册（含 Android）
├── BACKUP-SYNC.md       备份与多端同步：加密信封、WebDAV 约束、合并规则、恢复流程
├── WINDOWS-QUICKSTART.md / LINUX-QUICKSTART.md / MACOS-QUICKSTART.md  平台入门（前两者同时装入发行包）
├── WINDOWS-IMPLEMENTATION.md  Windows 技术实现说明
├── design/              设计（已核实）—— 回答“具体怎么实现的”
│   ├── architecture.md  进程模型、构建上下文、模块边界、运行时约定
│   ├── platform-differences.md  桌面/Android 功能、体验、数据格式与验收边界
│   ├── networking.md    四种接管方式、路由与 DNS 归属、范围边界
│   ├── recovery.md      退出顺序、事务日志、生效时机、硬杀矩阵、已知缺口
│   ├── lan-relay-sharing-plan-2026-11-24.md          局域网分享：需求与 UI/UX（已实现）
│   ├── lan-relay-sharing-implementation-2026-11-24.md 局域网分享：协议/生命周期/验收（已实现）
│   ├── lan-relay-discovery-2026-11-24.md             局域网分享自动发现：协议/缓存/生命周期（已实现）
│   └── maintenance.md   依赖升级与旧路径清理的维护约定
├── review/
│   ├── errata.md        旧文档勘误 —— 回答“旧说法哪里不对”
│   ├── android-usability-review-2026-11-29.md   Android 三轮代码/规格审查与修复
│   ├── android-device-validation-2026-11-29.md  Android 真机回归与实网验收状态
│   ├── desktop-licensing-2026-12-03.md         桌面强制许可的候选版本、自测与评审步骤
│   ├── upload-throughput-2026-12-10.md        上传吞吐归因（L3 TCP-in-TCP）与实测/复测方法
│   ├── ci-build-optimization-2026-12-13.md    CI 构建优化：配额台账、缓存分层、被数据否掉的方案
│   └── android-lan-sharing-2026-11-29.md        Android 分享 T01–T08 实施与待实机清单
├── plans/               方案与阶段记录 —— 回答“接下来怎么改、如何验收”
│   ├── component-boundaries-2026-11-26.md  项目结构与可选组件重构方案
│   ├── desktop-licensing-2026-11-27.md     桌面强制许可（cf-auth）方案
│   ├── android-support-2026-11-26.md       Android 支持方案、阶段计划与验证边界
│   ├── android-reference-projects-2026-11-27.md  两个 Android 参考项目源码分析与重构建议
│   ├── android-core-implementation-2026-11-27.md 最小核心重构与 Android 工作包、接口及验收门禁
│   ├── p5-relay-process-2026-11-27.md       Relay 子进程边界与验证记录
│   ├── lan-invitation-pairing-2026-11-27.md        邀请配对（口令/PAKE）方案
│   ├── lan-invitation-pairing-fixes-2026-11-27.md  上述方案的修复轮与验证
│   ├── p6-desktop-layout-2026-11-27.md      桌面包与根目录整理方案及验收
│   ├── p6-desktop-followup-2026-11-27.md    桌面主文件职责拆分
│   ├── p6-lan-desktop-followup-2026-11-27.md LAN 职责整理与依赖检查
│   └── p6-resource-validation-2026-11-27.md 当前版本配套构建与资源复测
├── roadmap.md           未完成事项 —— 回答“还差什么”（拆成代码可判定 / 待实机）
└── assets/              README 引用的 4 张界面截图
```

分类原则：按“打开它要回答什么问题”分——**怎么实现**（design）/**哪里不对**（review）/**怎么改与验收**（plans）/**还差什么**（roadmap）/**素材**（assets）。

## 文档地图

| 文档 | 回答什么问题 |
|---|---|
| [DEVELOPMENT.md](DEVELOPMENT.md) | 如何开发、测试和打包；所有命令在产品根目录执行 |
| [BACKUP-SYNC.md](BACKUP-SYNC.md) | 备份与多端同步：哪些数据跨设备、信封怎么加密、WebDAV 有哪些坑、冲突与缩水保护、恢复怎么预览 |
| [WINDOWS-QUICKSTART.md](WINDOWS-QUICKSTART.md) / [LINUX-QUICKSTART.md](LINUX-QUICKSTART.md) / [MACOS-QUICKSTART.md](MACOS-QUICKSTART.md) | 如何安装与使用（桌面三平台） |
| [../android/README.md](../android/README.md) | Android 功能边界、架构、构建、测试与收货 |
| [WINDOWS-IMPLEMENTATION.md](WINDOWS-IMPLEMENTATION.md) | Windows 平台底层实现 |
| [design/architecture.md](design/architecture.md) | 进程怎么分、谁提权、内核源码有几个真源、模块边界、平台能力 |
| [design/platform-differences.md](design/platform-differences.md) | 桌面与 Android 实际功能和体验差异；配置、收藏、凭据是否共用格式，哪些不能直接互拷 |
| [design/networking.md](design/networking.md) | 四种网络接管方式各自怎么实现、路由与 DNS 归属怎么判、范围边界到哪 |
| [design/recovery.md](design/recovery.md) | 正常退出与硬杀分别会清理什么、事务日志在哪、还剩哪些洞 |
| [design/maintenance.md](design/maintenance.md) | 依赖升级与旧路径清理的维护约定 |
| [design/lan-relay-sharing-plan-2026-11-24.md](design/lan-relay-sharing-plan-2026-11-24.md) | 局域网分享要做什么、UI/UX 怎么组织、哪些能力刻意不做 |
| [design/lan-relay-sharing-implementation-2026-11-24.md](design/lan-relay-sharing-implementation-2026-11-24.md) | 分享协议 v1、严格出口边界、启停/恢复顺序，以及当时的验证证据与未验证项（端点表关于租约续期与 ETag 的描述已被后续修复超越，见 [review/errata.md](review/errata.md) F 节） |
| [design/lan-relay-discovery-2026-11-24.md](design/lan-relay-discovery-2026-11-24.md) | 自动发现的后端选型、DNS-SD 协议 v1、缓存上限、发布/浏览生命周期与验收用例；§19.1 为桌面专项记录，跨 Android 链路另见后续记录 |
| [review/errata.md](review/errata.md) | 旧文档哪些说法与代码不符、错在哪 |
| [review/desktop-quickstart-review-2026-12-02.md](review/desktop-quickstart-review-2026-12-02.md) | 三份桌面手册逐项审查、Linux 单点登录修复、实测范围与待验条件 |
| [review/desktop-licensing-2026-12-03.md](review/desktop-licensing-2026-12-03.md) | 桌面强制许可的双仓候选版本、三轮自测数字、同事评审步骤与复核补充 |
| [review/ci-build-optimization-2026-12-13.md](review/ci-build-optimization-2026-12-13.md) | CI 构建优化的思路与实测：配额怎么算、缓存分几层、哪些改动被数据否掉、发布为什么该走 dispatch |
| [review/upload-throughput-2026-12-10.md](review/upload-throughput-2026-12-10.md) | 上传只有 ~50 KB/s 的归因：L3 隧道 TCP-in-TCP 使内层 cwnd 塌陷，每连接 TCP 隧道实测快 22 倍；含实测数据、已排除假设、观测开关与复测矩阵 |
| [review/android-usability-review-2026-11-29.md](review/android-usability-review-2026-11-29.md) | Android 三轮审查（Standards/Spec）、数据与设备边界、收尾验证 |
| [review/android-device-validation-2026-11-29.md](review/android-device-validation-2026-11-29.md) | Android 真机回归 31+1 项、覆盖安装数据一致性、实网验收未通过的原因 |
| [review/android-lan-sharing-2026-11-29.md](review/android-lan-sharing-2026-11-29.md) | Android 局域网分享实施落点、门禁结果、设备验收（主机/接收端/Doze）与未验证清单 |
| [review/android-lan-sharing-review-2026-11-29.md](review/android-lan-sharing-review-2026-11-29.md) | 分享功能第三轮审查的 12 项发现、逐项判断与修复状态 |
| [review/lan-relay-sharing-review-e888e47-2026-11-24.md](review/lan-relay-sharing-review-e888e47-2026-11-24.md) | 局域网分享合并前的 10 项审查发现（S1–S3、R1–R7）与复现方式 |
| [review/lan-relay-sharing-remediation-e888e47-2026-11-24.md](review/lan-relay-sharing-remediation-e888e47-2026-11-24.md) | 上述 10 项的处理方案、约束与验收用例 |
| [releases/](releases/) | 每个版本的 Release 正文（`v<版本>.md`，由 `Release Notes` 工作流回填到 GitHub Release） |
| [roadmap.md](roadmap.md) | 哪些"未完成"是代码可判定的、哪些只能等实机 |
| [plans/component-boundaries-2026-11-26.md](plans/component-boundaries-2026-11-26.md) | 从分享分支推进结构重构的阶段、组件边界、资源预算和验收方式（P0/P1 已有实现，后续待实施） |
| [plans/android-support-2026-11-26.md](plans/android-support-2026-11-26.md) | Android 原生壳与独立 Go 核心方案、A0–A5 依赖/估算/验收；W07–W14 已实现，当前状态与边界以 [../android/README.md](../android/README.md) 为准，门禁未整体通过 |
| [plans/android-reference-projects-2026-11-27.md](plans/android-reference-projects-2026-11-27.md) | Cedar17/zju-connect-android 与 PureConnect 固定源码分析、可借鉴机制、不能照搬的部分及 10 项优化/重构优先级 |
| [plans/android-core-implementation-2026-11-27.md](plans/android-core-implementation-2026-11-27.md) | A0 实证 → R1–R5 最小重构 → Android MVP 的详细接口、调用点迁移、W00–W14 提交工作包、工期、验证与回退 |
| [plans/android-a0-evidence-2026-11-27.md](plans/android-a0-evidence-2026-11-27.md) | W00/W01 探针 APK、fd 适配及历史构建；已追加 Android 14 局部设备证据，G0 仍待验 |
| [plans/android-r1-underlay-2026-11-27.md](plans/android-r1-underlay-2026-11-27.md) | W02/W03 上行注入、认证/在线/证书探测与 Worker 平台参数；已编译，回归与设备待验 |
| [plans/android-r2-session-state-2026-11-27.md](plans/android-r2-session-state-2026-11-27.md) | W04 会话存储、作用域与保存代次，桌面兼容适配和全部调用点迁移；回归待验 |
| [plans/android-r3-appcore-2026-11-27.md](plans/android-r3-appcore-2026-11-27.md) | W05 配置事务、共享凭据策略、无头应用服务、只读状态和桌面写点迁移；回归待验 |
| [plans/android-r4-r5-control-2026-11-27.md](plans/android-r4-r5-control-2026-11-27.md) | W06 coreipc、宿主存储/认证、真实 app-core、Worker 预检与 Android 实际依赖审计；门禁待验 |
| [plans/android-w07-host-2026-11-27.md](plans/android-w07-host-2026-11-27.md) | W07 Android 核心宿主、内存凭据/会话、网络失效边界和调试页；构建完成，设备与回归待验 |
| [plans/android-w08-tun-2026-11-27.md](plans/android-w08-tun-2026-11-27.md) | W08 TUN 事务、IPv4 Device、Manager TCP/UDP handler 与手动 IP 资源接管；构建完成，G3 待验 |
| [plans/android-w09-dns-2026-11-27.md](plans/android-w09-dns-2026-11-27.md) | W09 双协议映射 DNS、原子保护清单、应用名单和最终严格拨号；构建完成，G3 待验 |
| [plans/android-w10-vault-2026-11-27.md](plans/android-w10-vault-2026-11-27.md) | W10 设备密钥、作用域密文、保存策略和备份排除；构建检查，设备与回归待验 |
| [plans/android-w11-recovery-2026-11-27.md](plans/android-w11-recovery-2026-11-27.md) | W11 网络/核心恢复、显式意图、有限重试、自动接管更新和共享关闭期限；构建完成，G4 待验 |
| [plans/android-w12-ui-2026-11-27.md](plans/android-w12-ui-2026-11-27.md) | W12 接入点 CRUD、资源和应用开关、路由预览、应用选择及安全诊断；设备认证矩阵 G5 待验 |
| [plans/android-w13-delivery-2026-11-28.md](plans/android-w13-delivery-2026-11-28.md) | W13 候选打包、外部测试签名入口/验证收据、CI、边界修复及已有回归/设备结果；新增签名代码未验证，完整验收与实际测试签名待补 |
| [plans/android-w14-refactor-evaluation-2026-11-28.md](plans/android-w14-refactor-evaluation-2026-11-28.md) | W14 两套 gVisor 的已有依赖/文件/符号采样，R8–R10 保留决策和后续立项条件；运行资源测量及替代试验未完成 |
| [plans/android-usability-2026-11-28.md](plans/android-usability-2026-11-28.md) | 对照 Windows 优化连接、服务与设置；自动加载接入点、收藏、浏览器范围、操作反馈及本轮 25 项设备 / 12 项本地验证 |
| [plans/cross-platform-experience-data-2026-12-01.md](plans/cross-platform-experience-data-2026-12-01.md) | 共同资料库、PC 常用网站/置顶/统一搜索、Android 业务详情及离线投影往返；§10 为 PC 分类日志，§11 为 PC 对齐手机的命名、筛选和服务页修正；审查和待实机范围分别记录 |
| [plans/android-lan-sharing-2026-11-28.md](plans/android-lan-sharing-2026-11-28.md) | 第 3 版：主机启动/换网策略、文件身份、发现 IPC、接收端映射复用；T01–T11 任务依赖与验收；T01–T08 已实施并部分实机验证，T10 的 v1 导入已实施，T09/T11 与接收端发现/配对页待做（见 [review/android-lan-sharing-2026-11-29.md](review/android-lan-sharing-2026-11-29.md)） |
| [plans/p0-baseline-2026-11-26.md](plans/p0-baseline-2026-11-26.md) | 统一构建入口、固定来源、首次内存对照、生命周期反馈与后续预算（阶段性证据） |
| [plans/p1-lifecycle-2026-11-26.md](plans/p1-lifecycle-2026-11-26.md) | 按需启停、取消与任务退出、十轮回归、P1 内存复测及平台限制 |
| [plans/p5-relay-process-2026-11-27.md](plans/p5-relay-process-2026-11-27.md) | Relay 子进程边界、授权数据通道、按需发现生命周期与自动验证结果 |
| [plans/p6-desktop-followup-2026-11-27.md](plans/p6-desktop-followup-2026-11-27.md) | 桌面主文件按职责拆分、声明等价与回归记录 |
| [plans/p6-lan-desktop-followup-2026-11-27.md](plans/p6-lan-desktop-followup-2026-11-27.md) | LAN 页面、生命周期、网卡与历史保护职责及依赖检查 |
| [plans/p6-resource-validation-2026-11-27.md](plans/p6-resource-validation-2026-11-27.md) | 当前版本配套构建、三轮空闲与十轮启停资源复测及限制 |
| [plans/p2-contracts-2026-11-26.md](plans/p2-contracts-2026-11-26.md) / [p3-cleanup](plans/p3-cleanup-2026-11-26.md) / [p4-kernel](plans/p4-kernel-2026-11-26.md) | 契约单源化、清理任务边界、内核提交与固定输入 |
| [plans/desktop-licensing-2026-11-27.md](plans/desktop-licensing-2026-11-27.md) | 桌面强制许可（cf-auth）方案：两仓工作树待评审，P3/P5 未闭环，验证记录见 [review/](review/desktop-licensing-2026-12-03.md) |
| [plans/lan-invitation-pairing-2026-11-27.md](plans/lan-invitation-pairing-2026-11-27.md) / [fixes](plans/lan-invitation-pairing-fixes-2026-11-27.md) | 邀请配对（口令/PAKE）方案与修复轮 |
| [plans/fix-relay-import-2026-11-27.md](plans/fix-relay-import-2026-11-27.md) | 导入分享连接的取消/清理与 UI 卡顿修复 |
| [plans/share-lifecycle-worktree-validation-2026-11-27.md](plans/share-lifecycle-worktree-validation-2026-11-27.md) | 隔离工作树上的分享生命周期探针与启动锁结论 |
| [plans/android-usability-delivery-2026-11-28.md](plans/android-usability-delivery-2026-11-28.md) | Android 易用性改造的交付记录 |

## 平台能力矩阵（已核实）

判定来源：`platform_{windows,linux,darwin}.go`、`resource_tun.go`、`capture_mode.go` `captureSupported`。
Android 单独判定（`android/`、`internal/androidcore`），不套用此表。
完整对照见 [桌面与 Android 的功能、体验与数据格式差异](design/platform-differences.md)。

| 能力 | Windows | Linux | macOS |
|---|---|---|---|
| 独立 SOCKS5/HTTP 端口（每接入点） | ✅ | ✅ | ✅ |
| 统一入口（聚合代理，默认 1080） | ✅ | ✅ | ✅ |
| 系统代理托管（手动切档） | ✅ | ❌ 不提供 | ✅ |
| 启动后自动恢复系统代理 | ✅ | ❌ | ❌（需管理员授权，故意关闭） |
| 全局 TUN（旧，仅 aTrust 会话） | ✅ `supportsElevatedTUN=true`；需包内带 `zju-connect-multitun` 助手 | ❌ `supportsElevatedTUN=false` | ✅ 需包内带助手（发布包默认不含，见 [MACOS-QUICKSTART.md](MACOS-QUICKSTART.md)） |
| 应用接管（新，worker 驱动的资源 TUN） | ✅ | ✅ | ❌ `supportsResourceTUN=false` |
| 启动后自动恢复应用接管（开关） | ❌（启动助手每次要过 UAC，`supportsAutoRestoreAppCapture=false`） | ✅（systemd socket 按需启动助手） | ❌（无应用接管） |
| 局域网分享（宿主侧） | ✅ 需 UAC 建防火墙规则；**网络类别为「公用」时规则不生效**，得先把该网络设为「专用」 | ✅ 端口需自行放行（程序不改防火墙） | 未实机验证（打包脚本已声明 `NSLocalNetworkUsageDescription` / `NSBonjourServices`） |
| 局域网分享自动发现（DNS-SD 发布/浏览） | ✅ 有同机回环及后续 Windows 主机 → Android 配对/业务记录；防火墙类别与跨机发现完整矩阵待验 | ✅ 同机回环实测；后续有发现 Android 主机及 v2 配对记录，完整网络矩阵待验 | 未测（共享 5353 的权限与 responder 共存未验证） |
| 桌面自动更新（签名清单） | ⚠️ 待实机：下载校验后静默安装（`Setup.exe /S`）并重启，仅限装在默认目录的安装版；便携版走手动 | 下载校验后由用户完成安装（系统助手在 `/usr/local/libexec`，要 root） | 下载校验后由用户完成安装（`.app` 为 ad-hoc 签名、未公证，静默替换会被 Gatekeeper 拦） |

两个容易搞错的点：

1. **Linux 没有"全局 TUN"这一档**，但**有**"应用接管"。旧文档里"Linux 的 TUN"与"Linux 无 TUN"两种说法都只对了一半。
2. **macOS 有全局 TUN，没有应用接管**。这与"Linux/Windows 才有应用接管"的直觉相反。

Android 侧：使用 VpnService 资源接管，不提供用户本地代理入口、系统代理托管或桌面历史“全局 TUN”档位。
更新走「提示 + 浏览器下载」：release 构建启动后查 cf-auth 的签名清单，有新版本时顶部弹提示条，
点「去下载」打开 APK 直链，安装由用户完成（不申请应用内安装权限）。
范围可选“全部应用/仅选择/排除选择”；全部应用不等于全部互联网流量。支持 IPv4 TCP 与 DNS TCP/UDP；
非 DNS 的内网 UDP 取决于 EasyConnect L3 / worker 能力，aTrust UDP、公网 UDP 原出口与 IPv6 尚不支持。
局域网分享已接线**主机侧**（手机作主机、进程内 relay、v1 口令 + DNS-SD 发布 + v2 邀请码配对与设备撤销）
与**接收端**（发现浏览、v2 邀请码配对、v1 口令导入 → `lan_relay` 接入点 → 进程内 relay 客户端 →
资源历史 + 映射 DNS/严格拨号）；`lan_relay` 点不能再被分享（禁止回环）。真机已验证：主机监听与
v1 口令跨设备业务链路、mDNS 发现、Linux 桌面 v2 配对、**Windows 主机 → Android 接收端**的内网业务、
接收端历史与凭据作用域、覆盖升级一致性、锁屏与 Doze 行为。仍待验收的是 T09/L5 发布矩阵
（Android 10/16、16 KiB、外部签名与干净来源收据）及域名资源的映射 DNS 实机样例。
Android → Windows 接收端有用户实机确认，仓库设备未复现，证据等级见记录 §八点四。细节见 [../android/README.md](../android/README.md) 与
[review/android-lan-sharing-2026-11-29.md](review/android-lan-sharing-2026-11-29.md)。

## 写作约定

- 每条结论后给代码位置；只有代码能证明的才写成结论。
- 只能靠实机验证的（UAC、Wintun、NRPT、systemd-resolved 宿主行为等）一律标 **待实机**，不写成"已支持"。
- 协议号、文件名、路径必须能在本仓库里 `rg` 到，否则不写。
- `plans/` 必须区分当前事实与目标，并明确标注尚未创建的路径、拟定协议和未执行的验证；实施后再更新现状文档。
