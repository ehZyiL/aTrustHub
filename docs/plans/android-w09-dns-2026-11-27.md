# W09：映射 DNS、保护清单与应用选择

日期 2026-11-27，分支 `feature/android-support`。本阶段已接线并编译/打包；没有运行设备或网关验收，G3 仍待验，自动化测试按用户要求集中执行。

## 关联文件

- `internal/vpn/zju_alias.go`、`zju.go`、`routing.go`：aTrust 独立映射表、完整内部 CNAME/A 链、恢复域名上下文的严格拨号和当前资源再校验。
- `internal/androidcore/dns.go`：虚拟 DNS TCP/UDP、Manager 归属选择、映射确认和物理公网 DNS。
- `internal/androidcore/{tun_plan,tun_controller,dataplane,control}.go`：DNS/映射池路由、会话版本、保护历史、应用选择和分块 prepare 请求。
- `android/.../core/GuardManifest.kt`：原子写入的非授权保护历史与池退役记录。
- `android/.../core/{TunPlan,CoreController,CoreProcess,CoreStatus}.kt`：计划校验、清单先写后 establish、fd 确认和应用选择入口。
- `android/.../vpn/HubVpnService.kt`、`ui/CoreDebugScreen.kt`、`MainActivity.kt`：互斥 Builder 名单、虚拟 DNS 与调试交互。
- 已有模式依据：`vpn/{localdial,captured,dns,dns_route,dns_alias}.go`、`dnsmapping/pool.go`、`routing/{routing,dns}.go`、`packetstack/datagram.go`、`localapps/dns_alias.go`、内核 `resolve/exchange_chain.go`、`dial/dialer.go`、`internal/desktop/{capture_alias,capture_dns,flow}.go`。未导入桌面运行时，Worker v7 未变化。

## 实现内容

1. aTrust 新增 `ExchangeMappedDNS` 和私有严格映射拨号能力，不改变原始 IP 的授权意义。A 查询只能通过 VPN resolver 完成内部 CNAME 链，最多 16 跳、32 个 IPv4 结果；循环、歧义、不完整链、非单播或映射块内真实目标失败。输出扁平化为原始查询名称，避免 canonical name 经系统缓存传播到公共 DNS。IPv6/HTTPS/SVCB 地址提示返回空答案，其余未支持查询明确拒绝。
2. 每次 aTrust 会话只能绑定一个 /20–/24 池。地址绑定原始域名和真实 IP，整个会话内不复用为其他业务身份；TTL 上限 60 秒。Manager 先 Acquire 已确认别名并核对 session/generation/resourceVersion，再经当前过滤资源校验；aTrust 恢复 `DomainContext`，最终由内核 `DialVPNIPPort` 检查真实 IP、端口和协议，不使用原网络回退。
3. Android 准备计划从 Manager 的 LocalAppConnection 能力选择映射池，避开物理网段、资源、其他/已退役池，并沿用活跃会话已有池。提交前安装整个 `198.19.0.0/16` 保护路由和虚拟 DNS /32；旧合成地址即使没有有效登记也继续捕获并拒绝。支持同一 TUN 的多个协议会话；最多 16 个 /20 池，保守保留耗尽时明确失败，不借用旧池。
4. DNS engine 只对当前计划的会话、配置 revision 和资源版本应答。内部名称由 Manager 选唯一网关；通过 AppConnection Stage、确认已安装路由、Confirm 后再发布。传输/发布消耗从 TTL 扣减，失效或过期答案不发布。内部离线、归属冲突、旧历史域名或显式 DNS 绑定失败均不交给公共 resolver。
5. 公网名称仅在无内部归属、无保护历史且无显式绑定时经同一 UID 排除上行访问明确物理 DNS，UDP 失败/截断可用 TCP 重试。虚拟 DNS 支持应用 TCP/UDP 查询，有 32 个并发解析预算和有界截止时间；UDP 输出遵循查询的 512 字节或最高 1232 字节 EDNS 预算，必要时 TC 截断。公网业务 UDP 依然不开放。
6. `vpn-guards.json` 使用 Android AtomicFile 写入 noBackupFilesDir，内容只有资源范围、域名和映射池租期，不含密码、cookie 或授权。先写保护清单，再 establish。活动池以无过期状态登记；新宿主将上次活动池退役至少 120 秒，避免长期运行后突然死亡导致磁盘租期早已过期。旧范围/域名持续保护，不作为任何新会话授权。清单损坏/超限使接管失败，不静默抹除。
7. 应用模式为 all/include/exclude，计划摘要包含模式及包名。Service 在 establish 前一次性填入全部 Builder 参数；include 只调用 addAllowedApplication，其他模式排除自身并仅用 addDisallowedApplication。移除自身后 include 为空、非法包名或包不存在均失败。调试页目前输入包名，正式可视选择器归 W12。
8. 保护历史和 prepare 输入可能超过单行预算，改为先上传有界对象再调用 `vpn.prepare(objectId)`；保持 coreipc 64 KiB、2 MiB 对象限制。

## 检查和剩余边界

- Android 实际入口和依赖审计、Go 产物、Compose APK 组装、lintDebug 已成功；Linux vpn/androidcore/desktop 编译成功。lint 为 0 error、5 warning，仍保留固定依赖更新建议、arm64-only、备份规则和正式图标建议。
- 尚未执行双协议 CNAME/别名/TTL、端口撤销/停用应用、缓存串用、退役池、清单损坏、DNS 超时/拥塞、UDP/TCP 包级测试和真机应用选择矩阵。构建成功不能证明这些行为已验收。
- 资源/配置变化仍需手动更新接管，期间 DNS 对旧计划明确失败；自动网络与资源协调归 W11。主动停止结束当前系统接口保护；下次手动接管沿用非授权历史。跨应用/整个 Service 被杀后的普通 VPN 无保护保证。
- 当前不会对未选择应用返回合成地址并进行透明还原；未选应用完全留在系统原网络。Android 的 VPN DNS 缓存/UID 隔离及平台在排除名单下的具体行为仍须真机验证。
- 映射池退役使用保守壁钟租期；用户改时钟/系统重启的恢复证据和更强的单调时钟策略留在 W11 测试矩阵。核心内 c.retired 保守保留，不为资源节省而提前复用；需要重建或等待宿主租期时明确失败。
- 不声明 Private DNS、应用自带 DoH、IPv6-only/NAT64、aTrust UDP 或系统 lockdown 已支持。

后续 W10 接入 Keystore 密文凭据/会话和备份排除，W11 接入恢复协调，再执行集中回归和设备联调。
