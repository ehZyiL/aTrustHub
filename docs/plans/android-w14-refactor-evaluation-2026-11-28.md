# W14：R8–R10 阶段评估与后续决策

日期：2026-11-28。分支：`feature/android-support`。对应 [详细方案 W14](android-core-implementation-2026-11-27.md) 和 [参考分析 R8–R10](android-reference-projects-2026-11-27.md)。

结论：**现有静态数据支持保留两套网络栈、现有协议装配和桌面退出模型；不足以批准网络栈统一、协议进程模型变更或桌面常驻服务**。本阶段交付评估记录与后续立项条件，未执行替代试验。W13 完整验收及运行资源测量尚未完成，本文不把 W14 记录完成解释为 Android MVP 已验收。用户要求先实现后续任务、暂停测试，本轮只读取已有产物和源码，不新增构建或测试。

## 关联文件与采用模式

- [W13 记录](android-w13-delivery-2026-11-28.md)、[版本锁](../../packaging/build-inputs.json)、[buildtool](../../scripts/buildtool/android.go)、[Gradle App](../../android/app/build.gradle.kts)：区分来源、开发产物、打包收据及完整验收。
- [Hub go.mod](../../go.mod)、[内核 go.mod](../../third_party/zju-connect/go.mod)、[packetstack](../../internal/packetstack/stack.go)、[内核 gvisor stack](../../third_party/zju-connect/stack/gvisor/stack.go)：两套栈的实际导入与职责。
- [连接器注册](../../internal/vpn/connectors.go)、[协议装配与 Worker](../../internal/vpn/easyconnect.go)、[aTrust](../../internal/vpn/zju.go)、[Android 装配](../../internal/androidcore/control.go)：已有 factory/Dispatch、上行与会话存储注入，不另建空泛注册层。
- [appcore Service](../../internal/appcore/service.go)、[桌面装配](../../internal/desktop/app.go)、[桌面退出](../../internal/desktop/window_lifecycle.go)、[LAN 装配](../../internal/desktop/relay_assembly.go)：Manager 及系统/可选组件资源的实际所有者。
- [W11](android-w11-recovery-2026-11-27.md) 的单一协调/代次模式、[P6 资源记录](p6-resource-validation-2026-11-27.md) 的固定负载/三轮/范围说明、[W13](android-w13-delivery-2026-11-28.md) 的局部证据与未验收分列：作为后续测量与决策的记录模式。历史 Windows P6 数据不作为 Android 基线。

## 固定输入与已有静态采样

静态采样来自 W13 收尾前的 `cde7cdf8c715ad20000f2984b44b37194539b8b2` 加未提交改动，内核为 `ad9e76b9f8088b11e763e2bbdf192f5446cec9f0`；W13 基础实现随后提交为 `db5729d`，之后补齐外部测试签名入口，均未为新提交重建。Go 为 1.27.4、目标 Android/arm64、CGO=0；原生产物采用 `-trimpath -buildvcs=false -ldflags='-s -w'`。完整 SDK/JDK 输入及开发来源限制见 W13。

| 原生产物 | 文件字节数 | SHA-256 |
|---|---:|---|
| `libandroid_probe.so` | 7,799,078 | `8355ceb6128e98672179444d16dbdf76851f08c85ad529a06a3aeafaa6563021` |
| `libapp_core.so` | 15,663,398 | `b4af20d32f0fed9ee3a44a7c7e57f012f3133c2b9846e57f9749e335127c86f9` |
| `libconnect_hub_worker.so` | 13,304,102 | `5dd73fbba3692ff023e16cd5ef6db2665c06bf37dccd0380ee98c4422bdca179` |

这三份 ELF 的 PT_LOAD 对齐值均为 65,536，仅证明文件布局检查，不证明 16 KiB 环境安装或运行。打包包含仍保留的诊断探针，体积归因应先区分产品功能与诊断产物，不能把整个探针大小算成第二套栈的开销。

