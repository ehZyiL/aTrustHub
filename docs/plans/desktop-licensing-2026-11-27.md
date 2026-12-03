# aTrustHub 使用授权方案与实施计划

初稿 2026-11-27，修订于 2026-12-03。状态为**方案待实施**。

产品范围为 `easy-connect/aTrustHub` 桌面版。Windows、Linux、macOS 纳入首发验收。认证与授权复用 `cf-auth`，本次审阅使用 Windows 本地仓库 `D:\Programming\Projects\Others\cf\cf-auth`。本文交付接口、改动位置、实施顺序和验收标准。

## 1. 结论与源码依据

采用 **cf-auth 账号白名单、首次设备名额审批、自助换机、签名运行许可和组件独立校验**。朋友免费使用，每人使用独立账号。

单纯在窗口里增加登录页不足以满足要求。授权失效时必须停止现有连接并禁止自动恢复，同时允许恢复本软件修改过的系统网络设置。

核查基线：

- aTrustHub 核查基线为 `780fa70513c77743c646443cbbc095ccecbec281`。
- gitlink 与 [构建锁](../../packaging/build-inputs.json#L4) 均指定 `ad9e76b9f8088b11e763e2bbdf192f5446cec9f0`。本机子模块实际检出 `5929e30fd988f7e3efd3fbbbfffc7a7087e26f44`，构建门禁已确认拒绝该组合。实施及验收使用与锁一致的检出。
- `cf-auth` OAuth/D1 审阅基线为 `84e0c52e707d97728cf7e8f6d4de945b7b679568`。跨仓库代码位置以下用 `cf-auth/` 标注。

| 已核实的现状 | 代码依据 | 接入要求 |
|---|---|---|
| 主程序直接进入桌面 | [main.go](../../cmd/connect-hub/main.go)、[app.go](../../internal/desktop/app.go) | 构造授权管理器，默认锁定业务能力 |
| 窗口就绪后调用 `mgr.Start()`、`resumeLANShare()` | [window_lifecycle.go:61](../../internal/desktop/window_lifecycle.go#L61) | 首次在线授权成功后才能启动或恢复 |
| `Manager.Start()` 启动聚合代理并自动登录；`Apply()` 也可能重连和重启代理 | [manager.go:350](../../internal/vpn/manager.go#L350) | 覆盖初次启动和后续重连 |
| 3 秒维护循环恢复接管、TUN 和本机软件 | [window_lifecycle.go](../../internal/desktop/window_lifecycle.go)、[state_ticker.go](../../internal/desktop/state_ticker.go) | 所有自动恢复路径共享授权状态 |
| aTrust 在 Hub 进程内，EasyConnect 由独立 Worker 执行 | [zju.go](../../internal/vpn/zju.go)、[easyconnect.go](../../internal/vpn/easyconnect.go) | 同时覆盖两条连接路径 |
| 路由决策存在原出口直连分支 | [routing.go:77](../../internal/vpn/routing.go#L77) | 授权检查在路由选择前；失效不能退成直连代理 |
| Worker 当前通过 stdin 的 `start` 配置运行，协议 v7 | `third_party/zju-connect/internal/desktop/run.go`、[protocol.go](../../internal/workeripc/protocol.go) | Worker 独立验许可，在网关认证和监听前拒绝无许可启动 |
| 桌面包内含 Worker、Capture、Relay，Windows 还含 Cleanup | [buildtool/main.go 的 buildBinaries](../../scripts/buildtool/main.go) | 分发包内所有业务执行组件纳入校验 |
| Relay 子进程有 share/import/pair/discovery 模式 | [process.go:350](../../internal/relay/process/process.go#L350) | 各模式都要限制，不能只限制分享按钮 |
| LAN 口令和配对设备认证均未检查 cf-auth 产品许可 | [server.go](../../internal/relay/server.go)、[device_auth.go](../../internal/relay/device_auth.go) | 分享接入方也必须获得产品授权 |
| 普通代理可配置非回环监听，现有用户名密码只认证代理使用者 | [model.go](../../internal/model/model.go) | 授权版限定回环监听，LAN 分享走可核验产品许可的 Relay |
| 系统凭据库已有“保存失败仅内存使用”的模式 | [secrets_mygo.go](../../internal/desktop/secrets_mygo.go)、[session_secrets.go](../../internal/store/session_secrets.go) | 复用模式保存授权凭据，不写入普通配置 |
| cf-auth 已有 public client、S256 PKCE、refresh rotation、RS256/JWKS | `cf-auth/src/oauth-client-policy.mjs`、`src/oauth.mjs`、`src/jwks.mjs` | 复用现有身份系统，不向安装包放 client secret 或服务端签名密钥 |
| 用户必须绑定 OAuth 应用对应 service 才能拿授权码；刷新时重新查绑定 | `cf-auth/src/oauth.mjs:536`、`src/oauth.mjs:855` | 以 service binding 作为使用白名单 |
| `listUserServices()` 合并直接与用户组授权，并过滤到期项 | `cf-auth/src/services.mjs:488` | 签发许可时查有效权限，回收需考虑用户组继承 |
| `/oauth2/introspect` 仅允许 confidential client | `cf-auth/src/routes/oauth2.mjs:178` | 保留此限制，新增供桌面 bearer token 使用的许可接口 |
| 回调地址当前按完整字符串匹配 | `cf-auth/src/routes/oauth2.mjs:69`、`src/oauth.mjs:542`；网页登录入口另见 `src/routes/session.mjs:670` | 为指定 public client 单独适配标准 OAuth2 随机回环回调 |
| 未发现产品设备登记、设备数量限制、运行许可接口 | cf-auth `src`、`migrations` 检索；现有表结构 | 这些属于本次新增能力，不能把登录支持当作已具备授权防扩散 |

预期效果：转发原版安装包不能直接使用；只有登录成功、处于白名单、设备已批准且运行许可有效，才能使用业务功能。用户掌握本机、二进制及源码时仍可修改程序绕过本地检查，不能承诺绝对防破解。当前已经分发的无授权旧版本也不能被新服务追溯禁用。此方案针对朋友间转发、共享账号、复制普通配置及直接运行包内组件等场景。

## 2. 建议采用的授权策略

以下是待实施的默认策略，不代表现有功能或已生效配置。

| 项目 | 默认决策 |
|---|---|
| 身份 | 每位朋友一个 cf-auth 账号，由管理员邀请或创建 |
| 白名单 | 创建 service `connect-hub-desktop`，仅绑定获批朋友；普通账号登录成功仍不能使用 |
| OAuth 客户端 | 独立 public client，认证方法 `none`，允许 `authorization_code` 和 `refresh_token`，授权码流程强制 S256 PKCE |
| OAuth scopes | `openid profile email offline_access`；按现有 consent 规则明确授予 |
| 产品权限 | service scopes：`desktop.use`、`relay.share`、`relay.join`、`cleanup.run`；默认只发 `desktop.use` |
| 授权期限 | 可配置永久或到期日；免费与是否可撤销无关 |
| 设备 | 每账号最多 2 台已绑定设备。首次启用某个名额由管理员批准。以后每次在 cf-auth 网页端解绑，都释放该名额用于换绑一台设备 |
| 同时运行 | 每台设备最多 1 个 Hub 运行实例；同一 Hub 的多个网关 Worker 共用许可，不额外占设备名额 |
| 首次及重启 | 必须在线取得本次运行许可；磁盘缓存不提供离线启动能力 |
| 运行许可 | 签名许可最长 70 分钟，受本次各功能的授权截止点约束 |
| 在线续期 | 运行时每 60 分钟静默续期，成功后重置计时。每次在线尝试总预算 5 秒，失败可在原许可剩余时间内退避重试。功能授权提前到期时，按实际 `exp` 收回过期权限 |
| 续期网络失败 | 暂停新增业务，已有业务可以运行至原许可 `exp`。正常 60 分钟续期点剩余约 10 分钟，失败和重试均不延长截止点 |
| 明确拒绝 | 收到账号禁用、权限撤销、设备撤销等有效拒绝响应，立即关闭业务入口并开始回收 |
| 睡眠恢复 | 重新验证前暂停业务；不能把暂停前的剩余时间重新计满 |
| 分享 | 初始未授权；具备 `relay.share` 的主机和 `relay.join` 的加入者均须持有效许可 |
| 原始代理 | 仅回环地址；不能以共享 SOCKS/HTTP 用户名密码代替对每位 LAN 加入者的许可校验 |
| 恢复操作 | 停止、撤回本软件的网络设置、故障恢复及卸载不依赖有效许可 |

每小时发生的是后台许可校验。已有凭据有效时，客户端自动续期，不弹登录框。首次登录、凭据失效或轮换结果不确定时才进入浏览器授权。正常重启在线取新许可，优先使用已保存的 refresh token。

朋友以 service 普通 `user` 身份使用。管理员邀请并授予 service 后，用户首次提交设备，管理员批准一个设备名额。之后用户可登录 cf-auth 的「我的设备」，经近期重新认证解绑旧设备，再确认待绑定的新设备，使用同一个名额。旧机器无需在线。管理员撤销设备、回收名额或禁用用户会终止相应自助换绑资格。默认采用直接用户绑定，产品权限同时受有效的用户组继承关系约束。

## 3. 身份认证与运行许可流程

```mermaid
sequenceDiagram
    participant U as 朋友
    participant H as Hub
    participant B as 系统浏览器
    participant A as cf-auth
    participant C as Worker / Capture / Relay
    U->>H: 启动
    H->>H: 默认锁定业务，先恢复上次遗留网络设置
    H->>B: 打开授权地址，携带 state / nonce / PKCE
    B->>A: 登录并确认授权
    A-->>H: 回环地址返回一次性 code
    H->>A: code + verifier 换取 token，无 client secret
    H->>A: token + 设备证明，登记设备
    A-->>H: pending，等待首次审批或网页换绑确认
    H->>A: 已批准设备证明 + 本次运行公钥，申请许可
    A->>A: 检查白名单、期限、scopes、设备、会话名额
    A-->>H: 最长 70 分钟的签名运行许可
    H->>C: 私有 IPC：许可 + 对组件随机挑战的签名
    C->>C: 独立验签、检查权限和截止点
    H->>H: 放行业务，启动代理/自动连接/允许的扩展
    loop 每 60 分钟后台续期
        H->>A: 设备证明 + 新的一次性挑战，续期
        A-->>H: 新许可或拒绝
        H->>C: 更新许可与存活状态
    end
    A-->>H: 后续检查发现用户/设备/权限已撤销
    H->>H: 锁定新请求，取消旧代次，回收业务
    H->>C: 撤销运行权限并停止
```

### 3.1 原生桌面 OAuth

1. Hub 先监听 `127.0.0.1:0`，得到随机端口，再打开系统浏览器。此处不复用 VPN 网关登录用的内嵌 WebView。
2. 每次生成独立 `state`、OIDC `nonce` 和 PKCE verifier，校验回调 state、授权响应 issuer、ID Token 的签名/issuer/audience/nonce/有效期；access token 不可用 ID Token 替代。
3. 回调限时、一次性消费，校验 HTTP 方法、路径、Host 和实际端口，不监听 `0.0.0.0`，不把 token 放到浏览器 URL、日志或剪贴板。
4. cf-auth 给该客户端新增明确的原生回环策略，例如 `native_loopback_redirect=true`，默认 false。只有该 public client 的指定 `http://127.0.0.1/desktop/oauth/callback` 允许改变端口；scheme、IP 字面量、路径和注册查询参数仍须一致。其他客户端继续精确匹配，禁止通配域名、任意路径、任意 `127.*` 地址或一般 HTTP 地址。
5. 标准 `/oauth2/authorize` 与其授权码签发路径使用同一受限匹配函数。code 换 token 时仍要求与本次授权码记录的实际 redirect URI 完全一致。旧网页登录入口继续精确匹配，桌面发起的登录与 consent 全程走标准流程。
6. refresh token 轮换必须串行化。收到新 token 后立即替换系统凭据库中的旧值；网络超时导致轮换结果不确定时不能反复使用旧 token，以免触发现有 family 撤销机制，应重新登录。

授权 HTTP 客户端使用固定 HTTPS issuer、系统正常证书校验和独立超时，不套用 VPN 网关的自签名/旧证书兼容逻辑。认证及续期不能经本应用自己的代理、分流 Dialer 或待授权会话建立循环依赖；需在现有原出口机制中验证 DNS/连接路径，同时保留宿主已有的其他 VPN 或网络出口策略。

### 3.2 设备与本次运行身份

- 首次绑定时，按本机操作系统用户、cf-auth 账号及 service 生成一对 P-256 设备密钥。私钥保存在该操作系统用户的系统凭据库，服务器只保存公钥并按 RFC 7638 计算 JWK thumbprint。服务端在 service 内对指纹设唯一约束，绑定归属取已认证的账号。`device_id` 是服务器生成的记录标识，设备名仅供网页辨认。
- 每次登记或续期都验证设备对服务端 challenge 的签名。只要还能取到同一把私钥，改机器名、网卡或重装应用本身不影响身份。系统重装、切换操作系统用户或丢失凭据库后需要换绑。首版不采集 MAC 地址、硬盘序列号、机器名指纹或组合硬件指纹。
- 设备私钥和 refresh token 分开存放，沿用 `SessionSecrets` 的错误处理模式，不使用 `SecretStoreFile`。新设备必须先成功持久化私钥，再提交可占名额的绑定请求。已持有的短期运行许可依原截止点处理。refresh token 写入失败时只保留在当前进程，重启需重新登录。
- 每次 Hub 启动另生成内存中的运行密钥和 `run_id`。服务端批准的短期许可绑定设备及运行公钥。持有许可文本但没有相应私钥，不能直接驱动另一个组件。
- 每次设备登记、许可签发/续期使用服务端一次性随机 challenge。证明绑定账号、client、service、设备公钥、运行公钥、动作、请求体哈希及挑战；challenge 到期与消费必须在服务端校验。使用现有 `jose` 和 Go 标准库实现标准签名，协议固定版本和消息编码，不自创加密算法，也不把此自定义挑战协议宣称为已实现 DPoP。
- 首版的「同一台设备」指持有同一设备私钥的安装身份。复制普通配置无法迁移身份，完整复制已导出的私钥则可能被识别成同一设备。服务端限制同一个设备身份同时只拥有一个当前运行会话。

## 4. cf-auth 需要增加的能力

### 4.1 权限检查顺序

桌面接口复用 `verifyOAuthUserAccessToken()`，固定预期 desktop client audience，并补充固定 issuer 验证。随后使用**服务端当前读取到的**用户 enabled、OAuth client enabled、有效 service binding 及 service scopes，不能只相信 access token 内早先签发的 `services` 或 `scope` 快照。

通过后继续检查设备批准状态、设备名额、运行会话状态、产品最低许可协议/构建版本，再签发许可。所有输入中的 user ID 以已验证 token 的 `sub` 为准。不得把通用 introspection 放宽成匿名接口，也不需要给桌面发 API key。

需要补一个权限期限细节：现有 `listUserServices()` 把 scopes 合并为并集，service 的 expiresAt 则取最长有效期，存在永久来源时不返回期限。这不能直接代表每个 scope 的有效期。例如短期直接授权提供 `desktop.use`、永久用户组只提供 `relay.join`，不能把桌面权限也视为永久。许可模块需按授权来源计算每个 feature 的有效截止点（同 feature 多个来源取其有效并集），再把本次包含的所有 feature 的截止点取最早值限制 exp；不要为此改变其他业务现有的合并语义。

撤销的效果按操作区分：

| 操作 | 对桌面授权的效果 |
|---|---|
| 退出 cf-auth 网页、撤销浏览器会话、撤回 OAuth consent | 保留现有 cf-auth 语义。它们与桌面解绑独立，网页提示使用「我的设备」停止旧设备 |
| 撤销 OAuth access token / refresh family | access token 撤销后拒绝该 token 的许可请求。refresh family 撤销后不能再换取新 token，现有 access token 仍按其状态和有效期处理 |
| 管理员踢出运行会话 | 撤销指定 `run_id`，并暂停该设备启动新运行。用户须在「我的设备」重新认证并显式恢复。后台刷新或重启不能清除暂停 |
| 用户解绑、管理员撤销设备、账号禁用或有效权限消失 | 立即拒绝受影响的新许可和续期。解绑保留可换绑名额，管理员撤销或回收不产生自助名额。旧签名许可的本地终止见 §5.1 |

### 4.2 拟新增接口

以下路径均为**新接口提案**，当前仓库不存在：

| 接口 | 认证及用途 |
|---|---|
| `POST /api/desktop/challenges` | 有效 desktop access token；创建短时、单次、绑定动作的挑战 |
| `POST /api/desktop/devices` | token + 设备持有证明。幂等登记，返回 `pending`、`approved`、`unbound` 或 `revoked` |
| `GET /api/desktop/devices` | desktop token 提供申请状态轮询，只返回本人设备信息 |
| `POST /api/desktop/leases` | token + 新挑战证明。按 `operation_id` 幂等创建、续期或返回同次许可 |
| `DELETE /api/desktop/leases/current` | token + 设备证明；注销当前运行会话；本地清理不等待网络成功 |
| `GET /api/session/desktop/devices` | 浏览器会话，列出本人绑定、申请、可换绑名额、最后续期及已发许可最晚到期时间 |
| `POST /api/session/desktop/devices/:id/unbind` | 浏览器会话与近期重新认证。解绑本人设备、撤销运行会话并释放名额 |
| `POST /api/session/desktop/devices/:id/bind` | 浏览器会话与近期重新认证。用户确认新机器上显示的设备申请识别码，占用本人释放的一个名额 |
| `POST /api/session/desktop/devices/:id/resume` | 浏览器会话与近期重新认证。显式恢复被踢出的已绑定设备 |
| `/api/admin/desktop/devices` | 沿用管理端权限与敏感操作复核；列出、批准、撤销、调整设备额度 |
| `/api/admin/desktop/sessions` | 沿用管理端权限；查看活跃运行会话并撤销 |

网页登录的写操作校验同源和防 CSRF 令牌，服务端按会话识别账号。换绑必须选中同一账号、已提交私钥持有证明的有效申请。设备申请识别码仅用于核对显示。待审批查询遵守 `Retry-After`，挑战、申请、换绑及续期按账号、设备和 IP 限流。解绑请求指定当前绑定代次，同一代次重试返回同一结果，迟到请求不得影响后来的绑定。

### 4.3 数据模型与并发

复用 `users`、`services`、`user_services`、用户组绑定、OAuth 客户端与刷新令牌表，补充：

| 新表（建议名） | 主要字段及约束 |
|---|---|
| `desktop_device_policies` | `(user_id, service_id)`、max_devices、enabled、revision；无配置采用固定默认策略 |
| `desktop_device_slots` | 已批准名额，记录账号、service、当前设备和绑定代次。用户解绑后原名额可换绑，管理员可回收。名额归属和换绑资格由服务端状态决定 |
| `desktop_devices` | id、user_id、service_id、public_key、key_thumbprint、name、state、approved_at、revoked_at、last_seen_at 及暂停运行标记。同一 service 的公钥指纹唯一。解绑和撤销均保留记录，旧身份不能自动重新获批 |
| `desktop_runtime_sessions` | device_id、绑定代次、run_id、run_key_thumbprint、client_id、lease_seq、leased_until、revoked_at。同设备最多一个可续期的运行实例，过期、释放或撤销后才可替换 |
| `desktop_auth_challenges` | nonce 的哈希、user/client/device、action、请求绑定、expires_at、consumed_at；短期保留并接入现有 retention |
| `desktop_lease_operations` | 以账号、设备、`run_id` 和 `operation_id` 唯一标记签发请求，保存请求摘要、已提交的 `lease_seq`、许可声明与签名 `kid`。过期后按保留策略清理 |

设备额度以已发放且未回收的名额为准，已绑定设备数量单独展示。解绑、撤销旧运行会话与释放其名额在一个事务中完成。换绑在一个事务中重新检查账号、service、名额归属和待绑定设备，再占用该名额。两个并发申请争用一个名额时只允许一个成功，管理员回收名额也使用相同约束。

许可写入、challenge 消费、操作记录和会话序号在同一事务提交。使用同一条受条件约束的写入及其触发器，或在 D1 `batch()` 中让后续语句依赖本次成功写入的唯一记录。条件更新命中零行须保证其余业务写入亦不生效，`batch()` 返回后检查行数仅用于判断响应。事务中检查当前设备、名额、会话、账号、应用和功能授权状态。若启用 D1 read replication，使用 `withSession('first-primary')` 读取签发依据，最终以事务内实时条件为准。

客户端为一次逻辑签发保留同一个 `operation_id`。若服务端已提交但响应丢失，客户端使用新 challenge 证明持有同一设备和运行密钥，并提交同一操作摘要。服务端再次验证当前授权状态，只从原结果重签相同 `jti`、`lease_seq` 和 `exp`，不会增加截止时间或重复占名额。原结果已过期或被新序号替代时返回相应状态，客户端可按当前权限开启新的逻辑操作。并发互斥、撤销、签名错误和响应丢失均加入 D1 集成测试。

新增迁移沿用现有编号序列；当前最后一个为 `migrations/0019_notification_global_settings.sql`，实施时重新确认下一个空号，避免与 cf-auth 既有工作冲突。

审计记录包含设备申请、批准、解绑、换绑、撤销、暂停恢复及策略变化。正常续期更新 `last_seen_at`，不产生永久审计行。复用现有限流、错误映射、管理端复核和保留期限机制。

### 4.4 运行许可及可信公钥

运行许可使用独立 RS256 签名密钥，私钥只配置在 cf-auth Worker secret 中；客户端、Helper 和安装包仅含公钥。可复用现有 `jose`/RSA 基础代码，但新封装应固定 token 类型，不能直接沿用默认 `typ=JWT` 后忽略用途区分。

```json
{
  "iss": "<固定 cf-auth issuer>",
  "aud": "connect-hub-runtime",
  "sub": "<user id>",
  "service_id": "connect-hub-desktop",
  "device_id": "<approved device id>",
  "run_id": "<this Hub run>",
  "cnf": { "jkt": "<run public key thumbprint>" },
  "device_jkt": "<approved device public key thumbprint>",
  "features": ["desktop.use"],
  "lease_seq": 1,
  "policy_revision": 1,
  "iat": 0,
  "nbf": 0,
  "exp": 4200,
  "jti": "<random lease id>"
}
```

示例时间只展示相对关系。真实值使用服务端 Unix 秒，`exp = min(now + 4200, service 及本次各 feature 的授权截止点)`。授权版业务运行同时要求 `desktop.use` 和操作对应的 feature。JWT protected header 固定 `alg=RS256`、已知 `kid`、`typ=connect-hub-license+jwt`。拒绝 ID Token、OAuth access token、未知算法、未知公钥、超长 TTL、字段类型异常及 audience/service 不符的 token。

首版在全部正式组件内置同一份许可公钥集合及固定 issuer/service/audience。不能接受由父进程随许可附带的任意公钥，否则伪造父进程即可自行签发许可。轮换采用“先发布含当前和下一把公钥的版本 → 再切服务端签名 key → 停用旧版本/旧 key”的顺序；子进程不需要联网拉取可信密钥。OAuth ID Token 的 JWKS 校验仍独立走固定 HTTPS issuer。

共享验签建议增加于固定 fork 的公开纯 Go 包 `hublicense`，供 Worker 和 Hub/Helper/Relay/Cleanup 使用。它只负责有界 token 解析、声明验签、挑战证明及时间规则，不依赖 GUI、不联网、不嵌入服务端私钥；产品信任配置由各正式可执行入口固定传入。这样无需让内核导入产品的 `internal` 包，也不新增第三个仓库或循环依赖。

## 5. aTrustHub 的执行边界

新增 `internal/license`，负责浏览器授权、凭据、设备申请、续期、线程安全状态、权限检查及订阅。GUI 展示状态并发起操作，实际放行由后端检查；测试通过显式接口注入替身，不提供用户可设置的 `SKIP_AUTH` 环境变量。

| 执行边界 | 修改位置 | 必须保证 |
|---|---|---|
| 装配及初始页面 | `internal/desktop/app.go`、`window_lifecycle.go`、`view.go`，新增授权页 | 未授权只开放登录/状态/诊断/恢复/退出；不启动业务 listener 或网关认证 |
| 主程序提前返回的子模式 | `Run()` 内 capture launcher、browser supervisor、proxy watchdog 分支 | 启动业务需证明与许可；只做原设置恢复的 watchdog 分支按恢复规则执行，不能成为免授权启动入口 |
| 自动流程 | `Manager.Start/Apply/Connect/ConnectAll/Reconnect` 及各种恢复 ticker | 每次起作用前检查本次许可及代次；迟到回调不能重新上线 |
| TCP/UDP/DNS 数据入口 | `internal/vpn/manager.go`、`routing.go`、`captured.go`、`dns.go`、`dns_route.go`、`localdial.go` | 入口前验权限；不能进入 direct 分支来绕过；现有流随运行 context 关闭 |
| aTrust 进程内连接 | `internal/vpn/zju.go` 及连接器装配 | 认证前校验；挂在运行 context 下，撤销时中止在途登录和会话 |
| EasyConnect Worker | `internal/vpn/easyconnect.go`、fork `internal/desktop/run.go/control.go` | 先验许可与持有证明，再处理账号及监听；独立截止定时器关闭已建立的 SOCKS/TCP/UDP 会话 |
| 本机软件及接管 | `internal/localapps/manager.go`、`takeover/controller.go`、desktop 接管装配 | 启动/恢复都验；撤销后停止本软件转发和接管，不能任意杀掉用户的数据库/浏览器等业务进程 |
| Linux 特权助手 | `internal/capture/protocol_linux.go/service_linux.go`、system/alias 控制路径 | `attach`、`alias_prepare`、`system_start/sync/publish` 等业务操作必须有许可；原有 UID/socket/owner 校验继续执行 |
| Windows 特权助手 | `internal/wincapture/protocol.go`、服务和管道处理 | 同样独立验许可，保留 UAC/管道身份/资源所有权检查 |
| macOS 特权助手与系统网络设置 | `internal/desktop/platform_darwin.go`、`resource_tun.go`、`systemproxy_darwin.go`、`systemproxy_watchdog_darwin.go` | 提权助手独立检查许可并在到期时停止 TUN 业务。系统代理、DNS 和路由可按可信恢复记录回滚 |
| Relay 本地子进程 | `internal/relay/process` 的全部业务模式 | 直接运行 EXE 或构造旧 stdin 配置均不能启动业务；子进程自己到期停止 |
| Relay 远程接入 | `server.go`、`client.go`、`device_auth.go`、`pairing_wire.go`、契约 | 分享者和加入者均验产品许可，见下节 |
| Cleanup | `internal/cleanup/client`、`cmd/app-cleanup`、任务协议 | 新扫描/清理需要 `cleanup.run`；撤销后不得启动下一变更步骤；当前步骤停在可恢复检查点 |
| 网络恢复及卸载 | `window_lifecycle.go`、平台 recovery、Cleanup restore | 无有效许可时仍可基于来源和目标均已验证的本软件恢复记录执行回滚 |
| 构建和更新 | `scripts/buildtool/main.go`、`packaging/build-inputs.json`、更新流程 | 所有组件带相同信任配置，拒绝未授权旧组件混装，不把用户更新至旧的无授权分发包 |

### 5.1 状态、取消与恢复

状态最少包括：`locked`、`authorizing`、`device_pending`、`active`、`degraded`、`revoking`。只有 active 能发起新业务；degraded 仅允许已有业务在原许可内收尾；revoking 不接受任何旧 active 回调。

进入 `degraded` 时，经私有控制通道同步到 Worker、助手和 Relay。Relay 停止接收新会话和 CONNECT、DNS 等新请求，既有流按原许可到期结束。控制通道丢失时，组件自行停止接受新业务。成功续期并应用新许可后才恢复入口。若新许可减少功能，对应既有流也随即关闭。远端 Relay 按其收到的状态通知和已验证许可截止时间判定，协议心跳不能延长产品许可。

新增可重入的业务停用路径，例如 `SuspendAuthorizedWork(ctx)`：先关闭门禁、提升运行代次并取消旧 context，再停止分享/代理/转发及在途连接，撤回本软件的接管路由、DNS、系统代理。对已建立连接维护关闭能力，不能只在下次 Dial 时检查。并发启动须在提交成功结果前再次核对代次和许可。

不能直接把 `app.shutdown()` 当作锁定流程：它通过 `shutdownOnce` 永久结束窗口和 ticker。`Manager.Close()` 也永久关闭 health/monitor channel；`DisconnectAll()` 则没有关闭聚合 listener。应增加可恢复的暂停/清空业务生命周期，或明确销毁重建整个运行域，避免重新登录后死锁或恢复不全。

成功续期刷新截止点，失败不能刷新。使用在线校验建立的时间基准与进程内单调截止点；时间回拨、异常时间跳变、睡眠恢复进入暂停和重新校验，而非依赖可编辑的 `lastVerifiedAt`。子组件的截止时间不得晚于服务端签名 exp；旧 seq、旧 run_id、旧 challenge 一律拒绝。

若某项功能授权先于下一次小时续期到期，客户端在截止点收回相应功能并立即尝试获取当前仍有权使用的功能许可。该特例按旧许可 `exp` 触发一次，避免在服务端返回同一短期限时反复签发。因许可整包到期而暂停的入口仅在收到有效新许可后恢复。

解绑或撤销提交后，服务端立即拒绝旧设备或会话的后续签发。客户端在线且定时任务正常时，通常在下次后台续期发现撤销，预算约为 60 分钟加 5 秒。断网时，已签发许可最多有效到签发后 70 分钟或更早的授权期限。收到明确拒绝或达到截止点后，业务连接关闭目标为 5 秒内。系统设置恢复失败时保留恢复日志并重试。

自助解绑成功即允许新机器换绑。旧机器和远端 Relay 手中的已签发许可可能在截止前仍然有效，网页显示该截止时间。这里的名额限制适用于服务端可签发和续期的绑定。正常退出时尽力释放运行会话。若异常退出且释放未送达，同一设备重启显示残留会话的截止时间并在释放或到期后重试，避免悄悄顶掉仍在运行的实例。

许可到期的判定和截止定时器存在于 Worker、Relay 及助手自身，不能只依赖 GUI 的 stop 命令。组件启动先发新的随机挑战，Hub 用本次运行私钥对组件身份/挑战/许可摘要/操作签名；组件验签及许可绑定后才放行。长期业务通过既有私有控制通道更新许可；只有存活 ping 而没有新有效许可不能续命。私钥及 refresh token 不发送给子组件，许可和证明不放命令行或环境变量。

Linux 常驻助手可以继续待命，但到期必须释放业务接管；恢复 cached DNS 原出口所需的有界日志/保护可继续存在，它不能继续提供 VPN 授权。所有恢复仍受原资源所有权、UID、路径和备份验证约束。

Windows Cleanup 的免许可恢复须在提权侧统一验证。恢复记录由本机提权组件创建并保护，校验记录来源、原任务和用户归属、允许恢复的准确目标、载荷完整性以及路径重解析。现有 `--restore` 和任务协议都经同一验证入口。旧版备份如需迁移，也必须核验目标和载荷。`cmd/app-cleanup/main.go:126`、`internal/cleanup/service/checkpoint.go:70` 和 `internal/cleanup/service/restore_windows.go:77` 为此次改造位置。

### 5.2 局域网分享必须覆盖两端

当前配对设备的 Ed25519 身份用于授权访问某台分享主机，与 cf-auth 的产品许可是不同权限；两者都要通过。只给分享主机加产品登录仍会允许别人用旧协议拿到共享资源。

1. 新版分享会话建立必须附加入者的短期许可，并用许可绑定的运行私钥对本次 TLS 会话挑战及 share ID 做签名，防止只复制许可文本；分享主机同时验证自己的 `relay.share` 和加入者的 `relay.join`。
2. 对口令接入、已配对设备重连、首次配对完成后的会话创建全部执行检查；不把 LAN 口令、PIN 或设备配对批准当成产品授权。
3. 加入者许可续期后通过受保护的控制请求更新。LAN 的 5 秒心跳与 15 秒连接租约不能延长产品许可；产品许可到期则关闭该客户端所有 CONNECT/DNS/TCP 流。分享者许可到期停止整个分享。
4. 明确升级 LAN 协议主版本或要求不可降级的新能力；授权版服务端拒绝没有产品许可的旧端。旧版分享服务器无法提供该保证，授权版客户端也不自动回退旧协议。
5. 普通 SOCKS/HTTP listener 仅允许回环，导入旧 LAN 监听配置时提示并迁移为回环，其他网关配置保留。LAN 转发必须经过上述 Relay 许可校验。

如果朋友持有系统权限后自行搭建转发代理，软件无法可靠阻止；本方案关闭的是原版产品直接提供的无许可分发路径，不把客户端约束描述成对任意网络重分发的保证。

## 6. 分阶段实施计划

以下均为未实施任务。每阶段单独提交涉及的产品、fork、cf-auth 改动及验证记录。人日为开发工作量估算，三平台设备及双机联调另计。

| 阶段 | 交付内容与具体位置 | 依赖与通过条件 | 估算 |
|---|---|---|---|
| P0 契约与基线 | 固定 cf-auth 提交和内核检出。定义错误码、签名字段、绑定代次、续期、撤销、换绑及恢复规则，确定协议测试向量 | 形成接口及跨语言测试向量，列出三平台的业务与恢复入口 | 1–2 日 |
| P1 cf-auth 许可服务 | 新增 `src/desktop-devices.mjs`、`desktop-licenses.mjs`、`routes/desktop.mjs`、设备自助及管理路由和 D1 迁移，适配 OAuth 回环，增加「我的设备」与审计 | 白名单、设备批准、解绑换绑、名额竞争、续期幂等与撤销测试在 workerd/D1 环境通过。现有 OAuth 客户端通过回归 | 3–5 日 |
| P2 Hub 登录与门禁 | 新增 `internal/license`、授权页面和凭据项；修改 desktop 装配、Manager/路由/DNS/本机软件；实现可恢复停用路径和 serial refresh | 未授权从冷启动到后台均无业务副作用；撤销关闭已有连接；重新授权恢复且旧回调不能上线 | 2–3 日 |
| P3 组件独立执行限制 | fork 新增纯 Go `hublicense`，Worker/Helper/Relay/Cleanup 增加挑战、许可更新及到期处理，同时验证 Windows 恢复记录来源、更新 IPC 和内核锁 | 独立组件拒绝无许可业务，未验证的备份不能走免许可恢复，三平台均可执行可信恢复 | 3–5 日 |
| P4 分享许可和传播边界 | 升级 LAN 会话协议，两端许可及持有证明；覆盖口令/配对/自动重连；普通代理限制回环；scopes 动态撤销 | 无产品授权机器即便持有分享口令或旧设备凭据也不能访问；已有流到期关闭，不能降级 | 1–2 日 |
| P5 完整验收与分发 | Windows、Linux、macOS 实机验收及双机联调，覆盖休眠、断网、重启、升级。macOS 首发打包覆盖 arm64、amd64。补齐用户自助换机和管理员操作说明 | 第 7 节用例有正式包对应证据，三平台回归完成 | 3–5 日 |

建议按 P0 → P1 → P2 → P3 → P4 → P5 实施；P1 的签名字段与 P3 的验签向量同步冻结。P0–P4 尚未完成时只在内部测试，不给朋友分发称为“强制授权版”的半成品。

兼容和回退：新增表默认不影响其他 service；原生回环策略默认关闭；现有用户配置继续加载，授权凭据独立存储。授权服务故障可回退服务实现/迁移的增量，已分发客户端继续按有界许可失效，**不添加故障时自动免授权的回退**。客户端回退仅到仍执行授权的兼容版本；旧无授权版本不在可用回退清单。

## 7. 验收清单

| 场景 | 必须观察到的结果 |
|---|---|
| 冷启动未登录，同时配置 AutoConnect、分享、自动接管 | 只展示授权状态；无网关认证、业务代理、分享监听、接管规则及业务子进程 |
| 登录有效但无 service 或无 `desktop.use` | 拒绝运行；界面与后端结果一致 |
| 新设备/第 3 台设备/并发设备批准 | 没有已释放的名额时需审批，额度原子生效 |
| 网页解绑及换机，包括旧机器离线、重复解绑和并发换绑 | 仅本人可解绑并使用释放的名额。旧设备不能再取得许可，网页显示已签发许可的截止时间。竞争同一名额仅允许一个成功，旧解绑重试不影响新绑定 |
| 改设备名称、换网卡、重装应用、重装系统、切换 OS 用户 | 凭据库保留同一设备私钥时仍识别同一设备。私钥丢失或不可用时引导用户自助换绑，申请失败不占名额 |
| 复制安装包、config、许可 JSON 到另一机器 | 仍需账号、设备批准和对应私钥；复制普通文件不产生授权 |
| 直接启动 Worker/Relay/Capture/Cleanup | 缺许可或持有证明拒绝业务；恢复模式仅允许既有恢复 |
| 管理端禁用、撤销设备、踢出运行会话 | 不能再续期，在约定时间内关闭已存在的 TCP/UDP/DNS/分享流。被踢出的设备重启仍暂停，用户重新认证后可以显式恢复 |
| 持续使用超过一小时，账号或功能授权临近到期 | 正常运行静默每 60 分钟续期，TTL 不超过 70 分钟，`exp` 不越过授权期限或因失败而延长 |
| 不同来源的 scopes 有不同到期日 | 每个已签发 feature 的截止点都不越界，永久用户组的其他 scope 不延长短期 `desktop.use` |
| 撤销直接绑定但仍有用户组授权 | 管理端显示有效权限来源，不能误报“完全撤销”；设备/账号禁用立即阻止续期 |
| 服务离线/网络超时/TLS 错误/异常响应 | 不建立新权限；旧许可不延长；启动仍强制联网 |
| 本产品代理/TUN/分域 DNS 正在运行或已经停止 | 授权请求不循环依赖自己的业务会话，正常 HTTPS 验证不因网关兼容设置被放宽 |
| refresh 轮换、多并发请求、响应丢失 | 单路刷新，不重复消费旧 refresh token；结果不确定回登录 |
| 旧 token、错误 iss/aud/service、HS256/none、未知 kid | 拒绝；不访问凭据中的任意 jku/x5u 来信任新公钥 |
| challenge 重放、另一 run/设备/动作的证明 | 拒绝；重复 nonce/seq 不改变截止时间 |
| 许可已提交但响应丢失，续期与解绑并发 | 同一操作改用新 challenge 重试，返回原序号及原截止时间。撤销后的重试拒绝。条件更新零行时无部分业务写入 |
| 回调错误 state/nonce/issuer，伪造 Host、取消、超时 | 交易失败并销毁临时状态；只监听回环随机端口 |
| 非原生客户端使用随机回调端口/非回环 HTTP | 仍按原精确规则拒绝 |
| 撤销时正在登录/重连/恢复接管/发布资源 | 旧代次结果被丢弃，不重新创建 listener 或路由 |
| GUI 崩溃/被强杀/冻结 IPC/仅伪造 keepalive | 子组件独立过期；系统恢复保留日志，原业务不可继续 |
| 只复制父进程启动消息或传入攻击者公钥 | 组件随机挑战/内置可信 key 拒绝，不能自行签发许可 |
| 只有分享口令、配对私钥或旧版 LAN 客户端 | 无 `relay.join` 许可不可访问；新版不得降级 |
| 撤销分享方或加入者 scopes | 相应服务/客户端现有流关闭，LAN 心跳不能续产品许可 |
| 续期失败后 Relay、Worker 或助手仍在运行 | 原有流到原截止点结束。新会话、新 CONNECT 及新 DNS 请求被拦截，验证独立组件控制通道中断时同样关闭新增入口 |
| 把普通代理设为 0.0.0.0/局域网地址 | 受许可版策略拒绝或明确迁移回环，不变成共享入口 |
| 时间回拨、休眠跨过许可期限、重启后载入旧许可 | 不复活许可；恢复前在线验证 |
| 凭据库不可用/写入失败/旧配置选了文件凭据 | 不泄漏 refresh token/私钥到配置或明文 fallback；可明确进入仅本次会话模式 |
| 锁定后重新登录、切账号、换设备 | 旧运行域彻底结束，新运行可用，无重复 listener/死锁 |
| 未授权时修复路由/DNS/系统代理或卸载 | 可以恢复本软件的变更，不影响其他 VPN/网络工具 |
| Cleanup 收到来源不可证或目标超出范围的备份 | CLI 与任务协议均拒绝免许可恢复，可信的本机恢复记录仍可用 |
| macOS 首发实机 | 浏览器回环登录、钥匙串、系统代理、全局 TUN、休眠恢复、Relay 与助手许可到期及网络回滚均有证据。两种架构均验证打包及其组件启动 |
| Cleanup 变更途中失效 | 安全检查点退出、日志可恢复，不直接 Kill 导致半清理状态 |
| 公钥轮换、组件混装、产品升级 | 兼容版本可验；未知 key/旧组件拒绝业务，不提供免授权回退 |

自动化覆盖 cf-auth Node 单测、workerd/D1 原子行为、Go 验签与时钟、Manager 状态及竞态、真实子进程与 LAN 协议。提前使用测试时钟验证完整续期周期，实机使用正式参数检查 Windows、Linux、macOS 的持续连接到期与网络恢复。跨语言测试向量覆盖 JWT、ES256 证明和重放。受影响核心包目标覆盖率为 80% 以上。

## 8. 当前验证记录

- 2026-12-03 审阅时，`cf-auth` OAuth、JWKS 和服务绑定相关测试通过 43 项，workerd/D1 通过 17 项。全量 Node 单测 293 通过、1 跳过、1 失败。失败项为 `cf-auth/test/retention.test.mjs:284`，固定的 2026-07-01 样本在当前日期已超出 90 天保留窗口。
- 2026-12-03 审阅时，aTrustHub `go run ./scripts/buildtool -development -action check` 因实际子模块检出与锁不一致失败，版本见 §1。
- 2026-11-27 初稿记录了 IPC/组件与部分 Store、Manager 单测通过。完整 Store、VPN 回归受当时的端口监听限制影响。首发仍需按 §7 在固定内核及三平台正式包上验收。

## 9. 管理员与朋友看到的结果

朋友首次打开看到「登录并申请使用」，完成浏览器登录和审批后进入现有界面。后台续期通常无感。换机时可登录 cf-auth 网页查看已绑定设备，解绑旧机，登录新机并在网页核对申请。授权不可用时显示具体原因以及重试、管理设备或退出入口。

管理员继续在 cf-auth 管理账号和 service，可审批或回收名额、撤销设备、管理运行会话和功能权限。cf-auth 处理身份、权限、设备和许可。VPN 网关认证与业务流量继续由客户端和网关处理。

## 10. 官方资料核对

- RFC 8252 §6、§7.3、§8.1、§8.5：系统浏览器、原生应用 PKCE、回环随机端口与 public client。已读取 `https://www.rfc-editor.org/rfc/rfc8252.txt`。
- RFC 7638 §3：服务端计算设备公钥的 JWK thumbprint。`https://www.rfc-editor.org/rfc/rfc7638.html`。
- Cloudflare D1 官方 `D1Database` 文档：`batch()` 事务回滚及 `withSession('first-primary')` 语义；已通过官方文档和 Context7 的 `/cloudflare/cloudflare-docs` 资料核对。地址为 `https://developers.cloudflare.com/d1/worker-api/d1-database/`。
- 不依据这些资料推断 cf-auth 已实现设备许可；具体复用能力仍以第 1 节的工作树源码为准。本方案未估算 Cloudflare 价格或承诺平台请求额度。

## 11. 补充核查文件清单

以下路径均为本次读取或定向检索过的相关文件；前文表格已解释核心文件的作用。它们均未修改。

- aTrustHub 构建/说明：`README.md`、`go.mod`、`packaging/build-inputs.json`、`scripts/buildtool/main.go`、`docs/plans/component-boundaries-2026-11-26.md`。
- aTrustHub 可执行入口：`cmd/connect-hub/main.go`、`cmd/app-relay/main.go`、`cmd/app-helper/main_linux.go`、`cmd/app-cleanup/main.go`。
- aTrustHub 桌面：`internal/desktop/app.go`、`window_lifecycle.go`、`state_ticker.go`、`secrets_mygo.go`、`lanshare.go`、`capture_linux.go`、`helper_setup_linux.go`、`cleanup.go`（后七项同在 `internal/desktop/`）。
- aTrustHub VPN：`internal/vpn/manager.go`、`easyconnect.go`、`zju.go`、`routing.go`、`captured.go`、`flow.go`、`dns.go`、`dns_route.go`、`localdial.go`（后八项同在 `internal/vpn/`），以及 `internal/vpn/contract/session.go`。
- aTrustHub 状态与组件：`internal/model/model.go`、`internal/store/store.go`、`internal/store/session_secrets.go`、`internal/components/contract.go`、`internal/workeripc/protocol.go`、`internal/workeripc/generate.go`、`internal/workeripc/cmd/protogen/main.go`。
- aTrustHub 本机执行：`internal/localapps/manager.go`、`internal/localapps/takeover/controller.go`、`internal/capture/protocol_linux.go`、`internal/capture/service_linux.go`、`internal/wincapture/protocol.go`、`internal/cleanup/client/client.go`。
- aTrustHub 分享：`internal/relay/process/process.go`、`internal/relay/server.go`、`internal/relay/device_auth.go`、`internal/relay/pairing_wire.go`、`internal/relay/transport.go`、`internal/relay/contract/protocol.go`。
- fork：`third_party/zju-connect/cmd/connect-hub-worker/main.go`、`third_party/zju-connect/internal/desktop/run.go`。
- aTrustHub 验证：`internal/store/session_secrets_test.go`、`internal/store/store_test.go`、`internal/vpn/manager_test.go`、`internal/workeripc/protocol_test.go`、`internal/components/contract_test.go`。
- cf-auth 说明/结构：`package.json`、`docs/oidc-integration.md`、`src/index.mjs`、`src/worker.mjs`、`src/app.mjs`、`src/d1-db.mjs`。
- cf-auth 业务：`src/oauth.mjs`、`src/oauth-client-policy.mjs`、`src/oauth-request.mjs`、`src/routes/oauth2.mjs`、`src/routes/admin/clients.mjs`、`src/routes/admin/services.mjs`、`src/services.mjs`、`src/access-governance.mjs`、`src/scopes.mjs`、`src/verify.mjs`、`src/jwks.mjs`、`src/jwt.mjs`、`src/crypto-util.mjs`，以及迁移目录的回调/绑定/令牌/设备能力定向检索。
- cf-auth 验证：`test/oauth2-standard.test.mjs`、`test/openid-client-interop.test.mjs`、`test/p1-sessions-keys-jwks.test.mjs`、`test/services.test.mjs`。
- 范围辨识时读取的其他实现：同级 `connect-hub/README.md`、`go.mod`、`cmd/connect-hub/main.go`、`internal/ui/service.go`、`internal/app/app.go`、`reconnect.go`、`unified.go`、`capture.go`、`helperproc.go`（后四项同在 `internal/app/`），以及定向检索的 `internal/worker/server.go`、`protocol.go`、`data.go`、`data_unix.go`、`server_test.go`（后四项同在 `internal/worker/`）和 `cmd/connect-worker/main.go`、`cmd/connect-relay/main.go`、`cmd/connect-helper/main.go`、`cmd/connect-cleanup/main.go`。用户确认范围后不将其作为本次改造对象。
- 顶层历史参考：`easy-connect/docs/implementation-plan.md`；该文档部分描述早于当前代码，未当成实现证据。
- 执行说明：`/home/ehzyil/.codex/AGENTS.md`、`/home/ehzyil/.codex/skills/cloudflare/SKILL.md`。
