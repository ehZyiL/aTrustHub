package desktop

import (
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// appEntry is one application of one online access point.
type appEntry struct {
	PointID   string
	PointName string
	App       vpn.App
}

// 探测结果行的状态前缀，只在内部传递；渲染时剥掉，用文字与颜色表达结果。
const (
	probeOKPrefix   = "OK\t"
	probeFailPrefix = "FAIL\t"
)

// allApps returns the applications of every online access point, in the
// access points' order.
func (a *app) allApps() []appEntry {
	var out []appEntry
	for _, v := range a.mgr.Views() {
		if v.State != vpn.StateOnline {
			continue
		}
		for _, app := range v.Apps {
			out = append(out, appEntry{PointID: v.ID, PointName: v.Name, App: app})
		}
	}
	return out
}

func (a *app) appCount() int {
	n := 0
	for _, v := range a.mgr.DirectoryVersions() {
		if v.State == vpn.StateOnline {
			n += v.Count
		}
	}
	return n
}

func (a *app) gatewayAppsSection(c *ui.Context) {
	t := c.Theme()
	if a.serviceFilter == 1 || a.serviceFilter == 2 {
		return
	}
	page := a.catalogPage()
	groups := map[string][]catalog.Service{}
	for _, entry := range page.Entries {
		for _, service := range entry.Services {
			groups[service.PointID] = append(groups[service.PointID], service)
		}
	}
	online, hasServices := false, false
	for _, v := range a.serviceCatalog.versions {
		if v.State != vpn.StateOnline {
			continue
		}
		online = true
		if v.Count > 0 {
			hasServices = true
		}
	}
	query := strings.TrimSpace(a.appQuery)
	filtering := query != "" || a.serviceFilter != 0
	settled := a.serviceCatalog.pending == nil && !a.serviceCatalog.incomplete && !a.serviceCatalog.truncated && a.serviceCatalog.index != nil
	noServices := settled && online && !hasServices
	// 搜索无结果时只保留统一的「没有匹配」提示，不逐个网关解释；
	// 仅筛选（如「已启用」为空）仍保留网关分组与管理菜单。
	queryEmpty := query != "" && page.Total == 0
	if !noServices && !queryEmpty {
		for _, v := range a.serviceCatalog.versions {
			if v.State != vpn.StateOnline {
				continue
			}
			services := groups[v.ID]
			status := a.serviceCatalog.pointStatuses[v.ID]
			collapsed := a.appCollapsed[v.ID] && query == ""
			ui.Column(c).Key("gateway:"+v.ID).Radius(radiusCard).Border(1, hairline(t)).Background(t.Surface).Children(func() {
				a.appGroupHeader(c, v, len(services), collapsed)
				if collapsed {
					return
				}
				for _, service := range services {
					divider(c)
					a.gatewayServiceRow(c, service)
				}
				if len(services) == 0 {
					shown := false
					if status.ResourcesMissing || (status.Incomplete && !status.Truncated) {
						ui.Text(c, "该网关的资源尚未完整加载，稍后会自动更新。").FontSize(fontSizeMeta).Padding(12).TextColor(t.TextMuted).Wrap()
						shown = true
					}
					if status.Truncated {
						ui.Text(c, "该网关的服务超过显示上限，未全部显示。").FontSize(fontSizeMeta).Padding(12).TextColor(t.Warning).Wrap()
						shown = true
					}
					if shown {
						return
					}
					switch {
					case v.Count == 0:
						ui.Text(c, "服务器没有发布服务。你仍可保存并打开有权访问的内网网站。").FontSize(fontSizeMeta).Padding(12).Wrap()
					case filtering:
						ui.Text(c, "该网关没有符合当前筛选的服务。").FontSize(fontSizeMeta).Padding(12).TextColor(t.TextMuted).Wrap()
					case page.NextOffset >= 0:
						// 分页只装了当前页的服务；这个网关的服务全在别的页。
						ui.Text(c, "该网关的服务在其他页，翻页查看。").FontSize(fontSizeMeta).Padding(12).TextColor(t.TextMuted).Wrap()
					default:
						ui.Text(c, "该网关的服务未显示在当前列表。").FontSize(fontSizeMeta).Padding(12).TextColor(t.TextMuted).Wrap()
					}
				}
			})
		}
	}
	if settled && (!online || noServices) {
		a.appsEmpty(c)
	} else if a.serviceCatalog.index != nil && a.serviceCatalog.pending == nil &&
		page.Total == 0 && filtering {
		// 目录不完整/截断时 settled 为 false，但搜索或筛选无结果仍要给出反馈，
		// 不能只留下顶部警告和一片空白。
		if query == "" {
			ui.Text(c, "没有符合当前筛选的服务，试试其他筛选。").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		} else {
			ui.Text(c, "没有匹配的服务，试试其他名称或地址。").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
	}
	if page.Total > 32 {
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "上一页服务").Disabled(a.catalogOffset == 0).Clicked() {
				a.catalogOffset = max(0, a.catalogOffset-32)
			}
			ui.Text(c, fmt.Sprintf("第 %d 页，共 %d 个服务", a.catalogOffset/32+1, page.Total)).Font("monospace").FontSize(fontSizeMeta)
			if ui.Button(c, "下一页服务").Disabled(page.NextOffset < 0).Clicked() {
				a.catalogOffset = page.NextOffset
			}
		})
	}
}

