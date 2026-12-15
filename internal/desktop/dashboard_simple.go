package desktop

// 简单模式：一个接入点、一个网址输入框，其余概念收进设置页。
//
// 它是「展示层裁剪 + 默认值收敛」，不复制任何业务逻辑：接管方式仍然走
// captureModes/applyCaptureMode，登录、断开、代理浏览器全都复用现有实现。
// 唯一新增的写入口是 setSimpleMode，它负责落盘、收敛和把 tab 收回到存在的页面。

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// siteTileLimit 限制磁贴数量：单接入点用户要的是「最近在用的几个」，
// 不是把网关上下发的几十个应用铺满首屏。
const siteTileLimit = 8

// isWebTarget 过滤掉 DNS (53)、SSH (22)、RDP (3389) 等纯网络/基础设施端口，
// 只保留能通过 Web 浏览器正常打开的 HTTP/HTTPS 服务。
func isWebTarget(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	port := u.Port()
	switch port {
	case "53", "22", "3389", "3306", "5432", "6379", "27017":
		return false
	}
	return true
}

// simpleMode 报告界面是否处于简单模式。
func (a *app) simpleMode() bool { return a.cfg.Settings.SimpleMode }

// setSimpleMode 开关简单模式。它是唯一写入口（设置页的开关与「显示全部设置」
// 都走这里）：落盘、收敛默认值、把 tab 收回到当前模式下存在的页面上。
func (a *app) setSimpleMode(on bool) {
	if a.store == nil {
		a.cfg.Settings.SimpleMode = on
		if on {
			a.cfg.ConvergeSimple()
		}
		a.settings.simpleMode = on
		a.settings.aggregate = a.cfg.Settings.AggregateEnabled
		a.clampTab()
		return
	}
	if _, err := a.commitConfig(func(cfg *model.Config) error {
		cfg.Settings.SimpleMode = on
		if on {
			// 只收敛「参与统一入口」与「开启统一入口」。改每点端口会让 Manager
			// 重建在线的隧道（见 ConvergeSimple 的注释），退出时也不用还原。
			cfg.ConvergeSimple()
		}
		return nil
	}); err != nil {
		a.settings.simpleMode = a.simpleMode()
		a.setToast("切换简单模式失败：" + err.Error())
		return
	}
	// 收敛只动了 AggregateEnabled：同步草稿里这一项，别让 dirty 比对跟它顶牛。
	// 其余草稿保持原样——整份重读会把用户刚看到的校验错误抹掉。
	a.settings.simpleMode = on
	a.settings.aggregate = a.cfg.Settings.AggregateEnabled
	a.clampTab()
	a.invalidate()
}

// siteTile 是「内网网站」里的一张磁贴：一个名字加一个能直接用代理浏览器打开的地址。
type siteTile struct {
	Name string
	URL  string
}

// siteTarget 把输入框里的东西规整成一个地址：空的不开，缺协议的补 https。
func siteTarget(raw string) (string, bool) {
	target, err := library.NormalizeURL(raw)
	return target, err == nil
}

// simpleSiteTiles 汇总这个接入点下能直接打开的地址：网关下发的应用在前，
// 本机保存的浏览器项目在后，按地址去重。离线时只用本机保存的那些——
// 没登录就让人点进一个必然打不开的地址是很糟的体验。
func (a *app) simpleSiteTiles(v vpn.View) []siteTile {
	seen := make(map[string]bool, siteTileLimit)
	tiles := make([]siteTile, 0, siteTileLimit)
	add := func(name, url string) {
		url = strings.TrimSpace(url)
		if url == "" || seen[url] || len(tiles) >= siteTileLimit {
			return
		}
		seen[url] = true
		tiles = append(tiles, siteTile{Name: name, URL: url})
	}
	if v.State == vpn.StateOnline {
		for _, app := range v.Apps {
			targetURL := appOpenURL(app)
			if !isWebTarget(targetURL) {
				continue
			}
			add(app.Name, targetURL)
		}
	}
	for _, p := range a.cfg.LocalApps {
		if p.PointID != v.ID || p.Mode != model.LocalAppBrowser {
			continue
		}
		add(p.Name, p.URL)
	}
	return tiles
}

