package desktop

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

type catalogSourcesDetail struct {
	open   bool
	entry  catalog.Entry
	offset int
}
type catalogServiceDetail struct {
	service catalog.Service
	pending <-chan string
	result  string
}

func (a *app) openCatalogEntry(e catalog.Entry) {
	if len(e.Services) == 1 {
		a.openCatalogService(e.Services[0])
		return
	}
	if len(e.Services) > 1 {
		a.catalogSources = &catalogSourcesDetail{open: true, entry: e}
		return
	}
	if e.URL != "" {
		a.libraryOpening = siteOpenDraft{true, catalogItem(e)}
	}
}

func (a *app) openCatalogService(s catalog.Service) {
	app, _, ok := a.mgr.DirectoryApp(s.PointID, s.Generation, s.ResourceVersion, s.ID)
	if !ok {
		a.setToast("服务列表已变化，请刷新后重试")
		return
	}
	a.openAppDetail(appEntry{PointID: s.PointID, PointName: s.PointName, App: app})
	a.catalogDetail = &catalogServiceDetail{service: s}
}

func (a *app) catalogSourcesDialog(c *ui.Context) {
	d := a.catalogSources
	if d == nil || !d.open {
		return
	}
	ui.Modal(c, &d.open, func() {
		ui.Column(c).Width(dialogRegular).Gap(10).Children(func() {
			dialogHeader(c, "选择网关服务", "同一网站由多个服务发布，每个服务保留独立的详情与代理开关。")
			ui.Scroll(c).MaxHeight(a.dialogBodyMaxHeight()).Children(func() {
				ui.Column(c).Gap(8).Children(func() {
					for _, s := range d.entry.Services[d.offset:min(d.offset+32, len(d.entry.Services))] {
						if ui.Button(c, s.Name+" · "+s.PointName+" · "+s.ID).Clicked() {
							d.open = false
							a.openCatalogService(s)
						}
					}
				})
			})
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "上一页来源").Disabled(d.offset == 0).Clicked() {
					d.offset = max(0, d.offset-32)
				}
				if ui.Button(c, "下一页来源").Disabled(d.offset+32 >= len(d.entry.Services)).Clicked() {
					d.offset += 32
				}
			})
			if ui.Button(c, "关闭服务选择").Clicked() {
				d.open = false
			}
		})
	})
}

func (a *app) catalogServiceDialog(c *ui.Context) {
	d := a.catalogDetail
	select {
	case d.result = <-d.pending:
		d.pending = nil
	default:
	}
	s := d.service
	current, disabled, valid := a.mgr.DirectoryApp(s.PointID, s.Generation, s.ResourceVersion, s.ID)
	ui.Modal(c, &a.detailOpen, func() {
		ui.Column(c).Width(dialogRegular).Gap(10).Children(func() {
			dialogHeader(c, "服务详情", s.Name+" · "+s.PointName)
			ui.Scroll(c).MaxHeight(a.dialogBodyMaxHeight()).Children(func() {
				ui.Column(c).Gap(8).Children(func() {
					if !valid {
						ui.Text(c, "资源或连接已变化，请关闭详情后重新选择。").TextColor(c.Theme().Warning).Wrap()
					}
					ui.Text(c, a.detailApp.TypeLabel()).FontSize(12)
					ui.Text(c, a.detailApp.Description).FontSize(12).Wrap()
					for _, address := range a.detailApp.AddressLines() {
						ui.Text(c, address).FontSize(12).Wrap()
					}
					if ui.Button(c, "复制全部地址").Clicked() {
						a.copyText(strings.Join(a.detailApp.AddressLines(), "\n"))
					}
					if disabled {
						ui.Text(c, "未启用隧道代理").TextColor(c.Theme().Warning)
					}
					ui.Row(c).Gap(8).Wrap().Children(func() {
						label := "停用代理"
						if disabled {
							label = "启用代理"
						}
						if ui.Button(c, label).Disabled(!valid).Clicked() {
							choice := s
							choice.Disabled = disabled
							a.toggleCatalogService(choice)
						}
						if ui.Button(c, "检查服务 TCP").Disabled(!valid || disabled || d.pending != nil).Clicked() {
							a.probeCatalogService(d)
						}
						if valid && publishedServiceURL(current) != "" {
							if ui.Button(c, "打开网站").Disabled(disabled).Clicked() {
								e := catalog.Entry{Name: current.Name, URL: publishedServiceURL(current), PointRef: a.librarySnapshot().PointRef(s.PointID), Services: []catalog.Service{s}}
								if a.catalogWebAllowed(e) {
									a.detailOpen = false
									a.libraryOpening = siteOpenDraft{true, catalogItem(e)}
								}
							}
							if ui.Button(c, "收藏网站").Clicked() {
								a.toggleFavorite(librarySiteItem{Name: current.Name, URL: publishedServiceURL(current), PointRef: a.librarySnapshot().PointRef(s.PointID)})
							}
						}
					})
					ui.Text(c, "检查只验证 TCP 建立，不验证网页、TLS 或业务登录。").FontSize(11).TextColor(c.Theme().TextMuted).Wrap()
					if d.pending != nil {
						ui.Text(c, "正在检查…").FontSize(12)
					}
					if d.result != "" {
						ui.Text(c, d.result).FontSize(12).Wrap()
					}
				})
			})
			if ui.Button(c, "关闭详情").Clicked() {
				a.detailOpen = false
			}
		})
	})
}

