# 桌面端界面精修 · 实现计划与任务拆分

日期：2026-12-15。对应方案：[desktop-ui-polish-2026-12-15.md](desktop-ui-polish-2026-12-15.md)
原型：[docs/prototypes/desktop-ui-redesign/](../prototypes/desktop-ui-redesign/index.html)
状态：**已实施并完成 review 收尾优化（代码已提交，未 push）**。范围仅 `internal/desktop`（Go + MyGo 原生控件），不改框架、不改协议常量与构建门禁。
说明：实施完成后已本地执行 `go build ./...`、`go vet ./...`、`internal/desktop` / `internal/catalog` / `internal/vpn` 单测与 `EASYCONNECT_SHOTS=1 EASYCONNECT_SHOTS_DIR=build/shots-new go test -count=1 -run TestLayoutShots ./internal/desktop`，均通过；完整 `./...` 与实机项见文末「实施记录」。

任务拆分口径：单任务 0.5–1.5 个工作日、单一技术领域、可独立提交；依赖关系用 `←` 标出。
所有任务的 DoD 见文末；命令由用户执行，助手只做静态检查与代码修改。

---

## 依赖图

```text
T0.1 基线
  ├─ T1.1 接入点三态模型 ── T1.2 本机项目行内动作
  ├─ T1.3 公共控件可访问化 ── T1.4 页面可点元素可访问化 ── T1.6 接管芯片语义
  ├─ T1.5 对比度与边框 token ── T1.6
  └─ T2.1 摘要栏与去重标题 ── T2.2 快捷入口 / 需要处理 N 项
                               ├─ T2.3 接入点详情 / 编辑拆分
                               ├─ T2.4 服务行主操作与管理收口
                               └─ T2.5 术语与空态
  T1.2/T1.4/T1.5/T2.x ── T3.1 字号尺度 ── T3.2 间距圆角网格
                          T3.3 图标体系统一 ── T3.4 文案与数字格式 ── T3.5 截图回归收尾
```

---

## M0 · 基线与约定

| ID | 任务 | 文件 / 位置 | 改动要点 | 验收 / 测试 | 规模 |
|---|---|---|---|---|---|
| T0.1 | 基线确认与测试助手 | `theme_test.go`、`layoutreview_test.go` | 记录当前 35 张 `build/shots` 截图基线（不删）；在 `theme_test.go` 加纯函数 `contrastRatio(a, b ui.Color) float64`（WCAG 相对亮度）供 T1.5 断言复用；确认 `ui.Tester` 的 `Key(0, ui.KeyTab)` / `Key(0, ui.KeyEnter)` 及 `SetSize/SetZoom/SetDark` 可用于键盘与缩放检查 | 现有 `go test ./internal/desktop` 全绿；新助手有自测（黑/白 = 21、同色 = 1） | 0.5d |

---

## M1 · 可用性

### T1.1 接入点状态三态模型

| 项 | 内容 |
|---|---|
| 文件 | [localapps.go:270-281](../../internal/desktop/localapps.go)（`localPointOnline`）、[localapps.go:283-310](../../internal/desktop/localapps.go)（`localStatusText`）、[localapps.go:344-381](../../internal/desktop/localapps.go)（`localAppStatusBlock`）、`localapps_test.go` |
| 改动 | 新增 `type localPointState int`（`pointOnline` / `pointOffline` / `pointMissing`）与 `localPointState(p) (localPointState, string)`；不再把「接入点已删除，请重新选择」塞进名称字符串。旧 `localPointOnline` 删除或退化为包装，避免两套判断。 |
| 验收 | 三态各一条断言；「已删」时返回 `pointMissing` 且不返回伪名称 |

### T1.2 本机项目行内动作按状态（← T1.1）

| 项 | 内容 |
|---|---|
| 文件 | [localapps.go:218-260](../../internal/desktop/localapps.go)（`localAppRow`）、[helper_setup_windows.go:1-11](../../internal/desktop/helper_setup_windows.go)、[localapps.go:80-90](../../internal/desktop/localapps.go)（`localAppsHint`）、`localapps_test.go`、`view_test.go` |
| 改动 | 行内动作按状态渲染：在线且未运行→`启动`；离线→`去连接`（`a.tab=0`、`a.revealPointID=id`、`invalidate`，沿用 `quickTiles` 的定位手法，[shell_launcher.go:40-43](../../internal/desktop/shell_launcher.go)）；已删→`重新选择接入点`（`openLocalAppEditor`）；启动中→`取消`；运行中→`停止`/`打开`；失败→保留原因 + `重试`。文案 `VPN 未连接`→`接入点未连接`。Windows 助手说明折成一行状态（未安装/已就绪/需要授权）+ 展开；`helper_setup_linux.go` 保持同签名。 |
| 验收 | 离线项目渲染出的动作不是`启动`，点击不发生启动调用；`goTab(0)+revealPointID` 落点有测试；每个状态对应动作一条断言 |

