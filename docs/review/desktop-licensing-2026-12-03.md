# 桌面授权验证记录与同事评审

2026 年 11 月 27 日起草，12 月 3 日复核。对应方案 [plans/desktop-licensing-2026-11-27.md](../plans/desktop-licensing-2026-11-27.md)：这里只放候选版本、自测证据与评审步骤，方案的结论、执行边界和验收清单仍在方案文档。

## 1. 待评审版本

2026-12-03 本地证据来自下列工作树，包含已跟踪及未跟踪的桌面授权改动。交接时记录同一组双仓候选提交或快照，正式包验收记录对应的构建收据。

| 仓库 | 分支、HEAD 和内核锁 |
|---|---|
| aTrustHub | `feat/desktop-licensing`，HEAD `f2a13e58192beb95130c06dd6c0dc684d7865bce`，内核 `de9d8333e0777d99c4f87b20dea915342deadbb4`（本地 `feat/desktop-licensing`，含 §5 的两处修复，尚未推送） |
| cf-auth | `main`，HEAD `70e817fa775febde7bcbdf1f82233788a65b4b43`。本地 `feat/desktop-licensing` 指向同一提交，桌面授权改动位于 `main` 工作树 |

## 2. 三轮自测与审查

1. **OAuth 与网页分权**。核对固定桌面 client、回环与 PKCE、原回调换码及 OIDC 验签。设备审批和策略归管理端，解绑、换绑、恢复归设备所有者。测试覆盖管理员踢出、普通用户权限及其他用户无法操作该设备。
2. **签发契约与并发**。统一 Go 与 cf-auth 签发和释放挑战的绑定代次，补上 D1 提交时的用户、客户端、策略、授权截止点与会话校验。Go 对 cf-auth 实际路由联调登记、审批、签发、幂等重试、续期与释放，另测旧运行会话和旧序号拒绝。
3. **运行门禁与回归**。覆盖组件暂停、续期与截止后的关闭。Relay 由桌面主进程记录已接受序号，回归覆盖重建边车 broker 后继续拒绝较旧序号。检查三平台交叉编译、内核锁、协议和共享核心。

| 验证范围 | 2026-12-03 结果 |
|---|---|
| Go 1.27.4 | Hub 构建、`vet`、全量测试、内核测试、`workeripc`/`vpn`/`relay`/`relay/process`/`license` 竞态测试、Go 格式、协议生成检查、开发构建门禁通过。Windows amd64、macOS amd64/arm64 交叉编译通过 |
| 授权覆盖率 | `internal/license` Go 单仓为 71.0%。提供 `CF_AUTH_TEST_CHECKOUT` 并启用跨仓生命周期用例后语句覆盖率为 80.9% |
| cf-auth Node 24 | `npm test` 的 Node 319/319、workerd 24/24 通过。还原演练曾超时，已复现 Wrangler 本地 `--file` 导入写入后未及时退出。导入增加 `--json` 后完整加密备份恢复用例通过 |
| Android | 共享核心 Go 检查及脚本单测 20/20 通过。`scripts/android.sh test --variant all` 待在锁定的 JDK 17 和 Android SDK 环境执行 |

## 3. 同事评审与验收方案

使用隔离的 cf-auth 测试环境和 D1，确认已应用 `0021_desktop_licensing.sql`。准备平台管理员、两名可授权的普通用户和一名无桌面授权用户。准备两台桌面测试机、测试 VPN 网关与测试签名密钥。正式候选包通过 `EASYCONNECT_DESKTOP_LICENSE_CONFIG` 嵌入匹配的 issuer、client ID 与验签公钥，各组件取自同一构建。签发侧的 secret 与客户端配置步骤见 cf-auth `README.md` 的桌面授权一节（`DESKTOP_LICENSE_RSA_PRIVATE_KEY`、`DESKTOP_LICENSE_KID`、`DESKTOP_OAUTH_CLIENT_ID`、`DESKTOP_MIN_BUILD`）与本仓 `docs/DEVELOPMENT.md` 的打包说明；`DESKTOP_MIN_BUILD` 不得高于候选包的构建号，否则签发会被拒。