// openSiteInProxyBrowser 用这个接入点的代理打开地址。简单模式下 proxyFor 一律
// 回统一入口（每点端口被忽略），所以用户只需要知道一个地址。
func (a *app) openSiteInProxyBrowser(v vpn.View, url string) {
	current, exists := a.mgr.View(v.ID)
	if !exists || current.State != vpn.StateOnline {
		a.setToast("请先连接所选接入点，再打开网站")
		return
	}
	proxy := a.proxyFor(v.ID)
	if proxy == "" {
		a.setToast("还没有可用的代理：先登录这个接入点")
		return
	}
	if err := a.launchWebsite("", url, v.ID, "", func() error { return openProxyBrowser(proxy, url) }); err != nil {
		a.setToast("没能启动浏览器：" + err.Error() + "；代理是 " + proxy)
	}
}

// simpleHome 是简单模式的首屏：一张核心连接卡片，按需展示内网服务。
// 只有恰好一个接入点时用它；多个点退回列表，单卡描述不了复数。
func (a *app) simpleHome(c *ui.Context, v vpn.View) {
	t := c.Theme()
	ui.Column(c).Grow(1).MinHeight(0).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "连接").FontSize(fontSizeTitle).Bold()
			ui.Text(c, "1 个接入点").FontSize(fontSizeMeta).Font("monospace").TextColor(t.TextMuted)
		})
		ui.Scroll(c).Grow(1).MinHeight(0).ScrollbarInsets(6, 2, 6, 0).Children(func() {
			ui.Column(c).Padding(0, 12, 0, 0).Gap(12).Children(func() {
				a.libraryNotice(c)
				a.simpleHero(c, v)
				a.simpleSites(c, v)
			})
		})
	})
}

// simpleEmpty 是简单模式下还没有接入点时的首屏：一句引导加一个添加按钮，
// 不摆常用入口和状态条——它们此刻什么也说明不了。
func (a *app) simpleEmpty(c *ui.Context) {
	ui.Column(c).Grow(1).MinHeight(0).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "连接").FontSize(fontSizeTitle).Bold()
		})
		ui.Scroll(c).Grow(1).MinHeight(0).ScrollbarInsets(8, 6, 8, 4).Children(func() {
			a.emptyState(c)
			a.libraryNotice(c)
			a.librarySites(c, false)
		})
	})
}

func simpleHeroEditLabel(v vpn.View) string {
	label := "编辑接入点"
	if strings.TrimSpace(v.Name) != "" {
		label += " " + v.Name
	}
	return label
}

// simpleHero 复用列表卡片的接入点信息和操作。编辑入口只包住名称区域，
// 避免可点卡片里再嵌连接动作按钮。
func (a *app) simpleHero(c *ui.Context, v vpn.View) {
	t := c.Theme()
	addr := addrOf(v)
	if !a.simpleMode() {
		if sub := a.subtitleOf(v); sub != "" {
			addr += " · " + sub
		}
	}
	card := ui.Column(c).Padding(16).Gap(4).Radius(radiusCard).Background(t.Surface).
		Border(1, t.Border)
	card.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			open := ui.ButtonBase(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(8).
				Padding(4, 8).Radius(radiusControl).Cursor(ui.CursorPointer).
				Label(simpleHeroEditLabel(v)).Tooltip("编辑接入点")
			if open.Pressed() {
				open = open.Background(t.SurfacePressed)
			} else if open.Hovered() {
				open = open.Background(t.SurfaceHover)
			}
			open.Children(func() {
				pointIdentity(c, t, v.Name, addr)
			})
			if open.Clicked() {
				a.openEditor(v)
			}
			if v.RetryPending {
				stateBadge(c, "等待重连", t.Warning)
			} else {
				stateBadge(c, v.State.Label(), stateColor(t, v.State))
			}
			a.pointAction(c, v)
		})
		a.pointNoticeLines(c, v, "连接异常 · 点击名称编辑")
	})
	a.simpleCaptureSelector(c)
	rt := a.captureRuntimeState()
	if v.State == vpn.StateOnline && rt.Kind != captureRuntimeOff {
		color := t.TextMuted
		switch rt.Kind {
		case captureRuntimeActive:
			color = t.Success
		case captureRuntimeSwitching, captureRuntimeClosing:
			color = t.Warning
		case captureRuntimePartial, captureRuntimeFailed, captureRuntimeCleanupFailed:
			color = t.Danger
		}
		line := ui.Text(c, rt.Label).FontSize(fontSizeMeta).TextColor(color)
		if rt.Error != "" {
			line = line.Tooltip(rt.Error)
		}
	}
}

