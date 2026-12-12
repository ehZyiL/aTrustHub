# 备份与同步（WebDAV）

状态：已实现，桌面与 Android 都有入口；核心逻辑在 `internal/backup`。
真实服务器（`file.520217.xyz`）已跑通上传、覆盖写、条件 GET、两设备同步与恢复预览。

## 目标与约束

- 服务器一律不可信：**整包加密**，明文只留列表要显示的元数据。
- 部署方不接受把用户数据托管在我们的服务器上：备份落到**用户自己的 WebDAV**。
- 换机要能救：口令由用户设定，只要记得口令，新设备就能解开旧备份。
- 不做实时双向同步：配置只有几十个接入点、一天改一两次，整包 + 三方合并足够。

## 数据分层

| 分类 | 内容 | 是否跨设备 |
|---|---|---|
| 接入点 | `points[]`（`id` 稳定，作合并主键） | 是 |
| 设置 | 外观、分流、路由策略、DNS 绑定、超时、自动重连等 | 是 |
| 设备本地设置 | `listenHost`、`aggregatePort`、`secretStore`、`captureMode`、`tunEnabled`、`tunPointID`、`hideDock`、`quitOnClose`、`backup*` | **否**，合并时被清空比较、应用时用本机值覆盖 |
| 密码 / TOTP | `atrust.pw.<id>`、`atrust.totp.<id>` | 是（在密文里） |
| 代理用户名/密码 | `settings.proxyUsername` / `proxyPassword` | 是（在密文里） |
| 不进备份 | license 与设备凭证、`atrust/*.resource.json`、`journal`/`aliases`、`system-tun.json`、日志 | 否 |

`DeviceLocalSettings` / `KeepDeviceLocal`（`internal/backup/payload.go`）是这两条口径的唯一实现。

## 信封格式

```json
{
  "schema": 1,
  "product": "connect-hub",
  "deviceId": "…", "deviceName": "…",
  "rev": 12, "updatedAt": 1765497600000,
  "conflicts": 0, "points": 3,
  "kdf": { "name": "argon2id", "m": 65536, "t": 3, "p": 1, "salt": "b64" },
  "alg": "A256GCM",
  "ciphertext": "b64(nonce‖ciphertext)"
}
```

- 密钥：口令经 **Argon2id**（m=64 MiB、t=3、p=1、16 字节 salt）派生 32 字节。
- 加密：**AES-256-GCM**，AAD 绑 `schema|product|rev`；明文头被改过（例如把 rev 调小）就解不开。
- KDF 参数**原样参与派生**，客户端不会「顺手调大」成本，否则旧备份就解不开了；只做越界拒绝（`envelope.go` 的 `DeriveKey`）。

## WebDAV 客户端（`internal/backup/webdav.go`）

实测踩出来的约束，改动前先看这几条：

1. **固定 HTTP/1.1**。`file.520217.xyz` 这类服务端在 HTTP/2 上会握手超时、PUT 返回 409、MOVE 直接 404；同一台服务器换 HTTP/1.1 一切正常。
2. **覆盖写不能就地 PUT**。有服务端（Netcatty #2223）覆盖时不截断，新内容更短就留下旧尾巴。流程是：PUT 到临时文件 → MOVE 覆盖；MOVE 不支持（405/501）→ DELETE + PUT；DELETE 也失败 → **中止**，绝不就地覆盖。
3. **上传后回读校验**：GET 回来比对 sha256，不信 201，也不信 Content-Length。
4. 逐级 `MKCOL`，已存在返回 405/301 都算成功。
5. 条件 GET 用 `If-None-Match`，命中返回 304。
6. 网络层失败重试 2 次（500ms、1000ms）；另外对 MKCOL/GET/PROPFIND/PUT/DELETE 的 **502/503/504 也重试**（这台服务端会偶发网关抖动），MOVE 不重试。
7. `resolve()` 必须保留 endpoint 自带的路径前缀（`/dav/ser8/webdav`），直接覆盖会写到服务器根目录。

## 合并规则（`internal/backup/merge.go`）

三方合并 `base / local / remote`：

- 以接入点 `id` 为单位。两端都改过且内容不同 → **后写的保留原 id**，另一份变成副本 `名称（来自 <设备名>）`，并记一条冲突。
- 删除靠 **tombstone** 传播：基线里有、本机没有的接入点会写成删除标记；删除标记比修改更新时才生效，比它旧则修改优先。
- 配置整包写入前过 **缩水保护**：合并后接入点少于基线的 70% 直接拒绝（`ErrShrink`），需要用户确认才能强制。
- 设置按「谁改过」推进，两端都改则比时间戳；设备本地字段在比较前被清空，不会互相冲突。
- 冲突与之前轮次的冲突合并去重，最多保留 50 条。

