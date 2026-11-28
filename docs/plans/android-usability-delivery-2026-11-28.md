# Android 易用性实现与交付记录

日期：2026-11-28。分支：`feature/android-support`。本轮源码、测试和设计清单；构建产物与设备输出不入库。

实现提交：`fb70ab3`（自动入口、日常使用与页面状态崩溃修复）。已安装 APK 在提交前的 development 工作树构建；此提交不将其转换为干净来源或发布候选。

## 关联文件

- 修改：`android/README.md`。
- 修改：`android/app/build.gradle.kts`。
- 修改：`android/app/src/androidTest/java/io/github/ehzyil/connecthub/core/AndroidBoundaryTest.kt`。
- 修改：`android/app/src/main/AndroidManifest.xml`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/MainActivity.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreController.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreStatus.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/core/MemoryHost.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/recovery/RecoveryCoordinator.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/recovery/RecoveryIntent.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/ApplicationPicker.kt`。
- 删除：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/CoreDebugScreen.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/Diagnostics.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/PointEditor.kt`。
- 修改：`android/app/src/main/java/io/github/ehzyil/connecthub/vpn/HubVpnService.kt`。
- 修改：`docs/README.md`。
- 修改：`docs/plans/android-w12-ui-2026-11-27.md`。
- 修改：`docs/plans/android-w13-delivery-2026-11-28.md`。
- 修改：`internal/androidcore/control.go`。
- 修改：`internal/androidcore/control_test.go`。
- 修改：`internal/androidcore/resources.go`。
- 修改：`internal/androidcore/tun_controller.go`。
- 修改：`internal/androidcore/tun_plan.go`。
- 修改：`packaging/build-inputs.json`。
- 新增：`android/app/src/androidTest/java/io/github/ehzyil/connecthub/ui/AuthenticationUiTest.kt`。
- 新增：`android/app/src/androidTest/java/io/github/ehzyil/connecthub/ui/ConnectionFlowUiTest.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/AuthenticationPrompt.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/CapturePage.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/ConnectPage.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/ConnectionCard.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/ConnectionPresentation.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubScreen.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubSettingsPage.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubTheme.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/PointPreviews.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/ResourceRulesPage.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/ServicesPage.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/SiteStore.kt`。
- 新增：`android/app/src/main/java/io/github/ehzyil/connecthub/ui/WebsiteLauncher.kt`。
- 新增：`android/app/src/main/res/drawable/ic_vpn_status.xml`。
- 新增：`android/app/src/test/java/io/github/ehzyil/connecthub/ui/PointEditorTest.kt`。
- 新增：`android/app/src/test/java/io/github/ehzyil/connecthub/ui/PointPreviewsTest.kt`。
- 新增：`android/app/src/test/java/io/github/ehzyil/connecthub/ui/SiteStoreTest.kt`。
- 新增：`docs/plans/android-lan-sharing-2026-11-28.md`。
- 新增：`docs/plans/android-usability-2026-11-28.md`。
- 新增：`internal/androidcore/inspection.go`。
- 新增：`internal/androidcore/service_probe.go`。
- 新增：`internal/androidcore/usability_test.go`。
- 新增：`docs/plans/android-usability-delivery-2026-11-28.md`（本记录）。

只读对照与集成依据：

- `internal/desktop/dashboard_simple.go`。
- `internal/desktop/capture_chip.go`。
- `internal/desktop/capture_mode.go`。
- `internal/desktop/editor_view.go`。
- `internal/desktop/editor_actions.go`。
- `internal/desktop/credentials.go`。
- `internal/desktop/apps_view.go`。
- `internal/desktop/appswitch.go`。
- `internal/desktop/auto_capture_view.go`。
- `internal/desktop/settings_view.go`。
- `internal/desktop/lanshare.go`。
- `internal/desktop/lanshare_view.go`。
- `internal/desktop/relay_assembly.go`。
- `internal/relay/contract/controller.go`。
- `internal/relay/contract/interfaces.go`。
- `internal/relay/contract/pairing.go`。
- `internal/relay/controller.go`。
- `internal/relay/process/process.go`。
- `internal/relay/process/streams.go`。
- `internal/relay/process/pairing.go`。
- `internal/relay/adapter/source.go`。
- `internal/vpn/relay_share.go`。
- `internal/vpn/localdial.go`。
- `internal/store/store.go`。
- `internal/store/relay_share.go`。
- `internal/store/relay_devices.go`。
- `android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreProcess.kt`。
- `android/app/src/main/java/io/github/ehzyil/connecthub/network/UnderlayMonitor.kt`。
- `scripts/buildtool/android.go`。
- `docs/plans/p5-relay-process-2026-11-27.md`。
- `docs/plans/lan-invitation-pairing-2026-11-27.md`。

