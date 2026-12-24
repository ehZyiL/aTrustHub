# Connect Hub · Windows 平台底层技术实现说明

本文档说明 **Connect Hub** 在 Windows 操作系统下的进程与权限边界、特权助手通信、进程级流量接管、Wintun 虚拟网卡集成、NRPT 域名解析规则及异常清理机制。具体行为以当前源码和平台验证范围为准。

---

## 1. 架构与进程边界设计

Windows 平台网络底层采用**主程序（普通权限）+ 特权助手（UAC 提权）+ 协议工作进程（独立隔离）**的三进程模型：

```mermaid
flowchart TD
    subgraph UserSpace ["用户态主应用 (普通权限)"]
        GUI["Connect Hub 主程序 (connect-hub.exe)"]
        LocalApps["本机软件管理器 (Job Object 编排)"]
        SocksProxy["回环 SOCKS5 / 策略分流引擎"]
    end

    subgraph ElevatedHelper ["特权系统助手 (UAC 提权 · core/connect-hub-capture.exe)"]
        PipeServer["命名管道服务端 (安全 DACL · 协议 v7)"]
        WintunMgr["Wintun 网卡驱动管理与接口配置"]
        NRPTMgr["Windows NRPT 规则注入器"]
        Netstack["gVisor 用户态内存网络栈适配层"]
    end

    subgraph WorkerProcess ["VPN 协议核心 (core/connect-hub-worker.exe)"]
        ECWorker["EasyConnect 隧道封装 (Worker IPC v8)"]
    end

    GUI <-->|"受限命名管道 (助手协议 v7)"| PipeServer
    GUI <-->|"标准输入输出 (IPC v8)"| ECWorker
    LocalApps -->|"PROC_THREAD_ATTRIBUTE_JOB_LIST"| TargetApp["目标被接管应用 (如 DBX / 浏览器)"]
    TargetApp -.->|"TCP 连接"| WintunMgr
    WintunMgr <-->|"IP 包数据流"| Netstack
    Netstack <-->|"SOCKS 流量转接"| SocksProxy
    SocksProxy <-->|"加密安全隧道"| ECWorker
```

---

## 2. 进程启动屏障与 Job Object 生命周期管控

在“本机软件接管”模式下，为了精准且无泄漏地拦截特定应用的流量，Connect Hub 实现了严格的**进程启动屏障（Launch Barrier）**：

1. **预先保留 Job Object**：主程序在调用 `CreateProcess` 创建目标应用前，先在普通权限下创建一个空的 Windows Job Object，并将其预注册到网络助手的监控会话中。
2. **原子绑定（Atomic Job Assignment）**：
   - 使用 Windows Vista+ 引入的扩展进程创建属性：`PROC_THREAD_ATTRIBUTE_JOB_LIST`。
   - 在 `CreateProcessW` 执行的瞬间，目标进程及其未来衍生出的所有子进程被操作系统原子地加入该 Job Object。
   - 该属性用于避免旧方案中“先以挂起状态（`CREATE_SUSPENDED`）创建进程、再挂接 Job、随后恢复运行”时可能出现的挂接窗口；进程是否成功创建并加入 Job 仍需调用结果确认。
3. **非破坏性脱钩（Non-destructive Detach）**：
   - Connect Hub 停止软件接管或主动退出时，按实现范围注销网络拦截与端口重定向，不主动终止用户正在运行的目标软件及其子进程；脱钩后的目标软件按操作系统默认路由访问网络。

---

## 3. TCP 端口所有权校验与多接口分流

助手对捕获到的 TCP 流量校验连接归属，以降低误接管其他进程流量的风险：

1. **双端匹配校验**：
   - 利用 `winiphlpapi`（Windows IP Helper API）中的 `GetExtendedTcpTable` 读取当前系统的活动连接状态表。
   - 校验源 IP/端口与目的 IP/端口，获取对应的进程 PID。
2. **进程所有权与创建时间防伪**：
   - 打开该 PID 的进程句柄，比对进程所属的用户 SID 以及**进程创建时间（Creation Time）**，防止 PID 重用（PID Recycling）导致的身份仿冒。
   - 校验该进程是否确实属于预先登记的 Job Object 树。
3. **模糊所有权拒绝（Ambiguity Rejection）**：
   - 凡是所有权未知、处于过渡状态或存在二义性的连接，一律予以拒绝或放行原路径，不进行盲目劫持。
   - 未选中的应用在访问相同目标时，根据路由表走物理网卡或第三方网卡（如 Tailscale）直连。

---

## 4. 特权助手 IPC 通信与安全防御

特权助手 `connect-hub-capture.exe` 承担创建虚拟网卡和注入路由的系统级操作，其 IPC 接口（协议版本：**v7**）具备严密的安全防御措施：

- **受限命名管道（Restricted Named Pipe）**：
  - 管道路径：`\\.\pipe\connect-hub-capture-<SESSION_ID>`。
  - 配置显式安全描述符（DACL），限制为当前操作系统用户与 `SYSTEM` 账户访问；实现与测试依据见 `internal/wincapture`。
