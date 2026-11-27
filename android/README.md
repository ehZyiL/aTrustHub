# Android 核心调试版

当前已接入详细方案 W07 的 app-core 进程宿主、内存凭据/会话、配置与会话控制、认证调试页，保留 W00/W01 平台探针。开发分支为 `feature/android-support`，架构和验收见 [详细方案](../docs/plans/android-core-implementation-2026-11-27.md) 和 [W07 记录](../docs/plans/android-w07-host-2026-11-27.md)。业务应用流量接管尚未接入；真机、真实网关连接和故障矩阵尚待验证。

构建输入由 [单一版本锁](../packaging/build-inputs.json) 维护。要求 JDK 17、Android SDK platform 36 / build-tools 36.0.0、固定 Go 工具链及已初始化的内核子模块；不使用全局最新版本替代锁定值。

在产品根目录执行（尚未执行设备验证）：

```bash
git submodule update --init --recursive
GOWORK=off go run ./scripts/buildtool -os android -arch arm64 \
  -profile android-core -out build/android/core
./android/gradlew -p android :app:probeReceipt
```

需要在未提交源码上开发构建时，Go 命令增加 `-development`，Gradle 增加 `-PdevelopmentNative=true`；收据会记录脏树，不能用作干净源码发布证据。SDK 放本地 `ANDROID_HOME` 或未跟踪的 `android/local.properties`，密钥与生成二进制不提交。

APK 安装后先申请系统 VPN 授权，选择应用核心或平台探针，再从通知/界面停止。两种入口目前均仅捕获 `198.51.100.0/24` 测试网段，排除自身包。应用核心在核验安装产物 SHA-256 和 Worker v7 能力后可配置、连接会话；密码/TOTP/会话只在 Service 内存中保存。物理网络/DNS 变化会停止旧核心并要求显式重启；Private DNS 和 IPv6-only 当前明确拒绝。Worker 空输入 EOF 不表示网关登录通过，页面操作也不代替设备门禁。

APK 位于 `android/app/build/outputs/apk/debug/app-debug.apk`；`build/android/core/` 保存三个原生产物、来源收据和 `apk-receipt.json`（APK、合并 Manifest、版本锁和原生收据的 SHA-256）。debug 签名仅用于测试。可用 `:app:lintDebug` 执行静态检查；单元测试、异常场景和设备矩阵将在实现阶段后集中执行，编译不代表这些验证通过。
