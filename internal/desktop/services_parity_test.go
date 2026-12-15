package desktop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/library"
)

func TestCommonWebsitesFollowAndroidHome(t *testing.T) {
	a := layoutApp(t)
	site := a.librarySnapshot().Shared.Sites[0]
	a.browserOpened("Recent only", "https://recent-only.test/", "", "")
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, false) }, 720, 520)
	if !tt.HasText("常用网站") {
		t.Error("home must use the Android common-websites title")
	}
	for _, label := range []string{"显示收藏网站", "显示最近网站", "筛选来源", "过滤资源"} {
		if _, ok := tt.Find(label); ok {
			t.Errorf("home common websites must not have filter %q", label)
		}
	}
	if !tt.HasText(site.Name) || !tt.HasText("Recent only") {
		t.Error("home must show favorites and recent-only websites together")
	}
}

func TestWebsiteActionsUseArrowMenu(t *testing.T) {
	a := testApp(t)
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: "menu", Name: "Menu website", URL: "https://menu.test/"}) {
		t.Fatal("save")
	}
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, true); a.libraryDialogs(c) }, 720, 520)
	if _, ok := tt.Find("网站操作 menu"); !ok {
		t.Fatal("website actions must retain the dropdown trigger")
	}
	for _, text := range tt.Texts() {
		if text == "⋯" || text == "..." || text == "…" {
			t.Errorf("dropdown trigger must omit ellipsis text %q", text)
		}
	}
	for _, label := range []string{"收藏", "编辑网站", "删除网站"} {
		if _, ok := tt.Find(label); ok {
			t.Errorf("action %q must stay inside the dropdown", label)
		}
	}
	if err := tt.Click("网站操作 menu"); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"收藏", "编辑网站", "删除网站"} {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("missing dropdown action %q", label)
		}
	}
	if err := tt.Click("收藏"); err != nil {
		t.Fatal(err)
	}
	if site, ok := a.librarySnapshot().Site("menu"); !ok || !site.Favorite || a.libraryOpening.open {
		t.Fatal("menu favorite did not save independently of opening")
	}
	if err := tt.Click("网站操作 menu"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("取消收藏"); !ok {
		t.Fatal("favorite state did not update in menu")
	}
	if err := tt.Click("删除网站"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.librarySnapshot().Site("menu"); !ok {
		t.Fatal("delete must wait for confirmation")
	}
	if err := tt.Click("取消删除网站"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.librarySnapshot().Site("menu"); !ok || a.libraryDeleting != "" {
		t.Fatal("cancel must retain the website and close confirmation")
	}
}

func TestWebsiteMenuRetainsIdentityAcrossHistoryReordering(t *testing.T) {
	for _, action := range []string{"编辑网站", "删除网站"} {
		t.Run(action, func(t *testing.T) {
			a := testApp(t)
			for _, id := range []string{"a", "b"} {
				if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: id, Name: id, URL: "https://" + id + ".test/"}) {
					t.Fatal("save")
				}
			}
			tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, true); a.libraryDialogs(c) }, 1120, 780)
			if err := tt.Click("网站操作 a"); err != nil {
				t.Fatal(err)
			}
			a.browserOpened("b", "https://b.test/", "", "b")
			tt.Frame()
			// Closing the menu on refresh is also safe; retargeting it is not.
			if _, visible := tt.Find(action); !visible {
				return
			}
			if err := tt.Click(action); err != nil {
				t.Fatal(err)
			}
			if action == "编辑网站" && a.libraryEditor.id != "a" || action == "删除网站" && a.libraryDeleting != "a" {
				t.Fatal("website menu retargeted after history reordered its row")
			}
		})
	}
}

