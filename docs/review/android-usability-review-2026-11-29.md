# Android 易用性与构建审查

日期：2026-11-29。固定比较点：`de974d0ce2a752d5997ba76dd736723a324489d6`。范围：该点后的 Android 易用性实现、工作区修复、Android 原生打包及新增构建脚本。每轮分别检查 Standards 与 Spec，修复后再进入下一轮。

后续补验：用户重新连接手机后的安装、32 项设备用例与新增修复见[真机回归记录](android-device-validation-2026-11-29.md)。本页保留三轮审查结束时的证据与设备限制。

依据：用户的连接/断开、编辑接入点统一凭据、更多菜单设置接管范围、保留已有数据等要求，以及 `docs/plans/android-usability-2026-11-28.md`、W10/W11/W13 设计。局域网分享维持已有专项设计，本轮不新增监听服务。

## 第一轮

### Standards

- P2：设备密钥缺失且旧密文存在时，重新输入密码仍无法保存；移除旧登出入口后，界面没有恢复路径。修复：编辑页提供明确的设备范围失效凭据重置说明与选择，底层再次验证密钥确实缺失或失效后才清理不可解密记录。健康密钥拒绝重置；接入点配置保留。测试通过真实 AES-GCM、AtomicFile 和多 scope 数据，密钥供应边界替换为内存实现；真实 Android Keystore 仍须设备验收。

### Spec

- P1：旧认证错误使“保存并连接”再次进入编辑页。修复：已确认保存的凭据直接继续连接；普通网络错误可直接重试。新增完整首页→编辑→保存成功→连接的本地 UI 回归。

### 同轮排查与验证

- 平台探针故障的直接证据为安装包缺少原生组件及来源收据。Gradle 增加必经完整性校验，运行时校验也覆盖 probe；启动与恢复失败进入安全诊断，以稳定码展示安装组件缺失原因。
- EasyConnect 旧配置没有 `authMode` 时，编辑保存仍保留账号；切换协议时清除旧证书指纹，避免将一个协议的确认沿用到另一个协议。
- 本地 Android 22 项通过，无失败/跳过。Go `internal/vpn`、`scripts/buildtool` 通过。锁定 Go 1.27.4 / JDK 17 下从当前源码构建 debug 与测试 APK 成功，包含完整原生组件。

## 第二轮

### Standards

- P2：失效凭据重置成功，但首次新密码写盘失败后，重复提交会试图重置刚生成的健康密钥。修复为编辑器持有稳定的一次性重置请求 ID，MemoryHost 完成重置后消费该 ID，失败重试只重复写入。新增密钥已生成但首写失败的回归。
- P2：设备脚本只检查 `OK`，把零项执行和锁屏跳过也认作通过。修复为逐项解析 instrumentation 状态，零通过拒绝、跳过明确计数且默认失败。只有显式 `--allow-skips` 才允许部分通过，仍不等于完整验收。

### Spec

- P1：真实 TUN 测试用 MainActivity 承载授权，首页自动启动真实配置的核心，使探针无法启动。改为 debug 专用授权 Activity，不读配置或启动核心。
- P2：跳过误判与 Standards 相同；脚本另补 `--platform-vpn` 显式参数，支持专项调用，不擅自清除原有恢复意图。

### 验证

- 12 项脚本回归通过，包含缺收据/缺任意原生组件/哈希不匹配/重复 ZIP 条目、跳过/零项/ADB 成功但仪器失败、运行中会话保护、清理路径与数据保留。
- 实际 Gradle 原生校验负例：临时移走 probe 被 `Missing native component` 拒绝；放入错误内容被 `Native checksum mismatch` 拒绝；原文件已恢复。
- 共用核心 `androidcore/appcore/coreipc/vpn/netpolicy/routing/buildtool` 的 `go test -race` 全部通过。
- Android 本地测试在第二轮修复后通过；真实 TUN 授权 Activity 另有不启动 Service 的本地回归，最终总数以下一轮汇总为准。

## 第三轮

### Standards

- P2：备份将 `exec-out` 的成功当作远端归档成功，错误文本或截断流会被保存成 `.tar` 后继续测试。改为 `shell -T` 传播远端退出状态，并逐项读取验证 tar 的完整 payload；空/错误/截断备份立即失败，清理临时文件，不继续安装。新增退出失败与假成功内容、截断归档的回归。

