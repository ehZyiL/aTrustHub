package desktop

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/localapps"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func localActionTestApp(t *testing.T) (*app, model.LocalApp, model.LocalApp, model.LocalApp, string) {
	t.Helper()
	a := testApp(t)
	a.local = localapps.NewManager(nil)
	t.Cleanup(func() { _ = a.local.Close() })
	ports := freePorts(t, 3)
	onlineApp := model.LocalApp{ID: "online-app", Name: "在线转发", Mode: model.LocalAppTCPForward, RemoteAddress: "127.0.0.1:3306"}
	offlineApp := model.LocalApp{ID: "offline-app", Name: "离线门户", Mode: model.LocalAppBrowser, URL: "https://offline.example/"}
	missingApp := model.LocalApp{ID: "missing-app", Name: "已删项目", Mode: model.LocalAppBrowser, URL: "https://missing.example/"}
	var onlineID, offlineID string
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Settings.AggregatePort = ports[0]
		online := cfg.Add(model.AccessPoint{Name: "在线网关", Server: "online.example", Port: 443, Username: "alice", AuthMode: string(model.AuthModePassword)})
		online.SocksPort = ports[1]
		onlineID = online.ID
		offline := cfg.Add(model.AccessPoint{Name: "离线网关", Server: "offline.example", Port: 443, Username: "bob", AuthMode: string(model.AuthModePassword)})
		offline.SocksPort = ports[2]
		offlineID = offline.ID
		onlineApp.PointID = onlineID
		offlineApp.PointID = offlineID
		missingApp.PointID = "deleted-point"
		cfg.LocalApps = append(cfg.LocalApps, onlineApp, offlineApp, missingApp)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr.Apply(a.cfg)
	if err := a.store.SetPassword(onlineID, "pw"); err != nil {
		t.Fatal(err)
	}
	a.mgr.Connect(onlineID)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if v, ok := a.mgr.View(onlineID); ok && v.State == vpn.StateOnline {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if v, ok := a.mgr.View(onlineID); !ok || v.State != vpn.StateOnline {
		t.Fatal("在线接入点没有进入在线状态")
	}
	a.tab = 3
	return a, onlineApp, offlineApp, missingApp, offlineID
}

func TestLocalPointStateThreeStates(t *testing.T) {
	a, onlineApp, offlineApp, missingApp, _ := localActionTestApp(t)

	state, name := a.localPointState(onlineApp)
	if state != pointOnline || name != "在线网关" {
		t.Fatalf("在线接入点状态 = %v %q", state, name)
	}
	state, name = a.localPointState(offlineApp)
	if state != pointOffline || name != "离线网关" {
		t.Fatalf("离线接入点状态 = %v %q", state, name)
	}
	state, name = a.localPointState(missingApp)
	if state != pointMissing {
		t.Fatalf("已删除接入点状态 = %v，想要 pointMissing", state)
	}
	if name != "" {
		t.Fatalf("已删除接入点不应返回伪名称：%q", name)
	}

	offlineText, _ := localStatusText(softLight, offlineApp, localapps.View{}, pointOffline)
	if offlineText != "接入点未连接" || strings.Contains(offlineText, "VPN 未连接") {
		t.Fatalf("离线文案 = %q", offlineText)
	}
	missingText, _ := localStatusText(softLight, missingApp, localapps.View{}, pointMissing)
	if missingText != "接入点已删除" {
		t.Fatalf("已删除文案 = %q", missingText)
	}
	failedText, tone := localStatusText(softLight, onlineApp, localapps.View{Error: "端口 3306 被占用"}, pointOnline)
	if !strings.Contains(failedText, "端口 3306 被占用") || tone != softLight.Danger {
		t.Fatalf("失败状态应保留原因：%q tone=%v", failedText, tone)
	}
}

func TestLocalAppRowActionMatrix(t *testing.T) {
	forward := model.LocalApp{ID: "forward", Name: "转发", Mode: model.LocalAppTCPForward}
	browser := model.LocalApp{ID: "browser", Name: "浏览器", Mode: model.LocalAppBrowser}
	cases := []struct {
		name  string
		app   model.LocalApp
		view  localapps.View
		point localPointStatus
		kind  localAppActionKind
		label string
	}{
		{"在线未运行", forward, localapps.View{}, pointOnline, localActionStart, "启动"},
		{"接入点离线", forward, localapps.View{}, pointOffline, localActionConnectPoint, "去连接"},
		{"接入点已删", forward, localapps.View{}, pointMissing, localActionEditPoint, "重新选择接入点"},
		{"启动中", forward, localapps.View{Starting: true}, pointOnline, localActionCancel, "取消"},
		{"转发运行中", forward, localapps.View{Running: true}, pointOnline, localActionStop, "停止"},
		{"浏览器运行中", browser, localapps.View{Running: true}, pointOnline, localActionNone, ""},
		{"失败", forward, localapps.View{Error: "启动失败"}, pointOnline, localActionRetry, "重试"},
		{"停止中", forward, localapps.View{Stopping: true}, pointOnline, localActionNone, ""},
	}
	for _, tc := range cases {
		got := localAppRowAction(tc.app, tc.view, tc.point)
		if got.kind != tc.kind || got.label != tc.label {
			t.Errorf("%s: 动作 = {%v %q}，想要 {%v %q}", tc.name, got.kind, got.label, tc.kind, tc.label)
		}
	}
}

