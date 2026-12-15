package desktop

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func TestRecentAndStaleSiteActionsPreserveCurrentMetadata(t *testing.T) {
	a := layoutApp(t)
	site := a.librarySnapshot().Shared.Sites[0]
	stale := librarySiteItem{SiteID: site.ID, Name: site.Name, URL: site.URL, PointRef: site.PointRef, Favorite: true}
	a.browserOpened(site.Name, site.URL, a.librarySnapshot().LocalPointID(site.PointRef), site.ID)
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: site.ID, Name: "Renamed", URL: site.URL, PointRef: site.PointRef, Favorite: true}) {
		t.Fatal("rename failed")
	}
	recent := librarySiteItems(a.librarySnapshot(), true)[0]
	if recent.Name != "Renamed" {
		t.Fatal("recent alias did not use current title")
	}
	a.toggleFavorite(stale)
	current, _ := a.librarySnapshot().Site(site.ID)
	if current.Name != "Renamed" || current.Favorite {
		t.Fatal("stale favorite action overwrote current metadata", current)
	}
	a.editLibrarySite(stale)
	if a.libraryEditor.name != "Renamed" || a.libraryEditor.favorite || a.libraryEditor.revision != a.librarySnapshot().Revision {
		t.Fatal("editor mixed an old record with a new revision")
	}
	a.libraryEditor.open = false
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: site.ID, Name: "New target", URL: "https://changed.test/", PointRef: site.PointRef, Favorite: true}) {
		t.Fatal("retarget failed")
	}
	before := a.librarySnapshot().Revision
	a.toggleFavorite(stale)
	a.editLibrarySite(stale)
	if a.librarySnapshot().Revision != before || a.libraryEditor.open {
		t.Fatal("stale target was accepted")
	}
}

func TestServiceFavoritePreservesExistingSavedName(t *testing.T) {
	a := layoutApp(t)
	site := a.librarySnapshot().Shared.Sites[0]
	a.toggleFavorite(librarySiteItem{SiteID: site.ID, Name: site.Name, URL: site.URL, PointRef: site.PointRef, Favorite: true})
	a.toggleFavorite(librarySiteItem{Name: "Gateway title", URL: site.URL, PointRef: site.PointRef})
	current, _ := a.librarySnapshot().Site(site.ID)
	if !current.Favorite || current.Name != site.Name {
		t.Fatal("service alias overwrote saved metadata", current)
	}
}

func TestWebsiteOpenChoicesScrollAtMinimumWindow(t *testing.T) {
	for _, projects := range []bool{false, true} {
		t.Run(fmt.Sprint("projects=", projects), func(t *testing.T) {
			a := layoutApp(t)
			a.windowH = 520
			site := a.librarySnapshot().Shared.Sites[0]
			item := librarySiteItem{Name: "Unbound", URL: "https://unbound.test/"}
			lastLabel := ""
			for i := 0; i < 20; i++ {
				id := fmt.Sprintf("choice-%d", i)
				if projects {
					item = librarySiteItem{SiteID: site.ID, Name: site.Name, URL: site.URL, PointRef: site.PointRef}
					a.cfg.LocalApps = append(a.cfg.LocalApps, model.LocalApp{ID: id, Name: id, Mode: model.LocalAppBrowser, URL: site.URL, PointID: a.librarySnapshot().LocalPointID(site.PointRef)})
					lastLabel = "关联网站项目 " + id
				} else {
					a.cfg.Points = append(a.cfg.Points, model.AccessPoint{ID: id, Name: id, Server: "offline.test", Port: 443})
					lastLabel = "用接入点打开网站 " + id
				}
			}
			a.mgr.Apply(a.cfg)
			a.libraryOpening = siteOpenDraft{true, item}
			tt := ui.NewTester(a.libraryOpenDialog, 720, 520)
			tt.Frame()
			footer, ok := tt.Find("取消打开网站")
			if !ok || footer.Y < 0 || footer.Y+footer.H > 520 {
				t.Fatal("cancel hidden by long choices", footer)
			}
			tt.Scroll(400, 260, 0, 10000)
			tt.Frame()
			last, ok := tt.Find(lastLabel)
			if !ok || last.Y < 0 || last.Y+last.H > footer.Y {
				t.Fatal("last choice not reachable after scrolling", last, footer)
			}
			if err := tt.Click("取消打开网站"); err != nil || a.libraryOpening.open {
				t.Fatal("cancel not actionable", err)
			}
		})
	}
}

