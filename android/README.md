# Android 开发版

当前已接入 W07–W12：app-core 宿主、TUN、双协议映射 DNS、保护清单、应用选择、可选 Keystore 密文保存、恢复协调、接入点编辑、资源/应用开关、路由预览与安全诊断，保留 W00/W01 平台探针。W13 增加 debug/unsigned release 候选、外部测试签名入口、来源收据和 CI。开发分支为 `feature/android-support`，架构见 [详细方案](../docs/plans/android-core-implementation-2026-11-27.md)，实际证据与未验收项见 [W13 记录](../docs/plans/android-w13-delivery-2026-11-28.md)。完整设备/实网矩阵及 Always-on/lockdown 仍未验收，G0–G6 均未整体通过。

2026-11-28 用户已授权恢复自动构建、安装与 ADB 测试。本轮 debug/release/test APK、12 项本地测试、两种 lint 及设备回归已完成；真实 TUN 用例十轮启停通过、无跳过。最新设备用例数和实网边界见 [易用性记录](../docs/plans/android-usability-2026-11-28.md)。

参照 Windows 的[易用性优化方案](../docs/plans/android-usability-2026-11-28.md)，已接入连接 / 内网服务 / 设置三页、自动加载已有接入点、保存并连接、凭据直接重连、收藏/最近使用、服务搜索/详情/开关、浏览器范围检查和通知操作。局域网分享已完成[设计](../docs/plans/android-lan-sharing-2026-11-28.md)，尚未实现。

[W14 评估记录](../docs/plans/android-w14-refactor-evaluation-2026-11-28.md) 已整理已有静态体积/依赖/符号数据。当前保留两套栈、aTrust/EC 进程分工和桌面退出模型；完整运行资源测量与替代试验另行开展。

构建输入由 [单一版本锁](../packaging/build-inputs.json) 维护。要求 Python 3.9+、JDK 17、Android SDK platform 36 / build-tools 36.0.0、固定 Go 工具链及已初始化的内核子模块；不使用全局最新版本替代锁定值。

在产品根目录执行打包：

```bash
git submodule update --init --recursive
export JAVA_HOME=/path/to/jdk17 ANDROID_HOME=/path/to/android-sdk
# 如果默认 Go 不匹配版本锁，另设 GO=/absolute/path/to/locked/go。
./scripts/android.sh check
./scripts/android.sh build
# 未签名 release 候选，不能直接安装；不会自动签名或发布。
./scripts/android.sh build --variant release
# 一次构建两种候选、本地测试、lint 和测试 APK，并校验包内组件。
./scripts/android.sh test --variant all
# 已有 APK 和收据的独立校验，不需要构建工具链。
./scripts/android.sh verify --variant all
```

需要在未提交源码上开发构建时，脚本增加 `--development`；收据会记录脏树，不能用作干净源码发布证据。脚本要求 `ANDROID_HOME` 或 `ANDROID_SDK_ROOT`，Gradle 原有 `android/local.properties` 入口仍保留。PowerShell 7 使用 `./scripts/android.ps1`，参数相同；本轮 Windows 包装入口尚未运行。密钥与生成二进制不提交。

`./scripts/android.sh clean` 清理中间文件和项目缓存，保留 APK、测试报告、原生库及收据；`clean --all` 才删除上述 Android 构建输出。两种清理均不操作 SDK、全局缓存、签名材料、用户配置或手机。清理路径是固定列表，拒绝仓库外的符号链接。

设备安装使用 `./scripts/android.sh install --development`；设备测试使用 `./scripts/android.sh device-test --development`，多设备时加 `--serial SERIAL`。脚本先完整构建和校验，再用 `adb install -r -t` 替换安装，签名不匹配时直接失败，不卸载重装。测试前把现有私有文件备份至仓库外权限受限目录，并用直接 `am instrument` 运行边界、认证 UI、连接 UI 三类测试。已有 Hub VPN 运行时拒绝设备测试；逐项统计通过/跳过，零通过始终失败，部分跳过默认也返回失败；仅用于收集部分证据时可加 `--allow-skips`，输出仍明确保留跳过数量。不要对保存用户数据的手机使用 Gradle `connectedDebugAndroidTest`：其测试清理会卸载目标应用，Keystore 密钥不能靠文件备份恢复。

真实 TUN 专项使用 `./scripts/android.sh device-test --development --class io.github.ehzyil.connecthub.core.AndroidVPNTest --platform-vpn`，需要设备解锁、系统 VPN 授权且没有已有会话或保存的恢复意图。授权通过 debug 专用空白 Activity，不启动首页和已配置的核心；不自动清除用户恢复意图来强跑测试。

2026-11-29 增加 Gradle 和最终 APK 两层原生完整性检查；缺少探针、核心、Worker 或匹配收据时拒绝打包/安装。平台启动失败进入诊断并显示稳定结果码。审查与数据恢复边界见[本轮记录](../docs/review/android-usability-review-2026-11-29.md)。

同日重新连接 NX721J / Android 14 后，修复版已保留数据覆盖安装：基础设备回归 31 项与真实 TUN 专项 1 项全部通过、无跳过，TUN 用例内部执行 10 轮启停；本地 27 项与脚本 15 项通过。另修复测试脚本原始输出参数，并保留 Worker 脱敏的网关认证返回码。实际网关登录与内网 HTTP 验收进度见[真机记录](../docs/review/android-device-validation-2026-11-29.md)，不以这些自动化结果代替实网通过。

