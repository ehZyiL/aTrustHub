# Connect Hub 文档

本目录提供用户手册、开发手册与核心架构设计说明。判断当前能力时，请以**当前代码与对应平台的实测范围**为准；`docs/releases/` 记录各版本发布时的变更内容，未完成项见 [roadmap.md](roadmap.md)。

## 文档导航

### 用户手册与使用政策

| 文档 | 内容 |
|---|---|
| [WINDOWS-QUICKSTART.md](WINDOWS-QUICKSTART.md) | Windows 安装、登录、接管模式、局域网分享与排错（打包时作为包内 `README.md`） |
| [LINUX-QUICKSTART.md](LINUX-QUICKSTART.md) | Linux 解压部署、托盘依赖、systemd 提权助手安装与使用（打包时作为包内 `README.md`） |
| [MACOS-QUICKSTART.md](MACOS-QUICKSTART.md) | macOS DMG/便携包安装、系统代理与历史全局 TUN、权限与卸载 |
| [../android/README.md](../android/README.md) | Android 功能边界、架构、构建、签名配置与设备测试规范 |
| [BACKUP-SYNC.md](BACKUP-SYNC.md) | WebDAV 加密备份与同步：信封格式、合并规则、缩水保护与恢复预览 |
| [PRIVACY.md](PRIVACY.md) | 隐私与联网行为：本地数据、授权与更新、分享、备份和日志 |
| [THIRD_PARTY.md](THIRD_PARTY.md) | 第三方组件、许可证位置与名称归属索引 |
| [../SECURITY.md](../SECURITY.md) | 安全策略与私下漏洞报告渠道 |
| [../CONTRIBUTING.md](../CONTRIBUTING.md) | 贡献指南、提交规范与许可证约定 |

### 开发与设计文档

| 文档 | 回答什么问题 |
|---|---|
| [DEVELOPMENT.md](DEVELOPMENT.md) | 如何搭建工具链、构建调试、跑测试矩阵、打包与发布；常见报错排查 |
| [design/architecture.md](design/architecture.md) | 进程怎么分、协议栈在哪个进程、模块边界与运行时约定 |
| [design/networking.md](design/networking.md) | 四种接管方式怎么实现、路由与 DNS 归属怎么判、认证与 UDP/IPv6 边界 |
| [design/recovery.md](design/recovery.md) | 正常退出和强杀后分别如何清理、事务日志与看门狗机制 |
| [design/tcp-transport.md](design/tcp-transport.md) | EasyConnect TCP 隧道与 L3 隧道如何选择、吞吐归因与观测开关 |
| [design/lan-relay-sharing.md](design/lan-relay-sharing.md) | 局域网分享：严格出口、v1 口令、v2 邀请配对、协议端点与 DNS-SD 自动发现 |
| [design/platform-differences.md](design/platform-differences.md) | 桌面与 Android 的功能、体验、数据格式差异与兼容边界 |
| [design/maintenance.md](design/maintenance.md) | Windows「设置 → 维护」残留清理的使用流程、备份与恢复规则 |
| [WINDOWS-IMPLEMENTATION.md](WINDOWS-IMPLEMENTATION.md) | Windows Job Object 屏障、命名管道安全、Wintun、NRPT 与 HKLM 恢复日志 |
| [roadmap.md](roadmap.md) | 尚未完成的代码项与待实机验证清单 |
| [releases/](releases/) | 各版本发布说明（`v<版本>.md`，CI 发布 Release 时优先读取对应正文） |

### 目录结构

```text
docs/
├── README.md                     # 本文件：导航、核实基线、平台能力矩阵
├── DEVELOPMENT.md                # 开发、测试、打包与发布手册
├── BACKUP-SYNC.md                # WebDAV 备份与同步
├── PRIVACY.md                    # 隐私与联网行为
├── THIRD_PARTY.md                # 第三方组件与许可证
├── WINDOWS-QUICKSTART.md / LINUX-QUICKSTART.md / MACOS-QUICKSTART.md
├── WINDOWS-IMPLEMENTATION.md     # Windows 底层实现
├── roadmap.md                    # 未完成事项
├── design/                       # 核心设计与边界文档（持续维护，与当前代码对应）
├── releases/                     # 各版本 Release Notes
└── assets/                       # README 引用的界面截图
```

## 核实基线

