package desktop

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"net"
	"strconv"
	"strings"
	"time"
)

// statusBanner reports connection state independently of DNS and TCP reachability.
func (a *app) statusBanner(c *ui.Context, views []vpn.View) {
	t := c.Theme()
	online, connecting, attention := 0, 0, 0
	for _, v := range views {
		switch v.State {
		case vpn.StateConnecting:
			connecting++
		case vpn.StateOnline:
			online++
			if pointNeedsAttention(v) {
				attention++
			}
		case vpn.StateError:
			attention++
		}
	}

	tone := t.TextMuted
	switch {
	case attention > 0 || connecting > 0:
		tone = t.Warning
	case online > 0:
		tone = t.Success
	}
	sysProxyOn := a.sysProxyOn.Load()
	ui.Column(c).Gap(8).Children(func() {
		if connecting > 0 || attention > 0 || sysProxyOn {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(4, 12).Radius(radiusCard).
				Background(t.Surface).Border(1, hairline(t)).Children(func() {
				ui.Row(c).Size(7, 7).Radius(3.5).Background(tone)
				if connecting > 0 {
					ui.Text(c, fmt.Sprintf("%d 个正在连接", connecting)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
				}
				if attention > 0 {
					ui.Text(c, fmt.Sprintf("%d 个需要处理", attention)).FontSize(fontSizeMeta).TextColor(t.Warning)
				}
				ui.Row(c).Grow(1)
				if sysProxyOn {
					ui.Text(c, "分流策略").FontSize(fontSizeMeta).TextColor(t.TextMuted)
					// 绑 app 字段而不是局部变量：局部变量每帧新地址，控件的展开
					// 状态与选中项都挂在这个指针上。真实配置变了（别处改过分流）
					// 就对齐回来；用户点选后 setRouting 同步落盘，下一帧会一致。
					if current := a.cfg.Settings.Routing.Label(); a.routingDraft != current {
						a.routingDraft = current
					}
					sel := ui.Select(c, &a.routingDraft, routingLabelStrings()).Width(104)
					if sel.Changed() {
						a.setRouting(routingFromLabel(a.routingDraft))
					}
				}
			})
		}
		a.failureSummary(c, views)
	})
}

// failureEntries 是最近失败汇总的唯一数据源：过滤在 LogBus 锁内完成，
// 不把 200 条日志连同 Route 指针每帧深拷贝一遍。
func (a *app) failureEntries() []vpn.LogEntry {
	return a.bus.TailMatching(4, func(e vpn.LogEntry) bool {
		return e.Source == vpn.AccessFail
	})
}

// failureTargetPoint 只用结构化路由证据把失败定位到接入点 ID；
// 名称相似或没有路由证据时返回空，由调用方进入访问日志，不猜测归属。
func (a *app) failureTargetPoint(views []vpn.View, fails []vpn.LogEntry) string {
	if len(fails) == 0 {
		return ""
	}
	// 摘要展示的是最新一条失败，归属也只能从这一条取证；往前翻会把
	// 「本地端口占用」错算到更早一次公司网关失败头上。
	r := fails[len(fails)-1].Route
	if r == nil {
		return ""
	}
	ids := make(map[string]bool, len(views))
	for _, v := range views {
		if v.ID != "" {
			ids[v.ID] = true
		}
	}
	match := func(id string) string {
		id = strings.TrimSpace(id)
		if id != "" && ids[id] {
			return id
		}
		return ""
	}
	if id := match(r.Actual); id != "" {
		return id
	}
	candidates := make(map[string]bool)
	add := func(id string) {
		if id = match(id); id != "" {
			candidates[id] = true
		}
	}
	for _, owner := range strings.Split(r.Planned, ",") {
		add(owner)
	}
	for _, part := range strings.Split(r.RuleID, ";") {
		part = strings.TrimSpace(part)
		id, _, ok := strings.Cut(part, "/")
		if !ok {
			continue
		}
		add(id)
	}
	if len(candidates) == 1 {
		for id := range candidates {
			return id
		}
	}
	return ""
}

// failureSummaryRow 把多条失败收成一条可点击的摘要，整条是一个 ButtonBase，
// 内部只有文字，避免嵌套可点区域。
func (a *app) failureSummaryRow(c *ui.Context, fails []vpn.LogEntry, onOpen func()) {
	if len(fails) == 0 || onOpen == nil {
		return
	}
	t := c.Theme()
	reason := strings.TrimSpace(fails[len(fails)-1].Line)
	if reason == "" {
		reason = "查看访问日志了解详情"
	}
	title := fmt.Sprintf("最近 %d 条访问失败", len(fails))
	row := ui.ButtonBase(c).Padding(8, 12).Radius(radiusCard).Background(t.Surface).
		Border(1, hairline(t)).AlignItems(ui.Center).Gap(8).
		Label(title + "：" + reason + "，查看并处理").Cursor(ui.CursorPointer)
	if row.Pressed() {
		row = row.Background(t.SurfacePressed)
	} else if row.Hovered() {
		row = row.Background(t.SurfaceHover)
	}
	row.Children(func() {
		ui.Row(c).Size(7, 7).Radius(3.5).Background(t.Warning)
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(fontSizeBody).Bold()
			ui.Text(c, reason).FontSize(fontSizeMeta).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Tooltip(reason)
		})
		ui.Text(c, "查看并处理").FontSize(fontSizeMeta).TextColor(t.Accent)
	})
	if row.Clicked() {
		onOpen()
	}
}

