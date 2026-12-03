# 桌面端使用手册逐项审查

审查日期为 2026 年 12 月 2 日，12 月 3 日补测局域网分享与接入点掉线。以 Hub `f6829f0`、内核 `ad9e76b` 为基线。范围覆盖 Windows、Linux、macOS 三份快速入门手册及它们引用的桌面功能。 [Windows 手册](../WINDOWS-QUICKSTART.md) · [Linux 手册](../LINUX-QUICKSTART.md) · [macOS 手册](../MACOS-QUICKSTART.md)

## 发现与处理

- **Linux 单点登录找不到浏览器。** 原实现只在 Windows 和 macOS 查找登录浏览器。Linux 即使能用同一个 Chromium 打开代理网站，保存 aTrust 单点登录接入点后也拿不到浏览器回调。新增用例在修复前连续失败 3 次，复用现有查找逻辑后连续通过 3 次。 [浏览器查找](../../internal/desktop/browserlogin.go) · [回归用例](../../internal/desktop/browser_login_linux_test.go)
- **快速完成单点登录时，回跳可能超时。** 真实 Chrome 访问本地模拟网关，连续 3 次在回跳时出现 `打开认证地址失败` 和 `context deadline exceeded`。应用现在先打开空白页并装好回跳监听，再访问登录页。暂停请求交给后台处理，让读取线程可以接收浏览器回复。复测 5 次均取得预期回跳地址，登录地址只访问一次，回跳未被浏览器提前送到模拟网关。真实 aTrust 网关取票和业务访问待验。 [浏览器登录](../../internal/desktop/browserlogin.go) · [浏览器通信](../../internal/cdp/cdp.go)
- **真实浏览器测试偶发清理失败。** 修复浏览器识别后，3 次启动都连接上调试端口，其中 2 次强制结束主进程后临时配置仍有文件写入，导致测试清理报 `directory not empty`。探针改用应用正常关闭浏览器的流程后连续通过 5 次。 [真实浏览器探针](../../internal/desktop/browser_login_test.go)
- **保存接入点后，旧任务可能在手动断开后发起重连。** 内网服务回归 150 次中有 8 次发现网关意外上线，导致「去登录接入点」消失。通过控制旧会话的关闭时序，连续 3 次复现手动断开后又开始连接。现按接入点实例与会话代次核对待重连请求。新接入点从明确的离线状态开始，编辑离线点不发起连接。 [会话管理](../../internal/vpn/manager.go) · [重连时序回归](../../internal/vpn/manager_test.go)
- **Linux 桌面快捷方式安装漏装图标。** 包内有七种尺寸的 `connect-hub.png`，安装器用旧文件名查找，实际安装只写入启动器。安装器现读取包内新文件名并沿用已安装的启动器与图标 ID，菜单显示「Connect Hub」。 [安装器](../../packaging/linux/install-desktop-entry.sh) · [发行包回归](../../scripts/test-linux-desktop-entry.sh)
- **手册中有找不到入口的操作。** Linux 应从「本机软件」安装助手，接管菜单提供「不使用」和「应用接管」。macOS 配置 aTrust 后可以显示旧「全局 TUN」，真正启动还需要独立助手。Windows 的 `test-capture.ps1` 随测试包提供。三份手册已同步协议对应的认证入口、分享配对与暂停行为。 [Linux 助手](../../internal/desktop/helper_setup_linux.go) · [接管菜单](../../internal/desktop/capture_mode.go) · [旧 TUN 启动](../../internal/desktop/globaltun.go) · [Windows 打包](../../scripts/package-windows.sh) · [分享配对](../../internal/desktop/pairing_view.go)
- **导入分享节点失败时，桌面端丢失了边车里的原因。** 0.2.2 在 2026 年 12 月 2 日 21:07:31（UTC+8）记录的 `登录失败：exit status 1` 对应 `lan_relay` 节点。修复前，连接已关闭的端口可在真实边车上复现同一条退出码。Hub 丢弃边车的标准错误，并可能在读完最后一条会话事件前关闭输出管道。现在 Hub 读完事件再回收边车，口令加入与配对节点均能显示主机拒绝连接的提示。主机撤销会话时会保留不可自动重连的错误类别，远端原始错误文案不会作为提示返回。原分享主机当时的失败原因仍待确认。 [边车错误回传](../../internal/relay/process/import_child.go) · [会话事件读取](../../internal/relay/process/import_session.go) · [真实边车回归](../../internal/relay/process/process_test.go)
- **连接失败可能返回无法使用的会话。** 双端隔离测试发现，连接已停止的分享时，边车连接器返回的会话接口包装了空指针，调用方若尝试关闭会话就会崩溃。现已修复，失败时会话和错误分别返回 `nil` 和具体原因。桌面会话管理器原本会先检查错误，崩溃复现发生在测试调用方；先前用户的偶发报错仍按日志判断。 [连接器](../../internal/relay/process/import_session.go) · [失败回归](../../internal/relay/process/process_test.go)
- **旧日志还记录了未保存密码、两次取消认证，以及 GTK 和 GVFS 告警。** 未保存密码与取消认证的提示符合当前行为。隔离配置下，简单模式与完整模式均在 1 秒内显示窗口并正常退出。 [连接错误处理](../../internal/vpn/manager.go) · [Linux 原生启动探针](../../scripts/test-linux-startup.py)