| 项 | 值 | 出处 |
|---|---|---|
| Worker IPC（EasyConnect 子进程） | **v8** | `internal/workeripc/protocol.go` `Version = 8`；与 `third_party/zju-connect/internal/desktop/protocol.go` 由 `protogen` 保持逐字一致 |
| Windows 提权助手 | **v7** | `internal/wincapture/protocol.go` `ProtocolVersion = 7` |
| Linux 提权助手 | **v11** | `internal/capture/protocol_linux.go` `ProtocolVersion = 11` |
| 局域网分享基础协议 | **v1** | `internal/relay/contract/protocol.go` `ProtocolVersion = 1`（另有独立端点 `/v2/pair/*`、`/v2/sessions` 提供邀请配对与设备授权） |
| 局域网分享边车进程 | `relay-process-v3` | `internal/relay/process/process.go` `ProtocolVersion` |
| 局域网发现草案 | **v1**（`dv=1`） | `internal/relay/discovery/contract/types.go` `DraftVersion = 1` |
| Windows 清理 CLI | **v3** + 能力 `cleanup-task-v2` | `cmd/app-cleanup/main.go`；任务协议使用 `internal/components` 版本 `1` |
| Go 版本 | `go.mod` 声明 `1.27.3`，构建锁 **`1.27.4`** | `go.mod` 的 `go` 指令与 `packaging/build-inputs.json` 的 `go`（构建器精确匹配 `go env GOVERSION`） |
| Android 工具链 | minSdk **29** / compile+target **36** / build-tools **36.0.0** / JDK **17** / Gradle **8.13** / AGP **8.13.2** / Kotlin **2.2.21** | `packaging/build-inputs.json` 的 `android` 对象 |
| 当前版本号 | 桌面与 Android 均为 **`0.3.9`**（Android `versionCode = 14`） | `internal/desktop/app.go` 的 `version`/`appBuild`、`mygo.json`、`android/app/build.gradle.kts` |
| 桌面构建模式 | 默认 **`prod`（自用正式）**：`development=false`、`license_mode=self-use`、不嵌桌面运行许可；`development` 为本地调试；`licensed` 为显式渠道授权模式 | `scripts/buildtool/main.go`、各 `scripts/package-*.sh`；授权配置文件为 `packaging/desktop-license/hub-license.json`（仅 `licensed` 模式默认使用） |

各组件协议号彼此独立。修改协议常量时，必须同步对端实现、打包脚本中的 `--protocol-version` 断言以及本表。

## 平台能力矩阵

判定来源：`internal/desktop/platform_{windows,linux,darwin}.go`、`resource_tun.go`、`capture_mode.go` 的 `captureSupported`；Android 单独由 `android/` 与 `internal/androidcore` 判定。更细的桌面/Android 对照见 [platform-differences.md](design/platform-differences.md)。

| 能力 | Windows | Linux | macOS |
|---|---|---|---|
| 每接入点 SOCKS5/HTTP 端口与统一入口 | ✅ | ✅ | ✅ |
| 系统代理托管 | ✅ | ❌ 不提供 | ✅（每次切换需管理员授权） |
| 启动后自动恢复系统代理 | ✅ | ❌ | ❌（需管理员授权，刻意关闭） |
| 应用接管（资源 TUN） | ✅（Wintun + 路由 + NRPT；进程 Job Object） | ✅（原生 TUN + 策略路由 + cgroup v2 + resolved） | ❌（`supportsResourceTUN=false`） |
| 启动后自动恢复应用接管 | ❌（助手每次启动需 UAC） | ✅（systemd socket 按需拉起助手） | ❌ |
| 历史全局 TUN（仅 aTrust） | ✅（需 `zju-connect-multitun` 助手，计划任务提权） | ❌ 不提供该档位 | ✅（需另备助手；默认包不含） |
| 局域网分享（主机 / 接收端） | ✅（需 UAC 加防火墙规则；`Private` 网络类别生效） | ✅（程序不改防火墙，需自行放行端口） | ✅ / ✅（实机待验；不改防火墙） |
| 局域网分享自动发现（DNS-SD） | ✅（5353/UDP 放行需网络环境允许，程序只加 TCP 规则） | ✅（同机与跨机发现已有部分记录，完整矩阵待验） | 代码与包声明已就绪，跨机与权限待实机 |
| 发行包内组件更新（授权发行版） | Windows 安装版默认路径下可静默安装并重启；便携版手动 | 下载校验后由用户覆盖安装 | 下载校验 `.dmg` 后由用户手动覆盖（ad-hoc 签名未公证） |

Android 侧：使用 VpnService 接管资源 IPv4 与映射 DNS，不提供本地代理端口或桌面系统代理档位；支持「全部 / 仅选择 / 排除选择」应用范围（不等于全部互联网流量进 VPN）。支持 IPv4 TCP 和 DNS TCP/UDP；aTrust UDP、公网 IPv6 与内网 IPv6 尚不支持。更新采用「提示 + 浏览器下载」。

## 文档写作约定

- 结论尽量给出可核对的代码位置（文件路径或符号名）；只能实机验证的能力明确标注「待实机」，不把交叉编译通过当作实机可用。
- 协议号、文件名与路径写之前先在仓库里检索确认。
- 文档与代码行为不一致时，优先修正文档中的事实描述；历史变更记录在 `docs/releases/` 中查阅，不在设计文档里堆叠逐轮审查流水账。
