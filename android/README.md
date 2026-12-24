# Connect Hub · Android

Android 端与桌面端共用 Go 核心，外层使用独立的 Kotlin + Compose 原生界面。
本目录只服务 Android 构建，不参与桌面打包；Go 侧与桌面共用
`vpn`、`appcore`、`workeripc`、`netpolicy`、`routing`、`dnsmapping` 等实现，
另由 `androidcore` 和 `coreipc` 提供移动宿主装配与控制通信。
功能、体验及数据兼容边界见[桌面与 Android 对照](../docs/design/platform-differences.md)。联网与本地数据说明见[隐私与联网行为](../docs/PRIVACY.md)。

- 应用 ID：`io.github.ehzyil.connecthub`
- 版本：`versionCode` / `versionName` 当前为 `14` / `0.3.9`，以 `android/app/build.gradle.kts` 为准
- 构建输入唯一真源：[`packaging/build-inputs.json`](../packaging/build-inputs.json)（Go、JDK、SDK、Gradle 及依赖版本）
- 当前定位：**开发／候选构建**。收据中的 `release_approved=false` 表示该构建尚未获得发行批准。

---

## 1. 现状与边界

已实现并纳入构建门禁：

| 能力 | 说明 |
|---|---|
| 三页主界面 | 连接 / 内网服务 / 设置（`ui/HubScreen.kt`），深色与浅色主题可切换并持久化（`ui/AppearanceStore.kt`） |
| 接入点 | 完整接入地址解析、编辑/删除、保存失败保留草稿、按协议与认证方式出字段、高级 DNS/证书/后缀折叠（`ui/PointEditor.kt`） |
| 连接 | 启动自动加载已保存接入点；保存并连接；凭据直接重连；系统按需申请 VPN 授权（`vpn/HubVpnService.kt`） |
| 内网服务 | 分页读取网关发布服务（每页 32 条）、搜索、详情与开关；服务 TCP 检查（最多 4 个明确目标，不验证 HTTP 或应用接管）；收藏与最近使用网站、临时地址访问、浏览器范围检查及确认后调整（`ui/ServicesPage.kt`、`ui/SiteStore.kt`、`ui/WebsiteLauncher.kt`） |
| 用户资料 | 与桌面共用 `user-library.json` schema 1，由 Go 核心单一写入；收藏/编辑/删除、最近/清空最近、多个点置顶，旧 `website-shortcuts.json` 和 `pinned-point` 迁移后只保留备份。核心未就绪只读预览，未知版本或损坏不覆盖原文件，错误可重试（`core/UserLibrary.kt`、`core/CoreController.kt`）。没有后台同步任务 |
| 业务失败详情 | 连接页显示最近的受管访问失败及 DNS/路由/连接阶段、出口尝试和处理建议。失败与切换后成功分开；记录保存在内存中。导出默认移除目标地址，包含目标地址需用户显式选择（`internal/accesslog`、`ui/AccessFailuresPage.kt`）。不会据此推断 HTTP 状态、登录结果或访问所属应用；真实 TUN 与设备体验仍待验 |
| 接管 | IPv4 + 映射 DNS；范围可为「全部应用」「仅选择的应用」「排除选择的应用」，对所有已连接网关共同生效；共享 UID 一起生效，工作资料单独配置（`ui/CapturePage.kt`、`ui/ApplicationPicker.kt`） |
| 路由预览 | 开发工具中查询 TCP/UDP/DNS 的动作、目标、原因和归属；另有资源规则快照；没有桌面的完整策略编辑界面（`ui/Diagnostics.kt`、`ui/ResourceRulesPage.kt`、`internal/androidcore/preview.go`） |
| 安全存储 | 密码、TOTP 和会话凭据在 Service 内存中使用；可选择通过设备密钥（Keystore）加密保存（`security/SecretVault.kt`） |
| 恢复 | 物理网络/DNS 变化终止旧核心并在稳定窗口后恢复；仅明确网络错误有限重试；跨 Service 恢复需显式勾选保存意图（`recovery/`、`network/UnderlayMonitor.kt`） |
| 诊断导出 | 最多保留 200 条本机诊断记录，可由用户主动导出；导出仅含逐条 `time/operation/code` 字段，不含密码、token、分享口令或目标地址（`ui/Diagnostics.kt`、`ui/DiagnosticText.kt`） |
| 局域网分享接收端 | 发现浏览（仅私网候选、过滤本机与已添加的分享）+ v2 邀请码配对（核对码 → 对方批准 → 先保存凭据再 Ack）+ v1 口令导入（解析预览、已添加提示、拒绝用口令覆盖配对节点）：进程内 relay 客户端、按分享身份去重、token/设备私钥经 Keystore 密钥加密后存私有文件、资源历史写 `relay-known/`（写失败拒绝授权、丢失后保持历史门）、启动先灌历史；接收端资源进入 VpnService 捕获，映射 DNS 复用桌面路径（`internal/androidcore/relay_*.go`、`ui/RelayDiscoveryPage.kt`、`ui/RelayImportPage.kt`） |
| 局域网分享（主机侧） | 手机作主机把已登录网关分享给同网段设备：进程内 `relay.Controller` + TLS/CONNECT 服务、v1 口令、DNS-SD 发布、v2 邀请配对与设备撤销；分享证书私钥与 v1 token 使用 `noBackupFilesDir/app-core/lan-share` 的私有文件后端，不走接收端 vault（`internal/androidcore/share_identity.go`、`ui/SharePage.kt`、`network/LanMonitor.kt`）。已有 Android 14 实机链路记录，完整发布验收未完成，见 §5 |
| 打包与校验 | debug 与 release APK、GitHub Actions 签名、两层原生完整性校验、来源收据（见 §3） |

