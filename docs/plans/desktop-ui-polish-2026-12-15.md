# 桌面端界面精修方案（三轮）

日期：2026-12-15。范围仅 PC 桌面端（`internal/desktop`，Go + MyGo 原生控件）。
状态：**已按实现计划落地并完成后续收尾优化（代码已提交，未 push）**；构建、完整单测与 `build/shots-new` 截图回归已在本机通过，实机读屏、缩放与跨平台项仍待核实（见实现计划「实施记录」）。原型见
[docs/prototypes/desktop-ui-redesign/](../prototypes/desktop-ui-redesign/index.html)。
实现计划与任务拆分：[desktop-ui-polish-2026-12-15-impl.md](desktop-ui-polish-2026-12-15-impl.md)。

本文合并两次评审的结论：一次基于代码与 `build/shots` 截图的审计，一次对
`view.go`/`shell_launcher.go`/`apps_view.go`/`localapps.go`/`settings_view.go`/
`widgets.go`/`theme_soft.go`/`pagenav.go`/`capture_chip.go` 的复核。每条结论标出
代码位置，未能核实的一律列入「未验证」。

## 依据（已核实的代码事实）

| 事实 | 出处 |
|---|---|
| `ui.Row(...).OnClick` 只置 `flagClickable`，不置 `flagFocusable`：不能 Tab 聚焦、不被识别为按钮角色 | `mygo@v0.7.3/ui/actions.go:35`、`ui/access.go:174`、`ui/access.go:470-478` |
| `ui.ButtonBase` 为 `Focusable + clickable|hover`，`Clicked()` 同时响应指针、Enter、Space；`Focusable()/Role()/Label()` 均为公开 API | `mygo@v0.7.3/ui/base.go:24-28`、`ui/api_gen.go` |
| 顶栏接管胶囊的绿灯取自 `online > 0`，文字却是接管方式，二者不是同一事实 | [capture_chip.go:37-44](../../internal/desktop/capture_chip.go) |
| `captureReady(mode)` 只校验前置条件（统一入口在听 / 有在线 aTrust 点 / 有在线点），**不等于该方式正在生效**；是否生效要读各档运行时标志：`sysProxyOn`（系统代理）、`tunOn`/`tunPending`（全局 TUN）、`resourceTUNActive()`（应用接管） | [capture_mode.go:50](../../internal/desktop/capture_mode.go)、[app.go:231](../../internal/desktop/app.go)、[auto_capture.go:124](../../internal/desktop/auto_capture.go) |
| `ui.Theme` 没有独立输入框边框字段：`TextInput` 与 `ui.Divider` 共用 `t.Border`；`Element.Border()` 是覆盖式属性设置 | `mygo@v0.7.3/ui/textinput.go:18`、`ui/widgets.go:41`、`ui/element.go:1093` |
| `localPointOnline` 只返回 `(bool, 接入点名)`，接入点已删的状态被塞进名称字符串，调用方无法结构化区分「离线」与「已删」 | [localapps.go:265-277](../../internal/desktop/localapps.go) |
| `groupBar` 两处调用的 `trailing` 都是 nil，整行改 `ButtonBase` 不会嵌套按钮 | [apps_view.go:158](../../internal/desktop/apps_view.go)、[localapps.go:208](../../internal/desktop/localapps.go) |
| 离线项目仍渲染蓝色「启动」，点击后才 toast | [localapps.go:240-244](../../internal/desktop/localapps.go) |
| `iconButton` 热区 = 15 图标 + 两侧 4 padding ≈ 23×23 DIP，且只有 Tooltip 没有无障碍名 | [widgets.go:17](../../internal/desktop/widgets.go) |
| Windows 助手说明是整段 11px 长句 | [helper_setup_windows.go:8](../../internal/desktop/helper_setup_windows.go) |
| 样式基准注释与实现已漂移（声明 4 档圆角，实现 11 档；字号 9 档，11px 占 292 处） | [view.go:15-27](../../internal/desktop/view.go)、`rg -o 'FontSize\([0-9.]+\)'` 统计 |

### 浅色主题对比度（实算，目标：普通小字号 ≥ 4.5:1，表单边框 ≥ 3:1）