- **调用者身份校验**：
  - 助手通过 `GetNamedPipeClientProcessId` 获取调用者 PID。
  - 检查调用者可执行文件路径与预期安装目录中的主程序匹配，以限制本地其他进程调用特权助手；路径校验不能替代对主程序本身的信任。
- **凭据零磁盘泄露**：
  - 会话 Token、SOCKS 代理私有凭据通过命名管道协商，不写入命令行参数；内存中的凭据仍可能受本机高权限进程或转储工具影响。

---

## 5. Wintun 网卡驱动与内存网络栈适配

应用接管的 Wintun 数据路径由特权助手内的 `internal/wincapture` 与 `internal/packetstack` 承载（区别于旧全局 TUN 使用的 `zju-connect-multitun`）：

### 5.1 驱动与接口初始化
- 选用经过验证的 Wintun 0.14.1 官方稳定二进制（以锁定的构建输入和随包许可证为准）。
- 通过 `sing-tun` 实现 Wintun 适配器的动态安装、配置与卸载。
- **IPv4 接口参数严格标准化**：
  - 调用 `SetIpInterfaceEntry` 写回接口属性前，将 `SitePrefixLength` 清零，以兼容 Windows API 的参数要求。

### 5.2 用户态网络栈（gVisor Netstack）
- 引入经过深度裁剪与兼容性适配的 `metacubex/gvisor` 用户态 TCP/IP 协议栈。
- 通过 `sing-tun` 适配器接收 Wintun 捕获的 L3 IP 数据包，并在用户态完成 TCP 重组后桥接至本地 SOCKS5 代理。
- 该路径不依赖修改 Windows 防火墙规则；其他网络组件或系统策略仍可能影响安装与连接。

---

## 6. 路由注入与 NRPT 域名策略编排

### 6.1 精确资源路由（Resource Routing）
- **不修改默认路由**：Connect Hub 不向系统路由表写入 `0.0.0.0/0` 默认路由；这限制了接管范围，但不代表其他路由、DNS 或代理设置不会影响访问体验。
- **精确网段路由**：仅将接入点网关下发的私有内网 IP 网段（单次配置最多支持 1,048,576 个 IP 地址）路由绑定至 Wintun 接口。
- **冲突防范**：启动前执行路由冲突检测，遇到等长或更具体的已有外部路由时明确拒绝启动并告警，防止路由黑洞。

### 6.2 NRPT（Name Resolution Policy Table）策略注入
- 通过 Windows NRPT 机制，为网关对应的内网私有顶级域名/子域名（如 `*.corp.internal`）下发专用 DNS 解析策略。
- 当应用程序发起域名查询时，Windows DNS 客户端按 NRPT 规则将匹配的内网域名送往网关 DNS 服务器解析，其他域名按系统 DNS 配置处理。

---

## 7. 异常崩溃恢复与看门狗守卫机制

网络底层配置需要处理“程序异常退出后遗留网卡与路由”的风险。Connect Hub 提供以下清理和恢复机制：

1. **租约与心跳机制（Heartbeat Lease）**：
   - 主程序与特权助手保持实时心跳探测。
   - 若主程序异常崩溃或被任务管理器强行结束，助手在租约超时后自动触发回滚流程。
2. **看门狗与注册表恢复日志（HKLM Journal）**：
   - 特权助手在修改系统网络栈前，在系统注册表（`HKLM\Software\ConnectHub`）记录微量且关键的会话元数据（助手 PID、启动时间戳、已注入的 NRPT 策略标识）。
   - 系统重启或异常断电恢复后，下一次运行的特权助手会扫描该注册表项，尝试清理残留的 NRPT 规则与虚拟网卡；无法确认的状态会保留记录。
3. **主动逆向回滚**：
   - 停止接管时，按“注销 NRPT → 撤回路由 → 销毁 Wintun 接口 → 释放管道会话”的严格逆序执行。

---

## 8. 本机自测与 Win32 诊断

开发与发布包附带了 `test-capture.ps1`（测试包提供），用于在无需真实提权和外网 VPN 的环境下验证部分机制：

```powershell
pwsh -NoProfile -ExecutionPolicy Bypass -File .\test-capture.ps1
```

- **验证范围**：
  - Worker IPC v8 单行 JSON 协议一致性；
  - Job Object 原子创建与子进程跟踪；
  - `winiphlpapi` TCP 状态表所有权判定与二义性剔除；
  - SOCKS 握手重组、数据完整性与 TCP 半关闭（Half-Close）传输；
  - 助手管道协议 v7 帧解析与边界超时控制；
  - 异常取消后的资源差量回滚与 HKLM 日志写入。
- **诊断信息**：所有底层 Win32 API 报错均携带详细的上下文操作名称与标准十六进制 Win32 错误代码（如 `0x5` 拒绝访问、`0x57` 无效参数等），便于快速定位现场故障。
