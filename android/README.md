# Android 核心调试版

当前已接入 W07–W12：app-core 宿主、TUN、双协议映射 DNS、保护清单、应用选择、可选 Keystore 密文保存、恢复协调、接入点编辑、资源/应用开关、路由预览与安全诊断，保留 W00/W01 平台探针。W13 增加 debug/unsigned release 候选、外部测试签名入口、来源收据和 CI。开发分支为 `feature/android-support`，架构见 [详细方案](../docs/plans/android-core-implementation-2026-11-27.md)，实际证据与未验收项见 [W13 记录](../docs/plans/android-w13-delivery-2026-11-28.md)。Android 14 设备基础 7 项曾通过，当前 TUN fd 断言、完整设备/实网矩阵及 Always-on/lockdown 尚未验收，G0–G6 均未整体通过。

2026-11-28 用户要求先实现后续任务、暂停测试；以下命令是后续复现入口，本轮不执行构建、测试、安装或 VPN 操作。

[W14 评估记录](../docs/plans/android-w14-refactor-evaluation-2026-11-28.md) 已整理已有静态体积/依赖/符号数据。当前保留两套栈、aTrust/EC 进程分工和桌面退出模型；完整运行资源测量与替代试验另行开展。

构建输入由 [单一版本锁](../packaging/build-inputs.json) 维护。要求 JDK 17、Android SDK platform 36 / build-tools 36.0.0、固定 Go 工具链及已初始化的内核子模块；不使用全局最新版本替代锁定值。

在产品根目录执行打包：

```bash
git submodule update --init --recursive
GOWORK=off go run ./scripts/buildtool -os android -arch arm64 \
  -profile android-core -out build/android/core
./android/gradlew -p android :app:probeReceipt
# 未签名 release 候选，不能直接安装；不会自动签名或发布。
./android/gradlew -p android :app:releaseReceipt
```

需要在未提交源码上开发构建时，Go 命令增加 `-development`，Gradle 增加 `-PdevelopmentNative=true`；收据会记录脏树，不能用作干净源码发布证据。SDK 放本地 `ANDROID_HOME` 或未跟踪的 `android/local.properties`，密钥与生成二进制不提交。

外部测试签名入口已实现，尚未经构建/运行验证。通过秘密管理工具注入以下全部环境变量后，`:app:releaseReceipt -PrequireReleaseSigning=true` 将要求输出签名候选；缺项/空值拒绝，全部未设置则默认输出 unsigned。入口只使用仓库外的现有签名材料，不创建密钥。

| 环境变量 | 内容 |
|---|---|
| `CONNECT_HUB_ANDROID_KEYSTORE` | 仓库外现有 keystore 的绝对路径 |
| `CONNECT_HUB_ANDROID_STORE_PASSWORD` | keystore 密码 |
| `CONNECT_HUB_ANDROID_KEY_ALIAS` | 私钥 alias |
| `CONNECT_HUB_ANDROID_KEY_PASSWORD` | 私钥密码 |

APK 安装后先申请系统 VPN 授权，选择应用核心或平台探针，再从通知/界面停止。首次无保护历史时只捕获 `198.51.100.0/24` 测试网段，排除自身包；已有历史则先恢复非授权保护。连接会话后可选择全部/仅选择/排除应用，并应用 IPv4 与映射 DNS 接管，此后自动同步资源/配置。内部名称失败不转公共 DNS；aTrust/EC TCP 使用恢复域名身份的严格会话，aTrust UDP 尚未支持。物理网络/DNS 变化终止旧核心，保留接口并在稳定窗口后恢复；仅明确网络错误有限重试，见 [W11 记录](../docs/plans/android-w11-recovery-2026-11-27.md)。跨 Service 恢复需要显式勾选保存恢复意图。密码/TOTP/会话默认只在 Service 内存中保存，可分别显式选择设备密钥加密；断开保留、登出清理，保存错误单独显示，见 [W10 记录](../docs/plans/android-w10-vault-2026-11-27.md)。Private DNS 和 IPv6-only 明确拒绝。core 单独失败保留 Service 原始接口；整个 Service 退出不保证保护。页面操作不代替设备门禁。

接入点表单支持双协议、认证方式、账号/认证域、端口、内部后缀和统一路由；资源页每页最多 32 条，应用开关通过权威配置提交。应用选择器支持搜索、共享 UID 与缺包提示。诊断仅保留最多 200 项操作名/时间/稳定结果码，由用户显式导出，不包含秘密或原始协议日志。浏览器认证目前是实验性外部浏览器加手工回填，未证明移动 SSO 回调兼容，见 [W12 记录](../docs/plans/android-w12-ui-2026-11-27.md)。

产物和收据：

| 路径 | 内容 |
|---|---|
| `android/app/build/outputs/apk/debug/app-debug.apk` | debug 签名，仅供开发测试 |
| `android/app/build/outputs/apk/release/app-release-unsigned.apk` | 未签名候选，需另行管理测试签名与升级 |
| `android/app/build/outputs/apk/release/app-release.apk` | 仅在提供完整外部签名配置时生成的测试候选；目前未生成 |
| `build/android/core/build-manifest.json` | 三个 Go 原生产物、输入、源码状态和摘要 |
| `build/android/core/android-dependencies.json` | 实际 Android 入口依赖与平台文件审计 |
| `build/android/core/apk-receipt.json` / `apk-release-receipt.json` | 各自 APK、Manifest、版本锁和原生收据的 SHA-256 |

打包收据不会批准发行，`release_approved=false`；设备/网关字段只表示打包过程未执行验收。新增收据代码会在 debug/外部签名 APK 经锁定 `apksigner` 验证后记录证书 SHA-256 和 `signature_verified`，不写入路径/alias/密码；这些新增字段尚未生成验证。已有开发构建包含脏树，不可替代最终提交的干净来源。内核提交尚未推送，远端干净检出与 CI 未验证。

后续恢复验证时，可执行 `:app:lintDebug :app:lintRelease`、`:app:assembleDebugAndroidTest`。基础设备类为 `io.github.ehzyil.connecthub.core.AndroidBoundaryTest`；真实 TUN 类为 `io.github.ehzyil.connecthub.core.AndroidVPNTest`，另需显式 instrumentation 参数 `platformVPN=true`、设备解锁和用户系统 VPN 授权。它会在已有 VPN、Hub 任务或保存恢复意图存在时跳过；必须看每项状态，不能把输出末尾 `OK` 当作未跳过。测试和实网账号均不进入收据，尚未验收项继续保留。