// simpleCaptureSelector 是卡片内紧凑优雅的接管方式分段切换器。
func (a *app) simpleCaptureSelector(c *ui.Context) {
	t := c.Theme()
	cur := a.captureRuntimeState().Mode
	ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Text(c, "网络接管").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
		seg := ui.Row(c).Padding(2).Radius(radiusPill).Background(t.SurfaceHover).
			Border(1, t.Border).Gap(4)
		seg.Children(func() {
			for _, mode := range a.captureModes() {
				it := mode
				on := it == cur
				item := ui.ButtonBase(c).Padding(4, 8).Radius(radiusPill).AlignItems(ui.Center).
					Label(it).Cursor(ui.CursorPointer)
				if item.Pressed() {
					item = item.Background(t.SurfacePressed)
				} else if item.Hovered() {
					item = item.Background(t.Surface)
				}
				if on {
					item = item.Background(t.Surface).Shadow(0, 1, 3, 0, cardShadow(t))
				}
				item.Children(func() {
					col := t.TextMuted
					if on {
						col = t.Text
					}
					ui.Text(c, it).FontSize(fontSizeMeta).TextColor(col)
				})
				if item.Clicked() {
					a.applyCaptureMode(it)
					a.invalidate()
				}
			}
		})
	})
}

// siteHeading 是「打开内网网站」的小标题；name 非空时补上接入点名，
// 多接入点的「内网网站」页靠它区分磁贴属于谁。
func siteHeading(c *ui.Context, name string) {
	t := c.Theme()
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "打开内网网站").FontSize(fontSizeSection).Bold()
		if name != "" {
			ui.Text(c, name).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		ui.Text(c, "填个网址，用代理浏览器打开").FontSize(fontSizeMeta).TextColor(t.TextMuted)
	})
}

// siteAddressField 是那个「填个网址」的输入框与按钮。它全程只有一份：
// 输入框绑定 a.siteURL，多接入点时共用，不能每个接入点各画一个。
func (a *app) siteAddressField(c *ui.Context, open func()) {
	ui.Row(c).Gap(8).AlignItems(ui.End).Children(func() {
		ui.Field(c, "内网地址", func() {
			e := ui.TextInput(c, &a.siteURL).Placeholder("oa.corp.example 或 10.x.x.x").Width(340)
			if e.Submitted() {
				open()
			}
		})
		if ui.PrimaryButton(c, "用代理浏览器打开").FontSize(fontSizeMeta).Clicked() {
			open()
		}
	})
}