### T1.3 公共控件可访问化

| 项 | 内容 |
|---|---|
| 文件 | [widgets.go:17-25](../../internal/desktop/widgets.go)（`iconButton`）、[widgets.go:28-52](../../internal/desktop/widgets.go)（`groupBar`）、[widgets.go:98-108](../../internal/desktop/widgets.go)（`metaCopy`）、`widgets_test.go` |
| 改动 | `iconButton` → `ui.ButtonBase(c)` + `Size(32,32)` + `Radius(8)` + `Label(tooltip)` + `Tooltip(tooltip)` + `Hovered()/Pressed()` 背景，图标 16×16；`groupBar` 整行 `ButtonBase` + `Label("折叠/展开 " + name)`（已核实两处 `trailing` 均为 nil，无嵌套按钮）；`metaCopy` 的复制按钮同改。 |
| 验收 | `widgets_test.go`：Tab 可到达图标按钮、`Enter`/`Space` 触发 `Clicked`；`Label` 非空 |

### T1.4 页面可点元素可访问化（← T1.3）

| 项 | 内容 |
|---|---|
| 文件 | [pagenav.go:65](../../internal/desktop/pagenav.go)、[appearance.go:110-145](../../internal/desktop/appearance.go)、[capture_chip.go:24,39](../../internal/desktop/capture_chip.go)、[license_chip.go:101](../../internal/desktop/license_chip.go)、[dashboard_simple.go:176,202,264](../../internal/desktop/dashboard_simple.go)、[localapps.go:224](../../internal/desktop/localapps.go)、[access_view.go:139](../../internal/desktop/access_view.go) |
| 改动 | 13 处 `Row.OnClick` 全部换成 `ButtonBase`（或 `Focusable()+.Role(ui.RoleButton)+.Label(...)`）+ `Hovered()/Pressed()`；分段导航补 `Label`；主题卡补 `Label` 与 `Pressed` 态；接入点卡整卡点击本任务只做「可聚焦」，详情/编辑拆分留给 T2.3。
| 验收 | `view_test.go` / `simplemode_test.go` 增加：仅用 Tab+Enter 完成切页、开设置、选主题；`appearance_test.go` 覆盖主题卡键盘切换 |

### T1.5 对比度 token 与控件边框

| 项 | 内容 |
|---|---|
| 文件 | [theme_soft.go:51-135](../../internal/desktop/theme_soft.go)（`palettes`）、[theme_soft.go:186-207](../../internal/desktop/theme_soft.go)（`newAppTheme`）、`theme_test.go`，以及 14 处 `ui.Divider(` 与 16 处 `.Border(1, t.Border)`（逐个判定归属） |
| 改动 | 三套浅色调 `muted/warning/danger/success/accent`（参考值：`muted #5a6675`、`warning #8a5c0a`、`danger #b03a4e`、`success #1f7a55`、`accent #2563eb`）；`palette` 增加 `borderHairline`，`t.Border` 按控件描边取 ≥3:1（浅 `#7e8a99`、深 `#68707d`）；`ui.Divider` 与面板卡片边框改用 `borderHairline`，芯片/按钮/输入仍用 `t.Border`。紫灰主题保留，不作默认。 |
| 验收 | `theme_test.go` 断言表：6 套主题的 `text/muted/accent/danger/warning/success` 对 `Surface` 与 `Background` ≥4.5，`t.Border` 对 `Surface` ≥3.0；分隔线/面板用 `borderHairline` 且不参与 3:1 断言 |

### T1.6 接管芯片语义拆分（← T1.4、T1.5）

| 项 | 内容 |
|---|---|
| 文件 | [capture_chip.go:19-80](../../internal/desktop/capture_chip.go)、`capturechip_test.go` |
| 改动 | 圆点只表连接（`online > 0`）；芯片文字 = `captureMode()` + 后缀：读对应档位运行时标志 —— `sysProxyOn.Load()`（系统代理）、`tunOn.Load()`/`tunPending.Load()`（全局 TUN）、`resourceTUNActive()`（应用接管）；`captureReady(mode)` 只判前置是否满足 → 失败显示 `未生效`；pending 显示 `切换中…`；`captureOff` 不显示后缀。`▾` 换 SVG chevron，chip 改 `ButtonBase` + `Label`。 |
| 验收 | `capturechip_test.go` 覆盖四档 × 四态（已生效/切换中/未生效/不使用）文案与圆点颜色；不改变 `applyCaptureMode` 行为 |