func TestLibraryWebsiteListFavoritesRecentAndIndependentDeletion(t *testing.T) {
	a := layoutApp(t)
	d := a.librarySnapshot()
	if len(d.Shared.Sites) != 2 {
		t.Fatal("legacy browser migration missing")
	}
	first := d.Shared.Sites[0]
	item := librarySiteItem{ID: first.ID, SiteID: first.ID, Name: first.Name, URL: first.URL, PointRef: first.PointRef, Favorite: true}
	a.browserOpened(first.Name, first.URL, d.LocalPointID(first.PointRef), first.ID)
	a.toggleFavorite(item)
	d = a.librarySnapshot()
	if site, ok := d.Site(first.ID); !ok || site.Favorite || len(d.Local.Recents) != 1 {
		t.Fatal("unfavorite deleted site/history")
	}
	if got := librarySiteItems(d, true); len(got) != 1 || got[0].SiteID != first.ID || got[0].Favorite {
		t.Fatal("recent list ignored independent favorite state")
	}
	if !a.libraryMutation(library.Mutation{Operation: "recent.clear"}) || len(a.librarySnapshot().Shared.Sites) != 2 {
		t.Fatal("clear removed saved sites")
	}
	if !a.libraryMutation(library.Mutation{Operation: "site.delete", ID: first.ID}) {
		t.Fatal("delete failed")
	}
	if len(a.cfg.LocalApps) != 3 {
		t.Fatal("website deletion removed a local project")
	}
}

func TestExplicitLauncherBindingValidatesCurrentURLAndPoint(t *testing.T) {
	a := layoutApp(t)
	d := a.librarySnapshot()
	site := d.Shared.Sites[0]
	launchers, _ := matchingLaunchers(a.cfg, d, librarySiteItem{SiteID: site.ID, URL: site.URL, PointRef: site.PointRef})
	project := launchers[0]
	project.ID = "second-browser-project"
	if _, _, err := a.store.Commit(0, func(cfg *model.Config) error {
		for i := range cfg.Points {
			if cfg.Points[i].Username == "" {
				cfg.Points[i].Username = "test-user"
			}
		}
		cfg.LocalApps = append(cfg.LocalApps, project)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.libraryCommands().Reconcile(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.libraryCommands().Mutate(0, library.Mutation{Operation: "launch.bind", SiteID: site.ID, LocalAppID: project.ID}); err != nil {
		t.Fatal(err)
	}
	a.setConfig(a.store.Config())
	d = a.librarySnapshot()
	launchers, changed := matchingLaunchers(a.cfg, d, librarySiteItem{SiteID: site.ID, URL: site.URL, PointRef: site.PointRef})
	if changed || len(launchers) != 2 {
		t.Fatal("lost alternative launch configuration")
	}
	if _, _, err := a.store.Commit(0, func(cfg *model.Config) error { cfg.FindLocalApp(project.ID).URL = "https://other.test/"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.libraryCommands().Mutate(0, library.Mutation{Operation: "launch.bind", SiteID: site.ID, LocalAppID: project.ID}); !errors.Is(err, library.ErrConflict) {
		t.Fatal("bound a changed project", err)
	}
}

func TestWebsiteLaunchBindingRejectsEditedProjectWithoutChangingSite(t *testing.T) {
	a := layoutApp(t)
	d := a.librarySnapshot()
	first := d.Shared.Sites[0]
	item := librarySiteItem{SiteID: first.ID, URL: first.URL, PointRef: first.PointRef}
	launchers, changed := matchingLaunchers(a.cfg, d, item)
	if changed || len(launchers) != 1 {
		t.Fatal("valid project binding not retained")
	}
	cfg := a.cfg.Clone()
	p := cfg.FindLocalApp(launchers[0].ID)
	p.URL = "https://changed.example.test/"
	launchers, changed = matchingLaunchers(cfg, d, item)
	if !changed || len(launchers) != 0 {
		t.Fatal("changed project reused silently")
	}
	if current, ok := d.Site(first.ID); !ok || current.URL != first.URL {
		t.Fatal("project edit overwrote saved site")
	}
}

func TestLibraryEditorAndRecentViewHaveVisibleActions(t *testing.T) {
	a := layoutApp(t)
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, true); a.libraryDialogs(c) }, 1120, 780)
	tt.Frame()
	if err := tt.Click("添加网站收藏"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.libraryEditor.open {
		t.Fatal("site editor absent")
	}
	a.libraryEditor.name, a.libraryEditor.url = "新门户", "https://new.example.test/"
	if err := tt.Click("确认保存网站"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.libraryEditor.open || len(a.librarySnapshot().Shared.Sites) != 3 {
		t.Fatal("save did not reach shared library", a.libraryEditor.err)
	}
	a.browserOpened("Recent only", "https://recent-only.test/", "", "")
	tt.Frame()
	if err := tt.Click("清空最近使用"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.librarySnapshot().Local.Recents) != 0 || len(a.librarySnapshot().Shared.Sites) != 3 {
		t.Fatal("clearing recent websites changed saved websites")
	}
}

// 「添加网站收藏」「清空最近使用」放在「收藏与最近使用」标题右侧，不沉在列表底部。
func TestLibraryHeaderActionsAlignRight(t *testing.T) {
	a := layoutApp(t)
	a.browserOpened("最近门户", "https://recent-only.test/", "", "")
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, true) }, 880, 600)
	tt.Frame()
	title, ok := tt.Find("收藏与最近使用")
	add, okAdd := tt.Find("添加网站收藏")
	clear, okClear := tt.Find("清空最近使用")
	if !ok || !okAdd || !okClear {
		t.Fatalf("缺少标题或动作：title=%v add=%v clear=%v", ok, okAdd, okClear)
	}
	if add.X <= title.X+title.W || clear.X <= title.X+title.W {
		t.Fatalf("动作应在标题右侧：title=%+v add=%+v clear=%+v", title, add, clear)
	}
	if add.X < clear.X {
		t.Fatalf("添加网站收藏应在最右侧：add=%+v clear=%+v", add, clear)
	}
}

// 长 URL 在常用网站/内网服务行里必须单行省略，不能换行改变行高。
func TestLibrarySiteRowKeepsLongURLSingleLine(t *testing.T) {
	a := layoutApp(t)
	longURL := "http://192.168.132.16:9011/eps73/login/very/long/path/that/must/not/wrap/into/two/lines"
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", Name: "长地址网站", URL: longURL, Favorite: true}) {
		t.Fatal("save long site")
	}
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, true) }, 720, 600)
	tt.Frame()
	r, ok := tt.Find(longURL)
	if !ok {
		t.Fatalf("长 URL 未渲染；texts=%v", tt.Texts())
	}
	if r.H > 22 {
		t.Fatalf("长 URL 换行了：rect=%+v", r)
	}
}