| 执行人 | 操作 | 通过标准 |
|---|---|---|
| cf-auth 评审 | 跑 `npm ci`、`npm test`。重点查 `src/routes/desktop.mjs`、`src/desktop-licenses.mjs` 与迁移 | 固定桌面 client，旧授权请求在策略、设备绑定或运行会话变化时拒绝。并发签发无部分业务写入，同次重试返回原 token |
| 管理员与普通用户 | 从管理端「桌面设备授权」审批、调策略、踢出和撤销。从普通用户「管理我的桌面设备」查看、解绑、换绑和恢复 | 权限与近期认证符合方案 §4。其他用户无法变更此设备。踢出后不能自行续期，所有者重新认证并显式恢复后可开启新运行 |
| 桌面评审 | 按仓库 `AGENTS.md` 跑构建、测试、竞态和 `protogen -check`。设置 `CF_AUTH_TEST_CHECKOUT` 后执行 `go test ./internal/license -run '^TestCFAuthDesktopLifecycle$' -count=3` | 登记、审批、签发、续期和释放一致。混装旧 Worker 双向拒绝。Android 锁定工具链矩阵通过 |
| 平台测试 | 用正式候选包在 Windows、Linux、macOS arm64 和 macOS amd64 跑方案 §7。测试首次授权、拒绝、断网、允许到期、睡眠恢复、退出与系统网络回滚 | 未授权无业务副作用。已有连接按授权状态及截止点关闭。系统路由、代理、DNS 和可信恢复记录符合预期 |
| 双机与运维测试 | 双机执行口令与配对接入、两侧任一方授权失效、边车重启及重新连接。演练签名公钥轮换、崩溃后重启与管理员辅助恢复。演练 cf-auth 停机、D1 写入失败及恢复后重新续期 | 两端独立验证对应 scopes，旧端和较旧许可拒绝。签名轮换符合方案 §4。确认旧进程退出后，管理员踢出和设备所有者恢复可使同一台机器重新上线。停机演练中锁定与恢复可预期，系统网络恢复不受影响 |

每项记录双仓候选版本、包摘要和收据、平台及架构、用例、时间与时区、实际结果和脱敏日志或截图。P5 以正式包实机、双机、密钥轮换和 Android 矩阵证据为准。

## 4. 2026-12-03 复核补充

方案评审期间的补充改动与复跑结果，命令按 `AGENTS.md` §3 执行：

- **数字复现**：`go build`/`vet`、`gofmt -l` 无输出、`protogen -check`、`-race`（`license`、`desktop`、`vpn`、`relay/process`）、`GOWORK=off go test ./...`、内核模块测试、`GO=/home/ehzyil/sdk/go1.27.4/bin/go bash scripts/build.sh -development -action check` 均通过。覆盖率单仓 71.0%、`CF_AUTH_TEST_CHECKOUT` 下 80.9%，cf-auth `npm test` 323+24，`python3 -m unittest discover -s scripts -p test_android.py` 通过。
- **撤销中间态**：`internal/license` 增加 `revoking`。撤销先停止签发证明与续期，再收敛到 `locked`；组件侧（Worker、两个提权助手、Relay、`WatchComponent`）按撤销立即停止新增业务。[runtime.go](../../internal/license/runtime.go) · [component_watch.go](../../internal/license/component_watch.go) · [desktop_authorization.go](../../internal/desktop/desktop_authorization.go)
- **发布探针**：Linux 与 Windows 提权助手新增 `--authorization-required`，打包脚本据此核验助手的信任是否嵌入，与已有的 relay/cleanup 探针口径一致。Worker 的同类探针需要内核提交，随内核升级补。[trust.go](../../cmd/app-helper/trust.go) · [package-linux.sh](../../scripts/package-linux.sh) · [package-windows.sh](../../scripts/package-windows.sh)
- **仍未执行**：`scripts/android.sh test --variant all`、P4 的 Android 导入/分享回归、P5 三平台实机与双机联调。

## 5. 三轮代码评审（2026-12-04）

对两仓完整改动做了三轮评审：第一轮按模块通读并跑基线门禁；第二轮按「服务端语义 ↔ 客户端校验」逐条对齐，先写失败用例再修；第三轮做跨仓端到端、全量门禁与文档一致性复核。下面每条都有可复现的用例。

