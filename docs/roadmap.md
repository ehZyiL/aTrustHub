# 未完成事项（Roadmap）

本文列出当前代码中**仍未实现**或**尚未完成实机验证**的事项，欢迎社区认领。已完成的历史修复不再列在本文件中，变更历史见 [releases/](releases/)。

事项分为两类：
- **A 类：代码可判定**——不需要特定网关账号或硬件就能确认问题、编写代码或单元测试；
- **B 类：需要实机 / 环境验证**——需要真实网关、特定操作系统宿主或外设环境才能验收。

## A 类：代码可判定（可独立开发）

### A1. aTrust 协议栈安全与进程内隔离

- **证书验证与指纹**：`third_party/zju-connect/client/atrust/tls.go:28` 与 `auth/auth.go:130` 仍硬编码 `InsecureSkipVerify: true`；`CertificateSHA256` 指纹核验只在 EasyConnect 路径生效，aTrust 接入点填写指纹不会被强制执行（UI 也只为 EasyConnect 提供指纹输入）。改进方向是收紧默认 TLS 校验并支持 aTrust 指纹钉扎，但这需要有 aTrust 网关的环境做回归测试（见 B3）。
- **进程内栈隔离**：aTrust 协议栈直接在 GUI 进程内运行（`internal/vpn/zju.go`），与 EasyConnect 走独立 Worker 进程不同。这导致证书加固只覆盖 Worker 侧、栈内 panic 需要依赖 `recover()` 保护 UI、部分能力（`CheckAlive` / `ClientData`）两侧实现不一致（见 [design/architecture.md](design/architecture.md) §1）。

### A2. 多套 TUN 实现并存收敛

当前存在三条独立的接管链路（见 [design/networking.md](design/networking.md) §2）：

| 实现 | 服务对象 | 平台 |
|---|---|---|
| `zju-connect-multitun`（`globaltun.go`） | 历史「全局 TUN」，仅 aTrust | Windows / macOS |
| `internal/wincapture` | 「应用接管」，多网关资源 | Windows |
| `internal/capture` | 「应用接管」，多网关资源 | Linux |

`Manager.SetTunServed` 目前只服务于旧 multitun 链路，新应用接管走 `DialCaptured`。长期方向是收敛旧全局 TUN 依赖或在边界上彻底解耦两条链路。

### A3. 局域网分享的功能补齐

协议与边界见 [design/lan-relay-sharing.md](design/lan-relay-sharing.md)。

| 项目 | 当前状态与目标 |
|---|---|
| 二维码展示与扫码导入 | 口令 URL 是唯一载荷且支持复制；二维码渲染与摄像头/图片识别尚未接入 |
| 保持身份不变的口令轮换（或一键换口令并重连已授权设备） | 当前更换口令需「关闭共享」再开启，会销毁全部旧口令与设备授权；如需平滑换口令需新增独立流程（界面中原有占位按钮保持禁用） |
| 剪贴板口令自动识别 | 配置字段与「默认关闭、未开启绝不读剪贴板」语义已就位，但剪贴板读取回调尚未接入 |
| 资源变化的精细化断流 | 目前资源 revision 变化时保守关闭该分享的全部业务流（按 `shareEpoch` 整体淘汰），未做逐目标比对；细化可减少大资源列表微小变动带来的瞬断 |
| 资源版本变化与映射池身份 | 应用接管下分享资源版本变化会改变映射池身份（`dnsmapping.Identity`），触发保护拒绝重绑定，需重连分享后重新开启接管；可在不改变安全不变量的前提下优化提示或自动恢复流程 |
| macOS / Linux 分享防火墙引导 | 目前仅给出状态与手动放行指引，没有跨发行版统一的自动放行入口 |

### A4. 端到端与跨平台测试覆盖

- `tests/e2e` 已能编译并驱动真实 Worker 完成无凭据黑盒 IPC 测试（非法配置、版本不匹配、未知消息拒绝），但多网关组合、域名授权与 DNS 故障切换的自动化场景仍需补充。
- `go test -race` 依赖 CGO/gcc；3 个 Windows 普通用户进程生命周期测试在管理员令牌下会失败，需在普通桌面令牌下运行。可在 CI 中补充普通令牌或容器化的覆盖路径（避免削弱现有断言）。
- 覆盖率未系统采集，仓库不预设覆盖率数字指标。

## B 类：需要实机或特定环境验证

