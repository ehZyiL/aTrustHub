package desktop

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// 底栏只报运行环境：统一入口与接管方式收在接入点页摘要栏，同一个东西不该有两个入口。
func TestEnvStripIsRuntimeOnly(t *testing.T) {
	a := layoutApp(t)
	strip := ui.NewTester(func(c *ui.Context) { a.envStrip(c) }, 720, 120)
	strip.Frame()
	texts := strings.Join(strip.Texts(), "|")
	if !strings.Contains(texts, "本机项目 0 个运行中") {
		t.Errorf("底栏缺少运行计数；texts = %s", texts)
	}
	for _, unwanted := range []string{"统一入口", "接管", "助手 已就绪"} {
		if strings.Contains(texts, unwanted) {
			t.Errorf("底栏不该包含 %q；texts = %s", unwanted, texts)
		}
	}
	// 摘要栏只在接入点页出现一次：统一入口、接管方式都在这里。
	a.tab = 0
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	full := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"统一入口", "接管方式"} {
		if !strings.Contains(full, want) {
			t.Errorf("接入点页摘要栏缺少 %q；texts = %s", want, full)
		}
	}
	count := 0
	for _, text := range tt.Texts() {
		if text == "接管方式" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("接管方式出现 %d 次，摘要栏不该重复；texts = %s", count, full)
	}
	if tt.HasText("本机项目 0 个运行中") {
		t.Error("接入点页不应展示本机项目运行计数")
	}
	a.tab = 1
	tt.Frame()
	if tt.HasText("本机项目 0 个运行中") {
		t.Error("内网服务页不应展示本机项目运行计数")
	}
	a.tab = 3
	tt.Frame()
	if !tt.HasText("本机项目 0 个运行中") {
		t.Error("本机软件页应保留本机项目运行计数")
	}
}