---

## M2 · 信息层级

### T2.1 页面级状态摘要栏与去重标题

| 项 | 内容 |
|---|---|
| 文件 | [shell_launcher.go:212-246](../../internal/desktop/shell_launcher.go)（`envStrip`）、[shell_launcher.go:248-300](../../internal/desktop/shell_launcher.go)（`launcherBody`）、[widgets.go:71-84](../../internal/desktop/widgets.go)（`pageBar`）、[view.go:78-92](../../internal/desktop/view.go)、`view_test.go`、`layoutreview_test.go` |
| 改动 | 接入点页顶部加摘要栏（连接状态 + 统一入口地址/未启动 + 接管方式芯片），只在接入点页出现；`envStrip` 去掉统一入口，只留「本机项目 N 个运行中」；删除与导航重复的页标题（`pageBar` 的 title 参数改为可选，各页只留计数与动作）。 |
| 验收 | `layoutreview_test.go` 在 1120×780 与 720×520 断言摘要栏与列表无重叠、无溢出；`view_test.go` 断言摘要栏只在接入点页渲染 |

### T2.2 常用入口改快捷动作与「需要处理 N 项」（← T2.1）

| 项 | 内容 |
|---|---|
| 文件 | [shell_launcher.go:27-138](../../internal/desktop/shell_launcher.go)（`quickTiles`/`quickLaunch`/`quickEntry`）、[access_view.go:15-110](../../internal/desktop/access_view.go)（`statusBanner`/`recentFailures`）、`view_test.go` |
| 改动 | 快捷入口去掉 `断开`/`连接`，只保留打开网站、代理浏览器、运行中项目；连接管理留在接入点行内。失败汇总为一条可点击的「需要处理 N 项」（标题+原因+动作），定位到异常接入点或日志；`recentFailures` 不再沉底。 |
| 验收 | 快捷入口里不出现连接动作；失败计数与 `recentFailures` 数量一致；点击后落到对应页/弹窗 |

### T2.3 接入点卡片：详情 / 编辑拆分与证据行（← T2.1）

| 项 | 内容 |
|---|---|
| 文件 | [access_view.go:136-260](../../internal/desktop/access_view.go)（`pointCard`）、`view.go`（弹窗登记）、`view_test.go` |
| 改动 | 行名独立 `ButtonBase` 打开「连接详情」；右侧保留状态 + 行内主操作（连接/打开浏览器/断开）+ 更多菜单（编辑配置、置顶/取消置顶、复制地址）；已连接行下方展开证据（隧道地址 / 接入点代理 / 拨号延迟，字段取 `vpn.View.Latency`、[access_view.go:240-241](../../internal/desktop/access_view.go) 已有用法；地址取 `proxyFor` 等现有值，不新增状态）；`置顶` 不再作为常驻按钮。 |
| 验收 | 详情弹窗字段与 `vpn.View` 对应；编辑入口独立可达；置顶从行内常驻按钮消失；无新增业务状态 |

### T2.4 内网服务页主操作与批量管理收口（← T2.1）

| 项 | 内容 |
|---|---|
| 文件 | [apps_view.go:106-177](../../internal/desktop/apps_view.go)（`gatewayServiceRow`、`appGroupHeader`）、[catalog_view.go:109-143](../../internal/desktop/catalog_view.go)（`appsSection`）、`catalog_view_test.go`、`apps_view` 相关测试 |
| 改动 | Web 服务行主操作 `打开`；隧道资源主操作 `连接方式`；启用/停用进更多菜单；`网络规则与诊断 / 启用所有 / 停用所有` 从 `groupBar` 下方那行（[apps_view.go:165-176](../../internal/desktop/apps_view.go)）收进分组头「管理」菜单；`正在更新` / `加载不完整（可重试）` / `确实没有服务` 三种状态分开渲染（现只有 [catalog_view.go:135](../../internal/desktop/catalog_view.go) 一句警告）。 |
| 验收 | 三类空/加载态各有断言；主操作与批次开关不再同时出现在行内 |

### T2.5 内部术语与空态说明