## 按手册核对

| 手册条目 | 本轮证据 | 仍待验证 |
|---|---|---|
| Win §1–2、Linux §1–2、Mac §1–2 安装、架构、启动 | Linux/amd64 配套开发构建、简单与完整模式原生开关窗通过。Linux 开发包覆盖 worker 握手和桌面快捷方式的安装与卸载。Windows/amd64、macOS/arm64 和 amd64 开发构建通过。 [构建门禁](../../scripts/buildtool/main.go) · [原生启动探针](../../scripts/test-linux-startup.py) | Windows 安装与便携包实际启动、macOS DMG 与 tar.gz 安装、声明的最低系统版本、Linux 各桌面托盘扩展 |
| Linux §3 助手安装、更新与卸载 | 隔离 chroot 运行真实脚本，通过 socket 激活、升级、恢复失败保留旧版本、多用户保护与卸载用例。 [助手安装探针](../../scripts/test-helper-setup-linux.sh) | 实机 PolicyKit 交互及宿主 systemd 更新 |
| Win §3、Linux §4、Mac §4 接入点增改、置顶与离线入口 | 编辑保存、非法字段、保留密码、独立端口冲突、离线置顶持久化测试通过。已验证离线编辑保持离线，手动断开能取消旧重连。 [编辑](../../internal/desktop/view_test.go) · [置顶](../../internal/desktop/library_view_test.go) · [重连时序](../../internal/vpn/manager_test.go) | 拖动、键盘与屏幕缩放组合在三平台上的实机操作 |
| Win §3、Linux §4、Mac §4 密码、验证码与证书 | 登录与挑战弹窗测试覆盖提交、取消和超时。证书测试覆盖确认、撤销、端点变化及写入失败回滚。真实 worker 黑盒测试覆盖协议版本与配置拒绝。 [认证弹窗](../../internal/desktop/authentication_test.go) · [证书](../../internal/desktop/certificate_test.go) · [worker](../../tests/e2e/worker_protocol_test.go) | 真实网关的不同验证码、证书替换、系统钥匙串权限与密码持久化 |
| Win §3、Linux §4、Mac §4 企业微信与 SSO | 企业微信本地桥、回调解析和 SSO 配置测试通过。Linux 上真实 Chrome 完成启动、模拟网关回跳和关闭。 [企业微信](../../internal/desktop/wecom_bridge_test.go) · [登录](../../internal/desktop/login_test.go) · [真实 Chrome 回跳](../../internal/desktop/browser_login_linux_test.go) | 真实企业微信扫码、桌面端确认、aTrust CAS／IDaaS 跳转取票 |
| Win §4.1、Linux §5、Mac §3 「不使用」与本地代理 | 聚合端口冲突、SOCKS5、HTTP CONNECT 和路由归属测试通过。 [统一入口](../../internal/vpn/aggregate_test.go) · [代理](../../internal/proxy/socks5_test.go) · [路由](../../internal/vpn/routing_regression_test.go) | 跨平台用真实业务软件访问网关资源 |
| Win §4.2、Mac §3、§6 Q1 系统代理、切换与恢复 | 接管前置检查、切换失败保留原档，以及代理归属判断有测试。macOS 实现及 Windows 专用代码已核对。 [切换](../../internal/desktop/capturechip_test.go) · [归属](../../internal/desktop/systemproxy_ownership_test.go) · [macOS 代理](../../internal/desktop/systemproxy_darwin.go) | Windows 启动恢复、第三方代理并行、macOS 管理员授权和恢复 |
| Win §4.3、§6 Q1–Q2 应用接管与本机软件 | 本机项目、接管失败回滚、恢复、Windows 状态派生有代码或测试覆盖，Windows 开发构建通过。 [本机软件](../../internal/desktop/localapps_test.go) · [接管控制器](../../internal/localapps/takeover/controller_test.go) · [Windows 界面](../../internal/desktop/resource_tun_view_test.go) | UAC 接受与拒绝、Wintun、NRPT、Job Object、睡眠唤醒、实际清理 |
| Linux §5–6 应用接管、分域 DNS 与退出 | 隔离网络命名空间实测整机资源 TUN、强制终止恢复、进程与子进程接管、私有 systemd-resolved 分域、路由失败回滚。自动恢复的重试与取消有桌面测试。 [资源 TUN 探针](../../scripts/test-system-tun-linux.sh) · [分域 DNS 探针](../../scripts/test-capture-dns-linux.sh) · [自动恢复](../../internal/desktop/auto_capture_test.go) | 宿主重登、真实网关与现有路由、防火墙、其他 VPN 并存 |
| Win §4.3 附注、Mac §3.1、§6 Q2/Q4 旧全局 TUN | 核对了 aTrust 门槛、组件搜索及默认包内容，组件路径测试通过。 [模式判断](../../internal/desktop/capture_mode.go) · [旧助手测试](../../internal/desktop/globaltun_test.go) | 手工部署旧助手后的 Windows/macOS 提权、网络恢复与卸载 |
| 三平台内网服务、常用网站、本机项目 | 测试覆盖收藏与最近、搜索和筛选、菜单重排、滚动条、分页、失效服务卡片动作、原浏览器项目关联与启动结果。 [服务操作](../../internal/desktop/services_parity_test.go) · [小窗滚动](../../internal/desktop/services_scroll_test.go) · [浏览器与历史](../../internal/desktop/library_actions_test.go) | 原生窗口逐项点击、定制浏览器、内网资源详情与真实 TCP 检查 |
| Win §5、§6 Q5、Linux §7、Mac §5、§6 Q3 局域网分享 | 两个隔离的 Linux 网络命名空间使用真实边车。mDNS 发现、v2 邀请码配对、通过模拟 VPN 资源收发 TCP、撤下公告并拒绝连接、重新广播并用原授权连回、撤销设备后拒绝再次登录，连续通过 20 轮，启用竞态检测再通过 3 轮。桌面同机测试通过生产连接器完成 v1 口令导入，分享暂停后能看到拒绝连接的原因，竞态检测通过 10 轮。 [双端探针](../../scripts/test-lan-share-linux.sh) · [桌面导入](../../internal/desktop/lan_discovery_test.go) · [真实边车](../../internal/relay/process/process_test.go) | 两台物理设备间的 mDNS、Windows 专用网络和防火墙、macOS 本地网络权限、真实 VPN 分享资源 |
| Win §6 Q3–Q4、Linux §6、Mac §6 Q4/Q5 托盘、修剪、日志和诊断 | 关闭策略、最小化门控、修剪触发、日志分类分页与复制、清理任务的运行中保护有测试。核对 Windows 测试包脚本和 macOS 日志路径。 [关闭](../../internal/desktop/quitclose_test.go) · [修剪](../../internal/desktop/minimize_test.go) · [日志](../../internal/desktop/logs_unified_test.go) · [清理](../../internal/desktop/cleanup_test.go) | Windows 自测包与实际卸载，托盘恢复和资源占用实测，macOS 卸载 |
| 设置与更新 | 即时保存、非法值保留草稿、更新版本与清单解析有回归。 [设置](../../internal/desktop/settingslive_test.go) · [更新](../../internal/desktop/update_test.go) | 原生页面的设置组合操作、真实更新源不可用时的表现 |