// 网站所属接入点在线时直接打开；未登录时才弹选择窗，取消按钮显示为「取消」。
func TestLibrarySiteOpensDirectlyOnlyWhenOnline(t *testing.T) {
	a := layoutApp(t)
	opened := stubProxyBrowser(t)
	d := a.librarySnapshot()
	pointID := a.cfg.Points[0].ID
	ref := d.PointRef(pointID)
	if ref == "" {
		t.Fatal("测试前提失败：无法为在线接入点建立引用")
	}
	item := librarySiteItem{SiteID: "direct-site", Name: "直接打开网站", URL: "https://direct.test/", PointRef: ref}
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: item.SiteID, Name: item.Name, URL: item.URL, PointRef: ref}) {
		t.Fatal("保存测试网站失败")
	}
	a.openLibrarySite(item)
	if a.libraryOpening.open {
		t.Fatalf("在线时不应弹选择窗：%+v", a.libraryOpening)
	}
	if len(*opened) != 1 || (*opened)[0] != item.URL {
		t.Fatalf("在线时应直接打开网站，实际 %v", *opened)
	}

	a.mgr.Disconnect(pointID)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if v, ok := a.mgr.View(pointID); !ok || v.State != vpn.StateOnline {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if v, ok := a.mgr.View(pointID); ok && v.State == vpn.StateOnline {
		t.Fatal("测试前提失败：接入点未断开")
	}
	a.openLibrarySite(item)
	if !a.libraryOpening.open {
		t.Fatal("未登录时应弹出网站选择窗让用户选择接入点")
	}
	if len(*opened) != 1 {
		t.Fatalf("未登录时不应直接打开浏览器：%v", *opened)
	}
	tt := ui.NewTester(a.libraryOpenDialog, 720, 520)
	tt.Frame()
	if _, ok := tt.Find("取消"); !ok {
		t.Fatalf("选择窗底部应显示「取消」按钮；texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("取消打开网站"); !ok {
		t.Fatal("取消按钮应保留无障碍名称")
	}
	if err := tt.Click("取消打开网站"); err != nil || a.libraryOpening.open {
		t.Fatalf("点击取消应关闭选择窗：err=%v open=%v", err, a.libraryOpening.open)
	}
}

// 收藏网站的编辑与删除弹窗按钮应靠右，而不是贴着左侧排列。
func TestLibraryDialogButtonsAlignRight(t *testing.T) {
	a := layoutApp(t)
	a.libraryEditor = siteEditorDraft{open: true, revision: a.librarySnapshot().Revision}
	tt := ui.NewTester(func(c *ui.Context) { a.libraryDialogs(c) }, 980, 780)
	tt.Frame()
	cancel, okCancel := tt.Find("取消保存网站")
	save, okSave := tt.Find("确认保存网站")
	if !okCancel || !okSave {
		t.Fatalf("编辑弹窗缺少取消/保存按钮：cancel=%v save=%v", okCancel, okSave)
	}
	if cancel.X <= 300 || save.X <= cancel.X+cancel.W {
		t.Fatalf("编辑弹窗按钮应靠右排列：cancel=%+v save=%+v", cancel, save)
	}
	a.libraryEditor.open = false
	a.libraryDeleting = a.librarySnapshot().Shared.Sites[0].ID
	tt = ui.NewTester(func(c *ui.Context) { a.libraryDialogs(c) }, 980, 780)
	tt.Frame()
	cancel, okCancel = tt.Find("取消删除网站")
	confirm, okConfirm := tt.Find("确认删除网站")
	if !okCancel || !okConfirm {
		t.Fatalf("删除弹窗缺少取消/确认按钮：cancel=%v confirm=%v", okCancel, okConfirm)
	}
	if cancel.X <= 300 || confirm.X <= cancel.X+cancel.W {
		t.Fatalf("删除弹窗按钮应靠右排列：cancel=%+v confirm=%+v", cancel, confirm)
	}
}
