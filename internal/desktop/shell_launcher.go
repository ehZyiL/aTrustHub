package desktop

import (
	"fmt"
	"sort"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// tileAction 是快捷入口上的就地操作。
type tileAction struct {
	label string
	run   func()
}

type quickTile struct {
	label  string
	hint   string
	status string
	open   func()
	action tileAction
}

// quickTiles 只列快捷动作：打开网站、代理浏览器和运行中项目。
// 连接/断开属于接入点行内动作，不在快捷入口重复。
func (a *app) quickTiles() []quickTile {
	var tiles []quickTile
	if a.libraryCommands() != nil {
		for _, item := range commonWebsiteItems(a.librarySnapshot()) {
			if len(tiles) >= siteTileLimit {
				break
			}
			it := item
			tiles = append(tiles, quickTile{
				label:  it.Name,
				hint:   it.URL,
				status: "网站",
				open:   func() { a.libraryOpening = siteOpenDraft{open: true, item: it} },
			})
		}
	}
	d := a.librarySnapshot()
	for _, v := range orderedPointViews(a.mgr.Views(), d) {
		if v.State != vpn.StateOnline && !d.IsPinned(v.ID) {
			continue
		}
		id := v.ID
		name := v.Name
		tile := quickTile{
			label:  name,
			hint:   protocolLabel(v.Protocol),
			status: v.State.Label(),
			open: func() {
				a.revealPointID = id
				a.goTab(0)
			},
		}
		switch v.State {
		case vpn.StateOnline:
			tile.action = tileAction{label: "代理浏览器", run: func() {
				if err := openProxyBrowser(a.proxyFor(id), "about:blank"); err != nil {
					a.setToast(err.Error())
				}
			}}
		case vpn.StateConnecting:
			tile.status = "处理中"
		}
		tiles = append(tiles, tile)
	}
	for _, app := range a.cfg.LocalApps {
		view := a.localView(app.ID)
		if !view.Running {
			continue
		}
		appID := app.ID
		appName := app.Name
		tile := quickTile{
			label:  appName,
			hint:   localModeLabel(app.Mode),
			status: "运行中",
			open:   func() { a.goTab(3) },
		}
		// 浏览器在独立窗口里关。
		if app.Mode != model.LocalAppBrowser {
			tile.action = tileAction{
				label: "停止",
				run:   func() { go func() { _ = a.local.Stop(appID) }() },
			}
		}
		tiles = append(tiles, tile)
	}
	return tiles
}

// quickLaunch includes explicitly pinned offline points.
func quickLaunch(c *ui.Context, tiles []quickTile) {
	if len(tiles) == 0 {
		return
	}
	t := c.Theme()
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "常用入口").FontSize(fontSizeBody).Bold().TextColor(t.Text)
		ui.Row(c).GapX(8).GapY(8).Wrap().Children(func() {
			for _, tile := range tiles {
				quickEntry(c, tile)
			}
		})
	})
}

func quickEntry(c *ui.Context, tile quickTile) {
	t := c.Theme()
	ui.Row(c).Width(248).Radius(radiusCard).Background(t.Surface).Border(1, hairline(t)).
		AlignItems(ui.Center).Children(func() {
		open := ui.ButtonBase(c).Grow(1).MinWidth(0).Padding(8, 12).Gap(8).
			Radius(radiusControl).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Label("打开常用入口 " + tile.label).Tooltip(tile.label)
		if open.Hovered() || open.Pressed() {
			open.Background(t.SurfaceHover)
		}
		open.Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, tile.label).FontSize(fontSizeBody).Bold().Ellipsis("…")
				ui.Text(c, tile.hint).FontSize(fontSizeMeta).TextColor(t.TextMuted).Ellipsis("…")
			})
			color := t.TextMuted
			if tile.status == vpn.StateOnline.Label() || tile.status == "运行中" {
				color = t.Success
			}
			stateBadge(c, tile.status, color)
		})
		if open.Clicked() {
			tile.open()
		}
		if action := tile.action; action.run != nil {
			ui.Row(c).Padding(0, 8, 0, 0).Children(func() {
				if ui.Button(c, action.label).Label("常用入口：" + action.label + " " + tile.label).FontSize(fontSizeMeta).Clicked() {
					action.run()
				}
			})
		}
	})
}