func TestWebsiteArrowMenuFitsMinimumWindow(t *testing.T) {
	for _, favorite := range []bool{false, true} {
		t.Run(fmt.Sprint(favorite), func(t *testing.T) {
			a := testApp(t)
			if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: "long", Name: strings.Repeat("Long website name ", 12), URL: "https://long.test/" + strings.Repeat("path", 100), Favorite: favorite}) {
				t.Fatal("save")
			}
			a.tab = 1
			tt := ui.NewTester(a.view, 720, 520)
			var previous ui.Rect
			for i, label := range []string{"打开网站 long", "网站操作 long"} {
				r, ok := tt.Find(label)
				if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > 720 || r.Y+r.H > 520 {
					t.Fatalf("website action %q outside minimum window: %+v", label, r)
				}
				if i > 0 && previous.X+previous.W > r.X {
					t.Fatalf("website action %q overlaps its neighbor", label)
				}
				previous = r
			}
			if err := tt.Click("网站操作 long"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("编辑网站"); err != nil {
				t.Fatal(err)
			}
			if !a.libraryEditor.open || a.libraryEditor.id != "long" || a.libraryOpening.open {
				t.Fatal("minimum-window menu did not edit the selected website")
			}
		})
	}
}

func TestWebsiteMenuReleaseAfterReorderingDoesNotRetarget(t *testing.T) {
	a := testApp(t)
	for _, id := range []string{"a", "b"} {
		if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: id, Name: id, URL: "https://" + id + ".test/"}) {
			t.Fatal("save")
		}
	}
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, true); a.libraryDialogs(c) }, 720, 520)
	r, ok := tt.Find("网站操作 a")
	if !ok {
		t.Fatal("missing action")
	}
	x, y := r.X+r.W/2, r.Y+r.H/2
	tt.Press(x, y)
	a.browserOpened("b", "https://b.test/", "", "b")
	tt.Frame()
	moved, _ := tt.Find("网站操作 a")
	if moved.Y == r.Y {
		t.Fatal("fixture did not reorder")
	}
	tt.Release(x, y)
	for _, site := range a.librarySnapshot().Shared.Sites {
		if site.Favorite {
			t.Fatal("release favorited another row")
		}
	}
	if a.libraryOpening.open || a.libraryEditor.open || a.libraryDeleting != "" {
		t.Fatal("release activated a row after it moved")
	}
}

func TestServiceSearchLoginReturnsToPoints(t *testing.T) {
	a := catalogTestApp(t)
	for _, point := range a.cfg.Points {
		a.mgr.Disconnect(point.ID)
	}
	a.serviceSearchOpen = true
	waitDesktopCatalog(t, a)
	tt := ui.NewTester(a.view, 720, 520)
	tt.Scroll(400, 350, 0, 10000)
	tt.Frame()
	if err := tt.Click("去登录接入点"); err != nil {
		t.Fatal(err)
	}
	if a.serviceSearchOpen || a.tab != 0 {
		t.Fatal("login action did not exit services search")
	}
}

func TestEnabledFilterRetainsEmptyGatewayActions(t *testing.T) {
	a := catalogTestApp(t)
	for _, point := range a.mgr.DirectoryVersions() {
		if point.Count > 0 {
			a.setAllAppsEnabled(point.ID, false)
		}
	}
	a.serviceFilter = 3
	waitDesktopCatalog(t, a)
	for _, point := range a.serviceCatalog.versions {
		if point.Count == 0 {
			continue
		}
		tt := ui.NewTester(func(c *ui.Context) { a.gatewayAppsSection(c) }, 1120, 780)
		tt.Frame()
		if err := tt.Click("网关管理 " + point.Name); err != nil {
			t.Errorf("empty gateway lost management menu %s: %v", point.Name, err)
			continue
		}
		for _, label := range []string{"网络规则与诊断", "启用所有", "停用所有"} {
			if _, ok := tt.Find(label); !ok {
				t.Errorf("empty gateway menu lost action %s", label)
			}
		}
	}
}

