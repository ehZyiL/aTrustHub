package desktop

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

type catalogPointStatus struct {
	Incomplete       bool
	Truncated        bool
	ResourcesMissing bool
}

type catalogBuild struct {
	index         *catalog.Index
	revision      uint64
	versions      []vpn.DirectoryVersion
	pointStatuses map[string]catalogPointStatus
	incomplete    bool
	truncated     bool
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
	in := catalog.Input{Library: d, SeparateServices: true}
	result := catalogBuild{revision: d.Revision, pointStatuses: map[string]catalogPointStatus{}}
	for _, point := range points {
		v := point.Version
		result.versions = append(result.versions, v)
		result.pointStatuses[v.ID] = catalogPointStatus{
			Incomplete:       point.Incomplete,
			Truncated:        point.Truncated,
			ResourcesMissing: point.ResourcesMissing,
		}
		in.Points = append(in.Points, catalog.Point{ID: v.ID, Name: v.Name, Online: v.State == vpn.StateOnline})
		in.Incomplete = in.Incomplete || point.ResourcesMissing || (point.Incomplete && !point.Truncated)
		in.Truncated = in.Truncated || point.Truncated
		for _, app := range point.Apps {
			in.Services = append(in.Services, catalog.Service{
				ID: app.ID, PointID: v.ID, PointName: v.Name, Generation: v.Generation, ResourceVersion: v.ResourceVersion,
				Name: app.Name, Description: app.Description, Tags: []string{app.GroupName, app.NodeGroupName, app.TypeLabel()},
				URL: publishedServiceURL(app), Addresses: app.AddressLines(), Disabled: slices.Contains(point.DisabledApps, app.ID),
			})
		}
	}
	result.index = catalog.Build(in)
	page := result.index.Search(catalog.Query{Limit: 1})
	result.incomplete = in.Incomplete
	result.truncated = page.Truncated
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
	q := catalog.Query{Text: a.appQuery, Filter: "services", Offset: a.catalogOffset, Limit: 32}
	if a.serviceFilter == 3 {
		q.Enabled = "on"
	}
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

func (a *app) retryCatalog() {
	cache := &a.serviceCatalog
	cache.index = nil
	cache.catalogBuild = catalogBuild{}
	cache.queried = false
	a.refreshCatalog()
	a.invalidate()
}

func (a *app) appsSection(c *ui.Context) {
	a.refreshCatalog()
	t := c.Theme()
	ui.Column(c).Grow(1).MinHeight(0).Gap(12).Children(func() {
		pageBar(c, "", "常用网站与网关服务，集中在这里。", func() {
			if a.serviceSearchOpen && ui.Button(c, "返回首页").FontSize(fontSizeMeta).Clicked() {
				a.goTab(0)
			}
		})
		if ui.SearchField(c, &a.appQuery).Placeholder("搜索网站、服务名称或地址").Label("搜索网站和服务").MinWidth(0).Changed() {
			a.catalogSiteOffset, a.catalogOffset = 0, 0
		}
		if ui.Segmented(c, &a.serviceFilter, "全部", "收藏", "最近", "已启用").Label("筛选内网服务").Changed() {
			a.catalogSiteOffset, a.catalogOffset = 0, 0
		}
		ui.Scroll(c).Grow(1).MinHeight(0).ScrollbarInsets(6, 2, 6, 0).Children(func() {
			// Keep the overlay scrollbar and its drag target outside the cards.
			ui.Column(c).Padding(0, 16, 0, 0).Gap(16).Children(func() {
				a.libraryNotice(c)
				a.librarySites(c, true)
				ui.Column(c).Gap(8).Children(func() {
					ui.Text(c, "网关发布").FontSize(fontSizeSection).Bold().Tooltip("网关发布指服务器下发给你的内网服务列表")
					ui.Text(c, "服务器发布给你的内网服务列表").FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
					if a.serviceCatalog.pending != nil {
						ui.Text(c, "正在更新服务列表…").FontSize(fontSizeMeta).TextColor(t.TextMuted)
					} else {
						if a.serviceCatalog.incomplete {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, "部分网关资源尚未完整加载，稍后会自动更新；重新读取会基于当前已收到的网关资源重建列表，不会强制网关重新登录或重新下发。").FontSize(fontSizeMeta).TextColor(t.Warning).Wrap()
								if ui.Button(c, "重新读取服务列表").Label("重新读取不完整的服务列表").FontSize(fontSizeMeta).Clicked() {
									a.retryCatalog()
								}
							})
						}
						if a.serviceCatalog.truncated {
							ui.Text(c, "部分服务超过显示上限或资源被截断，未全部显示（重新读取无法恢复）。").FontSize(fontSizeMeta).TextColor(t.Warning).Wrap()
						}
					}
					a.gatewayAppsSection(c)
				})
			})
		})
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