func (a *app) gatewayServiceRow(c *ui.Context, service catalog.Service) {
	key := fmt.Sprintf("service:%s/%d/%s/%s", service.PointID, service.Generation, service.ResourceVersion, service.ID)
	ui.Row(c).Key(key).Padding(8, 12).Gap(8).AlignItems(ui.Center).Children(func() {
		open := ui.ButtonBase(c).Grow(1).MinWidth(0).Label("服务详情 " + service.PointID + "/" + service.ID)
		open.Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, service.Name).FontSize(fontSizeBody).Bold().SingleLine().Ellipsis("…")
				state := "已启用"
				if service.Disabled {
					state = "已停用"
				}
				ui.Text(c, strings.Join(service.Tags, " · ")+" · "+state).FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).SingleLine().Ellipsis("…")
			})
		})
		if open.Clicked() {
			a.openCatalogService(service)
		}
		action, actionLabel := "连接方式", "连接方式 "+service.PointID+"/"+service.ID
		isWeb := service.URL != ""
		if isWeb {
			action, actionLabel = "打开", "打开服务 "+service.PointID+"/"+service.ID
		}
		if ui.Button(c, action).Label(actionLabel).FontSize(fontSizeMeta).Disabled(isWeb && service.Disabled).Clicked() {
			if !isWeb {
				a.openCatalogService(service)
			} else {
				entry := catalog.Entry{
					Name:     service.Name,
					URL:      service.URL,
					PointRef: a.librarySnapshot().PointRef(service.PointID),
					Services: []catalog.Service{service},
				}
				if a.catalogWebAllowed(entry) {
					a.detailOpen = false
					a.libraryOpening = siteOpenDraft{true, catalogItem(entry)}
				}
			}
		}
		ui.PopoverMenuButton(c, "", func(m *ui.Menu) {
			label := "停用"
			if service.Disabled {
				label = "启用"
			}
			if m.Item(label).Chosen() {
				a.toggleCatalogService(service)
			}
		}).Label("服务操作 " + service.PointID + "/" + service.ID).FontSize(fontSizeMeta)
	})
}

func (a *app) appsEmpty(c *ui.Context) {
	t := c.Theme()
	online, _, _ := a.mgr.Counts()
	card := ui.Column(c).Padding(32).Gap(12).Center().Radius(radiusCard).
		Border(1, hairline(t)).Background(t.Surface)
	card.Children(func() {
		if online == 0 {
			ui.Text(c, "还没有登录的接入点").FontSize(fontSizeTitle).Bold()
			ui.Text(c, "登录后，服务器下发的应用会显示在这里；"+
				"隧道应用沿用登录后的分流规则。").FontSize(fontSizeBody).TextColor(t.TextMuted).
				Wrap().MaxWidth(460)
			if ui.PrimaryButton(c, "去登录接入点").Clicked() {
				a.goTab(0)
			}
			return
		}
		ui.Text(c, "已登录，服务器没有下发应用").FontSize(fontSizeTitle).Bold()
		ui.Text(c, "可点击接入点卡片打开代理浏览器，也可以为软件手动配置代理；"+
			"统一入口是各接入点共用的本地代理地址。").
			FontSize(fontSizeBody).TextColor(t.TextMuted).Wrap().MaxWidth(460).
			Tooltip("统一入口是本机共用的代理地址，代理浏览器和本机软件都通过它访问内网")
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "去接入点页").Label("去接入点页查看连接状态").Clicked() {
				a.goTab(0)
			}
			if ui.Button(c, "打开本机软件").Label("打开本机软件配置代理").Clicked() {
				a.goTab(3)
			}
		})
	})
}

