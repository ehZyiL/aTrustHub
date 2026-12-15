package desktop

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func catalogTestApp(t *testing.T) *app {
	t.Helper()
	a := layoutApp(t)
	if _, err := a.commitConfig(func(cfg *model.Config) error {
		for i := range cfg.Points {
			if cfg.Points[i].Username == "" {
				cfg.Points[i].Username = "test"
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return a
}

func waitDesktopCatalog(t *testing.T, a *app) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.refreshCatalog()
		if a.serviceCatalog.pending == nil && a.serviceCatalog.index != nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("directory did not finish building")
}

func TestCatalogSearchSeparatesWebsitesAndPublishedServices(t *testing.T) {
	d := library.Document{Shared: library.Shared{Sites: []library.Site{{ID: "s", Name: "收藏入口", URL: "https://portal.test/", PointRef: "ref", Favorite: true}}},
		Local: library.Local{PointBindings: []library.PointBinding{{PointRef: "ref", LocalPointID: "p"}}, Recents: []library.Recent{{ID: "r", Name: "最近门户", URL: "https://portal.test/", PointRef: "ref", LastOpenedAt: 42}}}}
	points := []vpn.DirectoryPoint{{Version: vpn.DirectoryVersion{ID: "p", Name: "Office", State: vpn.StateOnline, Generation: 2, ResourceVersion: "v1"}, Apps: []vpn.App{
		{ID: "app-a", Name: "服务一", AccessEntry: "https://portal.test/"}, {ID: "app-b", Name: "服务二", AppAddress: "https://portal.test/"},
		{ID: "db", Name: "数据库", Addresses: []vpn.AppAddress{{Protocol: "tcp", Host: "db.test", Port: "3306"}}},
	}}}
	result := buildDesktopCatalog(d, points)
	page := result.index.Search(catalog.Query{Text: "portal", Filter: "sites"})
	if len(page.Entries) != 1 || len(page.Entries[0].Services) != 0 || len(page.Entries[0].Saved) != 1 || len(page.Entries[0].Recents) != 1 {
		t.Fatal("personal website mixed with published services", page)
	}
	page = result.index.Search(catalog.Query{Text: "OFFICE portal", Filter: "services"})
	if page.Total != 2 || len(page.Entries[0].Services) != 1 || len(page.Entries[1].Services) != 1 {
		t.Fatal("same-URL services lost their individual rows", page)
	}
	if got := result.index.Search(catalog.Query{Text: "服务二", Filter: "services"}); got.Total != 1 || got.Entries[0].Services[0].ID != "app-b" {
		t.Fatal("published service name was replaced by saved website", got)
	}
	db := result.index.Search(catalog.Query{Text: "3306"})
	if len(db.Entries) != 1 || db.Entries[0].URL != "" {
		t.Fatal("database guessed as website")
	}
}

func TestCatalogPublishesCurrentRevisionAndCachesUnchangedQuery(t *testing.T) {
	a := catalogTestApp(t)
	waitDesktopCatalog(t, a)
	old := a.serviceCatalog.catalogBuild
	a.appQuery = "OA 协同"
	if page := a.serviceCatalog.index.Search(catalog.Query{Text: a.appQuery, Filter: "sites"}); page.Total != 1 {
		t.Fatal("missing saved website", page)
	}
	a.refreshCatalog()
	if a.serviceCatalog.pending != nil || a.serviceCatalog.index != old.index {
		t.Fatal("rebuilt unchanged catalog")
	}
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", Name: "新网站", URL: "https://new.test/", Favorite: true}) {
		t.Fatal("save")
	}
	stale := make(chan catalogBuild, 1)
	stale <- old
	a.serviceCatalog.pending = stale
	a.refreshCatalog()
	if a.serviceCatalog.pending == nil {
		t.Fatal("accepted stale build")
	}
	waitDesktopCatalog(t, a)
	a.appQuery = "新网站"
	if page := a.serviceCatalog.index.Search(catalog.Query{Text: a.appQuery, Filter: "sites"}); page.Total != 1 {
		t.Fatal("did not publish fresh library", page)
	}
	a.mgr.Disconnect(a.cfg.Points[0].ID)
	waitDesktopCatalog(t, a)
	a.appQuery = "OA 协同"
	page := a.serviceCatalog.index.Search(catalog.Query{Text: a.appQuery, Filter: "sites"})
	if page.Total != 1 || page.Entries[0].Online {
		t.Fatal("offline favorite missing or online", page)
	}
}

func TestCatalogServiceActionsRejectChangedGenerationAndDisabledAliases(t *testing.T) {
	a := catalogTestApp(t)
	waitDesktopCatalog(t, a)
	page := a.serviceCatalog.index.Search(catalog.Query{Filter: "services"})
	s := page.Entries[0].Services[0]
	a.openCatalogService(s)
	if !a.detailOpen || a.catalogDetail == nil {
		t.Fatal("service detail missing")
	}
	a.setAppEnabled(s.PointID, s.ID, false)
	if a.catalogWebAllowed(catalog.Entry{Services: []catalog.Service{s}}) {
		t.Fatal("disabled service alias allowed")
	}
	a.detailOpen = false
	a.mgr.Disconnect(s.PointID)
	a.openCatalogService(s)
	if a.detailOpen {
		t.Fatal("opened stale service")
	}
	a.toggleCatalogService(s)
	if a.appEnabled(s.PointID, s.ID) {
		t.Fatal("stale action enabled service")
	}
}

func TestCatalogSimpleModeSearchAndNonWebDetails(t *testing.T) {
	a := catalogTestApp(t)
	a.setSimpleMode(true)
	a.serviceSearchOpen = true
	waitDesktopCatalog(t, a)
	tt := ui.NewTester(a.view, 720, 520)
	for _, label := range []string{"返回首页", "搜索网站和服务"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("simple mode search unavailable: missing %q; texts = %v", label, tt.Texts())
		}
	}
	if err := tt.Click("返回首页"); err != nil {
		t.Fatal(err)
	}
	if a.serviceSearchOpen || !a.simpleMode() {
		t.Fatal("search changed mode")
	}
	page := a.serviceCatalog.index.Search(catalog.Query{Filter: "services"})
	a.openCatalogService(page.Entries[0].Services[0])
	details := ui.NewTester(a.appDetailView, 900, 700)
	texts := strings.Join(details.Texts(), "|")
	if strings.Contains(texts, "打开网站") || strings.Contains(texts, "收藏网站") {
		t.Fatal("non-web service has browser action", texts)
	}
	if !strings.Contains(texts, "检查服务 TCP") {
		t.Fatal("missing explicit TCP probe")
	}
}

func TestCatalogProbeDoesNotInventTCPPermissions(t *testing.T) {
	app := vpn.App{Addresses: []vpn.AppAddress{{Protocol: "udp", Host: "dns.test", Port: "53"}, {Protocol: "tcp", Host: "db.test", Port: "3306"}, {Protocol: "tcp", Host: "range.test", Port: "1-65535"}}}
	if got := catalogProbeTargets(app); !slices.Equal(got, []string{"db.test:3306"}) {
		t.Fatal(got)
	}
	app = vpn.App{AccessEntry: "https://portal.test/path"}
	if got := catalogProbeTargets(app); !slices.Equal(got, []string{"portal.test:443"}) {
		t.Fatal(got)
	}
}

func TestCatalogOldResultsCannotOverwriteChangedSites(t *testing.T) {
	a := catalogTestApp(t)
	waitDesktopCatalog(t, a)
	entry := a.serviceCatalog.index.Search(catalog.Query{Text: "OA 协同"}).Entries[0]
	stale := catalogItem(entry)
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: stale.SiteID, Name: "New name", URL: stale.URL, PointRef: stale.PointRef, Favorite: true}) {
		t.Fatal("rename failed")
	}
	// Keep the old immutable index visible while a replacement is pending.
	a.serviceCatalog.pending = make(chan catalogBuild)
	a.toggleFavorite(stale)
	current, _ := a.librarySnapshot().Site(stale.SiteID)
	if current.Name != "New name" || current.Favorite {
		t.Fatal("old catalog action reverted current site", current)
	}
	a.editLibrarySite(stale)
	if a.libraryEditor.name != current.Name || a.libraryEditor.favorite {
		t.Fatal("old catalog edit reused stale fields")
	}
}