// Only explicit TCP endpoints or an explicit HTTP(S) URL are probe targets.
// Ranges, missing ports and UDP-only permissions are not guessed.
func catalogProbeTargets(app vpn.App) []string {
	out := []string{}
	add := func(host, port string) {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 || host == "" || strings.ContainsAny(host, "/\\ \t\r\n") || len(out) >= 4 {
			return
		}
		address := net.JoinHostPort(host, strconv.Itoa(p))
		if !slices.Contains(out, address) {
			out = append(out, address)
		}
	}
	for _, addr := range app.Addresses {
		if protocol := strings.ToLower(addr.Protocol); protocol == "tcp" || protocol == "all" || protocol == "" {
			add(addr.Host, addr.Port)
		}
	}
	if len(out) == 0 {
		if raw := publishedServiceURL(app); raw != "" {
			u, _ := url.Parse(raw)
			port := u.Port()
			if port == "" {
				port = "80"
				if u.Scheme == "https" {
					port = "443"
				}
			}
			add(u.Hostname(), port)
		}
	}
	return out
}

func (a *app) probeCatalogService(d *catalogServiceDetail) {
	s := d.service
	app, disabled, ok := a.mgr.DirectoryApp(s.PointID, s.Generation, s.ResourceVersion, s.ID)
	if !ok || disabled {
		d.result = "服务状态已变化，请重新选择"
		return
	}
	targets := catalogProbeTargets(app)
	if len(targets) == 0 {
		d.result = "没有明确的 TCP 地址和端口可供检查"
		return
	}
	source, err := a.mgr.AcquireRelayShareSource(s.PointID)
	if err != nil {
		d.result = "当前连接未提供安全的服务检查入口"
		return
	}
	results := make(chan string, 1)
	d.pending, d.result = results, ""
	manager, window := a.mgr, a.win
	go func() {
		defer source.Close()
		body := "服务状态已变化，请重新选择"
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		snapshot, err := source.Snapshot(ctx)
		if _, disabled, valid := manager.DirectoryApp(s.PointID, s.Generation, s.ResourceVersion, s.ID); err == nil && valid && !disabled {
			lines := []string{}
			for _, target := range targets {
				attempt, done := context.WithTimeout(ctx, 800*time.Millisecond)
				started := time.Now()
				_, operation, owner := manager.BeginAccess(attempt, "connect", "service_probe", "tcp", target)
				operation.Event.Managed = true
				operation.Event.PlannedPointIDs = []string{s.PointID}
				conn, dialErr := source.DialVPN(attempt, snapshot.Revision, target)
				operation.AddAttempt(s.PointID, s.Generation, s.ResourceVersion, time.Since(started), dialErr)
				if owner {
					operation.Finish(dialErr)
				}
				if conn != nil {
					_ = conn.Close()
				}
				done()
				status := "TCP 未建立"
				if dialErr == nil {
					status = "TCP 已建立"
				}
				lines = append(lines, fmt.Sprintf("%s：%s", target, status))
			}
			if _, disabled, valid := manager.DirectoryApp(s.PointID, s.Generation, s.ResourceVersion, s.ID); valid && !disabled {
				body = strings.Join(lines, "\n")
			}
		}
		results <- body
		if window != nil {
			window.Invalidate()
		}
	}()
}
