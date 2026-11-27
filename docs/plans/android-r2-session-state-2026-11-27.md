# R2 会话存储边界实施记录

日期：2026-11-27。对应 [详细方案 W04](android-core-implementation-2026-11-27.md)。状态：**接口及调用点已迁移；回归与设备测试后置，G1 尚未通过**。

## 关联文件与实现

- [contract/session_state.go](../../internal/vpn/contract/session_state.go)：SessionKey、auth/resource 用途、2 MiB 单记录上限和 notFound/locked/corrupt/scope/notPersisted/stale 错误。
- [session_state.go](../../internal/vpn/session_state.go)：SessionStates 协调器按接入点串行化存储操作；连接期捕获的 lease 带存储 epoch，Delete 废止旧 epoch 后删除底层数据。等待宿主不持 Manager 全局锁。
- [session_memory.go](../../internal/vpn/session_memory.go)：显式内存适配，供早期移动宿主使用，不落盘。
- [vpn/zju.go](../../internal/vpn/zju.go)：会话和资源恢复/保存改经注入存储，非 notFound 的加载错误不被吞掉。
- [manager_session_state.go](../../internal/vpn/manager_session_state.go)、[manager.go](../../internal/vpn/manager.go)：外部会话导入、保存会话探测、断开、批量保存、登出和端点 scope 变更统一使用存储；读取完成前后校验 Manager 代次，配置删除/身份变化废止旧保存。
- [desktop/app.go](../../internal/desktop/app.go)：Manager 与协议连接器共享同一个 SessionStates；旧构造及 SetDataDir/PersistSessions(dir) 保留兼容入口，显式注入不被 dir 覆盖。

桌面文件继续为 `atrust/<id>.json` 与 `<id>.resource.json`，增加 `<id>.scope.json` 约束后续读写的规范化端点身份；旧文件没有 scope 元数据时保留桌面兼容读取，不据此宣称旧会话来源已验证。写入使用 0600 临时文件、Sync 和 rename。Android 显式拒绝文件适配，宿主密文实现在 A3 接入。

断开保留恢复材料，登出删除；即使一个旧 Save 在登出前已经开始，Delete 会排在它之后，旧 lease 后续再次保存则返回 stale。底层删除失败会明确记录，并阻止该协调器继续读取或写入这一接入点，直到重试删除成功；文件删除失败时保留 scope sidecar。背后存储必须遵守 context，单接入点等待/宿主 I/O 的初始预算 15 秒。

## 构建和未验项

Linux vpn/androidcore/desktop 构建、Android arm64 vpn/androidcore 构建通过；Windows 桌面入口交叉构建作为本阶段构建检查。自动化测试按本轮用户要求后置，不将编译视作旧会话、竞态、scope 变更、磁盘中断或 helper 复用测试已通过。

后续重点补充：阻塞 Save 后 Logout、端点删除/重建、旧 scope 文件、新旧格式 fixture、损坏/超限、只读/取消、显式宿主注入不被 SetDataDir 覆盖、UI 对未保存的展示、桌面 global TUN helper 和新内存适配的功能回归。

回退前停止活动连接。旧 helper JSON 内容仍可读，scope sidecar 可保留；不能把移动密文回退成明文。R2 不修改 Worker IPC，也未实现 Keystore 或发布 APK 的真实网关恢复功能。
