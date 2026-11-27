# Android 核心调试版

当前已接入详细方案 W07–W10 的 app-core 宿主/调试页、TUN、双协议映射 DNS、保护清单、应用选择及可选 Keystore 密文保存，保留 W00/W01 平台探针。开发分支为 `feature/android-support`，架构和验收见 [详细方案](../docs/plans/android-core-implementation-2026-11-27.md) 及各工作包记录。接管更新仍为手动，自动恢复尚未接入；真机、真实网关连接和故障矩阵待验。

构建输入由 [单一版本锁](../packaging/build-inputs.json) 维护。要求 JDK 17、Android SDK platform 36 / build-tools 36.0.0、固定 Go 工具链及已初始化的内核子模块；不使用全局最新版本替代锁定值。

在产品根目录执行（尚未执行设备验证）：

```bash
git submodule update --init --recursive
GOWORK=off go run ./scripts/buildtool -os android -arch arm64 \
  -profile android-core -out build/android/core
./android/gradlew -p android :app:probeReceipt
```

需要在未提交源码上开发构建时，Go 命令增加 `-development`，Gradle 增加 `-PdevelopmentNative=true`；收据会记录脏树，不能用作干净源码发布证据。SDK 放本地 `ANDROID_HOME` 或未跟踪的 `android/local.properties`，密钥与生成二进制不提交。

APK 安装后先申请系统 VPN 授权，选择应用核心或平台探针，再从通知/界面停止。初始只捕获 `198.51.100.0/24` 测试网段，排除自身包。连接会话后可选择全部/仅选择/排除应用，并手动应用 IPv4 与映射 DNS 接管。内部名称失败不转公共 DNS；aTrust/EC TCP 使用恢复域名身份的严格会话，aTrust UDP 尚未支持。资源/配置变化显示需更新，物理网络/DNS 变化停止旧核心并保留当前接口。密码/TOTP/会话默认只在 Service 内存中保存，可分别显式选择设备密钥加密；断开保留、登出清理，保存错误单独显示，见 [W10 记录](../docs/plans/android-w10-vault-2026-11-27.md)。Private DNS 和 IPv6-only 明确拒绝。core 单独失败保留 Service 原始接口；整个 Service 退出不保证保护。页面操作不代替设备门禁。

APK 位于 `android/app/build/outputs/apk/debug/app-debug.apk`；`build/android/core/` 保存三个原生产物、来源收据和 `apk-receipt.json`（APK、合并 Manifest、版本锁和原生收据的 SHA-256）。debug 签名仅用于测试。可用 `:app:lintDebug` 执行静态检查；单元测试、异常场景和设备矩阵将在实现阶段后集中执行，编译不代表这些验证通过。
