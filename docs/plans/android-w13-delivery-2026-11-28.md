# W13：候选 APK、CI 与已有验证记录

日期：2026-11-28。分支：`feature/android-support`。对应 [详细方案 W13](android-core-implementation-2026-11-27.md)。

状态：**候选打包、外部测试签名入口、来源收据和 CI 已实现；G0–G6 均未整体通过，尚非可发布版本**。用户最新要求为“先不进行测试，先实现后续任务”；以下测试、构建和设备数据均来自该要求之前的本地记录，本次收尾不再执行测试、构建、安装或实网验证。外部签名入口和新增签名收据字段是在暂停后补齐的实现，尚未经构建或运行验证。

## 关联文件

- [Android CI](../../.github/workflows/android-core.yml)、[Gradle App](../../android/app/build.gradle.kts)、[版本锁](../../packaging/build-inputs.json)、[buildtool](../../scripts/buildtool/android.go)、[buildtool 测试](../../scripts/buildtool/main_test.go)：候选打包、独立收据、固定测试依赖及自动化入口。
- [coreipc 协议](../../internal/coreipc/protocol.go)、[协议测试](../../internal/coreipc/protocol_test.go)：嵌套重复字段、深度和传输边界。
- [Android DNS](../../internal/androidcore/dns.go)、[控制边界测试](../../internal/androidcore/control_test.go)、[Unix fd 测试](../../internal/androidcore/fd_unix_test.go)：历史名称保护、路由/上行与真实 SCM_RIGHTS 拒绝路径。
- [应用服务测试](../../internal/appcore/service_test.go)、[会话状态测试](../../internal/vpn/session_state_test.go)：配置版本、关闭期限、有限重试、认证代次及旧会话文件。
- [SecretVault](../../android/app/src/main/java/io/github/ehzyil/connecthub/security/SecretVault.kt)、[设备边界测试](../../android/app/src/androidTest/java/io/github/ehzyil/connecthub/core/AndroidBoundaryTest.kt)、[可选 VPN 测试](../../android/app/src/androidTest/java/io/github/ehzyil/connecthub/core/AndroidVPNTest.kt)：独立测试密钥/目录、安装后执行和系统 VPN 探针。
- 桌面 fixture：[appswitch](../../internal/desktop/appswitch_test.go)、[cardswitch](../../internal/desktop/cardswitch_test.go)、[login](../../internal/desktop/login_test.go)、[routeview](../../internal/desktop/routeview_test.go)；[relay share fixture](../../internal/store/relay_share_test.go)：补齐当前配置/分享身份约束，修正超时预算设置时点。
- [W10](android-w10-vault-2026-11-27.md)、[W11](android-w11-recovery-2026-11-27.md)、[W12](android-w12-ui-2026-11-27.md)：沿用阶段记录、来源与能力边界的写法；不以本阶段局部通过代替其完整门禁。

## 已实现的交付入口

`:app:probeReceipt` 保留原调试入口，输出 `app-debug.apk` 和 `build/android/core/apk-receipt.json`。新增 `:app:releaseReceipt`，输出 `app-release-unsigned.apk` 和独立的 `apk-release-receipt.json`。两者记录 APK、合并 Manifest、版本锁、原生来源收据摘要及 JDK/Gradle 信息。

调试签名标记为 `debug_only`，未提供签名环境时 release 标记为 `unsigned_candidate`；`release_approved` 固定为 false，设备和网关字段均为 `not_performed`。这些字段表示打包任务没有进行或批准验收；不会自动把之后某次 instrumentation 的局部通过写成发行批准。未签名 APK 不能直接安装。

外部签名沿用 Android `signingConfigs`，仅从四项环境变量读取仓库外现有 keystore、store 密码、alias 和 key 密码：`CONNECT_HUB_ANDROID_KEYSTORE`、`CONNECT_HUB_ANDROID_STORE_PASSWORD`、`CONNECT_HUB_ANDROID_KEY_ALIAS`、`CONNECT_HUB_ANDROID_KEY_PASSWORD`。全部未设置时继续生成 unsigned；只设置部分或值为空则拒绝，不能自动降级。keystore 必须是仓库外的绝对文件路径，规范化后的 symlink 也检查仓库边界。`-PrequireReleaseSigning=true` 可要求缺失配置时直接失败。没有创建、读取或传入实际签名私钥。

四项配置齐备时生成 `app-release.apk`，收据标记为 `external_test_candidate`。对 debug 与外部签名 APK，收据代码使用锁定 build-tools 中的 `apksigner.jar` 执行验证，30 秒超时；仅当验证成功且存在唯一证书摘要时写入 `signature_verified=true` 和 `signer_certificate_sha256`，unsigned 则记录 false/null。验证进程不接收签名环境变量；收据不含 keystore 路径、alias 或密码，写入新收据前移除旧收据，避免失败时留下本次成功的假象。签名来源记录不等于发布批准，也不保证已有安装包可升级；同签名与格式兼容仍须后续验证。