## 接入点连接与掉线

旧版本的掉线定时任务会在新一次登录失败后再次发起登录。现在重试只对发起它的接入点实例和会话代次生效。退出旧全局 TUN 也曾出现没有会话却显示在线的情况，现在先清理交还的连接，再登录并建立独立隧道。 [管理器回归](../../internal/vpn/manager_test.go)

| 场景 | 简单与完整模式的页面表现 | 验证 |
|---|---|---|
| 开始登录与手动断开 | 「登录中」可以取消。在线可断开，取消或断开后回到「未登录」 | 管理器驱动两种首页，点击操作并断言状态。 [页面回归](../../internal/desktop/launcherpolish_test.go) |
| 会话检测超时或收到无效回复 | 超时保留「在线」，显示「暂时无法确认会话」及原因。连续两次明确无效才结束会话 | 注入超时，确认它会打断无效回复的计数。两种首页验证超时提示。 [会话回归](../../internal/vpn/manager_test.go) · [页面回归](../../internal/desktop/launcherpolish_test.go) |
| 保活探测发现网络故障或业务目标拒绝 | 单个目标返回 SOCKS5 不可达时保持在线并提示连接异常。本机到代理的拨号错误计入隧道失败，满足连续失败和空闲条件且允许自动重连时进入隧道失效状态 | 注入 SOCKS5 响应和本机拨号错误，确认目标错误不会计入连续隧道失败。 [保活回归](../../internal/vpn/keepalive_test.go) |
| 会话意外结束 | 显示断开原因。允许重试时显示「等待重连」，可「立即重连」或「取消重连」。取消后回到「未登录」。关闭自动重连后保留失败原因和登录入口 | 注入会话结束事件，用虚拟时钟验证取消、关闭开关、网络恢复后成功和失败后的手动登录入口。单次断开触发的自动登录如果失败，页面保留失败原因。 [管理器回归](../../internal/vpn/manager_test.go) · [页面回归](../../internal/desktop/launcherpolish_test.go) |
| 退出旧全局 TUN | 接入点重新登录，成功建立自己的会话后显示「在线」 | 管理器模拟 TUN 归还。旧助手仍待在实际 Windows 或 macOS 设备上验证。 [交接回归](../../internal/vpn/manager_test.go) |

掉线补测使用受控的会话结束、检测结果和拨号错误。真实网关断开、物理 Wi-Fi 切换和睡眠唤醒的页面与恢复时序仍待实机验证。

## 本轮验证边界

- Go 主模块与内核模块全量测试、桌面与共享核心竞态检查、`go build`、`go vet`、格式和协议生成检查均通过。真实边车的拒绝连接、远端错误脱敏、会话撤销用例各重复 12 次均通过。 [开发验证命令](../DEVELOPMENT.md) · [边车回归用例](../../internal/relay/process/process_test.go)
- 包含上述修复的 Linux/amd64 开发构建在简单模式与完整模式均于 0.21 秒显示原生窗口，正常关窗后返回 0。Windows/amd64 与 macOS/amd64、arm64 开发构建均通过。原生安装和权限交互仍需相应系统。 [Linux 原生启动探针](../../scripts/test-linux-startup.py)
- 后续遇到偶发报错，可用报错时刻、平台、触发动作和脱敏后的「运行」或「TUN／接管」日志定位。真实网关认证、UAC 等实机验收项见上表。
