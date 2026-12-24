# Connect Hub Linux 快速入门

本文介绍 Connect Hub 在 Linux 上的部署、托盘依赖、特权助手安装、网络接管与常见问题排查。Connect Hub 是独立的第三方客户端，不代表 EasyConnect、aTrust 或其他网关厂商的官方支持。

> 本文件在打包时会被复制为发行包根目录的 `README.md`，内容保持自包含。

## 1. 系统与桌面依赖

支持主流 x86_64 发行版（如 Ubuntu 22.04+、Debian 12+、Fedora 38+、Arch Linux 等），系统需具备：

- 图形桌面环境（X11 或 XWayland）及 GTK/WebKit 运行环境（MyGo 窗口依赖）。
- **托盘图标支持（可选但建议安装）**：客户端默认在关闭窗口时隐藏到托盘，托盘基于 `libayatana-appindicator3`：
  - Ubuntu / Debian：`sudo apt install libayatana-appindicator3-1`
  - Fedora / RHEL：`sudo dnf install libayatana-appindicator-gtk3`
  - Arch Linux：`sudo pacman -S libayatana-appindicator`
  - GNOME 桌面默认不显示第三方托盘图标，如需托盘可安装并启用「AppIndicator and KStatusNotifierItem Support」扩展。检测不到托盘时，关闭窗口的行为按当前设置执行。
- **单点登录（可选）**：aTrust 的 SSO / CAS / IDaaS 浏览器认证需要系统 `PATH` 中能找到 Chrome、Chromium、Edge 或 Brave。

## 2. 解压与启动

下载或自行构建后，把 `.tar.gz` 完整解压到本地目录（如 `~/apps/`）：

```bash
tar -zxvf connect-hub-linux-amd64.tar.gz
cd connect-hub-linux-amd64
```

包内主要文件：

```text
connect-hub-linux-amd64/
├── connect-hub                  # 主程序（以当前用户运行）
├── start.sh                     # 启动包装脚本（带单实例唤醒）
├── install-desktop-entry.sh     # 注册桌面菜单图标脚本
├── core/
│   ├── connect-hub-worker       # EasyConnect 引擎（Worker IPC v8）
│   ├── connect-hub-capture      # 提权网络助手（助手协议 v11）
│   └── connect-hub-relay        # 分享 / 导入 / DNS-SD 边车（relay-process-v3）
├── connect-hub-capture@.service / connect-hub-capture@.socket  # systemd 按需激活单元
├── install-capture-helper.sh / uninstall-capture-helper.sh     # 助手安装/卸载脚本
├── LICENSES/                    # 开源许可证文本
├── COMPONENTS.txt / SHA256SUMS / build-manifest.json           # 组件与校验清单
└── README.md                    # 本手册
```

- **启动**：双击桌面图标，或在目录下运行 `./start.sh`。若程序已在后台运行，再次运行 `./start.sh` 会唤醒已有窗口而不是启动第二个实例。
- **安装菜单图标**：运行 `./install-desktop-entry.sh`，会把 `.desktop` 和图标写入用户私有目录 `~/.local/share/applications/`（不需要 root）；移除用 `./install-desktop-entry.sh --remove`。
- **升级前请退出旧实例**：从托盘菜单「退出」旧版本再启动新包，否则新包启动请求会被旧进程接管。

若双击后没有窗口，先看 `~/.config/connect-hub/stderr.log` 和 `app.log`（桌面版把进程输出重定向到了日志文件）。历史版本曾在 GVFS 元数据服务无响应时因 GTK 图标加载阻塞窗口，当前版本在窗口初始化期间使用 GIO 本地文件后端（若用户显式设置了 `GIO_USE_VFS` 则保留用户设置）。

### 自用包与授权助手匹配

