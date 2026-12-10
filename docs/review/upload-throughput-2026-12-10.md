# 上传吞吐排查报告：L3 隧道 TCP-in-TCP 导致的单流塌陷

日期：2026-12-10。网关：`河投采购`（`easyconnect` 协议，36.99.195.118:8443，分配虚拟 IP 2.0.1.3）。
测试目标：`192.168.61.73:22`（SSH，16 核 / 32 GB，`ens18` MTU 1500，qdisc `mq + fq_codel`，无 tc 限速）。
客户端：Linux amd64 开发构建（`build/debug/`），入口为统一代理 `127.0.0.1:1080`（HTTP CONNECT / SOCKS）。

## 1. 结论

> 措辞说明：本报告的**实测事实**是「换传输后所测目标的上传明显变快」；**机制解释**（cwnd 塌陷、RTO、网关中继缓冲）是根据吞吐 × RTT 反推的推断，不是直接观测到的拥塞控制变量。两者在 §3 分开陈述，§3.4 列出补证方法。

1. **已证实**：`easyconnect` 网关的 L3 隧道里，应用层 TCP 被嵌在隧道自己的 TCP 之上（TCP-in-TCP）。同链路、同目标、同数据换用每连接独立 TLS 的 TCP 隧道（`tcptunnel`）后，单流上传 **42.9 KB/s → 940.9 KB/s（22 倍）**。
2. **最符合现象的解释（待补证）**：到网关的公网路径存在 ~1 秒量级的停顿（实测 20 次 TCP 建连中 3 次为 1032–1087 ms），叠加 TCP-in-TCP 后内层连接收到迟到 ACK，触发 RTO 与发送窗口塌陷，使单流长期只在途 3–4 个包。§3.4 给出可直接测的量。
3. 因此本次把「不得不要 L3 的资源才走 L3」改成默认策略（详见 §4），实测体验从 43 KB/s 提升到 **0.35–0.9 MB/s（单流）/ 1.43 MB/s（4 流并发）**，用户侧观察到峰值 4 MB/s。
4. **客户端自身不在已测的关键路径上**：隧道写通道 `avgWrite=13–21 µs`、`queue=0/4096`（占空比 1–2%）；hub 代理层直传 283–680 MB/s。12 条并发流从同一个 L3 隧道跑出 660 KB/s，说明该隧道管道不窄。**这只能排除已测的写入与排队瓶颈，不能排除客户端 TCP 栈、窗口与网关流控差异。**
5. **下载方向另有一处与传输无关的天花板**（约 58–120 KB/s/流），换传输几乎不变；**归属尚未定论**，见 §5。

## 2. 复现与实测数据

### 2.1 观测手段

| 观测点 | 位置 | 内容 |
|---|---|---|
| 隧道出入速率 | worker 进程，`EASYCONNECT_TUNNEL_STATS=<文件路径>` | 每 5 s：上/下行 pkt/s 与 KB/s、写入阻塞 avg/max、出站队列深度 |
| 每次拨号的传输 | 同上 | `dial <ip:port> transport=l3\|tcp-tunnel` |
| 代理转发速率 | hub 进程，同一开关，写 `app.log` | 每 5 s：`proxy relay stats: upload/download KB/s active=N` |

> worker 进程的 `stdout`/`stderr` 与 `log` 输出全部丢弃（`cmd/connect-hub-worker/main.go:33`，原因是上游诊断带会话 token），所以隧道侧数据只能落文件。

### 2.2 公网到网关的抖动（客户端外）

直连网关 `36.99.195.118:8443` 的 20 次 TCP 建连：

```
33 36 33 75 75 1068 36 32 36 37 1032 80 35 42 83 38 76 39 36 1087
中位 39 ms，3/20 次为 1032–1087 ms
```

隧道内（经 `127.0.0.1:1080`）SSH 单字节往返 8 次：`39 76 81 79 582 344 77 79`（中位 79 ms，尖峰 582 ms）。

结论：**抖动来自公网路径本身**，不是客户端。

### 2.3 换传输的 A/B（决定性）

同一链路、同一台服务器、同一份 4 MB 数据，单流上传：

| 传输 | 耗时 | 速率 |
|---|---|---|
| L3 隧道（`transport=l3`） | 74–91 s | **42.9 / 52.6 KB/s** |
| 每连接 TCP 隧道（`transport=tcp-tunnel forced=true`） | 4.2 s | **940.9 KB/s（7.71 Mbit/s）** |

同一时刻 L3 侧 `avgWrite=13–21 µs, maxWrite≤1.08 ms, queue=0/4096`。

### 2.4 并发与天花板（L3 时代的对照数据）

| 场景 | 结果 |
|---|---|
| 单流上传 | 64 KB/s |
| 4 流并行上传 | 208 KB/s（每流 52 KB/s） |
| 12 流并行上传 | **660 KB/s**（隧道峰值 1.15 MB/s） |
| 期间隧道写阻塞 | `avgWrite=13–21 µs`，`queue=0/4096` |