// appGroupHeader 是资源分组头：网关名、资源数，右侧是折叠条与整组管理菜单。
func (a *app) appGroupHeader(c *ui.Context, version vpn.DirectoryVersion, count int, collapsed bool) {
	pid, name := version.ID, version.Name
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			groupBar(c, collapsed, ui.Transparent, name, "", fmt.Sprintf("本页 %d 个", count), func() {
				if a.appCollapsed == nil {
					a.appCollapsed = map[string]bool{}
				}
				a.appCollapsed[pid] = !collapsed
				a.invalidate()
			}, nil)
		})
		ui.PopoverMenuButton(c, "管理", func(m *ui.Menu) {
			if m.Item("网络规则与诊断").Chosen() {
				a.openRoutes()
			}
			if m.Item("启用所有").Chosen() {
				a.setCatalogGroupEnabled(version, true)
			}
			if m.Item("停用所有").Chosen() {
				a.setCatalogGroupEnabled(version, false)
			}
		}).Label("网关管理 " + name).FontSize(fontSizeMeta)
	})
}

func (a *app) setCatalogGroupEnabled(version vpn.DirectoryVersion, enabled bool) {
	if !slices.Contains(a.mgr.DirectoryVersions(), version) || version.State != vpn.StateOnline {
		a.setToast("服务列表已变化，请刷新后重试")
		return
	}
	a.setAllAppsEnabled(version.ID, enabled)
}

func (a *app) openAppDetail(entry appEntry) {
	a.catalogDetail = nil
	a.detailApp = entry.App
	a.detailPoint = entry.PointName
	a.detailPointID = entry.PointID
	a.appTestFor = ""
	a.appTestMsg = ""
	a.appTesting = false
	a.detailOpen = true
}