`package-metrics.json` 中 debug APK 为 45,392,604 字节，unsigned release 为 34,571,143 字节；它们是两个变体，不能作替换栈前后对照。该 release 是旧采样，当前目录内稍后构建为 34,571,223 字节，具体摘要差异见 W13。没有采集安装后占用、优化后代码、PSS/RSS 或电量，因此 APK 文件大小不代表常驻内存。

实际 Android 入口依赖图的包数量：

| 入口 | `gvisor.dev/gvisor` | `github.com/metacubex/gvisor` |
|---|---:|---:|
| `cmd/app-core` | 39 | 42 |
| `cmd/android-probe` | 39 | 42 |
| 内核 `cmd/connect-hub-worker` | 39 | 0 |

版本分别为 `v0.0.0-20260129214308-cb856800aa1c` 与 `v0.0.0-20251227095601-261ec1326fe8`。这些是被选入的包数，不是活跃栈实例数，也不能用间接模块声明推断 Worker 链入了第二套栈。

额外的未剥离 app-core 分析产物经 `go tool nm -size` 按符号包路径求和：

| 模块 | 符号数 | 记录的符号 size 总和（字节） |
|---|---:|---:|
| `gvisor.dev/gvisor` | 2,731 | 572,096 |
| `github.com/metacubex/gvisor` | 2,785 | 574,671 |

该分析产物没有打包。符号求和受内联、共享实现、元数据和链接布局影响，不等于删除某模块后的文件差值，也不包含其运行时堆、CPU 或吞吐贡献。不能据此宣称“统一栈可减少约 1 MiB”或承诺相同量的 RAM 节省。

本地原始材料为 `build/android/w13/package-metrics.json`（SHA-256 `903ffe8394ad4af6930f5b55421bc99806eec46b0be1bbb02cb7e139ef465ea7`）、`gvisor-symbols.json`（`ab7dc40aa3a422701f4a7f8b1db60462b6d1db9f70ad7bb5db07a4733ee42476`）及符号文本；原生来源收据和依赖审计位于 `build/android/core/`。这些本地材料没有作为发行证据入库，本文仅保存必要摘要。

## R8：保留两套栈，替代试验另立项

产品 `internal/packetstack` 使用 metacubex/gvisor，把 Android TUN IPv4 包转成 TCP/UDP handler；内核 gvisor.dev/gvisor 服务 VPN 会话侧数据通道。二者 API、生命周期和业务位置不同，不是删除一个 import 就能互换的重复目录。

目前缺少统一负载下的活跃实例/堆分配、CPU profile、吞吐与取消/关闭数据；现有数字只能证明两套代码进入 core 和探针。R8 本轮结论为保留，后续候选试验需要：

1. 从同一干净来源、同工具链和同设备分别取得现状及候选产物；先记录探针、Go runtime、资源缓存和每会话 Worker 的独立成本，不混合调试/release 或不同裁剪选项。
2. 固定从未连接、单/双网关空闲、TCP/UDP/DNS 负载、断开 60 秒等状态，覆盖整个 App + core + 全部 Worker；至少三轮，记录采样窗口、预热、流量、设备温度与后台条件。
3. 单独替换一个边界，保留 Device/handler 与 Manager 授权入口；比较 TCP 半关闭/背压、UDP 分片/超时、DNS framing/截断、取消、旧别名及资源撤销、十轮 fd/任务回收。不能通过绕过最终授权提高吞吐。
4. 立项前明确设备资源预算和可接受误差；只有超过重复测量波动的收益、完整能力回归与可回退的提交才构成采用依据。当前不填写未经基线支持的内存/CPU/吞吐阈值。

## R9：复用现有连接器，分别评估接口与隔离

`Registration`/`Dispatch` 和 `NewProtocolConnectorWithWorker` 已提供显式协议连接器装配。Android appcore 注入 aTrust 上行/存储及 EasyConnect Worker 参数，Manager 仍为单一会话与授权真源；因此 R9 的接口统一需求已有一部分落点，无需再创建只转发调用的 session factory。

