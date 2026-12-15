package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

type librarySiteItem struct {
	ID, SiteID, Name, URL, PointRef string
	Favorite                        bool
	LastOpenedAt                    int64
	HasRecent                       bool
	Services                        []catalog.Service
}

func librarySiteItems(d library.Document, recent bool) []librarySiteItem {
	items := []librarySiteItem{}
	last := map[string]int64{}
	for _, r := range d.Local.Recents {
		if r.SiteID != "" {
			last[r.SiteID] = r.LastOpenedAt
		}
	}
	if recent {
		for _, r := range d.Local.Recents {
			item := librarySiteItem{ID: r.ID, SiteID: r.SiteID, Name: r.Name, URL: r.URL, PointRef: r.PointRef, LastOpenedAt: r.LastOpenedAt, HasRecent: true}
			if site, ok := d.Site(r.SiteID); ok {
				item.Favorite = site.Favorite
				if site.URL == r.URL && site.PointRef == r.PointRef {
					item.Name = site.Name
				}
			}
			items = append(items, item)
		}
	} else {
		for _, site := range d.Shared.Sites {
			openedAt, hasRecent := last[site.ID]
			items = append(items, librarySiteItem{ID: site.ID, SiteID: site.ID, Name: site.Name, URL: site.URL, PointRef: site.PointRef, Favorite: site.Favorite, LastOpenedAt: openedAt, HasRecent: hasRecent})
		}
	}
	slices.SortFunc(items, func(a, b librarySiteItem) int {
		if !recent && a.Favorite != b.Favorite {
			if a.Favorite {
				return -1
			}
			return 1
		}
		if n := cmp.Compare(b.LastOpenedAt, a.LastOpenedAt); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return items
}

// Match Android's projection: saved identities plus recent-only websites;
// a recent already linked to a saved site is shown once.
func commonWebsiteItems(d library.Document) []librarySiteItem {
	items := librarySiteItems(d, false)
	for _, item := range librarySiteItems(d, true) {
		if item.SiteID == "" {
			items = append(items, item)
		}
	}
	slices.SortStableFunc(items, func(a, b librarySiteItem) int {
		if a.Favorite != b.Favorite {
			if a.Favorite {
				return -1
			}
			return 1
		}
		if n := cmp.Compare(b.LastOpenedAt, a.LastOpenedAt); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return items
}

// matchingLaunchers never silently reuses a project whose target changed since
// migration. Its custom executable and working directory remain project-owned.
func matchingLaunchers(cfg model.Config, d library.Document, item librarySiteItem) ([]model.LocalApp, bool) {
	out := []model.LocalApp{}
	changed := false
	for _, binding := range d.Local.LaunchBindings {
		if item.SiteID == "" || binding.SiteID != item.SiteID {
			continue
		}
		p := cfg.FindLocalApp(binding.LocalAppID)
		if p == nil {
			continue
		}
		u, err := library.NormalizeURL(p.URL)
		if err != nil || p.Mode != model.LocalAppBrowser || u != item.URL || d.PointRef(p.PointID) != item.PointRef {
			changed = true
			continue
		}
		copy := *p
		copy.Args = slices.Clone(p.Args)
		out = append(out, copy)
	}
	return out, changed
}

type siteEditorDraft struct {
	open                                   bool
	id, name, url, point, originalRef, err string
	favorite                               bool
	revision                               uint64
}

type siteOpenDraft struct {
	open bool
	item librarySiteItem
}

func (a *app) editLibrarySite(item librarySiteItem) {
	d := a.librarySnapshot()
	var ok bool
	if item, ok = currentLibrarySite(d, item); !ok {
		a.setToast("网站已变化，请重新选择")
		return
	}
	point := "未关联"
	if p := a.cfg.Find(d.LocalPointID(item.PointRef)); p != nil {
		point = a.pointChoice(*p)
	}
	a.libraryEditor = siteEditorDraft{open: true, id: item.SiteID, name: item.Name, url: item.URL, originalRef: item.PointRef,
		point: point, favorite: item.Favorite || item.SiteID == "", revision: d.Revision}
}

func (a *app) libraryMutation(m library.Mutation) bool {
	return a.libraryMutationAt(a.librarySnapshot().Revision, m)
}

func (a *app) libraryMutationAt(revision uint64, m library.Mutation) bool {
	s := a.libraryCommands()
	if s == nil {
		return false
	}
	if _, err := s.Mutate(revision, m); err != nil {
		a.setToast(libraryFailureText(appcore.LibraryErrorCode(err)))
		return false
	}
	a.invalidate()
	return true
}

func (a *app) toggleFavorite(item librarySiteItem) {
	d := a.librarySnapshot()
	favorite := !item.Favorite
	if item.SiteID == "" {
		// A service/recent alias may already have saved metadata. Preserve it;
		// multiple identities require an explicit source selection.
		entry := catalog.Entry{Name: item.Name, URL: item.URL, PointRef: item.PointRef, Services: item.Services}
		for _, site := range d.Shared.Sites {
			if site.URL == item.URL && site.PointRef == item.PointRef {
				entry.Saved = append(entry.Saved, site)
			}
		}
		if len(entry.Saved) > 1 {
			a.catalogSources = &catalogSourcesDetail{open: true, entry: entry}
			return
		}
		if len(entry.Saved) == 1 {
			item.SiteID = entry.Saved[0].ID
		}
	}
	current, ok := currentLibrarySite(d, item)
	if !ok {
		a.setToast("网站已变化，请重新选择")
		return
	}
	a.libraryMutationAt(d.Revision, library.Mutation{Operation: "site.upsert", ID: current.SiteID, Name: current.Name, URL: current.URL, PointRef: current.PointRef, Favorite: favorite})
}

// Old search/history snapshots cannot overwrite current saved metadata or
// retarget an action after the site's address or association has changed.
func currentLibrarySite(d library.Document, item librarySiteItem) (librarySiteItem, bool) {
	if item.SiteID == "" {
		return item, true
	}
	site, ok := d.Site(item.SiteID)
	if !ok || site.URL != item.URL || site.PointRef != item.PointRef {
		return item, false
	}
	item.Name, item.Favorite = site.Name, site.Favorite
	return item, true
}

func (a *app) librarySites(c *ui.Context, complete bool) {
	d := a.librarySnapshot()
	if a.libraryCommands() == nil {
		return
	}
	items := commonWebsiteItems(d)
	hasWebsites := len(items) > 0
	if complete {
		items = slices.DeleteFunc(items, func(item librarySiteItem) bool {
			pointName := ""
			if point := a.cfg.Find(d.LocalPointID(item.PointRef)); point != nil {
				pointName = point.Name
			}
			return !catalog.Matches(a.appQuery, item.Name, item.URL, pointName) ||
				a.serviceFilter == 1 && !item.Favorite || a.serviceFilter == 2 && !item.HasRecent
		})
		if a.serviceFilter == 2 {
			slices.SortFunc(items, func(a, b librarySiteItem) int {
				if n := cmp.Compare(b.LastOpenedAt, a.LastOpenedAt); n != 0 {
					return n
				}
				return cmp.Compare(a.ID, b.ID)
			})
		}
	}
	ui.Column(c).Gap(8).Children(func() {
		title := "常用网站"
		if complete {
			title = "收藏与最近使用"
		}
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, title).FontSize(fontSizeSection).Bold()
			if complete {
				ui.Row(c).Grow(1)
				if len(d.Local.Recents) > 0 && quietButton(c, "清空最近使用").FontSize(fontSizeMeta).
					TextColor(c.Theme().TextMuted).Clicked() {
					a.libraryMutation(library.Mutation{Operation: "recent.clear"})
				}
				if quietButton(c, "添加网站收藏").FontSize(fontSizeMeta).
					TextColor(c.Theme().Accent).Clicked() {
					a.editLibrarySite(librarySiteItem{})
				}
			}
		})
		if !complete {
			items = items[:min(len(items), siteTileLimit)]
		} else if len(items) > 0 {
			const pageSize = 32
			a.catalogSiteOffset = min(a.catalogSiteOffset, ((len(items)-1)/pageSize)*pageSize)
			if len(items) > pageSize {
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "上一页网站").Disabled(a.catalogSiteOffset == 0).Clicked() {
						a.catalogSiteOffset = max(0, a.catalogSiteOffset-pageSize)
					}
					ui.Text(c, fmt.Sprintf("第 %d 页，共 %d 个", a.catalogSiteOffset/pageSize+1, len(items))).Font("monospace").FontSize(fontSizeMeta)
					if ui.Button(c, "下一页网站").Disabled(a.catalogSiteOffset+pageSize >= len(items)).Clicked() {
						a.catalogSiteOffset += pageSize
					}
				})
			}
			start := a.catalogSiteOffset
			items = items[start:min(start+pageSize, len(items))]
		}
		if len(items) == 0 {
			if complete && hasWebsites {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "没有匹配的网站。").FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).Wrap()
					if ui.Button(c, "清除搜索和筛选").Label("清除网站搜索和筛选").FontSize(fontSizeMeta).Clicked() {
						a.appQuery = ""
						a.serviceFilter = 0
						a.catalogSiteOffset = 0
						a.catalogOffset = 0
					}
				})
			} else {
				ui.Text(c, "把常用内网网站放在这里，下次直接打开。").FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).Wrap()
			}
		}
		if len(items) > 0 {
			ui.Column(c).Radius(radiusCard).Border(1, hairline(c.Theme())).Background(c.Theme().Surface).Children(func() {
				for i, item := range items {
					if i > 0 {
						divider(c)
					}
					a.librarySiteRow(c, item, complete)
				}
			})
		}
		if !complete && ui.Button(c, "查看全部内网服务").FontSize(fontSizeMeta).Clicked() {
			a.serviceSearchOpen = true
			a.settings.open = false
			a.serviceFilter, a.catalogSiteOffset, a.catalogOffset = 0, 0, 0
			a.appQuery = ""
		}
	})
}