未实现或未完成验证的项目：

- **局域网分享的发布验收（剩余部分）**：真机上已通过主机监听与 v1 口令跨设备业务、mDNS 发现、
  v2 配对、Windows 主机 → Android 接收端业务、接收端 TUN（2161 条资源路由）、覆盖升级一致性、
  锁屏与 Doze（深睡下监听与业务保持，组播通告不可靠）、启动诊断归零。仍缺：Android 10/16、
  16 KiB、外部签名与干净来源收据（T09/L5）、配对限流/断流、域名资源的映射 DNS 样例。
  Android → Windows 接收端有用户确认，仓库设备未复现；Android 14 / 4 KiB 的局部通过不等于完整矩阵通过。
  局域网分享协议与验收边界另见 [局域网分享与发现](../docs/design/lan-relay-sharing.md)。
- **Android 接收端的跨设备验收**：发现浏览、v2 邀请码配对、v1 口令导入的代码都已落地并有单测；
  Windows 主机 → Android 接收端的 v2 配对及内网页面已有记录。Android→Android 业务、完整发现/配对故障场景，
  以及重叠网段与映射 DNS 矩阵仍待验。`lan_relay` 接入点不能再被分享（禁止回环）。
- **Always-on / 系统锁定模式与完整实机矩阵**：尚未整体通过；`HubVpnService` 未声明 `SERVICE_META_DATA_SUPPORTS_ALWAYS_ON`。
- **实网目标页验收**：已有 Android 主机业务页面正常返回与 Windows 分享内网页面在手机正常渲染的记录；完整目标与多网关矩阵仍待验。
- **签名发布验收**：本地签名构建已通过验签。仍需验证 GitHub 构建收据与签名包的实机覆盖升级。
- **覆盖率**：没有采集，不报告覆盖率数字。
- **IPv6、公网 UDP、Private DNS、IPv6-only 网络**：明确不支持或被拒绝；浏览器 SSO 仍是"外部浏览器 + 手工回填"实验路径。

DNS TCP/UDP 已实现；非 DNS 的内网 UDP 有严格拨号路径，取决于 EasyConnect L3 会话及 worker 能力，
不等于所有 UDP 均不支持。aTrust UDP 尚未支持。全部应用只表示应用范围，不表示全部互联网流量进 VPN。

---

## 2. 架构

```text
Kotlin + Compose 壳（android/app/src/main/java/io/github/ehzyil/connecthub/）
  ui/      三页界面、表单、诊断、应用选择
  core/    进程宿主、IPC 线协议、TUN 计划、内存宿主、平台探针（CoreController/CoreWire/FdBroker/TunPlan）
  vpn/     HubVpnService：VPN 授权、接口与接管范围
  recovery/ network/ security/   恢复协调、上行监测、设备密钥
        │  coreipc（NDJSON，长度有界）
        ▼
三个纯 Go PIE 可执行文件，作为 .so 放进 jniLibs（不是 JNI 库）
  libandroid_probe.so        平台探针      cmd/android-probe
  libconnect_hub_worker.so   EasyConnect 引擎  `third_party/zju-connect/cmd/connect-hub-worker`
  libapp_core.so             核心宿主（含进程内 aTrust）  cmd/app-core
```