func TestPointCardSeparatesDetailAndEdit(t *testing.T) {
	a := layoutApp(t)
	tt := ui.NewTester(a.view, 880, 600)
	tt.Frame()
	if _, ok := tt.Find("编辑 公司主网关"); ok {
		t.Fatal("首页卡片不应保留常驻编辑按钮")
	}
	if tt.HasText("HTTP / SOCKS5") || tt.HasText("连接与诊断") {
		t.Fatal("代理地址和诊断不应直接铺在卡片上")
	}
	for _, want := range []string{"打开连接详情 公司主网关", "隧道地址", "接入点代理", "拨号延迟"} {
		if _, ok := tt.Find(want); !ok && want == "打开连接详情 公司主网关" {
			t.Fatalf("在线卡片缺少详情入口 %q", want)
		}
		if !tt.HasText(want) {
			t.Fatalf("在线卡片缺少证据或入口 %q", want)
		}
	}
	browser, hasBrowser := tt.Find("代理浏览器 公司主网关")
	disconnect, hasDisconnect := tt.Find("断开 公司主网关")
	if !hasBrowser || !hasDisconnect || browser.W == 0 || browser.X+browser.W > disconnect.X+0.5 {
		t.Fatalf("在线卡片上应先显示代理浏览器，再显示断开：browser=%+v disconnect=%+v", browser, disconnect)
	}
	if _, ok := tt.Find("代理浏览器 办公网线路"); ok {
		t.Fatal("未登录的卡片不能显示代理浏览器")
	}
	if err := tt.Click("打开常用入口 公司主网关"); err != nil {
		t.Fatal(err)
	}
	if a.editor.open {
		t.Fatal("点击常用入口只应定位卡片")
	}
	tt.Frame()
	if err := tt.Click("打开连接详情 公司主网关"); err != nil {
		t.Fatalf("点击行名打开连接详情：%v", err)
	}
	tt.Frame()
	if !a.pointDetailOpen || a.pointDetailID != a.cfg.Points[0].ID || a.editor.open {
		t.Fatalf("点击卡片行名应打开连接详情而不是编辑器：detail=%v id=%q editor=%v", a.pointDetailOpen, a.pointDetailID, a.editor.open)
	}
	if !tt.HasText("连接详情") || !tt.HasText("代理地址") || tt.HasText("HTTP / SOCKS5") {
		t.Fatal("连接详情弹窗应展示代理地址，且不混入编辑器字段")
	}
	if err := tt.Click("关闭连接详情"); err != nil {
		t.Fatalf("关闭连接详情：%v", err)
	}
	tt.Frame()
	if a.pointDetailOpen {
		t.Fatal("关闭后连接详情仍打开")
	}
	if err := tt.Click("更多操作 公司主网关"); err != nil {
		t.Fatalf("打开更多菜单：%v", err)
	}
	if err := tt.Click("编辑配置"); err != nil {
		t.Fatalf("点击编辑配置：%v", err)
	}
	tt.Frame()
	if !a.editor.open || a.editor.editingID != a.cfg.Points[0].ID || a.pointDetailOpen {
		t.Fatal("编辑配置应独立打开对应接入点的编辑器")
	}
	if !tt.HasText("连接详情") || tt.HasText("HTTP / SOCKS5") {
		t.Fatal("编辑器里的连接详情默认应收起")
	}
	if err := tt.Click("查看详情"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("HTTP / SOCKS5") {
		t.Fatal("展开编辑器连接详情应当保留代理地址")
	}
}

func TestPointFailureShowsReasonAndLogin(t *testing.T) {
	a := testApp(t)
	v := vpn.View{
		ID:    "broken",
		Name:  "失效网关",
		State: vpn.StateError,
		Error: "登录失败，请检查凭据",
	}
	tt := ui.NewTester(func(c *ui.Context) { a.pointCard(c, v) }, 720, 520)
	tt.Frame()
	if !tt.HasText(v.Error) {
		t.Fatal("未展开诊断时应显示失败原因")
	}
	if _, ok := tt.Find("登录 " + v.Name); !ok {
		t.Fatal("发生错误后应保留登录按钮")
	}
}

func TestOnlinePointShowsUnconfirmedSessionCheck(t *testing.T) {
	a := testApp(t)
	view := vpn.View{ID: "gateway", Name: "办公网关", State: vpn.StateOnline, MonitorOn: true, Alive: "无法确认", AliveErr: "会话检测超时"}
	for _, test := range []struct {
		name string
		draw func(*ui.Context, vpn.View)
	}{
		{name: "full card", draw: a.pointCard},
		{name: "simple home", draw: a.simpleHome},
	} {
		t.Run(test.name, func(t *testing.T) {
			tester := ui.NewTester(func(ctx *ui.Context) { test.draw(ctx, view) }, 960, 720)
			tester.Frame()
			if !tester.HasText("暂时无法确认会话 · 会话检测超时") {
				t.Fatal("online card hides session monitoring failure")
			}
			if _, ok := tester.Find("断开 " + view.Name); !ok {
				t.Fatal("an unconfirmed check should still allow manual disconnect")
			}
		})
	}
}

type connectionPageSession struct {
	stubSession
	ended chan struct{}
}

func (session *connectionPageSession) Done() <-chan struct{} { return session.ended }

func (*connectionPageSession) Err() error { return errors.New("网络连接中断") }

func TestPointConnectionLifecycle(t *testing.T) {
	previous := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(previous)
	for _, test := range []struct {
		name string
		draw func(*app, *ui.Context, vpn.View)
	}{
		{name: "full card", draw: (*app).pointCard},
		{name: "simple home", draw: (*app).simpleHome},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := testApp(t)
				point := model.AccessPoint{ID: "gateway", Name: "办公网关", Server: "vpn.example.test", Port: 443}
				session := &connectionPageSession{ended: make(chan struct{})}
				attempts := 0
				a.mgr = vpn.NewManagerWithOptions(func(ctx context.Context, _ model.AccessPoint, _ vpn.Credentials) (vpn.Session, error) {
					attempts++
					if attempts == 1 {
						<-ctx.Done()
						return nil, ctx.Err()
					}
					return session, nil
				}, func(string) (vpn.Credentials, error) {
					return vpn.Credentials{Login: "test"}, nil
				}, a.bus, nil, vpn.ManagerOptions{DeferredStart: true})
				t.Cleanup(a.mgr.Close)
				a.mgr.Apply(model.Config{Settings: model.DefaultSettings(), Points: []model.AccessPoint{point}})
				tester := ui.NewTester(func(ctx *ui.Context) {
					view, _ := a.mgr.View(point.ID)
					test.draw(a, ctx, view)
				}, 960, 720)
				click := func(label string) {
					t.Helper()
					if err := tester.Click(label + " " + point.Name); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
					tester.Frame()
				}
				wantText := func(text string) {
					t.Helper()
					if !tester.HasText(text) {
						t.Fatalf("connection page lacks %q", text)
					}
				}
				tester.Frame()
				wantText("未登录")
				click("登录")
				wantText("登录中")
				click("取消")
				wantText("未登录")
				click("登录")
				wantText("在线")
				if _, ok := tester.Find("断开 " + point.Name); !ok {
					t.Fatal("online point has no disconnect action")
				}
				click("断开")
				wantText("未登录")
				click("登录")
				wantText("在线")
				close(session.ended)
				synctest.Wait()
				tester.Frame()
				wantText("网络连接中断")
				wantText("等待重连")
				if _, ok := tester.Find("立即重连 " + point.Name); !ok {
					t.Fatal("disconnected point has no immediate retry action")
				}
				click("取消重连")
				wantText("未登录")
				time.Sleep(6 * time.Second)
				synctest.Wait()
				if attempts != 3 {
					t.Fatalf("login attempts = %d, want 3 manual attempts", attempts)
				}
			})
		})
	}
}