func (a *app) librarySiteRow(c *ui.Context, item librarySiteItem, manage bool) {
	key := "recent:" + item.ID
	if item.SiteID != "" {
		key = "site:" + item.SiteID
	}
	ui.Row(c).Key(key).Padding(8, 12).Gap(8).AlignItems(ui.Center).Children(func() {
		open := ui.ButtonBase(c).Grow(1).MinWidth(0).Label("打开网站 " + item.ID)
		open.Children(func() {
			ui.Column(c).Gap(4).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, item.Name).FontSize(fontSizeBody).Bold().SingleLine().Ellipsis("…")
				ui.Text(c, item.URL).FontSize(fontSizeMeta).TextColor(c.Theme().TextMuted).SingleLine().Ellipsis("…").Tooltip(item.URL)
			})
		})
		if open.Clicked() {
			a.openLibrarySite(item)
		}
		if manage {
			ui.PopoverMenuButton(c, "", func(m *ui.Menu) {
				favorite := "收藏"
				if item.Favorite {
					favorite = "取消收藏"
				}
				if m.Item(favorite).Chosen() {
					a.toggleFavorite(item)
				}
				if m.Item("编辑网站").Chosen() {
					a.editLibrarySite(item)
				}
				if item.SiteID != "" && m.Item("删除网站").Chosen() {
					a.libraryDeleting = item.SiteID
				}
			}).Label("网站操作 " + item.ID).FontSize(fontSizeMeta)
		}
	})
}