实现依据是 Android 官方的构建变体签名配置和 apksigner 验证接口；Context7 未索引 AGP 8.13.2 的独立文档，另外只读核对了本地 8.13.2 `SigningConfig`/`SdkComponents` API。没有据此宣称新 Gradle 脚本已编译。

Android 测试 runner / JUnit 依赖增加到单一版本锁，buildtool 拒绝遗漏锁定值。CI 读取同一锁定 Go、JDK 主版本与 SDK 包，执行 Worker v7 生成一致性、Go 边界 race、内核定向测试、真实 Android 入口依赖审计、debug/release/test APK 打包及两种 lint，上传候选与收据。真机 instrumentation 需要独立授权设备，不在普通 CI 中自动创建 VPN。

CI 配置尚未远端运行。内核固定提交 `ad9e76b9f8088b11e763e2bbdf192f5446cec9f0` 目前仅有本地证据；产品及内核提交未推送，远端干净检出能否获取该提交尚未证明。当前收据均为 `cde7cdf8c715ad20000f2984b44b37194539b8b2` 上的 development 脏树，不能作为最终提交的干净来源证据。

手工复现打包入口如下，仅保存方法，本轮未执行：

```bash
# 环境需指向版本锁要求的 Go、JDK 17 和 Android SDK。
# 干净检出使用默认参数；开发脏树才增加下述 development 参数。
GOWORK=off go run ./scripts/buildtool -os android -arch arm64 \
  -profile android-core -out build/android/core -development
./android/gradlew -p android :app:probeReceipt :app:releaseReceipt \
  -PdevelopmentNative=true --console=plain
# 已由本地秘密管理工具注入四项签名环境后，要求必须输出签名候选：
./android/gradlew -p android :app:releaseReceipt \
  -PrequireReleaseSigning=true -PdevelopmentNative=true --console=plain
```

## 本阶段修复

1. Go `encoding/json` 会接受同一对象的重复字段。coreipc 在带未知字段检查的类型解码前遍历 JSON，拒绝任意嵌套重复键和超过 64 层的输入；保留 UTF-8、字节上限和单对象约束。Worker v7 及其 2 MiB 单行限制保持不变，coreipc 仍为独立 v1 / 64 KiB。
2. DNS wire question 的 FQDN 包含末尾点，历史后缀保护的直接比较会漏匹配。现在先经 `routing.NormalizeHost`，再比较历史归属；历史内部名称及失效网络代次返回失败，不能改走公共 DNS。
3. SecretVault 允许内部调用者注入测试 key alias，默认生产别名保持。设备测试使用随机 alias 和隔离目录，清理只作用于测试材料。
4. 桌面测试补齐账号/服务器，分享测试改用合法 ShareID 并检查保存错误；认证超时测试在构造 credentials 前设置预算，匹配宿主捕获不可变预算的行为。未更改生产认证超时。

## 之前已经完成的本地验证

原始输出位于忽略的 `build/android/w13/`，没有提交二进制、设备序列号、账号或原始网关输出。统计中“顶层”不重复计算子测试；跳过不计入通过。

| 记录 | 实际结果 | 可证明的范围 |
|---|---|---|
| `go-tests.jsonl` | 15 包 race 通过；215 顶层 / 含子测试 282 通过；无跳过或失败 | appcore、coreipc、androidcore、vpn/contract、vpn、store、dnsmapping、netpolicy、packetstack、components、workeripc、routing、proxy、buildtool、e2e 的已运行用例 |
| `desktop-tests.jsonl` | 桌面包 race 通过；356 顶层 / 含子测试 416 通过；8 跳过 | 当前 Linux 宿主可运行的桌面回归；浏览器/截图/资源基线及 Windows 专属跳过仍待验 |
| `kernel-tests.jsonl` | 4 包通过；227 顶层 / 含子测试 328 通过；1 跳过 | underlay、client/atrust、client/atrust/auth、internal/desktop；namespace helper 跳过不算通过 |
| `go-cover.out` | 合并语句覆盖率 56.7%（4,358 / 7,681） | 低于 80% 目标，不能称完整覆盖；设备用例未并入 Go 覆盖率 |
| Worker protogen / 定向 vet | 之前检查通过 | 生成 v7 一致性和所选包静态检查 |
| 桌面交叉构建 | Windows Hub/Worker、Linux Hub 构建通过；Windows 桌面测试编译通过 | 不证明 Windows 上测试运行或系统网络行为 |
| Android 打包与 lint | debug、unsigned release、test APK 构建成功；两种 lint 各 0 error、3 warning、1 hint | 构建与静态分析；不是设备/网关验收 |

lint 三项 warning 为固定依赖的更新提示和首版仅 arm64 的 ABI 范围；hint 为 Compose Long 状态装箱。AndroidX graphics 的原生库未能剥离，构建将原库保留，并未假定它不存在。