func (a *app) appDetailView(c *ui.Context) {
	if !a.detailOpen {
		return
	}
	if a.catalogDetail != nil {
		a.catalogServiceDialog(c)
		return
	}
	t := c.Theme()
	app := a.detailApp
	ui.Modal(c, &a.detailOpen, func() {
		ui.Column(c).Width(a.dialogWidth(dialogRegular)).Gap(12).Children(func() {
			dialogHeader(c, "应用详情", app.Name+" · "+a.detailPoint)
			ui.Field(c, "应用名称", func() { ui.Text(c, app.Name).FontSize(fontSizeBody) })
			ui.Field(c, "描述", func() {
				desc := app.Description
				if desc == "" {
					desc = "—"
				}
				ui.Text(c, desc).FontSize(fontSizeBody)
			})
			ui.Field(c, "应用类型", func() { ui.Text(c, app.TypeLabel()).FontSize(fontSizeBody) })
			if app.GroupName != "" {
				ui.Field(c, "分类", func() { ui.Text(c, app.GroupName).FontSize(fontSizeBody) })
			}
			if app.NodeGroupName != "" || app.NodeGroupID != "" {
				node := app.NodeGroupName
				if node == "" {
					node = app.NodeGroupID
				}
				ui.Field(c, "节点组", func() { ui.Text(c, node).FontSize(fontSizeBody) })
			}
			if len(app.Addresses) > 0 || app.AppAddress != "" || app.AccessAddress != "" {
				ui.Field(c, "服务器地址", func() {
					ui.Scroll(c).MaxHeight(92).Children(func() {
						ui.Column(c).Gap(4).Children(func() {
							for _, line := range app.AddressLines() {
								ui.Text(c, line).Font("monospace").FontSize(fontSizeBody)
							}
						})
					})
					if ui.Button(c, "复制全部地址").FontSize(fontSizeMeta).Clicked() {
						a.copyText(strings.Join(app.AddressLines(), "\n"))
					}
				})
			}
			if app.Host() != "" {
				ui.Field(c, "访问方式", func() {
					ui.Column(c).Gap(8).Children(func() {
						proxy := a.proxyFor(a.detailPointID)
						simple := a.simpleMode()
						if proxy != "" {
							if simple {
								ui.Text(c, "这是隧道应用，通过当前接入点的代理浏览器访问内网地址。").FontSize(fontSizeBody)
							} else {
								ui.Text(c, "这是隧道应用，需要用本应用的代理访问（SOCKS5 或 HTTP）："+proxy).
									FontSize(fontSizeBody)
								ui.Text(c, "浏览器里代理协议建议选 HTTP（其次 SOCKS5），地址端口用上面这个，再打开该地址。").
									FontSize(fontSizeMeta).TextColor(t.TextMuted)
							}
							ui.Row(c).Gap(8).Children(func() {
								if !simple {
									if ui.Button(c, "复制代理").FontSize(fontSizeMeta).Clicked() {
										a.copyText(proxy)
									}
								}
								if ui.Button(c, "测试全部地址").FontSize(fontSizeMeta).Disabled(a.appTesting).Clicked() {
									a.testAppConnectivity(app)
								}
								if ui.Button(c, "用代理浏览器打开").FontSize(fontSizeMeta).Clicked() {
									if err := a.launchWebsite(app.Name, appOpenURL(app), a.detailPointID, "", func() error { return openProxyBrowser(proxy, appOpenURL(app)) }); err != nil {
										if simple {
											a.toast = "没能直接启动浏览器：" + err.Error()
										} else {
											a.copyText(proxyBrowserCommand(proxy, appOpenURL(app)))
											a.toast = "没能直接启动浏览器，已复制命令：" + err.Error()
										}
									}
								}
							})
							if a.appTestMsg != "" {
								ui.Scroll(c).MaxHeight(66).Children(func() {
									ui.Column(c).Gap(4).Children(func() {
										for _, line := range strings.Split(a.appTestMsg, "\n") {
											if line == "" {
												continue
											}
											col := t.TextMuted
											raw := line
											if strings.HasPrefix(raw, probeOKPrefix) {
												col = t.Success
												line = strings.TrimSpace(strings.TrimPrefix(raw, probeOKPrefix))
											} else if strings.HasPrefix(raw, probeFailPrefix) {
												col = t.Danger
												line = strings.TrimSpace(strings.TrimPrefix(raw, probeFailPrefix))
											}
											ui.Text(c, line).FontSize(fontSizeMeta).TextColor(col)
										}
									})
								})
							}
						} else if simple {
							ui.Text(c, "接入点在线后，用代理浏览器访问内网地址。").
								FontSize(fontSizeMeta).TextColor(t.TextMuted)
						} else {
							ui.Text(c, "接入点在线后，用本应用的 SOCKS5 代理访问。").
								FontSize(fontSizeMeta).TextColor(t.TextMuted)
						}
					})
				})
			}
			if app.AccessEntry != "" {
				ui.Field(c, "浏览器打开地址", func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, app.AccessEntry).FontSize(fontSizeMeta).Grow(1).SingleLine().Ellipsis("…")
						if ui.Button(c, "打开").FontSize(fontSizeMeta).Clicked() {
							if err := a.launchWebsite(app.Name, app.AccessEntry, a.detailPointID, "", func() error { return mygo.Shell.OpenExternal(app.AccessEntry) }); err != nil {
								a.toast = "打不开地址：" + err.Error()
							}
						}
					})
				})
			}
			dialogFooter(c, func() {
				ui.Row(c).Grow(1)
				if ui.PrimaryButton(c, "关闭").FontSize(fontSizeMeta).Clicked() {
					a.detailOpen = false
				}
			})
		})
	})
}

func (a *app) proxyFor(pointID string) string {
	// 简单模式只有统一入口这一个代理地址：每点端口不再参与，但也不去改它
	// （改 SocksPort 会让 Manager 重建在线的隧道）。
	if !a.simpleMode() {
		if p := a.cfg.Find(pointID); p != nil && p.SocksPort > 0 {
			return displayAddr(net.JoinHostPort(a.cfg.Settings.ListenHost, strconv.Itoa(p.SocksPort)))
		}
	}
	if agg := a.mgr.Aggregate(); agg.Running && agg.Addr != "" {
		return displayAddr(agg.Addr)
	}
	return ""
}

