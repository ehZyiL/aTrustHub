# Connect Hub · macOS 用户快速入门手册

本手册介绍 macOS 下的安装、接管方式选择、管理员授权（sudoers 助手）、局域网分享的系统权限，以及排错要点。

接入点卡片支持多个「置顶」，离线仍有快捷连接入口；「取消置顶」只改变展示。
置顶保存在数据目录的 `user-library.json`，不改变连接配置。该入口已通过共享桌面视图测试，macOS 实机待验。

首页「常用网站」将收藏与最近网站一起展示，最多 8 项，不提供筛选；「查看全部内网服务」进入网站管理与网关服务。

日志统一在「设置 → 日志」，主导航不再单列访问日志。选择「访问」可按成功/失败筛选并查看路由详情；「TUN／接管」显示启动、恢复、清理及旧助手诊断。「全部」按时间混合展示，「运行」查看登录、浏览器等运行消息。每页最多 60 条，可翻页；复制/清空涵盖筛选后的所有缓存页。窗口显示本次运行的缓存（最多 600 条），清空不删除 `app.log` 等文件；历史文件从设置的「关于 → 打开数据目录」查找。
同一网址的不同保存记录各自显示并独立打开、收藏或编辑。点击行右侧下拉箭头打开管理菜单：已保存网站提供收藏／取消收藏、编辑与删除，删除需确认；最近访问的网站可收藏或编辑保存。打开方式过长时可滚动选择。
「内网服务」只保留「收藏与最近使用」「网关发布」两个内容区，共用搜索框与「全部／收藏／最近／已启用」筛选。收藏、最近仅显示对应网站；已启用保留个人网站，只过滤停用的发布服务。网关服务直接按接入点分组，保留单项及整组启停、详情和 TCP 检查；网站、服务各按 32 条分页。搜索不发起连接或检查。
浏览器成功启动才记最近，不代表站点已连通。清空最近保留收藏，删除网站保留原浏览器项目；原项目地址变化时提示重新核对启动关联。

> 打包与 CI 已接入（arm64、amd64 各自构建，产物 `Connect Hub.app` / `.tar.gz` / `.dmg`），
> 但 macOS 分支的功能**未逐项实机验收**：跨机局域网发现、macOS 15 本地网络权限的处理仍属待验证项，
> 见 [roadmap.md](roadmap.md)。本文只写代码能证明的行为。

---

## 1. 系统要求

- macOS 11.0 或更高（`Info.plist` 的 `LSMinimumSystemVersion`）。
- 架构：Apple Silicon 用 `arm64` 包，Intel 用 `amd64` 包，两者不通用。
- 权限：
  - **日常代理与登录**：普通用户即可。
  - **「全局 TUN」**：需要一次管理员授权，用于安装免密 sudoers 助手。
  - **系统代理**：每次切换都要管理员授权，因此**不做**启动自动恢复。

---

## 2. 安装

### 2.1 DMG（推荐）

1. 打开 `connect-hub-macos-<arch>.dmg`。
2. 把 **Connect Hub** 拖到 `Applications`。
3. 首次启动：若提示"无法验证开发者"，在 Finder 里 **右键 → 打开**，或执行
   ```bash
   xattr -dr com.apple.quarantine "/Applications/Connect Hub.app"
   ```
   包内是 **ad-hoc 签名**（`codesign -s -`），未做 Apple 公证。

### 2.2 tar.gz 便携包

```bash
tar -xzf connect-hub-macos-arm64.tar.gz
open "connect-hub-macos-arm64/Connect Hub.app"
```

**不要**把 `Connect Hub.app` 里的可执行文件单独拷出来运行。

### 2.3 包内结构

```text
Connect Hub.app/
└── Contents/
    ├── Info.plist
    ├── MacOS/
    │   ├── connect-hub              # 主程序
    │   └── core/
    │       ├── connect-hub-worker   # VPN 协议引擎（IPC v7）
    │       └── connect-hub-relay    # 局域网分享 / 导入 / DNS-SD 边车（relay-process-v3）
    └── Resources/
        ├── icon.png                 # 图标
        └── (icon.icns 若存在)
```

macOS 包**不含** `connect-hub-capture`：macOS 没有「应用接管」这一档（见 §3）。
两个 `core/` 组件按需启动、空闲退出，必须与主程序来自同一次构建。

---

## 3. 接管方式：只有两档 + 一个历史选项

| 模式 | 运行机制 | 适用场景 |
| :--- | :--- | :--- |
| **不使用** | 纯本地 SOCKS5/HTTP 端口，不碰系统网络栈；每个接入点独立端口，另有统一入口（默认 `127.0.0.1:1080`） | 手动给终端工具、数据库客户端、浏览器代理扩展配代理 |
| **系统代理** | 托管 macOS 系统 HTTP/SOCKS 代理，退出或统一入口异常时尝试恢复。失败原因见「设置 → 日志 → TUN／接管」 | 日常浏览、遵循系统代理的桌面软件。**每次切换需要管理员授权**，所以不提供"启动后自动恢复" |
| **全局 TUN**（历史保留） | 由 `zju-connect-multitun` 建 `utun`、加路由并接管 DNS，**仅支持 aTrust 会话**，且需要包内带有该助手并安装 sudoers 规则 | 仅当你有 aTrust 接入点且特意部署了助手时 |

要点：

- macOS **没有**「应用接管」（`supportsResourceTUN()` 只对 Windows/Linux 为真），所以"按进程接管""按 cgroup 接管"在 macOS 上不存在。
- 已配置 aTrust 接入点时，菜单可显示「全局 TUN」。启动还需要在线 aTrust 会话和 `zju-connect-multitun`。默认发行包缺少该助手，选择该档时会提示缺少组件。自行部署可用仓库的 `make helpers-all` 编译并把相应架构的助手放到 `Contents/Resources/`。
- 「系统代理」和「全局 TUN」都会改系统网络设置，切换前请确认没有其他 VPN 客户端正在托管代理。