### Spec

- P2：恢复成功后仍显示历史首因，后续新失败的诊断也错误记录旧首因。分离 `recoveryFailure` 与 `firstFailure`，前者只显示本次错误且成功清空；后者在开发工具明确标为历史。回归覆盖缺收据→恢复成功→存储损坏，最新诊断记录实际新错误。
- P2：错密引导只处理没有生产调用方的理想认证码，实际核心拒绝认证返回 `action_required`。编辑引导补上实际结果码，首页回归使用真实码并输入修正密码；Go 测试锁定该错误分类，避免只用假数据宣称修好。

### 验证

- 14 项构建/设备自动化脚本测试通过。
- Android 本地新增当前/历史错误分离回归；最终完整测试、lint、包验证和清理结果见下方汇总。
- 三轮均分别完成 Standards 和 Spec 的独立审查；发现项修复后做对应回归。没有以达到轮数代替剩余问题修复。

## 数据与设备边界

前序使用 Gradle `connectedDebugAndroidTest` 时，运行器在清理阶段卸载了目标应用，造成 Android Keystore 原密钥无法随文件备份恢复。已重新安装并从本地备份还原配置和密文；文件一致不能证明密码可解密。需要用户重新输入密码时，必须如实说明。本轮不会用文件还原冒充密钥恢复。

后续设备脚本只使用 `adb install -r -t` 与直接 `am instrument`，不卸载或清除数据；检测到正在运行的 Hub VPN 时拒绝测试。测试前将私有文件备份到仓库外权限受限目录。现有备份 `/tmp/connect-hub-android-pretest-2026-11-29.tar` 保留，不提交。当前 ADB 无设备，本轮没有新增真机通过结论。

## 最终验证与清理

| 检查 | 本轮结果 |
|---|---|
| `./scripts/android.sh test --variant all --development` | 锁定 Go 1.27.4 / JDK 17 / SDK；当前源码生成 debug、unsigned release、测试 APK，均成功 |
| Android 本地测试 XML | 25 / 25，通过；0 失败、0 跳过 |
| `python3 -m unittest discover -s scripts -p test_android.py -v` | 14 / 14，通过 |
| 共用核心竞态检查 | `androidcore/appcore/coreipc/vpn/netpolicy/routing/buildtool` 及子包全部通过 |
| 认证分类回归 | `go test ./internal/vpn -run TestRecoveryFailureCode -count=1` 通过 |
| lint | debug / release 均 0 error；分别 4 / 3 warning。共用三项为锁定依赖更新提示及 arm64 范围，debug 多一项测试授权窗口文案的翻译提示 |
| 原生校验负例 | 缺 probe 与错误 probe 摘要均被实际 Gradle 校验拒绝，原文件已恢复 |
| APK 校验 | 清理前后 `verify --variant all` 均成功；包内 probe/core/worker/收据匹配；debug 签名验证成功，release 明确为 unsigned |
| 清理 | 删除已安装 SDK 对应的约 147 MiB 下载压缩包；脚本清理生成目录，回收 341,817,548 字节（约 326 MiB），保留 APK、报告、原生库和收据 |
| 数据保留 | `.unipi/`、SDK、签名材料、手机与仓库外私有备份均保留；无新增设备操作 |
| 未完成设备项 | ADB 无设备，最新版未覆盖安装；真实 Keystore 重置、TUN 授权窗口、真实登录和目标 HTTP 访问未重新验收；PowerShell 包装入口未在 Windows 运行 |

项目本轮没有配置覆盖率采集，不能据通过用例数量宣称已达 80% 覆盖率。新增测试针对实际失败流程，未替换真实设备兼容性验收。所有 APK 仍为开发/候选构建，`release_approved=false`。

三轮问题统计：Standards 依次为 1 / 2 / 1 项，Spec 为 1 / 2 / 2 项；第二轮“跳过误判”由两轴分别发现，不能加总当作两个独立漏洞。第三轮修复已由原审查者只读确认关闭。局域网分享继续使用 [已有设计](../plans/android-lan-sharing-2026-11-28.md)，优先完成手机真实流程复测后再实现。

## 相关文件

以下路径相对仓库根目录；新增、修改与删除均列出。参考模式来自现有 `scripts/build.{sh,ps1}`、`scripts/buildtool/main.go`、`scripts/package-linux.sh` 的锁定输入、薄包装和产物校验，及现有 `SecretVault` / `MemoryHost` / `CoreController` 的宿主存储与命令边界。