// useProtocolGroups 决定要不要按协议分组：接入点很少、且只有一个协议时，
// 一个组头只挂一两张卡片反而琐碎，这时直接平铺。
func useProtocolGroups(views []vpn.View) bool {
	if len(views) <= 2 {
		for _, v := range views {
			if v.Protocol != views[0].Protocol {
				return true
			}
		}
		return false
	}
	return true
}

// pointsPanel 是一块发丝分隔的列表面板。
func (a *app) pointsPanel(c *ui.Context, views []vpn.View) {
	t := c.Theme()
	panel := ui.Column(c).Radius(radiusCard).Background(t.Surface).Border(1, hairline(t))
	panel.Children(func() {
		for i, v := range views {
			if i > 0 {
				divider(c)
			}
			a.pointCard(c, v)
		}
	})
}

// groupedPoints 把接入点按协议分组；入口很少时退化成一块平铺列表。
func (a *app) groupedPoints(c *ui.Context, views []vpn.View) {
	d := a.librarySnapshot()
	views = orderedPointViews(views, d)
	count := 0
	for count < len(views) && d.IsPinned(views[count].ID) {
		count++
	}
	if count > 0 {
		ui.Text(c, "已置顶").FontSize(fontSizeMeta).Bold().TextColor(c.Theme().TextMuted)
		a.pointsPanel(c, views[:count])
		views = views[count:]
		if len(views) == 0 {
			return
		}
	}
	if !useProtocolGroups(views) {
		a.pointsPanel(c, views)
		return
	}
	t := c.Theme()
	byProto := map[string][]vpn.View{}
	for _, v := range views {
		byProto[v.Protocol] = append(byProto[v.Protocol], v)
	}
	protos := make([]string, 0, len(byProto))
	for p := range byProto {
		protos = append(protos, p)
	}
	sort.Strings(protos)
	for _, proto := range protos {
		group := byProto[proto]
		label := "其他接入点"
		if proto != "" {
			label = protocolLabel(proto)
		}
		ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(4, 2).Children(func() {
			ui.Text(c, label).FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
			ui.Text(c, fmt.Sprintf("%d 个", len(group))).FontSize(fontSizeMeta).Font("monospace").TextColor(t.TextMuted)
		})
		a.pointsPanel(c, group)
	}
}