=> 管道 ≥ 1.15 MB/s，单流 ~55 KB/s：瓶颈在「每条流」的拥塞控制，不在带宽、队列或锁。

### 2.5 修复后的吞吐

| 场景 | 结果 |
|---|---|
| 单流上传 2 MB ×3 | 0.35 / 0.90 / 0.72 MB/s |
| 4 流并行上传 | 1.43 MB/s 合计 |
| 单流下载 | 0.05–0.12 MB/s |
| 4 流并行下载 | 0.25 MB/s 合计 |
| 用户侧 sftp 观察 | 峰值 4 MB/s |

## 3. 归因分析

### 3.1 机制

```
应用 TCP（RTT≈79ms，尖峰 582ms）
   └─ 内层 IP 包 ─→ L3 隧道 TLS 流（内核 TCP，同样承受抖动）
                        └─ 网关 ─→ 目标
```

外层 TLS 流停顿时，内层应用连接看到的是「ACK 迟到 1 秒」。gVisor 的 TCP 发送端按 RFC 6298 计算 RTO（下限 200 ms），迟到即触发伪重传；同时 `snd.go` 里还有 RFC 5681 的规则：**空闲超过一个 RTO 就把 `cwnd` 压回 `InitialCwnd = 10` 段**（`gvisor.dev/gvisor@v0.0.0-20260129214308` `pkg/tcpip/transport/tcp/snd.go:1093`）。两者叠加，单流长期只维持在途 3–4 个包：

```
55 KB/s × 79 ms ≈ 4.3 KB ≈ 3 个 1400 B 包
```

每连接 TCP 隧道把内层应用连接变成 loopback 上的两条 TCP（RTT ≈ 0.05 ms），`cwnd` 立刻长满；只有隧道的内核 TCP 直面抖动，Linux 的 RACK/PRR 对长延迟的容忍度显著好于「内层 TCP 的 RTO 判定」。

### 3.2 已排除的假设（每条都有实测）

| 假设 | 证据 | 结论 |
|---|---|---|
| 阻塞写在 gVisor 端点锁里（本轮最早怀疑的主因） | `+checklocks:e.mu`（`connect.go:1023`）成立；`nic.go:161` 的 delegating qdisc 同步调用 `WritePackets` | 机制成立，**但对本案不是瓶颈**：`avgWrite≈20 µs`、`queue=0`，写通道 1–2% 占空比 |
| 出站无队列 | 已在 `stack/gvisor` 加 4096 包队列 | 守住「不卡顿」，但改不动这条数字 |
| hub 代理层慢 | 经 1080 往本机 HTTP 上传 1.9 MB：283 / 680 MB/s | 排除 |
| 服务器 tc 限速 | 服务器上 `tc qdisc show`：`mq + fq_codel`，无 rate | 排除（物理上行未验证） |
| conntrack 记账（aTrust 专用） | 实测 5527 ns/包 → 348 ns/包 | 只对 aTrust 网关有效，**与本网关无关** |
| 缓冲上限 256 KiB | 已抬到 1 MiB（两处 gVisor 栈） | 有收益但量级不符（256 KiB/60 ms ≈ 34 Mbps） |
| sftp 协议节流 | sftp 32 KiB/往返；RTT 79 ms 上限约 400 KB/s | 是叠加因素，不是主因（裸 SSH 流同样 64 KB/s） |

### 3.3 协议识别（重要）

目标是 `easyconnect` 协议（`config.json` 的 `points[2].protocol`），**不是 aTrust**。因此：

- `client/atrust/*` 的改动（conntrack 扫描、key 分配、上行合帧）对本网关**不生效**，仅对 aTrust 网关有意义（**待实机验证**）。
- `easyconnect` 的 `CanUseTCPTunnel()` 返回 `tcpTunnelOnly`，只在网关 `allocateVip == "0"` 时为真（`client/easyconnect/parse.go:75`）。本网关分配了 VIP，所以此前 TCP 隧道永远不被选中——这是「即便有更好的传输也用不上」的直接原因。

### 3.4 证据边界（哪些是实测、哪些是推断）

| 陈述 | 状态 |
|---|---|
| 换传输后所测目标上传从 42.9 KB/s 到 940.9 KB/s | **实测**（同链路同目标同数据，多次重复） |
| 隧道写通道 `avgWrite≈20 µs`、`queue=0`、hub 代理层 283–680 MB/s | **实测**（仅排除已测的写入/排队/代理层瓶颈） |
| 12 条并发流从同一 L3 隧道跑出 660 KB/s | **实测**（说明该管道不窄） |
| 单流在途约 3–4 个包 | **推断**（由吞吐 × RTT 估算，不是直接计数） |
| 发生了伪重传 / RTO / cwnd 塌到 1 | **推断**（本报告没有采集重传、RTO、窗口数据） |
| 20 次建连的尖峰也发生在已建立隧道的数据传输上 | **推断**（建连 RTT 与传输中的停顿未同时测量） |
| 下载慢是网关中继缓冲造成的 | **未定论**（只是与现有数据相容） |