- **无 NDK、无 cgo**：`CGO_ENABLED=0`、`-trimpath`、`-buildvcs=false`，用 `GOOS=android GOARCH=arm64` 编译成 PIE 后改名 `.so`；只有 arm64。
- **边界由构建强制**：`scripts/buildtool` 走 `-profile android-core` 时用 `forbiddenAndroidDependency`
  拒绝桌面运行时（`internal/desktop`、`internal/capture`、`internal/wincapture`、`internal/localapps`、
  `internal/cleanup`、`relay/process`、`relay/firewall`、`mygo`、`purego`、内核 TUN 栈）。
  `./cmd/app-core` 额外放行进程内分享所需的 `relay`、`relay/adapter`、`relay/client`、`relay/ctxlock`、
  `relay/discovery`、`relay/contract`；`./cmd/android-probe` 与 worker 仍只放行 `contract`（FD 传输在叶子包
  `internal/androidfd`）。`android-dependencies.json` 记录实际入口审计结果。
- **两层完整性校验**：Gradle 任务 `probeReceipt` / `releaseReceipt` 校验 `build-manifest.json`、`inputs_sha256` 与每个 `.so` 的 SHA-256；`scripts/android.py verify` 再校验 APK 内的收据、`assets/build-manifest.json` 和三个 `.so` 的摘要。缺探针、核心、Worker 或摘要不匹配时拒绝打包/安装。

- **更新提示**：release 构建启动后查一次 cf-auth 的签名清单（RS256 验签，公钥来自打包配置），
  有新版时在列表顶部显示提示条，点「去下载」用浏览器打开 APK 直链，安装交给系统；
  不做应用内安装，也不申请 `REQUEST_INSTALL_PACKAGES`。调试构建不联网检查。

---

## 3. 构建

前置：

```bash
git submodule update --init --recursive      # 内核子模块必须等于 kernel_commit
export JAVA_HOME=/path/to/jdk17              # 必须是锁定的 JDK 17
export ANDROID_HOME=/path/to/android-sdk     # 需要 platforms/android-36 与 build-tools/36.0.0
export GO=/absolute/path/to/go1.27.4/bin/go  # 默认 go 版本不符时显式指定
```

`scripts/android.sh`（bash）、`scripts/android.ps1`（PowerShell 7）都只是
`scripts/android.py` 的包装，参数一致。脚本先校验 Go 版本、JDK 规格、SDK 组件与内核提交，
任一项不符立即退出，不会用"最新的"替代锁定值。

| 命令 | 行为 |
|---|---|
| `./scripts/android.sh check` | 只校验工具链与内核是否就位 |
| `./scripts/android.sh build` | 默认 `--variant debug`：构建原生组件 + `:app:probeReceipt` + APK 并校验 |
| `./scripts/android.sh build --variant release` | 有完整签名配置时生成签名 APK，默认生成 unsigned 候选 |
| `./scripts/android.sh build --variant all` | 两种候选都构建 |
| `./scripts/android.sh test --variant all` | 追加 `:app:testDebugUnitTest`、`:app:assembleDebugAndroidTest`、`:app:lintDebug/:app:lintRelease` |
| `./scripts/android.sh verify --variant all` | 只校验已有 APK 与收据，不需要构建工具链 |
| `./scripts/android.sh install --development` | 校验后 `adb install -r -t` 覆盖安装 debug |
| `./scripts/android.sh device-test --development` | 备份私有数据 → 安装 → 直接 `am instrument` |
| `./scripts/android.sh clean [--all]` | 只清中间件与缓存；`--all` 才删 APK、报告、原生输出（都不动 SDK、全局缓存、签名材料、手机） |

`--development` 允许脏树，脏状态会写进收据，因此**不能**作为干净来源证据。

产物与收据：

| 路径 | 内容 |
|---|---|
| `android/app/build/outputs/apk/debug/app-debug.apk` | debug 签名，仅开发测试 |
| `android/app/build/outputs/apk/release/app-release-unsigned.apk` | 未签名候选，需自行管理测试签名与升级 |
| `android/app/build/outputs/apk/release/app-release.apk` | 仅在提供完整外部签名配置时生成 |
| `build/android/core/build-manifest.json` | 三个原生组件、输入、源码状态与摘要 |
| `build/android/core/android-dependencies.json` | 实际 Android 入口依赖审计 |
| `build/android/core/apk-receipt.json` / `apk-release-receipt.json` | APK、Manifest、版本锁与原生收据的 SHA-256 |

外部测试签名只使用仓库外的既有材料，缺一项即拒绝，四项都不设则输出 unsigned：

| 环境变量 | 内容 |
|---|---|
| `CONNECT_HUB_ANDROID_KEYSTORE` | 仓库外 keystore 的绝对路径 |
| `CONNECT_HUB_ANDROID_STORE_PASSWORD` | keystore 密码 |
| `CONNECT_HUB_ANDROID_KEY_ALIAS` | 私钥 alias |
| `CONNECT_HUB_ANDROID_KEY_PASSWORD` | 私钥密码 |

