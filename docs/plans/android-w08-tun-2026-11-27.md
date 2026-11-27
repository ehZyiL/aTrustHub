# W08：TUN 事务与 IPv4 数据面

日期：2026-11-27。分支 `feature/android-support`。代码接线、Android/Linux 编译、APK 打包和 lint 已完成；回归、fd 故障和真实流量测试按用户要求后置。G0/G2/G3 均没有新增的设备通过证据。

## 关联文件

- `internal/androidcore/device.go`：完整 IPv4 包、短写检查、Go fd 副本所有权和幂等 Close。
- `internal/androidcore/dataplane.go`：packetstack handler、Manager 路由、512 流预算、取消及关闭顺序。
- `internal/androidcore/tun_plan.go`：资源与历史范围、物理网段冲突、接口地址选择、路线预算、版本和计划 SHA-256。
- `internal/androidcore/tun_controller.go`：prepare/commit/abort、过期、失败保护与数据面状态。
- `internal/androidcore/control.go`：新命令及 `vpn_ip_resources` 能力，快照包含 tun 状态。
- `android/.../core/TunPlan.kt`、`CoreProcess.kt`：平台计划校验、fd 请求身份和分块控制交互。
- `android/.../core/{CoreController,CoreStatus,CoreWire}.kt`、`ui/CoreDebugScreen.kt`：版本命令、手动接管入口和可观察状态。
- `android/.../vpn/HubVpnService.kt`、`MainActivity.kt`：真实路由 Builder、替换接口与保留新原始 fd。
- 已有模式：`androidcore/fd{,_unix}.go`、`packetstack/{stack,datagram}.go`、`capture/system_runtime_linux.go`、`vpn/{captured,routing,route_events,resources}.go`、`netpolicy/{ranges,prefixes}.go`、Kotlin `FdBroker.kt`。沿用这些接口，没有导入桌面 capture/清理/系统 DNS 运行时。

## 事务与所有权

1. 宿主以当前 revision 调用 `vpn.prepare`，仅附物理 IPv4 地址前缀。Go 从 Manager 的 Current/Known 和本次接管历史生成完整保护范围；Known 只阻断原网络回退，不赋予授权。保持现有 512 段、合计 1,048,576 IPv4 地址和 2,048 路由限制；超过预算整体失败。
2. Go 拒绝资源与物理网段重叠，选择不冲突的 /32 虚拟接口地址。计划包含配置 revision、网络 epoch、TUN epoch、各网关 generation/resourceVersion/historyVersion、路线、30 秒期限和 SHA-256。计划通过有界对象传递，不扩大 64 KiB 控制行。
3. Service 校验接口/MTU/IPv4 路线、代次与期限，填充全部 Builder 参数并排除自身包，然后 establish。establish 失败保留原来的宿主 fd；成功后立即保存**新**原始 fd，再关闭旧原始 fd。之后任何 fd 传输或提交错误均保留新接口，不宣称旧接口可回滚。
4. Go `vpn.commit` 把核心实例、请求 ID、计划 ID/hash、网络/TUN epoch 和 revision 绑定到 SCM_RIGHTS 请求。接收前停止旧数据面，接收后和启动后再次检查配置及网关版本。超时、身份/版本变化、fd/数据面失败进入 failed_protected；Service 保留的新原始 fd 与 Go 的失败结果分开处理。
5. 确认响应丢失也不能冒充成功。宿主提交失败后发送 `vpn.abort(established=true)`；核心允许废止已提交但宿主未确认的同一计划并停止其数据面，原始接口继续保护。未 establish 的 abort 只废止准备计划。
6. Go PacketDevice 使用 A0 接收的 nonblocking/CLOEXEC TUN 副本，不接收跨进程整数 fd。关闭时 cancel → 关闭具体 Device → Stack.Close → 等待 handler 流结束 → 关闭原出口。Service 生命周期单独控制原始 fd。

## 路由与现阶段能力

- TCP 经可信 handler 注入 `WithOriginalDial` 和保护历史，再调用 `Manager.DialCaptured`；UDP 使用 `DialCapturedUDP` 和现有严格会话实现。新流仍以 Manager 当前会话及 ACL 为准，不以计划的历史版本授予访问。
- 公网/直连 UDP 保持现有明确拒绝。ICMP 和 IPv6 不在本包栈支持范围内。
- 静态 DNS 中的 IP 只作为保护归属，不能把域名授权变成任意 IP 连接授权；域名映射由 W09 补齐。
- UI 需要显式点击“应用 / 更新 IPv4 资源接管”。资源或配置版本变化后状态为 `needs_update`；旧保护范围继续捕获，尚未自动扩大到新资源。不能把这个中间版本当作完整自动 VPN 客户端。
- 全部应用当前采用排除自身包的模式；选择应用、虚拟 DNS、别名池和跨核心重建的 GuardManifest 在 W09，自动协调在 W11。
- core 独立故障后 Service 保留最后接口；Service/revoke/系统杀整个应用后没有这种普通 TUN 保护保证。系统 lockdown 尚未验证。

## 已执行检查与未执行验证

- Android arm64 实际入口和依赖审计构建成功；Linux app-core 构建成功。
- `:app:probeReceipt` 生成三个 Go 产物的调试 APK 与来源收据；`lintDebug` 为 0 error，5 warning（固定版本更新建议、arm64-only、备份规则、正式图标）。没有以抑制规则隐藏错误。
- `git diff --check` 检查源码空白错误。
- 尚未执行 Device 关闭唤醒、半关闭 TCP、严格 UDP、代次/超限、fd 异常、establish 后失败、慢消费者和并发撤销测试；原有包栈测试也未在本阶段重新运行。
- 尚无真机包流量、双协议 IP 资源、真实应用、LAN 冲突、权限撤销或新旧系统接口行为证据。编译成功不代表这些门禁通过。

后续先完成 W09 的双协议映射 DNS、应用选择和保护历史，再接 W10/W11 的密文存储及恢复，最后集中补齐自动化和设备矩阵。