func TestRecentWebsiteTiesFollowAndroidIdentityOrder(t *testing.T) {
	a := catalogTestApp(t)
	favorite, normal := true, false
	_, err := a.libraryCommands().ImportAndroid(a.librarySnapshot().Revision, library.LegacyAndroid{Schema: 1, Sites: []library.LegacySite{
		{ID: "tie-a", Name: "Z recent", URL: "https://tie-a.test/", Favorite: &normal, LastOpened: 42},
		{ID: "tie-b", Name: "A favorite", URL: "https://tie-b.test/", Favorite: &favorite, LastOpened: 42},
	}})
	if err != nil {
		t.Fatal(err)
	}
	a.serviceFilter, a.appQuery = 2, "tie-"
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, true) }, 1120, 780)
	first, okA := tt.Find("打开网站 tie-a")
	second, okB := tt.Find("打开网站 tie-b")
	if !okA || !okB || first.Y >= second.Y {
		t.Fatal("recent timestamp ties must follow identity, independent of favorite or name")
	}
}

func TestCommonWebsitesLimitAndHistoryProjection(t *testing.T) {
	a := catalogTestApp(t)
	for i := 0; i < 10; i++ {
		if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: fmt.Sprintf("extra-%02d", i), Name: fmt.Sprintf("Extra %02d", i), URL: fmt.Sprintf("https://extra-%d.test/", i), Favorite: true}) {
			t.Fatal("save")
		}
	}
	a.serviceFilter, a.appQuery = 2, "does-not-match"
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, false) }, 1120, 900)
	items := commonWebsiteItems(a.librarySnapshot())
	for i, item := range items {
		_, visible := tt.Find("打开网站 " + item.ID)
		if visible != (i < siteTileLimit) {
			t.Fatalf("home limit/filter independence at %d: visible=%v", i, visible)
		}
	}
	d := library.Document{Shared: library.Shared{Sites: []library.Site{{ID: "saved", Name: "Saved", URL: "https://saved.test/"}}}, Local: library.Local{Recents: []library.Recent{
		{ID: "linked", SiteID: "saved", Name: "Old saved", URL: "https://saved.test/", LastOpenedAt: 0},
		{ID: "unlinked", Name: "Unlinked", URL: "https://unlinked.test/", LastOpenedAt: 0},
	}}}
	projected := commonWebsiteItems(d)
	if len(projected) != 2 || !projected[0].HasRecent || !projected[1].HasRecent {
		t.Fatal("zero timestamp history must remain recent without duplicating the saved identity", projected)
	}
}

