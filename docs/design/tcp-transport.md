# TCP 传输选择与吞吐边界

本文说明 EasyConnect 会话在 L3 隧道与每连接 TCP 隧道（`tcp-tunnel`）之间的选择策略，以及在高延迟、抖动链路上出现单流上传慢时的原因和复测方法。实现位于内核子模块 `third_party/zju-connect/stack/gvisor/dial.go`。

## 1. 结论与机制

- **现象**：在公网往返存在约 1 秒量级偶发停顿的链路上，经 EasyConnect L3 隧道上传时，单流速率实测约 43–53 KB/s；同链路、同目标换用每连接独立 TLS 的 TCP 隧道后，实测提升至约 941 KB/s（约 22 倍）。
- **推断机制**：L3 隧道把应用层 TCP 封装在隧道自身的 TCP 内（TCP-in-TCP）。外层流停顿使内层连接收到迟到 ACK，触发 RTO 和 gVisor 的空闲发送窗口收缩（RFC 5681 空闲超过一个 RTO 后将 `cwnd` 压回初始值），单流长期只在途 3–4 个包。
  以上为根据吞吐 × RTT 反推的解释，未直接采集内层 `cwnd` 与重传计数；已证实的事实是「切换传输后目标链路吞吐显著提升」。
- **每连接 TCP 隧道**把内层应用连接收敛到 loopback 上（RTT 接近 0），由隧道外层的内核 TCP 直接承受公网抖动，避开上述内层拥塞窗口塌陷。

## 2. 当前选择策略（`stack/gvisor/dial.go`）

`DialTCP` 按单个目标决定走 `tcp-tunnel` 还是 L3：

1. **强制开关**：环境变量 `EASYCONNECT_TCP_TUNNEL` 指向一个存在的文件时（`forceTCPTunnel()`），本次 TCP 拨号优先尝试 TCP 隧道。用文件存在与否而非布尔环境变量，是为了不重启进程即可做 A/B 对照。
2. **按资源属性选择**：当 `resolve.TCPPrefersL3(ctx)` 为假（该资源未要求 L3），且 `PreferTCPTunnel` 为真或客户端 `CanUseTCPTunnel()` 可用时，先尝试 TCP 隧道。`PreferTCPTunnel` 默认开启，设为 `EASYCONNECT_L3_ONLY=1` 可恢复 L3 优先的旧行为。
3. **失败回退与短时记忆**：TCP 隧道探测有独立超时预算，不会耗尽整个拨号 deadline。网关返回不支持或拒绝目标（`ErrTCPTunnelUnsupported` / `ErrTCPTunnelTargetRefused`）时会回落 L3，并按目标地址短时记忆拒绝结果，避免短连接反复探测同一个被拒目标；该记忆只针对单个目标，不影响其他目标尝试 TCP 隧道。
4. **用户拨号已取消**：若调用方 context 已结束，直接返回 `ctx.Err()`，不再回落 L3。

注意：`aTrust` 会话的 `client/atrust` 路径不经过上述 EasyConnect TCP 隧道选择逻辑。

## 3. 观测开关与排障

Worker 进程的 `stdout`/`stderr` 默认被主程序丢弃（避免上游诊断信息泄露会话 token），隧道侧诊断需写文件：

| 开关 | 作用 |
|---|---|
| `EASYCONNECT_TUNNEL_STATS=<文件路径>` | 每 5 秒记录上/下行 pkt/s、KB/s、写入阻塞耗时与出站队列深度；同时记录每次拨号 `dial <ip:port> transport=l3` 或 `transport=tcp-tunnel forced=...` |
| `EASYCONNECT_TCP_TUNNEL=<文件路径>` | 文件存在期间强制优先尝试 TCP 隧道，删除文件后恢复常规策略 |

使用 `scripts/measure-tun-performance.py` 做对照测试时，固定同一网关、同一目标地址和同一数据量，分别记录 `transport=l3` 与 `transport=tcp-tunnel` 的结果，不要把建连 RTT 尖峰直接等同于传输中的停顿。

## 4. 未定论项

- 部分链路的**下载方向**存在与传输选择基本无关的速率上限，其根因（网关中继缓冲、网关侧限速或对端策略）尚未确定。
- aTrust 侧的上行合帧（`EASYCONNECT_L3_BATCH`）与 conntrack 优化不影响 EasyConnect 会话，网关兼容性需单独实机验证。