```bash
:app:releaseReceipt -PrequireReleaseSigning=true   # 要求必须产出签名候选
```

### GitHub Actions 签名

在发布仓库的 **Settings → Secrets and variables → Actions → Repository secrets** 中配置：

| Secret | 内容 |
|---|---|
| `ANDROID_KEYSTORE_BASE64` | 同一份 `.jks` 或 `.p12` 文件的单行 Base64 文本 |
| `ANDROID_STORE_PASSWORD` | keystore 密码 |
| `ANDROID_KEY_ALIAS` | 私钥别名 |
| `ANDROID_KEY_PASSWORD` | 私钥密码。使用同一密码的 PKCS#12 密钥库填写 keystore 密码 |

可在 PowerShell 中将 keystore 编码后直接通过标准输入交给已登录的 GitHub CLI：

```powershell
[Convert]::ToBase64String([IO.File]::ReadAllBytes('C:\path\to\release.p12')) |
    gh secret set ANDROID_KEYSTORE_BASE64 --repo OWNER/REPO
```

首次验证时，在 **Actions → Build & Release → Run workflow** 选择包含此配置的分支，保持 `create_release` 关闭。成功后从该次运行的
`connect-hub-android-arm64` 工件下载 `connect-hub-android-release.apk` 和 `android-release-receipt.json`，收据中的 `signature_verified` 应为 `true`。

推送 `v*` 标签或手动开启 `create_release` 时必须提供四项 Secrets。签名 APK 与收据会随其他平台产物进入 GitHub Release。
手动运行且关闭 `create_release` 时，如果四项 Secrets 均未配置，工件包含 `connect-hub-android-release-unsigned.apk`。只配置部分 Secrets 会使 Android job 失败。
后续覆盖升级应继续使用相同的签名证书。

---

## 4. 测试

```bash
# JVM 单元测试（18 个文件 / 90 项）+ 两种 lint + 测试 APK
./scripts/android.sh test --variant all
# 脚本自身回归（收据/摘要/跳过计数/清理路径等）
python3 -m unittest discover -s scripts -p test_android.py -v
# 共用核心竞态
go test -race ./internal/androidcore/... ./internal/appcore/... ./internal/coreipc/... ./internal/vpn/... \
  ./internal/netpolicy/... ./internal/packetstack/... ./internal/routing/... ./internal/workeripc ./scripts/buildtool
```

设备测试的安全约定（脚本已强制，不要绕过）：

- 用 `adb install -r -t` 覆盖安装，**不卸载**、不清数据；签名不匹配直接失败。
- 测试前把私有文件备份到**仓库外** 0700 目录（`run-as tar`），Keystore 密钥无法靠文件备份恢复，所以绝不能用 `connectedDebugAndroidTest`（它会卸载应用）。
- 已有 Hub VPN 在运行时拒绝执行；用 `am instrument -w -r` 逐项解析 `INSTRUMENTATION_STATUS_CODE`：零通过失败，存在跳过默认也失败，`--allow-skips` 才放行并照实打印跳过数。
- 多设备必须显式 `--serial`。

仪器测试类：

| 类 | 用途 |
|---|---|
| `core.AndroidBoundaryTest` | 探针/核心/Worker 边界、IPC、fd 与生命周期 |
| `ui.AuthenticationUiTest`、`ui.ConnectionFlowUiTest` | 认证与连接流程 UI |
| `ui.AppearanceUiTest` | 主题切换（不在默认类集合内，需要时用 `--class` 指定） |
| `core.AndroidVPNTest` | 真实 TUN 专项，需 `--platform-vpn`、设备解锁与系统 VPN 授权，内部执行 10 轮启停 |
| `core.LanShareHostTest` | 分享主机策略：文件身份、启动转暂停、换网失效、关闭清理；接收端口令解析/凭据 scope/历史写入（不启动 VpnService，用临时数据目录） |
| `network.LanShareNetworkTest` | 真实网卡观察（只报私网 Wi-Fi、排除蜂窝/VPN/回环）与 MulticastLock + 组播收发 |

最后两个类**不在默认类集合内**（`scripts/android.py` 的 `DEFAULT_CLASSES`），因为接收端“连接本机分享”用例在没有第二台分享主机时会 `skip`，而脚本默认把跳过当失败。按需单独跑：

```bash
./scripts/android.sh device-test --development --serial <设备号> \
  --allow-skips --class 'io.github.ehzyil.connecthub.core.LanShareHostTest,io.github.ehzyil.connecthub.network.LanShareNetworkTest'
```