func TestLocalAppRunningBrowserRowHasNoOpenButton(t *testing.T) {
	a, onlineApp, _, _, _ := localActionTestApp(t)
	browser := model.LocalApp{
		ID: "running-browser", Name: "运行中门户", PointID: onlineApp.PointID,
		Mode: model.LocalAppBrowser, URL: "https://intranet.example/",
	}
	view := localapps.View{ID: browser.ID, PointID: browser.PointID, Mode: browser.Mode, Running: true}
	tt := ui.NewTester(func(c *ui.Context) {
		a.localAppRowView(c, browser, view)
	}, 640, 120)
	tt.Frame()

	if _, ok := tt.Find("打开 " + browser.Name); ok {
		t.Fatal("运行中的代理浏览器不应渲染打开按钮，避免绕过项目专属代理")
	}
	if _, ok := tt.Find("停止 " + browser.Name); ok {
		t.Fatal("运行中的代理浏览器不应渲染会关闭浏览器的停止按钮")
	}
	texts := strings.Join(tt.Texts(), "|")
	if !strings.Contains(texts, "运行中") {
		t.Fatalf("运行中的代理浏览器应继续显示运行中状态；texts = %s", texts)
	}
}

func TestLocalAppRowActionsRenderAndNavigate(t *testing.T) {
	a, onlineApp, offlineApp, missingApp, offlineID := localActionTestApp(t)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	for _, want := range []string{
		"启动 " + onlineApp.Name,
		"去连接 " + offlineApp.Name,
		"重新选择接入点 " + missingApp.Name,
		"编辑项目 " + onlineApp.Name,
	} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("本机项目行缺少控件 %q；texts = %v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("启动 " + offlineApp.Name); ok {
		t.Fatal("离线接入点的项目不应渲染启动按钮")
	}
	if _, ok := tt.Find("启动 " + missingApp.Name); ok {
		t.Fatal("已删除接入点的项目不应渲染启动按钮")
	}

	// 单独渲染这一行，避免点击后整页重绘把 revealPointID 消费掉，才能断言落点。
	rowTT := ui.NewTester(func(c *ui.Context) { a.localAppRow(c, offlineApp) }, 640, 120)
	rowTT.Frame()
	a.revealPointID = ""
	if err := rowTT.Click("去连接 " + offlineApp.Name); err != nil {
		t.Fatalf("点击去连接：%v", err)
	}
	if a.tab != 0 || a.revealPointID != offlineID {
		t.Fatalf("去连接落点 = tab %d reveal %q，想要 tab 0 reveal %q", a.tab, a.revealPointID, offlineID)
	}
	if a.lastToast() != "" || localProjectBusy(a.local.View(offlineApp.ID)) {
		t.Fatalf("点击去连接不应调用启动：toast=%q", a.lastToast())
	}

	a.tab = 3
	tt2 := ui.NewTester(a.view, 1120, 780)
	tt2.Frame()
	if err := tt2.Click("重新选择接入点 " + missingApp.Name); err != nil {
		t.Fatalf("点击重新选择接入点：%v", err)
	}
	if !a.localEditor.open || a.localEditor.id != missingApp.ID {
		t.Fatalf("重新选择接入点应打开项目编辑器：open=%v id=%q", a.localEditor.open, a.localEditor.id)
	}

	a.localEditor = localAppDraft{}
	a.tab = 3
	tt3 := ui.NewTester(a.view, 1120, 780)
	tt3.Frame()
	if err := tt3.Click("编辑项目 " + onlineApp.Name); err != nil {
		t.Fatalf("点击项目行：%v", err)
	}
	if !a.localEditor.open || a.localEditor.id != onlineApp.ID {
		t.Fatalf("项目行按钮应打开编辑器：open=%v id=%q", a.localEditor.open, a.localEditor.id)
	}
}

// 本机项目行长名称/长目标也必须单行省略，不能把行撑高。
func TestLocalAppRowKeepsLongTextSingleLine(t *testing.T) {
	a, onlineApp, _, _, _ := localActionTestApp(t)
	longName := "一个名字特别特别长的本机项目用来验证不会换行撑高行高"
	longTarget := "db.internal.example.test:3306/very/long/path/that/must/not/wrap"
	p := onlineApp
	p.Name = longName
	p.RemoteAddress = longTarget
	tt := ui.NewTester(func(c *ui.Context) { a.localAppRowView(c, p, localapps.View{}) }, 720, 160)
	tt.Frame()
	nameRect, ok := tt.Find(longName)
	if !ok || nameRect.H > 24 {
		t.Fatalf("长项目名应单行省略：found=%v rect=%+v", ok, nameRect)
	}
	if target, ok := tt.Find(localModeLabel(p.Mode) + " · " + longTarget); !ok || target.H > 22 {
		t.Fatalf("长目标应单行省略：found=%v rect=%+v", ok, target)
	}
}