// failureSummary 把失败汇总成一条可点击的「最近 N 条访问失败」：
// 有结构化路由证据时定位到对应行，否则进入访问日志排查。
func (a *app) failureSummary(c *ui.Context, views []vpn.View) {
	fails := a.failureEntries()
	if len(fails) == 0 {
		return
	}
	target := a.failureTargetPoint(views, fails)
	a.failureSummaryRow(c, fails, func() {
		if target != "" {
			a.revealPointID = target
			a.goTab(0)
			return
		}
		a.openLogs(logCategoryAccess)
	})
}

// recentFailures 保留入口供单独渲染或旧调用使用；接入点页改由顶部摘要呈现。
func (a *app) recentFailures(c *ui.Context) {
	a.recentFailuresFor(c, func() { a.openLogs(logCategoryAccess) })
}

// recentFailuresFor 是同一块摘要的可换动作版本。
func (a *app) recentFailuresFor(c *ui.Context, onOpen func()) {
	a.failureSummaryRow(c, a.failureEntries(), onOpen)
}

func (a *app) emptyState(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Padding(32).Gap(12).Center().Radius(radiusCard).
		Border(1, hairline(t)).Background(t.Surface).Children(func() {
		ui.Text(c, "还没有接入点").FontSize(fontSizeTitle).Bold()
		ui.Text(c, "添加 EasyConnect / aTrust 服务器地址、用户名和密码，连接后启动代理浏览器。").FontSize(fontSizeBody).
			TextColor(t.TextMuted).Wrap().MaxWidth(460)
		ui.Text(c, "多个接入点可以填同一账号的不同网关，也可以填不同账号。").
			FontSize(fontSizeBody).TextColor(t.TextMuted).Wrap().MaxWidth(460)
		joinHint := a.relayJoinLicenseHint()
		ui.Row(c).Gap(8).Children(func() {
			if ui.PrimaryButton(c, "添加第一个接入点").Clicked() {
				a.openNewEditor()
			}
			if ui.Button(c, "导入同事分享").FontSize(fontSizeMeta).Disabled(joinHint != "").Clicked() {
				a.openRelayImport()
			}
			// 首次使用的人一定停在这个空状态：使用说明的入口放这里，一步就能点到，
			// 不用先去设置页找，也不用启动时抢焦点弹浏览器。
			if ui.Button(c, "使用说明").FontSize(fontSizeMeta).Clicked() {
				a.openQuickstart()
			}
		})
		if joinHint != "" {
			ui.Text(c, joinHint).FontSize(fontSizeMeta).TextColor(t.Warning).Wrap().MaxWidth(460)
		}
	})
}

func (a *app) openPointDetail(v vpn.View) {
	a.pointDetailID = v.ID
	a.pointDetailSnapshot = v
	a.pointDetailOpen = true
	a.invalidate()
}

