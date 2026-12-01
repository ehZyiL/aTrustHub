# Connect Hub · Linux 用户快速入门手册

欢迎使用 **Connect Hub**！本手册介绍 Linux 平台下的解压部署、桌面环境集成、特权辅助服务配置以及网络接管模式的使用方法。

---

## 1. 运行环境与依赖要求

Connect Hub 支持主流 x86_64 Linux 发行版（如 Ubuntu 22.04+、Fedora 38+、Debian 12+、Arch Linux 等）。

### 1.1 系统托盘依赖（推荐安装）
客户端退出窗口时默认隐藏到系统托盘并在后台保持连接。托盘功能基于 `libayatana-appindicator3`：

- **Fedora / RHEL**：
  ```bash
  sudo dnf install libayatana-appindicator-gtk3
  ```
- **Ubuntu / Debian**：
  ```bash
  sudo apt install libayatana-appindicator3-1
  ```
- **Arch Linux**：
  ```bash
  sudo pacman -S libayatana-appindicator
  ```

> [!TIP]
> **GNOME 桌面环境特别说明**：GNOME 默认不显示第三方托盘图标。建议在应用商店或通过包管理器安装并启用 **AppIndicator and KStatusNotifierItem Support** 扩展。若系统未安装托盘支持，程序在关闭窗口时会自动安全退出，杜绝隐式后台残留。

---

## 2. 解压与桌面启动

### 2.1 解压便携包
将下载的发布包解压至当前用户的本地目录（例如 `~/apps/connect-hub`）：

```bash
tar -zxvf connect-hub-linux-amd64.tar.gz
cd connect-hub-linux-amd64
```

包内目录结构如下：
```text
connect-hub-linux-amd64/
├── connect-hub                # 主程序（普通权限运行）
├── start.sh                   # 启动包装脚本（支持单实例唤醒）
├── install-desktop-entry.sh   # 桌面图标与菜单注册脚本
├── core/
│   ├── connect-hub-worker     # VPN 协议引擎 (IPC v7)
│   ├── connect-hub-capture    # 提权助手 (IPC v11；安装后位于 /usr/local/libexec/)
│   └── connect-hub-relay      # 局域网分享/导入/DNS-SD 边车 (relay-process-v2)
├── connect-hub-capture@.service / connect-hub-capture@.socket   # 服务与按需启动的套接字单元
├── install-capture-helper.sh / uninstall-capture-helper.sh
├── test-worker.sh             # 打包时自检 Worker 的脚本，可手动复跑
├── share/icons/hicolor/       # 各尺寸高清应用图标
├── resources/                 # 运行时静态资源
├── LICENSES/                  # 开源协议清单
├── COMPONENTS.txt / SHA256SUMS / build-manifest.json
└── README.md                  # 本手册
```

三个 `core/` 组件都是**按需启动**的：Hub 需要时才拉起，空闲后自行退出（抓包助手安装后由
`connect-hub-capture@<uid>.service` 常驻管理）。它们必须与本包的主程序配套使用，混用旧版本会被协议号拒绝。

### 2.2 安装桌面图标（无需 root 权限）
运行随包附带的安装脚本，将图标与 `.desktop` 启动器写入用户私有目录（`~/.local/share/applications/`）：

```bash
./install-desktop-entry.sh
```

安装完成后，即可在系统的“应用程序菜单”或“活动视图”中通过应用图标搜索并启动 **Connect Hub**。如需从菜单注销，执行 `./install-desktop-entry.sh --remove` 即可。

### 2.3 终端直接启动
在终端执行：
```bash
./start.sh
```
> **单实例唤醒支持**：若程序已在后台运行但主窗口被隐藏，再次执行 `./start.sh` 会自动唤起并置顶已有窗口，避免重复启动。

更换版本时请先从托盘正常退出旧实例，再打开新包；否则启动请求会交给旧程序。
若一直没有窗口，先查看 `~/.config/connect-hub/stderr.log`（自定义数据目录则看该目录）。
旧版遇到失效的 GVFS 元数据服务时，GTK 图标加载会连续等待约 100 秒；本次修复在窗口初始化期间
默认使用 GIO 本地文件后端，随后恢复环境，避免影响外部浏览器。显式设置的 `GIO_USE_VFS` 仍会保留。
实现见 `internal/desktop/runtime_environment.go`；开发验收方法见仓库 `docs/DEVELOPMENT.md` §9.5。