func TestCatalogDuplicateSavedSourcesKeepIndependentActions(t *testing.T) {
	a := catalogTestApp(t)
	if _, err := a.libraryCommands().ImportAndroid(a.librarySnapshot().Revision, library.LegacyAndroid{Schema: 1, Sites: []library.LegacySite{
		{ID: "saved-a", Name: "First", URL: "https://duplicate.test"},
		{ID: "saved-b", Name: "Second", URL: "https://DUPLICATE.test:443/"},
	}}); err != nil {
		t.Fatal(err)
	}
	if !a.libraryMutation(library.Mutation{Operation: "site.upsert", ID: "saved-a", Name: "First", URL: "https://duplicate.test/"}) {
		t.Fatal("unfavorite failed")
	}
	waitDesktopCatalog(t, a)
	entry := a.serviceCatalog.index.Search(catalog.Query{Text: "duplicate.test"}).Entries[0]
	if len(entry.Saved) != 2 || !entry.Favorite {
		t.Fatal("expected mixed saved identities")
	}
	a.windowH = 520
	a.toggleFavorite(librarySiteItem{Name: "Gateway duplicate", URL: entry.URL, PointRef: entry.PointRef})
	if a.catalogSources == nil || !a.catalogSources.open {
		t.Fatal("service favorite silently picked a saved identity")
	}
	tt := ui.NewTester(a.catalogSourcesDialog, 720, 520)
	tt.Frame()
	if err := tt.Click("收藏来源网站 saved-b"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	d := a.librarySnapshot()
	first, _ := d.Site("saved-a")
	second, _ := d.Site("saved-b")
	if first.Favorite || second.Favorite {
		t.Fatal("unfavorite changed wrong saved identity")
	}
	if err := tt.Click("编辑来源网站 saved-b"); err != nil {
		t.Fatal(err)
	}
	if a.libraryEditor.id != "saved-b" || a.libraryEditor.name != "Second" {
		t.Fatal("second saved source lost editor action")
	}
}
