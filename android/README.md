# Android 平台探针

当前属于详细方案 W00/W01，尚不是可连接网关的 Android 客户端。开发分支为 `feature/android-support`，架构和验收见 [详细方案](../docs/plans/android-core-implementation-2026-11-27.md)。Go 探针、Worker exec、系统 VPN 和认证的 TUN fd 交付/关闭探针已实现；真机结果尚缺。

构建输入由 [单一版本锁](../packaging/build-inputs.json) 维护。要求 JDK 17、Android SDK platform 36 / build-tools 36.0.0、固定 Go 工具链及已初始化的内核子模块；不使用全局最新版本替代锁定值。

在产品根目录执行（尚未执行设备验证）：

```bash
git submodule update --init --recursive
GOWORK=off go run ./scripts/buildtool -os android -arch arm64 \
  -profile android-probe -out build/android/probe
./android/gradlew -p android :app:probeReceipt
```

需要在未提交源码上开发构建时，Go 命令增加 `-development`，Gradle 增加 `-PdevelopmentNative=true`；收据会记录脏树，不能用作干净源码发布证据。SDK 放本地 `ANDROID_HOME` 或未跟踪的 `android/local.properties`，密钥与生成二进制不提交。

APK 安装后先申请系统 VPN 授权，再从通知/界面停止。探针仅捕获 `198.51.100.0/24` 测试网段，排除自身包；Worker 空输入 EOF 退出不表示实际网关登录通过。不要将页面上的单项结果推广为 A0 全部门禁通过。

APK 位于 `android/app/build/outputs/apk/debug/app-debug.apk`；`build/android/probe/` 保存原生来源收据及 `apk-receipt.json`（APK、合并 Manifest、版本锁和原生收据的 SHA-256）。debug 签名仅用于测试。单元测试、异常场景、lint 与设备矩阵将在实现阶段后集中执行；当前编译不代表这些验证已通过。