// testAppConnectivity dials the app's backend through the tunnel and reports
// whether it is reachable, which separates a tunnel problem from a browser
// proxy that is not set.
func (a *app) testAppConnectivity(app vpn.App) {
	id := a.detailPointID
	ips := app.ProbeHosts()
	ports := app.TestPorts()
	if len(ips) == 0 || len(ports) == 0 {
		a.appTestMsg = "该应用没有可直接测试的地址"
		return
	}
	// Bound the work for large ranges.
	if len(ips) > 64 {
		ips = ips[:64]
	}
	if len(ips) > 24 && len(ports) > 5 {
		ports = ports[:5]
	}
	type hostJob struct {
		host  string
		ports []int
	}
	jobs := make([]hostJob, 0, len(ips))
	for _, ip := range ips {
		jobs = append(jobs, hostJob{host: ip, ports: ports})
	}
	a.appTesting = true
	a.appTestFor = id
	a.appTestMsg = fmt.Sprintf("正在测试 %d 个 IP…", len(jobs))
	a.invalidate()
	go func() {
		// 检查是后台动作，但「正在测试」标志只在正常路径复位。
		// 任一 worker panic 都会结束整个进程；两处都兜住，
		// 保证按钮不会永久禁用，也不会把窗口带走。
		defer func() {
			if r := recover(); r != nil {
				body := fmt.Sprintf("检查服务时发生内部错误：%v", r)
				a.appLogf("应用检查崩溃：%v", r)
				if a.win != nil {
					a.win.Update(func() {
						a.appTesting = false
						a.appTestMsg = body
					})
				}
			}
		}()
		lines := make([]string, len(jobs))
		var wg sync.WaitGroup
		for i, j := range jobs {
			wg.Add(1)
			go func(i int, j hostJob) {
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						lines[i] = fmt.Sprintf("内部错误：%v", r)
					}
				}()
				lines[i] = a.probeHostText(id, j.host, j.ports)
			}(i, j)
		}
		wg.Wait()
		// 一个应用可能有多个地址：先给结论，再列明细，避免一条不通
		// 让人以为整个应用不可用。
		ok, total := 0, len(lines)
		for _, line := range lines {
			if strings.HasPrefix(line, probeOKPrefix) {
				ok++
			}
		}
		summary := fmt.Sprintf("该应用可用：%d/%d 个地址可达", ok, total)
		if ok == 0 {
			summary = fmt.Sprintf("该应用当前不可用：%d 个地址都不可达", total)
		}
		body := summary + "\n" + strings.Join(lines, "\n")
		a.win.Update(func() {
			a.appTesting = false
			a.appTestMsg = body
		})
	}()
}

// probeHostText dials one host on its candidate ports (concurrently) through
// the tunnel and returns a one-line result.
func (a *app) probeHostText(id, host string, ports []int) string {
	if len(ports) == 0 {
		ports = []int{443, 80}
	}
	// 全局 TUN 接管时，本地的拨号在 TUN 栈里就完成了握手，测出来永远是
	// 「可达 2ms」。这时让 helper 用真实隧道连一次；helper 不支持时退回直连。
	if a.tunOn.Load() && hostInTun(a.tunPoints, id) {
		if point := a.cfg.Find(id); point != nil {
			for _, p := range ports {
				addr := net.JoinHostPort(host, strconv.Itoa(p))
				ok, ms, errText, answered, skip := a.probeTunnel(point.Name, addr, 2*time.Second)
				if !answered || skip {
					return a.directProbeText(id, host, ports)
				}
				if ok {
					return fmt.Sprintf("%s%s 可达（%d ms，经隧道）", probeOKPrefix, addr, ms)
				}
				if errText != "" {
					return fmt.Sprintf("%s%s 不可达（%s）", probeFailPrefix, addr, errText)
				}
			}
		}
	}
	return a.directProbeText(id, host, ports)
}

// directProbeText dials one host through the local dialer, which is all that is
// possible when the helper cannot answer probes.
func (a *app) directProbeText(id, host string, ports []int) string {
	if len(ports) == 0 {
		ports = []int{443, 80}
	}
	type result struct {
		port int
		d    time.Duration
		err  error
	}
	ch := make(chan result, len(ports))
	for _, p := range ports {
		go func(p int) {
			addr := net.JoinHostPort(host, strconv.Itoa(p))
			// TestDialTimeout bounds itself: the tunnel dialer may ignore its
			// context when the backend never answers a silent SYN drop, so the
			// wait happens inside it. A probe therefore always returns, and the
			// UI never stays on "测试中".
			d, err := a.mgr.TestDialTimeout(id, "tcp", addr, 2500*time.Millisecond)
			ch <- result{port: p, d: d, err: err}
		}(p)
	}
	var lastErr error
	for i := 0; i < len(ports); i++ {
		r := <-ch
		if r.err == nil {
			return fmt.Sprintf("%s%s:%d 可达（%d ms）", probeOKPrefix, host, r.port, r.d.Milliseconds())
		}
		lastErr = r.err
	}
	if len(ports) == 1 {
		return fmt.Sprintf("%s%s:%d 不可达（%s）", probeFailPrefix, host, ports[0], shortErr(lastErr))
	}
	return fmt.Sprintf("%s%s 不可达（%s）", probeFailPrefix, host, shortErr(lastErr))
}

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 60 {
		s = s[:60] + "…"
	}
	return s
}