- GitHub Releases 上的正式包以及默认 `scripts/package-linux.sh` 打出的包都是 `prod` 自用模式：不嵌入运行许可，无需发行账号登录；`scripts/build.sh -development` 的本地调试包同样不带运行许可。
- **注意**：Linux 应用接管使用系统级助手 `/usr/local/libexec/connect-hub-capture`，主程序与系统助手必须许可模式一致（都无许可，或都有许可）。如果本机以前安装过旧的授权版助手，请按 §3 用当前包重装一次「安装 / 更新辅助服务」，否则会提示许可要求不一致并停止自动重试。

## 3. 特权助手与应用接管

应用接管（资源网段 + 内网域名 DNS）需要 root 权限操作 TUN 网卡、策略路由和 cgroup 流量标记；主界面和普通代理始终以普通用户运行。

1. 在界面中进入「本机软件」或「设置 → 网络与接管」，找到「Linux 软件接管助手」。
2. 点击「安装 / 更新辅助服务」，在 PolicyKit 弹窗中输入管理员密码。
   - 若当前终端环境没有 PolicyKit 认证代理，可在解压目录手动执行 `sudo ./install-capture-helper.sh`；彻底移除用 `sudo ./uninstall-capture-helper.sh`。
3. 助手生命周期由 `connect-hub-capture@<uid>.socket` 管理：
   - 开机/启用时只运行 socket 监听单元，**不常驻 root 进程**；主程序首次连接时由 systemd 拉起 `/usr/local/libexec/connect-hub-capture`。
   - 停止使用约 25 秒后助手自行退出，退出时由 `ExecStopPost` 调用 `--recover` 回收网络规则。因此查看 `systemctl status connect-hub-capture@$(id -u).service` 看到 `inactive (dead)` 在空闲时属于正常状态。
   - 空闲超时可由环境变量 `CONNECT_HUB_CAPTURE_IDLE_EXIT`（Go duration 格式，如 `30s`）调整；设为 `0`、留空或非法值会关闭自动退出。
   - 卸载或异常强杀助手后，如需手动回收网络规则，可执行 `sudo /usr/local/libexec/connect-hub-capture --uid=$(id -u) --recover`。

## 4. 接管模式说明

Linux 不提供「系统代理」托管（系统内没有统一、可靠的免提权系统代理接口），提供两档互斥模式：

| 模式 | 工作机制 | 适用场景 |
|---|---|---|
| **不使用** | 仅监听本机 SOCKS5/HTTP 端口：每个接入点独立端口，另有统一入口（默认 `127.0.0.1:1080`） | 给终端工具、数据库客户端、浏览器代理插件手动填 `127.0.0.1:端口` |
| **应用接管** | 原生 TUN + `ip rule`/`ip route` 策略路由（经专用 systemd-resolved 分域 DNS 与 `ip rule` 配置，不改 `/etc/resolv.conf`）+ cgroup 流量标记 | 内网 IP 与私有域名透明访问，或对「本机软件」中的特定程序做进程级分流 |

其他说明：
- 应用接管只注入内网资源网段，不接管默认路由 `0.0.0.0/0`。
- 开启「启动后自动恢复应用接管」后，由 systemd socket 在后台按需拉起助手，无需每次手动输密码（Linux 特有；前提是助手已安装）。
- 多个网关声明同一目标时，优先采用在线且加入统一入口的网关当前声明；冲突时可在策略设置中指定网关。

## 5. 接入点、内网服务与日志

### 5.1 接入点与认证

支持同时添加并连接多个网关（EasyConnect 与 aTrust；aTrust 协议来自上游，尚未在本分支做完整实机回归，当前实测以 EasyConnect 为主）：

- 添加与编辑：在左侧点击「添加接入点」，填写名称、协议与服务器地址（如 `vpn.example.com:443`）。编辑离线接入点后保持离线；在线接入点修改连接参数会触发重连，期间手动断开可取消重连。
- 置顶：接入点卡片支持多个「置顶」，离线仍保留快捷连接入口。置顶保存在数据目录的 `user-library.json`。
- 认证：EasyConnect 用账号密码登录，按网关要求处理图形验证码（可点击图片刷新）、短信或动态口令；aTrust 支持密码/TOTP、企业微信扫码确认或基于本地 Chromium 系浏览器的 SSO / CAS / IDaaS。
- 证书异常：EasyConnect 网关证书异常时，点「查看网关证书」读取 SHA-256 指纹，经可信渠道核实后再手动信任。
- 重连与恢复：会话检测超时保留「在线」并提示暂时无法确认；意外断开后卡片显示原因，启用自动重连时按退避策略重试，可立即重连或取消。

