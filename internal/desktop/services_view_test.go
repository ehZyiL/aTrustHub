package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/catalog"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

func catalogMultiPointTestApp(t *testing.T, apps map[string][]vpn.App) *app {
	t.Helper()
	a := testApp(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Settings.SimpleMode = false
		cfg.Points = []model.AccessPoint{
			{ID: "p1", Name: "主网关", Server: "gw1.example", Port: 443, Username: "alice", AuthMode: string(model.AuthModePassword), InPool: true},
			{ID: "p2", Name: "分支网关", Server: "gw2.example", Port: 443, Username: "bob", AuthMode: string(model.AuthModePassword), InPool: true},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	for _, p := range a.cfg.Points {
		if err := a.store.SetPassword(p.ID, "pw"); err != nil {
			t.Fatal(err)
		}
	}
	a.mgr.Close()
	a.mgr = vpn.NewManager(func(_ context.Context, p model.AccessPoint, _ vpn.Credentials) (vpn.Session, error) {
		return catalogTestSession{info: vpn.SessionInfo{ClientIP: "10.0.0.1", Resources: &workeripc.ResourceSnapshot{}, Apps: apps[p.ID]}}, nil
	}, a.credentials, a.bus, a.invalidate)
	t.Cleanup(a.mgr.Close)
	a.mgr.Apply(a.cfg)
	for _, p := range a.cfg.Points {
		a.mgr.Connect(p.ID)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if online, _, _ := a.mgr.Counts(); online >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if online, _, _ := a.mgr.Counts(); online < 2 {
		t.Fatal("test gateways did not come online")
	}
	return a
}

func installCatalogBuild(a *app, result catalogBuild) {
	// 固定住 cache 的输入指纹，让这一帧的 refreshCatalog 认为缓存仍对应当前
	// 快照而不再重建，测试才能停在构造好的状态（重试时再清掉缓存走真实重建）。
	result.revision = a.librarySnapshot().Revision
	result.versions = a.mgr.DirectoryVersions()
	a.serviceCatalog.catalogBuild = result
	a.serviceCatalog.pending = nil
	a.serviceCatalog.queried = false
}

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
		if tt.HasText("部分网关资源尚未完整加载") || tt.HasText("超过显示上限") || tt.HasText("已登录，服务器没有下发应用") {
			t.Fatal("updating state was mixed with incomplete, truncated or empty state")
		}
	})

	t.Run("incomplete can retry", func(t *testing.T) {
		a := catalogWebTestApp(t, []vpn.App{{ID: "web", Name: "门户", AccessEntry: "https://portal.test/"}}, &workeripc.ResourceSnapshot{})
		d := a.librarySnapshot()
		v := a.mgr.DirectoryVersions()[0]
		v.State, v.Count = vpn.StateConnecting, 0
		result := buildDesktopCatalog(d, []vpn.DirectoryPoint{{Version: v, Incomplete: true}})
		if !result.incomplete || result.truncated {
			t.Fatalf("connecting snapshot classified incorrectly: %+v", result)
		}
		installCatalogBuild(a, result)
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("部分网关资源尚未完整加载") {
			t.Fatal("incomplete state is not rendered")
		}
		if _, ok := tt.Find("重新读取服务列表"); !ok {
			t.Fatal("incomplete state has no retry action")
		}
		if err := tt.Click("重新读取服务列表"); err != nil {
			t.Fatal(err)
		}
		waitDesktopCatalog(t, a)
		if a.serviceCatalog.incomplete || a.serviceCatalog.truncated {
			t.Fatal("retry did not reload the complete catalog")
		}
		tt.Frame()
		if tt.HasText("部分网关资源尚未完整加载") || tt.HasText("超过显示上限") {
			t.Fatal("complete retry still shows an incomplete warning")
		}
	})

	t.Run("missing resources can retry", func(t *testing.T) {
		a := catalogWebTestApp(t, []vpn.App{{ID: "web", Name: "门户", AccessEntry: "https://portal.test/"}}, &workeripc.ResourceSnapshot{})
		d := a.librarySnapshot()
		v := a.mgr.DirectoryVersions()[0]
		result := buildDesktopCatalog(d, []vpn.DirectoryPoint{{
			Version: v, Apps: []vpn.App{{ID: "web", Name: "门户", AccessEntry: "https://portal.test/"}},
			Incomplete: true, ResourcesMissing: true,
		}})
		if !result.incomplete || result.truncated {
			t.Fatalf("missing resources without truncation classified incorrectly: %+v", result)
		}
		installCatalogBuild(a, result)
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("部分网关资源尚未完整加载") {
			t.Fatal("missing resources did not render the retryable warning")
		}
		if _, ok := tt.Find("重新读取服务列表"); !ok {
			t.Fatal("missing resources state has no retry action")
		}
	})

	t.Run("truncated cannot retry", func(t *testing.T) {
		a := catalogTestApp(t)
		d := a.librarySnapshot()
		versions := a.mgr.DirectoryVersions()
		points := make([]vpn.DirectoryPoint, 0, len(versions))
		for _, v := range versions {
			point := vpn.DirectoryPoint{Version: v}
			if v.State == vpn.StateOnline {
				point.Apps = []vpn.App{{ID: "web", Name: "门户", AccessEntry: "https://portal.test/"}}
				point.Incomplete = true
				point.Truncated = true
			}
			points = append(points, point)
		}
		result := buildDesktopCatalog(d, points)
		if result.incomplete || !result.truncated {
			t.Fatalf("truncated snapshot classified incorrectly: %+v", result)
		}
		installCatalogBuild(a, result)
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("部分服务超过显示上限或资源被截断") {
			t.Fatal("truncated state is not rendered")
		}
		if !tt.HasText("（重新读取无法恢复）") {
			t.Fatal("truncated state does not explain that retry cannot recover it")
		}
		if _, ok := tt.Find("重新读取服务列表"); ok {
			t.Fatal("truncated state still offers a useless retry action")
		}
		if tt.HasText("部分网关资源尚未完整加载") {
			t.Fatal("truncated state was mixed with retryable incomplete state")
		}
	})

	t.Run("missing resources gateway shows incomplete empty state", func(t *testing.T) {
		a := catalogWebTestApp(t, nil, &workeripc.ResourceSnapshot{})
		d := a.librarySnapshot()
		var points []vpn.DirectoryPoint
		for _, v := range a.mgr.DirectoryVersions() {
			if v.State == vpn.StateOnline {
				v.Count = 0
				points = append(points, vpn.DirectoryPoint{Version: v, Incomplete: true, ResourcesMissing: true})
			} else {
				points = append(points, vpn.DirectoryPoint{Version: v})
			}
		}
		result := buildDesktopCatalog(d, points)
		if !result.incomplete || result.truncated {
			t.Fatalf("missing resources snapshot classified incorrectly: %+v", result)
		}
		installCatalogBuild(a, result)
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if tt.HasText("服务器没有发布服务") {
			t.Fatal("missing resources gateway was shown as publishing no services")
		}
		if !tt.HasText("该网关的资源尚未完整加载，稍后会自动更新。") {
			t.Fatal("missing resources gateway has no incomplete empty state")
		}
	})

	t.Run("search no match has no other page hint", func(t *testing.T) {
		a := catalogWebTestApp(t, []vpn.App{{ID: "web", Name: "门户", AccessEntry: "https://portal.test/"}}, &workeripc.ResourceSnapshot{})
		waitDesktopCatalog(t, a)
		a.appQuery = "不存在的服务"
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("没有匹配的服务") {
			t.Fatal("search no match state is not rendered")
		}
		if tt.HasText("在其他页") {
			t.Fatal("search no match still claims services are on another page")
		}
		if tt.HasText("该网关没有符合当前筛选的服务") {
			t.Fatal("search no match still rendered per-gateway filter hints")
		}
	})

	t.Run("truncated and missing gateway warnings coexist", func(t *testing.T) {
		a := catalogMultiPointTestApp(t, nil)
		d := a.librarySnapshot()
		var points []vpn.DirectoryPoint
		for _, v := range a.mgr.DirectoryVersions() {
			v.Count = 0
			switch v.ID {
			case "p1":
				points = append(points, vpn.DirectoryPoint{Version: v, Incomplete: true, Truncated: true})
			case "p2":
				points = append(points, vpn.DirectoryPoint{Version: v, Incomplete: true, ResourcesMissing: true})
			}
		}
		result := buildDesktopCatalog(d, points)
		if !result.incomplete || !result.truncated {
			t.Fatalf("mixed snapshot classified incorrectly: %+v", result)
		}
		installCatalogBuild(a, result)
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("部分网关资源尚未完整加载") || !tt.HasText("部分服务超过显示上限或资源被截断") {
			t.Fatal("mixed snapshot did not render both global warnings")
		}
		if _, ok := tt.Find("重新读取服务列表"); !ok {
			t.Fatal("mixed snapshot lost the incomplete retry action")
		}
		if !tt.HasText("该网关的资源尚未完整加载，稍后会自动更新。") {
			t.Fatal("missing gateway did not render its incomplete empty state")
		}
		if !tt.HasText("该网关的服务超过显示上限，未全部显示。") {
			t.Fatal("truncated gateway did not render its truncated empty state")
		}
		if tt.HasText("服务器没有发布服务") {
			t.Fatal("incomplete gateways were shown as publishing no services")
		}
	})

	t.Run("per gateway truncated hint", func(t *testing.T) {
		a := catalogWebTestApp(t, nil, &workeripc.ResourceSnapshot{})
		d := a.librarySnapshot()
		var points []vpn.DirectoryPoint
		for _, v := range a.mgr.DirectoryVersions() {
			if v.State == vpn.StateOnline {
				v.Count = 0
				points = append(points, vpn.DirectoryPoint{Version: v, Incomplete: true, Truncated: true})
			} else {
				points = append(points, vpn.DirectoryPoint{Version: v})
			}
		}
		result := buildDesktopCatalog(d, points)
		if result.incomplete || !result.truncated {
			t.Fatalf("truncated-only snapshot classified incorrectly: %+v", result)
		}
		installCatalogBuild(a, result)
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("该网关的服务超过显示上限，未全部显示。") {
			t.Fatal("truncated gateway has no truncated hint")
		}
		if tt.HasText("该网关的资源尚未完整加载") || tt.HasText("服务器没有发布服务") {
			t.Fatal("truncated gateway showed an unrelated empty state")
		}
	})

	t.Run("per gateway missing hint", func(t *testing.T) {
		a := catalogWebTestApp(t, nil, &workeripc.ResourceSnapshot{})
		d := a.librarySnapshot()
		var points []vpn.DirectoryPoint
		for _, v := range a.mgr.DirectoryVersions() {
			if v.State == vpn.StateOnline {
				v.Count = 0
				points = append(points, vpn.DirectoryPoint{Version: v, Incomplete: true, ResourcesMissing: true})
			} else {
				points = append(points, vpn.DirectoryPoint{Version: v})
			}
		}
		result := buildDesktopCatalog(d, points)
		if !result.incomplete || result.truncated {
			t.Fatalf("missing-only snapshot classified incorrectly: %+v", result)
		}
		installCatalogBuild(a, result)
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("该网关的资源尚未完整加载，稍后会自动更新。") {
			t.Fatal("missing gateway has no incomplete hint")
		}
		if tt.HasText("该网关的服务超过显示上限") || tt.HasText("服务器没有发布服务") {
			t.Fatal("missing gateway showed an unrelated empty state")
		}
	})

	t.Run("really empty", func(t *testing.T) {
		a := catalogWebTestApp(t, nil, &workeripc.ResourceSnapshot{})
		waitDesktopCatalog(t, a)
		if a.serviceCatalog.incomplete || a.serviceCatalog.truncated {
			t.Fatalf("empty snapshot marked incomplete or truncated: %+v", a.serviceCatalog)
		}
		a.tab = 1
		tt := ui.NewTester(a.view, 1120, 780)
		tt.Frame()
		if !tt.HasText("已登录，服务器没有下发应用") {
			t.Fatal("empty state is not rendered")
		}
		if _, ok := tt.Find("去接入点页"); !ok {
			t.Fatal("empty state lacks a next-step action")
		}
		if tt.HasText("正在更新服务列表…") || tt.HasText("部分网关资源尚未完整加载") || tt.HasText("超过显示上限") {
			t.Fatal("empty state was mixed with loading or incomplete state")
		}
	})
}

// 目录不完整/截断时，搜索无结果仍要显示「没有匹配」，不能只剩顶部警告。
func TestServicesSearchNoMatchWhenCatalogIncomplete(t *testing.T) {
	for _, tc := range []struct {
		name       string
		incomplete bool
		truncated  bool
	}{
		{"incomplete", true, false},
		{"truncated", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := catalogWebTestApp(t, []vpn.App{{ID: "web", Name: "门户", AccessEntry: "https://portal.test/"}}, &workeripc.ResourceSnapshot{})
			waitDesktopCatalog(t, a)
			result := a.serviceCatalog.catalogBuild
			result.incomplete = tc.incomplete
			result.truncated = tc.truncated
			installCatalogBuild(a, result)
			a.appQuery = "不存在的服务"
			a.tab = 1
			tt := ui.NewTester(a.view, 1120, 780)
			tt.Frame()
			if !tt.HasText("没有匹配的服务") {
				t.Fatalf("不完整/截断目录搜索无结果缺少提示；texts=%v", tt.Texts())
			}
			if tt.HasText("在其他页") || tt.HasText("该网关没有符合当前筛选的服务") {
				t.Fatalf("搜索无结果不应显示分组提示；texts=%v", tt.Texts())
			}
		})
	}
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
