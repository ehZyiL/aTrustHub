package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func TestServicesCatalogStates(t *testing.T) {
	t.Run("updating", func(t *testing.T) {
		a := catalogTestApp(t)
		waitDesktopCatalog(t, a)
		a.serviceCatalog.pending = make(chan catalogBuild)
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("正在更新服务列表…") {
			t.Fatal("updating state is not rendered")
		}
		if tt.HasText("部分网关资源尚未完整加载") || tt.HasText("已登录，服务器没有下发应用") {
			t.Fatal("updating state was mixed with incomplete or empty state")
		}
	})

	t.Run("incomplete can retry", func(t *testing.T) {
		a := catalogTestApp(t)
		waitDesktopCatalog(t, a)
		a.serviceCatalog.incomplete = true
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("部分网关资源尚未完整加载") {
			t.Fatal("incomplete state is not rendered")
		}
		if _, ok := tt.Find("重新加载服务"); !ok {
			t.Fatal("incomplete state has no retry action")
		}
		if err := tt.Click("重新加载服务"); err != nil {
			t.Fatal(err)
		}
		waitDesktopCatalog(t, a)
		if a.serviceCatalog.incomplete {
			t.Fatal("retry did not reload the complete catalog")
		}
	})

	t.Run("really empty", func(t *testing.T) {
		a := catalogTestApp(t)
		waitDesktopCatalog(t, a)
		d := a.librarySnapshot()
		versions := a.mgr.DirectoryVersions()
		for i := range versions {
			if versions[i].State == vpn.StateOnline {
				versions[i].Count = 0
			}
		}
		a.serviceCatalog.catalogBuild = catalogBuild{
			index:      catalog.Build(catalog.Input{Library: d, SeparateServices: true}),
			revision:   d.Revision,
			versions:   versions,
			incomplete: false,
		}
		a.serviceCatalog.queried = false
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("已登录，服务器没有下发应用") {
			t.Fatal("empty state is not rendered")
		}
		if _, ok := tt.Find("去接入点页"); !ok {
			t.Fatal("empty state lacks a next-step action")
		}
		if tt.HasText("正在更新服务列表…") || tt.HasText("部分网关资源尚未完整加载") {
			t.Fatal("empty state was mixed with loading state")
		}
	})
}

func TestGatewayServiceRowPrimaryActionAndMoreMenu(t *testing.T) {
	a := catalogTestApp(t)
	cases := []struct {
		name       string
		service    catalog.Service
		action     string
		actionName string
		menuItem   string
	}{
		{
			name: "web service opens",
			service: catalog.Service{
				ID: "web", PointID: "p", PointName: "公司主网关", Generation: 1, ResourceVersion: "v1",
				Name: "门户", URL: "https://portal.test/", Tags: []string{"Web 模式"},
			},
			action:     "打开",
			actionName: "打开服务 p/web",
			menuItem:   "停用",
		},
		{
			name: "tunnel resource shows connection method",
			service: catalog.Service{
				ID: "db", PointID: "p", PointName: "公司主网关", Generation: 1, ResourceVersion: "v1",
				Name: "数据库", Tags: []string{"隧道模式（TCP）"}, Disabled: true,
			},
			action:     "连接方式",
			actionName: "连接方式 p/db",
			menuItem:   "启用",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func(c *ui.Context) { a.gatewayServiceRow(c, tc.service) }, 720, 160)
			tt.Frame()
			if !tt.HasText(tc.action) {
				t.Fatalf("primary action %q is not rendered", tc.action)
			}
			if _, ok := tt.Find(tc.actionName); !ok {
				t.Fatalf("primary action label %q is missing", tc.actionName)
			}
			if _, ok := tt.Find("切换服务 " + tc.service.PointID + "/" + tc.service.ID); ok {
				t.Fatal("enable/disable toggle is still inline")
			}
			if _, ok := tt.Find("停用"); ok {
				t.Fatal("disable action is still inline")
			}
			if _, ok := tt.Find("启用"); ok {
				t.Fatal("enable action is still inline")
			}
			if err := tt.Click("服务操作 " + tc.service.PointID + "/" + tc.service.ID); err != nil {
				t.Fatal(err)
			}
			if _, ok := tt.Find(tc.menuItem); !ok {
				t.Fatalf("more menu lacks %q", tc.menuItem)
			}
		})
	}
}

func TestGatewayGroupHeaderManagementMenu(t *testing.T) {
	a := catalogTestApp(t)
	waitDesktopCatalog(t, a)
	var version vpn.DirectoryVersion
	for _, candidate := range a.serviceCatalog.versions {
		if candidate.State == vpn.StateOnline && candidate.Count > 0 {
			version = candidate
			break
		}
	}
	if version.ID == "" {
		t.Fatal("no online gateway with services")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		a.appGroupHeader(c, version, version.Count, false)
	}, 720, 160)
	tt.Frame()
	for _, inline := range []string{"网络规则与诊断", "启用所有", "停用所有"} {
		if _, ok := tt.Find(inline); ok {
			t.Fatalf("group action %q is still inline", inline)
		}
	}
	if err := tt.Click("网关管理 " + version.Name); err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"网络规则与诊断", "启用所有", "停用所有"} {
		if _, ok := tt.Find(item); !ok {
			t.Fatalf("management menu lacks %q", item)
		}
	}
	if err := tt.Click("网络规则与诊断"); err != nil {
		t.Fatal(err)
	}
	if !a.routes.open {
		t.Fatal("management menu did not open network rules and diagnostics")
	}
}

func TestLibraryFailureHintGivesNextStep(t *testing.T) {
	for _, code := range []string{"library_version", "library_conflict", "library_limit", "library_deleted", "library_invalid", "library_unavailable"} {
		if libraryFailureHint(code) == "" {
			t.Fatalf("failure code %q has no next step hint", code)
		}
	}
}
