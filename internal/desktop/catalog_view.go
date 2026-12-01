package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

type catalogBuild struct {
	index    *catalog.Index
	revision uint64
	versions []vpn.DirectoryVersion
}

type desktopCatalog struct {
	catalogBuild
	pending <-chan catalogBuild
	query   catalog.Query
	page    catalog.Page
	queried bool
}

func publishedServiceURL(app vpn.App) string {
	for _, raw := range []string{app.AccessEntry, app.AppAddress, app.AccessAddress} {
		if u := library.PublishedWebURL(raw); u != "" {
			return u
		}
	}
	return ""
}

func buildDesktopCatalog(d library.Document, points []vpn.DirectoryPoint) catalogBuild {
	in := catalog.Input{Library: d}
	result := catalogBuild{revision: d.Revision}
	for _, point := range points {
		v := point.Version
		result.versions = append(result.versions, v)
		in.Points = append(in.Points, catalog.Point{ID: v.ID, Name: v.Name, Online: v.State == vpn.StateOnline})
		in.Incomplete = in.Incomplete || point.Incomplete
		for _, app := range point.Apps {
			in.Services = append(in.Services, catalog.Service{
				ID: app.ID, PointID: v.ID, PointName: v.Name, Generation: v.Generation, ResourceVersion: v.ResourceVersion,
				Name: app.Name, Description: app.Description, Tags: []string{app.GroupName, app.NodeGroupName, app.TypeLabel()},
				URL: publishedServiceURL(app), Addresses: app.AddressLines(), Disabled: slices.Contains(point.DisabledApps, app.ID),
			})
		}
	}
	result.index = catalog.Build(in)
	return result
}

// refreshCatalog publishes results only while their inputs are still current.
// There is at most one build in flight and all cache writes are on the UI thread.
func (a *app) refreshCatalog() {
	d := a.librarySnapshot()
	versions := a.mgr.DirectoryVersions()
	cache := &a.serviceCatalog
	select {
	case result := <-cache.pending:
		cache.pending = nil
		if result.revision == d.Revision && slices.Equal(result.versions, versions) {
			cache.catalogBuild = result
			cache.queried = false
		}
	default:
	}
	if cache.pending != nil || (cache.index != nil && cache.revision == d.Revision && slices.Equal(cache.versions, versions)) {
		return
	}
	results := make(chan catalogBuild, 1)
	cache.pending = results
	manager, window := a.mgr, a.win
	go func() {
		results <- buildDesktopCatalog(d, manager.DirectorySnapshot(catalog.MaxServicesPerPoint, catalog.MaxServices))
		if window != nil {
			window.Invalidate()
		}
	}()
}

func (a *app) catalogPage() catalog.Page {
	cache := &a.serviceCatalog
	if cache.index == nil {
		return catalog.Page{NextOffset: -1}
	}
	sources := []string{"all", "favorites", "recent", "services"}
	q := catalog.Query{Text: a.appQuery, Filter: sources[min(max(a.catalogSource, 0), 3)], Enabled: appFilterValue(a.appFilterIndex), Offset: a.catalogOffset, Limit: 32}
	if !cache.queried || q != cache.query {
		if q.Text != cache.query.Text || q.Filter != cache.query.Filter || q.Enabled != cache.query.Enabled {
			q.Offset, a.catalogOffset = 0, 0
		}
		cache.page = cache.index.Search(q)
		if q.Offset >= cache.page.Total && q.Offset > 0 {
			q.Offset, a.catalogOffset = 0, 0
			cache.page = cache.index.Search(q)
		}
		cache.query, cache.queried = q, true
	}
	return cache.page
}

func (a *app) appsSection(c *ui.Context) {
	if a.gatewayGroupsOpen {
		ui.Column(c).Grow(1).MinHeight(0).Gap(8).Children(func() {
			if ui.Button(c, "返回统一搜索").Clicked() {
				a.gatewayGroupsOpen = false
			}
			a.gatewayAppsSection(c)
		})
		return
	}
	a.refreshCatalog()
	page := a.catalogPage()
	t := c.Theme()
	ui.Column(c).Grow(1).MinHeight(0).Gap(10).Children(func() {
		pageBar(c, "内网服务", fmt.Sprintf("%d 项", page.Total), func() {
			if a.serviceSearchOpen && ui.Button(c, "返回首页").FontSize(12).Clicked() {
				a.goTab(0)
			}
			if ui.Button(c, "网络授权与路由").FontSize(12).Clicked() {
				a.openRoutes()
			}
			if ui.Button(c, "按接入点管理").FontSize(12).Clicked() {
				a.gatewayGroupsOpen = true
			}
		})
		ui.SearchField(c, &a.appQuery).Placeholder("搜索网站、服务、地址或接入点").Label("搜索网站和服务").MinWidth(0)
		ui.Row(c).Gap(8).Wrap().Children(func() {
			ui.Segmented(c, &a.catalogSource, "全部", "收藏", "最近", "网关服务").Label("筛选来源")
			ui.Segmented(c, &a.appFilterIndex, "所有状态", "已启用", "未启用").Label("过滤资源")
			if ui.Button(c, "添加网站").FontSize(12).Clicked() {
				a.editLibrarySite(librarySiteItem{})
			}
		})
		a.libraryNotice(c)
		if a.serviceCatalog.pending != nil {
			ui.Text(c, "正在更新服务列表…").FontSize(12).TextColor(t.TextMuted)
		}
		if page.Incomplete {
			ui.Text(c, "部分网关资源尚未完整加载，或摘要已截断；搜索结果可能不完整。").FontSize(12).TextColor(t.Warning).Wrap()
		}
		ui.Scroll(c).Grow(1).MinHeight(0).ScrollbarInsets(6, 2, 6, 0).Children(func() {
			ui.Column(c).Gap(8).Children(func() {
				if page.Total == 0 && a.serviceCatalog.pending == nil {
					noResults(c, "没有匹配的网站或服务", "试试其他名称、地址或接入点；离线时仍可搜索已保存的网站。")
				}
				for _, entry := range page.Entries {
					a.catalogRow(c, entry)
				}
			})
		})
		if page.Total > 32 {
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "上一页服务").Disabled(a.catalogOffset == 0).Clicked() {
					a.catalogOffset = max(0, a.catalogOffset-32)
				}
				ui.Text(c, fmt.Sprintf("第 %d 页", a.catalogOffset/32+1)).FontSize(12)
				if ui.Button(c, "下一页服务").Disabled(page.NextOffset < 0).Clicked() {
					a.catalogOffset = page.NextOffset
				}
			})
		}
	})
}