| 严重度 | 发现问题 | 处理 |
|---|---|---|
| P0 | 客户端把许可里的 `policy_revision` 钉死成初始值 1，而 cf-auth 每次管理员改策略都会把它加一。任何一次额度/启停调整后，该用户之后所有许可都会被判无效，等于永久锁死。 | 内核改为只要求正整数。[token.go](../../third_party/zju-connect/hublicense/token.go) · 用例 `TestVerifyDesktopLease/policy_revision_after_admin_edit`、跨仓 `TestCFAuthDesktopLifecycle`（含管理端 `PUT /policy` 后再续期） |
| P1 | 许可由服务端时钟签发、客户端用本机时钟校验，且要求 `iat ≤ now`。本机慢几十秒（Windows 未对齐 NTP 常见）就会把刚签发的许可判成「未来签发」并锁死续期。 | 允许 2 分钟内的未来签发，其余时钟校验保持严格。用例 `TestVerifyDesktopLease/issued_slightly_in_the_client's_future` |
| P2 | 待审批设备没有任何上限，登录用户可无限写入 `desktop_devices` 行。 | `DESKTOP_MAX_PENDING_DEVICES=8`，超出返回 `desktop_pending_limit`；客户端给出对应文案。用例 `caps pending device registrations…` |
| P2 | `jwtAlg` 在「配了 RSA 密钥但没写 `JWT_ALG`」的部署里会静默退回 HS256，与「密钥配好即 RS256」的既有行为相反，也让验证侧拒掉旧令牌。 | 未显式配置时按密钥推断 RS256，显式配置仍然优先。用例 `keeps RS256 when both RSA keys are configured but JWT_ALG is absent` |
| P2 | Windows 清理器的免许可守卫把 `--report` 也算进「变更操作」，导致 `--restore … --report …` 这条受支持的恢复路径直接退出 4。 | 从守卫里去掉 `--report`（单独出现仍被拒）。[main.go](../../cmd/app-cleanup/main.go) |
| P3 | 提权助手探针与 Relay 的「失败即暂停」缺少直接用例。 | 新增 `cmd/app-helper/trust_test.go` 与 `relay/process/license_pause_test.go` |

第三轮复跑结果（全部通过）：`go build`/`vet`、`gofmt`、`protogen -check`、`GOWORK=off go test ./...`、内核模块测试、`-race`（`license`、`workeripc`、`vpn`、`relay/process`）、`tests/e2e` 的许可与对端用例、`build.sh -development -action check`（Worker `de9d833`），以及 cf-auth `npm test`（323 + 24）。跨仓 `TestCFAuthDesktopLifecycle` 在回退内核修复时会以 `invalid Connect Hub runtime license` 失败，可作为该 P0 的回归证据。

**待办（外部动作）**：内核分支 `feat/desktop-licensing` 需要推到 fork（`origin` = `github.com/ehZyiL/zju-connect`），否则 CI 的 `submodules: recursive` 检不到 `de9d833`；推送后再复跑一次打包收据。

## 6. 易用性与权限复核（2026-12-04）

首次激活比原流程多一次 cf-auth 浏览器登录，网关仍需自己的认证。人工审批会等待，换机可能需要网页近期认证和释放名额。有效账号启用自动审批且有空余名额时，首次登录后即可进入。日常续期在后台执行，管理员开通权限、用户释放名额或恢复暂停设备后，可在桌面点「检查授权」。设置页分别显示开启分享、加入分享和 Windows 清理权限，加入失败会保留口令或 PIN 输入。相关实现位于 [桌面授权控制器](../../internal/desktop/desktop_authorization.go)、[授权界面](../../internal/desktop/desktop_authorization_view.go)和[导入预检](../../internal/desktop/import_relay.go)。

