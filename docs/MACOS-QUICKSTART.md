# Connect Hub macOS 快速入门

本文介绍 Connect Hub 在 macOS 上的安装、接管模式、权限授权、局域网分享与常见问题排查。Connect Hub 是独立的第三方客户端，不代表 EasyConnect、aTrust 或其他网关厂商的官方支持。

> 本文件在打包时会被放入 `.app` 的 `Contents/Resources/README.md`，内容保持自包含。
> 验收状态：macOS 已完成 arm64 与 amd64 的构建与打包接入，但部分桌面功能尚未逐项做实机验收（如跨机局域网发现、macOS 15 本地网络权限流程）。未验证项详见仓库 `docs/roadmap.md`。

## 1. 系统要求

- macOS 11.0 或更高版本。
- 按芯片选择对应架构的包：Apple Silicon（M 系列）用 `arm64`，Intel 用 `amd64`，两者不通用。
- 权限要求：
  - 日常代理与网关登录：普通用户权限即可。
  - 切换「系统代理」：每次需要管理员授权。
  - 「全局 TUN」（仅 aTrust）：首次安装免密 sudoers 助手规则时需要管理员授权。

## 2. 安装

在 [GitHub Releases](https://github.com/ehZyiL/aTrustHub/releases) 下载对应架构包，或参考仓库 `docs/DEVELOPMENT.md` 构建。包内目前使用 **ad-hoc 签名（`codesign -s -`），未做 Apple 公证**，首次打开可能被 Gatekeeper 拦截。

### 方式一：DMG

1. 打开 `connect-hub-macos-<arch>.dmg`，把 **Connect Hub** 拖入 `Applications`。
2. 首次启动若提示「无法验证开发者」，在 Finder 中右键应用选择「打开」，或执行：
   ```bash
   xattr -dr com.apple.quarantine "/Applications/Connect Hub.app"
   ```

### 方式二：tar.gz 便携包

```bash
tar -xzf connect-hub-macos-arm64.tar.gz
open "connect-hub-macos-arm64/Connect Hub.app"
```

不要单独把 `Connect Hub.app/Contents/MacOS/` 里的可执行文件拷出来运行，它依赖包内的 `core/` 组件：

```text
Connect Hub.app/
└── Contents/
    ├── Info.plist
    ├── MacOS/
    │   ├── connect-hub              # 主程序
    │   └── core/
    │       ├── connect-hub-worker   # EasyConnect 引擎（Worker IPC v8）
    │       └── connect-hub-relay    # 局域网分享 / DNS-SD 边车（relay-process-v3）
    └── Resources/                   # 图标、LICENSES 与 README.md
```

macOS 包不包含 `connect-hub-capture`（没有「应用接管」），默认也不包含旧全局 TUN 所需的 `zju-connect-multitun`。

### 自用正式包与授权包

从 GitHub Releases 下载或默认通过 `scripts/package-mac.sh`（`prod` 模式）构建的包都是**自用正式包**：不嵌入运行许可，启动后无需发行账号登录，更新检查走 GitHub Releases。只有显式以 `EASYCONNECT_BUILD_MODE=licensed` 打包才会嵌入 `packaging/desktop-license/hub-license.json` 并启用发行授权登录。

## 3. 接管模式

macOS 提供「不使用」「系统代理」两档，特定条件下会显示历史保留的「全局 TUN」；**没有「应用接管」**（不支持按进程接管或 cgroup 分流）。

| 模式 | 工作机制 | 适用场景 |
|---|---|---|
| **不使用** | 纯本地 SOCKS5/HTTP 端口：每个接入点独立端口 + 统一入口（默认 `127.0.0.1:1080`） | 手动给终端工具、数据库客户端、浏览器扩展配置 `127.0.0.1:端口` |
| **系统代理** | 托管 macOS HTTP/HTTPS/SOCKS 代理；退出或统一入口异常时尝试恢复 | 日常网页浏览与遵循系统代理的软件；**每次切换需要管理员授权，故不提供启动自动恢复** |
| **全局 TUN**（历史保留） | 由 `zju-connect-multitun` 创建 `utun` 并配置路由与 DNS，仅支持 aTrust 会话 | 仅有 aTrust 接入点且另行部署了该助手时使用 |

- 默认发行包不含 `zju-connect-multitun`；若选择了「全局 TUN」，需要在线 aTrust 会话，并在仓库内用 `make helpers-all` 编译后将对应架构助手放到应用的 `Contents/Resources/`（或打包资源目录）。
- 「系统代理」和「全局 TUN」都会修改系统网络设置，切换前请确认没有其他 VPN 软件正在托管代理。多网关资源冲突时可在策略设置中指定默认网关。

### sudoers 免密规则

首次启动全局 TUN 时输入管理员密码会写入：

```text
/etc/sudoers.d/atrust-hub      # <你的用户名> ALL=(root) NOPASSWD: <助手的绝对路径>
```

卸载或移动安装位置时请删除该文件，避免留下指向已删除路径的免密规则。

## 4. 接入点、内网服务与日志

### 4.1 接入点与认证

支持同时添加并连接多个网关：

1. 点击「添加接入点」，填写名称、协议（EasyConnect 或 aTrust）与网关地址（如 `vpn.example.com:443`）。编辑离线接入点保持离线；修改在线接入点的连接参数会触发重连，期间手动断开可取消重连。接入点卡片支持多个「置顶」，离线时仍保留快捷连接入口。
2. 认证方式：
   - EasyConnect：账号密码，按网关要求弹窗处理图形验证码（可点击图片刷新）、短信或动态口令。
   - aTrust：账号密码（可选登录域、TOTP）、企业微信扫码或客户端确认、浏览器 SSO（CAS / IDaaS）。浏览器 SSO 需要 `/Applications` 下安装 Chrome、Edge、Chromium 或 Brave。
3. 网关证书异常（仅 EasyConnect 指纹核验路径）：点「查看网关证书」读取 SHA-256 指纹，核实来源后手动信任。

连接过程中可取消；会话检测超时会暂时保留「在线」并提示无法确认；意外断开后首页显示原因，按设置中的自动重连策略恢复。

> aTrust 协议代码来自上游，尚未在本分支做完整实机回归，当前实测以 EasyConnect 为主。

### 4.2 内网服务、常用网站与日志

- 「内网服务」包含「收藏与最近使用」和「网关发布」两个区域，支持统一搜索与「全部 / 收藏 / 最近 / 已启用」筛选；发布的服务可按接入点分组启停、查看详情或做 TCP 检查。
- 首页「常用网站」展示收藏和最近网站（最多 8 项）。只有浏览器成功启动才记为最近使用；取消收藏、删除网站和清空最近互不影响。
- 日志在「设置 → 日志」，按全部、访问、运行、TUN／接管分类；「清空」只清当前窗口缓存，不删除磁盘上的 `app.log`。

## 5. 局域网分享与自动发现

开启某接入点的「局域网分享」后，本机只把该接入点授权范围内的 TCP 资源转发给同网段设备，公网流量仍由接收端本地网络承担。**启用前请确认组织规则允许此类转发。** 正式发行包可能要求分享双方完成发行许可握手。

同事可在发现列表中找到主机后使用 8 位限时邀请码申请配对（由主机核对校验码与设备标识后批准），也可粘贴完整分享口令加入。完整口令含令牌和证书指纹，请通过私下渠道传递。

macOS 上需要注意两个系统权限：

1. **本地网络权限（macOS 15+）**：首次发布或浏览局域网发现时系统会询问是否允许连接本地网络设备；拒绝后自动发现不可用，可到「系统设置 → 隐私与安全性 → 本地网络」重新开启。包内已声明 `NSLocalNetworkUsageDescription` 和 `NSBonjourServices = _connecthub._tcp`。
2. **应用防火墙**：若「系统设置 → 网络 → 防火墙」已开启，请允许 Connect Hub 接受传入连接；程序不会自动修改防火墙规则。跨机发现还需要 5353/UDP 双向可达。

「暂停共享」保留已配对设备并使当前邀请码失效；「关闭共享」删除分享身份并使所有旧口令和设备授权失效。

## 6. 常见问题

**Q1：为什么点「系统代理」每次都弹管理员密码？**
macOS 通过 `networksetup` 修改系统代理需要管理员权限，且本应用不提供「启动后自动恢复系统代理」。不用代理时切回「不使用」即可。

**Q2：看不到「全局 TUN」选项？**
需要先有 aTrust 接入点；启动还需要在线会话和另行部署的 `zju-connect-multitun` 助手。EasyConnect 请使用「系统代理」或「不使用」。

**Q3：同事连不上我的分享？**
检查应用防火墙是否允许传入连接、系统「本地网络」权限是否被拒、端口是否在监听（`lsof -nP -iTCP:<端口> -sTCP:LISTEN`）、双方是否在同一网段以及 5353/UDP 是否可达。看到「分享会话已过期」时先向主机确认设备授权状态。

**Q4：日志在哪里？**
默认在 `~/Library/Application Support/connect-hub/` 下的 `app.log` 和 `stderr.log`（可通过环境变量 `CONNECT_HUB_HOME` 指定其他目录）。启动无窗口时先查这两个文件和 `pgrep -ax connect-hub`（是否已有实例占用单实例锁）。

**Q5：如何彻底卸载？**
```bash
rm -rf "/Applications/Connect Hub.app"
sudo rm -f /etc/sudoers.d/atrust-hub          # 仅当装过「全局 TUN」时
rm -rf "$HOME/Library/Application Support/connect-hub"   # 配置、资料与日志
```

**Q6：使用说明、许可证与更新入口？**
都在「设置 → 关于」。「使用说明」优先打开配置的在线文档（若有），否则打开 `.app` 内 `Contents/Resources/README.md`；「查看许可证」打开 `Contents/Resources/` 下的许可证文件。prod 自用包和开发构建查 GitHub Releases；显式以 `licensed` 模式嵌入发行配置的构建才查询发行服务签名清单，下载校验 `.dmg` 后挂载，由你手动拖入「应用程序」覆盖（ad-hoc 签名未公证，不做静默替换）。