---

## 3. 辅助服务与特权安装

Connect Hub 遵循**最小权限原则**：
- **主界面与基础代理**：全程以**当前登录用户权限**运行。
- **本机软件接管 / 系统 TUN 模式**：需要操作 Linux 底层网络接口（TUN 设备、`ip rule` / `ip route` 路由表及 cgroup 流量标记）。

### 安装 / 更新辅助服务
1. 打开 Connect Hub 主界面，进入 **「本机软件」** 或开启 **「全系统 TUN 模式」**。
2. 界面会提示「辅助服务未安装」或「检测到新版本辅助服务（需要协议 v11）」。
3. 点击 **「安装 / 更新辅助服务」**，系统将弹出 PolicyKit 认证对话框，输入管理员密码完成配置。
4. 安装后由 `connect-hub-capture@<uid>.socket` 持有生命周期：开机只启动这个监听单元，**没有常驻的 root 进程**；主程序第一次连接时 systemd 才拉起 `connect-hub-capture@<uid>.service`（二进制在 `/usr/local/libexec/connect-hub-capture`），主程序停止使用约 25 秒后助手自行退出，网络规则由 `ExecStopPost` 调用 `--recover` 回收。
   - 空闲窗口可用 `CONNECT_HUB_CAPTURE_IDLE_EXIT`（systemd `Environment=` 或环境变量，Go duration 语法）调整；设为 `0` 或留空表示不自动退出，非法值同样按关闭处理。
   - 前台手动运行 `sudo /usr/local/libexec/connect-hub-capture --uid=<uid>` 时会一直驻留，直到收到 SIGINT/SIGTERM。

> 没有认证窗口的终端环境（或 PolicyKit 不可用）时，在解压目录手动执行：
> `sudo ./install-capture-helper.sh`；要彻底移除则 `sudo ./uninstall-capture-helper.sh`。重装包后用 `systemctl status connect-hub-capture@$(id -u).socket` 确认监听单元状态；`systemctl status connect-hub-capture@$(id -u).service` 在空闲时显示 `inactive (dead)` 是正常的。

---

## 4. 接入点管理与认证

常用网关可在卡片上点击「置顶」，支持多个接入点。置顶点即使离线仍显示在常用入口，点击「连接」即可开始登录；
「取消置顶」只改变展示。资料保存失败会显示重试入口，原有连接操作仍可使用。新增体验目前已通过视图测试，实机待验。

首页「常用网站」将收藏与最近网站一起展示，最多 8 项，不提供筛选；「查看全部内网服务」进入网站管理与网关服务。

日志统一在「设置 → 日志」，主导航不再单列访问日志。选择「访问」可按成功/失败筛选并查看路由详情；「TUN／接管」显示启动、恢复、清理及旧助手诊断。「全部」按时间混合展示，「运行」查看登录、浏览器等运行消息。每页最多 60 条，可翻页；复制/清空涵盖筛选后的所有缓存页。窗口显示本次运行的缓存（最多 600 条），清空不删除 `app.log` 等文件；历史文件从设置的「关于 → 打开数据目录」查找。
同一网址的不同保存记录各自显示并独立打开、收藏或编辑。点击行右侧下拉箭头打开管理菜单：已保存网站提供收藏／取消收藏、编辑与删除，删除需确认；最近访问的网站可收藏或编辑保存。打开方式过长时可滚动选择。
「内网服务」只保留「收藏与最近使用」「网关发布」两个内容区，共用搜索框与「全部／收藏／最近／已启用」筛选。收藏、最近仅显示对应网站；已启用保留个人网站，只过滤停用的发布服务。网关服务直接按接入点分组，保留单项及整组启停、详情和 TCP 检查；网站、服务各按 32 条分页。搜索不发起连接或检查。
首次使用会从原浏览器项目提取合法网址，保留项目本身。打开时可选原项目或普通代理浏览器；项目地址变化后需核对或重新关联。
最近记录只表示浏览器成功启动，清空最近不会删除收藏；取消收藏仍保留网站，删除网站也不会删除本机项目。