func (a *app) pointDetailView() (vpn.View, bool) {
	if a.pointDetailID == "" {
		return vpn.View{}, false
	}
	if v, ok := a.mgr.View(a.pointDetailID); ok {
		return v, true
	}
	if a.pointDetailSnapshot.ID == a.pointDetailID {
		return a.pointDetailSnapshot, true
	}
	if p := a.cfg.Find(a.pointDetailID); p != nil {
		return vpn.View{
			ID: p.ID, Name: p.Name, Protocol: p.Protocol,
			Server: p.Server, Port: p.Port, Username: p.Username,
			AuthMode: p.AuthMode, SocksPort: p.SocksPort, InPool: p.InPool,
		}, true
	}
	return vpn.View{}, false
}

func (a *app) pointDetailModal(c *ui.Context) {
	v, ok := a.pointDetailView()
	if !ok {
		a.pointDetailOpen = false
		return
	}
	t := c.Theme()
	state := v.State.Label()
	if v.RetryPending {
		state += " · 等待重连"
	}
	proxy := a.pointProxy(v)
	if proxy == "" {
		proxy = "—"
	}
	ui.Column(c).Width(a.dialogWidth(dialogRegular)).Gap(12).Children(func() {
		dialogHeader(c, "连接详情", v.Name)
		ui.Scroll(c).MaxHeight(a.dialogBodyMaxHeight()).ScrollbarInsets(6, 2, 6, 0).Children(func() {
			ui.Column(c).Gap(8).Children(func() {
				if v.Error != "" {
					ui.Text(c, v.Error).FontSize(fontSizeMeta).TextColor(t.Danger).Wrap()
				}
				pointAlerts(c, v)
				ui.Row(c).GapX(16).GapY(4).Wrap().Children(func() {
					meta(c, t, "名称", v.Name)
					meta(c, t, "地址", addrOf(v))
					meta(c, t, "状态", state)
					meta(c, t, "协议", protocolLabel(v.Protocol))
					if !a.simpleMode() {
						meta(c, t, "代理地址", proxy)
					}
					if v.Username != "" {
						meta(c, t, "账号", v.Username)
					}
				})
				a.pointFacts(c, v)
			})
		})
		dialogFooter(c, func() {
			ui.Row(c).Grow(1)
			if ui.Button(c, "关闭").Label("关闭连接详情").FontSize(fontSizeMeta).Clicked() {
				a.pointDetailOpen = false
			}
		})
	})
}

// pointProxy 返回这个接入点可用的本地代理地址；拿不到时返回空字符串，
// 调用方据此显示占位符而不是编造地址。
func (a *app) pointProxy(v vpn.View) string {
	if proxy := a.proxyFor(v.ID); proxy != "" {
		return proxy
	}
	if !a.simpleMode() && v.SocksPort > 0 {
		host := a.cfg.Settings.ListenHost
		if host == "" {
			host = "127.0.0.1"
		}
		return displayAddr(net.JoinHostPort(host, strconv.Itoa(v.SocksPort)))
	}
	return ""
}

func pointLatencyLabel(v vpn.View) string {
	if v.Latency >= time.Millisecond {
		return v.Latency.Round(time.Millisecond).String()
	}
	return "—"
}

func (a *app) pointCard(c *ui.Context, v vpn.View) {
	t := c.Theme()
	card := ui.Column(c).Key("point:"+v.ID).Padding(12, 16).Gap(4).Radius(radiusCard)
	if v.State == vpn.StateOnline {
		// 当前会话用 3px 左侧内描边标出，保持克制。
		card = card.BorderWidth(0, 0, 0, 3).BorderColor(t.Success)
	}
	if a.revealPointID == v.ID {
		card.ScrollIntoView()
		a.revealPointID = ""
	}
	card.Children(func() {
		a.pointCardRow(c, v)
		if v.State == vpn.StateOnline {
			a.pointEvidence(c, v)
		}
		a.pointCardNotice(c, v)
	})
}