| 项 | 内容 |
|---|---|
| 文件 | [catalog_view.go:133-143](../../internal/desktop/catalog_view.go)（`appsEmpty`）、[localapps.go:80-112](../../internal/desktop/localapps.go)、[library_view.go:96-120](../../internal/desktop/library_view.go) |
| 改动 | 「网关发布」「本机项目」「统一入口」首次出现配一句具体解释或 tooltip；空态给出下一步动作而不是只描述现状。 |
| 验收 | 文案审阅清单；不新增术语 |

---

## M3 · 视觉统一

| ID | 任务 | 文件 | 改动要点 | 验收 |
|---|---|---|---|---|
| T3.1 | 字号尺度收敛 | 新增 `style.go`（字号/间距/圆角常量）、[view.go:15-27](../../internal/desktop/view.go) 基准注释、按页分批（接入点 → 内网服务 → 本机软件 → 设置） | 9 档收 6 档：12/13/14/15/18/20；先按页把 292 处 11px 提到 12，再单独处理 10/17/18/22；每批跑一次 `EASYCONNECT_SHOTS=1 EASYCONNECT_SHOTS_DIR=build/shots-new go test -count=1 -run TestLayoutShots ./internal/desktop` 逐张核对 | 每批改完 35 张截图无溢出/截断；`view.go` 注释与新档位一致 |
| T3.2 | 间距与圆角网格 | 全部视图文件、`theme_soft.go:187`（`t.Radius`） | `Gap/Padding` 归 4/8/12/16（现混 6/10/14/5/7/9）；圆角锁 8 控件 / 12 卡片 / 999 胶囊 / 点随尺寸（清 `Radius(6/7/9/10/14/18/3.5)`） | `rg -o 'Radius\([0-9.]+\)'` 只剩 4 类；gofmt 无输出 |
| T3.3 | 图标体系统一 | `widgets.go`（图标常量表）、[access_view.go:41](../../internal/desktop/access_view.go)、[capture_chip.go:65](../../internal/desktop/capture_chip.go)、[appearance.go:136](../../internal/desktop/appearance.go)、[relay_details.go:168-170](../../internal/desktop/relay_details.go)、[lanshare_view.go:39](../../internal/desktop/lanshare_view.go)、[widgets.go:13](../../internal/desktop/widgets.go) | 清掉 `▾ ▸ ✓ ● ＋` 文本字形与 `refreshIcon`（fill / viewBox 1024）；统一 16px、`stroke-width 1.5`、线性图标，集中在 `widgets.go` 常量表 | 非测试代码 grep 无 `▾\|▸\|✓\|●\|✅\|❌`；图标常量只有一处定义 |
| T3.4 | 文案与数字格式 | [shell_launcher.go:283](../../internal/desktop/shell_launcher.go)、[certificate.go:195](../../internal/desktop/certificate.go)、[view.go:161-168](../../internal/desktop/view.go)（主按钮 `＋`）、各页计数文案 | 删「点击卡片编辑」与唯一一处感叹号；主按钮 `＋` 换图标；`N 个` 格式统一（含空格）；数字用等宽/`tabular-nums` | grep 无 `！`；计数文案单一样式；截图核对 |
| T3.5 | 截图回归与收尾 | `build/shots`、本方案与实现计划状态、[view.go:15-27](../../internal/desktop/view.go) | 重跑 35 张截图逐张比对；补 720×520、125%/150% 缩放检查记录；把两份计划状态更新为已实施/遗留项 | 截图无回归；文档状态与实际一致 |

---

## 提交切分建议

一轮一个提交，一个提交只做一件事（`type(scope): 概述`）：

1. `fix(desktop): 本机项目动作跟随接入点状态`（T1.1 + T1.2）
2. `fix(desktop): 可点行与图标按钮改为可聚焦控件`（T1.3 + T1.4）
3. `fix(desktop): 提升浅色对比度并拆出控件描边`（T1.5）
4. `fix(desktop): 接管芯片按运行时标志显示生效状态`（T1.6）
5. `refactor(desktop): 页面级状态摘要栏与去重页标题`（T2.1）
6. `refactor(desktop): 快捷入口改快捷动作并汇总待处理项`（T2.2）
7. `feat(desktop): 接入点详情与编辑分离并展示连接证据`（T2.3）
8. `refactor(desktop): 服务行主操作与分组批量管理收口`（T2.4 + T2.5）
9. `style(desktop): 字号尺度与间距圆角令牌化`（T3.1 + T3.2）
10. `style(desktop): 统一图标集与文案数字格式`（T3.3 + T3.4）
11. `docs(desktop): 截图回归与计划状态收尾`（T3.5）