Connect Hub 支持同时登录多个不同单位的网关，代码层面支持深信服 **aTrust** 与 **EasyConnect** 两种网关协议（*注：aTrust 继承自上游代码，本分支 Fork 以后未做实机测试与验证，当前实测完全基于 EasyConnect*）：

1. **添加接入点**：点击左侧导航栏的 **「添加接入点」**，输入网关地址及协议类型。
2. **认证方式**：
   - **账号密码**：支持附加登录域与 TOTP 动态口令。
   - **短信 / 图形验证码**：遇挑战认证时自动弹窗提示。
   - **企业微信扫码**：原生弹窗显示二维码，支持移动端扫码与桌面端快捷确认。
   - **单点登录 (SSO / CAS)**：由独立的沙盒 Chromium 浏览器完成认证并自动回传会话。
3. **网关证书安全提示**：若服务器自签证书或域名不匹配，可通过错误提示中的 **「查看网关证书」** 进行指纹核验并手动确信。

---

## 5. Linux 接管模式说明（支持「不使用」与「应用接管」）

受限于 Linux 桌面环境多样性与权限模型，Connect Hub 在 Linux 平台**不提供系统代理托管功能**（`supportsSystemProxy() = false`，下拉菜单中不展示「系统代理」选项）。

顶栏接管胶囊下拉菜单（以及「设置」→「网络与接管」）提供两种接入模式：

| 模式 | 运行机制 | 适用场景与配置方法 |
| :--- | :--- | :--- |
| **「不使用」** | 纯本地 SOCKS5/HTTP 端口监听，程序完全不触碰系统网络栈与路由表 | 适合习惯手动配置代理的用户。终端工具（curl/Git）、数据库客户端（DBeaver/Navicat）或浏览器代理扩展（如 SwitchyOmega），手动将代理填为 `127.0.0.1:<统一入口或独立接入点端口>` 即可。 |
| **「应用接管」** | 借助特权助手、Linux 原生 TUN 网卡与策略路由，实现内网私有网段与域名 DNS 的透明路由，并支持按软件 cgroup 进行精准流量标记管控 | 绝大多数内网办公推荐模式。无需为软件单独配置代理，整机可透明访问内网域名与 IP；也可在「本机软件」中添加并启动特定工具进行单独隔离管控。 |

> [!NOTE] 提示
> 如果你在 Linux 下需要类似全局代理的效果，推荐直接开启 **「应用接管」**（内网流量走网关，公网流量保持本地直连）；若只想让个别工具走代理，请选择 **「不使用」** 并手动配置该工具的代理设置。

---

## 6. 内存修剪与退出保护

- **自动工作集修剪（Working Set Trim）**：当客户端退至托盘或最小化超过 30 秒且没有活跃网络传输时，系统会自动执行内存修剪，释放闲置堆内存至操作系统，空闲常驻内存降至极低水平。
- **干净退出保证**：在托盘菜单点击 **「退出」** 时，程序会自动停止所有活动隧道、注销虚拟网卡、清除临时路由与规则，恢复系统原状。

---

## 7. 局域网分享与自动发现（可选）

在某个接入点上开启「局域网分享」后，本机会把**该接入点已授权的资源**转发给同网段同事；
公网流量仍走同事自己的网络。加入需要**分享口令**（内含 256 位分享令牌与证书指纹），
广播/发现里的信息不构成授权。分享由随包的 `core/connect-hub-relay` 承担，Hub 按需拉起、空闲后自行退出。

Linux 上的三点差异：

1. **程序不会改防火墙**（firewalld / ufw / nftables 各不相同）。同事连不上时，只放行
   **当前分享端口** 并限定来源网段；端口以面板显示为准，用 `ss -ltnp | grep <端口>` 确认监听。
2. **自动发现需要 5353/UDP 双向可达**（查询出站、应答入站），且双方在同一网段。
   发现是可选的：不开启也能靠口令加入。
3. **关闭共享会删除分享身份与口令**，下次开启是全新口令；单纯重启应用或重登 VPN
   不会改变已发出的口令。

同事端的报错含义：`分享主机拒绝了连接：共享可能已关闭，或宿主已退出` 是监听不在了；
`连接分享主机超时` 基本是被拦（防火墙或网段不通）；`resource_denied` 是目标不在这条分享
的授权范围内（公网地址就该本机直连）。