## 本地备份与恢复

- 位置：`<数据目录>/backups/`，文件名 `20261212T193000.enc.json`，`0600`。
- 保留：最近 10 份 + 每天 1 份最多 30 天（同一份已覆盖的日期不重复留）。
- 写入用临时文件 + `rename`，断电不会留下半截备份。
- 恢复必须先预览（新增/删除/修改/设置变更/密码变更逐条列出），**应用前自动再做一份保护性备份**，所以恢复本身也可回滚。
- 同步状态存在 `<数据目录>/backup-state.json`（设备 id、rev、上次同步时间、基线负载），不进备份包。

## 入口

- **保存远端配置必须先通过连接测试**：客户端会建目录、写一个探测文件、读回来比对、再删掉，全过才落盘；失败就停在页面上显示原因（认证失败会说清要用应用专用密码）。
- 桌面：设置 →「备份」分区。地址/账号/远端目录进配置，WebDAV 密码与备份口令进系统凭据库。打开「自动同步」并记住口令后有两个时机：启动 30 秒后一次，以及每次改完配置静默 5 分钟后一次（防抖，连续改动只推最后状态）。
- Android：设置里只有一行「备份与同步」入口（和「诊断记录」同样的形态），点进去是独立整屏页面：远端配置、密码与口令、恢复预览、本地备份列表都在页面里，主操作固定在页脚。口令与 WebDAV 密码都不落盘，每次操作现输；同步与预览在 core 里后台跑，进展随 `state_poll` 的 `backup` 字段回到界面。
- 协议：`backup.configure` / `backup.local` / `backup.sync` / `backup.preview` / `backup.apply` / `backup.cancel`（`internal/androidcore/backup.go`）。

## 验证证据

- `internal/backup`：信封、合并、WebDAV 客户端（含「覆盖不截断」「MOVE 不支持」「DELETE 403」「上传被篡改」四种坏服务端）、滚动备份、服务编排。
- `internal/desktop`：分区渲染、远端表单、恢复预览、凭据不落 `config.json`、以及「点按钮 → 后台跑 → 状态回写」的整条路径。
- `internal/androidcore`：`backup.*` 命令与状态。
- Android 真机：debug 候选包在 NX721J（Android 14 / arm64）上确认设置页入口与独立页面渲染、页面内字段与按钮齐全。
- 真实服务器（需环境变量打开）：`internal/backup/backup_live_test.go`、`internal/desktop/backup_panel_test.go` 的 `TestBackupPanelLiveWebDAV`。

```sh
CONNECT_HUB_BACKUP_ENDPOINT=https://<host>/dav/<user>/webdav \
CONNECT_HUB_BACKUP_USER=<user> CONNECT_HUB_BACKUP_PASSWORD=<pass> \
go test ./internal/backup -run TestLive -v
```

## 真机验证记录（NX721J / Android 14 / arm64）

用 debug 候选包在真机上跑完整链路（本机起一个带 Basic 认证的 WebDAV，用 adb reverse 暴露给手机）：

| 步骤 | 证据 |
|---|---|
| 设置页入口与独立页面 | UI 树里有「打开备份与同步」「WebDAV 地址」「备份口令」「本地备份/同步/从云端恢复」 |
| 保存远端（含连接测试） | 诊断里 `backup.configure` accepted；测试不过不落盘，通过后页面转为「账号 u」并显示地址 |
| 本地备份 | 状态行变为「版本 2 · 1 份本地备份」，数据目录出现 `backups/20261212T133247.enc.json` |
| 同步 | 服务端依次收到 `GET → MKCOL → PUT(临时文件) → MOVE → GET(回读)`，落盘 1191 字节信封 |
| 跨端解密 | 把手机上传的那份拷回桌面，用同一口令解出 `设备=Android 版本=1 接入点=0` |
| 恢复预览 | 页面出现「恢复预览 · WebDAV · connect-hub.enc.json」与「确认恢复/取消」 |

## 已知限制

- 只支持 Basic 认证；需要 Digest 的服务端尚未支持。
- 没有实时双向同步，也没有「改完立刻推」的 debounce 推送。
- 口令丢失无法恢复，这是端到端加密的必然结果。
- Android 没有「记住口令」，因此手机端没有自动同步。