---

## DoD（每个任务完成标准）

- 新增行为有测试，优先放在 `*_view_test.go` / controller 层；不依赖真实窗口。
- `gofmt -l` 无输出；`go build ./... && go vet ./...`、`GOWORK=off go test -mod=readonly ./...` 由用户执行通过。
- 不修改版本/gitlink/模块/协议常量/收据字段；不改 `third_party/zju-connect`。
- 不改无关文件、不做顺手格式化、不动用户配置与 `build/` 里已有截图（新增截图另存）。
- 视觉类任务必须附重新生成的 `EASYCONNECT_SHOTS=1` 截图比对结论。

## 验证命令（用户执行）

```sh
gofmt -l $(git ls-files '*.go' | grep -v '^third_party/')
go build ./... && go vet ./...
GOWORK=off go test -mod=readonly ./internal/desktop -count=1
EASYCONNECT_SHOTS=1 EASYCONNECT_SHOTS_DIR=build/shots-new go test -count=1 -run TestLayoutShots ./internal/desktop
```

## 实施记录

- M0–M3 已按任务拆分并行落地，提交序列见 `git log 9627e26..HEAD`（每条提交信息对应 T1.1–T3.4）。
- T1.5 的发丝线拆分：`palette.borderHairline` + `hairline(t)`，14 处 `ui.Divider` 全部改为 `divider(c)`（style.go），面板/卡片改 `hairline(t)`，控件保留 `t.Border`。
- 第三轮视觉令牌：`style.go` 提供 6 档字号、4 档圆角、`divider` 与 `dotMark`（圆点半径由尺寸取半）；`view.go` 顶部样式基准注释已同步。
- 已执行验证：`go build ./...`、`go vet ./...`、`GOWORK=off go test -mod=readonly ./...`、`EASYCONNECT_SHOTS=1 EASYCONNECT_SHOTS_DIR=build/shots-new go test -count=1 -run TestLayoutShots ./internal/desktop`（生成新版截图到 `build/shots-new/`，未覆盖 `build/shots` 基线）。
- 待实机确认：方案「未验证」中的跨平台字体、读屏、125%/150% 缩放、深色焦点环、简单模式实机确认。
- 既有测试已做静态同步（`test(desktop)` 提交）；若本地测试仍有个别断言因文案微调失败，按新行为修正测试断言，不要放宽实现。
- 二次 Review 修复（后续提交）：运行中的代理浏览器不再用系统浏览器打开；接管芯片按 `resourceTUN.View()` 生命周期区分已生效/切换中/部分生效/未生效；应用接管说明改为按网关授权网段与域名；Web 服务主操作直接进入打开网站流程；服务不完整区分可重试与容量截断；失败汇总改用结构化路由定位并改为「最近 N 条访问失败」；简单模式多接入点隐藏统一入口；去除重复在线计数与详情重复字段；Windows 助手文案改为「首次使用需授权」；本机项目改用类型图标；截图测试支持独立输出目录。
- 后续 review 修复：全局补齐 `.SingleLine().Ellipsis("…")`（长 URL/名称不再换行撑高行）；目录不完整/截断时搜索无结果也显示「没有匹配」；接管芯片删除分叉的纯函数测试、改为直接测生产 `appCaptureState`/`captureRuntimeState`；关闭清理失败超过宽限后仍保持「不使用 · 清理未完成」；常用入口去掉重复的常用网站并固定卡片高度；「添加网站收藏」移到收藏区标题右侧；次要按钮改无描边并扁平化设置分组。
- Review 收尾优化：删除 `vDivider` 与 `recentFailures`/`recentFailuresFor` 死代码；简单模式首屏只把名称区域做成编辑按钮，连接动作改为兄弟控件；探测结果内部前缀改为 `OK\t`/`FAIL\t`；圆点统一走 `dotMark`，非测试代码不再保留数字圆角。

## 风险与回滚

- **T1.5 边框拆分**：`.Border(1, t.Border)` 的 16 处里混有面板与控件，需逐个归类；判错会让按钮变重或面板变重。回滚方式：单提交 revert。
- **T1.2/T2.3 交互改动**：影响 `view_test.go` 的既有断言；先改实现再更新断言，不删除覆盖。
- **T3.1 字号批量替换**：行高变化会引起 720×520 溢出；按页分批、每批截图回归，问题批单独 revert。
- **未验证项**（跨平台字体、读屏、缩放、深色焦点环、简单模式）落地时按方案「未验证」逐项补实机记录，未实测不写“已支持”。