| 主题 | 对 Surface 失败项 | 对 Background 失败项 |
|---|---|---|
| 经典蓝白 浅 | warning 4.10 | muted 4.48 |
| 极客森绿 浅 | muted 4.31、warning 4.39、danger 4.43 | muted 4.00 |
| 柔和紫灰 浅 | warning 3.95、success 4.14 | accent 4.42 |
| 三套 | `t.Border` 对 Surface 仅 1.22–1.38（表单控件边界不达 3:1） | — |

深色三套在同一批文本角色上均 ≥ 5.1，通过（最低为紫灰深色 `muted` 对 Surface 5.18、`danger` 5.38）。参考取值（已验算）：浅色
`muted #5a6675`、`warning #8a5c0a`、`danger #b03a4e`、`success #1f7a55`、
`accent #2563eb`、`borderInput #7e8a99`；深色 `borderInput #68707d`。

## 第一轮 · 可用性

| # | 文件 | 改动 | 验收 |
|---|---|---|---|
| 1 | `capture_chip.go` | 拆开两件事：圆点只表连接（`online > 0`），文字为「接管方式 + 生效后缀」。后缀读**对应档位的运行时标志**：系统代理看 `sysProxyOn.Load()`，全局 TUN 看 `tunOn.Load()`/`tunPending.Load()`，应用接管看 `resourceTUNActive()`；`captureReady(mode)` 只用于判断「前置不满足 → 未生效」。四态：`已生效` / `切换中…` / `未生效` / `不使用`。chip 改 `ButtonBase`，补 `Label`，`▾` 换 SVG | 四态 × 四档的状态测试（生效标志与 `captureReady` 分别覆盖） |
| 2 | `widgets.go` | `iconButton` 改 `ui.ButtonBase` + `Size(32,32)` + `Label`（同时作 Tooltip），图标 16×16；`groupBar` 整行改 `ButtonBase` + `Label(折叠/展开 + 名称)` + 焦点样式（两处 `trailing` 均为 nil，不会嵌套按钮） | 键盘 Tab 可达、Enter/Space 触发、读屏有名称 |
| 3 | `pagenav.go`、`appearance.go`、`dashboard_simple.go` | `pageNav` 分段、`themeCards`、`simpleHero`、`simpleSiteTiles` 磁贴：`Row.OnClick` → `ButtonBase` + `Label` + `Hovered()/Pressed()` | 仅用键盘完成切页、开设置、选主题 |
| 4 | `theme_soft.go` | 三套浅色按上表调 `muted/warning/danger/success/accent`；其余主题不动（紫灰保留，不作默认）。控件边框：**不能往 `ui.Theme` 加字段**（无此字段，`TextInput` 与 `ui.Divider` 共用 `t.Border`），改为把 `t.Border` 按控件描边取 ≥3:1（浅 `#7e8a99`、深 `#68707d`），再把 14 处 `ui.Divider` 与 16 处 `.Border(1, t.Border)` 面板边框换到新的 `palette.borderHairline`，保持发丝线观感（约 30 处改动，远少于 77 处输入调用点） | 对比度断言表进 `theme_test.go`（文本角色 ≥4.5、`t.Border` ≥3:1、hairline 不参与断言），浅深两套分别验收 |
| 5 | `localapps.go`、`helper_setup_windows.go` | **前置**：`localPointOnline` 改为返回三态（在线 / 离线 / 接入点已删），不再把「已删除」写进名称字符串，调用方才能分别给「去连接」与「重新选择接入点」。行内动作按状态给：接入点在线且未运行 → `启动`；接入点离线 → `去连接`（走 `goTab(0)` + `revealPointID`，沿用 `quickTiles` 的定位手法，不新增业务逻辑）；接入点已删 → `重新选择接入点`；启动中 → `取消`；运行中 → `停止`/`打开`；失败 → 保留原因 + `重试`。`VPN 未连接` 统一为 `接入点未连接`。Windows 助手长说明折成一行状态（未安装/已就绪/需要授权）+ 可展开 | 离线项目不再触发无效启动；`localapps_test.go` 覆盖每个状态对应动作 |

## 第二轮 · 信息层级

