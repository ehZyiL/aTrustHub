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
			item := librarySiteItem{ID: r.ID, SiteID: r.SiteID, Name: r.Name, URL: r.URL, PointRef: r.PointRef, LastOpenedAt: r.LastOpenedAt}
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
			items = append(items, librarySiteItem{ID: site.ID, SiteID: site.ID, Name: site.Name, URL: site.URL, PointRef: site.PointRef, Favorite: site.Favorite, LastOpenedAt: last[site.ID]})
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
	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "我的网站").FontSize(14).Bold()
			if !complete && ui.Button(c, "搜索网站和服务").FontSize(12).Clicked() {
				a.serviceSearchOpen = true
				a.settings.open = false
			}
			if ui.Button(c, "收藏").Label("显示收藏网站").FontSize(12).Clicked() {
				a.libraryRecent = false
				a.libraryListPage = 0
			}
			if ui.Button(c, "最近").Label("显示最近网站").FontSize(12).Clicked() {
				a.libraryRecent = true
				a.libraryListPage = 0
			}
			if ui.Button(c, "添加网站").FontSize(12).Clicked() {
				a.editLibrarySite(librarySiteItem{})
			}
			if !complete && ui.Button(c, "全部网站").FontSize(12).Clicked() {
				a.libraryListOpen = true
				a.libraryListPage = 0
			}
			if a.libraryRecent && len(d.Local.Recents) > 0 && ui.Button(c, "清空最近").FontSize(12).Clicked() {
				a.libraryMutation(library.Mutation{Operation: "recent.clear"})
			}
		})
		items := librarySiteItems(d, a.libraryRecent)
		if !complete {
			if !a.libraryRecent {
				items = slices.DeleteFunc(items, func(item librarySiteItem) bool { return !item.Favorite })
			}
			items = items[:min(len(items), siteTileLimit)]
		} else if len(items) > 0 {
			const pageSize = 32
			a.libraryListPage = min(a.libraryListPage, (len(items)-1)/pageSize)
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "上一页网站").Disabled(a.libraryListPage == 0).Clicked() {
					a.libraryListPage--
				}
				ui.Text(c, fmt.Sprintf("第 %d 页，共 %d 项", a.libraryListPage+1, len(items))).FontSize(11)
				if ui.Button(c, "下一页网站").Disabled((a.libraryListPage+1)*pageSize >= len(items)).Clicked() {
					a.libraryListPage++
				}
			})
			start := a.libraryListPage * pageSize
			items = items[start:min(start+pageSize, len(items))]
		}
		if len(items) == 0 {
			text := "添加或收藏常用网站，离线也能找到。"
			if a.libraryRecent {
				text = "成功启动浏览器后会显示在这里；不代表网站已经连通。"
			}
			ui.Text(c, text).FontSize(12).TextColor(c.Theme().TextMuted).Wrap()
		}
		for _, item := range items {
			ui.Column(c).Gap(4).Padding(8).Radius(8).Background(c.Theme().SurfaceHover).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, item.Name).FontSize(13).Bold()
					label := "未关联"
					if point := a.cfg.Find(d.LocalPointID(item.PointRef)); point != nil {
						label = point.Name + " · 离线"
						if v, ok := a.mgr.View(point.ID); ok {
							label = point.Name + " · " + v.State.Label()
						}
					}
					ui.Text(c, label).FontSize(11).TextColor(c.Theme().TextMuted)
					if ui.Button(c, "打开").Label("打开网站 " + item.ID).FontSize(12).Clicked() {
						a.libraryOpening = siteOpenDraft{true, item}
					}
					favorite := "收藏"
					if item.Favorite {
						favorite = "取消收藏"
					}
					if ui.Button(c, favorite).Label(favorite + " " + item.ID).FontSize(12).Clicked() {
						a.toggleFavorite(item)
					}
					if ui.Button(c, "编辑").Label("编辑网站 " + item.ID).FontSize(12).Clicked() {
						a.editLibrarySite(item)
					}
					if item.SiteID != "" && ui.Button(c, "删除").Label("删除网站 "+item.ID).FontSize(12).Clicked() {
						a.libraryDeleting = item.SiteID
					}
				})
				ui.Text(c, item.URL).FontSize(11).TextColor(c.Theme().TextMuted).Ellipsis("…").Tooltip(item.URL)
			})
		}
	})
}

func (a *app) libraryDialogs(c *ui.Context) {
	if a.libraryListOpen {
		ui.Modal(c, &a.libraryListOpen, func() {
			ui.Column(c).Width(dialogWide).Gap(10).Children(func() {
				dialogHeader(c, "全部网站", "已保存的网站与本机最近打开记录")
				ui.Scroll(c).MaxHeight(a.dialogBodyMaxHeight()).Children(func() { a.librarySites(c, true) })
				if ui.Button(c, "关闭网站列表").Clicked() {
					a.libraryListOpen = false
				}
			})
		})
	}
	if e := &a.libraryEditor; e.open {
		ui.Modal(c, &e.open, func() {
			ui.Column(c).Width(dialogRegular).Gap(10).Children(func() {
				dialogHeader(c, "保存网站", "网站与本机浏览器项目分别保存；关联接入点用于整理，不授予访问权限。")
				ui.Field(c, "网站名称", func() { ui.TextInput(c, &e.name) })
				ui.Field(c, "网站地址", func() { ui.TextInput(c, &e.url).Placeholder("https://portal.example/") })
				choices := []string{"未关联"}
				for _, p := range a.cfg.Points {
					choices = append(choices, a.pointChoice(p))
				}
				ui.Field(c, "关联接入点", func() { ui.Select(c, &e.point, choices) })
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
			ui.Column(c).Width(dialogRegular).Gap(10).Children(func() {
				dialogHeader(c, "删除网站", "同时删除此网站的最近记录和本机启动关联；原浏览器项目保留。")
				if ui.Button(c, "取消删除网站").Clicked() {
					a.libraryDeleting = ""
				}
				if ui.Button(c, "确认删除网站").Clicked() && a.libraryMutation(library.Mutation{Operation: "site.delete", ID: a.libraryDeleting}) {
					a.libraryDeleting = ""
				}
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
		ui.Column(c).Width(dialogRegular).Gap(10).Children(func() {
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
					ui.Text(c, "使用代理浏览器打开（沿用当前模式的代理规则）：").FontSize(12).Wrap()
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
			if ui.Button(c, "取消打开网站").Clicked() {
				o.open = false
			}
		})
	})
}
