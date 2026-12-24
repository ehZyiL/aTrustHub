# Connect Hub

[![Build & Release](https://github.com/ehZyiL/aTrustHub/actions/workflows/build.yml/badge.svg)](https://github.com/ehZyiL/aTrustHub/actions/workflows/build.yml)
[![Android core](https://github.com/ehZyiL/aTrustHub/actions/workflows/android-core.yml/badge.svg)](https://github.com/ehZyiL/aTrustHub/actions/workflows/android-core.yml)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL_v3-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.27.4-00ADD8?logo=go)](https://go.dev/)

**Connect Hub**（原名 aTrustHub）是一款开源的多网关 VPN 客户端，支持 Windows、Linux、macOS 和 Android。它用于同时管理和连接多个企业或高校的 EasyConnect、aTrust 接入点，并在本地统一处理分流、路由和 DNS，把内网服务分享或投影到常用工具和设备上。

> Connect Hub 支持 EasyConnect 与 aTrust 网关协议，协议实现基于上游开源项目 `zju-connect` 的固定子模块构建。
>
> 本项目是独立开发的开源项目，不代表 EasyConnect、aTrust、深信服或任何网关厂商的官方支持与认可；相关名称仅用于说明兼容对象。

## 界面预览

以下桌面界面截图均由仓库自带的布局截图测试（`EASYCONNECT_SHOTS=1`）使用演示数据渲染生成，不含真实网关或账号信息。Android 端采用独立的 Kotlin + Compose 三页原生界面，详见 [Android 说明](android/README.md)。

| 接入点管理（多网关并发与常用网站） | 顶栏切换网络接管方式 |
|---|---|
| ![多接入点管理](docs/assets/screenshot.png) | ![接管模式切换](docs/assets/screenshot-capture-menu.png) |
| **内网服务与常用网站工作台** | **本机软件与定向接管** |
| ![内网服务工作台](docs/assets/screenshot-resources.png) | ![本机软件接管](docs/assets/screenshot-localapps.png) |

## 核心特性

- **多网关并发与统一分流**：同时连接多个单位的网关，按资源声明自动选择出口。同一目标被多个在线网关声明时，优先使用加入统一入口的网关当前声明，也可以通过用户策略指定网关；只有历史归属而没有在线出口的资源会被拦截保护，不盲目直连。
- **多种网络接管方式（按平台提供，互斥）**：
  - **不使用**：只监听本机 SOCKS5/HTTP 端口（每个接入点独立端口 + 默认 `127.0.0.1:1080` 的统一聚合入口），不改系统代理或路由。非回环监听强制用户名/口令认证。
  - **系统代理**：托管 Windows 或 macOS 的系统代理设置；带事务恢复日志和进程看门狗，退出或异常后尽量恢复原值。
  - **应用接管**：Windows 用 Wintun + 内网网段路由 + NRPT 域名解析策略（支持按进程 Job Object 定向接管本机软件）；Linux 用原生 TUN + 策略路由 + systemd-resolved 分域 DNS + cgroup 标记。只注入内网资源网段，不修改 `0.0.0.0/0` 默认网关。
  - 另保留仅用于 aTrust 的历史「全局 TUN」选项（需另行部署 `zju-connect-multitun` 助手，默认包不携带）。
- **内网服务工作台**：浏览网关发布的应用服务并做 TCP 连通性检查；集中管理常用网站收藏、最近使用与多个常用接入点置顶，支持统一搜索和按网关筛选。桌面与 Android 使用同一套资料格式。
- **局域网分享与自动发现**：把一个已登录接入点的授权 TCP 资源转发给同网段设备，仅走严格 VPN 出口、不代转公网流量。支持限时 8 位邀请码配对（v2，逐台设备授权与撤销）、v1 完整口令，以及基于 DNS-SD/mDNS 的局域网自动发现。
- **证书指纹核验**：EasyConnect 网关证书异常时可查看并核对 SHA-256 指纹后手动信任；登录过程中的图形验证码、短信与动态口令（TOTP）均有交互支持。
- **端到端加密的 WebDAV 备份**：配置与凭据可通过用户口令加密（Argon2id + AES-256-GCM）备份到自建或第三方 WebDAV 服务，支持冲突合并与恢复预览，不依赖官方云存储。
- **最小权限与异常自恢复**：GUI 以普通用户权限运行，系统级网络配置交给独立提权助手（Windows UAC / Linux systemd socket 按需拉起，空闲自动退出）。Windows 的系统代理、NRPT 与路由通过事务日志和看门狗处理强杀恢复；同时提供周期保活探测、自动重连退避与托盘空闲内存修剪。
- **Android 原生体验**：基于 Kotlin + Compose 的三页界面（连接 / 内网服务 / 设置），通过 VpnService 接管资源网段与映射 DNS，支持按应用选择范围、Keystore 加密保存凭据与手机作分享主机/接收端。

## 平台支持

| 能力 | Windows 10/11 | Linux | macOS 11+ | Android |
|---|---|---|---|---|
| 架构 | amd64 | x86_64（amd64） | arm64、amd64 | arm64（API 29+） |
| 本地 SOCKS5/HTTP 代理 | ✅ | ✅ | ✅ | ❌（不提供用户代理端口） |
| 系统代理托管 | ✅（可自动恢复） | ❌ 不提供 | ✅（每次切换需授权，不自动恢复） | — |
| 应用接管（资源 TUN） | ✅（进程 Job Object） | ✅（cgroup） | ❌ | ✅（VpnService，按应用范围） |
| 历史全局 TUN（仅 aTrust） | ✅（需另备 multitun 助手） | ❌ 不提供 | ✅（默认包不含助手） | ❌（使用 VpnService 资源接管） |
| 局域网分享（主机 / 接收端） | ✅ / ✅ | ✅ / ✅ | ✅ / ✅ | ✅ / ✅ |
| 凭据存储 | 系统凭据库 | 系统凭据库 | 系统凭据库 | Keystore 加密或内存 |
| 分发包形态 | `.zip` 便携包 / `Setup.exe` | `.tar.gz`（含助手安装脚本） | `.app` / `.dmg` / `.tar.gz` | debug / 签名 release APK |

协议能力边界：业务 IPv4 TCP 是基线能力；非 DNS 的内网 IPv4 UDP 仅在特定 EasyConnect L3 会话且协商成功时启用（公开代理端口不支持 UDP ASSOCIATE）；内网 IPv6、公网 IPv6 接管与 ICMP 转发不支持（不接管的部分保持原路径）。

## 快速开始

### 前置准备

所有构建都要求内核子模块就位，并使用 [`packaging/build-inputs.json`](packaging/build-inputs.json) 指定的**精确 Go 版本**（当前 `1.27.4`，`go env GOVERSION` 需逐字匹配）：

```bash
git submodule update --init --recursive
# 若系统默认 go 版本或发行版定制后缀不符，指定官方工具链路径：
export GO=/path/to/go1.27.4/bin/go   # Windows PowerShell: $env:GO = "C:\path\to\go1.27.4\bin\go.exe"
```

### 方式一：prod 公开正式构建（默认推荐）

个人自用或对外公开发布**统一使用 `prod` 模式**（也是 `scripts/build.sh` 不加参数时的默认行为）：正式编译参数、干净源码门禁、`build-manifest.json` 记录 `development: false` 和 `license_mode: self-use`，所有组件都不嵌入桌面运行许可，启动后无需账号登录、设备审批或许可检查，更新检查走本项目的 GitHub Releases。

直接编译主程序与配套核心组件（默认输出到 `build/prod/`）：

```bash
# Linux / macOS（Bash）：不带参数直接打 prod 公开版，或显式加 -prod（两者等价）
bash scripts/build.sh
./build/prod/connect-hub

# Windows（PowerShell 7）：./scripts/build.ps1 或 ./scripts/build.ps1 -prod 同样等价
./scripts/build.ps1 -prod
```

打出完整分发包（便携包 / DMG / 安装包，默认就是 `prod` 公开版）：

```bash
bash scripts/package-windows.sh             # → build/connect-hub-windows-amd64.zip（配合 NSIS 出 Setup.exe）
bash scripts/package-linux.sh               # → build/connect-hub-linux-amd64(.tar.gz)
GOARCH=arm64 bash scripts/package-mac.sh    # → build/connect-hub-macos-arm64/Connect Hub.app、.tar.gz、.dmg
```

`prod` 模式要求产品和内核子模块工作树干净（有未提交改动请先提交，或用下面的调试构建）；打包脚本还会核验所有组件都不携带许可门禁、Worker 自检符合公开版契约。Linux 下若本机曾安装过旧的授权版提权助手，请在界面中重新点一次「安装 / 更新辅助服务」换成配套的无许可助手。

> 注意：仓库根目录没有 `main` 包，不要用 `go run .`。

### 方式二：development 本地调试构建

代码还没提交、只想在本地快速编一版调试时使用 `-development`：

```bash
./scripts/build.ps1 -development           # Windows，输出 build/debug/
bash scripts/build.sh -development         # Linux / macOS，输出 build/debug/
```

`-development` 允许带未提交改动，会在 `build-manifest.json` 中记录 `development: true`，默认也不嵌入许可配置（显式传 `-desktop-license-config` 可用于调试授权流程）。打包脚本对应的模式是 `EASYCONNECT_BUILD_MODE=development`（或旧变量 `EASYCONNECT_DEVELOPMENT_BUILD=1`）。调试构建不建议作为正式发布包分发。

### 方式三：licensed 渠道授权发行（可选）

仓库保留了原有的渠道授权能力（账号登录、设备审批、运行许可与签名更新清单）。**只有显式执行授权模式**（`scripts/build.sh -licensed`、或打包脚本设 `EASYCONNECT_BUILD_MODE=licensed`）才会在缺省情况下嵌入授权配置并启用这些限制（显式传 `-desktop-license-config` 文件路径也会嵌入）：

```bash
EASYCONNECT_BUILD_MODE=licensed bash scripts/package-linux.sh
# 自定义授权配置：
EASYCONNECT_DESKTOP_LICENSE_CONFIG=/path/to/license.json bash scripts/package-linux.sh
```

仓库内的 [`packaging/desktop-license/hub-license.json`](packaging/desktop-license/hub-license.json) 仅作为 `licensed` 模式的默认授权配置保留，字段说明见 [`packaging/desktop-license/README.md`](packaging/desktop-license/README.md)。GitHub Actions（`build.yml`）手动触发时默认 `build_mode=prod`（公开版，`create_release=true` 时发布 GitHub Release，可额外选 `licensed` 授权模式）；**推送 `v*` tag 固定触发 `licensed` 授权模式**，把安装包上传到 cf-auth + R2 stable 签名更新清单而不创建 GitHub Release（避免占用 `releases/latest` 影响公开版更新）。`publish_r2` 只允许在授权模式下勾选，公开版勾选会直接报错。

### Android 构建

Android 端与桌面共用 `internal/` 的 Go 核心，使用 Kotlin + Compose 原生界面，需要 JDK 17、Android SDK platform 36 / build-tools 36.0.0：

```bash
export JAVA_HOME=/path/to/jdk17 ANDROID_HOME=/path/to/android-sdk
export GO=/path/to/go1.27.4/bin/go
./scripts/android.sh check          # 校验 JDK / SDK / Go 与内核提交
./scripts/android.sh build          # 生成 debug APK 并输出原生构建收据
```

默认 debug 构建也不启用 release 的自动签名清单更新检查。签名 release APK、外部签名环境变量与 CI Secrets 配置见 [Android 构建与使用说明](android/README.md#github-actions-签名)。

## 安装使用手册

- [Windows 快速入门](docs/WINDOWS-QUICKSTART.md)（也作为 Windows 发行包内的 `README.md`）
- [Linux 快速入门](docs/LINUX-QUICKSTART.md)（也作为 Linux 发行包内的 `README.md`）
- [macOS 快速入门](docs/MACOS-QUICKSTART.md)
- [Android 构建与使用说明](android/README.md)

## 文档索引

**使用与政策**
- [备份与同步说明](docs/BACKUP-SYNC.md)：WebDAV 加密信封、合并规则与恢复流程
- [隐私与联网行为](docs/PRIVACY.md)：本地存储数据、授权/更新/分享/备份各自的网络请求
- [安全策略](SECURITY.md)：漏洞私下报告方式与安全信任边界
- [贡献指南](CONTRIBUTING.md) 与 [第三方组件及许可证](docs/THIRD_PARTY.md)
- [版本发布说明](docs/releases/)

**开发与架构**
- [开发手册](docs/DEVELOPMENT.md)：工具链、调试、测试矩阵、打包与 CI/CD 细节
- [文档总索引与能力矩阵](docs/README.md)
- 设计文档：
  - [架构与模块边界](docs/design/architecture.md)
  - [网络接管、路由与 DNS](docs/design/networking.md)
  - [生命周期、事务日志与崩溃恢复](docs/design/recovery.md)
  - [TCP 传输选择与吞吐边界](docs/design/tcp-transport.md)
  - [局域网分享与自动发现](docs/design/lan-relay-sharing.md)
  - [桌面与 Android 差异对照](docs/design/platform-differences.md)
  - [Windows 残留清理与维护](docs/design/maintenance.md)
  - [Windows 底层实现说明](docs/WINDOWS-IMPLEMENTATION.md)
- [AGENTS.md](AGENTS.md)：面向 AI 编码助手的协作与门禁约定

## 参与贡献与本地验证

欢迎提交 Issue、实机验证反馈或 PR。提交前请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。

提交代码时的基础检查（要求与 CI 一致）：

```bash
export GOWORK=off
go build ./... && go vet ./...
go test -mod=readonly ./...
go -C third_party/zju-connect test -mod=readonly ./...

# 格式与协议生成一致性检查
gofmt -l $(git ls-files '*.go' | grep -v '^third_party/')   # 必须无输出
go run ./internal/workeripc/cmd/protogen -check \
  -src third_party/zju-connect/internal/desktop/protocol.go -out ./internal/workeripc/protocol.go
```

注意不要为了让检查通过而放宽 `scripts/buildtool` 的版本、内核提交或协议一致性门禁；内核改动需要先推到对应 fork 再更新 `packaging/build-inputs.json` 与 gitlink（详见 [CONTRIBUTING.md](CONTRIBUTING.md) 和 [AGENTS.md](AGENTS.md)）。

## 隐私、安全与网络合规提醒

- **本地数据**：接入点配置与日志保存在本机数据目录（默认 `os.UserConfigDir()/connect-hub`，可用 `CONNECT_HUB_HOME` 覆盖）。密码、TOTP 等凭据默认存系统凭据库（Android 默认内存，显式开启后经 Keystore 加密）。日志可能包含网关地址或内网目标，反馈问题时请先脱敏。
- **主动联网行为**：应用只连接你配置的 VPN 网关，以及功能所需的服务（显式 `licensed` 模式嵌入发行配置的包会连发行授权与签名更新服务；默认的 prod 公开版与开发构建按设置查询 GitHub Releases / 镜像；开启备份时连你配置的 WebDAV）。完整的联网数据流向见 [隐私与联网行为](docs/PRIVACY.md)。
- **漏洞报告**：请不要在公开 Issue 中粘贴密码、token、私钥、完整分享口令或未脱敏日志，按 [SECURITY.md](SECURITY.md) 通过 GitHub 私密漏洞报告渠道提交。
- **使用合规**：VPN 登录权限由你的网关账号决定，开源许可证不授予任何第三方网关资源的访问权。启用「局域网分享」会把你的接入权限扩展给同网段其他设备，启用前请确认所在组织的网络和数据安全规定允许。

## 开源协议与命名说明

本仓库源码以 [GNU AGPL v3](LICENSE) 授权；EasyConnect/aTrust 内核来自 `third_party/zju-connect` 子模块（上游 `github.com/mythologyli/zju-connect`，同样为 AGPL v3），其中补丁版 uTLS 为 BSD 3-Clause 许可证。Windows 包内的 Wintun 驱动有其自身的再分发许可条款，完整清单见 [docs/THIRD_PARTY.md](docs/THIRD_PARTY.md) 与发行包内 `LICENSES/` 目录。

AGPL-3.0 保障你对源码的使用、研究、修改与再分发权利，它与发行渠道自行提供的账号审批、运行许可或 VPN 网关授权是两回事。项目不限制你依据 AGPL 使用和修改已公开的源码。

仓库中几类名称的由来与对应关系：

| 名称 | 值 | 说明 |
|---|---|---|
| 产品名 | Connect Hub（原 aTrustHub） | 当前界面与文档使用的产品名；部分兼容标识（如旧计划任务名 `aTrustHubTUN`、User-Agent `aTrustHub/...`）为保持兼容仍保留旧名 |
| GitHub 仓库 | `ehZyiL/aTrustHub` | 代码托管地址（原仓库改名后保留的路径） |
| Go 模块路径 | `github.com/ehzyil/connect-hub` | `go.mod` 中的模块名（全小写） |
| Android 应用 ID | `io.github.ehzyil.connecthub` | Android `applicationId` 与 Kotlin 包名 |
| 内核子模块 | `third_party/zju-connect` | 指向 `github.com/ehZyiL/zju-connect` 的固定提交 |

EasyConnect、aTrust、Windows、Android、macOS 和 Linux 等商标均归各自权利人所有。