func TestPointLoginDoesNotOpenEditor(t *testing.T) {
	a := layoutApp(t)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if err := tt.Click("登录 办公网线路"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.editor.open {
		t.Fatal("点击卡片的登录按钮不能同时打开编辑器")
	}
	if v, ok := a.mgr.View(a.cfg.Points[1].ID); !ok || v.State == vpn.StateOffline {
		t.Fatal("应开始登录所点击的接入点")
	}
}

// 分组策略：很少且同协议时平铺，跨协议或数量多时才按协议分组。
func TestUseProtocolGroups(t *testing.T) {
	mk := func(protos ...string) []vpn.View {
		out := make([]vpn.View, 0, len(protos))
		for i, p := range protos {
			out = append(out, vpn.View{ID: string(rune('a' + i)), Protocol: p})
		}
		return out
	}
	cases := []struct {
		name  string
		views []vpn.View
		want  bool
	}{
		{"没有接入点", mk(), false},
		{"只有一个", mk("atrust"), false},
		{"两个同协议", mk("atrust", "atrust"), false},
		{"两个不同协议", mk("atrust", "easyconnect"), true},
		{"三个同协议", mk("atrust", "atrust", "atrust"), true},
	}
	for _, c := range cases {
		if got := useProtocolGroups(c.views); got != c.want {
			t.Errorf("%s：useProtocolGroups = %v，想要 %v", c.name, got, c.want)
		}
	}
}

func TestQuickEntryActionDoesNotOpenEntry(t *testing.T) {
	opened, acted := false, false
	entry := quickTile{
		label:  "公司主网关",
		hint:   "aTrust",
		status: "在线",
		open:   func() { opened = true },
		action: tileAction{
			label: "代理浏览器",
			run:   func() { acted = true },
		},
	}
	tt := ui.NewTester(func(c *ui.Context) { quickLaunch(c, []quickTile{entry}) }, 720, 520)
	tt.Frame()
	if err := tt.Click("常用入口：代理浏览器 公司主网关"); err != nil || opened || !acted {
		t.Fatalf("快捷动作应独立于打开操作：err=%v opened=%v acted=%v", err, opened, acted)
	}
}

// 只有一个接入点时列表直接平铺：不该出现协议组头。
func TestSmallSetRendersFlat(t *testing.T) {
	a := testApp(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = append(cfg.Points, model.AccessPoint{
			ID:       "only",
			Name:     "唯一网关",
			Protocol: model.ProtocolEasyConnect,
			Server:   "https://vpn.example.edu.cn",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr.Apply(a.cfg)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	for _, unwanted := range []string{"easyconnect", "atrust"} {
		if strings.Contains(texts, unwanted) {
			t.Errorf("单个接入点不该摆协议组头，却出现了 %q；texts = %s", unwanted, texts)
		}
	}
}

// 深色主题的强调绿只留给强调：选中底色要明显比强调色更接近背景。
func TestDarkAccentStaysForEmphasis(t *testing.T) {
	dark := softDark
	if dark.Selection == dark.Accent {
		t.Fatal("选中底色不该等于强调色")
	}
	// 色彩饱和度的粗量度：max-min 通道差。选中底色该明显低于强调色。
	chroma := func(c ui.Color) int {
		hi := max(int(c.R), int(c.G), int(c.B))
		lo := min(int(c.R), int(c.G), int(c.B))
		return hi - lo
	}
	if chroma(dark.Selection) >= chroma(dark.Accent) {
		t.Errorf("选中底色 %v 比强调色 %v 更花", dark.Selection, dark.Accent)
	}
	// 选中底色只该比背景亮一点，不能自己变成一个大色块。
	lum := func(c ui.Color) int {
		return (int(c.R)*299 + int(c.G)*587 + int(c.B)*114) / 1000
	}
	if lift := lum(dark.Selection) - lum(dark.Background); lift > 40 {
		t.Errorf("选中底色比背景亮了 %d，夜里看着像贴在屏幕上的色块", lift)
	}
}

// 常用入口不重复展示常用网站；卡片高度固定，长 URL 也只占一行，不把卡片撑高。
func TestQuickEntriesExcludeWebsitesAndKeepUniformHeight(t *testing.T) {
	a := layoutApp(t)
	site := a.librarySnapshot().Shared.Sites[0]
	for _, tile := range a.quickTiles() {
		if tile.status == "网站" || tile.label == site.Name {
			t.Fatalf("常用入口不应重复展示常用网站：%+v", tile)
		}
	}
	longHint := "http://192.168.132.16:9011/eps73/login/very/long/path/that/must/not/wrap"
	shortHint := "aTrust"
	tt := ui.NewTester(func(c *ui.Context) {
		quickLaunch(c, []quickTile{
			{label: "长地址", hint: longHint, status: "在线", open: func() {}},
			{label: "短地址", hint: shortHint, status: "在线", open: func() {}},
		})
	}, 720, 240)
	tt.Frame()
	long, okLong := tt.Find("打开常用入口 长地址")
	short, okShort := tt.Find("打开常用入口 短地址")
	if !okLong || !okShort {
		t.Fatalf("缺少常用入口卡片：long=%v short=%v", okLong, okShort)
	}
	if diff := long.H - short.H; diff < -0.5 || diff > 0.5 || long.H < 50 {
		t.Fatalf("常用入口卡片高度应一致且不被长 URL 撑高：long=%+v short=%+v", long, short)
	}
	if hint, ok := tt.Find(longHint); !ok || hint.H > 22 {
		t.Fatalf("长 URL 应单行省略而不是换行撑高：found=%v rect=%+v", ok, hint)
	}
}
