# Android 真机回归记录

日期：2026-11-29。设备：NX721J / Android 14 / arm64。对应前序[三轮审查](android-usability-review-2026-11-29.md)，本轮按用户重新连接 ADB 后的授权，覆盖安装并运行实际设备测试。

## 设备与数据

- 使用 `adb install -r -t` 和直接 instrumentation；没有卸载或清除应用数据。
- 每次安装前使用构建脚本备份并验证私有 tar，备份位于仓库外权限受限目录；不提交配置、账号、密码、密文和认证图片。
- 最终覆盖安装后逐字节比较接入点配置与加密存储，共 4 个文件与本轮安装前备份一致。启动首页自动展示原有 1 个接入点。
- 手机原 USB 亮屏设置为 `0`，测试时临时设为 `3`；收尾已恢复 `0` 并读回确认。字体未调整。
- 本轮文件一致性只证明覆盖安装没有改动这些文件；前序卸载造成的历史密钥失效不能据此声称已恢复。

## 发现与修复

### 真机结果统计

Android instrumentation 默认精简输出没有逐项 `INSTRUMENTATION_STATUS_CODE`。旧脚本虽然要求检查这些状态，却未指定原始输出，正常用例也可能被判为零通过。

修复为显式传入 `am instrument -w -r`。新增回归先验证旧命令缺少 `-r` 而失败，再修改实现通过。真机最终输出逐项计数，不将 `OK` 或跳过当作完整通过。

### 网关认证反馈

用户现场诊断显示 `auth.get → accepted`、`auth.answer → accepted`、随后 `point.connect → action_required`；证书读取和接入点保存也有成功记录。提交验证码后的实际拒绝原因尚不能仅从这个通用码确定。

Worker 已将上游 XML 和认证材料过滤为固定消息，其中认证拒绝包含最多 8 位网关错误码；此前该结果在恢复分类时被降为通用 `action_required`。

本轮只识别 Worker 自己生成的完整、定长约束消息，输出 `gateway_auth_rejected_<数字>`。任意上游文字、额外后缀、非数字或超长数字仍回到通用结果；不把原始 XML 或协议日志传给 Android。

界面显示具体网关返回码，并提示检查账号、密码或验证码；已识别的认证拒绝不会同时显示证书修复建议。再次连接进入原有接入点编辑器，保存后沿用已确认凭据的连接流程。证书错误与未知错误的原有证书检查入口保留。

回归使用真实 Worker 管道：模拟 Worker 等待验证码后发出与生产相同的脱敏拒绝消息，验证核心结果码；Android 本地与设备测试分别验证编辑引导和错误提示。

### 列表切换观察

首轮 30 项中有 1 项“长列表切到设置后返回保持位置”失败。单独复测和后续两轮整套设备测试均通过，本轮没有凭此修改页面滚动实现。另加本地回归，先确认末项确实可见，再切页返回确认仍可见。单独重测时还遇到一次手机锁屏，记录为环境失败，没有计为通过。

## 最终自动化结果

| 检查 | 结果 |
|---|---|
| Android 本地测试 | 27 / 27，通过；0 失败、0 跳过 |
| 构建/设备脚本测试 | 15 / 15，通过 |
| `go test -race ./internal/vpn ./internal/androidcore ./internal/appcore -count=1` | 全部通过 |
| debug 构建、测试 APK 与 lint | 成功；lint 0 error / 4 warning |
| 基础真机回归 | 31 / 31，通过；0 跳过 |
| 最终 APK 真实 TUN 专项 | 1 / 1，通过；0 跳过；用例内部执行 10 轮启停 |
| 探针/核心/Worker | 设备验证包内收据、真实执行探针、Worker EOF，以及核心 10 轮轮询/停止 |
| TUN 生命周期 | 每轮检查真实接口传递、原生子进程、TUN fd、Service 与系统 VPN 回收 |
| 安装来源 | 设备 base APK 的 SHA-256 与本地已校验 debug APK 一致 |
| 当前应用进程 | 检查时 crash buffer 无 `FATAL EXCEPTION` |

合计 32 项设备用例通过；核心和 TUN 用例内部的十轮循环不额外算作十个用例。上述结果不代替实际网关登录、全部/仅选择应用访问内网地址的验收。未采集覆盖率，不报告 80% 覆盖率。本轮只构建并安装 debug，release 仍是前一轮候选。

复现命令（先设置锁定的 Go、JDK 17 与 Android SDK）：

```bash
python3 -m unittest discover -s scripts -p test_android.py -v
python3 scripts/android.py device-test --development --serial <设备序号>
```

真实 TUN 专项由 `scripts/android.py` 的 `instrument(..., platform_vpn=True)` 对已经覆盖安装的测试包直接运行，不重建、不卸载；仅在没有现有会话、恢复意图和其他系统 VPN 时执行。

## 实网验收状态