func catalogItem(entry catalog.Entry) librarySiteItem {
	item := librarySiteItem{Name: entry.Name, URL: entry.URL, PointRef: entry.PointRef, Favorite: entry.Favorite, Services: entry.Services}
	if len(entry.Saved) == 1 {
		site := entry.Saved[0]
		item.ID, item.SiteID, item.Name, item.Favorite = site.ID, site.ID, site.Name, site.Favorite
	}
	return item
}

func catalogSourceText(e catalog.Entry) string {
	parts := []string{}
	if len(e.Saved) > 0 {
		parts = append(parts, "已保存")
	}
	if len(e.Recents) > 0 {
		parts = append(parts, "最近打开")
	}
	if len(e.Services) > 0 {
		parts = append(parts, fmt.Sprintf("网关发布 · %d 个服务", len(e.Services)))
	}
	if e.PointID == "" {
		parts = append(parts, "未关联本机接入点")
	} else {
		parts = append(parts, e.PointName)
		if !e.Online {
			parts = append(parts, "离线")
		}
	}
	return strings.Join(parts, " · ")
}

func (a *app) catalogRow(c *ui.Context, entry catalog.Entry) {
	t := c.Theme()
	ui.Column(c).Padding(10, 14).Gap(5).Radius(8).Border(1, t.Border).Background(t.Surface).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, entry.Name).FontSize(13).Bold().Grow(1).Ellipsis("…").OnClick(func() { a.openCatalogEntry(entry) })
			if len(entry.Services) > 0 {
				if ui.Button(c, "服务详情").Label("服务详情 " + entry.Key).FontSize(11).Clicked() {
					a.openCatalogEntry(entry)
				}
			}
			if entry.URL != "" {
				if len(entry.Saved) > 1 {
					if ui.Button(c, "选择网站来源").Label("选择网站来源 " + entry.Key).FontSize(11).Clicked() {
						a.catalogSources = &catalogSourcesDetail{open: true, entry: entry}
					}
				} else {
					if ui.Button(c, "打开网站").Label("打开搜索网站 " + entry.Key).FontSize(11).Clicked() {
						if a.catalogWebAllowed(entry) {
							a.libraryOpening = siteOpenDraft{true, catalogItem(entry)}
						}
					}
					label := "收藏"
					if entry.Favorite {
						label = "取消收藏"
					}
					if ui.Button(c, label).Label("收藏搜索网站 " + entry.Key).FontSize(11).Clicked() {
						a.toggleFavorite(catalogItem(entry))
					}
					if len(entry.Saved) > 0 && ui.Button(c, "编辑").Label("编辑搜索网站 "+entry.Key).FontSize(11).Clicked() {
						a.editLibrarySite(catalogItem(entry))
					}
				}
			}
		})
		ui.Text(c, catalogSourceText(entry)).FontSize(11).TextColor(t.TextMuted).Ellipsis("…")
		if entry.URL != "" {
			ui.Text(c, entry.URL).FontSize(11).TextColor(t.TextMuted).Ellipsis("…")
		}
		if len(entry.Services) == 1 {
			s := entry.Services[0]
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, strings.Join(s.Tags, " · ")).FontSize(11).TextColor(t.TextMuted).Grow(1).Ellipsis("…")
				label := "停用代理"
				if s.Disabled {
					label = "启用代理"
					ui.Text(c, "未启用").FontSize(11).TextColor(t.Warning)
				}
				if ui.Button(c, label).Label("切换服务 " + entry.Key).FontSize(11).Clicked() {
					a.toggleCatalogService(s)
				}
			})
		}
	})
}

// A saved alias must not create a second path around a disabled service.
// The browser still uses the normal proxy/routing authorization afterwards.
func (a *app) catalogWebAllowed(entry catalog.Entry) bool {
	for _, s := range entry.Services {
		app, disabled, ok := a.mgr.DirectoryApp(s.PointID, s.Generation, s.ResourceVersion, s.ID)
		if !ok || publishedServiceURL(app) != s.URL {
			a.setToast("服务列表已变化，请刷新后重试")
			return false
		}
		if disabled {
			a.setToast("关联服务未启用，请先在服务详情中启用代理")
			return false
		}
	}
	return true
}

func (a *app) toggleCatalogService(s catalog.Service) {
	_, disabled, ok := a.mgr.DirectoryApp(s.PointID, s.Generation, s.ResourceVersion, s.ID)
	if !ok || disabled != s.Disabled {
		a.setToast("服务状态已变化，请刷新后重试")
		return
	}
	a.setAppEnabled(s.PointID, s.ID, disabled)
}
