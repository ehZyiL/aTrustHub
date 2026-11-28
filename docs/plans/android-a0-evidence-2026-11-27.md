# A0 Android 平台探针实施记录

日期：2026-11-27。分支：`feature/android-support`。对应 [详细方案 W00/W01](android-core-implementation-2026-11-27.md)。

状态：**实现与构建已推进，G0 未整体通过，B 仍需补齐目标设备证据**。本文主体保留 2026-11-27 的编译/打包记录；2026-11-28 的局部设备和回归结果见文末追加与 [W13](android-w13-delivery-2026-11-28.md)，不能将早期“未测”当作当前全部状态。

## 关联文件与改动

- [build-inputs](../../packaging/build-inputs.json)、[buildtool/main.go](../../scripts/buildtool/main.go)、[android.go](../../scripts/buildtool/android.go)：单一工具链锁、Android arm64 探针构建分支及来源收据。原桌面分支继续使用默认 profile。
- [Go 探针](../../cmd/android-probe/main.go)：有界单行 JSON、实例/请求校验、ping/stop/EOF 和 fd 探针；不接收网关账号。
- [fd 契约](../../internal/androidcore/fd.go)、[Unix 接收](../../internal/androidcore/fd_unix.go)、[其他平台](../../internal/androidcore/fd_other.go)：同 UID、一次性令牌/请求/代次/plan hash、单个 SCM_RIGHTS fd、30 秒总期限、原子 CLOEXEC、非阻塞、TUN 类型检查及 Close 唤醒探针。
- [Gradle 设置](../../android/settings.gradle.kts)、[App 构建](../../android/app/build.gradle.kts)、[Manifest](../../android/app/src/main/AndroidManifest.xml)：arm64 APK、原生程序提取、版本锁校验、禁备份、VPN/FGS 入口。
- [MainActivity](../../android/app/src/main/java/io/github/ehzyil/connecthub/MainActivity.kt)、[HubVpnService](../../android/app/src/main/java/io/github/ehzyil/connecthub/vpn/HubVpnService.kt)：原生调试页、系统授权/通知、服务资源所有权、停止代次及首次故障保留。
- [ProbeProcess](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/ProbeProcess.kt)、[FdBroker](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/FdBroker.kt)、[ProbeStatus](../../android/app/src/main/java/io/github/ehzyil/connecthub/core/ProbeStatus.kt)：进程启动/超时/退出、Worker 空输入退出探针、fd 宿主桥及 UI 重新订阅。
- [Android 说明](../../android/README.md)、[忽略规则](../../.gitignore)：构建/产物位置，SDK、缓存、生成文件与签名材料不跟踪。

探针只捕获 `198.51.100.0/24`，接口测试地址为 `192.0.2.1/32`，并排除自身包。不提供正式路由/DNS 或真实账号登录；不能据此声称已经完成 A1/A2。

## 构建环境与结果

本机 Linux/amd64；官方 Go `1.27.4`；JDK Azul `17.0.17`；Gradle `8.13`；AGP `8.13.2`；Kotlin `2.2.21`；compile/target SDK `36`、min SDK `29`、build-tools `36.0.0`，ABI `arm64-v8a`。其余应用依赖同版本锁。

系统原 Go 为 `go1.27.4-X:nodwarf5`，统一构建正确拒绝其不匹配版本；改用官方 Go 1.27.4，下载 SHA-256 与官方摘要一致。Gradle wrapper JAR 与官方 SHA-256 一致，发行 ZIP 在 wrapper 中固定摘要；未放宽发布版本校验。

已执行：Android arm64 Go 探针/固定 Worker 交叉编译、Gradle debug APK 编译打包。`file` 显示两份原生程序为 ARM64 PIE，解释器 `/system/bin/linker64`。这不是安装后 exec 或 16 KiB 页设备运行结果。

复现方法（环境指向已安装的固定 Go、JDK 17 与 SDK；详情见 Android README）：

```bash
GOWORK=off go run ./scripts/buildtool -os android -arch arm64 \
  -profile android-probe -out build/android/probe -development
./android/gradlew -p android :app:probeReceipt -PdevelopmentNative=true --console=plain
```

开发构建记录未提交文件及实际源码提交；`-development` 产物不作为干净源码发布结果。APK：`android/app/build/outputs/apk/debug/app-debug.apk`；原生与 APK/Manifest 摘要：`build/android/probe/build-manifest.json`、`build/android/probe/apk-receipt.json`。产物未入 Git。

## 尚未执行与继续条件

- [ ] Android 10、Android 14+ arm64 真机安装、原生 exec 和 Worker EOF 运行。
- [ ] fd 身份/多 fd/超时/晚到等异常测试、真实 TUN 读写与关闭唤醒。
- [ ] 通知拒绝、FGS、revoke、UI 重建、杀 core/Service 和十轮启停。
- [ ] 16 KiB 页设备运行、完整平台文件/依赖审计。
- [ ] Go/Kotlin 单元与回归、lint、桌面构建回归。
- [ ] 干净提交构建、签名验证、升级和 APK 内原生程序一致性核对。

2026-11-27 记录时 `adb devices -l` 无连接设备，因此当时 G0 保持待验。此处为历史环境结果，不能推断设备始终未连接；后续变化见下节。

回退时先从 App 或通知显式停止测试 VPN，再回退本阶段源码与工具链输入；保留用户已有桌面配置。没有网关密文迁移或生产系统代理修改。

## 2026-11-28 追加：局部设备证据

NX721J、Android 14 / API 34、arm64、4 KiB 页上，用户允许 USB 安装后，安装及原生执行/Worker EOF 已运行。7 项基础 instrumentation 最终无跳过通过，包含真实 app-core 无 VPN 十轮启停、Keystore 与 IPC/应用名单边界。Linux SCM_RIGHTS 拒绝/取消、共享核心及桌面回归也已有结果，详见 W13 的统计、摘要和范围。

早期系统 VPN 探针有十轮 TUN 转交/停止通过的会话输出；加入 Service TUN fd 计数断言后的当前版本遇到已有系统 VPN，最新持久记录为跳过，尚未证明新增断言。两者不能合并成当前完整 TUN 测试通过；不干预用户已有 VPN。

Android 10、16 KiB、通知拒绝、系统撤销、父子进程强杀及完整故障矩阵仍未补齐，G0 保持未完成。用户仅有 EasyConnect 账号，真实网关未连接；局部 exec 证据不证明数据面或双协议兼容。用户随后要求先实现后续任务、暂停测试，本次追加仅整理已有结果。
