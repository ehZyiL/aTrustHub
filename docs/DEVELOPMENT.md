# Connect Hub 开发手册

> 2026-11-27 P6 更新：桌面入口为 `cmd/connect-hub`，页面在 `internal/desktop`；
> 清理任务与资源接管控制器独立于 UI，运行与打包命令均从产品仓库根目录执行。
>
> 2026-11-26 P4 更新：Hub、Worker 和 patched uTLS 统一使用固定子模块。
> 本地与 CI 共用 `scripts/build.ps1` / `scripts/build.sh`，显式 `GOWORK=off`。
> 构建输入见 `packaging/build-inputs.json`，归并与验证记录见
> [P4 内核归并](plans/p4-kernel-2026-11-26.md)。

本手册为 **Connect Hub** 桌面客户端及其底层 VPN 核心、特权网络助手的开发者提供全面的技术架构解析、开发环境搭建指南、本地编译调试方法与测试发布规范。

---

## 目录

1. [架构总览](#1-架构总览)
2. [工作区与多模块拓扑](#2-工作区与多模块拓扑)
3. [核心进程与 IPC 通信规范](#3-核心进程与-ipc-通信规范)
4. [网络模式与底层技术实现](#4-网络模式与底层技术实现)
5. [开发环境与前置依赖](#5-开发环境与前置依赖)
6. [本地构建与调试工作流](#6-本地构建与调试工作流)
7. [测试与自动化验证套件](#7-测试与自动化验证套件)
8. [打包与发布工程化](#8-打包与发布工程化)
9. [高频开发避坑与排错指南](#9-高频开发避坑与排错指南)

---

## 1. 架构总览

Connect Hub 采用现代的**三层解耦与按需提权架构**，杜绝把所有协议和网络控制揉在单个大进程中，保证 GUI 界面的流畅性与系统的稳定性：

```mermaid
flowchart TB
    subgraph Layer1 ["1. 桌面交互与编排层 (普通用户权限)"]
        GUI["Connect Hub 主程序 (connect-hub)<br/>Go 1.27+ · MyGo GUI 引擎 · 状态调度器"]
        Config["配置与会话存储<br/>%APPDATA%/connect-hub 或 ~/.config/connect-hub"]
    end

    subgraph Layer2 ["2. 协议核心层"]
        Worker["VPN 协议核心 (connect-hub-worker)<br/>Stdio IPC v8 · 隔离运行 · 内存优化"]
        aTrustProto["aTrust 协议栈<br/>(Hub 进程内；P4 未做网关实测)"]
        EasyConnectProto["EasyConnect 协议栈<br/>(L3/L4 封装、定制 uTLS)"]
    end

    subgraph Layer3 ["3. 操作系统网络捕获层 (特权辅助进程)"]
        Helper["网络抓包助手 (connect-hub-capture)<br/>Windows: UAC 提权 / Named Pipe v7<br/>Linux: Root / Unix Socket v11"]
        WinNet["Windows 协议栈<br/>Job Object · Wintun · NRPT 表"]
        LinuxNet["Linux 协议栈<br/>cgroups · iptables · 原生 TUN"]
    end

    GUI -->|"进程内调用"| aTrustProto
    Worker --> EasyConnectProto
    GUI <-->|"Stdio JSON-RPC (v7)"| Worker
    GUI <-->|"命名管道 / 本地 Socket"| Helper
    Worker -->|"加密 TLS / UDP 隧道"| Gateways["远程网关 (aTrust / EasyConnect)"]
    Helper -->|"分流注入与路由拦截"| WinNet
    Helper -->|"流量标记与路由劫持"| LinuxNet
    WinNet -.->|"内网数据包转发"| Worker
    LinuxNet -.->|"内网数据包转发"| Worker
```

### 核心设计原则

1. **协议栈单一真源**：EasyConnect / aTrust 底层协议与特定网络栈（如修改版 uTLS、gVisor）集中在 `third_party/zju-connect` 子模块中维护；aTrust 由 Hub 进程内调用，EasyConnect 由独立 Worker 通过 IPC 驱动，禁止在桌面端随意复制或打补丁。
2. **最小权限与进程边界**：GUI 主程序全程以**普通用户权限**运行；涉及操作系统网络修改（创建虚拟网卡、配置路由、绑定 Job Object、修改系统 DNS）的操作由独立的特权辅助程序（`connect-hub-capture`）在用户授权后执行。
3. **构建上下文严格隔离**：主程序与 Worker 独立编译，禁止混淆 `go.work` 依赖环境。

> [!NOTE] 协议支持现状说明
> 虽然 Connect Hub 完整保留了上游原版所实现的 aTrust 协议代码，但**本分支自上游 Fork 以来尚未针对 aTrust 网关进行实机联调与回归测试**（当前研发与实机验证完全聚焦于 EasyConnect 网关的各网络接管模式）。在 aTrust 相关代码中进行二次开发时需注意潜在未验证的边缘情况。

---

## 2. 工作区与多模块拓扑

产品仓库可单独检出，无需兄弟目录或外层工作区：

```text
connect-hub/
├── go.mod                         # 产品模块
├── cmd/connect-hub/                # 薄 GUI 入口，调用 desktop.Run
├── internal/desktop/               # 窗口、页面和装配；配套测试在同包
├── internal/cleanup/client/        # 清理任务进程及异步控制器
├── internal/localapps/takeover/    # 资源 TUN 控制器（不依赖 MyGo）
├── third_party/zju-connect/        # 固定 git 子模块：aTrust + EasyConnect + Worker
│   └── third_party/utls/           # fork 内固定的局部证书解析补丁
├── tests/e2e/                     # 属于产品模块，真实 Worker 黑盒测试
└── packaging/build-inputs.json     # Go 版本、内核仓库及提交
```

Hub 的 `go.mod` 同时替换内核和 uTLS；Worker 的 `go.mod` 替换其本地 uTLS。
构建工具核对 gitlink、子模块 HEAD、工作树、IPC 与两侧模块清单。
缺少子模块会明确报错。所有构建与验收均设置 `GOWORK=off`；已有本地
`go.work` 可保留供编辑器使用，但不能作为发行构建输入。

---

## 3. 核心进程与 IPC 通信规范

### 3.1 Worker IPC 协议（当前版本：v8）

- **载体**：标准输入输出（`stdin` / `stdout`），以单行 JSON 格式交互。
- **两端代码**：
  - 客户端主程序：[internal/workeripc/protocol.go](../internal/workeripc/protocol.go)
  - Worker 侧：[third_party/zju-connect/internal/desktop/protocol.go](../third_party/zju-connect/internal/desktop/protocol.go)
- **协议一致性硬约束**：共用构建工具强制执行 `protogen -check`，两端协议定义必须完全一致。

#### 交互流程：
1. **启动与握手**：主程序拉起 `core/connect-hub-worker`，并监听其 stdout。
2. **连接初始化**：主程序下发 `action: "connect"` 指令，包含目标网关 URL、凭据。
3. **认证挑战回调**：若需要二次认证（动态口令 TOTP、短信验证码 SMS、图形验证码 CAPTCHA），Worker 发送 `challenge` 消息。图形验证码弹窗点击图片时发送 `captcha_refresh`，Worker 使用当前会话重取图片并返回 `captcha_refreshed`，普通答案仍通过 `answer` 提交。
4. **状态与通道建立**：认证成功后，Worker 在本地随机端口启动专用回环 SOCKS5 代理服务，并向主程序回复带有随机认证 Token 的接入点信息。
5. **保活与探针**：支持基于空请求/证书探针（`certificate`）与定时 Keepalive 探活。

### 3.2 特权抓包助手 IPC 协议

- **Windows 平台（协议版本：v7）**：
  - 代码位置：[aTrustHub/internal/wincapture/protocol.go](../internal/wincapture/protocol.go)
  - **载体**：命名管道（Named Pipe），带有严格受控的 DACL 安全描述符，杜绝任意远程连接。
  - **安全校验**：助手在接受连接时主动校验连接端进程 PID 与可执行文件签名/路径，阻断仿冒攻击；会话 Token 在内存中协商，不写磁盘。
- **Linux 平台（协议版本：v11）**：
  - 代码位置：[aTrustHub/internal/capture/protocol_linux.go](../internal/capture/protocol_linux.go)
  - **载体**：Unix Domain Socket（`/run/connect-hub-capture-<uid>/control.sock`，权限 0600 且 owner 为该 UID）。
  - **身份凭据**：通过 64 字节随机 Token 进行双向握手确认，防止未授权租约操作。

---

## 4. 网络模式与底层技术实现

Connect Hub 在用户界面（顶栏胶囊下拉菜单与设置页）中将网络接管整合为互斥模式。根据运行平台的能力差异（由 `platform_*.go` 中的 `supportsSystemProxy()` 判定），界面呈现的选项不同：
- **Windows 平台**：呈现 **「不使用」**、**「系统代理」**、**「应用接管」**（若有在线 aTrust 会话且具备 multitun 组件时额外呈现「全局 TUN」）；
- **Linux 平台**：`platform_linux.go` 中 `supportsSystemProxy() = false`，因此界面**严格仅展示「不使用」与「应用接管」**两档，不提供系统代理托管。

底层由以下互补的网络技术栈驱动：

### 4.1 纯本地代理监听（对应「不使用」模式）
- **独立代理端口**：每个成功登录的接入点在本地分配独立的随机或指定端口，方便开发工具（如 DBeaver、VS Code、Git）通过代理插件定向访问特定网关。
- **统一聚合入口**：提供一个统一的本地监听端口，支持智能策略路由：
  - **资源匹配优先**：优先走下发了该目标内网网段/域名的网关。
  - **出口策略**：支持轮询（Round-Robin）、故障转移（Failover）、延迟优先（Latency-First）与源/目标哈希（Hash）。

### 4.2 全局系统代理托管（对应「系统代理」模式）
- 一键将操作系统的全局 HTTP/SOCKS 代理配置指向统一入口端口。
- 具备完善的退出清理与监听自省守护：若统一入口停止监听或客户端退出，自动关闭系统代理，杜绝系统断网。

### 4.3 透明内网路由与进程管控（对应「应用接管」模式）
无需为软件单独配置代理，支持整机内网透明访问与单软件精准拦截：
- **全系统资源路由与域名策略**：
  - Windows：通过特权助手拉起 Wintun 虚拟网卡，仅注入网关私有 IPv4 网段路由（绝不篡改 `0.0.0.0/0`），并通过 NRPT（名称解析策略表）将内网私有域名精准指向网关私有 DNS 解析。
  - Linux：通过原生 TUN 网卡与策略路由表（`ip rule` / `ip route`）维护内网分流。
- **本机软件进程级拦截**：
  - Windows：主程序在拉起软件前创建空 Job Object，并通过 `PROC_THREAD_ATTRIBUTE_JOB_LIST` 在进程创建瞬间原子绑定，利用 `winiphlpapi` 校验进程所有权。
  - Linux：利用 cgroups (net_cls) 打上内部 fwmark 标记，通过策略路由劫持流量。
  - 基于 `winiphlpapi` 的双端端口表比对，校验 TCP 链接的所有者 PID 与进程创建时间，保证只接管属于该 Job 树的流量。
- **Linux 实现**：
  - 基于 **cgroups (net_cls)** 与 `iptables/nftables` 规则，为主程序拉起的应用打上内部 fwmark，通过策略路由重定向至本地 TUN 拦截层。

### 4.3 全系统 TUN 模式（System-wide TUN）
- **Windows（Wintun + NRPT）**：
  - 基于高性能开源驱动 **Wintun**（内置 `sing-tun` + `gVisor` 内存适配栈）。
  - **NRPT（Name Resolution Policy Table）**：将内网专用域名的 DNS 解析规则下发至 Windows NRPT 策略中，实现内网域名精确由网关 DNS 解析，公网域名完全直连。
  - **资源路由注入**：仅针对网关下发的 IPv4 网段注入路由，不篡改系统默认网关（`0.0.0.0/0`），不影响用户正常的公网互联网流量。
- **Linux（Native TUN + Policy Routing）**：
  - 创建系统虚拟网卡并分配内网子网，通过 `ip rule` 与 `ip route` 维护专用路由表。

### 4.4 内存优化与保活自愈机制
- **工作集修剪（Working Set Trimming）**：当客户端最小化或退至托盘超过 30 秒且无活跃流量时，触发系统内存修剪（Windows 调用 `SetProcessWorkingSetSize`，Linux 释放未使用堆并通知内核），将空闲占用降至几十 MB。
- **智能探针**：周期性执行严格的 TCP 端口可达性探测与内网 DNS 解析探测，及时发现网关服务端静默断连并自动触发重连。

---

## 5. 开发环境与前置依赖

### 5.1 基础要求
- **Go 编译器**：必须与 [`packaging/build-inputs.json`](../packaging/build-inputs.json) 的 `go` **完全一致**（当前 `1.27.4`）。
  `scripts/buildtool` 比对的是 `go env GOVERSION` 的完整字符串，所以发行版重编译的
  `1.27.4-X:...`（例如 Fedora 的 `golang` 包）会被拒绝。默认 `go` 不符时显式指定：
  `GO=/absolute/path/to/go1.27.4/bin/go bash scripts/build.sh`（`scripts/android.sh` 同样读 `GO`）。
- **Git**：建议在 Windows 下安装完整的 Git for Windows（包含 Git Bash）。

### 5.2 Windows 平台依赖
- **终端环境**：PowerShell 7 (`pwsh`) 或 Git Bash。
- **安装包生成工具**：[NSIS (Nullsoft Scriptable Install System)](https://nsis.sourceforge.io/)，安装后需确保 `makensis.exe` 在系统环境变量 `PATH` 中。
- **架构支持**：默认构建目标为 `windows/amd64`。

### 5.3 Linux 平台依赖
- **发行版**：Ubuntu 22.04+、Fedora 38+、Arch Linux 等 x86_64 环境。
- **托盘支持库**：
  - Debian/Ubuntu: `sudo apt install libayatana-appindicator3-1`
  - Fedora: `sudo dnf install libayatana-appindicator-gtk3`
  - GNOME 桌面环境需安装并启用 `AppIndicator and KStatusNotifierItem Support` 扩展。

---

## 6. 本地构建与调试工作流

### 6.1 初始化

安装 `packaging/build-inputs.json` 中指定的 Go（当前 1.27.4）。克隆产品仓库时加
`--recurse-submodules`，或在已有仓库执行：

```bash
git submodule update --init --recursive
```

内核新提交须先推到 fork，再推引用该提交的产品分支，否则其他人无法初始化子模块。
本地尚未推送时的复现方式与发布状态见 [P4 记录](plans/p4-kernel-2026-11-26.md)。

### 6.2 Windows（PowerShell 7）

```powershell
$env:GOWORK = 'off'
./scripts/build.ps1 -development
./build/debug/connect-hub.exe
```

### 6.3 Linux / macOS（Bash）

```bash
bash scripts/build.sh -development
./build/debug/connect-hub
```

入口统一生成图标、Hub、Worker 与对应平台组件，输出模块清单及构建清单。
正式打包不加 `-development`，要求产品和内核都干净，并通过 `EASYCONNECT_DESKTOP_LICENSE_CONFIG` 指定公开的桌面授权构建配置（issuer、client ID、构建号和许可验签公钥）；缺少配置时构建器拒绝生成正式桌面二进制。开发模式仅允许产品未提交修改，可省略配置用于不具备许可的本地调试包。这份公开配置随仓库管理：`packaging/desktop-license/hub-license.json`（只有公钥，私钥只进 cf-auth 的 Worker Secret），`scripts/buildtool` 未显式指定时会默认使用它。改完用 cf-auth 的 `npm run license:key -- <该文件>` 校验是否与签发方一致，或用 `npm run license:key -- --from-binary <已构建的 connect-hub>` 校验二进制里实际嵌了什么——两边不一致时客户端会在登录成功后停在「无法完成授权检查」。

配置除必填的 `issuer` / `clientId` / `build` / `publicKeys` 外，还接受一组**可选**的多产品字段
（字段含义与失败表现见 [../packaging/desktop-license/README.md](../packaging/desktop-license/README.md)）：
`product`（服务端 `service_id`，只写它会自动补成内核的 `serviceId`）、`serviceId`、`audience`、
`features`、`maxTtlSeconds`、`docsUrl`。同一套客户端骨架装成另一个软件只要换这份配置：

```bash
EASYCONNECT_DESKTOP_LICENSE_CONFIG=packaging/desktop-license/other-product.json \
  bash scripts/package-linux.sh
```

`audience` / `serviceId` / `features` 只允许小写字母、数字与 `. - _ + /`；写错时 `ParseDesktopBuildConfig`
直接失败，而不是等到客户端运行。`docsUrl` 必须是 https，它会成为「关于 → 使用说明」的首选地址。

授权模式（`desktopAuth != nil`）下「关于」页不再显示「项目主页」，换成同一域名下的
「历史版本」页（`<issuer>/desktop-releases.html?product=…&channel=…`）：仓库以后可能闭源，
把用户带去 GitHub 只会装到不匹配的包。「检查更新」与「自动检查更新」保留，因为更新源已经
换成 cf-auth。**授权页（许可失效时唯一能看到的界面）也有「检查更新」与「历史版本」**：
服务端抬高 `DESKTOP_MIN_BUILD` 后，旧客户端只能停在授权页，升级入口必须在那一页上。

外部 `-worker` / `ZJU_CONNECT_ROOT` 路径会被拒绝，避免只更换 Worker。
授权失败时先看 `app.log` 里的 `[desktop-auth]` 行，它按阶段写明结果，并带上服务端审计
能对上的 `run=` / `op=` 短 ID：

| 日志行 | 含义 |
|--------|------|
| `授权配置：issuer=… clientId=… build=…` | 这个二进制在跟谁说话；与 cf-auth 的 `npm run license:key` 结果对照 |
| `设备：id=… state=… requestCode=…` | 设备登记/审批状态变化 |
| `许可状态：locked → active（…）` | 运行许可状态机迁移 |
| `许可生效：run=… seq=… 截止=… features=[…]` | 拿到的许可被本机接受（这一行出现即代表验签通过） |
| `运行许可检查失败：…（status=… code=…）（run=… op=… seq=…）` | 失败原因：issuer、时钟、序号、签名或服务端错误码；内容相同只记一次 |
| `用户动作：…` | 登录、检查授权、接管、重置设备身份、退出授权。暂停设备在「管理我的设备」恢复 |

日志里不写密钥、许可正文和完整 UUID，只保留可对账的短前缀。界面会区分设备状态、权限缺失、网络超时和本机验签失败。
授权设置支持立即检查当前许可。收到明确拒绝后会清除缓存，网络不可达时缓存许可最多延续到原签名截止点。

Windows 清理器在本机的管理员注册表写入备份回执。恢复时使用受保护目录中的备份副本做完整性检查和实际恢复。旧版只有用户级 seal 的备份没有提权回执，需管理员结合原任务记录另行处理。恢复写入逐级 pin 目录句柄，只接受本地盘符路径，路径上任何一级是重解析点（junction / 符号链接 / 卷挂载点）都直接拒绝并报出具体目录：否则普通用户把可写目录换成指向 System32 的 junction，就能让提权恢复往受保护目录写文件。发布备份时若复制或写回执失败，会回收半成品（已存在的备份不会被删）。Windows 实机验证使用提升后的 Windows 会话运行清理服务测试。

构建也会生成 `core/connect-hub-relay(.exe)`。它承载 LAN 分享、导入连接和 DNS-SD 发现；Hub 在任务开始时按需启动，空闲后退出。开发时可以将 `EASYCONNECT_RELAY` 指向另一个 relay 可执行文件进行组件协议联调。

### 6.4 直接运行与 MyGo 开发入口

```bash
# 在产品仓库根目录执行；不再使用 go run .
# 直接运行不生成配套组件；联调优先使用 6.2/6.3 的完整开发构建。
go run ./cmd/connect-hub
go tool mygo dev
# 独立的 MyGo 调试构建，仍从根目录读取 mygo.json
go tool mygo build -skip-dmg -debug
```

`mygo.json` 的 `main` 指向 `cmd/connect-hub`，根目录不保留 Go 源文件。
图标只有一份 `resources/icon.png`，由 `resources` 包嵌入 Hub；构建时 Windows `.syso`
生成在入口目录并自动删除。页面测试仍执行真实 MyGo UI tester；控制器测试无需 UI。

### 6.5 修改内核

在 `third_party/zju-connect` 新建分支，修改并运行内核测试后提交；也可在独立 fork
工作树修改，再让子模块 fetch 并 checkout 该提交。同步更新
`packaging/build-inputs.json` 的 `kernel_commit`，执行 `git add third_party/zju-connect`，
再运行统一构建。无需修改用户的 `go.work`，不能复制内核文件回产品仓库。

### 6.6 Android

Android 端与桌面共用 `internal/` 的 Go 核心，但走**独立的构建门禁与收据**，不参与桌面打包。
完整流程、产物与设备测试约定见 **[../android/README.md](../android/README.md)**，这里只列入口：

```bash
# 锁定的 JDK 17 / SDK platform 36 / build-tools 36.0.0；内核子模块必须已初始化
export JAVA_HOME=/path/to/jdk17 ANDROID_HOME=/path/to/android-sdk
./scripts/android.sh check                          # 只校验工具链与内核
export GO=/absolute/path/to/go1.27.4/bin/go         # 默认 go 不符时必须指定
./scripts/android.sh build                          # debug APK + 原生收据
./scripts/android.sh test --variant all             # 两种候选 + 本地测试 + 两种 lint
./scripts/android.sh device-test --development      # 备份数据 → 覆盖安装 → am instrument
```

原生组件由 `buildtool -os android -arch arm64 -profile android-core` 编成三个 PIE 可执行文件
（`libandroid_probe.so`、`libconnect_hub_worker.so`、`libapp_core.so`，`CGO_ENABLED=0`，无 NDK），
再由 Gradle 放进 `jniLibs/arm64-v8a/`。`forbiddenAndroidDependency` 会在编译阶段拒绝桌面运行时
（`internal/desktop`、`internal/capture`、`internal/wincapture`、`relay/process`、`relay/firewall`、
`mygo`、`purego` 等）。进程内局域网分享只需要 `./cmd/app-core` 复用 `relay`、`relay/adapter`、
`relay/client`、`relay/ctxlock`、`relay/discovery`、`relay/contract`；探针与 worker 仍只放行 contract，
FD 传输已拆到叶子包 `internal/androidfd`。实际结果记录在 `build/android/core/android-dependencies.json`。

不要对保存了用户数据的手机用 Gradle `connectedDebugAndroidTest`（会卸载应用，Keystore 密钥无法备份恢复）；
设备测试统一用 `scripts/android.py`。

`androidTest` 目录按主源码包镜像：`core/`（边界、VPN、分享主机策略）、`network/`（真实网卡与组播）、
`ui/`（认证、连接流程、外观）。分享相关的 `core.LanShareHostTest` 与 `network.LanShareNetworkTest` 不在
`scripts/android.py` 的默认类集合里（接收端用例缺第二台主机时会 skip，而脚本默认把 skip 当失败），
需要时用 `--class` 加 `--allow-skips` 单独执行。

---

## 7. 测试与自动化验证套件

### 7.1 单元测试与竞态检测
对内部网络栈、认证包、策略包执行测试：

```bash
export GOWORK=off
# 产品全量，包含 tests/e2e（会编译并驱动真实 Worker）
go test -mod=readonly ./...
# 内核是独立模块，需要另行执行
go -C third_party/zju-connect test -mod=readonly ./...

# 针对高频通信包运行竞态检测 (-race)
go test -race ./internal/workeripc ./internal/vpn
# 跨端资料、查询与业务事件（内存有界分页和配置协调）
go test -race ./internal/library ./internal/appcore ./internal/catalog ./internal/accesslog ./internal/androidcore
```

Go/Kotlin 共读契约样例位于 `internal/library/testdata`、`internal/catalog/testdata` 与
`internal/accesslog/testdata`；Gradle 已将三处纳入 test resources。修改持久字段、URL 规范化、匹配或事件分页时需同时运行两侧测试。
离线投影转换测试在 `internal/androidcore/portable_test.go` 使用临时目录和真实移动平台校验，
`PreparePortableImport` 只生成审阅副本；不要将它直接当成生产配置写入或自动同步入口。

Android 完整本地验证仍走 `GO=/官方锁定工具链/bin/go JAVA_HOME=/JDK17 ANDROID_HOME=/SDK ./scripts/android.sh test --variant all`。
存在本地工具状态或开发改动时可用既有 `--development`，收据会明确标记开发来源；不能当发行批准。
2026-12-01 三轮 review 修复后，此流程验证 102 项 JVM 测试、两种 lint、APK 和收据通过；Go 全量与 8 包竞态通过，逐轮发现和命令见[跨端实施记录](plans/cross-platform-experience-data-2026-12-01.md)。设备验收仍单独记录。

### 7.2 核心组件通信一致性检查
打包或提交前，确保两端的协议定义文件完全一致：

```bash
env GOWORK=off go run ./internal/workeripc/cmd/protogen -check \
  -src third_party/zju-connect/internal/desktop/protocol.go -out internal/workeripc/protocol.go
```

### 7.2.1 Capture DNS 别名契约
`scripts/buildtool` 还会解析内核子模块的 `third_party/zju-connect/internal/desktop/capture_alias.go` 中的
`maxAliasTTL` 与 `len(addresses) > N`，并与
`workeripc.MaxCaptureAliases/MaxCaptureAliasTTL` 比较；任一侧改动而另一侧未同步
会使构建或 `go test ./scripts/buildtool` 失败。

### 7.3 助手与核心协议版本校验
```bash
# 校验 Windows 助手协议版本 (当前预期为 7)
./core/connect-hub-capture.exe --protocol-version

# 校验 Linux 助手协议版本 (当前预期为 11)
./core/connect-hub-capture --protocol-version

# 校验 Windows 清理 CLI：协议 v3 + 任务能力 cleanup-task-v2
./core/connect-hub-cleanup.exe --protocol-version
./core/connect-hub-cleanup.exe --task-capability
./core/connect-hub-cleanup.exe --authorization-required

# Relay 子进程协议
./core/connect-hub-relay --protocol-version
```

分享服务端与导入连接各自启动 relay 子进程；DNS-SD 发布和浏览共享一个按需子进程。Hub 仍拥有 VPN 会话和资源授权，relay 通过带临时令牌的 loopback 通道请求严格拨号与内部 DNS；数据流使用独立 TCP 通道。不得为恢复可用性回退到本机直连。

Relay 边车协议 `relay-process-v3` 增加本地许可握手、续期及暂停。正式包还会核验 Relay 已嵌入许可信任配置；Hub 与 `core/connect-hub-relay` 必须来自同一次构建。遇到旧边车时，Hub 会提示重新安装完整程序。

#### 备份与同步的真实 WebDAV 验证

`internal/backup` 与桌面端各有一组默认跳过的用例，只有给了环境变量才会真的连服务器：

```sh
CONNECT_HUB_BACKUP_ENDPOINT=https://<host>/dav/<user>/webdav \
CONNECT_HUB_BACKUP_USER=<user> CONNECT_HUB_BACKUP_PASSWORD=<pass> \
  go test ./internal/backup -run TestLive -v
CONNECT_HUB_BACKUP_ENDPOINT=... CONNECT_HUB_BACKUP_USER=... CONNECT_HUB_BACKUP_PASSWORD=... \
  go test ./internal/desktop -run TestBackupPanelLiveWebDAV -v
```

会在远端建 `<endpoint>/connect-hub-live-test` 与 `/connect-hub-desktop-test`，跑完自己删文件；
正式目录是 `/connect-hub`。

## 7.4 需要手动入口的集成测试

有些测试默认 `t.Skip`，它们不是死代码，而是需要特权/命名空间/真实网卡才能跑。跳过信息会在失败时提示对应脚本：

| 入口 | 覆盖的用例 | 前置条件 |
|---|---|---|
| `bash scripts/test-alias-linux.sh` | `TestAliasNamespace` + `TestAliasServiceNamespace`（含 systemd-resolved 存在时的分支） | Linux；`unshare --user` 可用；内核子模块已初始化（脚本会编译内核侧 worker） |
| `bash scripts/test-capture-linux.sh` | `TestCaptureNamespace` + `TestHelperNamespace`（裸 netns，无 resolved） | Linux；`unshare --user` 可用；不需内核子模块 |
| `bash scripts/test-capture-dns-linux.sh` | `TestHelperNamespace` 的 `ECH_DNS_CURRENT_USER` 分支，即“systemd-resolved 存在”的路径 | Linux；`unshare --user` 可用；与上一个不重复 |
| `bash scripts/test-capture-host-linux.sh <本机非回环 IPv4>` | 真实宿主网卡抓包与接管 | 必须传本机非回环 IPv4 |
| `bash scripts/test-resolved-linux.sh` | `internal/resolved` 的 systemd-resolved 链路用例 | Linux + `probe-resolved-namespace.py` |
| `bash scripts/test-system-tun-linux.sh` | `TestSystem*`：TUN 设备、系统接管与回收（平时因需 root/netns 被跳过） | `/dev/net/tun`；root 或 `unshare` |
| `bash scripts/test-lan-share-linux.sh [轮数]` | `TestLANShareNamespace` 在两个隔离的 Linux 网络命名空间用真实边车验证 mDNS、邀请码配对、资源访问、停止后重新发现与连接、撤销授权 | Linux，需 `ip`、`nsenter` 和 `unshare`。非 root 需允许创建用户命名空间 |
| `bash scripts/test-helper-setup-linux.sh` | 在 chroot 里跑 `packaging/linux/` 的安装/卸载脚本（11 项），不动宿主 systemd | 无 root（用 `unshare --user`） |
| `pwsh scripts/test-share-ui.ps1` | 用 `go test -overlay` 注入 `scripts/diagnostics/share_ui_test.go.txt`，跑局域网分享 UI 探针 | 桌面 UI 运行环境 |
| `pwsh scripts/measure-idle.ps1`、`scripts/measure-process-tree.ps1` | 空闲内存与进程树采样（P0/P3/P5/P6 的证据工具） | Windows |
| `python3 scripts/probe-resolved-namespace.py` | 上面几个脚本的 resolved 隔离执行器 | 一般由脚本调用 |
| `python3 scripts/measure-tun-performance.py` | TUN 吞吐对照；只在 `package-windows.sh` 的 test 包里携带 | Python 3 + curl，受控 HTTP 对照 |
| `CONNECT_HUB_UPDATE_ENDPOINT=… CONNECT_HUB_UPDATE_KEY_FILE=… go test -run TestLiveUpdateEndpoint ./internal/desktop/` | 对着真实 cf-auth 取清单 → 验签 → 下载 → 校验摘要（`internal/desktop/update_live_test.go`） | 本机起 `npx wrangler dev --port 8787`，先在 R2 里放好产物并发布一个版本；换一把公钥进去应当报「更新清单校验失败」 |

`scripts/buildtool/` 是 Go 包（构建器），`scripts/diagnostics/share_ui_test.go.txt` 是供 `-overlay` 使用的测试源，两者都不是普通脚本。

---

## 8. 打包与发布工程化

Connect Hub 提供全自动的打包脚本，分别生成便携包与安装程序。

### 8.1 Windows 打包 (`package-windows.sh` & NSIS)
Windows 打包脚本位于 `aTrustHub/scripts/package-windows.sh`：

```bash
cd aTrustHub
# 生成标准 Release 便携包 (connect-hub-windows-amd64.zip)
bash ./scripts/package-windows.sh

# 生成 Windows 安装向导 (connect-hub-setup-windows-amd64.exe)
go run ./cmd/appicon -ico resources/icon.ico
makensis packaging/windows/installer.nsi
```

产物存放于 `aTrustHub/build/`：
- `connect-hub-windows-amd64.zip`：绿色便携包。
- `connect-hub-setup-windows-amd64.exe`：一键安装程序。

### 8.2 Linux 打包 (`package-linux.sh`)
Linux 打包脚本位于 `aTrustHub/scripts/package-linux.sh`：

```bash
cd aTrustHub
bash ./scripts/package-linux.sh
```

产物存放于 `aTrustHub/build/`：
- `connect-hub-linux-amd64.tar.gz`：包含主程序、`core/`（Worker / 抓包助手 / relay 边车）、多分辨率图标、`connect-hub-capture@.service`、`connect-hub-capture@.socket` 与安装/卸载脚本。

打包时会自动校验组件协议（capture 必须是 11、relay 必须是 `relay-process-v3`），并跑
`test-worker.sh`：先 `capabilities_probe` 确认 Worker 说 v8 且带 `desktop_license_v1`（包内置了
许可公钥），再 `license_begin` 确认它发出挑战、并拒绝没有签名的会话——两步都不涉及凭据、DNS 与
VPN 连接，所以「拒绝发生在触网之前」由脚本本身证明。

### 8.3 macOS 打包 (`package-mac.sh`)
macOS 包必须在本机或对应的交叉环境按架构分别构建（CI 用 `arm64`、`amd64` 两个 job）：

```bash
GOARCH=arm64 bash ./scripts/package-mac.sh
GOARCH=amd64 bash ./scripts/package-mac.sh
```

脚本做的事：`buildtool -os darwin` 产出 `connect-hub` 与 `core/{worker,relay}`（**不建抓包助手**，
macOS 没有应用接管）→ 生成 `Info.plist`（含 `NSLocalNetworkUsageDescription` 与 `NSBonjourServices = _connecthub._tcp`，
供局域网分享的本地网络权限使用）→ 放图标与许可 → 有 `codesign` 时做 ad-hoc 签名 → 有 `hdiutil` 时额外出 DMG。

产物：`build/connect-hub-macos-<arch>/Connect Hub.app`、同名 `.tar.gz`，以及可能的 `.dmg`。
macOS 包**不含** `zju-connect-multitun`，所以「全局 TUN」在默认安装里不会出现（见 `docs/MACOS-QUICKSTART.md`）。

### 8.4 Android 打包
走独立入口，不经过 `buildtool -profile desktop`：

```bash
./scripts/android.sh test --variant all     # debug + unsigned release 候选 + 本地测试 + lint
```

产物、收据与两层完整性校验见 [../android/README.md](../android/README.md) §3。

### 8.5 CI/CD 工作流
GitHub Actions 自动化流水线：

- [build.yml](../.github/workflows/build.yml)：推送 `v*` 标签或手动 `workflow_dispatch` 触发；
  Windows（package-windows + Chocolatey 装 NSIS 出 Setup）、Linux（package-linux）、
  macOS（`arm64`/`amd64` 均用 `macos-15-intel`，由 `GOARCH` 指定目标，package-mac 出 DMG + tar.gz）
  及 Android 构建并行，最后汇集发布 Release。Android 发布从 Actions Secrets 注入签名材料，验签后上传 APK 与收据，
  配置见 [Android 构建说明](../android/README.md#github-actions-签名)。纯 Go 构建在 Intel runner 上交叉编译 arm64，
  避开 ARM runner 的容量限制；上传前用 `lipo -verify_arch` 检查主程序、worker 与 relay 的目标架构。
  构建耗时与缓存的取舍见 §8.5.1 与 [review/ci-build-optimization-2026-12-13.md](review/ci-build-optimization-2026-12-13.md)。
- [android-core.yml](../.github/workflows/android-core.yml)：`android/**`、`cmd/app-core/**`、`cmd/android-probe/**`、
  `internal/**`、`scripts/android.*`、`packaging/build-inputs.json`、内核子模块等路径的 PR 触发；
  跑共享核心 `-race` 测试、`scripts/test_android.py` 与 `./scripts/android.sh test --variant all`，并上传 APK 与收据。

两个工作流的 Android job 都用 `actions/cache` 缓存 `~/.gradle/caches/modules-2`、
`~/.gradle/caches/build-cache-1` 与 `~/.gradle/wrapper/dists`（key 取 `android/**/*.gradle*`、wrapper 属性与
`packaging/build-inputs.json` 的哈希），冷启动不必每次重下全部依赖。缓存只影响下载量，不参与完整性校验：
APK、收据与 `android-dependencies.json` 仍由 `scripts/buildtool` 与 `scripts/android.py verify_apk` 现场生成并校验。

### 8.5.1 构建缓存与配额（2026-12-13 实测）

计费口径：Linux 1×、Windows 2×、macOS **10×**。所以配额大头不是墙钟最慢的 Android，
而是 macOS——v0.3.6 时两个架构合起来 227s ≈ 3.8 个 macOS 分钟，占单次 run 总配额 68%。
优化与取舍的完整记录见 [review/ci-build-optimization-2026-12-13.md](review/ci-build-optimization-2026-12-13.md)。

缓存分三层，缺一层就跑不出下面的数字：

| 层 | 内容 | 位置 |
|---|---|---|
| setup-go | 模块下载 | 自带，key 含 `go.sum` |
| GOCACHE | Go 编译产物 | `${{ runner.temp }}/gocache`，key 含 runner.os + go 版本 + 三份 go.sum |
| Gradle | 依赖 + `build-cache-1` 任务输出 | `~/.gradle/caches/{modules-2,build-cache-1}` |

实测（同一提交，冷缓存 → 热缓存）：

| 步骤 | 冷 | 热 |
|---|---|---|
| macOS 打包（两个架构） | 255s | **35s** |
| Windows 测试 | 145s | **55s** |
| Linux 测试 | 112s | **29s** |
| Android「构建并校验 APK」 | 225s | **173s** |
| run 墙钟 | 391s | **206s（3:26）** |
| run 配额 | 83.0 分钟 | **27.5 分钟** |

对照优化前的 v0.3.6（403s / 55.8 分钟），热缓存下是 **−49% 墙钟、−51% 配额**。

必须记住的两件事：

1. **缓存按 ref 作用域**。分支与标签互相看不见，标签只能回落到默认分支的缓存。所以
   tag 推送的**第一次**构建一定是冷的；同一个 tag 重跑才会热（命中它自己上一次存下的条目）。
   要吃到热缓存，发版走分支 dispatch，见 §8.5.2。
2. **冷缓存那一跑一定更慢**，甚至比优化前还慢（83 vs 56 分钟）。判断优化有没有效果至少要跑
   第二次，只跑一次就下结论是最容易犯的错。

缓存卫生：tag 作用域只保留最近 2 个版本，其余用脚本清（默认只预览，`--apply` 才删）：

```sh
bash scripts/prune-ci-caches.sh          # 总占用 + 每条 ref 的作用域 + 建议删除项
KEEP_TAGS=2 bash scripts/prune-ci-caches.sh --apply
```

缓存总量顶到 10GB 上限后会按 LRU 淘汰，**最先被删的恰恰是正在用的分支缓存**。当前
4.2GB / 10GB，健康；发版改走 dispatch 后不再新增 tag 作用域。

其余约定：

| 项 | 做法 | 效果 |
|---|---|---|
| Android gradle | `scripts/android.py` 传 `--build-cache --parallel`，`gradle.properties` 开 `org.gradle.caching/parallel` | 「构建并校验 Android APK」步 320s → 157–177s |
| instrumentation APK | `test` 只跑 `:app:compileDebugAndroidTestKotlin`，`device-test` 才 `:app:assembleDebugAndroidTest` | 发布流水线不再为没人跑的 APK 付打包成本 |
| lint | `lintDebug` 与 `lintRelease` 都保留（实测 release 那份只占 14–18s） | 两个构建类型命中面不同，不拿覆盖率换这点时间 |
| macOS | 两个架构合并成一个 job 串行打包 | 99s × 10 倍率 ≈ 16.5 分钟（原 37.8 分钟） |
| 并发与超时 | 两个 workflow 都设 `concurrency`（标签发布 `cancel-in-progress: false`，否则会留下半个 Release）与 `timeout-minutes` | 同分支连推只留最新一次；挂死 25–30 分钟熔断，而不是 360 分钟 |
| 交叉编译检查 | Linux job 增加 `GOOS=windows/darwin go build`（约 55s） | `internal/capture` 这类只有 `_linux` 文件的包，被跨平台代码引用时本机 `go build` 看不出来 |
| hdiutil | `package-mac.sh` 里 `hdiutil create` 重试 3 次 | 同一 runner 连打两个 DMG 会偶发 `Resource busy` |

Windows job 的测试步**没有**缩减：热缓存下 `internal/desktop` 44s、`tests/e2e` 30.6s，
其余包与内核 22 个包合计 0.0s（全部 cached）。能砍的只有带 Windows 分支的用例，砍掉是拿
覆盖率换时间，不做。

### 8.5.2 发版入口：优先 dispatch，而不是推 tag

两条入口都有效，差别只在于**缓存作用域**：

| 入口 | 缓存 | 单次 run 配额（热/冷） |
|---|---|---|
| `git push origin vX.Y.Z` | tag 作用域，首次必冷 | 冷 ≈ 56–83 分钟 |
| 分支上 `workflow_dispatch` | 该分支作用域，通常是热的 | ≈ 27.5 分钟 |

推荐（发版前先跑 §8.6 的 `./scripts/build.sh -development -action check` 与全量测试）：

```sh
gh workflow run build.yml --ref feat/desktop-licensing \
  -f create_release=true -f custom_tag=v0.3.7
```

- `custom_tag` 会一路流到 Release 的 `tag_name` 与 R2 登记；`target_commitish: ${{ github.sha }}`
  保证标签落在**这次真正构建的提交**上，不会指到默认分支。
- tag 与包内版本的一致性由 workflow 的「校验标签与安装包内部版本一致」硬拦：它从
  `notes/internal/desktop/app.go` 读 `version`/`appBuild`，与 tag 去 `v` 后比对，不一致直接失败。
  手动发版前至少要三处对齐：`internal/desktop/app.go` 的 `version`+`appBuild`、
  `android/app/build.gradle.kts` 的 `versionCode`+`versionName`、`mygo.json` 的 `version`，
  再补一份 `docs/releases/<tag>.md`（Release 正文优先用它）。
- 推 tag 的入口仍然保留（打补丁、外部触发等场景），只是要接受一次冷跑。

### 8.6 桌面更新与安装包分发

桌面更新不再查 GitHub，链路是 **cf-auth 签名清单 + R2 私有桶**：

| 环节 | 位置 |
|---|---|
| 字节存储 | R2 桶 `cf-auth-releases`（staging 用 `cf-auth-releases-staging`），键 `releases/<product>/<version>/<platform>-<arch>/<file>` |
| 发布记录 | D1 表 `desktop_releases`（迁移 `0023_desktop_releases.sql`），只存元数据，`yanked` 控制下架 |
| 清单签发 | `cf-auth` 的 `src/desktop-releases.mjs`，RS256 JWS，`typ=connect-hub-update+jwt`，密钥就是 `DESKTOP_LICENSE_RSA_PRIVATE_KEY` |
| 公开接口 | `GET /api/public/desktop-updates`（清单）、`/versions`（历史）、`/download`（字节，不要求登录） |
| 发布接口 | `POST /api/public/desktop-updates/publish`（登记安装包）、`/notes`（登记版本更新日志），都用 `X-Release-Token` 对比 `RELEASE_TOKEN` |
| 客户端 | `internal/desktop/update_manifest.go`（查询与验签）、`update_install.go`（下载与安装） |

客户端行为：验签通过才采信版本号；`minBuild` 高于本机构建号或 `forceUpdate` 为真时
提示必须升级。**只有 Windows 安装版会静默升级**（`update_apply_windows.go`：写一份 PowerShell
脚本，用 `WaitForExit` 等本进程退出后再跑安装包 `/S`）。两个容易踩的点：

1. 脚本文件必须带 UTF-8 BOM（`windowsScriptBytes`）。PowerShell 5.1 对无 BOM 的 `.ps1`
   按本地 ANSI 码页解码，中文用户名下的路径会变成乱码，安装器找不到、结果也写不回。
2. 失败时由脚本自己交付安装包：用 Explorer 选中安装包并弹一个提示框，同时把结果写回
   `%TEMP%\connect-hub-update-result.json`。只靠「下次启动时提示」不行——那时应用已经退出，
   用户不解压、不重开就永远看不到（`update_result.go` 下次启动仍会再提示一次）。

便携版（可执行文件不在 `%LOCALAPPDATA%\Programs\ConnectHub`）与
macOS、Linux 一律走「下载 + 打开安装包」：`.app` 目前是 ad-hoc 签名未公证，Linux 的系统助手要 root。
Windows 手动路径**故意不直接启动安装包**：
本进程还在占用 `connect-hub.exe`，此时跑 NSIS 只会得到写入失败。

发布一个版本：

```bash
# GitHub Actions 的 release job 会自动执行；本地手动发布时：
CLOUDFLARE_API_TOKEN=… CLOUDFLARE_ACCOUNT_ID=… \
R2_BUCKET=cf-auth-releases \
RELEASE_ENDPOINT=https://cf-auth.${DOMAIN}/api/public/desktop-updates/publish \
RELEASE_TOKEN=… \
bash scripts/publish-releases.sh build 0.3.0 docs/releases/v0.3.0.md   # 第三参数会把说明一并登记

# 只检查文件名映射与摘要，不联网：
PUBLISH_DRY_RUN=1 bash scripts/publish-releases.sh build 0.3.0
```

注意三点：

1. 版本号带 `-`（如 `0.3.0-beta.1`）会进 `beta` 渠道，正式版进 `stable`，与
   `hub-license.json` 的 `updateChannel` 对应不上时客户端查不到这个版本。
2. 产物映射：Windows `exe`/`zip`、macOS `dmg`/`tar.gz`、Linux `tar.gz`、Android 只发
   签名的 `connect-hub-android-release.apk`（`-debug`、`-unsigned` 与 `-capture` 测试包
   一律跳过）。映射改完用 `bash scripts/test-publish-releases.sh` 校验，它用 dry-run
   跑一遍，不联网。
3. **Android 只提示、不自动安装**：装 APK 需要 `REQUEST_INSTALL_PACKAGES` 与用户授权
   「未知来源」，失败路径太多。安卓端启动后（仅 release 构建）查一次同一个签名清单，
   公钥与清单地址由 Gradle 从 `packaging/desktop-license/hub-license.json` 写进
   `BuildConfig`；发现新版本就在列表顶部显示提示条，点「去下载」交给浏览器，
   安装由用户完成，点「稍后」按版本记住。桌面客户端的 `updatePlatform()` 仍只认
   windows/linux/darwin，两边的检查代码互不影响。
4. 清单只挑「装得上」的形态：Windows 选 `exe`、macOS 选 `dmg`、Linux 选 `tar.gz`、
   Android 选 `apk`。
   同一版本同时发了便携 zip 和安装包时，便携包只出现在历史版本页。**没有指定形态时
   服务端返回 `release_not_found`，不会退回 zip**：让 Windows 把 zip 当安装器执行只会
   留下一堆半成品文件。客户端 `formatAllowsAutoInstall` 再卡一道。
5. 上传与登记是两步：Worker 会先 `head` 确认对象在桶里、且大小与登记一致，
   否则报 `release_artifact_missing` / `release_size_mismatch`。
6. 发布前 CI 会校验标签与 `internal/desktop/app.go` 的 `version`/`appBuild` 一致，**所有会登记到
   R2 的入口都硬拦**。手动派发也一样：要么先改 `app.go`，要么把 `custom_tag` 填成
   `v<version>`；不一致时 job 会在这一步失败。

排错：

- 更新日志按「产品 + 版本 + 渠道」存在 `desktop_release_notes` 表里，CI 用
  `docs/releases/v<tag>.md` 的内容登记；历史页用 `public/markdown-lite.js` 渲染成
  HTML（先转义再替换，链接只放行 http(s)）。清单里的 `notes` 是同一份原文，客户端
  只取第一行正文当摘要，「更新说明」按钮跳到 `…/desktop-releases#v<版本>`。
- 「我的设备」页（`desktop-devices.html` 与个人中心里的同名页签）在产品切换栏里
  多一个「下载客户端」，按当前产品拼 `/desktop-releases?product=…&channel=stable`，
  下载不要求登录。
- `app.log` 里的 `更新检查：…` 行写明了是哪个来源、哪一步失败；验签失败一律
  丢弃清单（`更新清单校验失败`），不会退回「按版本号猜」。
- 服务端 404（`release_not_found`）与网络失败分开处理：前者清掉界面上的升级按钮，
  后者保留上一次查到的版本，避免一次瞬时超时把已经看到的新版弄没。
- 想临时下掉一个坏版本，在 `/desktop-releases.html` 用管理员会话点「下架」，
  字节留在桶里，恢复时不用重传。下架属于高危操作，超过近期验证时限时会弹出
  重新验证对话框，验证后自动重试。
- `desktop_releases` 里的 `min_build` 与 cf-auth 的 `DESKTOP_MIN_BUILD` 是两回事：
  前者让客户端主动升级，后者直接拒发许可。

---

## 9. 高频开发避坑与排错指南

### 1. `connect-hub-worker` 报错缺少特定 `utls` 符号
- **原因**：在编译 worker 时误加载了根目录的 `go.work`，导致引用了标准版本的 `utls` 而非特定补丁版。
- **对策**：在编译或测试 `zju-connect` 相关代码时，必须显式附加 `GOWORK=off` 环境变量。

### 2. 界面报错「缺少 connect-hub-worker 核心」
- **原因**：程序在当前运行路径、可执行文件所在同级目录及 `core/` 子目录下均未找到 `connect-hub-worker(.exe)`。
- **对策**：检查构建目录结构，确保内部程序放置在 `core/` 下；本地调试时可通过环境变量指定：
  ```bash
  export CONNECT_HUB_WORKER=/path/to/connect-hub-worker
  ```

### 3.1 Linux：开发构建 + 正式包助手 = 「接管助手的许可要求与当前程序不一致」

- **原因**：Linux 的应用接管走系统全局助手 `/usr/local/libexec/connect-hub-capture`。
  正式包的助手内嵌许可信任，要求每次特权操作都带运行许可；`scripts/build.sh -development`
  构建的程序**故意不内嵌许可配置**（`buildtool` 只给正式包注入 `desktopLicenseBuild`）。
  于是「开发程序 + 正式助手」这一组合会被助手以 `invalid Connect Hub runtime license` 拒绝，
  以前还会重试三轮、日志里只留这句英文。
- **现在**：连助手时先比对两边的许可要求，不一致直接给出可操作提示，并让自动恢复立刻暂停
  （重试不会好）；`internal/capture` 的 `ErrHelperLicenseMismatch` 与
  `IsLicenseMismatchText` 是同一判断的错误版与文本版。
- **对策**（二选一）：
  1. 用当前构建的助手替换系统助手：设置 →「应用接管」→「Linux 软件接管助手」→
     「安装 / 更新辅助服务」（需要系统认证），或直接
     `sudo bash build/debug/install-capture-helper.sh --uid $(id -u)`。
     开发构建现在会把 `install-capture-helper.sh`、两个 systemd 单元一起放到产出目录
     （`buildtool` 的 `stageLinuxHelperAssets`），所以这条路径在 `build/debug` 里也能走通。
  2. 换回正式发布包运行，避免动系统助手。
- 反向组合同样会报这个错（开发助手 + 正式程序），处理方式相同：更新到与当前程序匹配的助手。

### 3. Windows 提示「网络助手版本不匹配（需要协议 v7）」
- **原因**：升级了主程序，但运行目录下的 `core/connect-hub-capture.exe` 仍为旧版本编译产物。
- **对策**：必须同时重新编译主程序与 `cmd/app-helper`，二者配套分发。

### 4. 退出后发现 DNS 解析异常或遗留虚拟网卡
- **对策**：Connect Hub 内部实现了多重安全回收保障（Heartbeat 租约超时注销、进程退出信号捕获及 HKLM 故障恢复日志）。如果开发期间被 IDE 强行 Kill：
  - Windows：在管理员 PowerShell 中执行：
    ```powershell
    Get-DnsClientNrptRule | Where-Object { $_.Comment -like "*ConnectHub*" } | Remove-DnsClientNrptRule -Force
    ```
  - Linux：执行 `sudo systemctl stop 'connect-hub-capture@<uid>.service'` 或清理 `/run/connect-hub-capture-<uid>/`。

### 5. Linux/macOS 上双击启动「什么都没发生」
- **原因**：桌面版把自身 stdout/stderr 重定向进了配置目录，终端里看不到任何输出；真正的死因在日志里。

- **对策**：先看 `<配置目录>/stderr.log` 与 `app.log`（Linux 为 `~/.config/connect-hub/`，
  macOS 为 `~/Library/Application Support/connect-hub/`，可用 `CONNECT_HUB_HOME` 覆盖）。
  `panic:` 之后的堆栈就是崩溃点；没有 panic 但仍退出，则检查 `app.log` 最后一行是否停在
  「窗口就绪」之前（多半是单实例锁被占：`pgrep -ax connect-hub`）。

Linux 若出现连续 `GVFS-WARNING` 同步调用超时且没有 panic，可能是 GTK 本地图标解码清理临时文件时
等待失效的 GVFS 元数据服务。2026-12-01 实测旧包有四次约 25 秒的等待，窗口约 101.6 秒才就绪；
原生栈位于 `g_dbus_proxy_call_sync → meta_lookup_cache_lookup_path → g_local_file_delete → gdk_pixbuf_loader_close`。
`internal/desktop/runtime_environment.go` 仅在未显式设置 `GIO_USE_VFS` 时，为 Linux 窗口初始化选择 `local`；
`window_lifecycle.go` 在窗口创建后、连接启动前恢复环境。GIO 缓存该后端，外部浏览器不会继承这个默认值。

交付 Linux 包前，必须在有 X11/XWayland 的真实桌面运行最终产物，确认窗口映射和正常关窗退出：

```sh
python3 scripts/test-linux-startup.py build/<实际包目录> --timeout 8 --mode simple
python3 scripts/test-linux-startup.py build/<实际包目录> --timeout 8 --mode full
bash scripts/test-linux-desktop-entry.sh build/<实际包目录>
```

脚本使用隔离的资料、日志和单实例目录，不连接网关；简单模式会使用临时回环代理端口，完整模式禁用监听。
脚本要求 `DISPLAY`、`xprop`、`libX11`，按本次 PID 检查原生窗口已映射且至少 720×520，再发送正常关窗事件并要求退出码 0。
不能用构建成功、进程存活或「窗口就绪」日志替代这项验收；脚本覆盖 XWayland，默认 Wayland 需另行检查。

桌面日志界面现统一在「设置 → 日志」，实现见 `internal/desktop/logs_unified.go`。
`vpn.AccessOK/AccessFail`（`访问/访问失败`）来源显示连接结果；`capture/tun` 显示接管状态和旧助手诊断，其余来源归入运行。
应用接管状态原本写入 `app.log`，旧「接管日志」入口却只检查 `tun.log`，会错误提示没有日志；现入口直接定位接管分类。
`tunlog_tail.go` 跟读旧助手三个文件，启动时跳过旧内容，完整行后才发布，检测替换/截断并在退出时停读；读取错误也进入接管分类。
回归命令：`go test ./internal/desktop -run 'Test(CaptureLogShortcut|UnifiedLog|LogFileTail|TUNLogTail)'`。界面清空只删内存筛选结果，不删除磁盘文件。

### 6. 退出时要求确认、`kill` 之后进程还在
- **原因**：`OnBeforeQuit` 里有「确认退出」流程，防止带 VPN 时误退；信号只触发询问，不会跳过对话框。
- **对策**：正常从界面退出。脚本/CI 里需要强制结束时用 `pkill -KILL -x connect-hub`
  （硬杀会走租约超时回收，不要把硬杀当成正常退出的验证）。

### 7. `build: Go must be 1.27.4 (found …)`
- **原因**：门禁比对 `go env GOVERSION` 的完整字符串；发行版重编译的 Go 会带后缀（如 `-X:nodwarf5`）。
- **对策**：用官方构建并指定 `GO=/absolute/path/to/go1.27.4/bin/go`，不要改门禁绕过。

### 8. Android：`Received status code 429 from server: Too Many Requests`
- **原因**：共享 CI runner 的出口 IP 被 Maven Central / plugin 仓库限流，`scripts/android.py` 报
  `gradlew failed (exit 1)`，日志里是 `Could not resolve … kotlin-stdlib … 429`。这是上游瞬时故障，
  与源码无关（同一提交重跑往往就过）。
- **对策**：`gradle()` 只对网络类失败（429/5xx、`Read timed out`、`Connect to … failed`、
  `Connection reset/refused`、DNS 失败）重试 3 次、退避 15s/30s；编译、lint、单测失败或 404
  这类真实错误第一次就停下，不会被重试掩盖。CI 另有 Gradle 依赖与分发缓存（见 §8.5）。
  本地遇到同样报错直接重跑即可，`--offline` 不可用于首次构建。
