# aTrustHub 使用授权方案与实施计划

相关文件：本文件为本次唯一新增文件；本文所有现状判断涉及的源码、配置和验证文件列于下方及第 11 节，既有文件未修改。

日期：2026-11-27。状态：**代码核查及方案完成，授权功能尚未实施**。

范围：用户已明确选择 `easy-connect/aTrustHub`，不改造同级 `connect-hub` 新实现。认证与授权服务使用 `/home/ehzyil/Projects/Learn/cf-auth`。本轮交付方案、改动位置、实施顺序和验收标准，不部署服务、不创建真实账号、不改现有业务行为。

## 1. 结论与源码依据

建议采用 **cf-auth 账号白名单 + 管理员批准设备 + 短期签名运行许可 + 后端及独立组件强制校验**。朋友免费使用，每人独立账号，无需支付、卡密系统或另建用户中心。

单纯在窗口里增加登录页不足以满足要求。授权失效时必须停止现有连接并禁止自动恢复，同时允许恢复本软件修改过的系统网络设置。

核查基线：

- aTrustHub：`b9f13632ee1ae9d3e9a75b95af0f285cf37daf69`，核查前工作树干净。
- 固定内核：`third_party/zju-connect@5929e30fd988f7e3efd3fbbbfffc7a7087e26f44`，与 `packaging/build-inputs.json` 一致。
- cf-auth：HEAD 为 `84e0c52e707d97728cf7e8f6d4de945b7b679568`，但存在既有未提交修改。以下结论来自**当前工作树源码**，不能只检出该 HEAD 来复现；实施前需固定这批修改的基线。

核查期间 aTrustHub 有其他 Android 工作继续提交和修改构建文件；本方案仅复核了桌面组件构建路径及内核指针仍成立，未纳入 Android 实施，也未修改这些工作。