// siteTiles 画这个接入点的磁贴；没有可打开地址时给一句说明。
func (a *app) siteTiles(c *ui.Context, v vpn.View) {
	t := c.Theme()
	tiles := a.simpleSiteTiles(v)
	if len(tiles) == 0 {
		ui.Text(c, "登录之后，网关上能直接打开的内网网站会出现在这里。").FontSize(fontSizeMeta).
			TextColor(t.TextMuted)
		return
	}
	ui.Row(c).Gap(12).Wrap().Children(func() {
		for _, tile := range tiles {
			it := tile
			label := "打开网站 " + it.Name
			if strings.TrimSpace(it.Name) == "" {
				label = "打开网站 " + it.URL
			}
			card := ui.Column(c).Width(240).Padding(12).Radius(radiusCard).Gap(4).
				Background(t.SurfaceHover).Border(1, t.Border).
				Focusable().Role(ui.RoleButton).Label(label).Cursor(ui.CursorPointer)
			if card.Pressed() {
				card = card.Background(t.SurfacePressed)
			} else if card.Hovered() {
				card = card.Background(t.Selection)
			}
			card.Children(func() {
				ui.Text(c, it.Name).FontSize(fontSizeBody).Bold().SingleLine().Ellipsis("…")
				ui.Text(c, it.URL).Font("monospace").FontSize(fontSizeMeta).
					TextColor(t.TextMuted).SingleLine().Ellipsis("…")
			})
			if card.Clicked() {
				a.openSiteInProxyBrowser(v, it.URL)
				a.invalidate()
			}
		}
	})
}

// simpleSites 渲染内网服务区：
// 在系统接管模式下，仅当网关有下发可用 Web 磁贴时，才展示快捷入口（无需输入框）；
// 只有在未接管（不使用）模式下，才展示内网网址输入框供代理浏览器使用。
func (a *app) simpleSites(c *ui.Context, v vpn.View) {
	t := c.Theme()
	curCapture := a.captureMode()
	isIntercepted := curCapture != captureOff

	card := ui.Column(c).Padding(16).Gap(12).Radius(radiusCard).Background(t.Surface).
		Border(1, hairline(t))
	card.Children(func() {
		if !isIntercepted {
			siteHeading(c, "")
			a.siteAddressField(c, func() { a.openTypedSite(v) })
		}
		a.librarySites(c, false)
	})
}

// openTypedSite 打开输入框里的地址：空输入只给一句提示，不去开浏览器。
func (a *app) openTypedSite(v vpn.View) {
	target, ok := siteTarget(a.siteURL)
	if !ok {
		a.setToast("先填一个内网地址，例如 oa.corp.example")
		return
	}
	a.openSiteInProxyBrowser(v, target)
}

// sitesPage 是简单模式下的「内网网站」页：输入框只有一份，磁贴按接入点分组。
func (a *app) sitesPage(c *ui.Context) {
	t := c.Theme()
	views := a.mgr.Views()
	ui.Column(c).Grow(1).MinHeight(0).Gap(12).Children(func() {
		pageBar(c, "内网网站", fmt.Sprintf("%d 个接入点", len(views)), func() {
			if ui.Button(c, "高级设置").FontSize(fontSizeMeta).Clicked() {
				a.openSettingsAt(settingGeneral)
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).ScrollbarInsets(6, 2, 6, 0).Children(func() {
			ui.Column(c).Padding(0, 12, 0, 0).Gap(12).Children(func() {
				if len(views) == 0 {
					ui.Text(c, "还没有接入点，先到「连接」页添加一个。").FontSize(fontSizeBody).
						TextColor(t.TextMuted)
					return
				}
				// 输入框按「优先在线的接入点」打开：用户填的地址总得挑一条隧道走。
				a.siteAddressField(c, func() { a.openTypedSite(primaryView(views)) })
				if len(views) == 1 {
					a.siteTiles(c, views[0])
				} else {
					for _, v := range views {
						point := v
						ui.Column(c).Gap(8).Children(func() {
							siteHeading(c, point.Name)
							a.siteTiles(c, point)
						})
					}
				}
				ui.Text(c, "需要端口转发或接管某个软件？在设置里关掉简单模式，"+
					"「本机软件」页就回来了。").FontSize(fontSizeMeta).TextColor(t.TextMuted).
					Wrap().MaxWidth(560)
			})
		})
	})
}

// primaryView 挑一个默认用它打开网址的接入点：在线优先，其次第一个。
// 空切片时返回零值，proxyFor 会回统一入口，拿不到就给「先登录」的提示。
func primaryView(views []vpn.View) vpn.View {
	for _, v := range views {
		if v.State == vpn.StateOnline {
			return v
		}
	}
	if len(views) > 0 {
		return views[0]
	}
	return vpn.View{}
}
