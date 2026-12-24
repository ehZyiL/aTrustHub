# 局域网分享与自动发现

本文汇总 Connect Hub「局域网分享」（把本机某个已登录 VPN 接入点的授权资源转发给同网段设备）的当前协议与行为边界。与代码核对一致；各平台使用步骤见对应平台的快速入门手册。

代码核对重点位置：
- 协议常量与端点：`internal/relay/contract/protocol.go`、`internal/relay/server.go`
- 口令与资源校验：`internal/relay/sharecode.go`、`internal/relay/resources.go`
- v2 邀请配对与设备授权：`internal/relay/contract/pairing.go`、`internal/relay/pairing_wire.go`、`internal/relay/pairing_state.go`、`internal/relay/device_auth.go`
- 严格分享源与历史保护：`internal/vpn/relay_share.go`、`internal/store/relay_known.go`
- 自动发现：`internal/relay/discovery/`

## 1. 产品边界

1. **启用默认关闭**：首次安装和旧配置升级默认关闭共享与剪贴板识别。用户点击「开启共享」后才持久化 `LANShare.Enabled=true`，此后重启应用会在同一接入点就绪后自动恢复（不等于开启操作系统开机自启）。
2. **按接入点整体分享**：一次只分享一个本机 VPN 接入点（EasyConnect 或 aTrust），发布范围是该接入点经 `DisabledApps` 过滤后的当前有效资源，不提供逐资源勾选或分享专用白名单。
3. **严格出口，无公网代转**：接收端只把命中已发布资源的 TCP 连接交给分享主机。分享主机对未知目标、未授权端口、策略判定为 `direct`/`block` 的目标一律拒绝，不提供主机物理网卡的公网出口；公网目标若本身在网关授权资源内（例如网关下发了公网 IP 规则），仍按授权走 VPN。
4. **禁止回环与移交冲突**：类型为 `lan_relay` 的分享接入点不能被再次分享；已移交旧全局 TUN 的 aTrust 会话也不能作为分享源。分享不修改本机 `ListenHost`、聚合代理端口、系统代理或默认路由。
5. **发现只负责定位，不负责授权**：DNS-SD 广播不含 token、证书指纹或内网域名。首次加入必须通过 v1 完整口令或 v2 邀请码配对完成授权。

## 2. 模块边界与运行形态

- `internal/relay` 实现协议、TLS、认证、CONNECT 隧道、限流与租约；不导入 `internal/vpn`、`internal/model` 或桌面 UI 包，避免环形依赖并把内部 worker IPC 暴露到局域网。
- 桌面端默认由独立边车进程 `core/connect-hub-relay` 承担监听、分享导入与 DNS-SD 发布/浏览，Hub 按需拉起、空闲退出；边车控制协议为 `relay-process-v3`（`internal/relay/process/process.go`）。Hub 保留 VPN 会话与资源授权，边车通过带临时令牌的回环通道向 Hub 请求严格拨号和内部 DNS。
- Android 端在 `app-core` 进程内直接运行 `relay.Controller` 与 relay 客户端，复用同一套协议与严格出口逻辑（见 [桌面与 Android 差异](platform-differences.md)）。

## 3. TLS、身份与 v1 分享口令

- **TLS 约束**：最低 TLS 1.3，ALPN 仅 `http/1.1`（不使用 HTTP/2 CONNECT）。分享主机首次开启时生成自签叶证书，SAN 含所选 IPv4，证书、私钥与分享 token 存入 SecretStore 的独立键（不写入 `config.json`）。
- **指纹钉扎**：接收端先核对叶证书原始 DER 的 SHA-256 指纹，再校验有效期、用途与目标地址；验证通过前不发送 `Authorization` 头。控制与隧道请求不读系统代理环境变量，直接走原网络 `DialContext`。
- **身份分层**：
  - `shareID`：首次开启生成并跨重启复用的分享身份；
  - `serverInstanceID`：每次应用运行的实例标识；
  - `shareEpoch`：同一分享运行期内的资源/绑定源变化代次，源变化或重登时递增并淘汰旧代次业务流；
  - `revision`：规范化后有效发布内容的 SHA-256，用于条件拉取与防旧快照重放。

v1 完整口令格式：

```text
connect-hub://relay/v1#<base64url-json>
```

| JSON 字段 | 约束 |
|---|---|
| `v` | 固定 `1` |
| `h` | 纯 IPv4（限 RFC1918，拒绝回环、未指定、组播地址或带端口内容） |
| `p` | 1–65535，实际已监听的端口 |
| `sid` | 16 字节随机数的 Base64URL（无填充） |
| `token` | 32 字节随机数的 Base64URL（无填充） |
| `fp` | 叶证书 DER 的 SHA-256（64 位小写十六进制） |
| `name` | 可选显示名，UTF-8 不超过 80 字符且无控制字符 |

口令原文不超过 8 KiB，解码 JSON 不超过 4 KiB；拒绝 userinfo、query、未知字段、重复字段与尾随内容。口令包含访问令牌，应按密码保管。