Linux fd 测试发送真实 SCM_RIGHTS，覆盖零/多 fd、错误 token/epoch/plan、非 TUN 和取消读；断言接收副本关闭、发送方原始 fd 保留。它不证明 Android TUN 接收成功或 peer 身份/故障矩阵全部通过。

## 之前的设备证据及限制

设备为 NX721J、Android 14 / API 34、arm64、4 KiB 页；不保存序列号。首次安装接口返回 session -1，用户开启 USB 安装并确认后，直接安装主 APK 和 test APK 成功。此前 UTP 的零测试结果不作为运行通过。

`device-tests.txt` 包含 **7 项通过、无跳过**，耗时 6.148 秒：安装后原生收据/探针/Worker EOF；短秘密加密与新 nonce、隔离目录内标记明文扫描；跨 scope 密文与缺失 key 失败且保留数据；严格 JSON；空/仅自身 allowlist；旧 core run 隔离；无 VPN 的真实 core 启动/读取配置快照/停止十轮。目录扫描只覆盖测试 vault，未覆盖整个应用文件、备份、logcat 或全内存。

可选 `AndroidVPNTest` 需要显式 `platformVPN=true` 和系统 VPN 授权，只捕获 `198.51.100.0/24`。早期版本在会话工具输出中记录过十轮真实 TUN 转交/停止通过；当时检查 Service、子进程与系统 VPN 清理，没有直接统计 Service 的 TUN fd。随后加入 `openTUNs` 断言的版本已编译，但最新持久输出 `device-vpn-tests.txt` 为 `INSTRUMENTATION_STATUS_CODE: -4`，原因是已有系统 VPN，因此**当前版本为跳过，新增 fd 断言尚未验收**。输出末尾 `OK (1 test)` 不能覆盖这个跳过事实；早期通过输出没有独立日志保留，不能用来宣称现有完整用例通过。

用户目前仅有 EasyConnect 账号；没有接收密码，没有连接真实网关。aTrust、双会话、资源授权与泄漏抓包均未验收。Android 10、16 KiB、网络/进程恢复、系统撤销、Always-on/lockdown、UI 认证矩阵和升级仍待补。Service 整体死亡或授权撤销后的普通 VPN 不保证继续保护。

## 证据摘要与产物版本

| 本地记录 | SHA-256 |
|---|---|
| `go-tests.jsonl` | `0feea0ea95c308076ebd992438520e60bdfbbb4a96724dddd3fba978f183d1c7` |
| `desktop-tests.jsonl` | `d5addbd05cc914f174b0e8e54df440a0a8ad1c48c6a5d034084de40ee5df6973` |
| `kernel-tests.jsonl` | `10c25199d57e9f5f4cd76daabc9330e2a132971c83d1331a96550a36585ee9ce` |
| `device-tests.txt` | `b9ce45624e777ba3ab97e3b31c7ae83dfec50615bb0d007bb6ff07bb34a93a87` |
| 最新、跳过的 `device-vpn-tests.txt` | `a909140855295166f2e88dbd293a111738e1ab86264e74dabdfd9b2c53f8d73c` |

已有 debug APK 为 45,392,604 字节，SHA-256 `d78f9e9e269311790c9f14baf9356f4246a00a0c96c892bb7a76ef280ad28acd`。收尾时只读核对的 unsigned release 为 34,571,223 字节，SHA-256 `aa6dddb5946221142d65edb1977959d9717b6e4528d1eff3c3c6b747fba6fe12`，与当时 `apk-release-receipt.json` 一致。之前 `package-metrics.json` 采样的 release 为 34,571,143 字节 / `1c45057b…`，属于较早构建，不能套用到当前 APK。两者均为开发产物，不是最终发行摘要；测试 APK 后续重编译也不能证明旧设备运行覆盖了新断言。

## 尚未完成的交付门禁

- 干净检出可获得固定内核；从最终提交重新生成配套 APK/原生收据，远端 CI 实际运行。
- 外部签名配置/验证收据代码的构建与运行、实际测试签名、相同签名升级/格式兼容和回退材料。现有 release 文件仍为旧的未签名候选；新增入口未执行，debug 签名不能替代正式测试包签名管理。
- Android 10 与 16 KiB 环境、当前 TUN 用例 fd 断言、完整进程/故障/恢复/泄漏矩阵，以及整个应用明文与导出检查。
- EasyConnect 实网先行；aTrust、两接入点并发、TCP/支持的 UDP/DNS、认证方式及出口侧证据另列。只有一种账号不能把另一协议记为通过。
- 完整 App + core + Worker 进程树三轮资源曲线、十轮 fd/任务归还、恢复时间和电量趋势。

上述工作保留为后续验收，不因本次暂停测试而勾选完成。回退前显式停止本应用 VPN/恢复意图；保留既有保护和密文格式，不能将降级改成明文或用旧 fd 冒充新接口保护。未安装 unsigned release，也未变更用户已有系统 VPN。