```bash
./scripts/android.sh device-test --development --serial <设备序号>
./scripts/android.sh device-test --development --class io.github.ehzyil.connecthub.core.AndroidVPNTest --platform-vpn
```

真实 TUN 专项使用 debug 专用空白 Activity 申请授权，不启动首页和已配置的核心，也不会为了"跑通"而清除用户已有的恢复意图。

CI 在 [`.github/workflows/android-core.yml`](../.github/workflows/android-core.yml)：`android/**`、`cmd/app-core/**`、`cmd/android-probe/**`、`internal/**`、`scripts/android.*`、`packaging/build-inputs.json`、内核子模块等路径的 PR 触发；跑共享核心 `-race` 测试、脚本单测、`:app:test --variant all`，并上传 APK、lint 报告与收据。

---

## 5. 验证记录摘要

以下是最近一次完整验证周期的结果摘要（用例数会随代码演进变化，复测时以实际输出为准）：

| 检查 | 结果 |
|---|---|
| Android 本地 JVM 单元测试 | 90 / 90 通过，0 失败 0 跳过（18 个测试类，含分享、接收端导入/发现/配对与诊断测试） |
| 局域网分享设备用例（本机 Wi-Fi） | `LanShareNetworkTest`、`LanShareHostTest` 通过（真实 LAN 网卡观察、组播与 MulticastLock、app-core 文件身份/启动转暂停/换网暂停/关闭清理） |
| 跨设备分享与配对（Android 14 实机） | Android 主机分享后，Linux 客户端 v1 口令全链路（TCP/证书指纹/认证/资源/授权业务目标）通过；Linux 桌面 v2 配对成功；mDNS 发现正确公告 `pair=opaque-ed25519-v2`；Windows 主机 → Android 接收端可打开授权内网页面 |
| 构建与设备脚本单测（`test_android.py`） | 全部通过 |
| `go test -race`（共用核心） | 通过，无 DATA RACE |
| debug 构建、测试 APK、lint | 成功；lint 0 error（警告数以当次 lint 报告为准） |
| 基础真机回归与真实 TUN 专项（Android 14） | 基础 instrumentation 用例全通过、无跳过；`AndroidVPNTest` 真实 TUN 专项通过（属于此前轮次记录） |
| 覆盖安装数据一致性 | 私有数据文件与安装前备份逐字节一致 |

Android 上 mDNS 组播收发使用自有的 socket 实现（读取网卡索引使用 `ioctl(SIOCGIFINDEX)`，以兼容 Android 沙箱对 netlink 的限制）。以上结果只代表被测设备与链路，不替代其他 Android 版本、16 KiB 页设备和所有网关组合的验收。

---

## 6. 上手须知（行为细节）

- 打开应用即初始化连接服务并展示已有接入点；核心未就绪时只用原配置里的名称等信息占位，核心就绪后以权威快照替换。系统确实需要时才申请 VPN 授权，不需要先点"准备连接"。
- 首次登录前确认接管范围，之后沿用；网关在线后自动同步 IPv4 与映射 DNS。平台探针收进设置的开发工具。
- 首次没有保护历史时只捕获 `198.51.100.0/24` 测试网段并排除自身包；已有历史则先恢复非授权保护。
- 内部名称解析失败不回落公共 DNS；aTrust/EasyConnect TCP 使用恢复域名身份的严格会话，**aTrust UDP 尚未支持**。
- 同等归属优先采用在线且加入统一入口的接入点的当前声明。没有可用出口的历史内网资源仍会被拦截。
- 停止全部会取消恢复意图，但保留手机应用范围偏好；这些偏好本身不授予连接或恢复权限。
- 密码/TOTP/会话断开后保留、登出时清理；设备密钥失效会在编辑页明确提示并提供重置选择（接入点配置保留）。
- 页面操作不代替设备门禁：诊断码与自动化结果都不能当作实网验收通过。

## 7. 相关文档

| 文档 | 内容 |
|---|---|
| [桌面与 Android 对照](../docs/design/platform-differences.md) | 实际功能、体验、数据格式与验收边界；收藏、配置和凭据不能直接按目录互拷 |
| [局域网分享与自动发现](../docs/design/lan-relay-sharing.md) | v1 口令、v2 邀请配对、DNS-SD 协议与严格出口边界 |
| [docs/DEVELOPMENT.md](../docs/DEVELOPMENT.md) | 桌面与共用核心的开发、测试、打包手册 |
| [docs/roadmap.md](../docs/roadmap.md) | 尚未完成的代码项与待实机验收清单 |