## 4. LAN 控制与数据协议（基础协议 `pv=1`）

请求头约定：`Authorization: Bearer ...`、`Hub-Protocol: 1`、`Hub-Share-ID`、`Hub-Request-ID`（诊断关联），CONNECT/DNS 另带 `Hub-Share-Epoch`、`Hub-Resource-Revision`。

| 端点 | 说明 |
|---|---|
| `POST /v1/sessions` | 用分享 token 认证，签发独立的内存客户端会话 token（后续请求只接受会话 token，降低长期口令暴露面） |
| `GET /v1/status` | 查询租约与状态；**任何通过认证的请求都会刷新客户端租约**，不仅限本端点 |
| `GET /v1/resources` | 返回完整有效快照；ETag 为 `"<revision>"`，服务端对 `If-None-Match` 做去引号比较（`server.go`），兼容裸 revision |
| `POST /v1/dns-query` | 单问题标准 DNS 报文转发到分享源；校验域名范围与 `epoch/revision`，不回退公网 DNS |
| `DELETE /v1/sessions/current` | 主动撤销当前客户端租约并关闭其业务连接 |
| `CONNECT host:port` | 严格授权与上游拨号成功后返回 200 并 Hijack 为 TCP 流；保留解析器已缓冲的字节，撤销/停止时关闭两端 |

客户端侧默认每 5 秒心跳一次（单次 3 秒超时），租约 15 秒，使用本地单调时钟计算；租约耗尽即停止新拨号并终止会话。连接不可用时客户端返回归一化错误类别（拒绝、超时、重置、不可达等），不向用户直接暴露 `dial tcp` 内部地址串。

## 5. v2 邀请码配对与设备授权

除 v1 共享口令外，还支持「限时邀请码 + 每台设备独立密钥」的 v2 配对方式。支持配对的边车在 DNS-SD TXT 中公告 `pair=opaque-ed25519-v2`。

- **密码学原语**：PAKE 使用 `github.com/bytemare/opaque`（RFC 9807 OPAQUE，默认 Ristretto255/SHA-512/Argon2id 配置）。该依赖的 README 声明其未经独立安全审计，本项目也未做外部密码学审计。
- **流程概要**：
  1. 客户端生成独立 Ed25519 设备密钥对，经 TLS 1.3 WebSocket `/v2/pair/start` 发起配对；邀请码数字本身不发送明文，双方以 TLS exporter、ShareID、证书指纹、设备公钥和显示名构造 OPAQUE `Context`，设备私钥同时签署该绑定值。
  2. 客户端验证主机 KE2 后、发送 KE3 前进入 `saving` 检查点，先把设备私钥 seed 与已认证指纹写入本地 SecretStore/配置，落盘成功才继续。
  3. 主机验证 KE3 后建立待批准请求，后续轮询和确认走同一 WebSocket，按方向、递增序号和负载用 HMAC-SHA256 认证。双方核对会话派生的 12 位十六进制校验码与公钥派生设备标识（显示名不能作为身份）。
  4. 主机在锁内校验邀请容量并原子落盘授权表后才批准；客户端确认领取后自动连接。批准后响应丢失时，可凭已持久化私钥重连。
  5. 业务认证走 `/v2/sessions`：每次在新的、已钉扎证书指纹的 TLS 连接上，用 Ed25519 私钥签署绑定该连接 exporter、ShareID 和认证域的证明。长期重连不复用 PAKE 会话密钥。
- **主要参数**（集中在 `internal/relay/contract/pairing.go`）：
  - 邀请码：8 位数字（允许前导零），有效期 5 分钟，最多批准 5 台新设备；
  - 待批准请求：最多 16 条，每条 5 分钟；未认证 PAKE 握手并发最多 8 条（20 秒超时）；
  - 持久化设备：最多 128 台，授权表原子写入 `<数据目录>/relay-devices/<ShareID>.json`；
  - 配对限速：每来源每分钟 6 次（突发 5），全局每分钟 60 次（突发 12）；
  - 同时在线业务设备上限：10 台；业务隧道并发总上限 256、单租约 64。
- **生命周期区别**：
  - **暂停共享**：关闭监听和业务连接，保留已配对设备与启用意图；当前邀请码和未完成配对请求立即失效，恢复后新设备需新邀请码。
  - **单台撤销**：立即隔离该设备并断开隧道，再持久化删除公钥；若持久化失败，当前运行仍拒绝该设备，但重启后旧授权可能恢复（UI 会报错）。
  - **关闭共享**：销毁分享身份（证书与 token），使 v1 口令和全部 v2 设备授权失效；「撤销全部 v2 设备」则不影响 v1 口令。

## 6. 严格分享源与历史归属保护