// envStrip 是页面底部的「运行环境」：只报本机项目运行数。
// 统一入口状态在接入点页的状态摘要栏里，页脚不再重复。
func (a *app) envStrip(c *ui.Context) {
	t := c.Theme()
	running := 0
	for _, p := range a.cfg.LocalApps {
		if a.localView(p.ID).Running {
			running++
		}
	}
	divider(c)
	ui.Row(c).AlignItems(ui.Center).Gap(12).Padding(2, 4).Children(func() {
		ui.Row(c).Grow(1)
		ui.Text(c, fmt.Sprintf("本机项目 %d 个运行中", running)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
	})
}

// pointSummaryConnectionText 把接入点计数换成摘要栏的一句状态。
func pointSummaryConnectionText(online, connecting, total int) string {
	switch {
	case connecting > 0:
		return fmt.Sprintf("%d 个在线，%d 个登录中", online, connecting)
	case online > 0:
		return fmt.Sprintf("%d 个接入点已连接", online)
	case total == 0:
		return "还没有接入点"
	default:
		return fmt.Sprintf("%d 个接入点未连接", total)
	}
}

// pointsSummaryBar 是接入点页专属的页面级状态摘要：连接状态、统一入口与接管方式。
// 只在接入点页出现，其它页面与设置页不重复这一栏。
func (a *app) pointsSummaryBar(c *ui.Context) {
	t := c.Theme()
	online, connecting, total := a.mgr.Counts()
	status := pointSummaryConnectionText(online, connecting, total)
	tone := t.TextMuted
	if connecting > 0 {
		tone = t.Warning
	} else if online > 0 {
		tone = t.Success
	}
	agg := a.mgr.Aggregate()
	listening := agg.Running && agg.Addr != ""
	ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(8, 12).Radius(radiusCard).
		Background(t.Surface).Border(1, hairline(t)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
			ui.Row(c).Size(7, 7).Radius(3.5).Background(tone)
			ui.Text(c, status).FontSize(fontSizeMeta).Bold().Ellipsis("…").Tooltip(status)
		})
		if !a.simpleMode() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, "统一入口").FontSize(fontSizeMeta).Bold()
				switch {
				case listening:
					addr := "socks5://" + displayAddr(agg.Addr)
					ui.Text(c, addr).Font("monospace").FontSize(fontSizeMeta).TextColor(t.TextMuted).
						Ellipsis("…").Tooltip(addr)
					iconButton(c, copyIcon, "复制统一入口地址", func() { a.copyText(addr) })
				case !a.cfg.Settings.AggregateEnabled:
					ui.Text(c, "已关闭").FontSize(fontSizeMeta).TextColor(t.TextMuted)
				case agg.Error != "":
					ui.Text(c, "监听失败").FontSize(fontSizeMeta).TextColor(t.Danger).Tooltip(agg.Error)
				default:
					ui.Text(c, "未启动").FontSize(fontSizeMeta).TextColor(t.TextMuted)
				}
			})
		}
		ui.Row(c).Grow(1)
		ui.Text(c, "接管方式").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		a.captureChip(c)
	})
}

// launcherBody 是启动台的正文：接入点页 = 常用入口 + 分组列表，其余页面单栏。
func (a *app) launcherBody(c *ui.Context) {
	if a.settings.open {
		a.settingsPage(c)
		return
	}
	if a.serviceSearchOpen {
		a.appsSection(c)
		return
	}
	switch a.tab {
	case 1:
		a.appsSection(c)
	case 3:
		if a.simpleMode() {
			// 简单模式下「本机软件」收成「内网网站」：一个地址输入框加几个磁贴。
			a.sitesPage(c)
			return
		}
		a.localAppsSection(c)
	default:
		views := a.mgr.Views()
		// 简单模式：一个接入点时首屏就是一张卡，还没有点时只有添加引导；
		// 多个点时单卡描述不了复数，退回下面的列表。
		if a.simpleMode() {
			switch len(views) {
			case 0:
				a.simpleEmpty(c)
				return
			case 1:
				a.simpleHome(c, views[0])
				return
			}
		}
		ui.Column(c).Grow(1).MinHeight(0).Gap(12).Children(func() {
			a.pointsSummaryBar(c)
			pageBar(c, "", fmt.Sprintf("%d 个", len(views)), func() {
				if len(views) > 0 {
					if ui.Button(c, "全部登录").Label("全部接入点重新登录").FontSize(fontSizeMeta).Clicked() {
						a.mgr.ConnectAll(false)
					}
				}
			})
			ui.Scroll(c).Grow(1).MinHeight(0).ScrollbarInsets(6, 2, 6, 0).Children(func() {
				ui.Column(c).Padding(0, 12, 0, 4).Gap(12).Children(func() {
					a.libraryNotice(c)
					quickLaunch(c, a.quickTiles())
					if len(views) == 0 {
						a.failureSummary(c, views)
						a.emptyState(c)
						a.librarySites(c, false)
						return
					}
					a.statusBanner(c, views)
					a.groupedPoints(c, views)
					a.librarySites(c, false)
				})
			})
		})
	}
}
