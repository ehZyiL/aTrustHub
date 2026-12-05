# aTrustHub 使用授权方案与实施计划

初稿 2026-11-27，修订于 2026-12-04。P0–P4 的代码已提交（aTrustHub `26c00d8`、cf-auth `67d5f48`）；尚未闭环的是内核分支推送（见验证记录 §5 待办）、P3 的 Android 锁定工具链矩阵（`./scripts/android.sh test --variant all`）、P4 的 Android 导入/分享回归和 P5 三平台与双机验收。验证记录与同事评审步骤见 [review/desktop-licensing-2026-12-03.md](../review/desktop-licensing-2026-12-03.md)。

产品范围为 `easy-connect/aTrustHub` 桌面版。Windows、Linux、macOS 纳入首发验收。认证与授权复用 `cf-auth`，仓库版本与验证命令见同一份验证记录。

## 1. 结论与源码依据

采用 **cf-auth 账号白名单、首次设备名额审批、自助换机、签名运行许可和组件独立校验**。朋友免费使用，每人使用独立账号。

单纯在窗口里增加登录页不足以满足要求。授权失效时必须停止现有连接并禁止自动恢复，同时允许恢复本软件修改过的系统网络设置。

核查基线：

- aTrustHub 审阅基线为 `780fa70513c77743c646443cbbc095ccecbec281`；P0–P4 的实现提交为 `26c00d8`（分支 `feat/desktop-licensing`，工作树干净）。
- 当前 gitlink、内核检出与构建锁均为 `de9d8333e0777d99c4f87b20dea915342deadbb4`（`65aa31b` 加两次许可校验修复，见验证记录 §5）。Go 1.27.4 下 `bash scripts/build.sh -development -action check` 通过。[构建锁](../../packaging/build-inputs.json#L4)
- `cf-auth` OAuth/D1 审阅基线为 `84e0c52e707d97728cf7e8f6d4de945b7b679568`；桌面授权提交为 `67d5f48`（`main`，父提交 `84c6682` 升级 wrangler 与 Workers 测试池）。跨仓库代码位置以下用 `cf-auth/` 标注。
- 下文行号以 aTrustHub `26c00d8`、cf-auth `67d5f48` 为准；这些文件仍会随改动移动行号，核对时优先按符号名检索。

| 原始行为与当前兼容边界 | 代码依据 | 授权版要求 |
|---|---|---|
| 主程序直接进入桌面 | [main.go](../../cmd/connect-hub/main.go)、[app.go](../../internal/desktop/app.go) | 构造授权管理器，默认锁定业务能力 |
| 窗口启动与分享恢复 | [window_lifecycle.go:86](../../internal/desktop/window_lifecycle.go#L86) | 首次在线授权成功后才能启动或恢复 |
| `Manager.Start()` 启动聚合代理并自动登录，`Apply()` 可重连和重启代理 | [manager.go:361](../../internal/vpn/manager.go#L361) | 覆盖初次启动和后续重连 |
| 状态 ticker 为 1 秒，另有 3 秒维护循环 | [state_ticker.go:17](../../internal/desktop/state_ticker.go#L17)、[window_lifecycle.go:126](../../internal/desktop/window_lifecycle.go#L126) | 所有自动恢复路径共享授权状态 |
| aTrust 在 Hub 进程内，EasyConnect 由独立 Worker 执行 | [zju.go](../../internal/vpn/zju.go)、[easyconnect.go](../../internal/vpn/easyconnect.go) | 同时覆盖两条连接路径 |
| 路由决策存在原出口直连分支，与网关分流共用 `dialRoute` 入口 | [routing.go:78](../../internal/vpn/routing.go#L78) | 授权检查在路由选择前；失效不能退成直连代理 |
| Worker IPC 仍为 v7。授权版先发 `license_begin`，Worker 返回 `license_challenge`，Hub 发 `license_grant` 并收到 `license_ready` 后才发 `start` | [worker_license.go](../../internal/vpn/worker_license.go)、`third_party/zju-connect/internal/desktop/run_license.go` | 授权 Worker 拒绝直接发 `start` 的旧 Hub。授权 Hub 收不到旧 Worker 的有效许可应答时终止启动 |
| 桌面包内含 Worker、Capture、Relay，Windows 还含 Cleanup | [buildtool/main.go 的 buildBinaries](../../scripts/buildtool/main.go) | 分发包内所有业务执行组件纳入校验 |
| Relay 子进程有 share/import/pair/discovery 模式 | [process.go](../../internal/relay/process/process.go) | 各模式都要限制 |
| LAN 口令和配对设备认证均未检查 cf-auth 产品许可 | [server.go](../../internal/relay/server.go)、[device_auth.go](../../internal/relay/device_auth.go) | 分享接入方也必须获得产品授权 |
| 普通代理可配置非回环监听，现有用户名密码只认证代理使用者 | [model.go](../../internal/model/model.go) | 授权版限定回环监听，LAN 分享走可核验产品许可的 Relay |
| 系统凭据库已有“保存失败仅内存使用”的模式 | [secrets_mygo.go](../../internal/desktop/secrets_mygo.go)、[session_secrets.go](../../internal/store/session_secrets.go) | 复用模式保存授权凭据，不写入普通配置 |
| cf-auth 已有 public client、S256 PKCE、refresh rotation、RS256/JWKS | `cf-auth/src/oauth-client-policy.mjs`、`src/oauth.mjs`、`src/jwks.mjs` | 复用现有身份系统，不向安装包放 client secret 或服务端签名密钥 |
| 用户必须绑定 OAuth 应用对应 service 才能拿授权码；刷新时重新查绑定 | `cf-auth/src/oauth.mjs` 的 `issueAuthorizationCode` / `refreshAccessToken` | 以 service binding 作为使用白名单 |
| `listUserServices()` 合并直接与用户组授权，并过滤到期项 | `cf-auth/src/services.mjs` 的 `listUserServices` | 签发许可时查有效权限，回收需考虑用户组继承 |
| `/oauth2/introspect` 仅允许 confidential client | `cf-auth/src/routes/oauth2.mjs` 的 `authenticatedClient(…, confidentialOnly)` | 保留此限制，新增供桌面 bearer token 使用的许可接口 |
| 回调地址当前按完整字符串匹配 | `cf-auth/src/routes/oauth2.mjs:72`、`src/oauth.mjs:805`；网页登录入口另见 `src/routes/session.mjs:643` | 为指定 public client 单独适配标准 OAuth2 随机回环回调 |
| 原有 cf-auth（迁移 `0001`–`0020`）没有设备登记、设备额度与运行许可接口 | cf-auth `migrations/`、`src/` 检索 | 本次以 `0021_desktop_licensing.sql` 与 §4 接口新增；不能把登录支持当作已具备授权防扩散 |

预期效果：转发原版安装包不能直接使用；只有登录成功、处于白名单、设备已批准且运行许可有效，才能使用业务功能。用户掌握本机、二进制及源码时仍可修改程序绕过本地检查，不能承诺绝对防破解。当前已经分发的无授权旧版本也不能被新服务追溯禁用。此方案针对朋友间转发、共享账号、复制普通配置及直接运行包内组件等场景。

## 2. 建议采用的授权策略

以下是本方案采用的默认策略，P0–P4 的代码已按此实现；线上生效值仍以 cf-auth 环境配置为准（§4.1 与[评审方案](../review/desktop-licensing-2026-12-03.md) §3）。

| 项目 | 默认决策 |
|---|---|
| 身份 | 每位朋友一个 cf-auth 账号，由管理员邀请或创建 |
| 白名单 | 创建 service `connect-hub-desktop`，仅绑定获批朋友；普通账号登录成功仍不能使用 |
| OAuth 客户端 | 独立 public client，认证方法 `none`，允许 `authorization_code` 和 `refresh_token`，授权码流程强制 S256 PKCE |
| OAuth scopes | `openid profile email offline_access`；按现有 consent 规则明确授予 |
| 产品权限 | service scopes：`desktop.use`、`relay.share`、`relay.join`、`cleanup.run`；默认只发 `desktop.use` |
| 授权期限 | 可配置永久或到期日；免费与是否可撤销无关 |
| 设备 | 默认 2 个已绑定名额，管理端可按用户覆盖。登记、审批和换绑需要当前有效的 `desktop.use`。启用 `DESKTOP_AUTO_APPROVE=1` 且有名额时自动批准。名额满时保留申请并说明占用情况。解绑释放名额，用户可主动检查授权以重试。有未解除的设备撤销时，新设备由管理员审批，其他已绑定设备可继续续期。额度下调不得低于已占用名额 |
| 同时运行 | 每台设备最多 1 个 Hub 运行实例；同一 Hub 的多个网关 Worker 共用许可，不额外占设备名额 |
| 首次及重启 | 重启优先在线取新许可。服务端不可达时，可用系统凭据库中缓存的许可继续，直到它自己的 `exp`（最长 70 分钟）；缓存许可必须验签通过、未过期、设备与运行密钥匹配。任何明确拒绝都会清掉缓存并锁定 |
| 运行许可 | 签名许可最长 70 分钟，受本次各功能的授权截止点约束 |
| 在线续期 | 运行时每 60 分钟静默续期，短期许可提前续期。单次 HTTPS 请求预算 10 秒，整个流程预算 25 秒。失败可在原许可剩余时间内退避重试。功能授权提前到期时，按实际 `exp` 收回过期权限 |
| 续期网络失败 | 暂停新增业务，已有业务可以运行至原许可 `exp`。正常 60 分钟续期点剩余约 10 分钟，失败和重试均不延长截止点 |
| 明确拒绝 | 收到账号禁用、权限撤销、设备撤销等有效拒绝响应，立即关闭业务入口并开始回收 |
| 睡眠恢复 | 重新验证前暂停业务；不能把暂停前的剩余时间重新计满 |
| 分享 | 初始未授权；具备 `relay.share` 的主机和 `relay.join` 的加入者均须持有效许可 |
| 原始代理 | 仅回环地址；不能以共享 SOCKS/HTTP 用户名密码代替对每位 LAN 加入者的许可校验 |
| 恢复操作 | 停止、撤回本软件的网络设置、故障恢复及卸载不依赖有效许可 |

每小时发生的是后台许可校验。已有凭据有效时，客户端自动续期，不弹登录框。首次登录、凭据失效或轮换结果不确定时才进入浏览器授权。正常重启在线取新许可，优先使用已保存的 refresh token。

术语：*运行许可（lease）* 是服务端签发的短期 JWT；*run* 指一次 Hub 进程内的一对运行密钥与 `run_id`；*device state* 是服务端设备记录状态（`pending`/`approved`/`unbound`/`revoked`），*run state* 是客户端运行状态（`locked`/`active`/`degraded`）；*绑定代次*（`binding_generation`）用于拒绝迟到的解绑、换绑与续期请求。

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

1. Hub 先监听 `127.0.0.1:0`，得到随机端口，再打开系统浏览器。平台启动函数在浏览器启动请求完成后返回，并遵守取消信号。此处不复用 VPN 网关登录用的内嵌 WebView。
2. 每次生成独立 `state`、OIDC `nonce` 和 PKCE verifier，校验回调 state、授权响应 issuer、ID Token 的签名/issuer/audience/nonce/有效期；access token 不可用 ID Token 替代。
3. 回调限时、一次性消费，校验 HTTP 方法、路径、Host 和实际端口，不监听 `0.0.0.0`，不把 token 放到浏览器 URL、日志或剪贴板。
4. cf-auth 给该客户端新增明确的原生回环策略，例如 `native_loopback_redirect=true`，默认 false。只有该 public client 的指定 `http://127.0.0.1/desktop/oauth/callback` 允许改变端口，scheme、IP 字面量、路径和注册查询参数须一致。Hub 当前使用无查询串的注册地址。其他客户端继续精确匹配，禁止通配域名、任意路径、任意 `127.*` 地址或一般 HTTP 地址。
5. 标准 `/oauth2/authorize` 与其授权码签发路径使用同一受限匹配函数。code 换 token 时仍要求与本次授权码记录的实际 redirect URI 完全一致。旧网页登录入口继续精确匹配，桌面发起的登录与 consent 全程走标准流程。
6. refresh token 轮换必须串行化。收到新 token 后立即替换系统凭据库中的旧值；网络超时导致轮换结果不确定时不能反复使用旧 token，以免触发现有 family 撤销机制，应重新登录。
7. 桌面只走标准端点。旧端点 `POST /api/oauth/token` 不转发 `code_verifier`（`cf-auth/src/routes/oauth.mjs` 的 `handleToken`），对强制 PKCE 的客户端必然返回 `invalid code_verifier`；桌面流程使用 `/oauth2/token`，排障时不要拿旧端点做联调（2026-12-04 本地实测）。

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

桌面接口复用 `verifyOAuthUserAccessToken()`，固定 issuer 与 `DESKTOP_OAUTH_CLIENT_ID` audience。客户端须属于 `connect-hub-desktop`、为 public、`tokenEndpointAuthMethod=none` 并开启 `nativeLoopbackRedirect`。签发使用实时用户、客户端、service binding 与 feature 授权状态。管理端 GET 要求 `applications:read`，写操作要求 `applications:write` 且按高危操作复核近期管理员认证。证据见 `cf-auth/src/routes/desktop.mjs`、`src/admin-access.mjs`、`src/routes/admin.mjs`。

通过后继续检查设备批准状态、设备名额、运行会话状态、产品最低许可协议/构建版本，再签发许可。最低构建由服务端环境变量 `DESKTOP_MIN_BUILD` 给出（`cf-auth/src/desktop-licenses.mjs` 的 `issueDesktopLease`），与设备额度/启停策略相互独立；调整它只影响新签发的许可，不改变已发许可的 `exp`。所有输入中的 user ID 以已验证 token 的 `sub` 为准。不得把通用 introspection 放宽成匿名接口，也不需要给桌面发 API key。

需要补一个权限期限细节：现有 `listUserServices()` 把 scopes 合并为并集，service 的 expiresAt 则取最长有效期，存在永久来源时不返回期限。这不能直接代表每个 scope 的有效期。例如短期直接授权提供 `desktop.use`、永久用户组只提供 `relay.join`，不能把桌面权限也视为永久。许可模块需按授权来源计算每个 feature 的有效截止点（同 feature 多个来源取其有效并集），再把本次包含的所有 feature 的截止点取最早值限制 exp；不要为此改变其他业务现有的合并语义。

撤销的效果按操作区分：

| 操作 | 对桌面授权的效果 |
|---|---|
| 退出 cf-auth 网页、撤销浏览器会话、撤回 OAuth consent | 保留现有 cf-auth 语义。它们与桌面解绑独立，网页提示使用「我的设备」停止旧设备 |
| 撤销 OAuth access token / refresh family | access token 撤销后拒绝该 token 的许可请求。refresh family 撤销后不能再换取新 token，现有 access token 仍按其状态和有效期处理 |
| 管理员踢出运行会话 | 按设备撤销当前运行会话并暂停新签发。用户须在「我的设备」重新认证并显式恢复。后台刷新或重启不能清除暂停 |
| 用户解绑、管理员撤销设备、账号禁用或有效权限消失 | 立即拒绝受影响的新许可和续期。解绑保留可换绑名额，管理员撤销或回收不产生自助名额。旧签名许可的本地终止见 §5.1 |

### 4.2 已实现接口

| 接口 | 认证及用途 |
|---|---|
| `POST /api/desktop/challenges` | 有效 desktop access token；创建短时、单次、绑定动作的挑战 |
| `POST /api/desktop/devices` | token + 设备持有证明。幂等登记，返回 `pending`、`approved`、`unbound` 或 `revoked` |
| `GET /api/desktop/devices` | desktop token 提供申请状态轮询，只返回本人设备信息 |
| `POST /api/desktop/leases` | token + 新挑战证明。按 `operation_id` 幂等创建、续期或返回同次许可 |
| `DELETE /api/desktop/leases/current` | token、设备与运行密钥的持有证明及当前绑定代次。释放当前运行会话，本地清理独立执行 |
| `GET /api/session/desktop/devices` | 浏览器会话，列出本人绑定、申请、可换绑名额、最后续期及已发许可最晚到期时间 |
| `POST /api/session/desktop/devices/:id/unbind` | 浏览器会话与近期重新认证。解绑本人设备、撤销运行会话并释放名额 |
| `POST /api/session/desktop/devices/:id/bind` | 浏览器会话与近期重新认证。用户确认新机器上显示的设备申请识别码，占用本人释放的一个名额 |
| `POST /api/session/desktop/devices/:id/resume` | 浏览器会话与近期重新认证。显式恢复被踢出的已绑定设备 |
| `DELETE /api/session/desktop/devices/:id` | 浏览器会话与近期重新认证。删除本人 `pending`/`unbound` 记录；`revoked` 必须保留（否则同一把密钥可重新登记，等于绕过撤销） |
| `GET /api/admin/desktop` | 桌面设备清单，包含 `runId`、`leasedUntil`、`leaseSequence` 和 `sessionRevokedAt` |
| `POST /api/admin/desktop/:id/approve`、`POST /api/admin/desktop/:id/revoke`、`POST /api/admin/desktop/:id/unrevoke`、`PUT /api/admin/desktop/:id/policy` | 批准、撤销、解除撤销及调整设备额度或策略。`unrevoke` 把设备放回 `unbound`，由客户端重新提交申请，不附赠名额 |
| `POST /api/admin/desktop/:id/kick` | 暂停该设备并撤销其当前运行会话 |

网页设备写操作校验同源和近期认证，服务端按会话识别账号。换绑须提交本账号待审批设备的申请识别码。解绑请求须提交绑定代次，迟到请求拒绝并且不影响后来的绑定。

错误码取自服务端返回的 `code` 字段，客户端据此决定文案与是否重试（`cf-auth/src/desktop-licenses.mjs`、`src/routes/desktop.mjs`、`src/routes/session-desktop.mjs`）：

| code | 触发 |
|---|---|
| `desktop_client_unavailable` / `desktop_client_denied` / `desktop_client_mismatch` | 未配置 `DESKTOP_OAUTH_CLIENT_ID`；client 策略（public、`none`、回环）不符；设备属于另一个桌面 client |
| `desktop_service_denied` / `desktop_policy_disabled` / `desktop_feature_denied` / `desktop_license_expired` | 账号未绑定桌面 service；设备策略关闭；缺少所需 feature；feature 授权已到期 |
| `desktop_device_unapproved` / `desktop_device_paused` / `desktop_device_owned` / `desktop_device_not_found` | 设备未批准；被踢出后暂停；设备公钥已被其他账号登记；设备不存在 |
| `desktop_pending_limit` | 待审批设备超过 `DESKTOP_MAX_PENDING_DEVICES`（默认 8） |
| `desktop_device_limit` | `DESKTOP_AUTO_APPROVE=1` 且名额已满。设备仍记为 `pending`，管理员提高额度后可批准 |
| `desktop_challenge_invalid` / `desktop_challenge_replayed` / `desktop_invalid_proof` / `desktop_invalid_action` | 挑战过期或已被消费、动作不符、持有证明验签失败 |
| `desktop_binding_invalid` / `desktop_binding_stale` / `desktop_run_occupied` / `desktop_run_stale` / `desktop_run_expired` | 绑定代次无效或已变；同设备上已有运行会话（需用户确认接管）；run 身份不符或会话已过期 |
| `desktop_operation_stale` / `desktop_operation_corrupt` | 同一 `operation_id` 的请求摘要或权限已变；保存的许可无法解析 |
| `desktop_build_unsupported` | 客户端构建低于 `DESKTOP_MIN_BUILD` |
| `desktop_signer_unavailable` / `desktop_signer_mismatch` | 服务端签名密钥缺失、不可用或 `kid` 与私钥不匹配（部署错误，非用户错误） |
| `desktop_invalid_key` / `desktop_invalid_device` / `desktop_invalid_lease` | 请求体校验失败（公钥、设备名、许可请求） |
| `invalid_token` / `reauthentication_required` / `insufficient_admin_permission` | access token 无效；管理端需要近期重认证；管理端能力不足 |

客户端按 `code` 与状态码分类处理（`internal/license/runtime.go`）：`desktop_operation_stale` 丢弃当前 `operation_id` 后重试；`desktop_run_expired` / `desktop_run_stale` 先锁定、换新 run 身份再立即重试；其余 4xx（429 除外）与本地 `ErrDesktopLicense` 直接进入 §5.1 的锁定；429 与 5xx（含 `desktop_signer_*`）进入 degraded，按 `Retry-After`（否则 10 秒）退避重试。任何分支都不得退化成免许可运行。

### 4.3 数据模型与并发

复用 `users`、`services`、`user_services`、用户组绑定、OAuth 客户端与刷新令牌表，补充：

| 新表 | 主要字段及约束 |
|---|---|
| `desktop_device_policies` | `(user_id, service_id)`、max_devices、enabled、revision；无配置采用固定默认策略 |
| `desktop_device_slots` | 已批准名额，记录账号、service、当前设备和绑定代次。用户解绑后原名额可换绑，管理员可回收。名额归属和换绑资格由服务端状态决定 |
| `desktop_devices` | `id`、`user_id`、`service_id`、`client_id`、`public_jwk`、`key_thumbprint`、`name`、`request_code`、`binding_generation`、`state` 和审批、暂停、撤销及最后访问时间。同一 service 的公钥指纹唯一。解绑和撤销保留记录 |
| `desktop_runtime_sessions` | device_id、绑定代次、run_id、run_key_thumbprint、client_id、lease_seq、leased_until、revoked_at。同设备最多一个可续期的运行实例，过期、释放或撤销后才可替换 |
| `desktop_auth_challenges` | nonce 的哈希、user/client/device、action、请求绑定、expires_at、consumed_at；短期保留并接入现有 retention |
| `desktop_lease_operations` | 按设备、`run_id` 和 `operation_id` 唯一标记签发请求，保存账号、请求摘要、`lease_seq`、原始 `license_jwt` 和到期时间。过期后按保留策略清理 |

设备额度以已发放且未回收的名额为准，已绑定设备数量单独展示。解绑、撤销旧运行会话与释放其名额在一个事务中完成。换绑在一个事务中重新检查账号、service、名额归属和待绑定设备，再占用该名额。两个并发申请争用一个名额时只允许一个成功，管理员回收名额也使用相同约束。

许可写入、challenge 消费、操作记录和会话序号在同一事务提交。使用同一条受条件约束的写入及其触发器，或在 D1 `batch()` 中让后续语句依赖本次成功写入的唯一记录。条件更新命中零行须保证其余业务写入亦不生效，`batch()` 返回后检查行数仅用于判断响应。事务中检查当前设备、名额、会话、账号、应用和功能授权状态。若启用 D1 read replication，使用 `withSession('first-primary')` 读取签发依据，最终以事务内实时条件为准。

客户端为一次逻辑签发保留同一个 `operation_id`。若服务端已提交但响应丢失，客户端使用新 challenge 证明持有同一设备和运行密钥，并提交同一操作摘要。服务端再次验证当前授权、绑定与会话序号，返回已保存的原始 `license_jwt`。原有 `jti`、`lease_seq`、`exp` 保持不变。原结果过期或被新序号替代时拒绝返回。

`migrations/0020_delete_revoked_wecom_bindings.sql` 在先。`migrations/0021_desktop_licensing.sql` 增加回环选项、六张桌面授权表和 service seed。当前下一空号为 `0022`。

审计记录包含设备申请、批准、解绑、换绑、撤销、暂停恢复及策略变化。正常续期更新 `last_seen_at`，不产生永久审计行。复用现有限流、错误映射、管理端复核和保留期限机制。

### 4.4 运行许可及可信公钥

运行许可使用独立 RS256 签名密钥，私钥只配置在 cf-auth Worker secret 中；客户端、Helper 和安装包仅含公钥。实现复用 cf-auth 现有的 `jose`/RSA 代码，签名时固定 token 类型（`typ=connect-hub-license+jwt`），不沿用默认 `typ=JWT` 后再靠声明区分用途。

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

签名私钥泄漏是另一条路径，不能靠上述顺序轮换：立即在 cf-auth 换 `kid`、从可信集合移除旧 `kid`，并发布含新集合的客户端版本。客户端更新到位前旧 `kid` 仍可能被接受，所以泄漏窗口内的伪造许可最长存活一个许可周期（≤70 分钟）；要缩短窗口只能停止签发并让全部客户端锁定。应急动作全部落在服务端与发布流程，不写入客户端。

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
| 构建和更新 | `scripts/buildtool/main.go`、`packaging/build-inputs.json`、`scripts/package-*.sh`、更新流程 | 所有组件带相同信任配置，拒绝未授权旧组件混装，不把用户更新至旧的无授权分发包。打包脚本用 `--authorization-required` 核验 relay（三平台）、cleanup（Windows）与提权助手（Linux/Windows）确实嵌入信任；Worker 暂无同类探针（需内核提交），缺信任时按旧协议放行，所以混装只能靠 §1 的四步握手互相否决，发布必须整包同源。开发构建（`EASYCONNECT_DEVELOPMENT_BUILD=1`，见 `docs/DEVELOPMENT.md`）不带信任配置，只用于本地调试，不进发布清单 |

### 5.1 状态、取消与恢复

后端运行状态见 `internal/license/runtime.go`：`locked`、`active`、`degraded`，以及撤销过程中的 `revoking`。只有 active 能发起新业务；degraded 仅允许已有业务在原许可内收尾；revoking 立即停止签发证明与续期，组件侧（Worker、提权助手、Relay 与 `WatchComponent`）同步停止新增业务，本地释放完成后收敛到 locked。浏览器授权、设备待审批、退出授权等中间阶段仍由界面文案与 `busy` 标记表达（`internal/desktop/desktop_authorization.go`）。

进入 `degraded` 时，经私有控制通道同步到 Worker、助手和 Relay。Relay 停止接收新会话和 CONNECT、DNS 等新请求，既有流按原许可到期结束。控制通道丢失时，组件自行停止接受新业务。成功续期并应用新许可后才恢复入口。若新许可减少功能，对应既有流也随即关闭。远端 Relay 按其收到的状态通知和已验证许可截止时间判定，协议心跳不能延长产品许可。

桌面短暂降级调用 `PauseNewWork()` 暂停新增业务，已有流依当前许可截止点处理。锁定调用 `SetWorkAuthorized(false)`，撤销 Manager 的 `workContext`，通过该 context 上的 `context.AfterFunc` 关闭已建立连接。桌面生命周期同步停用分享和代理并触发系统网络恢复。并发结果提交时复核工作 context 与门禁状态。证据见 `internal/vpn/work_authorization.go`、`internal/vpn/routing.go`、`internal/desktop/window_lifecycle.go`。

因此锁定和降级**不**复用 `app.shutdown()`（`shutdownOnce` 会永久结束窗口和 ticker）、`Manager.Close()`（永久关闭 health/monitor channel）或 `DisconnectAll()`（不关闭聚合 listener），而是用上文可重入的 `PauseNewWork` / `SetWorkAuthorized` 加组件侧暂停；重新登录后由同一运行域恢复，不销毁窗口。改动这三个入口时必须保留这条边界。

成功续期刷新截止点，失败不能刷新。使用在线校验建立的时间基准与进程内单调截止点；时间回拨、异常时间跳变、睡眠恢复进入暂停和重新校验，而非依赖可编辑的 `lastVerifiedAt`。子组件的截止时间不得晚于服务端签名 exp；旧 seq、旧 run_id、旧 challenge 一律拒绝。

若某项功能授权先于下一次小时续期到期，客户端在截止点收回相应功能并立即尝试获取当前仍有权使用的功能许可。该特例按旧许可 `exp` 触发一次，避免在服务端返回同一短期限时反复签发。因许可整包到期而暂停的入口仅在收到有效新许可后恢复。

解绑或撤销提交后，服务端立即拒绝旧设备或会话的后续签发。客户端在线时在下次后台续期或用户主动检查时获知。断网时，已签发许可最多有效到签发后 70 分钟或更早的授权期限。收到明确拒绝或达到截止点后，业务连接关闭目标为 5 秒内。系统设置恢复失败时保留恢复日志并重试。

缓存保存上次签发的许可、运行密钥和 `run_id`，只存系统凭据库。重启查询遇到可重试的网络故障时，客户端可采用经过验签、尚未过期且匹配当前账号、设备与运行密钥的缓存。原签名截止点保持不变。续期成功覆盖缓存，撤销、权限收回或绑定变化等明确拒绝清空缓存。

同设备已有运行会话时，服务返回 `desktop_run_occupied` 和占用者的 `run_id`。确认是本机保存的上次运行时，Hub 自动接管一次。其他占用显示「在这台机器上继续」供用户确认。新版请求将目标 `takeoverRunId` 绑定到挑战和 D1 写入条件，期间占用者变化时服务重新报告冲突。成功后记录 `desktop.session.takeover`，被替换的实例在续期时锁定。服务仍兼容旧客户端的布尔接管请求。

设备被撤销或其密钥属于其他账号时，可通过「重置此设备身份」生成新密钥并提交申请。未解除的撤销记录会暂停该账号的新设备自动审批和自助换绑，重置后由管理员审核。管理员也可以解除撤销，将原记录移到 `unbound`，由用户主动重新申请。

自助解绑后可让新机器换绑。旧机器后台查询保留解绑状态。旧机器和远端 Relay 手中的已签发许可仍受原截止时间约束。正常退出尽力释放运行会话，异常退出时按上述接管流程处理。管理员踢出会把设备置于暂停状态，设备所有者需在网页重新认证并显式恢复。

许可到期的判定和截止定时器存在于 Worker、Relay 及助手自身，不能只依赖 GUI 的 stop 命令。组件启动先发新的随机挑战，Hub 用本次运行私钥对组件身份/挑战/许可摘要/操作签名；组件验签及许可绑定后才放行。长期业务通过既有私有控制通道更新许可；只有存活 ping 而没有新有效许可不能续命。私钥及 refresh token 不发送给子组件，许可和证明不放命令行或环境变量。

Linux 常驻助手可以继续待命，但到期必须释放业务接管；恢复 cached DNS 原出口所需的有界日志/保护可继续存在，它不能继续提供 VPN 授权。所有恢复仍受原资源所有权、UID、路径和备份验证约束。

清理恢复的入口只在设置 →「维护」：授权页（`locked`/`degraded`）是登录前的界面，只保留登录、状态、诊断与退出，不再摆需要提权的维护动作。恢复动作本身仍不要求许可，重新取得授权后在维护页即可执行。

Windows Cleanup 的免许可恢复须在提权侧统一验证。恢复记录由本机提权组件创建并保护，校验记录来源、原任务和用户归属、允许恢复的准确目标、载荷完整性以及路径重解析。现有 `--restore` 和任务协议都经同一验证入口。旧版备份如需迁移，也必须核验目标和载荷。`cmd/app-cleanup/main.go:126`、`internal/cleanup/service/checkpoint.go:70` 和 `internal/cleanup/service/restore_windows.go:77` 为此次改造位置。

### 5.2 局域网分享必须覆盖两端

当前配对设备的 Ed25519 身份用于授权访问某台分享主机，与 cf-auth 的产品许可是不同权限；两者都要通过。只给分享主机加产品登录仍会允许别人用旧协议拿到共享资源。

1. 新版分享会话建立必须附加入者的短期许可，并用许可绑定的运行私钥对本次 TLS 会话挑战及 share ID 做签名，防止只复制许可文本；分享主机同时验证自己的 `relay.share` 和加入者的 `relay.join`。
2. 对口令接入、已配对设备重连、首次配对完成后的会话创建全部执行检查；不把 LAN 口令、PIN 或设备配对批准当成产品授权。
3. 加入者许可续期后通过受保护的控制请求更新。LAN 的 5 秒心跳与 15 秒连接租约不能延长产品许可；产品许可到期则关闭该客户端所有 CONNECT/DNS/TCP 流。分享者许可到期停止整个分享。
4. LAN 分享码和业务协议仍为 v1，桌面授权版额外要求 `/v3/runtime-license` 握手与 `Hub-Runtime-Channel`，会话建立另验持有证明。旧服务端缺少握手路由时返回 404，授权客户端报告协议不支持。授权服务端拒绝未建立许可通道的旧客户端。局域网分享边车 IPC 单独为 `relay-process-v3`。
5. 普通 SOCKS/HTTP listener 仅允许回环，导入旧 LAN 监听配置时提示并迁移为回环，其他网关配置保留。LAN 转发必须经过上述 Relay 许可校验。

如果朋友持有系统权限后自行搭建转发代理，软件无法可靠阻止；本方案关闭的是原版产品直接提供的无许可分发路径，不把客户端约束描述成对任意网络重分发的保证。

### 5.3 单点依赖与故障影响

授权校验是常驻依赖，不是一次性校验，影响面要写明：

- cf-auth 或 D1 持续不可用超过续期窗口时，全部用户在各自 `exp` 到达后锁定，最坏是最后一次成功续期后 70 分钟。首次启动与重启始终要求在线，故障期间无法新增用户或设备。
- 客户端不提供“服务端故障自动免授权”的回退（§6 兼容和回退），也没有用户可设的开关；恢复只能来自服务端重新签发。
- 管理员应急手段都在服务端：延长 service/feature 期限、批准设备、解除暂停。已签发的许可无法在客户端续命，所以应急动作必须在下一次续期前生效。
- 演练项并入[评审方案](../review/desktop-licensing-2026-12-03.md) §3：模拟 cf-auth 停机、D1 写入失败与恢复后重新续期，确认锁定与恢复都可预期，且系统网络恢复不受影响。

## 6. 分阶段实施计划

下表列出完整交付范围，已开展的工作见[验证记录](../review/desktop-licensing-2026-12-03.md) §2。每阶段单独提交涉及的产品、fork、cf-auth 改动及验证记录。人日为开发工作量估算，三平台设备及双机联调另计。

| 阶段 | 交付内容与具体位置 | 依赖与通过条件 | 估算 |
|---|---|---|---|
| P0 契约与基线 | 固定 cf-auth 提交和内核检出。定义错误码、签名字段、绑定代次、续期、撤销、换绑及恢复规则，确定协议测试向量 | 形成接口及跨语言测试向量，列出三平台的业务与恢复入口 | 1–2 日 |
| P1 cf-auth 许可服务 | `src/desktop-licenses.mjs`、`routes/desktop.mjs`、设备自助及管理路由和 D1 迁移，适配 OAuth 回环，增加「我的设备」与审计 | 白名单、设备批准、解绑换绑、名额竞争、续期幂等与撤销测试通过。现有 OAuth 客户端通过回归 | 3–5 日 |
| P2 Hub 登录与门禁 | 新增 `internal/license`、授权页面和凭据项；修改 desktop 装配、Manager/路由/DNS/本机软件；实现可恢复停用路径和 serial refresh | 未授权从冷启动到后台均无业务副作用；撤销关闭已有连接；重新授权恢复且旧回调不能上线 | 2–3 日 |
| P3 组件独立执行限制 | fork 的 `hublicense` 与 Worker/Helper/Relay/Cleanup 许可更新、到期处理和恢复校验 | 组件权限检查与恢复验证通过，锁、gitlink、内核 HEAD 一致，Worker `protogen -check` 与 Go/JS 跨仓契约测试通过。Android 共享 Manager 默认门禁关闭，须做共享核心回归 | 3–5 日 |
| P4 分享许可和传播边界 | LAN v1 加必需许可通道与两端持有证明，覆盖口令、配对和自动重连 | 旧版本和无许可端拒绝，既有流到期关闭，边车重建保留主进程所见序号。验证 Android 原有导入与分享路径 | 1–2 日 |
| P5 完整验收与分发 | Windows、Linux、两种 macOS 架构正式包实机验收及双机联调 | §7 用例都有正式包证据。核对 `packaging/build-inputs.json`、桌面 `version`/`appBuild`、Android `versionCode`/`versionName` 与 `docs/README.md`，并通过 Android 锁定工具链矩阵 | 3–5 日 |

建议按 P0 → P1 → P2 → P3 → P4 → P5 实施；P1 的签名字段与 P3 的验签向量同步冻结。P0–P4 的代码已提交（aTrustHub `26c00d8`、cf-auth `67d5f48`；内核 `de9d833` 尚需推到 fork），但 P3 的 Android 锁定工具链矩阵与 P4 的 Android 回归尚未执行，按未完成处理；闭环前只在内部测试，不给朋友分发称为“强制授权版”的半成品。

兼容和回退：新增表默认不影响其他 service；原生回环策略默认关闭；现有用户配置继续加载，授权凭据独立存储。授权服务故障可回退服务实现/迁移的增量，已分发客户端继续按有界许可失效，**不添加故障时自动免授权的回退**。客户端回退仅到仍执行授权的兼容版本；旧无授权版本不在可用回退清单。

## 7. 验收清单

| 场景 | 必须观察到的结果 |
|---|---|
| 冷启动未登录，同时配置 AutoConnect、分享、自动接管 | 只展示授权状态；无网关认证、业务代理、分享监听、接管规则及业务子进程 |
| 登录有效但无 service 或无 `desktop.use` | 拒绝运行；界面与后端结果一致 |
| 新设备/第 3 台设备/并发设备批准 | 没有已释放的名额时需审批，额度原子生效 |
| 管理员调整设备额度 | 立即生效：上调不要求先撤销设备，新额度对后续登记生效；下调不得低于已占用名额 |
| 网页解绑及换机，包括旧机器离线、重复解绑和并发换绑 | 仅本人可解绑并使用释放的名额。旧设备不能再取得许可，网页显示已签发许可的截止时间。竞争同一名额仅允许一个成功，旧解绑重试不影响新绑定 |
| 用户自助解绑后重新登记 | `DESKTOP_AUTO_APPROVE=1` 时自动占用释放的名额并直接回到 active，全程无需管理员；关闭开关时回到待审批 |
| 名额已满再登记新设备 | 直接返回 `desktop_device_limit`，界面显示名额已满并提示先解绑旧设备，而不是无限等待审批 |
| 改设备名称、换网卡、重装应用、重装系统、切换 OS 用户 | 凭据库保留同一设备私钥时仍识别同一设备。私钥丢失或不可用时引导用户自助换绑，申请失败不占名额 |
| 复制安装包、config、许可 JSON 到另一机器 | 仍需账号、设备批准和对应私钥；复制普通文件不产生授权 |
| 直接启动 Worker/Relay/Capture/Cleanup | 缺许可或持有证明拒绝业务；恢复模式仅允许既有恢复 |
| 管理端禁用、撤销设备、踢出运行会话 | 不能再续期，在约定时间内关闭已存在的 TCP/UDP/DNS/分享流。被踢出的设备重启仍暂停，用户重新认证后可以显式恢复 |
| 设备被撤销后恢复 | 旧密钥在撤销期间不能签发。管理端解除撤销后可用原身份重新申请。保留撤销记录时，新身份需要管理员审批，其他已绑定设备继续续期。解除撤销会把该记录置为 `unbound`，「有撤销记录」这一条件随之消失，该账号的自助换绑与自动审批立即恢复——这是按账号生效的开关，不是只对那一台设备生效；只想放行一台设备时，需同时保留另一条撤销记录或临时关闭 `DESKTOP_AUTO_APPROVE` |
| 持续使用超过一小时，账号或功能授权临近到期 | 正常运行静默每 60 分钟续期，TTL 不超过 70 分钟，`exp` 不越过授权期限或因失败而延长 |
| 不同来源的 scopes 有不同到期日 | 每个已签发 feature 的截止点都不越界，永久用户组的其他 scope 不延长短期 `desktop.use` |
| 撤销直接绑定但仍有用户组授权 | 管理端显示有效权限来源，不能误报“完全撤销”；设备/账号禁用立即阻止续期 |
| 服务离线/网络超时/TLS 错误/异常响应 | 不建立新权限；旧许可不延长。重启时可用缓存许可顶到它自己的 `exp`，但不会延长截止点；明确的 4xx 拒绝会清缓存并锁定 |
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
| 退出授权与撤销中间态 | 界面显示正在撤销；Worker、Relay、助手立即停止新增业务，本地释放完成后进入 locked，重新登录可再次启动 |
| 锁定后重新登录、切账号、换设备 | 旧运行域彻底结束，新运行可用，无重复 listener/死锁 |
| 未授权时修复路由/DNS/系统代理或卸载 | 可以恢复本软件的变更，不影响其他 VPN/网络工具 |
| Cleanup 收到来源不可证或目标超出范围的备份 | 恢复需要管理员授权及与本机账号、备份路径和内容匹配的提权回执。旧版用户级 seal 由管理员另行核对，文件恢复拒绝经过目录重解析点 |
| Android 共享核心 | 共享 `Manager` 默认不启用授权门禁。Android 的现有导入和分享待用锁定工具链及实机回归。正式授权桌面的分享双方都需要许可握手，当前 Android 与正式授权桌面的两个分享方向均不兼容 |
| macOS 首发实机 | 浏览器回环登录、钥匙串、系统代理、全局 TUN、休眠恢复、Relay 与助手许可到期及网络回滚均有证据。两种架构均验证打包及其组件启动 |
| Cleanup 变更途中失效 | 安全检查点退出、日志可恢复，不直接 Kill 导致半清理状态 |
| 公钥轮换、组件混装、产品升级 | 兼容版本可验；未知 key/旧组件拒绝业务，不提供免授权回退 |

自动化覆盖 cf-auth Node 单测、workerd/D1 原子行为、Go 验签与时钟、Manager 状态及竞态、真实子进程与 LAN 协议。提前使用测试时钟验证完整续期周期，实机使用正式参数检查 Windows、Linux、macOS 的持续连接到期与网络恢复。跨语言测试向量覆盖 JWT、ES256 证明和重放。受影响核心包在双仓联调口径下（设置 `CF_AUTH_TEST_CHECKOUT`）目标覆盖率为 80% 以上；CI 单仓门禁不设该阈值（当前单仓 71.0%、联调 80.9%）。

## 8. 验证记录与同事评审

验证记录、三轮自测数字与同事评审步骤迁至 [review/desktop-licensing-2026-12-03.md](../review/desktop-licensing-2026-12-03.md)：候选版本见该文 §1，自测结果见 §2，评审分工与通过标准见 §3，复核补充见 §4。

方案只保留可执行结论：P0–P4 的代码已提交（aTrustHub `26c00d8`、cf-auth `67d5f48`；该文 §1 记的是评审时的工作树快照，提交后以本节为准）；P3 的 Android 锁定工具链矩阵、P4 的 Android 回归与 P5 实机验收仍未闭环。

## 9. 管理员与朋友看到的结果

朋友首次打开看到「登录并申请使用」，完成浏览器登录和审批后进入现有界面。后台续期通常无感。换机时可登录 cf-auth 网页查看已绑定设备，解绑旧机，登录新机并在网页核对申请。授权不可用时显示具体原因以及重试、管理设备或退出入口。

管理员继续在 cf-auth 管理账号和 service，可审批或回收名额、撤销设备、管理运行会话和功能权限。cf-auth 处理身份、权限、设备和许可。VPN 网关认证与业务流量继续由客户端和网关处理。

## 10. 官方资料核对

- RFC 8252 §6、§7.3、§8.1、§8.5：系统浏览器、原生应用 PKCE、回环随机端口与 public client。已读取 `https://www.rfc-editor.org/rfc/rfc8252.txt`。
- RFC 7638 §3：服务端计算设备公钥的 JWK thumbprint。`https://www.rfc-editor.org/rfc/rfc7638.html`。
- RFC 9449（DPoP）：只用于界定「不自称 DPoP」的边界——§3.2 的挑战协议不满足其 §7 的证明格式与 `DPoP` 头要求。本轮**未完整读取**该 RFC，正式引用前按本节口径补读。
- Cloudflare D1 官方 `D1Database` 文档：`batch()` 事务回滚及 `withSession('first-primary')` 语义；已通过官方文档和 Context7 的 `/cloudflare/cloudflare-docs` 资料核对。地址为 `https://developers.cloudflare.com/d1/worker-api/d1-database/`。
- 不依据这些资料推断 cf-auth 已实现设备许可；具体复用能力仍以第 1 节的提交为准。本方案未估算 Cloudflare 价格或承诺平台请求额度。

## 11. 未决问题

| 问题 | 现状与待决定事项 |
|---|---|
| 旧客户端接管兼容 | cf-auth 仍接受不带目标 `run_id` 的旧请求。待旧客户端迁出后可去掉兼容路径 |
| 待审批与名额回收 | `DESKTOP_MAX_PENDING_DEVICES` 默认 8，长期离线设备仍占名额；管理端清理节奏与提醒尚未定义 |
| Worker 授权探针 | 内核提交前没有 `--authorization-required` 同类探针，混装只能靠 §1 的四步握手互相否决；正式发布必须整包同源 |
| Worker 输出阻塞 | 内核许可到期会取消上下文，但阻塞的输出可能延迟独立退出。正常 Hub 路径另有关闭与进程超时兜底。独立退出修复需按子模块更新流程处理 |
| 内核分支推送 | `de9d833` 尚未推到 fork，CI 的 `submodules: recursive` 会失败（验证记录 §5 待办） |
| 旧 OAuth 端点 | `POST /api/oauth/token` 不转发 `code_verifier`（§3.1 第 7 条），只影响排障，不影响桌面路径 |
| 可用性与成本 | cf-auth 停机的影响见 §5.3；Cloudflare 配额与费用未估算，停机演练尚未执行 |

## 12. 不在范围

- Android 端的授权 UI 与登录流程：只要求共享核心默认不启用门禁，并按 §7 做回归。
- cf-auth 管理台整体重做：本次只加「桌面设备授权」页与「我的设备」页。
- 计费、付费、按量计费与订阅管理。
- 反破解承诺：用户掌握本机与源码时可绕过本地检查（§1 已声明）。
- 追溯禁用已分发的无授权旧版本。
- 同级 `connect-hub` 等其他产品不纳入本次改造。多产品化（同一授权服务器给多个软件发许可）
  由 cf-auth 的 `docs/desktop-licensing-multi-product.md` 承接：P0–P4 已实现，
  Hub 侧只换了构建配置（`product` / `audience` / `features` / `maxTtlSeconds` / `docsUrl`），
  内核 `hublicense` 的许可约定改为可配置（`kernel_commit` = 8b95972）。
- cf-auth 本身不提供的多租户、SAML、跨产品共享 Cookie 等能力。

## 13. 补充核查文件清单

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
- aTrustHub 授权实现：`internal/license/`（`runtime.go`、`device_client.go`、`identity_store.go`、`oauth_*.go`、`component_watch.go`）、`internal/desktop/desktop_authorization.go`、`internal/vpn/work_authorization.go`、`internal/vpn/worker_license.go`、`internal/relay/peer_license.go`、`internal/relay/process/license_control.go`、`internal/cleanup/service/recovery_seal_*.go`、`third_party/zju-connect/hublicense/`、`tests/e2e/{worker,relay}_license_test.go`。
- cf-auth 说明/结构：`package.json`、`docs/oidc-integration.md`、`src/index.mjs`、`src/worker.mjs`、`src/app.mjs`、`src/d1-db.mjs`。
- cf-auth 业务：`src/oauth.mjs`、`src/oauth-client-policy.mjs`、`src/oauth-request.mjs`、`src/routes/oauth2.mjs`、`src/routes/admin/clients.mjs`、`src/routes/admin/services.mjs`、`src/services.mjs`、`src/access-governance.mjs`、`src/scopes.mjs`、`src/verify.mjs`、`src/jwks.mjs`、`src/jwt.mjs`、`src/crypto-util.mjs`、`src/desktop-licenses.mjs`、`src/routes/desktop.mjs`、`src/routes/session-desktop.mjs`、`src/routes/admin/desktop.mjs`、`src/admin-access.mjs`，以及迁移目录的回调/绑定/令牌/设备能力定向检索。
- cf-auth 验证：`test/oauth2-standard.test.mjs`、`test/openid-client-interop.test.mjs`、`test/p1-sessions-keys-jwks.test.mjs`、`test/services.test.mjs`。
- 范围辨识时读取的其他实现：同级 `connect-hub/README.md`、`go.mod`、`cmd/connect-hub/main.go`、`internal/ui/service.go`、`internal/app/app.go`、`reconnect.go`、`unified.go`、`capture.go`、`helperproc.go`（后四项同在 `internal/app/`），以及定向检索的 `internal/worker/server.go`、`protocol.go`、`data.go`、`data_unix.go`、`server_test.go`（后四项同在 `internal/worker/`）和 `cmd/connect-worker/main.go`、`cmd/connect-relay/main.go`、`cmd/connect-helper/main.go`、`cmd/connect-cleanup/main.go`。用户确认范围后不将其作为本次改造对象。
- 顶层历史参考：`easy-connect/docs/implementation-plan.md`；该文档部分描述早于当前代码，未当成实现证据。
- 执行说明：仓库外的本地 agent 约定与 Cloudflare 技能文档（不随仓库分发，故不列绝对路径）。