func (a *app) pointCardRow(c *ui.Context, v vpn.View) {
	t := c.Theme()
	addr := addrOf(v)
	if !a.simpleMode() {
		if sub := a.subtitleOf(v); sub != "" {
			addr += " · " + sub
		}
	}
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		open := ui.ButtonBase(c).Grow(1).MinWidth(0).Padding(4, 8).Radius(radiusControl).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Label("打开连接详情 " + v.Name).Tooltip("连接详情")
		if open.Pressed() {
			open = open.Background(t.SurfacePressed)
		} else if open.Hovered() {
			open = open.Background(t.SurfaceHover)
		}
		open.Children(func() {
			ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, v.Name).FontSize(fontSizeSection).Bold().SingleLine().Ellipsis("…").Tooltip(v.Name)
				ui.Text(c, addr).Font("monospace").FontSize(fontSizeMeta).
					TextColor(t.TextMuted).SingleLine().Ellipsis("…").Tooltip(addr)
			})
		})
		if open.Clicked() {
			a.openPointDetail(v)
		}
		if v.RetryPending {
			stateBadge(c, "等待重连", t.Warning)
		} else {
			stateBadge(c, v.State.Label(), stateColor(t, v.State))
		}
		a.pointAction(c, v)
		a.pointMoreMenu(c, v)
	})
}

func (a *app) pointMoreMenu(c *ui.Context, v vpn.View) {
	addr := addrOf(v)
	ui.PopoverMenuButton(c, "更多", func(m *ui.Menu) {
		if m.Item("编辑配置").Chosen() {
			a.openEditor(v)
		}
		if a.libraryCommands() != nil {
			pinned := a.librarySnapshot().IsPinned(v.ID)
			label := "置顶"
			if pinned {
				label = "取消置顶"
			}
			if m.Item(label).Chosen() {
				a.pinPoint(v.ID, !pinned)
			}
		}
		if m.Item("复制地址").Chosen() {
			a.copyText(addr)
		}
	}).Label("更多操作 " + v.Name).Tooltip("更多操作").FontSize(fontSizeMeta)
}

func (a *app) pointEvidence(c *ui.Context, v vpn.View) {
	t := c.Theme()
	tunnel := v.ClientIP
	if tunnel == "" {
		tunnel = "—"
	}
	ui.Row(c).GapX(16).GapY(4).Wrap().Padding(2, 0).Children(func() {
		meta(c, t, "隧道地址", tunnel)
		if !a.simpleMode() {
			proxy := a.pointProxy(v)
			if proxy == "" {
				proxy = "—"
			}
			meta(c, t, "接入点代理", proxy)
		}
		meta(c, t, "拨号延迟", pointLatencyLabel(v))
	})
}

func (a *app) pointCardNotice(c *ui.Context, v vpn.View) {
	t := c.Theme()
	if v.State == vpn.StateError && v.Error != "" {
		ui.Text(c, v.Error).FontSize(fontSizeMeta).TextColor(t.Danger).SingleLine().Ellipsis("…").Tooltip(v.Error)
	} else if v.State == vpn.StateOnline {
		switch {
		case v.MonitorOn && v.Alive == "无法确认":
			message := "暂时无法确认会话"
			if v.AliveErr != "" {
				message += " · " + v.AliveErr
			}
			ui.Text(c, message).FontSize(fontSizeMeta).TextColor(t.Warning).SingleLine().Ellipsis("…").Tooltip(message)
		case pointNeedsAttention(v):
			ui.Text(c, "连接异常 · 打开连接详情").FontSize(fontSizeMeta).TextColor(t.Warning)
		}
	}
}