func TestServicesWebsitePaginationSearchAndActions(t *testing.T) {
	a := catalogTestApp(t)
	for i := 0; i < 34; i++ {
		if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: fmt.Sprintf("page-%02d", i), Name: fmt.Sprintf("Page %02d", i), URL: fmt.Sprintf("https://page-%d.test/", i)}) {
			t.Fatal("save")
		}
	}
	a.appQuery = "Page"
	tt := ui.NewTester(func(c *ui.Context) { a.librarySites(c, true); a.libraryDialogs(c) }, 1120, 3000)
	if err := tt.Click("下一页网站"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("打开网站 page-32"); !ok || a.catalogSiteOffset != 32 {
		t.Fatal("second website page missing")
	}
	if err := tt.Click("网站操作 page-32"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("收藏"); err != nil {
		t.Fatal(err)
	}
	site, ok := a.librarySnapshot().Site("page-32")
	if !ok || !site.Favorite {
		t.Fatal("website menu did not favorite its own identity")
	}
	a.appQuery = "page-33.test"
	tt.Frame()
	if _, ok := tt.Find("打开网站 page-33"); !ok || a.catalogSiteOffset != 0 {
		t.Fatal("search did not clamp an old website page")
	}
}

func TestGatewayRowsKeepServiceIdentityAndRejectStaleGroup(t *testing.T) {
	a := catalogTestApp(t)
	waitDesktopCatalog(t, a)
	page := a.catalogPage()
	for _, entry := range page.Entries {
		s := entry.Services[0]
		tt := ui.NewTester(func(c *ui.Context) { a.gatewayServiceRow(c, s) }, 720, 200)
		if err := tt.Click("服务详情 " + s.PointID + "/" + s.ID); err != nil {
			t.Fatal(err)
		}
		if a.catalogDetail == nil || a.catalogDetail.service.ID != s.ID {
			t.Fatal("service row opened a different identity")
		}
	}
	version := a.serviceCatalog.versions[0]
	for _, candidate := range a.serviceCatalog.versions {
		if candidate.ID == page.Entries[0].Services[0].PointID {
			version = candidate
			break
		}
	}
	a.setCatalogGroupEnabled(version, false)
	waitDesktopCatalog(t, a)
	for _, entry := range a.serviceCatalog.index.Search(catalog.Query{Filter: "services"}).Entries {
		if entry.Services[0].PointID == version.ID && !entry.Services[0].Disabled {
			t.Fatal("group stop did not include every service of the selected gateway")
		}
	}
	a.setCatalogGroupEnabled(version, true)
	if a.appEnabled(version.ID, page.Entries[0].Services[0].ID) {
		t.Fatal("stale group snapshot changed current services")
	}
}

func TestServicesFiltersMatchAndroidBehavior(t *testing.T) {
	a := catalogTestApp(t)
	a.tab = 1
	disabled := a.allApps()[0]
	a.setAppEnabled(disabled.PointID, disabled.App.ID, false)
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: "recent-site", Name: "Recent saved", URL: "https://recent.test/"}) {
		t.Fatal("save recent website")
	}
	a.browserOpened("Recent saved", "https://recent.test/", "", "recent-site")
	a.browserOpened("Recent only", "https://recent-only.test/", "", "")
	waitDesktopCatalog(t, a)
	favorite := a.librarySnapshot().Shared.Sites[0]
	tt := ui.NewTester(a.view, 1120, 780)
	serviceVisible := func() bool { _, ok := tt.Find("服务详情 " + disabled.PointID + "/" + disabled.App.ID); return ok }
	if !tt.HasText(favorite.Name) || !tt.HasText("Recent saved") || !tt.HasText("Recent only") || !serviceVisible() {
		t.Fatal("all filter must show personal websites and every gateway service")
	}
	if err := tt.Click("收藏"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(favorite.Name) || tt.HasText("Recent saved") || tt.HasText("Recent only") || serviceVisible() {
		t.Fatal("favorites filter differs from Android")
	}
	if err := tt.Click("最近"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText(favorite.Name) || !tt.HasText("Recent saved") || !tt.HasText("Recent only") || serviceVisible() {
		t.Fatal("recent filter differs from Android")
	}
	if err := tt.Click("已启用"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(favorite.Name) || !tt.HasText("Recent saved") || !tt.HasText("Recent only") || serviceVisible() {
		t.Fatal("enabled filter must retain personal websites and hide only disabled gateway services")
	}
	if err := tt.Click("全部"); err != nil {
		t.Fatal(err)
	}
	if !serviceVisible() {
		t.Fatal("all filter did not restore disabled services")
	}
}

func TestServicesPageFollowsAndroidSectionsAndFilters(t *testing.T) {
	a := catalogTestApp(t)
	a.tab = 1
	waitDesktopCatalog(t, a)
	tt := ui.NewTester(a.view, 1120, 780)
	for _, text := range []string{"收藏与最近使用", "网关发布", "全部", "收藏", "最近", "已启用", "公司主网关", "部门管理系统"} {
		if !tt.HasText(text) {
			t.Errorf("Android-aligned services page is missing %q", text)
		}
	}
	for _, label := range []string{"筛选来源", "过滤资源", "所有状态", "未启用", "按接入点管理", "返回统一搜索"} {
		if _, ok := tt.Find(label); ok {
			t.Errorf("extra desktop-only control remains: %q", label)
		}
	}
}
