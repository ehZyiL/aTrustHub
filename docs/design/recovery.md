# 生命周期与恢复

本文说明 Connect Hub 在正常退出、进程被强杀（任务管理器 / SIGKILL）以及配置变更时的网络清理和恢复行为。

## 1. 正常退出的清理顺序

`app.shutdown()`（只执行一次）按以下顺序执行：

```text
stopPainting()                    // 停止排队重绘
resourceTUN.Close()               // 停系统捕获：撤销路由/DNS/网卡
closeCaptureSetup()
shutdownLANShare()                // 局域网分享：先撤销公告 → 关监听 → 删防火墙规则
teardownTUNOnExit()               // 停旧 TUN helper，必要时兜底重置 DNS
disableSystemProxyOnExit()        // 关系统代理（失败重试）
local.Close()                     // 关本机软件/浏览器
mgr.Close()                       // 关全部会话 + 统一入口监听
```

顺序是刻意的：
- 系统代理先于本地监听关闭，避免「代理指向已关闭端口」的窗口期；
- 分享在 TUN、系统代理和 `mgr.Close()` 之前停止，因为分享借用某个接入点的 VPN 会话，会话关闭后晚到的连接注册和隧道无法继续工作。

分享的退出分三段（每段有超时预算，不无限阻塞退出）：
1. 先撤销 mDNS 公告（早于关闭监听），让局域网内其他设备不再拨号到正在关闭的地址；
2. `Controller.Shutdown` 关闭监听，同时保留启用意图，下次启动可自动恢复；
3. 清理防火墙规则：取消未完成的提权操作并执行 reconcile（受 `FirewallShutdownBudget` 约束）；超时未删完的规则记录在 `lan-share-firewall.json`，下次启动再收尾。

## 2. 事务日志与恢复点

| 机制 | 载体 | 写入方 | 恢复方 |
|---|---|---|---|
| 系统代理原值（`Before` / `Installed`） | `<数据目录>/system-proxy-recovery.json`（0600） | GUI | 退出时 `restoreOwnedProxy`；启动时 `recoverSystemProxy()`；watchdog 兜底 |
| 系统 TUN 期间暂停本应用系统代理 | `<数据目录>/system-tun-proxy-recovery.json`（0600，Before/Installed + 指纹） | `resource_proxy.go` | 退出时 `restoreOwnedProxy`；启动时 `recoverResourceProxy` |
| Linux 合成地址映射 | `internal/capture` 的 alias journal（0600，`CLOCK_BOOTTIME`，含休眠时间） | helper | helper 重启或 `--recover` |
| Windows 映射池保留 | HKLM 独立记录 + `mapping_journal_windows.go` | helper | 崩溃后分配前复查，未到期池不复用 |
| Windows NRPT / 路由 | `recovery_windows.go`、`routes_windows.go` | helper | 看门狗 `RunWatchdog` 等 GUI 进程句柄，GUI 消失（含被强杀）时立即 `RecoverOrphanedDNS` |
| 旧全局 TUN 的 DNS 设置 | `tun.stop` / `tun.pid` + `gui.alive` 心跳 | GUI / helper | GUI 启动 `cleanupStaleHelper`；helper 检测心跳过期后自行退出 |
| 系统代理归属保护 | 注册表现值比对 | — | `releaseLostSystemProxy`（运行期）、`guardSystemProxy`（每 3 秒探活统一入口） |
| 局域网分享防火墙规则 | `<数据目录>/lan-share-firewall.json` | GUI（提权前先写 journal） | 启动 `reconcileLanShareFirewall`；退出时有界等待清理 |

`restoreOwnedProxy` 使用三态判断：当前注册表值等于 `Installed` 才写回 `Before`；等于 `Before` 只删日志；被第三方改写则保留现状并丢弃旧恢复记录（或标记为 `*.broken` 留证）。因此进程在写日志与写注册表之间崩溃也不会把第三方代理配置覆盖掉。

## 3. 健康与会话探测

两套机制相互独立：