现有 aTrust 在 app-core 内，EasyConnect 每会话一个 Worker。是否让两者都进程内或都独立进程，应分别比较认证兼容、崩溃半径、关闭收敛、资源消耗与秘密传输；统一接口不自动要求统一隔离。当前 aTrust 严格 UDP 能力并未开放，未来适配不能通过笼统的“支持 UDP”隐藏差异。

后续提案必须列明密码/图片/SMS/TOTP/RADIUS/外部认证、会话恢复与 cookie 保存、EC 指纹校验、严格 TCP/已支持的 UDP、映射 DNS 和资源更新各自能力及所有权；旧 scope、generation、attempt 与 resourceVersion 的拒绝语义保持。未知协议显式失败、可选 LAN 连接器只由桌面装配注册。任何 Worker wire 变化另提版本迁移，不在 R9 中悄改现有 v7。

当前没有 aTrust 实网和双网关基线，无法比较替代实现；本轮保留现有连接器与进程分工，不承诺以减少进程数获得资源收益。

## R10：桌面常驻服务独立设计

桌面 `newApp` 装配 Manager；真实退出路径依次处理 capture、LAN、TUN、系统代理、localapps 并关闭 Manager。最小化或隐藏托盘仍是同一进程，不是 UI 可退出的常驻核心。Android 的 Activity attach 经验可供参考，但当前 coreipc 由 Service 私有管道持有，不是可直接暴露给任意桌面客户端的 daemon 接口。

独立提案至少需要下列所有权与迁移表，再开始实现：

| 对象 | 需要明确的决策与验收 |
|---|---|
| 配置与会话 | daemon 唯一写入与 revision；UI 重启读取权威快照，不能创建第二个 Manager；秘密适配/文件格式保持可迁移 |
| 控制与认证 | 用户隔离的本地通道、宿主身份与实例校验；attach/detach、挑战期限、旧 attempt 拒绝及无 UI 时通知/取消 |
| 提权与系统资源 | capture/TUN/系统代理/恢复日志归属、助手租约；GUI 死亡、daemon 死亡、重启与手动停止分别定义恢复责任 |
| LAN 分享与发现 | 单一服务持有借用会话和可选组件；撤销及停止顺序与 VPN 代次一致，无 UI 不自动新增分享意图 |
| 更新与退出 | 分离“关闭窗口”“断开 VPN”“退出服务”；协议配套更新、旧 UI attach 拒绝、回退时系统资源和秘密格式处理 |
| 资源预算 | GUI 退出后的完整进程树、空闲/单/双会话/流量状态与十轮 attach/退出；不能以 GUI 不显示推断内存下降 |

R10 在当前分支只记录边界，不更改桌面窗口关闭语义或引入后台守护进程。

## 决策状态与恢复工作的顺序

| 项目 | 本轮交付 | 尚未得到的证据 / 后续条件 |
|---|---|---|
| W13 | 候选打包、收据、CI、边界修复与已有结果，基础提交 `db5729d`；后续补外部签名入口 | 签名入口尚未构建/运行，实际测试签名/干净来源/CI 实跑、G0–G6 完整验收 |
| W14 静态评估 | 两套依赖/文件/符号采样、R8–R10 现状与决策边界 | 不是全量性能归因或替代路线验收 |
| R8 | 保留两套栈 | 完整进程树与协议负载基线、单独候选对照和回退 |
| R9 | 保留显式连接器与当前进程分工 | 两协议/认证能力基线、隔离与工厂方案单独评估 |
| R10 | 保留桌面退出模型 | 系统资源/认证 attach/配置写入与生命周期提案、单独资源测量 |

后续恢复验证时，先补 W13 的干净来源与候选、EasyConnect 实网和设备矩阵；补齐 aTrust/并发账号与完整资源基线后再讨论 R8/R9，R10 单独排期。当前暂缺账号或暂停测试不会转化成大改的理由。本轮文档不启动任何验证，也不把上述后续试验列为已经完成。
