# W11：网络、进程和接管恢复协调

日期 2026-11-27，分支 `feature/android-support`。本阶段接线与构建检查完成；自动化回归、Android 安装、网络/网关/故障矩阵仍未执行，G4 未通过。

## 关联文件

- `android/.../recovery/{RecoveryCoordinator,RecoveryIntent}.kt`：Service 单一协调器、保存意图、重试、解锁等待和代次。
- `android/.../vpn/HubVpnService.kt`、`MainActivity.kt`：系统/手动入口、通知、保留原始接口、显式重试和退出。
- `android/.../core/{CoreController,CoreProcess,MemoryHost,CoreStatus}.kt`：宿主内存跨核心重建、runID 隔离、自动资源更新和安全状态。
- `android/.../core/{GuardManifest,TunPlan,CoreWire}.kt`：非授权接口快照、单调退役时钟和有界读取。
- `internal/appcore/{service,recovery,snapshot}.go`：核心侧会话恢复和可观察的共享关停截止时间。
- `internal/vpn/{manager,recovery_failure,zju}.go`、`contract/session_state.go`：有限的类型化错误分类、上下文保存和 aTrust cookie 维护。
- `internal/androidcore/{control,host_store,tun_plan}.go`：Android 装配、错误映射、无授权的保护恢复。
- 沿用模式：`UnderlayMonitor.kt` 的回调快照、`CoreController.kt` 的串行命令、`CoreProcess.kt` 的进程占位/回收、`SessionStates` 的保存代次及 `vpn.Manager` 的连接 generation；不增加第二个授权注册表。

## 行为与顺序

1. Service 持有唯一 RecoveryCoordinator。网络变化立即使旧核心 IPC/工作失效；之后等待旧核心关闭，再等待 1.5 秒稳定窗口，以新物理 DNS/networkEpoch 创建核心。核心的启动、失败与替换受同一互斥锁及协调代次管理。活动 TUN 的原始 fd 留在 Service 中。
2. MemoryHost 与 SecretVault 属于协调器生命周期，核心重建不清空内存秘密或保存策略。每次 CoreProcess 绑定新的 runID，同时废弃旧传输和保存代次；旧进程即使晚到宿主工作也不能写进新核心的状态。
3. 恢复意图只记录显式连接的作用域哈希和接管应用范围。默认不允许跨 Service 恢复；用户勾选后才把意图写入 noBackup 原子文件。配置编辑后 reconcile 去掉 origin 不匹配的意图。断开/登出撤销相应意图，手动停止/onRevoke 冻结并清理整体意图；Activity 重建不启动连接。
4. 空 intent 或系统 VpnService 入口只读取已启用意图；没有意图则退出。系统入口仍先前台化。解锁广播只唤醒正在 waitingForUnlock 的协调器，不在每次解锁时重连健康会话。未配置 directBootAware，不声明首次解锁前已能读取凭据加密存储。
5. 冷启动先建立上次非授权接口保护；核心准备只含历史/合成网段/DNS 的计划并确认后，才向 Manager 提交仍匹配的连接意图。空授权集合可建立保护，但不能拨通内部资源。首次无历史仍只建立文档测试网段；未应用接管的会话在线不代表业务已被捕获。
6. 首次应用接管后，配置、generation、在线状态和资源版本改变会自动准备/建立/提交新接口。准备失败保留当前接口；establish 成功后的错误保留新接口。自动更新在同一失败签名下停止，用户可手动重试；新版本可再尝试。DNS 在计划过期期间明确拒绝，不把内部请求转到公网。
7. Kotlin 只重建核心；Go appcore 在 Manager 的 AutoReconnect=false 下负责同一核心中的会话重试。仅明确的网络错误进入 1/2/4/8/15/30 秒加小抖动的六次预算；未知认证/协议错误、取消和存储错误等待用户处理。连续在线 30 秒后重置会话失败预算。scope、generation 与配置 revision 仍由 Manager/coreipc 检查。
8. 核心启动故障有六次自动重试预算；运行后崩溃在五分钟内最多自动恢复三次，超限 failedProtected。网络变化/手动重试重新开启启动预算，手动重试清理崩溃窗口；首次核心根因保留。等待状态保留界面及接口，不不断创建进程。
9. 后台认证待办通过通知提示数量，打开应用后读取原 point/attempt/generation/challenge；通知不包含验证码、URL 或答案。旧核心的答案不会被新核心接受。

## 清单时钟与关闭

GuardManifest schema2 加入只用于阻断的接口参数和 boot/elapsed/wall 时钟快照。当前宿主用 elapsedRealtime 计算池租期；同一启动周期重建按单调经过时间扣减，跨重启/旧格式/未知时钟保守重新退役 120 秒。壁钟回拨不会提前释放池。活动池不设过期，新核心启动前退役；地址身份依然不跨会话复用。

旧 schema1 若已有保护历史但无接口参数，会报 `guard_migration_required`，不丢历史后继续启动。这是此前调试格式的显式不兼容边界；尚无设备升级证据，不能称为无损迁移。

正常 Service 关闭先停止接受界面命令，再请求 core.stop。Go 关闭前使用同一上下文保存在线会话，存储宿主直到该过程结束后才取消。整体核心关闭预算 10 秒；同步协议 Close 或 ClientData 如仍阻塞，appcore 保持 stopping 并报告超时，由 Kotlin 的有界 stop/强杀/reaper 继续回收。后续 Close 等待同一个关闭工作，不创建重复任务。Manager.Close 本身的同步实现仍保留，不声称每个协议立即可取消。

Android aTrust 显式启用五分钟会话维护，刷新 cookie 使用最多 15 秒的宿主保存上下文；Session Close 取消保存生命周期，删除代次阻止登出后晚到保存。保存失败单独可见并保留当前有效会话。桌面未启用该新选项，现有默认行为保持。

## 检查与未验收

- Android 实际入口/依赖审计、debug APK、收据与 lintDebug 构建成功；lint 0 error、4 warning。Linux appcore/androidcore/vpn/desktop 编译成功。开发构建收据包含脏树标记。
- 尚未运行自动化恢复、关停期限、迟到 IPC、池时钟、配置竞态和 fd 测试。Android 10/14+、Wi-Fi↔蜂窝、休眠、系统重启、锁屏、后台认证、Always-on、lockdown 和真实 aTrust/EC 的矩阵均待执行。
- 全部 Service 被杀或系统撤销权限时，原始 fd 消失，普通 VPN 无持续保护保证。旧进程/Worker 退出、UID 排除、OEM 后台限制和 16 KiB 页仍需安装后证据。
- 系统停止后的持久意图清理由 IO 执行；突然杀死整个应用可能截断写入，实际手动停止/重启竞态必须验证。磁盘失败会提示清理失败，不假装已经撤销。
- 未为未知协议错误推断“网络故障”；错误链丢失类型时会等待用户，不做字符串匹配来触发重试。SSO/企业微信移动回调契约仍未验证。

回退可关闭系统恢复意图并明确停止 VPN。不可通过丢弃 GuardManifest、复用旧别名或把存储失败降级为“没有保存数据”来恢复流量。