func (a *app) pointHeading(c *ui.Context, v vpn.View) {
	t := c.Theme()
	addr := addrOf(v)
	if !a.simpleMode() {
		if sub := a.subtitleOf(v); sub != "" {
			addr += " · " + sub
		}
	}
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, v.Name).FontSize(fontSizeSection).Bold().SingleLine().Ellipsis("…").Tooltip(v.Name)
			ui.Text(c, addr).Font("monospace").FontSize(fontSizeMeta).
				TextColor(t.TextMuted).SingleLine().Ellipsis("…").Tooltip(addr)
		})
		if v.RetryPending {
			stateBadge(c, "等待重连", t.Warning)
		} else {
			stateBadge(c, v.State.Label(), stateColor(t, v.State))
		}
		a.pointAction(c, v)
	})
	if v.State == vpn.StateError && v.Error != "" {
		ui.Text(c, v.Error).FontSize(fontSizeMeta).TextColor(t.Danger).SingleLine().Ellipsis("…").Tooltip(v.Error)
	} else if v.State == vpn.StateOnline {
		switch {
		case v.MonitorOn && v.Alive == "无法确认":
			message := "暂时无法确认会话"
			if v.AliveErr != "" {
				message += " · " + v.AliveErr
			}
			ui.Text(c, message).FontSize(fontSizeMeta).TextColor(t.Warning).SingleLine().Ellipsis("…").Tooltip(message)
		case pointNeedsAttention(v):
			ui.Text(c, "连接异常 · 点击卡片查看详情").FontSize(fontSizeMeta).TextColor(t.Warning)
		}
	}
}

func pointNeedsAttention(v vpn.View) bool {
	return v.TunnelState != "" || (v.MonitorOn && (v.Alive == "已失效" || v.Alive == "无法确认")) ||
		v.DNSProbe.State == "failed" || v.TCPProbe.State == "failed"
}

func pointAlerts(c *ui.Context, v vpn.View) {
	t := c.Theme()
	if v.TunnelState != "" {
		colour := t.Warning
		label := "隧道保活探测失败"
		if v.TunnelFails > 0 {
			label += "（" + strconv.Itoa(v.TunnelFails) + " 次）"
		}
		if v.TunnelState == "dead" {
			colour = t.Danger
			label = "隧道已失效"
		}
		text := label
		if v.TunnelErr != "" {
			text += "：" + v.TunnelErr
		}
		ui.Text(c, text).FontSize(fontSizeBody).TextColor(colour).Wrap()
	}
	if v.DNSProbe.State == "failed" {
		ui.Text(c, healthProbeText("DNS", v.DNSProbe)).FontSize(fontSizeMeta).TextColor(t.Warning).Wrap()
	}
	if v.TCPProbe.State == "failed" {
		ui.Text(c, healthProbeText("TCP", v.TCPProbe)).FontSize(fontSizeMeta).TextColor(t.Warning).Wrap()
	}
}

func (a *app) pointFacts(c *ui.Context, v vpn.View) {
	t := c.Theme()
	ui.Row(c).GapX(16).GapY(4).Wrap().Children(func() {
		if v.ClientIP != "" {
			meta(c, t, "隧道 IP", v.ClientIP)
		}
		meta(c, t, "连接", fmt.Sprintf("%d 当前 / %d 累计", v.Active, v.Total))
		if len(v.Apps) > 0 {
			meta(c, t, "应用", fmt.Sprintf("%d 个", len(v.Apps)))
		}
		if v.Latency >= time.Millisecond {
			meta(c, t, "拨号延迟", v.Latency.Round(time.Millisecond).String())
		} else if v.LoginDuration >= time.Millisecond {
			meta(c, t, "登录耗时", v.LoginDuration.Round(time.Millisecond).String())
		}
		if v.Failed > 0 {
			meta(c, t, "失败", fmt.Sprintf("%d 次", v.Failed))
		}
		if v.InPool && !a.simpleMode() {
			meta(c, t, "统一入口", "参与分流")
		}
		if v.MonitorOn {
			state := v.Alive
			if state == "" {
				state = "待检测"
			}
			tone := t.TextMuted
			switch state {
			case "有效":
				tone = t.Success
			case "已失效":
				tone = t.Danger
			case "无法确认":
				tone = t.Warning
			}
			ui.Text(c, "会话监测："+state).FontSize(fontSizeMeta).TextColor(tone).Tooltip(v.AliveErr)
		}
		for _, probe := range []struct {
			kind   string
			result vpn.ProbeResult
		}{{"DNS", v.DNSProbe}, {"TCP", v.TCPProbe}} {
			if probe.result.State != "failed" {
				ui.Text(c, healthProbeText(probe.kind, probe.result)).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
			}
		}
	})
	if summary := vpn.NodeSummary(v); len(summary) > 0 {
		line := "节点组 " + strings.Join(summary, " · ")
		ui.Text(c, line).FontSize(fontSizeMeta).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Tooltip(line)
	}
}