自动分流遇到同等归属时，优先使用在线且加入统一入口的接入点的当前声明。多个在线接入点仍有冲突时，可为目标指定网关。

### 3.1 sudoers 助手（仅「全局 TUN」需要）

首次启动全局 TUN 时会要求管理员密码，并写入一条免密规则：

```text
/etc/sudoers.d/atrust-hub      # <你的用户名> ALL=(root) NOPASSWD: <助手的绝对路径>
```

之后同一助手的启动不再弹密码。**卸载或更换安装位置时请删除这条规则**，否则留下一条指向已删除文件的免密授权。

---

## 4. 接入点与认证

1. 点 **「添加接入点」**，填名称、协议（aTrust / EasyConnect）、网关地址（如 `vpn.example.com:443`）。
   编辑离线接入点后仍保持离线。在线接入点的连接参数变化后会重新连接，期间手动断开会取消本次重连。
2. EasyConnect 使用账号密码，网关要求短信、动态口令或图形验证码时会弹窗。aTrust 提供账号密码、企业微信扫码或客户端确认、浏览器第三方单点登录（SSO / CAS / IDaaS）。单点登录需要 `/Applications` 下受支持的 Chrome、Edge、Chromium 或 Brave。
3. EasyConnect 提示证书异常时，用错误卡片上的 **「查看网关证书」** 读出 SHA-256 指纹，核对后手动信任。

**连接状态**。登录中可以取消，手动断开后回到「未登录」。会话检测超时会保留「在线」，并提示「暂时无法确认会话」。接入点意外断开后，首页卡片会显示原因。启用「连接断开时自动重连」且故障允许重试时，卡片显示「等待重连」，可以立即重连或取消。自动登录失败后，恢复网络再点「登录」。

> aTrust 分支继承自上游，本仓库未做 aTrust 实机回归；日常验证以 EasyConnect 为主。

---

## 5. 局域网分享与自动发现（可选）

启用桌面产品授权的安装包将普通 SOCKS/HTTP 代理固定在 `127.0.0.1`。启动时会提示并迁移旧局域网监听地址，保留网关配置和端口。配置无法写入时，当次运行仍限定在本机。

在接入点上开启「局域网分享」后，本机只把**该接入点已授权的资源**转发给同网段同事，公网流量仍走同事自己的网络。
同事可在发现列表选择主机，使用限时 8 位邀请码申请配对，由主机核对校验码与设备标识后批准；也可粘贴完整分享口令直接加入。完整口令含分享令牌和证书指纹，请私下传递。

macOS 上有两个系统层面的坎：

1. **本地网络权限（macOS 15+）**。首次发布/浏览发现时系统会询问"允许连接本地网络设备"；拒绝后分享与发现都不工作，需要去 **系统设置 → 隐私与安全性 → 本地网络** 重新打开。包内已声明 `NSLocalNetworkUsageDescription` 与 `NSBonjourServices = _connecthub._tcp`，系统据此弹窗。
2. **防火墙入站**。**系统设置 → 网络 → 防火墙** 若开启，需要允许 Connect Hub 接受传入连接；程序不会自动修改防火墙。

自动发现要 5353/UDP 双向可达且双方同网段。暂停共享保留已配对设备，当前邀请码失效。关闭共享会删除分享身份，并使已发口令和所有设备授权失效。保持共享开启时，重启应用或重登 VPN 仍可使用原口令。

---

## 6. 常见问题

**Q1：点「系统代理」每次都弹管理员密码？**
正常。托管系统代理需要授权，且 macOS 版故意不做"启动后自动恢复"。不在用代理时切回「不使用」即可。

**Q2：「全局 TUN」选项看不到？**
请检查是否已配置 aTrust 接入点。实际启动还需在线的 aTrust 会话及另行部署的 `zju-connect-multitun`。EasyConnect 可使用「系统代理」或「不使用」。

**Q3：同事连不上我的分享？**
按顺序查：系统防火墙是否放行、本地网络权限是否被拒、口令里的端口是否仍在监听（`lsof -nP -iTCP:<端口> -sTCP:LISTEN`）、双方是否在同一网段、发现所需的 5353/UDP 是否可达。
看到「分享主机拒绝了连接」时，先确认主机应用仍在运行、共享开启且端口一致。看到「分享会话已过期」时，请先向主机确认共享或设备授权状态，再重新连接。

**Q4：怎么彻底卸载？**

```bash
rm -rf "/Applications/Connect Hub.app"
sudo rm -f /etc/sudoers.d/atrust-hub          # 只在装过「全局 TUN」时需要
rm -rf "$HOME/Library/Application Support/connect-hub"   # 配置与日志
```

**Q5：日志在哪？**
应用日志与 stderr 落在 `<配置目录>`（`os.UserConfigDir()` → `~/Library/Application Support/connect-hub`）下的 `app.log`、`stderr.log`。启动"没反应"时先看这两个文件，而不是终端输出。

---

## 7. 相关文档

- 桌面三平台能力矩阵：[docs/README.md](README.md)
- 开发与打包（含 `scripts/package-mac.sh`）：[DEVELOPMENT.md](DEVELOPMENT.md)
- 接管方式与 DNS 归属：[design/networking.md](design/networking.md)
- 局域网分享协议与边界：[design/lan-relay-sharing-implementation-2026-11-24.md](design/lan-relay-sharing-implementation-2026-11-24.md)
- 未验证项清单：[roadmap.md](roadmap.md)
