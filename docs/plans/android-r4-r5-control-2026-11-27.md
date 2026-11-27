# R4/R5 与 coreipc 控制入口实施记录

日期：2026-11-27。对应 [W06](android-core-implementation-2026-11-27.md)。状态：**真实入口及控制协议已编译；Android 宿主接线、回归和设备门禁待验**。

## 实现文件与边界

- `internal/coreipc/{protocol,queue,connection}.go`：独立 v1 单行 JSON，64 KiB 含换行上限，拒绝不完整末行、未知字段/主版本、错误 instance/run/单调 sequence、重复在途 requestId 和错误响应 scope。单 reader 直接派送宿主响应，单 writer 写 stdout；普通命令不在 reader 执行。
- `internal/coreipc/{object,objects}.go`：32 KiB 原始块、64 块/2 MiB 对象、长度和 SHA256 校验；对象登记最多 2 个，30 秒后失效，显式 release；配置和资源不静默截断。
- `internal/androidcore/host_store.go`：宿主 secret.get、session.load/begin/commit/delete 和 object.read/put/release 适配。会话 scope 包含规范化端点身份；宿主存储不会回落为明文文件。宿主停止可取消尚未结束的存储请求。
- `internal/appcore/authentication.go`：认证等待最多 8 项、图片单项 512 KiB/合计 1 MiB，答案只接受一次，绑定 point/attempt/generation，默认 3 分钟或更短登录上下文。普通快照只有待办摘要，auth.get 才返回私有详情或图片对象。
- `internal/appcore/{service,snapshot}.go`：接入认证待办及带 revision/generation 的会话命令。UI 重接读状态不会发起登录。
- `internal/vpn/manager.go`：ConnectAt/DisconnectAt/LogoutAt 在代次校验后执行；Logout 在删除期间阻止该端点重连，旧 UI 不能停止新会话，失败删除返回错误。
- `internal/vpn/worker_preflight.go`：登录前校验明确 Worker 路径、构建收据 SHA256、无需凭据的 Worker v7 能力及退出。`third_party/zju-connect/internal/desktop/run.go` 增加可选 capabilities_probe，不改变已有 v7 消息结构；内核固定提交更新为 `ad9e76b9f8088b11e763e2bbdf192f5446cec9f0`。
- `internal/androidcore/{control,resources}.go`：装配唯一应用 Service；4 个受限命令执行槽，core.stop 使用独立调度路径；接入配置提交、认证、资源分页与停止。资源页绑定当前配置 revision、会话 generation 和资源 version。错误只输出固定 code，原始协议诊断不进入 IPC。
- `cmd/app-core/main.go`：实际移动应用入口。stdio 为私有 IPC；原第三方 stdout/stderr 和标准日志全部丢弃。Android 仅接受同 nativeLibraryDir 内的固定 Worker 文件，不查 PATH 或环境覆盖。
- `scripts/buildtool/{android,main}.go`：android-core profile 构建 app-core、平台探针和 Worker，记录每个产物摘要。对每个真实入口执行 Android go list -deps -json，记录实际选择的 GoFiles，拒绝 MyGo/purego、桌面系统接管、localapps/cleanup/relay 服务实现以及内核 stack/tun；轻量 contract 精确放行。
- `.github/workflows/android-core.yml`：真实入口交叉编译和依赖审计工作流，仅生成构建证据，不发布 APK。远端尚未运行；内核提交也尚未推送。

## 当前 v1 握手与命令

核心先 hello 公布 instanceId、宿主 CLI runId、coreipc v1、Worker v7/摘要以及精确能力。宿主用 hello request 确认 Worker 版本/摘要后才能调用命令。CLI 只接受非秘密的宿主目录、runId、Worker 路径/摘要、物理 DNS、networkEpoch 和 UID 排除声明。

已经接线：`snapshot.get`、`config.get/update`、`point.connect/disconnect/logout`、`auth.get/answer/cancel`、`resources.page`、`object.begin/put/read/release`、`core.stop`。配置编辑使用已完成上传的对象；expectedRevision 必须非零并与消息 configRevision 一致。连接返回 accepted，结果通过快照读取；断开和登出在同步关闭/清理返回后才报告 completed。

本次精确能力是 **state_poll**：UI 通过完整快照恢复待办和状态。增量订阅、cursor 重放、日志流还没有实现，不以空实现宣称有这些能力。`vpn.prepare/commit/abort` 和 `network.changed` 同样尚未接线，不在 hello 中公布。冻结的网络策略变化时必须停止并重建此实例，后续由 W11 协调恢复。

每方向控制队列最多 32 条/256 KiB，宿主 RPC 最多 32 项，普通并发命令最多 4 项；执行槽满返回 busy，关键输出队列无法接收则关闭通道并取消任务。重复/迟到宿主响应只在有限 128 项关联窗口处理，超出窗口拒绝，不能无限保留 ID。停止回复等待唯一 writer 实际写完才退出。

全新移动目录显式关闭桌面监听、自动登录/重连和系统接管。此阶段拒绝桌面 localapps/relay/TUN 意图以及明文代理密码配置；不会把旧桌面配置自动当成可用移动配置。宿主凭据和会话存储必须显式提供。W10 加入密文和 W11 完成恢复前，不放开自动恢复。

## 构建证据与未验项

本机 `android-core` 统一构建完成，输出在 `build/android/core/`：

- `jniLibs/arm64-v8a/libapp_core.so`
- `jniLibs/arm64-v8a/libandroid_probe.so`
- `jniLibs/arm64-v8a/libconnect_hub_worker.so`
- `build-manifest.json`、`android-dependencies.json`

Linux 应用核心/桌面包、Android arm64 真实 app-core 和 Worker、Windows 桌面入口交叉构建通过。自动化协议/应用/桌面回归按用户要求后置。

仍须测试：双向 RPC 与阻塞宿主、缺失/错误 Worker 收据、未知版本/超限/截断/重复/错代次、所有存储错误、并发配置/登出/认证取消、对象完整性/过期/限额、停止结果交付、stdin EOF 与父进程强杀后的 Worker 回收、Android native exec/UID 排除。当前仅使用 Worker stdin EOF 作为正常父退出清理机制，尚无父强杀回收实证。

Stop 目前关闭活动会话，尚未增加关闭前刷新全部会话材料的统一预算；认证初次保存和 Disconnect 保存已走宿主。完整关停保存、状态订阅/日志、平台异常矩阵和网络/TUN 协调仍须后续补齐，因此不能据编译声称 G1/G2 或可发布 VPN 已通过。