补证方式见 §6.3.1。在补齐之前，本文一律按「传输切换已证实改善，TCP-in-TCP 是最符合现象的解释」表述。

## 4. 本次改动

### 4.1 传输选择（本次的主修复）

| 文件 | 内容 |
|---|---|
| `third_party/zju-connect/stack/gvisor/dial.go:24` | 新增 `PreferTCPTunnel`（默认开，`EASYCONNECT_L3_ONLY=1` 关闭） |
| 同上 `:34` | `forceTCPTunnel()`：`EASYCONNECT_TCP_TUNNEL=<文件>` 存在时强制，不重启即可 A/B |
| 同上 `:47` | `DialTCP`：资源不要求 L3 时先试每连接隧道；网关拒绝则回落 L3 并记 `transport=tcp-tunnel-failed fallback=l3`；`EnableTCPPrefL3` 的资源仍只走 L3 |
| `stack/gvisor/stack.go` | `AllowTCPFallback` 的语义放宽为「显式回退开关」，注释同步（原策略是「worker 不回退」，现在优先路径本身就带回退） |

新增测试 `stack/gvisor/dial_transport_test.go`：非 L3 资源必走隧道、`EnableTCPPrefL3` 资源必走 L3、`L3_ONLY` 回到旧行为。

### 4.2 上传路径的队列化与开销（与本案无关，但对 aTrust 与卡顿有效）