| 已核实的现状 | 代码依据 | 接入要求 |
|---|---|---|
| 主程序直接进入桌面 | [main.go](../../cmd/connect-hub/main.go)、[app.go](../../internal/desktop/app.go) | 构造授权管理器，默认锁定业务能力 |
| 窗口就绪后调用 `mgr.Start()`、`resumeLANShare()` | [window_lifecycle.go:61](../../internal/desktop/window_lifecycle.go#L61) | 首次在线授权成功后才能启动或恢复 |
| `Manager.Start()` 启动聚合代理并自动登录；`Apply()` 也可能重连和重启代理 | [manager.go:269](../../internal/vpn/manager.go#L269) | 不能只限制按钮或初次启动 |
| 3 秒维护循环恢复接管、TUN 和本机软件 | [window_lifecycle.go](../../internal/desktop/window_lifecycle.go)、[state_ticker.go](../../internal/desktop/state_ticker.go) | 所有自动恢复路径共享授权状态 |
| aTrust 在 Hub 进程内，EasyConnect 由独立 Worker 执行 | [zju.go](../../internal/vpn/zju.go)、[easyconnect.go](../../internal/vpn/easyconnect.go) | 同时覆盖两条连接路径 |
| 路由决策存在原出口直连分支 | [routing.go:77](../../internal/vpn/routing.go#L77) | 授权检查在路由选择前；失效不能退成直连代理 |
| Worker 当前通过 stdin 的 `start` 配置运行，协议 v7 | [run.go](../../third_party/zju-connect/internal/desktop/run.go)、[protocol.go](../../internal/workeripc/protocol.go) | Worker 独立验许可，在网关认证和监听前拒绝无许可启动 |
| 桌面包内含 Worker、Capture、Relay，Windows 还含 Cleanup | [buildtool/main.go 的 buildBinaries](../../scripts/buildtool/main.go) | 分发包内所有业务执行组件纳入校验 |
| Relay 子进程有 share/import/pair/discovery 模式 | [process.go:350](../../internal/relay/process/process.go#L350) | 各模式都要限制，不能只限制分享按钮 |
| LAN 口令和配对设备认证均未检查 cf-auth 产品许可 | [server.go](../../internal/relay/server.go)、[device_auth.go](../../internal/relay/device_auth.go) | 分享接入方也必须获得产品授权 |
| 普通代理可配置非回环监听，现有用户名密码只认证代理使用者 | [model.go](../../internal/model/model.go) | 授权版限定回环监听，LAN 分享走可核验产品许可的 Relay |
| 系统凭据库已有“保存失败仅内存使用”的模式 | [secrets_mygo.go](../../internal/desktop/secrets_mygo.go)、[session_secrets.go](../../internal/store/session_secrets.go) | 复用模式保存授权凭据，不写入普通配置 |
| cf-auth 已有 public client、S256 PKCE、refresh rotation、RS256/JWKS | [oauth-client-policy.mjs](../../../../cf-auth/src/oauth-client-policy.mjs)、[oauth.mjs](../../../../cf-auth/src/oauth.mjs)、[jwks.mjs](../../../../cf-auth/src/jwks.mjs) | 复用现有身份系统，不向安装包放 client secret 或服务端签名密钥 |
| 用户必须绑定 OAuth 应用对应 service 才能拿授权码；刷新时重新查绑定 | [oauth.mjs:535](../../../../cf-auth/src/oauth.mjs#L535)、[oauth.mjs:854](../../../../cf-auth/src/oauth.mjs#L854) | 以 service binding 作为使用白名单 |
| `listUserServices()` 合并直接与用户组授权，并过滤到期项 | [services.mjs:556](../../../../cf-auth/src/services.mjs#L556) | 签发许可时查有效权限；回收需考虑用户组继承 |
| `/oauth2/introspect` 仅允许 confidential client | [oauth2.mjs:178](../../../../cf-auth/src/routes/oauth2.mjs#L178) | 保留此限制，新增供桌面 bearer token 使用的许可接口 |
| 回调地址当前按完整字符串匹配 | [oauth2.mjs:62](../../../../cf-auth/src/routes/oauth2.mjs#L62)、[oauth.mjs:535](../../../../cf-auth/src/oauth.mjs#L535) | 原生桌面随机回环端口需受限适配 |
| 未发现产品设备登记、设备数量限制、运行许可接口 | cf-auth `src`、`migrations` 检索；现有表结构 | 这些属于本次新增能力，不能把登录支持当作已具备授权防扩散 |

预期效果：转发原版安装包不能直接使用；只有登录成功、处于白名单、设备已批准且运行许可有效，才能使用业务功能。用户掌握本机、二进制及源码时仍可修改程序绕过本地检查，不能承诺绝对防破解。当前已经分发的无授权旧版本也不能被新服务追溯禁用。此方案针对朋友间转发、共享账号、复制普通配置及直接运行包内组件等场景。

## 2. 建议采用的授权策略

以下是待实施的默认策略，不代表现有功能或已生效配置。

| 项目 | 默认决策 |
|---|---|
| 身份 | 每位朋友一个 cf-auth 账号，由管理员邀请或创建 |
| 白名单 | 创建 service `connect-hub-desktop`，仅绑定获批朋友；普通账号登录成功仍不能使用 |
| OAuth 客户端 | 独立 public client，认证方法 `none`，强制 Code + S256 PKCE，禁止 `client_credentials` |
| OAuth scopes | `openid profile email offline_access`；按现有 consent 规则明确授予 |
| 产品权限 | service scopes：`desktop.use`、`relay.share`、`relay.join`、`cleanup.run`；默认只发 `desktop.use` |
| 授权期限 | 可配置永久或到期日；免费与是否可撤销无关 |
| 设备 | 每账号最多 2 台已批准设备；新设备一律 pending，管理员批准后才能运行 |
| 同时运行 | 每台设备最多 1 个 Hub 运行实例；同一 Hub 的多个网关 Worker 共用许可，不额外占设备名额 |
| 首次及重启 | 必须在线取得本次运行许可；磁盘缓存不提供离线启动能力 |
| 运行许可 | 签名许可最长 180 秒；还须受 service 授权到期时间限制 |
| 在线续期 | 60 秒一次，可加不超过 10 秒抖动，单次请求预算 5 秒；不能因重试延长许可 |
| 续期网络失败 | 立即暂停新增业务；已有业务仅运行到原许可截止点，最迟 180 秒失效 |
| 明确拒绝 | 收到账号禁用、权限撤销、设备撤销等有效拒绝响应，立即关闭业务入口并开始回收 |
| 睡眠恢复 | 重新验证前暂停业务；不能把暂停前的剩余时间重新计满 |
| 分享 | 初始未授权；具备 `relay.share` 的主机和 `relay.join` 的加入者均须持有效许可 |
| 原始代理 | 仅回环地址；不能以共享 SOCKS/HTTP 用户名密码代替对每位 LAN 加入者的许可校验 |
| 恢复操作 | 停止、撤回本软件的网络设置、故障恢复及卸载不依赖有效许可 |

角色分离：朋友是 service 的普通 `user`，无需平台管理员权限。`platformRole=admin` 不能在桌面端隐式绕过许可。设备批准由 cf-auth 管理端完成，不在客户端内置“万能管理员口令”。

运营流程：管理员邀请朋友 → 授予 service → 朋友安装登录 → 管理员核对设备申请并批准 → 自动完成授权。换电脑时由管理员撤销旧设备、批准新设备；不允许删除配置就自动获得新名额。默认采用直接用户绑定，若使用用户组，需要同时查看继承授权；单纯解绑直接授权不一定回收用户组权限，紧急停用可禁用用户或撤销设备/运行会话。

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
    A-->>H: pending，等待管理员批准
    H->>A: 已批准设备证明 + 本次运行公钥，申请许可
    A->>A: 检查白名单、期限、scopes、设备、会话名额
    A-->>H: 最长 180 秒的签名运行许可
    H->>C: 私有 IPC：许可 + 对组件随机挑战的签名
    C->>C: 独立验签、检查权限和截止点
    H->>H: 放行业务，启动代理/自动连接/允许的扩展
    loop 每约 60 秒
        H->>A: 设备证明 + 新的一次性挑战，续期
        A-->>H: 新许可或拒绝
        H->>C: 更新许可与存活状态
    end
    A-->>H: 用户/设备/权限已撤销
    H->>H: 锁定新请求，取消旧代次，回收业务
    H->>C: 撤销运行权限并停止
```

### 3.1 原生桌面 OAuth

1. Hub 先监听 `127.0.0.1:0`，得到随机端口，再打开系统浏览器。此处不复用 VPN 网关登录用的内嵌 WebView。
2. 每次生成独立 `state`、OIDC `nonce` 和 PKCE verifier，校验回调 state、授权响应 issuer、ID Token 的签名/issuer/audience/nonce/有效期；access token 不可用 ID Token 替代。
3. 回调限时、一次性消费，校验 HTTP 方法、路径、Host 和实际端口，不监听 `0.0.0.0`，不把 token 放到浏览器 URL、日志或剪贴板。
4. cf-auth 给该客户端新增明确的原生回环策略，例如 `native_loopback_redirect=true`，默认 false。只有该 public client 的指定 `http://127.0.0.1/desktop/oauth/callback` 允许改变端口；scheme、IP 字面量、路径和注册查询参数仍须一致。其他客户端继续精确匹配，禁止通配域名、任意路径、任意 `127.*` 地址或一般 HTTP 地址。
5. 授权路由和 `issueAuthorizationCode()` 使用同一受限匹配函数；code 换 token 时仍要求与本次授权码记录的实际 redirect URI 完全一致。
6. refresh token 轮换必须串行化。收到新 token 后立即替换系统凭据库中的旧值；网络超时导致轮换结果不确定时不能反复使用旧 token，以免触发现有 family 撤销机制，应重新登录。

授权 HTTP 客户端使用固定 HTTPS issuer、系统正常证书校验和独立超时，不套用 VPN 网关的自签名/旧证书兼容逻辑。认证及续期不能经本应用自己的代理、分流 Dialer 或待授权会话建立循环依赖；需在现有原出口机制中验证 DNS/连接路径，同时保留宿主已有的其他 VPN 或网络出口策略。

### 3.2 设备与本次运行身份

- 首次安装生成 P-256 设备密钥对，私钥放系统凭据库；公钥登记到 cf-auth。仅 UUID、MAC 地址或机器名不能作为可证明的设备身份。
- 设备私钥与 refresh token 使用独立命名空间，复用 `SessionSecrets` 的错误报告及内存保留模式，**不继承用户选择的明文 `SecretStoreFile`**。保存失败时明确提示本次有效、重启需重新验证；未持久化设备身份不得静默不断创建新设备申请。
- 每次 Hub 启动另生成内存中的运行密钥和 `run_id`。服务端批准的短期许可绑定设备及运行公钥。持有许可文本但没有相应私钥，不能直接驱动另一个组件。
- 每次设备登记、许可签发/续期使用服务端一次性随机 challenge。证明绑定账号、client、service、设备公钥、运行公钥、动作、请求体哈希及挑战；challenge 到期与消费必须在服务端校验。使用现有 `jose` 和 Go 标准库实现标准签名，协议固定版本和消息编码，不自创加密算法，也不把此自定义挑战协议宣称为已实现 DPoP。
- 不把硬件指纹作为首版强依赖。设备密钥和系统凭据库降低普通拷贝配置的风险，但不提供不可导出的硬件身份保证；拥有系统权限的用户仍可能复制密钥或代理签名。

## 4. cf-auth 需要增加的能力

### 4.1 权限检查顺序

桌面接口复用 `verifyOAuthUserAccessToken()`，固定预期 desktop client audience，并补充固定 issuer 验证。随后使用**服务端当前读取到的**用户 enabled、OAuth client enabled、有效 service binding 及 service scopes，不能只相信 access token 内早先签发的 `services` 或 `scope` 快照。

通过后继续检查设备批准状态、设备名额、运行会话状态、产品最低许可协议/构建版本，再签发许可。所有输入中的 user ID 以已验证 token 的 `sub` 为准。不得把通用 introspection 放宽成匿名接口，也不需要给桌面发 API key。

需要补一个权限期限细节：现有 `listUserServices()` 把 scopes 合并为并集，service 的 expiresAt 则取最长有效期，存在永久来源时不返回期限。这不能直接代表每个 scope 的有效期。例如短期直接授权提供 `desktop.use`、永久用户组只提供 `relay.join`，不能把桌面权限也视为永久。许可模块需按授权来源计算每个 feature 的有效截止点（同 feature 多个来源取其有效并集），再把本次包含的所有 feature 的截止点取最早值限制 exp；不要为此改变其他业务现有的合并语义。

### 4.2 拟新增接口

以下路径均为**新接口提案**，当前仓库不存在：

| 接口 | 认证及用途 |
|---|---|
| `POST /api/desktop/challenges` | 有效 desktop access token；创建短时、单次、绑定动作的挑战 |
| `POST /api/desktop/devices` | token + 设备持有证明；幂等登记，返回 pending/approved/revoked |
| `GET /api/desktop/devices` | 仅查看自己的设备与申请状态，不返回密钥或其他用户信息 |
| `POST /api/desktop/leases` | token + 新挑战证明；原子检查状态与名额，创建或续期当前运行许可 |
| `DELETE /api/desktop/leases/current` | token + 设备证明；注销当前运行会话；本地清理不等待网络成功 |
| `/api/admin/desktop/devices` | 沿用管理端权限与敏感操作复核；列出、批准、撤销、调整设备额度 |
| `/api/admin/desktop/sessions` | 沿用管理端权限；查看活跃运行会话并撤销 |

自助设备查询不允许任意删除已批准设备来绕过管理员审核。待审批查询遵守 Retry-After，只有授权页等待时才轮询；挑战、申请与续期都按账号/设备/IP 限流，返回明确错误码且不记录完整凭据。

### 4.3 数据模型与并发

复用 `users`、`services`、`user_services`、用户组绑定、OAuth 客户端与刷新令牌表，补充：

| 新表（建议名） | 主要字段及约束 |
|---|---|
| `desktop_device_policies` | `(user_id, service_id)`、max_devices、enabled、revision；无配置采用固定默认策略 |
| `desktop_devices` | id、user_id、service_id、public_key、key_thumbprint、name、state、approved_at、revoked_at、last_seen_at；同一 service 的公钥唯一，名称不作为身份 |
| `desktop_runtime_sessions` | device_id、run_id、run_key_thumbprint、client_id、lease_seq、leased_until、revoked_at；同设备只允许一个当前运行实例，过期或主动释放后才可替换 |
| `desktop_auth_challenges` | nonce 的哈希、user/client/device、action、请求绑定、expires_at、consumed_at；短期保留并接入现有 retention |

设备额度统计 approved 设备；pending 数量另外限制，批准动作也要原子检查名额。不能先查询数量、随后无条件插入。使用有条件的 `INSERT/UPDATE ... SELECT/WHERE`、唯一约束及 D1 `batch()` 原子提交，并检查实际变更行数；challenge 消费、会话创建/续期及最终允许条件应在同一事务边界内，避免撤销和续期竞态。管理员批准/撤销也进入相同数据约束。

若启用 D1 read replication，授权检查从 primary 开始，例如请求内使用 `withSession('first-primary')`；不能把跨请求顺序一致性等同于全局最新权限。最终许可写入仍用同一事务中的有效状态条件兜底，不让旧缓存重新续期。设备/会话状态以 D1 为准，不用 KV 最终一致性状态当唯一的撤销依据。

新增迁移沿用现有编号序列；当前最后一个为 `migrations/0019_notification_global_settings.sql`，实施时重新确认下一个空号，避免与 cf-auth 既有工作冲突。

审计记录至少包含设备申请/批准/撤销、许可拒绝、管理员踢出及策略变化。正常心跳只更新 last_seen，不为每分钟续期产生永久审计行；继续复用现有限流、错误映射、管理端复核和保留期限机制。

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
  "exp": 180,
  "jti": "<random lease id>"
}
```

示例时间只展示相对关系；真实值使用服务端 Unix 秒，`exp = min(now + 180, service 及本次各 feature 的授权截止点)`。授权版业务运行同时要求 `desktop.use` 和操作对应的 feature。JWT protected header 固定 `alg=RS256`、已知 `kid`、`typ=connect-hub-license+jwt`。拒绝 ID Token、OAuth access token、未知算法、未知公钥、超长 TTL、字段类型异常及 audience/service 不符的 token。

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
| Relay 本地子进程 | `internal/relay/process` 的全部业务模式 | 直接运行 EXE 或构造旧 stdin 配置均不能启动业务；子进程自己到期停止 |
| Relay 远程接入 | `server.go`、`client.go`、`device_auth.go`、`pairing_wire.go`、契约 | 分享者和加入者均验产品许可，见下节 |
| Cleanup | `internal/cleanup/client`、`cmd/app-cleanup`、任务协议 | 新扫描/清理需要 `cleanup.run`；撤销后不得启动下一变更步骤；当前步骤停在可恢复检查点 |
| 网络恢复及卸载 | `window_lifecycle.go`、平台 recovery、Cleanup restore | 无有效许可仍可只恢复本软件所有的变更及备份；不能借恢复执行新清理 |
| 构建和更新 | `scripts/buildtool/main.go`、`packaging/build-inputs.json`、更新流程 | 所有组件带相同信任配置，拒绝未授权旧组件混装，不把用户更新至旧的无授权分发包 |

### 5.1 状态、取消与恢复

状态最少包括：`locked`、`authorizing`、`device_pending`、`active`、`degraded`、`revoking`。只有 active 能发起新业务；degraded 仅允许已有业务在原许可内收尾；revoking 不接受任何旧 active 回调。

新增可重入的业务停用路径，例如 `SuspendAuthorizedWork(ctx)`：先关闭门禁、提升运行代次并取消旧 context，再停止分享/代理/转发及在途连接，撤回本软件的接管路由、DNS、系统代理。对已建立连接维护关闭能力，不能只在下次 Dial 时检查。并发启动须在提交成功结果前再次核对代次和许可。

不能直接把 `app.shutdown()` 当作锁定流程：它通过 `shutdownOnce` 永久结束窗口和 ticker。`Manager.Close()` 也永久关闭 health/monitor channel；`DisconnectAll()` 则没有关闭聚合 listener。应增加可恢复的暂停/清空业务生命周期，或明确销毁重建整个运行域，避免重新登录后死锁或恢复不全。

成功续期刷新截止点，失败不能刷新。使用在线校验建立的时间基准与进程内单调截止点；时间回拨、异常时间跳变、睡眠恢复进入暂停和重新校验，而非依赖可编辑的 `lastVerifiedAt`。子组件的截止时间不得晚于服务端签名 exp；旧 seq、旧 run_id、旧 challenge 一律拒绝。

目标时效：网络正常且续期成功得到最新状态时，撤销发现预算约为 60 + 10 + 5 秒；明确拒绝立即阻止新业务。服务不可达时最多保留最后许可的 180 秒。业务连接关闭目标 5 秒内；系统设置恢复失败保留恢复日志并重试，不能将“5 秒”写成所有平台系统调用必然完成的保证。

许可到期的判定和截止定时器存在于 Worker、Relay 及助手自身，不能只依赖 GUI 的 stop 命令。组件启动先发新的随机挑战，Hub 用本次运行私钥对组件身份/挑战/许可摘要/操作签名；组件验签及许可绑定后才放行。长期业务通过既有私有控制通道更新许可；只有存活 ping 而没有新有效许可不能续命。私钥及 refresh token 不发送给子组件，许可和证明不放命令行或环境变量。

Linux 常驻助手可以继续待命，但到期必须释放业务接管；恢复 cached DNS 原出口所需的有界日志/保护可继续存在，它不能继续提供 VPN 授权。所有恢复仍受原资源所有权、UID、路径和备份验证约束。

### 5.2 局域网分享必须覆盖两端

当前配对设备的 Ed25519 身份用于授权访问某台分享主机，与 cf-auth 的产品许可是不同权限；两者都要通过。只给分享主机加产品登录仍会允许别人用旧协议拿到共享资源。

1. 新版分享会话建立必须附加入者的短期许可，并用许可绑定的运行私钥对本次 TLS 会话挑战及 share ID 做签名，防止只复制许可文本；分享主机同时验证自己的 `relay.share` 和加入者的 `relay.join`。
2. 对口令接入、已配对设备重连、首次配对完成后的会话创建全部执行检查；不把 LAN 口令、PIN 或设备配对批准当成产品授权。
3. 加入者许可续期后通过受保护的控制请求更新。LAN 的 5 秒心跳与 15 秒连接租约不能延长产品许可；产品许可到期则关闭该客户端所有 CONNECT/DNS/TCP 流。分享者许可到期停止整个分享。
4. 明确升级 LAN 协议主版本或要求不可降级的新能力；授权版服务端拒绝没有产品许可的旧端。旧版分享服务器无法提供该保证，授权版客户端也不自动回退旧协议。
5. 普通 SOCKS/HTTP listener 仅允许回环，导入旧 LAN 监听配置时提示并迁移为回环，其他网关配置保留。LAN 转发必须经过上述 Relay 许可校验。

如果朋友持有系统权限后自行搭建转发代理，软件无法可靠阻止；本方案关闭的是原版产品直接提供的无许可分发路径，不把客户端约束描述成对任意网络重分发的保证。

## 6. 分阶段实施计划

以下均为未实施任务。每阶段单独提交产品、fork、cf-auth 改动和验证记录；不覆盖 cf-auth 现存未提交工作。预计一名熟悉项目的开发者约 **10–15 个开发日**，是工作量估算，真实 Windows/Linux 机器及双机联调时间另计。

| 阶段 | 交付内容与具体位置 | 依赖与通过条件 | 估算 |
|---|---|---|---|
| P0 契约与基线 | 冻结 cf-auth 当前工作树；定义错误码、许可字段、challenge/签名格式、scopes、过期和恢复规则；固定各协议版本及测试向量 | 形成接口和跨语言正反例；列出业务入口；确认正式包包含的组件 | 1 日 |
| P1 cf-auth 许可服务 | 新增 `src/desktop-devices.mjs`、`desktop-licenses.mjs`、`routes/desktop.mjs`、管理路由、D1 迁移；修改 `app.mjs` 路由、OAuth 回环策略；增加设备管理页/审计显示 | 白名单、过期、设备批准/额度、并发续期与撤销测试在真实 D1 workerd 环境通过；不破坏其他 client 的精确回调和 confidential introspection | 2–3 日 |
| P2 Hub 登录与门禁 | 新增 `internal/license`、授权页面和凭据项；修改 desktop 装配、Manager/路由/DNS/本机软件；实现可恢复停用路径和 serial refresh | 未授权从冷启动到后台均无业务副作用；撤销关闭已有连接；重新授权恢复且旧回调不能上线 | 2–3 日 |
| P3 组件独立执行限制 | fork 新增纯 Go `hublicense`；Worker/Helper/Relay/Cleanup 增加挑战、许可更新和到期处理；更新任务协议/IPC、构建公钥输入及固定内核指针 | 绕过 GUI、伪造 stdin、混装旧组件、冻结 Hub 心跳均不能维持业务；恢复/卸载仍可执行 | 2–3 日 |
| P4 分享许可和传播边界 | 升级 LAN 会话协议，两端许可及持有证明；覆盖口令/配对/自动重连；普通代理限制回环；scopes 动态撤销 | 无产品授权机器即便持有分享口令或旧设备凭据也不能访问；已有流到期关闭，不能降级 | 1–2 日 |
| P5 完整验收与分发 | Linux/Windows 实机、双机、休眠/断网/重启/升级；正式包检查、文档、管理员发放/换机/撤销操作说明 | 第 7 节用例全部有证据；发布前回归完成；不将 P2 的登录页状态当成完整授权版交付 | 2–3 日 |

建议按 P0 → P1 → P2 → P3 → P4 → P5 实施；P1 的签名字段与 P3 的验签向量同步冻结。P0–P4 尚未完成时只在内部测试，不给朋友分发称为“强制授权版”的半成品。

兼容和回退：新增表默认不影响其他 service；原生回环策略默认关闭；现有用户配置继续加载，授权凭据独立存储。授权服务故障可回退服务实现/迁移的增量，已分发客户端继续按有界许可失效，**不添加故障时自动免授权的回退**。客户端回退仅到仍执行授权的兼容版本；旧无授权版本不在可用回退清单。

## 7. 验收清单

| 场景 | 必须观察到的结果 |
|---|---|
| 冷启动未登录，同时配置 AutoConnect、分享、自动接管 | 只展示授权状态；无网关认证、业务代理、分享监听、接管规则及业务子进程 |
| 登录有效但无 service 或无 `desktop.use` | 拒绝运行；界面与后端结果一致 |
| 新设备/第 3 台设备/并发设备批准 | pending 不可用；额度原子生效，无并发越额 |
| 复制安装包、config、许可 JSON 到另一机器 | 仍需账号、设备批准和对应私钥；复制普通文件不产生授权 |
| 直接启动 Worker/Relay/Capture/Cleanup | 缺许可或持有证明拒绝业务；恢复模式仅允许既有恢复 |
| 管理端解绑、禁用、设备撤销、会话撤销 | 不能再续期；在约定时间内关闭已存在的 TCP/UDP/DNS/分享流 |
| 授权只有数秒即到期 | 签名 exp 不越过授权期限，不额外赠送 180 秒 |
| 不同来源的 scopes 有不同到期日 | 每个已签发 feature 的截止点都不越界，永久用户组的其他 scope 不延长短期 `desktop.use` |
| 撤销直接绑定但仍有用户组授权 | 管理端显示有效权限来源，不能误报“完全撤销”；设备/账号禁用立即阻止续期 |
| 服务离线/网络超时/TLS 错误/异常响应 | 不建立新权限；旧许可不延长；启动仍强制联网 |
| 本产品代理/TUN/分域 DNS 正在运行或已经停止 | 授权请求不循环依赖自己的业务会话，正常 HTTPS 验证不因网关兼容设置被放宽 |
| refresh 轮换、多并发请求、响应丢失 | 单路刷新，不重复消费旧 refresh token；结果不确定回登录 |
| 旧 token、错误 iss/aud/service、HS256/none、未知 kid | 拒绝；不访问凭据中的任意 jku/x5u 来信任新公钥 |
| challenge 重放、另一 run/设备/动作的证明 | 拒绝；重复 nonce/seq 不改变截止时间 |
| 回调错误 state/nonce/issuer，伪造 Host、取消、超时 | 交易失败并销毁临时状态；只监听回环随机端口 |
| 非原生客户端使用随机回调端口/非回环 HTTP | 仍按原精确规则拒绝 |
| 撤销时正在登录/重连/恢复接管/发布资源 | 旧代次结果被丢弃，不重新创建 listener 或路由 |
| GUI 崩溃/被强杀/冻结 IPC/仅伪造 keepalive | 子组件独立过期；系统恢复保留日志，原业务不可继续 |
| 只复制父进程启动消息或传入攻击者公钥 | 组件随机挑战/内置可信 key 拒绝，不能自行签发许可 |
| 只有分享口令、配对私钥或旧版 LAN 客户端 | 无 `relay.join` 许可不可访问；新版不得降级 |
| 撤销分享方或加入者 scopes | 相应服务/客户端现有流关闭，LAN 心跳不能续产品许可 |
| 把普通代理设为 0.0.0.0/局域网地址 | 受许可版策略拒绝或明确迁移回环，不变成共享入口 |
| 时间回拨、休眠跨过许可期限、重启后载入旧许可 | 不复活许可；恢复前在线验证 |
| 凭据库不可用/写入失败/旧配置选了文件凭据 | 不泄漏 refresh token/私钥到配置或明文 fallback；可明确进入仅本次会话模式 |
| 锁定后重新登录、切账号、换设备 | 旧运行域彻底结束，新运行可用，无重复 listener/死锁 |
| 未授权时修复路由/DNS/系统代理或卸载 | 可以恢复本软件的变更，不影响其他 VPN/网络工具 |
| Cleanup 变更途中失效 | 安全检查点退出、日志可恢复，不直接 Kill 导致半清理状态 |
| 公钥轮换、组件混装、产品升级 | 兼容版本可验；未知 key/旧组件拒绝业务，不提供免授权回退 |

自动化覆盖：cf-auth Node 单测 + workerd/D1 原子行为；Go 许可验签/时钟/状态机测试；Manager 取消与竞态测试；真实子进程和 LAN 协议集成；Linux/Windows 构建及实机恢复。对到期关闭须建立真实持续连接观察终止，不能用“新请求返回 403”代替。跨语言测试向量覆盖 JWT、ES256 证明及重放；受影响核心包目标覆盖率 80% 以上，覆盖率不替代入口清单和实机验收。

## 8. 当前验证记录

本轮只增加方案文档，没有新增授权代码，也没有验证任何线上部署状态。

- `cf-auth`：`node --test test/oauth2-standard.test.mjs test/openid-client-interop.test.mjs test/p1-sessions-keys-jwks.test.mjs test/services.test.mjs` 返回 0，4 个文件级执行项通过。这证明现有相关基线可运行，不代表设备许可能力已实现。
- aTrustHub：`internal/workeripc`、`internal/components` 测试通过；Worker 协议生成器 `-check` 通过，当前 Hub/fork 协议一致。
- aTrustHub：选择不使用端口监听的 9 个 Store/SessionSecrets 测试和 7 个 Manager 测试运行通过。
- 尝试运行完整 `internal/store`、`internal/vpn` 时失败，输出包含 `listen tcp 127.0.0.1:0: socket: operation not permitted` 以及 Worker 退出错误。当前沙箱禁止端口监听，不能据此声明全量回归通过，也不能把所有 Worker 错误在未单独复验前都判为同一原因。应在允许监听的开发/CI 环境补跑，不修改业务测试来适应沙箱。
- 文档交付执行文件引用存在性、源码定位、协议基线和差异检查；无须为文档建立新的业务测试。

## 9. 管理员与朋友看到的结果

朋友首次打开看到“登录并申请使用”，浏览器完成登录后显示设备审批状态。获批后进入现有界面，正常重启可自动刷新身份并在线取得许可，无需每次输入密码。授权不可用时显示具体原因和重试/退出入口，业务功能保持锁定。

管理员继续在 cf-auth 管理账号与 service，新增设备审批和运行会话列表即可。后台可按用户/设备撤销；按需给可信朋友开放分享和清理权限。cf-auth 只处理身份、权限、设备和许可，不接收 VPN 密码、不承载 VPN 业务流量。

## 10. 官方资料核对

- RFC 8252 §6、§7.3、§8.1、§8.5：系统浏览器、原生应用 PKCE、回环随机端口与 public client。已读取 `https://www.rfc-editor.org/rfc/rfc8252.txt`。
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