| # | 文件 | 改动 |
|---|---|---|
| 6 | `shell_launcher.go` | 保留「常用入口」但改为快捷动作（打开网站 / 代理浏览器 / 运行中项目），去掉其中重复的 `断开`/`连接`；连接管理收在接入点列表；在线数进顶部摘要行；失败汇总为可点击的「需要处理 N 项」并定位到异常接入点或日志；整卡点击进详情、编辑单独入口（拆开「查看连接详情」与「编辑配置」）；`置顶` 降为行内次级操作或收进更多菜单 |
| 7 | `apps_view.go`、`catalog_view.go` | Web 服务行主操作给 `打开`，隧道资源给 `连接方式`；启用/停用作为次级管理动作；`网络规则与诊断 / 启用所有 / 停用所有` 收进网关分组操作区的「管理」菜单（现状是 `groupBar` 之后另起一行，见 [apps_view.go:165-176](../../internal/desktop/apps_view.go)）；区分「正在更新」「加载不完整（可重试）」「确实没有服务」 |
| 8 | `widgets.go`、`view.go` | 首次出现的内部词（网关发布 / 本机项目 / 统一入口）配一句具体解释或 tooltip；删掉导航与 `pageBar` 重复的页标题；`envStrip` 的「统一入口」状态移进页面级状态摘要栏（只在接入点页出现，即原型 `.netbar`），页脚只留本机项目计数 |

## 第三轮 · 视觉统一

| # | 文件 | 改动 |
|---|---|---|
| 9 | 全部视图 | 字号 9 档收 6 档（12/13/14/15/18/20），优先把 292 处 11px 提到 12；间距归 4px 网格（现混 6/10/14/5/7/9）；圆角锁 4 档（8 控件 / 12 卡片 / 999 胶囊 / 点随尺寸）；图标统一 16px、1.5 描边，清掉 `▾ ▸ ✓ ● ＋` 文本字形与 fill 型 `refreshIcon`；数字统一等宽；去掉「点击卡片编辑」提示与唯一一处感叹号。**分批**：先按页面把 11px 批量提到 12 并每批跑截图回归，`10/17/18/22` 单独处理；三轮各自独立提交，不混 diff |
| 10 | `view.go`、截图回归 | 更新样式基准注释；重跑 `EASYCONNECT_SHOTS=1 go test -run TestLayoutShots ./internal/desktop` 与 35 张现存截图逐张比对，补 720×520 与 125%/150% 缩放可见性验证 |

## 明确不做

- 不删紫灰主题，也不因 unslop 的「禁紫」规则改动品牌色；只把浅色 `accent` 压到 ≥4.5。
- 不新增插画或统计来填满留白。
- 不在第一轮做「连接并启动」（涉及认证、取消、异步衔接，需单独设计与测试）。
- 不套用网站技能里的 Hero、照片、滚动动画、玻璃/噪点等装饰。

## 未验证（落地前需实机确认）

- macOS / Linux 的中文字形与回退（现有截图仅 Windows 渲染）。
- 真实读屏下的控件命名与角色播报。
- 125% / 150% 界面缩放下关键操作是否仍完整可见。
- 深色主题下 `t.Focus`（accent 32% 透明）焦点环是否足够可见。
- 简单模式（单接入点）未在原型覆盖，需单独截图验收。
- 模态焦点：mygo Modal 打开时主区是否 `inert`、关闭后焦点是否回到触发控件、Tab 是否限制在弹窗内（原型与 AI 原型都按此实现，落地前需实测）。

## 参考 AI 原型的取舍

对照 `build/prototypes/connect-hub-desktop.html`（交互原型，含 `check.cjs` 断言）：

- **采纳（并入第二轮 / 第三轮）**：页面级状态摘要栏（连接状态 + 统一入口地址 + 接管方式带后缀）；已连接行就地展开证据（隧道地址 / 接入点代理 / 拨号延迟，字段来源 `vpn.View.Latency` 等现有值）并用 3px 内描边标记当前会话；行名做成独立按钮、右侧动作独立（整行不再可点，详情与编辑分开）；错误提示给「查看并处理」并进入可修复对话框（如改本地端口）；本机项目行首用类型图标替代哈希字母色块；隧道资源主操作措辞用「连接方式」。
- **不采纳**：顶栏的刷新与主题切换图标按钮（语义不明，主题切换属于设置）；未连接行的「…」更多菜单（无内容）；三列卡片式常用网站（占位大、窄窗挤压）；设置分区改横向标签页（现有纵向导航已够，保持不动）。
- **验收借鉴**：只保留键盘即可完成切页与弹窗操作；弹窗打开时主区域 `inert`、关闭后焦点回到触发控件、Esc 关闭、Tab 在弹窗内循环；在 1024 / 720 / 390 / 320 宽度下断言所有控件不越界。
