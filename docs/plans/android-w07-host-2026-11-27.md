# W07：Android 核心宿主和最小调试页

日期：2026-11-27。分支：`feature/android-support`。本记录描述已接线的宿主实现，不能作为 G0/G2 真机或双网关验收通过的证据。按用户要求，自动化回归和设备测试留到集中测试阶段；本阶段执行编译、打包和静态检查。

## 关联文件

- `android/app/src/main/java/io/github/ehzyil/connecthub/core/CoreWire.kt`：严格 JSON、版本/身份/序列校验、对象描述符。
- `core/CoreProcess.kt`：安装目录产物和收据校验、独立 reader/writer、宿主请求、进程退出与回收。
- `core/MemoryHost.kt`：作用域隔离的凭据和会话内存存储、分块对象、删除代次。
- `core/CoreController.kt`、`core/CoreStatus.kt`：Service 命令入口、轮询快照、Activity 可重接的只读状态。
- `network/UnderlayMonitor.kt`：应用默认物理网络、IPv4 DNS、网络代次和失效检测。
- `vpn/HubVpnService.kt`：唯一资源所有者、原始 TUN、核心及探针入口、显式停止和撤销。
- `ui/CoreDebugScreen.kt`、`MainActivity.kt`：接入点创建、配置提交、并行会话操作和认证调试界面。
- `android/app/build.gradle.kts`、`AndroidManifest.xml`：真实 android-core profile、三个原生产物及调试 APK。
- `internal/coreipc/{protocol,connection,object,objects}.go`、`internal/androidcore/{control,host_store}.go`：既有协议和宿主调用的对照依据，未改变 Worker v7。
- `internal/appcore/{snapshot,authentication,config,service}.go`、`internal/model/model.go`、`internal/vpn/{session_state,captured}.go`：配置、状态、认证作用域与会话生命周期依据。

## 已实现

1. Gradle 改用 `android-core` profile；APK 同时包含 app-core、Worker 和 A0 探针。保留 `probeReceipt` 兼容任务名，收据阶段改为 `android-core-debug`，原生产物位于 `build/android/core/`。启动实际核心前，宿主核验 APK asset 中的 schema/target、安装目录、可执行性、文件大小及两个实际文件的 SHA-256。Go 再独立检查 Worker hash 和无凭据 v7 能力握手。
2. Kotlin coreipc 对照 Go v1：64 KiB 单行、严格 UTF-8、合法 JSON、重复键/过深嵌套/未知 envelope 字段拒绝；实例/run/逐方向 sequence 检查；响应关联 operation、point、attempt、generation。最多 32 个在途请求、32 条/256 KiB 输出和宿主任务预算；超限使通道失败。宿主处理使用独立有界线程池，reader 不等待 UI 或宿主调用。
3. 每个对象最多 2 MiB、64 块，每块 32 KiB；对象 SHA-256、总长度、块序号、单调 30 秒期限校验。宿主最多两个活跃传输；读写结束显式 release。已过期对象不可继续使用，下一次操作清除其存储；Service 退出全部清除。
4. Service 显式内存存储：最多 64 个有效配置作用域、凭据总计 1 MiB、单项 16 KiB、会话记录总计 16 MiB。接入点身份包含 ID/协议/规范化服务器/端口/账号/认证域。修改身份清除旧凭据、会话和传输；session.delete 废止旧传输代次，晚到 commit 不得复活已删除会话。记录分 auth/resource，均须是有界合法 JSON。没有明文会话文件过渡实现。
5. 先建立仅捕获 `198.51.100.0/24` 的测试 TUN 并排除自身包，再向 Go 声明 UIDExcluded。使用 `registerDefaultNetworkCallback` 提供的 capabilities/link properties，不在回调中用同步查询补齐状态。要求默认网络为非 VPN、物理 IPv4 和 IPv4 DNS；Private DNS 当前明确拒绝。默认网络、DNS、IPv4 地址、路由、接口名或可用性变化后终止旧核心，要求用户显式停止并重启；自动重建在 W11 完成。
6. Activity 仅订阅 Service 持有的状态，不自动创建核心或发起连接。界面支持新增 aTrust/EasyConnect 密码接入点、提交非秘密配置、内存密码/TOTP、连接/断开/登出、认证待办/验证码图片/外部认证页面和结果输入。修改命令带当前配置 revision 和会话 generation；旧命令由 Go 拒绝。图片解码限制尺寸，不记录 URL、答案、密码、cookie 或第三方原始日志。
7. 单 core 进程槽直到确认退出才释放，旧实例的回收不会释放新实例的槽。正常停止发出 core.stop 并有界等待；超时强制终止并尝试回收。core 独立失败或物理网络失效保留 Service 原始测试 TUN，状态明确说明**只保护测试网段**。显式停止、revoke 和 Service 退出关闭原始 fd 并清空宿主内存。

## 构建与检查

使用版本锁中的 Go 1.27.4、JDK 17、SDK 36、Gradle 8.13、AGP 8.13.2、Kotlin 2.2.21。开发命令：

```bash
./android/gradlew -p android :app:probeReceipt :app:lintDebug -PdevelopmentNative=true
```

实际执行时显式设置本地固定工具链的 JAVA_HOME、ANDROID_HOME、GO 和 PATH，原始输出和收据留在忽略的构建目录。开发收据记录脏树；提交后重新执行不带 development 标志的构建，才产生该提交的干净来源收据。`git diff --check` 用于空白错误检查。

## 待验与后续工作

- 本次宿主代码编译、APK 组装与 lintDebug 成功。lint 中的版本更新建议不修改固定输入；arm64-only、备份规则和正式图标建议在 W10/W13 处理，不能视作发布就绪。尚未执行宿主协议故障注入、内存存储并发/删除、UI 重建、双网关认证、真实网络切换和设备测试。
- 当前没有连接的 Android 设备；exec、UID 排除、FGS、16 KiB 页、fd 异常矩阵及子进程硬杀后的 Worker 回收仍需实际证据，G0/G1/G2 保持待验。单 core 槽是宿主内的一致性约束，不等于操作系统进程树测试通过。
- 调试页轮询快照；订阅/cursor 重放、完整日志和产品页面尚未完成。外部登录为打开浏览器和手动粘贴结果入口，完整协议/SSO/企业微信验收归 W12。
- 当前没有业务 TUN 计划、数据面、DNS 映射或应用选择。W08/W09 接入这些能力后才能将测试接口替换为资源捕获接口。现阶段没有保护任何真实业务网段的承诺。
- 15 秒统一关停预算下的会话刷新、加密保存、网络自动恢复和 Always-on 分别在后续阶段继续；内存数据随 Service/应用进程结束丢失。
- 内核所需提交仍为本地 fork 提交，未推送；远端干净构建的可获取性须在另行授权发布后验证。