func (a *app) libraryDialogs(c *ui.Context) {
	if e := &a.libraryEditor; e.open {
		ui.Modal(c, &e.open, func() {
			ui.Column(c).Width(a.dialogWidth(dialogRegular)).Gap(12).Children(func() {
				dialogHeader(c, "保存网站", "网站与本机浏览器项目分别保存；关联接入点用于整理，不授予访问权限。")
				ui.Field(c, "网站名称", func() { ui.TextInput(c, &e.name) })
				ui.Field(c, "网站地址", func() { ui.TextInput(c, &e.url).Placeholder("https://portal.example/") })
				choices := []string{"未关联"}
				for _, p := range a.cfg.Points {
					choices = append(choices, a.pointChoice(p))
				}
				ui.Field(c, "关联接入点", func() { selectBox(c, &e.point, choices) })
				ui.Checkbox(c, &e.favorite, "收藏网站")
				if e.err != "" {
					ui.Text(c, e.err).TextColor(c.Theme().Danger).Wrap()
					if ui.Button(c, "重新载入网站资料").Clicked() {
						if site, ok := a.librarySnapshot().Site(e.id); ok {
							a.editLibrarySite(librarySiteItem{SiteID: site.ID, Name: site.Name, URL: site.URL, PointRef: site.PointRef, Favorite: site.Favorite})
						} else if e.id == "" {
							e.revision = a.librarySnapshot().Revision
							e.err = ""
						} else {
							e.open = false
						}
					}
				}
				dialogFooter(c, func() {
					ui.Row(c).Grow(1)
					if ui.Button(c, "取消保存网站").Clicked() {
						e.open = false
					}
					if ui.PrimaryButton(c, "保存网站").Label("确认保存网站").Clicked() {
						ref := e.originalRef
						if e.point != "未关联" {
							for _, p := range a.cfg.Points {
								if a.pointChoice(p) == e.point {
									ref = a.librarySnapshot().PointRef(p.ID)
									break
								}
							}
						}
						if e.point == "未关联" && a.librarySnapshot().LocalPointID(e.originalRef) != "" {
							ref = ""
						}
						_, err := a.libraryCommands().Mutate(e.revision, library.Mutation{Operation: "site.upsert", ID: e.id, Name: strings.TrimSpace(e.name), URL: e.url, PointRef: ref, Favorite: e.favorite})
						if err != nil {
							e.err = libraryFailureText(appcore.LibraryErrorCode(err))
						} else {
							e.open = false
						}
					}
				})
			})
		})
	}
	if a.libraryDeleting != "" {
		open := true
		ui.Modal(c, &open, func() {
			ui.Column(c).Width(a.dialogWidth(dialogRegular)).Gap(12).Children(func() {
				dialogHeader(c, "删除网站", "同时删除此网站的最近记录和本机启动关联；原浏览器项目保留。")
				dialogFooter(c, func() {
					ui.Row(c).Grow(1)
					if ui.Button(c, "取消删除网站").Clicked() {
						a.libraryDeleting = ""
					}
					if ui.Button(c, "确认删除网站").Clicked() && a.libraryMutation(library.Mutation{Operation: "site.delete", ID: a.libraryDeleting}) {
						a.libraryDeleting = ""
					}
				})
			})
		})
		if !open {
			a.libraryDeleting = ""
		}
	}
	a.libraryOpenDialog(c)
}