### 5.2 内网服务与常用网站

- 「内网服务」分为「收藏与最近使用」「网关发布」两个区，共用搜索框和「全部 / 收藏 / 最近 / 已启用」筛选。网关发布的服务按接入点分组，支持单项/整组启停、详情与 TCP 检查。
- 首页「常用网站」展示收藏和最近网站（最多 8 项），完整列表在「内网服务」中管理。浏览器成功启动后才计入「最近」；收藏、取消收藏、删除网站和清空最近互不影响。原浏览器项目的网址会迁入收藏，原项目仍保留为可选启动方式。

### 5.3 日志

入口在「设置 → 日志」，按全部、访问、运行、TUN／接管分类查看。窗口只保留本次运行的内存缓存（最多 600 条，分页显示），清空只清缓存，不删除 `~/.config/connect-hub/app.log`。

## 6. 局域网分享与自动发现

开启某接入点的「局域网分享」后，本机会把该接入点授权范围内的 TCP 资源转发给同网段设备，公网流量仍走接收端本地网络。**启用前请确认组织规则允许此类转发。** 只有显式以 `licensed` 模式打包的授权包才要求分享双方完成发行许可握手；默认的 prod 自用包与开发构建不使用发行许可门槛。

- 同事可在发现列表中找到主机后使用 8 位限时邀请码配对（支持逐台设备撤销），或粘贴完整分享口令加入。完整口令含令牌与证书指纹，请私下传递。
- **防火墙**：Linux 发行版防火墙差异较大（firewalld / ufw / nftables），程序不会自动修改防火墙。同事连不上时，请放行当前分享 TCP 端口并限制来源网段；用 `ss -ltnp | grep <端口>` 确认监听状态。
- **自动发现**：需要 5353/UDP 双向可达且双方同网段；不开自动发现也可以直接用口令加入。
- **暂停与关闭**：暂停保留已配对设备并使当前邀请码失效；关闭共享删除分享身份，使所有旧口令和设备授权失效。

## 7. 常见问题

**Q1：「关于」页的使用说明、更新和许可证？**
「使用说明」在配置了在线文档地址时优先打开在线文档，否则打开安装目录旁的 `README.md`；「查看许可证」打开随包 `LICENSE` 或 `LICENSES/` 目录。默认 prod 自用包与开发构建检查 GitHub Releases 更新；显式 `licensed` 模式嵌入发行配置的构建查询发行服务签名清单，下载校验安装包后由用户解压覆盖（升级后若系统助手也更新了，需重跑一次 `install-capture-helper.sh`）。

**Q2：退出后还有网络残留？**
正常退出会按顺序停止接管并清理策略路由与 DNS 规则。若进程被强杀，Linux 助手在断开或空闲超时后自行退出并通过 `ExecStopPost` 执行 `--recover` 回收；若系统服务未被正确管理，可手动执行 `sudo systemctl stop 'connect-hub-capture@<uid>.service'` 或 `sudo /usr/local/libexec/connect-hub-capture --uid=$(id -u) --recover`。

**Q3：提示 `build: Go must be ...` 或组件版本不匹配？**
前者是编译器版本与 `packaging/build-inputs.json` 不一致（需使用官方锁定 Go 版本）；后者说明 `core/` 组件与主程序不是同一次构建，请换用完整构建或完整解压新包。

**Q4：想要后台常驻连接怎么做？**
程序设计为托盘后台运行，而不是无界面守护进程。保持主程序在托盘中运行即可维持会话；Linux 提权助手在连接期间由主程序保活，空闲退出不影响桌面使用。