外部测试签名入口已实现，本轮 Gradle 编译和默认 unsigned 路径通过；实际外部签名尚未执行。通过秘密管理工具注入以下全部环境变量后，`:app:releaseReceipt -PrequireReleaseSigning=true` 将要求输出签名候选；缺项/空值拒绝，全部未设置则默认输出 unsigned。入口只使用仓库外的现有签名材料，不创建密钥。

| 环境变量 | 内容 |
|---|---|
| `CONNECT_HUB_ANDROID_KEYSTORE` | 仓库外现有 keystore 的绝对路径 |
| `CONNECT_HUB_ANDROID_STORE_PASSWORD` | keystore 密码 |
| `CONNECT_HUB_ANDROID_KEY_ALIAS` | 私钥 alias |
| `CONNECT_HUB_ANDROID_KEY_PASSWORD` | 私钥密码 |

打开应用自动初始化连接服务并展示已有接入点；等待核心时仅从原配置读取名称等展示信息，核心就绪后以权威快照替换。系统确实需要时申请 VPN 授权，无需先点击“准备连接”；自动登录仍只遵循用户保存的恢复意图。首次登录前确认接管范围，已有选择继续沿用；网关在线后自动同步 IPv4 与映射 DNS 接管。平台探针收进设置的开发工具。首次无保护历史时只捕获 `198.51.100.0/24` 测试网段，排除自身包；已有历史则先恢复非授权保护。内部名称失败不转公共 DNS；aTrust/EC TCP 使用恢复域名身份的严格会话，aTrust UDP 尚未支持。物理网络/DNS 变化终止旧核心，保留接口并在稳定窗口后恢复；仅明确网络错误有限重试，见 [W11 记录](../docs/plans/android-w11-recovery-2026-11-27.md)。跨 Service 恢复需要显式勾选保存恢复意图。停止全部会取消恢复意图但保留手机应用范围偏好；这些偏好本身不授予连接或恢复权限。密码/TOTP/会话默认只在 Service 内存中保存，可分别显式选择设备密钥加密；断开保留、登出清理，保存错误单独显示，见 [W10 记录](../docs/plans/android-w10-vault-2026-11-27.md)。Private DNS 和 IPv6-only 明确拒绝。core 单独失败保留 Service 原始接口；整个 Service 退出不保证保护。页面操作不代替设备门禁。

接入点表单复用核心的完整接入地址解析，按协议和认证方式显示字段，高级 DNS/证书/后缀折叠；保存失败保留草稿。发布服务每页最多 32 条，逐页读取后搜索全部服务摘要，长文本和目标数量超限会提示省略；应用开关通过权威配置提交。网站收藏和最近使用只保存在本机，读取失败暂停写入并保留原文件。打开前检查明确选择的浏览器和共享 UID 是否已接管，扩大范围需确认。应用选择器支持搜索、共享 UID 与缺包提示。诊断仅保留最多 200 项操作名/时间/稳定结果码，由用户显式导出，不包含秘密或原始协议日志。浏览器认证目前是实验性外部浏览器加手工回填，未证明移动 SSO 回调兼容，见 [W12 记录](../docs/plans/android-w12-ui-2026-11-27.md)。

产物和收据：

| 路径 | 内容 |
|---|---|
| `android/app/build/outputs/apk/debug/app-debug.apk` | debug 签名，仅供开发测试 |
| `android/app/build/outputs/apk/release/app-release-unsigned.apk` | 未签名候选，需另行管理测试签名与升级 |
| `android/app/build/outputs/apk/release/app-release.apk` | 仅在提供完整外部签名配置时生成的测试候选；目前未生成 |
| `build/android/core/build-manifest.json` | 三个 Go 原生产物、输入、源码状态和摘要 |
| `build/android/core/android-dependencies.json` | 实际 Android 入口依赖与平台文件审计 |
| `build/android/core/apk-receipt.json` / `apk-release-receipt.json` | 各自 APK、Manifest、版本锁和原生收据的 SHA-256 |

打包收据不会批准发行，`release_approved=false`；设备/网关字段只表示打包过程未执行验收。经锁定 apksigner 验证的 debug 收据已记录证书摘要和 `signature_verified=true`；unsigned release 为 false。收据不含签名材料路径/alias/密码，外部签名仍未验证。开发构建包含脏树，不可替代干净来源证据。内核提交尚未推送，远端干净检出与 CI 未验证。

后续恢复验证时，可执行 `:app:lintDebug :app:lintRelease`、`:app:assembleDebugAndroidTest`。基础设备类为 `io.github.ehzyil.connecthub.core.AndroidBoundaryTest`；真实 TUN 类为 `io.github.ehzyil.connecthub.core.AndroidVPNTest`，另需显式 instrumentation 参数 `platformVPN=true`、设备解锁和用户系统 VPN 授权。它会在已有 VPN、Hub 任务或保存恢复意图存在时跳过；必须看每项状态，不能把输出末尾 `OK` 当作未跳过。测试和实网账号均不进入收据，尚未验收项继续保留。
