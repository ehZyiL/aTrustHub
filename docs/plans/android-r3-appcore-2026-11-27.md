# R3 应用服务和配置事务实施记录

日期：2026-11-27。对应 [详细方案 W05](android-core-implementation-2026-11-27.md)。状态：**已实现并编译；自动化回归后置，G1 待验**。

## 配置真源与桌面迁移

[store/store.go](../../internal/store/store.go) 增加进程内配置 revision、成对快照和 Commit：锁内复制、执行修改、Normalize/Validate、原子保存成功后发布；失败不替换内存配置，也不推进 revision。非零 expectedRevision 必须匹配，零仅留给本进程受控修改。旧 Update/Save 保留兼容测试和调用入口，但 Save 不再允许旧快照在较新的提交之后覆盖磁盘。

[appcore/config.go](../../internal/appcore/config.go) 串行执行提交与 Manager 发布，区分 desiredRevision、appliedRevision 与 applying/applied/failed。这里的 applied 表示应用配置已交给运行时；异步登录或代理监听的实际运行结果仍由 Manager 状态报告，不能宣称配置、凭据和网络资源整体原子。revision 在 core 重启后重新编号，IPC 必须同时校验 instanceId。

桌面 [config.go](../../internal/desktop/config.go) 增加 commitConfig：通过应用服务提交和 Apply，再从 Store 重读到 UI 线程副本。后台 reload 同样从 Store 重读，并用 Sync 避免重复 Apply。

以下持久化写点全部迁移到 commitConfig，原先 Update/Save 配对以及保存失败后手工回滚配置的分支已移除：

| 文件 | 写入内容 |
|---|---|
| desktop/settings_actions.go、dashboard_simple.go | 分流、设置、简单模式 |
| desktop/editor_actions.go | 接入点增改删、凭据存储偏好 |
| desktop/appswitch.go | 单个和批量资源应用开关 |
| desktop/routeview.go | 路由策略、DNS 归属、共享出口 |
| desktop/certificate.go | 网关证书信任 |
| desktop/capture_mode.go、globaltun.go | 系统接管和 TUN 启用意图 |
| desktop/auto_capture.go | 自动接管恢复偏好 |
| desktop/localapps.go | 本机项目增改删 |
| desktop/import_relay.go、pairing_view.go | 分享导入、设备配对和确认 |

[store/relay_share.go](../../internal/store/relay_share.go) 和 [store/relay_known.go](../../internal/store/relay_known.go) 的分享设置/历史初始化标记也改为原子 Commit，后台装配仍留在 desktop。auto_capture 的 mutateConfig 仅保留无 Store 场景及保存失败时立即禁用本次恢复的运行意图；它不再悄悄改 Store，也不能被其他配置提交写回。

凭据写入与配置不构成跨存储事务：原来编辑器先保存凭据的语义保留，分享导入仍负责在配置提交失败时撤回它刚创建的秘密。完整设备密文事务属于 W10。

## 应用核心与认证

- [appcore/credentials.go](../../internal/appcore/credentials.go)：共享密码、Auto、WeCom、SSO、TOTP 与交互码策略；认证通过 AuthenticationHost 回调，不读 stdin。凭据宿主接口带 context；未找到与锁定/损坏等其他错误分开。EasyConnect 不读取不适用的持久 TOTP。
- [desktop/credentials.go](../../internal/desktop/credentials.go)：仅保留浏览器、企业微信桥与本地钥匙串错误提示，策略调用 appcore。原 codeChallenge 包装保留给已有桌面测试。
- [appcore/service.go](../../internal/appcore/service.go)：构造无 goroutine，显式 Start 创建唯一 Manager，配置与接入点命令串行，Close 终结实例并等待 Manager 工作完成。读取或重订阅快照不会连接。
- [appcore/snapshot.go](../../internal/appcore/snapshot.go)：只读服务/配置/接入点状态、会话代次、资源版本和代理运行状态；不复制 cookie、密码、TOTP、原始认证错误或完整资源列表。待办认证与资源分页在 W06 连接 IPC 宿主时接入。
- [vpn/manager.go](../../internal/vpn/manager.go)：新增 DeferredStart、context 凭据回调、幂等 Start 和 Wait；登录上下文在凭据读取前注册，Disconnect/Close 可取消宿主等待。监视循环、连接、重连计时、在线探测与内存整理登记等待组；桌面旧构造仍保持原监视行为。

Manager.Close 仍包含已有同步会话关闭调用，各协议须遵守自身关闭预算；Wait 超时不会被 Service 报告为已释放。异常宿主不响应取消、Worker 强杀及进程退出的实证留在 W06/W07 和集中测试。

## 当前验证与待测

Linux store/appcore/desktop、Android arm64 appcore/androidcore 编译通过；Windows 桌面入口交叉构建作为本轮检查。尚未运行自动化回归，也未连接设备或网关。

集中测试应覆盖：磁盘失败保持旧配置/revision、并发旧 revision、外部快照不共享内存、runtime Apply 失败状态、所有桌面写点保存失败、分享凭据回撤、UI 后台 reload、替代凭据/认证宿主、取消时序、重复 Start/Close、等待真实连接退出及现有 desktop/store/vpn 回归。不得将本记录视作 G1 已通过。