### B1. Windows

| 项目 | 需要的验证环境 |
|---|---|
| 普通用户令牌运行 `test-capture.ps1`（安装/更新/混装拒绝/移除） | 非管理员桌面会话 |
| UAC 接受与拒绝、助手崩溃后的网络规则回收 | 交互桌面 + 管理员授权弹窗 |
| 双网关隔离与第三方 TUN 客户端（如 Tailscale）不同启动顺序共存 | 两个可登录网关 + 第三方虚拟网卡 |
| 睡眠 / 休眠唤醒后的隧道与路由恢复 | 支持 S3/S4 的硬件 |
| NRPT 实际命中域名规则 | 网关下发授权的内网域名资源（非纯 IP） |
| 局域网分享防火墙规则（提权接受/拒绝、中文与空格路径、崩溃恢复） | Windows 实机跨机互连，包含「公用/专用」网络类别切换 |
| 跨机 mDNS 发现与规模测试 | 双机发行包（默认防火墙配置），5353/UDP 入站未放行时的行为；10 主机 × 10 浏览端长时间并发 |

### B2. Linux

| 项目 | 需要的验证环境 |
|---|---|
| 安装 / 升级 / 卸载 v11 助手在真实 systemd 宿主上的完整流程（`scripts/test-helper-setup-linux.sh` 只覆盖隔离环境） | root 授权的发行版宿主 |
| SELinux Enforcing、firewalld 与第三方 TUN 共存 | Fedora 等启用 SELinux 的实机 |
| systemd-resolved 分域 DNS 在不同发行版上的行为 | Fedora 等宿主（隔离测试已通过，不代替各发行版 resolved 版本） |
| 多网关 UDP 端到端与域名授权资源 | 两个 L3 网关 + 已授权 UDP 服务 + 内网域名资源 |

### B3. 协议与平台边界

| 项目 | 现状与验证需求 |
|---|---|
| aTrust 实机回归 | 本分支尚未对 aTrust 网关做完整实机回归；需要 aTrust 测试账号验证密码/TOTP/企业微信/SSO 认证、TCP 隧道、资源下发与历史「全局 TUN」 |
| aTrust 指纹核验改进后的回归 | 完成 A1 后需对自签名/异常 SAN 的 aTrust 网关做实机测试 |
| 内网 IPv6 / IPv6-only 网络 | 代码当前明确拒绝内网 IPv6 租约与 IPv6 捕获，需网关支持 IPv6 后才可立项 |

### B4. Android

详细边界与构建说明见 [../android/README.md](../android/README.md)。

| 项目 | 状态与判定方式 |
|---|---|
| Always-on VPN 与系统锁定模式（Lockdown） | 未实现：`vpn/HubVpnService.kt` 未声明 `SERVICE_META_DATA_SUPPORTS_ALWAYS_ON`；需代码实现 + 系统设置实机测试 |
| 系统版本与页大小矩阵 | 当前实机记录集中在 Android 14 / 4 KiB 页设备；Android 10、Android 16 与 16 KiB 页设备尚未覆盖 |
| 外部签名 release 包的完整发布验收 | 签名入口、APK 与原生收据校验、本地验签已实现；仍需用仓库外的正式 keystore 构建、验证干净来源收据（非 `--development`）并在设备上验证跨版本覆盖升级 |
| 局域网分享剩余跨设备场景 | Android → Android 主机/接收端业务、接收端完整发现/配对故障矩阵、域名资源的映射 DNS 样例与重叠网段矩阵、配对限流与异常断流恢复仍需多设备实测 |
| 局域网分享自动发现的系统限制 | 深睡（Doze）下业务隧道可保持但组播通告不可靠属于系统机制限制，需在文档和 UI 提示中持续核对各 ROM 表现 |
| 外部浏览器 SSO 体验 | Android 上 SSO / CAS / IDaaS 目前是「外部浏览器 + 手工回填」实验路径，尚未实现自动回传与超时/取消联动 |

### B5. 性能实测对照

`scripts/measure-tun-performance.py` 采集链路已在 Windows 与 Linux/WSL 回环环境跑通，但专用 SOCKS 端口与「应用接管」在**同网关、同真实内网负载**下的吞吐、时延与 CPU 对照尚未系统测量；EasyConnect 传输选择与已知限制见 [design/tcp-transport.md](design/tcp-transport.md)。