| 位置 | 内容 |
|---|---|
| `stack/gvisor/stack.go:60,129,157,176,330,368` | `Endpoint` 4096 包出站队列 + 独立写 goroutine；`WritePackets` 只入队；终端错误分支（SHUTDOWN / 资源不存在 / 关闭）语义保持 |
| `client/atrust/l3tunnel.go:24,149` | `connsMu` 改 `sync.RWMutex`，每包走的 `getConn` 只拿读锁 |
| `client/atrust/l3tunnelconntrack.go:432` | 过期全表扫描从「每包一次」改为「每秒一次」 |
| `client/atrust/l3tunnelconn.go:1221` | `connTrackKey` 改栈缓冲拼接（11 次分配 → 5 次） |
| `client/atrust/l3tunnelconn.go:69,502` | 可选上行合帧（`EASYCONNECT_L3_BATCH=1`，默认关，网关是否接受 `count>1` **未验证**） |
| `stack/gvisor/stack.go:465–472`、`internal/packetstack/stack.go:74–81` | gVisor TCP 收发缓冲 32 KiB/256 KiB → 64 KiB/**1 MiB** |

### 4.3 观测与一处 self-inflicted bug

- `stack/gvisor/stack.go:209,262,309`：`EASYCONNECT_TUNNEL_STATS=<路径>` 输出速率/阻塞/队列到文件；每次拨号记录 `transport=`；终端写入错误也落文件。
- `internal/proxy/socks5.go:508,541,554`：hub 侧 `proxy relay stats`。
  **已修的 bug**：最初用 `io.CopyBuffer` 的返回值累加，而该返回值只在连接结束时产生 —— 于是每 5 秒窗口显示 0，全部字节在连接关闭时一次性计入。「下载突发到 3.9 MB/s」的读数由此产生，**已作废**。现在改用计数 reader（`countingReader`）实时累加。

> 教训：这类「只在结束时返回」的累加点在 goroutine 内的 `io.Copy*` 上极易误用；探针自身的正确性也需要被验证。

### 4.4 首轮评审后补的修正

首轮评审（外部）对本文初稿提了 4 个确定缺陷，均已修并附回归测试（先验证旧实现变红，再验证修复变绿）。

| 问题 | 位置 | 修正 |
|---|---|---|
| 统计关闭时仍包装 reader，隐去 `WriteTo`，破坏 `splice` 快路径 | `internal/proxy/socks5.go` `copyDirection` | 仅在统计开启时包装；默认保持 `io.CopyBuffer(dst, src, buf)` |
| 合帧队列保留了调用方缓冲，调用方复用时包内容会被覆盖 | `client/atrust/l3tunnelconn.go` `writeAuthenticatedPacket` | 入队前 `append([]byte(nil), pkt...)`，队列拥有自己的副本 |
| 合帧不限包数，`byte(len(packets))` 在 256 包时回绕为 0 | 同上 `batchMaxPackets` | 字节与包数双限（255），`getDataPayloadBatch` 再做防御性截断 |
| 首选 TCPP 可以吃掉整个拨号期限，使 L3 回退失效 | `stack/gvisor/dial.go` `tunnelProbeContext` | 首选探测单独子预算（`min(3s, 剩余/2)`），L3 总能拿到剩余时间；调用方取消仍立即终止 |

另外按建议补的：

- **负缓存（按目标）**：错误分三类，只有明确拒绝才缓存，且**按 `ip:port` 记**——一次目标的拒绝不得影响其他目标：
  - `C01` 握手被拒 → `client.ErrTCPTunnelUnsupported`
  - `C03` 连接该目标被拒 → `client.ErrTCPTunnelTargetRefused`（与上者区分，因为它只说明这个地址/端口）
  - `C02` 会话/鉴权与本地「会话未认证」→ 普通错误，**不缓存**（会话状态会变）
  - 超时等临时错误 → 不缓存
  缓存 2 分钟、上限 256 条；强制开关忽略缓存。
- **日志时机**：`transport=` 改为记录**结果**（成功或最终失败），`fallback=l3` 不再在取消检查之前输出，避免「声称已回退但实际没执行」。
- **队列背压测试**：`TestFullQueueAppliesBackpressureThenDrains`（满队列确实阻塞 → 排空后释放且顺序不变）、`TestStopReleasesBlockedWritePackets`（`Stop` 能释放阻塞中的 `WritePackets`）。这是**有意设计的背压**，不是死锁；本次没有任何证据表明它会永久卡死。

## 5. 遗留问题

1. **下载方向 ~58–120 KB/s/流**：L3 时 58 KB/s，换每连接隧道后 60–120 KB/s，几乎不变 → 与传输选择无关。按 `63 KB/s × 39 ms ≈ 2.4 KB` 反推，每流在途仅约 2 个包，**可能**是网关侧中继缓冲小（4 KB/往返 ≈ 100 KB/s），但本报告没有直接证据。**待验证**：用官方 EasyConnect 下载同一文件对比；若同样慢则归属网关/服务器侧，客户端无法解决。
2. **UDP/QUIC 仍走 L3**：本次改动只覆盖 TCP。浏览器 HTTP/3、QUIC 类应用仍落在慢路径上；要根治需给 L3 增加 UDP 通道或实现 QUIC 传输（本客户端当前没有任何 QUIC 传输实现，`client/atrust` 只有 TCP/TLS）。
3. **公网抖动**：20 次 TCP 建连中有 3 次为 1032–1087 ms。这是**目前唯一已观测到的、与上传上限同量级的异常**，但「它是唯一剩余限制」属于推断：需要 §3.4 的重传/窗口数据才能确认。多流并行可以把聚合拉高（4 流 1.43 MB/s）。
4. **每连接次数增加**：走 TCP 隧道时每个新连接要在网关上做一次 TCPP 握手，短连接（如 HTTP 请求密集）会多出一次往返开销，尚未量化。
5. **aTrust 路径未在本网关验证**（`client/atrust/*` 的改动）——需要 aTrust 网关实机验证。
6. **内核提交未推送**：见 §7。

## 6. 如何测试（交给同事照做）

### 6.1 前置

- 构建：`GO=/path/to/go1.27.4/bin/go bash scripts/build.sh -development`（Go 版本必须精确等于 `packaging/build-inputs.json` 里的 `go`）。
- 构建门禁要求内核子模块**干净**（`scripts/buildtool/main.go:170`），因此内核改动必须先在子模块里提交（见 §7）。
- 被测机需要能通过统一入口（默认 `127.0.0.1:1080`）访问一台内网主机；以下用 `TARGET`/`SSHUSER` 代替，**密码只走环境变量，不要写进任何文件或报告**。
- 单实例锁：重启前 `pkill -KILL -x connect-hub`，否则新构建会静默退出，看起来像「改动没生效」。

### 6.2 启动与观测

A/B 必须在**启动时**同时给两个开关，否则默认策略已经优先 TCP 隧道，「touch 文件」只会再强制一次 TCP，两组都走 TCP，测不出差异：

```sh
# 必须先彻底退出旧实例：SIGTERM 只触发退出确认，旧进程会继续持有单实例锁，
# 新进程随即静默退出（exit 0），环境变量也就没有生效。
pkill -TERM -x connect-hub ; sleep 3
pgrep -x connect-hub && pkill -KILL -x connect-hub   # 仍存在才强杀，精确匹配 GUI 进程
until ! pgrep -x connect-hub >/dev/null; do sleep 0.5; done
rm -f /tmp/force
EASYCONNECT_L3_ONLY=1 \
EASYCONNECT_TCP_TUNNEL=/tmp/force \
EASYCONNECT_TUNNEL_STATS=/tmp/l3stats.log \
  build/debug/connect-hub
# 在界面里连上接入点后：
tail -f /tmp/l3stats.log                                   # worker 侧（隧道速率/transport）
grep "proxy relay stats" ~/.config/connect-hub/app.log      # hub 侧（代理转发）
```

| 开关 | 作用 | 何时读取 |
|---|---|---|
| `EASYCONNECT_L3_ONLY=1` | 关掉默认的 TCP 优先，回到 L3 优先 | 启动 |
| `EASYCONNECT_TCP_TUNNEL=/tmp/force` | 文件**存在**则强制每连接 TCP 隧道（越过 `CanUseTCPTunnel`） | 每次拨号 |
| `EASYCONNECT_TUNNEL_STATS=<路径>` | 隧道侧统计落文件；hub 侧统计同时输出到 app.log | 启动 |

在 `L3_ONLY=1` + `TCP_TUNNEL=/tmp/force` 的组合下：**文件不存在 → L3，文件存在 → TCP**，两组都能稳定复现。

### 6.3 一组可复现的测量

```sh
cat > /tmp/probe.ssh <<'EOF'
Host target
  HostName <测试机地址>
  User <测试机账号>
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  PreferredAuthentications password
  PubkeyAuthentication no
  LogLevel ERROR
  ConnectTimeout 20
  ProxyCommand ncat --proxy 127.0.0.1:1080 --proxy-type http %h %p
EOF
chmod 600 /tmp/probe.ssh
export SSHPASS='<测试机密码，仅环境变量>'
head -c 4000000 /dev/urandom > /tmp/f4m.bin

# 每组开始前先建一条新连接，确认实际走的是哪条传输
probe() { rm -f /tmp/force; [ "$1" = tcp ] && touch /tmp/force
          sshpass -e ssh -F /tmp/probe.ssh target true
          echo "--- 期望 $1，实际："; grep transport= /tmp/l3stats.log | tail -1; }

# A 组：L3（文件不存在）
probe l3
for i in 1 2 3; do time sshpass -e ssh -F /tmp/probe.ssh target 'cat > /dev/null' < /tmp/f4m.bin; done
time ( for i in 1 2 3 4; do sshpass -e ssh -F /tmp/probe.ssh target 'cat > /dev/null' < /tmp/f4m.bin & done; wait )
time sshpass -e ssh -F /tmp/probe.ssh target 'head -c 4000000 /dev/zero' > /dev/null

# B 组：TCP 隧道（文件存在）
probe tcp
for i in 1 2 3; do time sshpass -e ssh -F /tmp/probe.ssh target 'cat > /dev/null' < /tmp/f4m.bin; done
time ( for i in 1 2 3 4; do sshpass -e ssh -F /tmp/probe.ssh target 'cat > /dev/null' < /tmp/f4m.bin & done; wait )
time sshpass -e ssh -F /tmp/probe.ssh target 'head -c 4000000 /dev/zero' > /dev/null

# 每组结束后看隧道侧那一行
tail -5 /tmp/l3stats.log
```

要点：

- **每组建立新连接**：传输在拨号时决定，复用旧连接测不到切换。
- **必须核对 `transport=`**：否则无法区分「真的切了」和「没切」。
- 需要 `sshpass` 与 `ncat`；`/tmp/probe.ssh` 权限 0600；密码只走环境变量。
- 交替重复（A→B→A）两轮以上，避免把网络时段差异当成传输差异。

### 6.3.1 补证机制（§3.4 提到的观测项）

上表能证明「换了传输就快了」，但要证明**为什么**，需要在同一对连接上取这些量（均可离线做，不必改产品代码）：

| 目标量 | 取法 |
|---|---|
| 应用层在途字节 | 吞吐 × RTT（本报告用的估算）；精确值需在客户端计数已发未 ACK 字节 |
| 重传与 RTO | **不能靠 `tcpdump -i lo`**：统一代理的 L3 路径里，gVisor 生成的内层 IP 包直接交给隧道 writer，不经过主机 `lo`；抓到本机代理连接也证明不了该内层连接发生过 RTO。应从 gVisor link endpoint 导出双向包（`Endpoint.WritePackets` 入口与 `Stack.Run` 投递处），外层另抓 underlay 接口 |
| 窗口 | 报头的 `Window Size`×`wscale` 是**接收通告窗口 rwnd**，不是 cwnd。要读 cwnd 需取发送端状态（gVisor `sender.SndCwnd`），或从在途字节 × 时间间接推断并明确标注为推断 |
| 内外层对比 | 同一次传输同时记录「link endpoint 导出的内层包」与「underlay 抓到的外层包」，对比两侧的丢包/重传时间点是否对应 |
| 下载归属 | 官方 EasyConnect 从同一服务器下载同一文件作对照 |

### 6.4 判读矩阵

| `transport=` | 单流上传 | 隧道 `avgWrite` / `queue` | 结论 |
|---|---|---|---|
| `tcp-tunnel` | 0.5–4 MB/s | L3 计数器接近 0（正常，数据不走 L3） | 修复生效 |
| `tcp-tunnel-failed fallback=l3` | 40–60 KB/s | `avgWrite≈20 µs`、`queue=0` | 网关拒绝了 TCPP，已回落；需看 `err=` |
| `l3`（`L3_ONLY=1` 或资源标了 prefer-L3） | 40–64 KB/s | `avgWrite≈20 µs`、`queue=0` | 复现原始问题；可排除已测的写入与排队瓶颈（TCP-in-TCP 仍是推断） |
| 任意 | 低但 `avgWrite` 达毫秒级 / `queue` 持续增长 | — | 才是「隧道写满」，本轮未出现 |
| 没有 `dial` 行 | — | — | 流量没走 VPN（走了直连） |

### 6.5 期望值（本次实测基准，可作对照）

| 指标 | 期望 |
|---|---|
| 单流上传（TCP 隧道） | 0.35–0.9 MB/s（抖动时段可能到 4 MB/s） |
| 4 流并行上传 | ≥1.4 MB/s |
| 单流上传（L3） | 40–64 KB/s |
| 单流下载（任一传输） | 0.05–0.12 MB/s ← 遗留问题 |

## 7. 风险、回退与仓库状态

**风险**

- TCP 目标默认改走每连接隧道，是**行为变更**：每个新连接多一次 TCPP 握手；网关若对某些目标只允许 L3，会先失败再回落。
- 该回退代价已被两层收敛：首选探测只占 `min(3s, 剩余预算/2)`；**明确拒绝**按目标进 2 分钟负缓存，同一目标的后续短连接直接走 L3。未收敛的部分：网关**静默丢弃**（非明确拒绝）时，每个连接仍要先付最多一半的拨号预算。
- 回退：`EASYCONNECT_L3_ONLY=1`（无需改代码）。
- UDP 路径未改动。
- 缓冲抬到 1 MiB：worker 有 `debug.SetMemoryLimit(64<<20)`，高并发连接时 GC 压力会上升，需观察 RSS。

**仓库状态**

- 内核改动是 `third_party/zju-connect` 里的**本地提交**（未推送）。发布前必须先把该提交推到 fork，再在父仓库一次性提交 `packaging/build-inputs.json` 的 `kernel_commit` 与 gitlink（AGENTS §4.2），否则 CI 的 `submodules: recursive` 检出会失败。
- 父仓库另有未暂存的 `internal/packetstack/stack.go`、`internal/proxy/socks5.go`。
- 内核全量测试与 hub 测试均通过；`-race` 覆盖 `client/atrust`、`stack/gvisor`、`internal/workeripc`、`internal/vpn`、`internal/packetstack`；`gofmt` 干净（内核里有 3 个与本次无关的历史未格式化文件：`dial/dialer_test.go`、`third_party/utls/testenv/testenv.go`、`third_party/utls/u_roller.go`）。

## 8. 代码与外部引用索引

| 引用 | 位置 |
|---|---|
| 每次拨号的传输选择 | `third_party/zju-connect/stack/gvisor/dial.go`（`PreferTCPTunnel`、`forceTCPTunnel`、`DialTCP`、`tunnelProbeContext`、`tunnelRefused`） |
| 「网关不支持」哨兵 | `third_party/zju-connect/client/client.go`（`ErrTCPTunnelUnsupported`）；`client/easyconnect/tcptunnel.go` 的协议级拒绝处包裹 |
| 出站队列 / 写 goroutine / 错误分支 | `third_party/zju-connect/stack/gvisor/stack.go:60,129,157,176,330,368` |
| 隧道侧统计与文件 sink | 同上 `:209,262,309` |
| gVisor TCP 缓冲 | 同上 `:465–472`；`internal/packetstack/stack.go:74–81` |
| aTrust 记账优化与合帧 | `client/atrust/l3tunnel.go`（`connsMu`/`getConn`）；`l3tunnelconntrack.go`（`sweepLocked`）；`l3tunnelconn.go`（`L3BatchFrames`、`batchMaxPackets`、`dataWriteLoop`、`connTrackKey`） |
| hub 侧代理统计与快路径保护 | `internal/proxy/socks5.go`（`relayThroughput`、`copyDirection`、`countingReader`） |
| worker 丢弃日志（为何只能落文件） | `third_party/zju-connect/cmd/connect-hub-worker/main.go:33` |
| easyconnect 传输门控 | `third_party/zju-connect/client/easyconnect/parse.go:75`、`client.go:199` |
| 栈的构造点 | `internal/vpn/zju.go:238`（直连）、`third_party/zju-connect/internal/desktop/run.go:192`（worker） |
| gVisor delegating qdisc（外部队列直通） | `gvisor.dev/gvisor@v0.0.0-20260129214308` `pkg/tcpip/stack/nic.go:161` |
| gVisor 发送路径持 `e.mu` | 同上 `pkg/tcpip/transport/tcp/connect.go:1023` |
| gVisor 空闲→`cwnd`=IW | 同上 `pkg/tcpip/transport/tcp/snd.go:1093` |
| 构建门禁（内核必须干净） | `scripts/buildtool/main.go:170` |

## 9. 首轮评审的处理结论

| 评审项 | 级别 | 处理 |
|---|---|---|
| 统计关闭仍破坏 `splice` 快路径 | P2 | 已修 + 回归测试（`TestCopyDirectionKeepsFastPathWhenStatsOff`，回退实现后该测试失败） |
| 合帧队列保留调用方缓冲 | P2 | 已修 + 回归测试（`TestBatchedUplinkOwnsQueuedPacket`，回退后复现「目标端口 2000→4000」） |
| 合帧包数可溢出单字节计数 | P2 | 已修 + 边界测试（255/256，`TestGetDataPayloadBatchRoundTripsAtLimit`） |
| 首选 TCPP 可耗尽拨号期限 | **P1** | 已修 + 三场景测试（明确拒绝 / 静默超时 / 调用方取消），以「NIC 上是否出现 SYN 包」判定 L3 是否真的执行 |
| §6 A/B 脚本没真正切换传输 | P2 | 报告已重写：启动时 `EASYCONNECT_L3_ONLY=1` + `EASYCONNECT_TCP_TUNNEL=/tmp/force`，文件不存在=L3、存在=TCP；补 `HostName`/`User` 与 0600 权限；每组先核对 `transport=` |
| 机制推断被写成观测事实 | P2（证据缺口） | 新增 §3.4「证据边界」表，逐条标注实测/推断/未定论；§1、§5 措辞已收窄；新增 §6.3.1 补证方法 |
| 负缓存避免短连接反复失败 | 建议 | 已实现，但**首版有跨目标缺陷**：C03 资源拒绝被当成整个网关不支持，导致其他目标两分钟退回 L3。已改为按 `ip:port` 缓存并拆分错误分类（见 §9） |
| 队列饱和/关闭测试 | 建议 | 已补：满队列阻塞后能排空且保序、`Stop` 能释放阻塞的 `WritePackets` |
| aTrust 合帧是否值得保留 | 建议 | 仍然**默认关闭**（`EASYCONNECT_L3_BATCH=1` 才启用），不参与本次 EasyConnect 收益；网关是否接受 `count>1` 仍未验证 |
| 下载归属、UDP/QUIC、aTrust 实网验收 | 剩余范围 | 见 §5，均未在本报告内闭合 |

**本轮未做的事**：没有采集重传/RTO/窗口数据（因此 §3.4 仍标为推断）；没有用官方客户端做下载对照；没有在 aTrust 网关上验证 `client/atrust/*` 的改动；内核提交仍未推送。

## 10. 第二轮评审的处理

| 评审项 | 级别 | 处理 |
|---|---|---|
| 资源拒绝被缓存成整个网关不支持（C03 → 全局负缓存） | **P2（可复现）** | 已修：错误拆成 `ErrTCPTunnelUnsupported`（C01 握手）/ `ErrTCPTunnelTargetRefused`（C03 目标）/ 普通错误（C02 会话、本地未认证、超时）；缓存改为按 `ip:port`，上限 256 条，2 分钟过期。`TestDialTCPResourceRefusalDoesNotAffectOtherTargets` 在改回全局缓存后复现「unrelated target got 1 tunnel dials, want 2 total」 |
| 负缓存承诺比实际错误分类更严格 | P2 | 与上条同修；§4.4/§7 的措辞已按三类错误重写 |
| 启动脚本可能复用旧实例 | P2 | 已改：`pkill -TERM -x connect-hub` → 确认进程消失（必要时精确 `-KILL -x`）→ 再带环境变量启动；与 §6.1 一致 |
| 补证抓包位置错误、窗口语义错误 | P2 | 已改：明确 `tcpdump -i lo` 看不到 L3 内层（gVisor 直交隧道 writer），应导 link endpoint 双向包；`Window Size×wscale` 是 rwnd 不是 cwnd |
| §6.4「确认是 TCP-in-TCP」超出证据 | P2 | 已收窄为「可排除已测的写入与排队瓶颈」 |
| 负缓存测试复用已超时 context | 建议 | 已改：每次拨号用独立 context（`dialWithBudget`）；新增跨目标、TTL 过期、强制探测三个用例 |
| `getDataPayloadBatch` 截尾不宜成为约定 | 建议 | 已改为**拒绝非法输入**（空批次、超过 255 包均返回错误），调用方记录并跳过；不再静默截尾 |
| 队列 Stop 未覆盖 writer 是否退出 | 建议 | 已补 `TestStopWaitsForInFlightWriteThenWriterExits`；**该用例只排了一包，覆盖不到「有积压」的分支**，见 §12 |

**仍未闭合**：下载归属、UDP/QUIC、aTrust 实网验收、重传/RTO/窗口的实测数据（§3.4 仍按推断标注）、内核提交未推送。

## 11. 稳定性实测（2026-12-10 21:45 之后）

问题：上传数字在 2.5–4.5 MB/s 之间跳，是否说明还有问题？

### 11.1 测量

单流（`ssh target 'cat > /dev/null'`，客户端每秒记录实际写入字节），60 秒、186 MB：

```
总 186 MB / 60.5 s = 3.07 MB/s
每秒 MB/s:
   0s: 1.71 0.42 1.35 1.60 1.96 2.01 2.23 2.21 2.58 2.09
  10s: 1.93 2.72 2.70 2.87 1.95 3.12 3.43 1.83 3.21 2.96
  20s: 2.69 1.61 4.95 1.61 3.30 4.98 5.48 4.86 5.97 4.05
  30s: 2.26 1.12 3.25 2.08 1.67 2.45 2.57 4.96 3.21 3.83
  40s: 4.12 3.20 1.97 5.58 4.48 3.17 4.25 4.23 3.27 2.89
  50s: 5.43 4.82 1.06 6.25 3.87 4.43
min 0.42  median 2.93  max 6.25  均值 3.12  变异系数 44%
低于中位数 40% 的秒: [1, 31, 52]
```

另一轮 24 秒（平均 4.00 MB/s）峰值 **7.08 MB/s**。

### 11.2 判读

| 观察 | 结论 |
|---|---|
| 掉到中位数 40% 以下的秒只有 3/60，位置随机（1s/31s/52s） | **无周期性** → 不是 GC、定时器、缓冲尺寸或队列背压造成的规律性掉速 |
| worker 进程 RSS 17 MB、CPU 1.2%（`debug.SetMemoryLimit(64<<20)` 下） | 无 GC 压力 |
| 同一秒内 0.42 → 6.25 MB/s 的跨度，与已测的公网抖动（20 次建连 3 次 ~1 s）同量级 | 与链路抖动相容 |
| 峰值 6.25–7.08 MB/s，均值 3.07–4.00 MB/s | 管道上限 ≥ 6 MB/s，均值被慢启动与随机掉速拉低 |
| 用户侧 sftp 的 5 秒窗口 2.1–4.5 MB/s | 是上面这条波形按 5 秒求平均后的结果 |

结论：**这是单条 TCP 流在带抖动的公网链路上的正常波动，不是实现缺陷**。想更平稳只能多流并行（已测 4 流可叠加），或改善链路。

### 11.3 顺带修掉的观测缺口

这一轮的隧道侧统计全是 0，因为流量走的是每连接 TCP 隧道，而计数器只挂在 L3 端点上。读数本身没错，但**标签有歧义**，容易被读成「隧道空闲」。已把该行改名为 `l3-transport stats:`，并在代码注释里写明：TCP 隧道的字节由 hub 侧 `proxy relay stats` 计量（同一批字节），两处不可混读。

未做：给 TCP 隧道加独立的隧道侧字节计数。原因是 easyconnect 的 TCPP 返回的是裸 `*tls.Conn`，包装会改变类型断言行为（`internal/desktop/flow.go` 会断言 `CloseWrite`），风险大于收益；而 hub 侧计数器已经覆盖同一批字节。

## 12. 第三轮评审的处理

| 评审项 | 级别 | 处理 |
|---|---|---|
| 停止信号没有优先于积压队列 | **P2（可复现）** | 已修：`writeLoop` 出队后、调用 `conn.Write` 前再检查一次 `done`。`TestStopWinsOverBacklog`（64 次重复：当前写阻塞 + 队列有积压 + `Stop` + 放行当前写）在去掉二次检查后复现「writer sent 2 packets after Stop」，修复后稳定通过 |
| 缓存命中时提前输出 `transport=l3`，与 `dialL3` 重复 | 建议 | 已改：缓存命中只记原因 `tcp-tunnel skipped: recently refused for this target`，不带 `transport=` 字段；传输结果仍由 `dialL3` 统一记录，每次拨号恰好一条 `transport=` |

**停止契约（修订后）**：`Stop` 之后 writer 不会再**开始**新的隧道写；已经进入的那一次写无法被打断，它返回后 writer 立即退出。owner 关闭隧道连接来解除该次阻塞。上一版报告说的「在该写返回后退出」在**有积压**时并不成立，现已修正为上述表述。

**保留的保守选择**：`C01` 仍按目标缓存，不做网关级能力记忆——没有真实 C01 失败样本时，网关级记忆只是把猜测写进代码；当前代价仅为同一目标短暂走 L3、不同目标各付一次失败探测。