| 权限或边界 | 复核与处理 |
|---|---|
| `desktop.use` | cf-auth 在登记、审批、换绑和签发核对当前有效授权，含用户组继承，写入时复核。服务绑定被撤回返回 403。旧绑定停止续期，后台查询不会替用户重新占用名额 |
| `relay.share`、`relay.join` | 权限分别校验。分享和加入先在客户端判断，两端 Relay 验各自权限及持有证明。Windows 新增防火墙规则另由提权助手检查 `relay.share`，查询和删除保留 |
| `cleanup.run` | 新扫描和清理需要许可。许可失效后在安全检查点停止，备份查询和可信恢复仍可用。恢复要求本机管理员回执和受保护副本，拒绝经目录重解析点写入。原用户级 seal 的旧备份需管理员核对 |
| 账号撤销与设备名额 | 有尚未解除的撤销时，新设备自动审批和网页换绑转为管理员审批，其他已绑定设备可续期。此项是本轮为防止重置设备身份后自动拿回名额所选的规则。判定按账号生效：管理员「解除撤销」会把记录置为 `unbound`，撤销标记消失后该账号的自助通道立即恢复，并不只影响那一台设备 |

跨仓用例已覆盖绑定代次变化、旧运行拒绝续期、后台查询保持解绑、用户重试和重新批准后获取新许可。进程测试覆盖正式桌面授权 Relay 的配对、重连和撤销。当前 Android 未配置桌面许可，无法与正式授权桌面相互分享。Android 原有流程仍待锁定工具链与实机验证。

Worker 到期会取消上下文，Hub 在关闭超时后终止子进程。Worker 独立执行时，阻塞的 IPC 输出仍可能延迟进程退出。修复需通过内核 fork 和锁定提交更新。Windows 的 UAC、HKLM 回执与防火墙、三平台正式包及双机验收仍待实机。

## 7. 评审问题修复（2026-12-04）

第六节遗留的问题按以下方式处理，改动同时落在 cf-auth 与 Connect Hub：

| 问题 | 处理 |
|---|---|
| 权限与名额判定散落在多处，绑定参数靠手数 | cf-auth 把 `desktop.use`、自助审批判定改成 `{sql, args}` 成对返回的片段（`desktopUseClause` / `desktopSelfApprovalClause` / `desktopSelfApprovalGate`），调用方按 SQL 顺序展开 |
| 授权过期边界两套写法 | 统一为 `unixepoch(expires_at) >= nowSeconds`，与签发许可时的 `leaseChallengeConsumeStatement` 一致 |
| 自动审批与并发批准撞车时报过期状态 | 「已不在 pending」判断提前；并发批准成功直接算成功，不再回 409 或错误的 pending |
| 登记失败误报 `desktop_challenge_replayed` | 改为 `desktop_challenge_stale`，并补上权限/策略/名额三个具体原因 |
| 服务绑定撤回与缺少 scope 混在一起 | cf-auth 返回 `desktop_service_denied`，客户端文案区分「未绑定服务」与「缺少 desktop.use」 |
| 任意 5xx 都可沿用缓存许可 | 只放行 502/503/504；服务端 500 不再被静默续命，缓存保留但不采用 |
| 清理备份发布失败留下无回执的半成品 | 复制或写 HKLM 回执失败时经 pin 过的父句柄回收，已存在的备份不删 |
| 可信恢复丢失「清单 BackupID == 目录名」不变量 | 在 `RestoreBackupContext` 补回 |
| 恢复路径报错无法定位 | 报错带出具体目录；`internal/relay/process/command_windows_test.go` 的 `ensure(ctx)` 签名不同步导致 Windows 测试包无法编译，一并修掉 |
| 恢复路径经过重解析点 | 保持 fail closed。提权恢复的目标目录在进程外可被普通用户替换，解析并跟随 junction 会让它往受保护目录写文件；清理只还原机器级路径，不需要跟随用户级挂载点。已改为可定位报错并在开发文档与 Windows 快速上手写明 |
| 解除撤销的实际影响范围 | 判定按账号生效：解除撤销后该账号的自助换绑与自动审批立即恢复。已写进方案与本节表格 |

复跑：cf-auth `npm test`（349 + 24）、`GOWORK=off go test ./...`、`GOOS=windows go vet ./...`、`gofmt`，以及带 `CF_AUTH_TEST_CHECKOUT` 的跨仓 `TestCFAuthDesktopLifecycle`。Windows 侧的 HKLM 回执、重解析点拒绝与防火墙握手仍待实机。