func (a *app) libraryOpenDialog(c *ui.Context) {
	o := &a.libraryOpening
	if !o.open {
		return
	}
	d := a.librarySnapshot()
	item := o.item
	if item.SiteID != "" {
		current, ok := d.Site(item.SiteID)
		if !ok || current.URL != item.URL || current.PointRef != item.PointRef {
			o.open = false
			a.setToast("网站已变化，请重新选择")
			return
		}
	}
	launchers, changed := matchingLaunchers(a.cfg, d, item)
	ui.Modal(c, &o.open, func() {
		ui.Column(c).Width(a.dialogWidth(dialogRegular)).Gap(12).Children(func() {
			dialogHeader(c, "打开网站", item.Name)
			ui.Scroll(c).MaxHeight(a.dialogBodyMaxHeight()).Children(func() {
				ui.Column(c).Gap(8).Children(func() {
					if changed {
						ui.Text(c, "本机启动配置已变化。可选择下方普通打开，或到本机软件核对项目。").TextColor(c.Theme().Warning).Wrap()
					}
					for _, launcher := range launchers {
						if ui.Button(c, "使用项目："+launcher.Name).Label("使用网站项目 " + launcher.ID).Clicked() {
							if a.libraryWebsiteAllowed(item, launcher.PointID) {
								a.startLocalApp(launcher.ID)
							}
							o.open = false
						}
					}
					if item.SiteID != "" {
						for _, project := range a.cfg.LocalApps {
							if project.Mode != model.LocalAppBrowser || slices.ContainsFunc(launchers, func(p model.LocalApp) bool { return p.ID == project.ID }) {
								continue
							}
							u, err := library.NormalizeURL(project.URL)
							if err != nil || u != item.URL || d.PointRef(project.PointID) != item.PointRef {
								continue
							}
							if ui.Button(c, "关联项目："+project.Name).Label("关联网站项目 " + project.ID).Clicked() {
								a.libraryMutation(library.Mutation{Operation: "launch.bind", SiteID: item.SiteID, LocalAppID: project.ID})
							}
						}
					}
					ui.Text(c, "使用代理浏览器打开（沿用当前模式的代理规则）：").FontSize(fontSizeMeta).Wrap()
					pointID := d.LocalPointID(item.PointRef)
					for _, point := range a.cfg.Points {
						if pointID != "" && point.ID != pointID {
							continue
						}
						v, ok := a.mgr.View(point.ID)
						if !ok {
							continue
						}
						if ui.Button(c, point.Name+" · "+v.State.Label()).Label("用接入点打开网站 " + point.ID).Clicked() {
							if v.State != vpn.StateOnline {
								a.revealPointID = point.ID
								a.goTab(0)
								a.setToast("请先连接这个接入点，再打开网站")
							} else {
								a.openLibraryWebsite(item, point.ID)
							}
							o.open = false
						}
					}
					if len(a.cfg.Points) == 0 {
						ui.Text(c, "请先添加接入点，再选择打开方式。").Wrap()
					}
				})
			})
			dialogFooter(c, func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "取消").Label("取消打开网站").FontSize(fontSizeMeta).Clicked() {
					o.open = false
				}
			})
		})
	})
}