最终构建已打开实际首页并自动载入原有接入点。点击连接后显示真实网关的图片验证码，未再出现平台探针或启动组件错误。用户在手机提交验证码后，首页显示“内网接管已启用”和“断开连接”，确认 EasyConnect 本次实际登录成功。

| 检查 | 实际结果 |
|---|---|
| 全部应用 | 当前范围为 `all`，浏览器收到目标主文档 HTTP 403；禁用缓存，未使用磁盘缓存或 Service Worker |
| 仅选择的应用 | 通过应用界面选择 Chrome，范围保存为 `include` 且只有 `com.android.chrome`；页面显示“实际范围：仅选择的应用 · 1 个包”和“接管设置已生效” |
| 只选范围下的 HTTP | 初次观察到 200 与 403 两个文档响应；随后按主框架和本次导航的 loader 匹配，确认本次目标根路径主文档为 HTTP 403，不能仅凭混合响应中的 200 认定页面通过 |
| 系统 VPN | Android `dumpsys connectivity` 确认 VPN 的 Owner UID 为 Connect Hub，有真实 TUN 接口；恢复全部范围后，系统 UID 范围覆盖 Chrome，VPN 前缀覆盖目标 IP |
| 原范围恢复 | 测试前单独保存应用范围；收尾读回与原范围逐字段相同，为 `all`、空包列表 |

目标为用户提供的 `http://192.168.61.38:8080/`。请求由手机 Chrome 发出，使用该浏览器的 DevTools 网络事件读取状态；没有用电脑或 ADB shell 的 HTTP 直连替代应用接管验证。只检查本目标页面的状态与缓存标志，没有保存响应正文、认证头或其他浏览器标签内容。

本轮确认真实网关登录、两种接管范围生效，以及目标返回 HTTP 响应。**目标页面访问验收仍未通过**：实际主文档返回 403，其具体原因尚未确定，不能据此认定是账号权限、网站自身限制或网关策略中的哪一种。没有更改服务器配置或进行连续登录重试。

收尾保留当前网关连接，恢复原接管范围和 USB 亮屏设置，删除手机临时 UI dump，并移除本轮 Chrome 调试端口转发。最终检查时应用进程存在，crash buffer 无 `FATAL EXCEPTION`。

## 相关文件

| 文件 | 本轮用途 |
|---|---|
| `scripts/android.py` | 修复 instrumentation 原始输出参数；用于备份、构建、覆盖安装和设备测试 |
| `scripts/test_android.py` | 新增原始输出参数回归 |
| `internal/vpn/recovery_failure.go` | 保留已脱敏且有界的网关认证错误码 |
| `internal/vpn/easyconnect_test.go` | 真实子进程验证码→认证拒绝分类回归 |
| `internal/vpn/zju_test.go` | 数字界限与未知消息保护回归 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/ConnectionPresentation.kt` | 认证错误码中文提示与凭据处理判定 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/ConnectionCard.kt` | 区分认证拒绝与证书建议 |
| `android/app/src/main/java/io/github/ehzyil/connecthub/ui/HubScreen.kt` | 网关认证拒绝进入编辑器 |
| `android/app/src/test/java/io/github/ehzyil/connecthub/ui/HubScreenTest.kt` | 编辑引导与列表切换本地回归 |
| `android/app/src/androidTest/java/io/github/ehzyil/connecthub/ui/ConnectionFlowUiTest.kt` | 认证拒绝提示设备回归 |
| `docs/review/android-device-validation-2026-11-29.md` | 本次真机证据、限制与文件清单 |
| `android/README.md` | 补充本轮真机结果与实网边界 |
| `docs/review/android-usability-review-2026-11-29.md` | 链接后续补验，保留初次审查时的事实 |

只读分析和参照：`AndroidBoundaryTest.kt`、`AndroidVPNTest.kt`、`AuthenticationUiTest.kt`、`PointEditorTest.kt`、`PointEditor.kt`、`PointPreviews.kt`、`AuthenticationPrompt.kt`、`HubSettingsPage.kt`、`Diagnostics.kt`、`CoreStatus.kt`、`CoreController.kt`、`CoreProcess.kt`、`MemoryHost.kt`、`RecoveryIntent.kt`、`MainActivity.kt`、`HubVpnService.kt`、`ConnectionCard.kt`、`ConnectionPresentation.kt`、`HubScreen.kt`、`CapturePage.kt`、`ApplicationPicker.kt`、`ServicesPage.kt`、`WebsiteLauncher.kt`、`AndroidManifest.xml`；`internal/vpn/{easyconnect,zju_login}.go`、`internal/store/store.go`；Worker 的 `client/easyconnect/request.go` 与 `internal/desktop/run.go`（未修改子模块）；`android/README.md`、前序审查、易用性与局域网分享设计文档；已有测试 XML、lint 与构建收据。