## 实现结果

对照 Windows 的连接、接管、服务入口和恢复逻辑，交付连接 / 内网服务 / 设置三页、全屏渐进表单、连续连接与自动验证码、实际范围反馈、网站收藏、完整分页服务搜索、浏览器范围确认、通知动作及恢复倒计时。

根据最新反馈，进入应用自动请求 Service 初始化，并在等待核心时只读展示已有接入点；确认没有接入点后才引导添加。已有 Service 直接复用，重建不重复启动，手动停止不触发状态驱动的自动重启。秘密、配置写入和授权继续由现有宿主/Manager 持有。

## 关键决定

1. 延续桌面单卡连接与网站入口的流程，Android 系统 VPN 权限由 Service / Activity 协作处理。
2. 接管意图、编辑草稿和真正生效范围分别展示；不把网关登录或命令接受当作接管成功。
3. 手动 TCP 检查复用 Manager 的严格 Source，拒绝公网直连和未知授权；不等同浏览器访问验收。
4. 局域网分享只交付设计，沿用现有 relay 子进程与 v2 配对，主机、接收端和热点能力分阶段推进。
5. 页面状态保存放在整个当前页面外层，服务与设置列表项使用固定 key；动态加载/错误行不能重复注册同一页面状态。

## 页面崩溃修复

用户报告“应用屡次停止运行”后，系统 DropBox 记录到 `IllegalArgumentException: Key Services was used multiple times` 及对应的 `Settings` 异常。新增设备回归用例在服务页搜索后插入/移除加载条和错误行、切换设置页，再验证搜索内容，修复前复现相同异常。

根因是页面 `SaveableStateProvider` 位于没有固定 key 的 lazy item 内；前方动态行改变位置时，新旧 item composition 同时持有同一个页面状态 key。现在将 provider 移至整个页面列表外层，并固定服务/设置 item 的 key。相同用例修复后通过（3.235 秒），随后完整设备回归通过；旧 25 项通过未覆盖此组合，不能作为该崩溃不存在的证据。

## 验证

- 最终 debug / unsigned release / test APK、两种 lint、debug/release 收据任务通过，已安装到 Android 14 / arm64。
- Kotlin 本地 12 / 12 通过，无跳过；修复后设备 26 / 26 通过，无跳过，28.949 秒，含自动入口、重建、认证、滚动/搜索保持及动态加载/错误行回归，以原字体 1.0 执行。旧 25 项曾以字体 1.3 执行。
- 最终安装后直接进入已有接入点；实际应用三轮切页/后台返回及服务/设置横屏检查通过，系统 exit-info 没有新增应用崩溃。自动检查只输出控件断言和计数，不保存真实配置或界面树。
- 真实 TUN 用例 1 / 1 通过，内部十轮交接，含 fd、进程和上行断言；之后仅改 UI/预览和状态注释。
- 六个 Go 包 race、严格 Source 调整后的 androidcore 复测以及 buildtool 测试通过。
- lint 各 0 error / 3 warning / 0 hint；git diff --check 通过。
- 没有重新计算本轮覆盖率；W13 历史 Go 覆盖率 56.7%，不能声称达到 80%。

证据路径与 SHA-256 见 [W13 本轮补记](android-w13-delivery-2026-11-28.md)，功能与边界见 [易用性方案](android-usability-2026-11-28.md)。

## 未完成与后续

真实验证码已显示，本轮无人操作期间没有代填，没有重新完成业务地址访问；此前 HTTP 403 来源未定位。aTrust、双网关、Android 10 / 16 KiB、完整恢复/撤销/泄漏/升级与电量矩阵尚未验收。外部私钥签名与远端 CI 未执行。

设备已重连，自动入口和横屏检查已补齐。字体恢复为 1.0、自动旋转 0、旋转方向 0、USB 亮屏 0，已逐项读取确认；本轮临时 USB 亮屏也已恢复。无残留 ADB forward，临时 UI dump 已清理。真实 TUN 测试前的恢复意图已经原样还原。

局域网分享仅完成 [分阶段设计](android-lan-sharing-2026-11-28.md)，建议先 L0–L2：手机分享给 Windows，手工邀请、批准、撤销与停止闭环。

本轮不包含 `scripts/build.sh` 的已有模式变化、`.unipi/` 和 `cmdline-tools.zip`；不推送、不发布。
