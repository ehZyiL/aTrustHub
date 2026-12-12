# Connect Hub（桌面 + Android）

[![Build & Release](https://github.com/ehzyil/aTrustHub/actions/workflows/build.yml/badge.svg)](https://github.com/ehzyil/aTrustHub/actions/workflows/build.yml)
[![Android core](https://github.com/ehzyil/aTrustHub/actions/workflows/android-core.yml/badge.svg)](https://github.com/ehzyil/aTrustHub/actions/workflows/android-core.yml)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL_v3-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.27.4-00ADD8?logo=go)](https://go.dev/)
[![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS%20%7C%20Android-lightgrey)](https://github.com/ehzyil/aTrustHub/releases)

**Connect Hub**（原 aTrustHub）是聚合多套企业/高校 VPN 接入点的跨平台客户端：桌面端在一个窗口里**同时登录并保持多个深信服 aTrust 零信任网关与 EasyConnect VPN 接入点**，按资源归属做智能分流；Android 端用同一套 Go 核心，提供原生 Compose 壳。

> [!NOTE] 文档说明与免责声明
> 本项目的说明文档与开发手册主要由 **AI 辅助分析与整理生成**。**若文档表述与程序实际运行逻辑、代码实现存在细微出入或更新滞后，请一律以最新源代码（Source Code）及实际运行时表现为主**。欢迎提交 PR 协助修正文档。

---

## 平台支持

| | Windows 10/11 | Linux | macOS 11+ | Android |
|---|---|---|---|---|
| 分发形态 | 便携包 `.zip` + 安装包 `Setup.exe` | 便携包 `.tar.gz`（含 systemd 助手与桌面图标脚本） | `Connect Hub.app` / `.dmg` / `.tar.gz` | APK（debug / 签名 release，配置见 [Android 构建说明](android/README.md#github-actions-签名)） |
| 架构 | amd64 | x86_64（随本机 `GOARCH`，可交叉编译） | arm64、amd64 | arm64 |
| 构建入口 | `scripts/package-windows.sh` | `scripts/package-linux.sh` | `scripts/package-mac.sh` | `scripts/android.sh` |
| 验收状态 | 已实机验证；少数项见 [roadmap](docs/roadmap.md) B 类 | 已实机验证（应用接管 + 分享） | 构建与打包可用，功能未逐项实机验收 | 开发/候选版，G0–G6 未整体通过 |

桌面与 Android 共用 `internal/` 里的 VPN、配置、IPC、路由等 Go 包；两边各自有独立的构建门禁与收据，互不替代验收。

Linux 已修复 GVFS 元数据服务无响应时，图标加载阻塞首个窗口的问题。启动后没有窗口可先查看
`~/.config/connect-hub/stderr.log`；更换便携包前从托盘正常退出旧实例，再打开新包。

---

## 核心特性（桌面）

- **桌面授权**：正式安装包首次启动时，在浏览器登录并申请设备。自动审批启用且有名额时直接进入，人工审批通过后客户端自动继续。日常续期在后台完成，网站授权与 VPN 网关登录是两个步骤。换机时通过「管理我的设备」解绑旧机，解绑或管理员开通权限后，回「桌面授权」点「检查授权」。开启分享、加入分享和 Windows 清理可以分别授权。正式授权桌面的 LAN 分享需要双方支持许可握手，当前 Android 无法与正式授权桌面相互分享。「关于」页的「检查更新」查的是 cf-auth 的签名清单，不再去 GitHub：Windows 安装包会在确认后静默升级并重启，macOS 与 Linux 的安装包下载并校验后交给用户完成安装；受管安装包不提供「项目主页」，换成同一域名下的「历史版本」页，下载不要求登录。该页按版本列出安装包，并显示该版本的更新日志（CI 从 `docs/releases/v<tag>.md` 登记），客户端「更新说明」直接跳到对应版本。cf-auth 的「我的设备」页也有「下载客户端」入口。「使用说明」优先打开产品声明的在线文档，没有配置时打开安装目录里的 `README.md`。
- **默认简单模式**：全新安装首屏只有一张连接卡和一个内网网址输入框，专业设置收进设置页；关掉「简单模式」回到完整模式的分页界面。已存完整模式设置的配置升级后保持原样。
- **多网关并发**：同时连接多个不同单位/客户的 aTrust 或 EasyConnect 网关，隧道互相独立（*aTrust 为上游原有实现，本分支未做实机回归*）。
- 对同等范围的资源声明，自动分流优先采用在线且加入统一入口的接入点的当前声明。只有历史归属且没有可用出口的内网资源会被拦截。多个在线接入点同时声明同一目标时，可用用户策略指定网关。
- **接入点编辑**：编辑离线接入点后仍保持离线。在线接入点的连接参数变化后会重新连接，期间手动断开会取消本次重连。
- **常用接入点置顶**：卡片支持多个置顶，离线仍保留快捷连接入口；置顶资料独立保存，不改变网络配置。新入口已通过视图测试，三桌面平台实机体验待验。
- **常用网站**：首页无筛选，收藏与最近网站一起展示，最多 8 项；从「查看全部内网服务」进入完整管理。浏览器成功启动后记录本机最近使用，收藏、编辑、删除与清空最近分别操作。
- **统一内网搜索**：「内网服务」只有「收藏与最近使用」「网关发布」两个内容区，共用一个搜索框和与 Android 一致的「全部／收藏／最近／已启用」筛选。网站行右侧下拉箭头提供收藏、编辑和删除，删除需确认；发布服务按接入点分组，保留详情、启停和 TCP 检查，组内可整组启停。非 Web 服务不猜测网页地址。
- **按网关协议认证**：EasyConnect 使用账号密码，按网关要求弹出验证码。aTrust 另提供企业微信扫码或客户端确认、浏览器单点登录（SSO / CAS / IDaaS）。Linux 单点登录需要主程序能从 `PATH` 找到兼容的 Chromium 系浏览器。
- **分类日志**：访问日志合并至「设置 → 日志」，按全部、访问、运行、TUN／接管查看。访问保留成功／失败筛选和路由详情；分页查看缓存，按筛选复制或清空。接管状态与旧 TUN 助手日志统一显示，清空窗口不删除磁盘日志。
- **三种互斥接管方式**（按平台提供）：
  - **不使用**：纯本地 SOCKS5/HTTP 监听，不碰系统网络栈；每个接入点独立端口，另有统一聚合入口（默认 `127.0.0.1:1080`，含故障转移、延迟优先、哈希策略）。
  - **系统代理**：托管系统 HTTP/SOCKS 代理；异常退出会自动关掉，绝不把系统留在失效代理下。Windows 支持启动后自动恢复；macOS 每次都要管理员授权，故意不做自动恢复；Linux 不提供该模式。
  - **应用接管**：特权助手 + TUN 设备 + 网关下发的私有 IPv4 网段路由 + 内网域名 DNS 规则（Windows 用 NRPT，Linux 用专用 systemd-resolved 链路 + `ip rule` 策略路由，不修改 `/etc/resolv.conf`），不修改默认网关。Windows 还支持按进程（Job Object）精确接管本机软件；Linux 支持按 cgroup 标记，并能勾选「启动后自动恢复应用接管」（systemd 常驻助手，无需交互授权）。macOS 没有应用接管，只保留系统代理与历史保留的「全局 TUN」（仅 aTrust）。
- **证书指纹核验**：自签名或格式异常的网关证书可用 SHA-256 指纹核对后手动信任。
- **局域网分享与自动发现**：把本机已登录网关的**授权资源**分享给同网段同事。口令含 256 位分享令牌与证书指纹。可选的 DNS-SD 自动发现在列表里显示分享名称与地址，加入仍需授权。通过分享加入的接入点支持应用接管及映射 DNS，范围严格跟随分享方的授权。桌面端会提示主机拒绝连接、分享会话已过期等原因。
- 启用桌面产品授权的安装包将普通 SOCKS/HTTP 代理固定在 `127.0.0.1`。启动时会提示并迁移旧局域网监听地址，保留网关配置和端口。配置无法写入时，当次运行仍限定在本机。同网段设备通过「局域网分享」接入。
- **连接恢复**：会话检测超时会保留在线状态并提示暂时无法确认。接入点意外断开后，首页显示原因。等待自动重连时可立即重连或取消，重连失败后可手动登录。
- **保活与清理**：支持周期保活和健康探测。退出时按顺序拆除规则、路由和代理，硬杀后由助手租约超时兜底回滚。
- **内存优化**：托盘闲置且无流量时自动修剪工作集；异常膨胀线固定为 128MB。
- **可选组件按需启停**：抓包助手、relay 边车、清理 CLI 都是独立进程，Hub 启动它们、空闲后退出，不在前台常驻。

## 核心特性（Android）

- **三页界面**：连接 / 内网服务 / 设置，深色与浅色主题可切换并持久化。
- **日常使用**：启动自动加载已保存接入点、保存并连接、凭据直接重连；按需申请系统 VPN 授权。
- **内网工作台**：分页读取网关发布服务（每页 32 条）并搜索、开关；收藏与最近使用的网站、临时地址访问、打开前检查浏览器接管范围。
- **共同资料格式**：Android 和桌面由同一 Go 资料库保存网站、多个常用点置顶和本机最近记录；Android 自动迁移旧网站文件和单置顶，原文件保留备份。核心未就绪只读预览，失败可重试。尚未提供跨设备同步，凭据与本机授权不随资料迁移。
- **业务失败详情**：Android 连接页可查看最近三条内网失败，以及 DNS/连接阶段、出口尝试和处理建议；切换出口后成功单独展示。记录仅在内存保留，容量不足时优先保留受管访问，复制与导出默认去除目标地址。不会推断 HTTP 状态、登录结果或访问所属应用；真实 TUN 与设备体验仍待验收。
- **接管范围**：全部应用或仅选择的应用（共享 UID 一起生效，工作资料单独配置）；IPv4 + 映射 DNS，公网 UDP 与 IPv6 不支持。
- **局域网分享（主机 + 接收端）**：手机可作主机把已登录网关分享给同网段设备（v1 口令 + DNS-SD 发布 + v2 邀请码配对与设备撤销），也可作接收端发现/配对/导入口令加入别人的分享；分享资源进入 VpnService 捕获与映射 DNS，范围严格跟随分享方授权，`lan_relay` 接入点不能再被分享。
- **安全**：密码/TOTP/会话默认只在 Service 内存，可分别显式选择设备密钥加密；跨 Service 恢复需显式勾选恢复意图；诊断最多 200 条且可显式导出，不含秘密。
- 细节、边界与验证状态见 **[android/README.md](android/README.md)**。

> [!WARNING] 协议支持与测试状态
> 代码保留了上游对**深信服 aTrust 零信任网关**的完整支持，但本分支的迭代与实机验证集中在 **EasyConnect 网关**、抓包接管与 TUN 模式；**aTrust 未做实机回归**。Android 的局域网分享（主机与接收端）代码已落地并有部分真机记录，但**发布验收未通过**：Android 10/16、4/16 KiB 页大小、外部签名与干净来源收据、Android → Windows 接收端仍未验证，详见 [android/README.md](android/README.md)。

---

## 软件功能界面展示

### 1. 多接入点管理主界面
一个窗口统一管理多网关，实时展示连接状态、延迟与独立代理端口：
![多接入点管理](docs/assets/screenshot.png)

### 2. 顶栏接管模式快速切换
直观的顶栏胶囊下拉菜单，可在各平台支持的接管方式间就地切换：
![接管模式切换](docs/assets/screenshot-capture-menu.png)

### 3. 本机软件接管（进程级定向分流）
将特定工具关联至指定网关，免配代理直接互通：
![本机软件接管](docs/assets/screenshot-localapps.png)

### 4. 网关资源与私有网段
直观呈现下发的网段资源并支持一键连通性测试：
![网关资源列表](docs/assets/screenshot-resources.png)

---

## 相关文档索引

用户文档：

- Windows 快速入门：[WINDOWS-QUICKSTART.md](docs/WINDOWS-QUICKSTART.md)
- Linux 快速入门：[LINUX-QUICKSTART.md](docs/LINUX-QUICKSTART.md)
- macOS 快速入门：[MACOS-QUICKSTART.md](docs/MACOS-QUICKSTART.md)
- Android 构建与使用：[android/README.md](android/README.md)

开发与实现：

- 开发/测试/打包手册：[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md)
- AI agent 协作约定（构建、门禁、禁忌、发版）：[AGENTS.md](AGENTS.md)
- 文档总索引、协议基线与平台能力矩阵：[docs/README.md](docs/README.md)
- 进程模型与模块边界：[docs/design/architecture.md](docs/design/architecture.md)
- 接管方式、路由与 DNS 归属：[docs/design/networking.md](docs/design/networking.md)
- 退出顺序、事务日志与硬杀矩阵：[docs/design/recovery.md](docs/design/recovery.md)
- Windows 底层技术实现：[docs/WINDOWS-IMPLEMENTATION.md](docs/WINDOWS-IMPLEMENTATION.md)
- 局域网分享（协议、生命周期、严格出口边界）：[docs/design/lan-relay-sharing-implementation-2026-11-24.md](docs/design/lan-relay-sharing-implementation-2026-11-24.md)
- 局域网分享自动发现（DNS-SD、缓存上限、实测记录）：[docs/design/lan-relay-discovery-2026-11-24.md](docs/design/lan-relay-discovery-2026-11-24.md)
- 还差什么（代码可判定 / 必须实机）：[docs/roadmap.md](docs/roadmap.md)
- 旧文档勘误：[docs/review/errata.md](docs/review/errata.md)

---

## 本地构建

所有命令都在仓库根目录执行，构建输入统一锁在 [`packaging/build-inputs.json`](packaging/build-inputs.json)
（Go、内核提交、JDK/SDK/Gradle 等）。`scripts/buildtool` 会校验 Go 版本、内核 gitlink、
`protogen` 一致性和 capture DNS 别名契约；不匹配就直接失败，不会"自动降级"。

```bash
git submodule update --init --recursive
# 默认 go 与锁不一致时显式指定，例如 GO=/absolute/path/to/go1.27.4/bin/go

# 桌面开发构建（本机平台）：输出 build/debug/ 与 core/ 配套组件
bash scripts/build.sh -development          # Windows: ./scripts/build.ps1 -development

# 桌面发行包
bash scripts/package-linux.sh               # → build/connect-hub-linux-amd64(.tar.gz)
bash scripts/package-windows.sh             # → build/connect-hub-windows-amd64.zip（+NSIS 出 Setup.exe）
bash scripts/package-mac.sh                 # → Connect Hub.app / .tar.gz / .dmg

# Android（需要 JDK 17 + SDK platform 36 + build-tools 36.0.0）
export JAVA_HOME=/path/to/jdk17 ANDROID_HOME=/path/to/android-sdk
./scripts/android.sh check
./scripts/android.sh build                  # debug APK + 原生收据
./scripts/android.sh test --variant all     # 两种候选 + 本地测试 + lint
```

细节见 [DEVELOPMENT.md](docs/DEVELOPMENT.md)。

---

## 开源协议

本项目遵循 [AGPL-3.0 License](LICENSE) 协议。