// disconnectPoint 停掉这个接入点上的本机项目再断开隧道：顺序不能反，
// 先断隧道会让还在跑的项目变成一堆失败日志。
func (a *app) disconnectPoint(id string) {
	go func() {
		a.localLife.Lock()
		defer a.localLife.Unlock()
		if a.local != nil {
			a.local.StopPoint(id)
		}
		a.mgr.Disconnect(id)
	}()
}

func (a *app) pointAction(c *ui.Context, v vpn.View) {
	switch v.State {
	case vpn.StateOnline:
		if ui.PrimaryButton(c, "代理浏览器").Label("代理浏览器 " + v.Name).FontSize(fontSizeMeta).Clicked() {
			if err := openProxyBrowser(a.proxyFor(v.ID), "about:blank"); err != nil {
				a.setToast(err.Error())
			}
		}
		if ui.Button(c, "断开").Label("断开 " + v.Name).FontSize(fontSizeMeta).Clicked() {
			a.disconnectPoint(v.ID)
		}
	case vpn.StateConnecting:
		if ui.Button(c, "取消").Label("取消 " + v.Name).FontSize(fontSizeMeta).Clicked() {
			go func() { _ = a.mgr.DisconnectAt(v.ID, v.Generation) }()
		}
	default:
		label := "登录"
		if v.RetryPending {
			label = "立即重连"
			if ui.Button(c, "取消重连").Label("取消重连 " + v.Name).FontSize(fontSizeMeta).Clicked() {
				go func() { _ = a.mgr.DisconnectAt(v.ID, v.Generation) }()
			}
		}
		// One button, and the configured auth mode decides what it does:
		// password logs in by itself, WeCom opens the QR popup, single
		// sign-on needs the browser.
		if ui.PrimaryButton(c, label).Label(label + " " + v.Name).FontSize(fontSizeMeta).Clicked() {
			a.appLogf("登录点击：%s（%s）", v.Name, v.ID)
			_ = a.mgr.ConnectAt(v.ID, v.Generation)
		}
	}
}

// stateBadge draws a status as a tinted pill: the same hue as
// the status dot, at a tenth of its strength, so it never shouts.
func stateBadge(c *ui.Context, label string, colour ui.Color) {
	t := c.Theme()
	ui.Badge(c, label).
		Background(t.Surface.Mix(colour, 0.14)).
		TextColor(colour)
}

func stateColor(t *ui.Theme, state vpn.State) ui.Color {
	switch state {
	case vpn.StateOnline:
		return t.Success
	case vpn.StateConnecting:
		return t.Warning
	case vpn.StateError:
		return t.Danger
	default:
		return t.TextMuted
	}
}

func addrOf(v vpn.View) string {
	// A LAN relay node is reached as host:port over the share protocol, not as
	// an https:// gateway address; showing the latter would be wrong.
	if v.Protocol == model.ProtocolLANRelay {
		return net.JoinHostPort(v.Server, strconv.Itoa(v.Port))
	}
	return model.FormatAccessAddress(v.Server, v.Port)
}

func (a *app) subtitleOf(v vpn.View) string {
	parts := []string{}
	switch model.AuthMode(v.AuthMode) {
	case model.AuthModeAuto:
		parts = append(parts, "自动识别（旧）")
	case model.AuthModeWeCom:
		parts = append(parts, "企业微信弹窗登录")
	case model.AuthModeSSO:
		parts = append(parts, "单点登录（浏览器）")
	default:
		if v.Username != "" {
			user := v.Username
			if v.LoginDomain != "" {
				user += "@" + v.LoginDomain
			}
			parts = append(parts, user)
		}
	}
	// 简单模式只有一个代理地址，独立端口连提都不用提。
	if v.AutoConnect {
		parts = append(parts, "启动时自动登录")
	}
	return strings.Join(parts, " · ")
}

func displayAddr(addr string) string {
	return strings.Replace(addr, "0.0.0.0", "127.0.0.1", 1)
}