| 机制 | 扫描周期与触发条件 | 判断目标 | 失败后的动作 |
|---|---|---|---|
| 会话有效性（`checkSessions`） | 每 10 秒扫描，按接入点间隔（默认 300 秒，下限 30 秒） | 服务器是否仍认可当前登录（如账号被他端顶下线） | 连续 2 次判定失效才拆会话；第 1 次 10 秒后重试 |
| 隧道健康（`probeAll`） | 每 15 秒扫描，按接入点空闲时间闸门 | 隧道能否承载业务（拨号已授权应用地址） | 连续 3 次致命失败且 90 秒内无真实流量才重建隧道，最多 3 次 |

保护规则：
- **真实流量保护**：90 秒内有过真实业务连接时不主动拆隧道；
- **远端目标错误不算隧道死亡**：`host unreachable` / `connection refused` 只记降级，不触发隧道重建；
- **自动重连退避**：`15s → 30s → 60s → 120s → 300s`，用完停止并等待用户操作（隧道失效的第一次重试提前到 5 秒）。

## 4. 配置改动的生效时机

| 改动 | 生效方式 | 是否需要重新登录网关 |
|---|---|---|
| 服务器/端口/用户名/认证方式/协议/证书指纹/内网域名 | `Manager.needsRestart` 停旧会话并重登 | 需要（自动） |
| 停用应用（`DisabledApps`） | `Manager.Apply` 立即重发经 `publishResourcesLocked` 过滤的资源快照（worker IPC v8 的 `AppId` 规则）；Hub 路由同步过滤 | 不需要；已建立连接不打断 |
| 是否加入统一入口（`InPool`） | 即时参与选路 | 不需要 |
| 路由策略 / 出口组 / DNS 归属 / 预算 | 即时参与 `routing.Decide` | 不需要 |
| 统一入口开关/端口/监听地址/分流模式 | 重建聚合监听 | 不需要 |

## 5. 进程被强杀后的处理结果

| 资源 | 处理结果 |
|---|---|
| NRPT / 内网 DNS 策略 | Windows 看门狗监听 GUI 进程句柄，GUI 被强杀后触发清理 |
| Wintun 网卡 / 路由 | helper 检测到管道断开即退出并撤销（helper 未被一并强杀时） |
| 旧全局 TUN 的 DNS 设置 | `gui.alive` 心跳过期后 helper 自退并交还 DNS |
| 合成地址映射池 / 别名 journal | 有持久化 journal，重启后按过期与回收规则判定 |
| 本应用写入的系统代理 | Windows 写入 journal 后拉起轻量 watchdog 子进程（`--proxy-watchdog <pid> <dir>`）监听 GUI 进程句柄，GUI 消失即按 journal 恢复；无需提权、不常驻 |
| 用户原有代理值（`Before`） | 存于 `system-proxy-recovery.json`（0600），按三态规则恢复，被第三方改写时保留现状 |

## 6. Windows 系统代理的恢复细节

- **先写日志再改注册表**：`applySystemProxy` 先 `writeSystemProxyRecord`（临时文件 + Sync + rename 落盘 `Before` 与 `Installed`）再修改 `HKCU\...\Internet Settings`。
- **恢复不依赖监听状态**：`recoverSystemProxy()` 与 `recoverResourceProxy` 直接从日志自身的 `Installed.Server` 解析地址，不要求统一入口正在监听；启动顺序固定为 `recoverSystemProxy()` → `recoverResourceProxy()` → 重算 `a.sysProxyOn`。
- **失败留痕与解套**：退出或启动恢复失败时不删除 journal，并在日志与界面提示；若旧记录已失效（被第三方改过或损坏），用户重新开启「系统代理」档会把当前值记为新的 `Before`，不会卡死；选择「不使用」不会关闭第三方写入的代理。
- **改端口后的重定向**：如果注册表里的地址仍是本应用上一次写入的值（仅端口不同），`releaseLostSystemProxy` 判定为自有地址并重新指向新入口，而不是当作第三方改写放弃管理。
