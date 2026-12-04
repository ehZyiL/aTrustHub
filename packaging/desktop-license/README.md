# 桌面许可打包配置（公开）

`hub-license.json` 会被 `scripts/buildtool` 默认嵌入到 `connect-hub` 与 `connect-hub-worker`
（`-X …desktopLicenseBuild=…`），也是 `app-helper` / `app-cleanup` 校验许可的依据。
它只有 issuer、client ID、构建号和**验签公钥**；签名私钥只在 cf-auth 的 Worker Secret 里
（`DESKTOP_LICENSE_RSA_PRIVATE_KEY`），永远不要放进本目录。

`scripts/buildtool` 在未显式传入 `-desktop-license-config` / `EASYCONNECT_DESKTOP_LICENSE_CONFIG`
时就用这份文件；正式打包缺少它会被拒绝，避免打出一个没有授权的包。
`-development` 构建默认**不嵌入**（保持"不具备许可"的本地调试形态），要调试授权流程就显式传路径。

## 必须与 cf-auth 一致

| 字段 | 必须等于 cf-auth 的 |
|---|---|
| `issuer` | `wrangler.toml` 的 `PUBLIC_BASE_URL`（无尾斜杠） |
| `clientId` | `DESKTOP_OAUTH_CLIENT_ID` |
| `build` | 候选包的构建号（cf-auth 用 `DESKTOP_MIN_BUILD` 拒旧构建） |
| `publicKeys[].kid` | `DESKTOP_LICENSE_KID`（RFC 7638 缩略图） |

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
