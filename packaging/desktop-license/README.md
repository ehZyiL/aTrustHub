# 桌面发行授权配置

本目录的 `hub-license.json` 用于构建端的桌面发行授权和更新验签，不改变仓库源码的 AGPL-3.0 许可证，也不代表所有构建都必须启用发行授权。发布前请确认其中只有公开地址、构建标识和公钥，不包含签名私钥、keystore 口令、OAuth 客户端密钥或其他访问凭据。

在显式走 `licensed` 模式打包时，`hub-license.json` 会被 `scripts/buildtool` 嵌入到 `connect-hub`、`connect-hub-worker` 及网络/清理组件（`-X …desktopLicenseBuild=…`）。
它只有 issuer、client ID、构建号和**验签公钥**；签名私钥只在 cf-auth 的 Worker Secret 里
（`DESKTOP_LICENSE_RSA_PRIVATE_KEY`），永远不要放进本目录。

**默认公开构建不会嵌入这份文件**：`bash scripts/build.sh` 不带参数（或加 `-prod`）以及 `package-*.sh` 默认的 `prod` 模式都强制不嵌运行许可（`license_mode: self-use`），也不会读取环境变量来隐式开启许可。只有**显式授权模式**——`scripts/build.sh -licensed` 或 `EASYCONNECT_BUILD_MODE=licensed bash scripts/package-*.sh`——才会在未显式指定配置路径时使用这份默认文件（也支持在授权模式下用 `-desktop-license-config` 或 `EASYCONNECT_DESKTOP_LICENSE_CONFIG` 指定其他文件），缺少配置时拒绝打包。显式给非 `-licensed` 构建传 `-desktop-license-config` 文件路径同样会嵌入（用于调试或定制）。

## 必须与 cf-auth 一致

| 字段 | 必须等于 cf-auth 的 |
|---|---|
| `issuer` | `wrangler.toml` 的 `PUBLIC_BASE_URL`（无尾斜杠） |
| `clientId` | 产品行的 `oauth_client_id`（单产品时是 `DESKTOP_OAUTH_CLIENT_ID`） |
| `build` | 候选包的构建号（cf-auth 用 `DESKTOP_MIN_BUILD` 拒旧构建，也用清单的 `minBuild` 强制升级） |
| `publicKeys[].kid` | 产品行的 `license_kid`，留空则用 `DESKTOP_LICENSE_KID`（RFC 7638 缩略图） |

## 更新清单也认这组公钥

`publicKeys` 同时是**更新清单的验签公钥**：cf-auth 用同一把 RSA 私钥分别签发许可
（`typ=connect-hub-license+jwt`）和清单（`typ=connect-hub-update+jwt`）。所以只需要维护
一套密钥，客户端也只需要内置一组公钥。清单地址由 `issuer` 推导：
`<issuer>/api/public/desktop-updates`，不需要额外字段。

| 字段 | 含义 | 缺省 |
|---|---|---|
| `updateChannel` | 请求的更新渠道，只能是 `stable` / `beta` | `stable` |

这个渠道要和发布时一致：CI 发 `v0.3.0` 进 `stable`，
发 `v0.3.0-beta.1` 进 `beta`（由 `scripts/publish-releases.sh` 自动判定）。

## 多产品字段（可选，缺省即 Connect Hub）

cf-auth 可以给多个软件发许可（见 cf-auth 的 `docs/desktop-licensing-multi-product.md`）。
换一份本文件就能把同一个客户端骨架装成另一个软件，不改代码：

| 字段 | 含义 | 缺省 |
|---|---|---|
| `product` | 服务端的 `service_id`；客户端据此生成证明载荷 | `connect-hub-desktop` |
| `serviceId` | 同 `product`，内核用它判定许可的 `service_id` 声明 | 由 `product` 补全 |
| `audience` | 许可的 `aud`，产品之间互不认账 | `connect-hub-runtime` |
| `features` | 该产品允许的 feature 目录，必须包含 `desktop.use` | Connect Hub 的四个 scope |
| `maxTtlSeconds` | 允许的最长许可有效期 | `4200` |
| `docsUrl` | 「关于 → 使用说明」优先打开的地址，**只接受 https** | 退回落包的 `README.md` |

只写 `product` 也可以：解析时会把它补成内核的 `serviceId`。但 `product` 与 `serviceId`
同时出现且不一致会被拒绝——两份不同的值必然有一边是错的。

`audience` / `serviceId` / `features` 只允许小写字母、数字与 `. - _ + /`（内核加载时校验），
写错会让客户端直接报「授权配置无效」，所以在管理台改完这些值要跑一次上面的 `license:key` 校验。

对不上时客户端不会报「配置错」，而是登录成功后一直停在「无法完成授权检查」——因为客户端
每拿到一份许可都会判为无效。所以改这里之后请跑一次：

```bash
# 在 cf-auth 仓库里（它知道生产期望值）：
npm run license:key -- /path/to/aTrustHub/packaging/desktop-license/hub-license.json
# 或者直接检查已经构建出来的二进制里到底嵌了什么：
npm run license:key -- --from-binary ./build/connect-hub-linux-amd64/connect-hub
```

`scripts/buildtool` 的单测会把 issuer / clientId / kid 钉在生产值上：改错了会直接失败，
轮换密钥时要一起改那个测试（这是有意的绊线）。