| 文件 | 作用 |
|---|---|
| `.github/workflows/android-core.yml` | 使用统一脚本完成双变体构建、测试与校验 |
| `.gitignore` | 忽略 Python 生成缓存 |
| `android/README.md` | 构建、清理、保留数据的设备测试说明 |
| `android/app/build.gradle.kts` | 原生 bundle 必经校验与 GO 入口 |
| `android/app/src/androidTest/java/io/github/ehzyil/connecthub/core/AndroidBoundaryTest.kt` | 编辑凭据加密/保留语义的设备回归 |
| `android/app/src/androidTest/java/io/github/ehzyil/connecthub/core/AndroidVPNTest.kt` | 专用授权窗口，避免启动配置核心 |
| `android/app/src/androidTest/java/io/github/ehzyil/connecthub/ui/ConnectionFlowUiTest.kt` | 简化菜单、凭据与保存连接流程回归 |
| `android/app/src/debug/AndroidManifest.xml` | 仅 debug 注册测试授权 Activity |
| `android/app/src/debug/java/io/github/ehzyil/connecthub/VpnConsentTestActivity.kt` | 不读取配置、不启动核心的授权窗口 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreController.kt` | 配置保存后更新宿主凭据、异步失败诊断 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreProcess.kt` | 收据缺失分类、运行时 probe 摘要校验 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreStatus.kt` | 当前/历史恢复错误分离、安全诊断 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/core/MemoryHost.kt` | 编辑凭据更新、一次性失效重置请求 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/recovery/RecoveryCoordinator.kt` | 当前恢复失败生命周期 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/security/SecretVault.kt` | 明确恢复失效密钥、保护健康密钥 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/ConnectPage.kt` | 删除，凭据统一进接入点编辑器 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/ConnectionCard.kt` | 连接/断开主操作、更多菜单设置 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/ConnectionPresentation.kt` | 中文错误与可行动提示 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubScreen.kt` | 错密编辑与保存连接续接 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubSettingsPage.kt` | 当前错误展示、历史首因收开发工具 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/PointEditor.kt` | 集中登录信息、证书读取、明确失效恢复 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/vpn/HubVpnService.kt` | 平台探针稳定错误与诊断记录 |
| `android/app/src/test/java/io/github/ehzyil/connecthub/core/CoreStatusTest.kt` | 首因与当前错误、失败诊断回归 |
| `android/app/src/test/java/io/github/ehzyil/connecthub/core/SecretVaultTest.kt` | 多 scope、健康密钥保护、重置后重试与留空语义 |
| `android/app/src/test/java/io/github/ehzyil/connecthub/core/VpnConsentActivityTest.kt` | 授权窗口不启动真实核心 |
| `android/app/src/test/java/io/github/ehzyil/connecthub/ui/HubScreenTest.kt` | 真实错误码→修正密码→保存并连接 |
| `android/app/src/test/java/io/github/ehzyil/connecthub/ui/PointEditorTest.kt` | 证书编辑、账号与高级字段保留 |
| `internal/vpn/recovery_failure.go` | 证书失败使用明确结果码 |
| `internal/vpn/zju_test.go` | 证书和真实认证拒绝分类回归 |
| `scripts/android.py` | 工具链预检、构建/校验、安装/测试和受控清理 |
| `scripts/android.sh` | Bash 薄包装 |
| `scripts/android.ps1` | PowerShell 薄包装与 UTF-8 |
| `scripts/build.sh` | 恢复直接执行权限 |
| `scripts/test_android.py` | 包完整性、数据保护、备份及设备结果回归 |
| `docs/review/android-usability-review-2026-11-29.md` | 三轮独立发现、修复与证据 |

只读分析依据还包括 `packaging/build-inputs.json`、`scripts/buildtool/main_test.go`、`android/app/src/main/AndroidManifest.xml`、`core/ProbeProcess.kt`、`core/CoreWire.kt`、`recovery/RecoveryIntent.kt`、`ui/{Diagnostics,SiteStore,PointPreviews}.kt`、既有 `ui/{SiteStoreTest,PointPreviewsTest}.kt`，以及易用性、W10/W11/W13/W14 与局域网分享设计文档；没有修改这些输入来绕过版本或数据保护约束。