- **严格拨号源**：`internal/vpn/relay_share.go` 的 `AcquireRelayShareSource(pointID)` 锁定特定 endpoint、会话代次与严格会话能力；源重登或换代后旧 `Source` 不复用。`route` 决策为 `direct`/`block`、源不匹配或不具备严格能力时一律拒绝拨号。
- **对端资源校验**：接收端校验版本、IP 区间顺序、端口、协议和条目上限；拒绝与 `198.18.0.0/15`（含上游保留的 `198.18.0.0/16` 与合成映射块 `198.19.0.0/16`）重叠的 IP 范围或静态 DNS 地址。IP 区间重叠判断检查整个区间而非只看端点。
- **域名校验**：`DropUnusableDomains` 会同时清理域名规则、`InternalDomains` 与 `StaticDNS[].Name` 中不能作为域名使用的条目（如纯 IP 名称），避免对端校验整份快照失败。
- **历史归属缓存（`Known`）**：保存在 `<数据目录>/relay-known/<pointID>.json`（0700/0600）。`Known` 只用于阻止已知内网资源在分享失效后静默回落公网直连，**不授予访问权限**（不写入 `Current`）。
  - 新资源快照先落盘历史归属再发布为可用；写入失败或缓存损坏时不自动连接该分享。
  - 已初始化（`historyInitialized=true`）却缺失或无法验证缓存时，统一入口对未明确归属且未经用户显式允许直连的目标启用 `relayHistoryUnverified` 拦截门控，避免误直连。
  - 该保护只覆盖已同步过的资源：分享主机刚新增而接收端尚未获取的规则无法被提前识别；使用系统代理的软件若自行直连也不受此门控约束。

## 7. DNS-SD 自动发现（草案 `dv=1`）

| 项 | 约定 |
|---|---|
| 服务类型 | `_connecthub._tcp.local.` |
| 实例名 | `CH-<完整 ShareID>._connecthub._tcp.local.` |
| SRV 目标 | `ch-<shareid>.local.`，端口为实际监听端口 |
| A 记录 | 仅 RFC1918 IPv4 |
| TXT 键 | `dv=1`、`pv=1`、`sid=<完整 ShareID>`、`name=<公开名称>`（可选）、`pair=opaque-ed25519-v2`（仅边车明确支持配对时公告） |
| TTL | A/SRV 120 秒，PTR/TXT 4500 秒；唯一记录带 cache-flush 位，停止时发两次 TTL=0 goodbye |

实现细节：
- 使用 `github.com/miekg/dns` 编解码与逐网卡 `224.0.0.251:5353` 组播 socket（`SO_REUSEADDR` 与系统 Avahi/Bonjour 共存），平台边界收敛在 `discovery.Backend` 接口。
- 公开名称规则统一在 `internal/lanname`：不超过 40 个 Unicode 字符且不超过 160 字节，无控制字符；TXT 总长 ≤1024 字节、≤16 个字段，解析按 RFC 6763 拼接多段 character-string 并还原 `\DDD` 转义。
- 接收限制：只收 RFC1918 IPv4 与端口 1–65535；缓存上限 128 个 endpoint、每实例每网卡 8 个地址；候选键为「实例名 + 接收网卡 + IPv4 + 端口」，同一 `ShareID` 的不同地址不会自动合并或覆盖。

生命周期规则（`Controller.DiscoverySnapshot`）：
- 只有同时满足「共享意图 `Enabled` 为真、发现偏好显式为 `true`、分享状态为 `Running`、绑定地址端口有效」才发布；`DiscoveryEnabled == nil`（从未勾选过的旧配置）不广播。首次开启表单默认勾选发现，但需用户确认开启共享才保存。
- 只有 `Waiting`/`Blocked`/`Stopping` 等状态时一律撤销公告，公告地址取实际绑定结果。发布失败退避重试（1/2/5/10/30 秒），失败只提示「发现不可用，可以使用口令」，不中断分享本身。
- 接收端浏览只读取名称、地址、端口与网卡信息，**不会**因为收到广播而自动连接、写配置或修改已保存节点地址。

## 8. 防火墙、权限与平台限制

- **Windows**：可经提权助手创建仅针对当前分享端口的 TCP 入站规则（限定 `Private` 网络配置文件与 RFC1918 来源），先写 `lan-share-firewall.json` journal 再执行，关闭共享或退出时清理；未完成的清理留待下次启动 `reconcileLanShareFirewall` 收尾。**程序不修改网络类别，也不放行 5353/UDP**，公用网络配置文件下 TCP 规则不生效。
- **Linux / macOS**：程序不自动修改系统防火墙（firewalld/ufw/应用防火墙需用户手动放行当前分享 TCP 端口）。macOS 包已声明 `NSLocalNetworkUsageDescription` 与 `NSBonjourServices`，macOS 15+ 首次使用需在系统「本地网络」权限中允许。
- **网络前提**：AP 隔离、跨 VLAN 组播不可达或纯 IPv6 网络不在自动发现支持范围内；这类网络只能走口令/邀请码且需 IP 层可达。
- **未完成的实机验证**（见 [roadmap.md](../roadmap.md)）：Windows/macOS 跨机自动发现、Windows 无放行规则下 5353/UDP 入站收发、macOS 15 本地网络权限拒绝与恢复、多主机多客户端长时间并发规模，以及 Android 部分系统版本与页大小矩阵。
