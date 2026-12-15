package desktop

// 简单模式（M1）的验收用例：一个接入点、一个网址输入框、其余概念收进设置。
// 这些用例先写好，实现按它们来。
//
// 三条护栏也在这里钉住：
//   1. 简单模式只裁展示与默认值，不改任何业务逻辑（接管档位仍然按平台/配置隐藏）；
//   2. 一定要留显式退出（设置页「显示全部设置」）；
//   3. 日志与诊断入口不能消失（失败列表和设置页的日志分区都还在）。

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// onePointApp 造一个只有一个接入点的应用：简单模式的前提。
func onePointApp(t *testing.T, p model.AccessPoint) *app {
	t.Helper()
	a := testApp(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = []model.AccessPoint{p}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr.Apply(a.cfg)
	return a
}

// simpleApp 是「一个 aTrust 接入点 + 简单模式」的标准场景。
func simpleApp(t *testing.T) *app {
	t.Helper()
	a := onePointApp(t, model.AccessPoint{
		ID: "P1", Name: "公司主网关", Server: "atrust.corp.example", Port: 443,
		Username: "alice", AuthMode: string(model.AuthModePassword),
		Protocol: model.ProtocolATrust,
	})
	a.setSimpleMode(true)
	return a
}

// twoPointApp 造一个两个接入点的应用：简单模式在这种配置下退回列表。
// 两个点都带独立端口，用来盯「切模式不得改端口」这条不变式。
func twoPointApp(t *testing.T) *app {
	t.Helper()
	a := testApp(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = []model.AccessPoint{
			{ID: "P1", Name: "公司主网关", Server: "atrust.corp.example", Port: 443,
				Username: "a", AuthMode: string(model.AuthModePassword), SocksPort: 10001},
			{ID: "P2", Name: "办公网线路", Server: "ec.corp.example", Port: 443,
				Username: "b", AuthMode: string(model.AuthModePassword),
				Protocol: model.ProtocolEasyConnect, SocksPort: 10002},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr.Apply(a.cfg)
	return a
}

// frames 渲染一帧并返回所有可见文本。
func frames(t *testing.T, a *app, w, h int) (string, *ui.Tester) {
	t.Helper()
	tt := ui.NewTester(a.view, w, h)
	tt.Frame()
	return strings.Join(tt.Texts(), "|"), tt
}

// 首次运行默认就是简单模式；用户关掉之后 Normalize 也不能把它打开。
func TestSimpleModeDefaults(t *testing.T) {
	s := model.DefaultSettings()
	if !s.SimpleMode {
		t.Error("首次运行应当默认进简单模式")
	}
	var zero model.Settings
	zero.Normalize()
	if !zero.SimpleMode {
		t.Error("空设置应当归到默认值（简单模式）")
	}
	if zero.AggregatePort != 1080 {
		t.Errorf("空设置应当归到默认端口，实际 %d", zero.AggregatePort)
	}
	// 关掉之后必须留住：完整模式用户的设置里带着别的字段，不能被打回默认值。
	off := model.DefaultSettings()
	off.SimpleMode = false
	off.Normalize()
	if off.SimpleMode {
		t.Error("Normalize 不该把用户关掉的简单模式重新打开")
	}
}

// 新安装（还没有 config.json）进来就是简单模式；已经存过完整模式设置的旧配置
// 保持原样——默认值只对「还没做选择」的配置生效。
func TestFirstRunEntersSimpleMode(t *testing.T) {
	st, err := store.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Config().Settings.SimpleMode {
		t.Error("没有配置文件的首次运行应当进简单模式")
	}

	dir := t.TempDir()
	legacy := `{"version":1,"settings":{"listenHost":"127.0.0.1","aggregatePort":1080,` +
		`"routing":"latency","aggregateEnabled":true,"healthIntervalSec":60,` +
		`"autoReconnect":true,"secretStore":"file","captureMode":"system"}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := store.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if old.Config().Settings.SimpleMode {
		t.Error("存过的完整模式配置不该被迁进简单模式")
	}
}

// 简单模式的配置在启动时收敛一次：接入点都并进统一入口、统一入口保持开启，
// 但每个点的独立端口原样留着（改它会触发隧道重建）。
func TestSimpleModeConvergesOnLoad(t *testing.T) {
	dir := t.TempDir()
	raw := `{"version":1,"settings":{"simpleMode":true,"aggregatePort":1080,` +
		`"aggregateEnabled":false,"routing":"latency"},"points":[` +
		`{"id":"A","name":"A","server":"vpn.example","port":443,` +
		`"username":"a","inPool":false,"socksPort":1081}]}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := st.Config()
	if !cfg.Settings.AggregateEnabled {
		t.Error("简单模式下统一入口必须保持开启：它是唯一的代理地址")
	}
	if len(cfg.Points) != 1 || !cfg.Points[0].InPool {
		t.Errorf("简单模式下接入点应当并进统一入口，实际 %+v", cfg.Points)
	}
	if got := cfg.Points[0].SocksPort; got != 1081 {
		t.Errorf("收敛不该改独立端口（会触发隧道重建），实际 %d", got)
	}
}

// 简单模式的概念收敛：所有点都参与统一入口、统一入口保持开启；
// 但不动每个接入点的独立端口（改它会让在线隧道重登）。
func TestConvergeSimple(t *testing.T) {
	cfg := model.Config{
		Settings: model.Settings{
			ListenHost: "127.0.0.1", AggregatePort: 1080,
			Routing: model.RoutingLatency, AggregateEnabled: false,
		},
		Points: []model.AccessPoint{
			{ID: "A", Name: "A", SocksPort: 10001, InPool: false},
			{ID: "B", Name: "B", SocksPort: 0, InPool: false},
		},
	}
	cfg.ConvergeSimple()
	for _, p := range cfg.Points {
		if !p.InPool {
			t.Errorf("%s 应当加入统一入口：简单模式下只有一个代理地址", p.Name)
		}
	}
	// 端口必须原样留着：Manager.needsRestart 把它当成重建条件。
	if got := cfg.Points[0].SocksPort; got != 10001 {
		t.Errorf("收敛不该改独立端口（会触发隧道重登），实际 %d", got)
	}
	if got := cfg.Points[1].SocksPort; got != 0 {
		t.Errorf("本来没有独立端口的点不该被分配端口，实际 %d", got)
	}
	if !cfg.Settings.AggregateEnabled {
		t.Error("简单模式必须保留统一入口，它是唯一的代理地址")
	}
	cfg.ConvergeSimple()
	if cfg.Points[0].SocksPort != 10001 {
		t.Error("ConvergeSimple 应当可重复调用（幂等）")
	}
}

// 手写的配置只有 simpleMode: true 时，Normalize 的早退分支不能把整份设置重置掉。
func TestSettingsNormalizeKeepsSimpleMode(t *testing.T) {
	s := model.Settings{SimpleMode: true}
	s.Normalize()
	if !s.SimpleMode {
		t.Error("Normalize 不该清掉简单模式")
	}
	if s.ListenHost != "127.0.0.1" || s.AggregatePort != 1080 {
		t.Errorf("其余字段应当补上默认值，实际 %+v", s)
	}
}

// 顶栏在简单模式下收成纯单页，不需要顶部分段 Tab。
func TestPageNavSimpleMode(t *testing.T) {
	a := testApp(t)
	_, tt := frames(t, a, 880, 560)
	if _, ok := tt.Find("页面导航"); !ok {
		t.Fatal("完整模式应渲染导航容器")
	}
	pages := a.pages()
	if len(pages) != 3 || pages[0].Label != "接入点" || pages[2].Tab != 3 {
		t.Fatalf("完整模式应当是接入点、内网服务、本机软件三段，实际 %+v", pages)
	}
	a.setSimpleMode(true)
	pages = a.pages()
	if len(pages) != 0 {
		t.Fatalf("简单模式为纯单页，顶栏无需导航分段，实际 %+v", pages)
	}
	tt.Frame()
	if _, ok := tt.Find("页面导航"); ok {
		t.Fatal("简单模式不应保留空的导航容器")
	}
}

// 首屏：一张卡 + 接管方式 + 网址输入框；多网关那一套不出现，右上角已有齿轮不再塞重复的高级设置按钮。
func TestSimpleHomeLayout(t *testing.T) {
	a := simpleApp(t)
	texts, _ := frames(t, a, 1120, 780)
	for _, want := range []string{"连接", "公司主网关", "网络接管", "打开内网网站", "内网地址"} {
		if !strings.Contains(texts, want) {
			t.Errorf("首屏缺少 %q；texts = %s", want, texts)
		}
	}
	for _, no := range []string{"全部接入点重新登录", "常用入口", "本机软件", "网关资源", "独立 SOCKS5", "运行环境", "高级设置", "入口未启动"} {
		if strings.Contains(texts, no) {
			t.Errorf("简单模式首屏不该出现 %q；texts = %s", no, texts)
		}
	}
}

func TestSimpleModeHidesListeningProxyAddress(t *testing.T) {
	a := simpleApp(t)
	a.cfg.Settings.AggregatePort = freePorts(t, 1)[0]
	a.mgr.Apply(a.cfg)
	a.mgr.Start()
	addr := a.proxyFor(a.cfg.Points[0].ID)
	if addr == "" {
		t.Fatal("代理浏览器应当仍能取得统一入口地址")
	}
	assertHidden := func() {
		t.Helper()
		texts, tt := frames(t, a, 720, 520)
		if strings.Contains(texts, addr) || tt.HasText("统一入口未监听") {
			t.Fatal("简单模式不应显示代理监听地址或状态")
		}
		if _, ok := tt.Find("复制统一入口地址"); ok {
			t.Fatal("简单模式不应显示复制代理地址按钮")
		}
	}
	assertHidden()
	a.openSettingsAt(settingNetwork)
	assertHidden()
}

// 简单模式但不止一个接入点时退回列表：单卡只描述唯一那个，多个点会看不清。
func TestSimpleHomeFallsBackToMulti(t *testing.T) {
	a := twoPointApp(t)
	a.setSimpleMode(true)
	texts, _ := frames(t, a, 1120, 780)
	if !strings.Contains(texts, "公司主网关") || !strings.Contains(texts, "办公网线路") {
		t.Errorf("多个接入点时应当都列出来；texts = %s", texts)
	}
	if strings.Contains(texts, "打开内网网站") {
		t.Errorf("多个接入点时不该用单卡；texts = %s", texts)
	}
	// 退回列表也不能再露出每点端口：简单模式只有一个代理地址。
	if strings.Contains(texts, "SOCKS5") {
		t.Errorf("简单模式的列表不该提独立端口；texts = %s", texts)
	}
}

// 打开简单模式都要把 tab 收敛到唯一的首页 0。
func TestSimpleModeClampsTab(t *testing.T) {
	a := testApp(t)
	a.tab = 2
	a.setSimpleMode(true)
	if a.tab != 0 {
		t.Errorf("简单模式下没有「访问日志」页，tab 应当收敛到 0，实际 %d", a.tab)
	}
	a.tab = 3
	a.setSimpleMode(true)
	if a.tab != 0 {
		t.Errorf("简单模式为纯单页，tab 应当收敛到 0，实际 %d", a.tab)
	}
}

// 选择要落盘：下次启动还是简单模式；关掉也要落盘。
func TestSimpleModePersists(t *testing.T) {
	a := testApp(t)
	if a.simpleMode() {
		t.Fatal("界面用例的基线是完整模式（见 testApp）；新配置的默认值由 TestFirstRunEntersSimpleMode 盯")
	}
	a.setSimpleMode(true)
	if !a.store.Config().Settings.SimpleMode {
		t.Error("简单模式没有写进配置")
	}
	if !a.cfg.Settings.SimpleMode {
		t.Error("内存里的配置也要跟着变，否则界面要等重启")
	}
	a.setSimpleMode(false)
	if a.store.Config().Settings.SimpleMode {
		t.Error("关掉简单模式也要落盘")
	}
	if a.cfg.Settings.SimpleMode {
		t.Error("关掉之后内存里的配置应当同步")
	}
}

// 网址输入归一化：空的不开，缺协议的补 https。
func TestSiteTarget(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "", false},
		{"   ", "", false},
		{"oa.corp.example", "https://oa.corp.example/", true},
		{" https://oa.corp.example/x ", "https://oa.corp.example/x", true},
		{"http://10.1.1.5:8080", "http://10.1.1.5:8080/", true},
		{"10.1.1.5:8080", "https://10.1.1.5:8080/", true},
		{"https://user:secret@portal.test/", "", false},
		{"javascript:alert(1)", "", false},
	}
	for _, c := range cases {
		got, ok := siteTarget(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("siteTarget(%q) = %q,%v，期望 %q,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// 网址磁贴：网关下发的可打开应用 + 本机保存的浏览器项目，按地址去重，别的点不算。
func TestSimpleSiteTiles(t *testing.T) {
	a := onePointApp(t, model.AccessPoint{ID: "A", Name: "A", Server: "a.example", Port: 443})
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.LocalApps = []model.LocalApp{
			{ID: "l1", Name: "OA 门户", PointID: "A", Mode: model.LocalAppBrowser, URL: "https://oa.corp.example"},
			{ID: "l2", Name: "别家的库", PointID: "B", Mode: model.LocalAppTCPForward,
				RemoteAddress: "10.0.0.1:3306", ListenPort: 3306},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	v := vpn.View{ID: "A", State: vpn.StateOnline, Apps: []vpn.App{
		{ID: "app-1", Name: "部门管理系统", AccessEntry: "https://oa.corp.example"},
		{ID: "app-2", Name: "报表系统", AccessEntry: "http://report.corp.example"},
	}}
	tiles := a.simpleSiteTiles(v)
	if len(tiles) != 2 {
		t.Fatalf("应当有 2 个磁贴（同址去重、别的接入点不算），实际 %+v", tiles)
	}
	if tiles[0].URL != "https://oa.corp.example" || tiles[0].Name != "部门管理系统" {
		t.Errorf("网关下发的应用应当排在前面，实际 %+v", tiles[0])
	}
	if tiles[1].URL != "http://report.corp.example" {
		t.Errorf("第二个磁贴应当是报表系统，实际 %+v", tiles[1])
	}
	// 离线时只剩本机保存的网址：没登录也敢让人点进去是很糟的体验。
	offline := a.simpleSiteTiles(vpn.View{ID: "A", State: vpn.StateError})
	if len(offline) != 1 || offline[0].Name != "OA 门户" {
		t.Errorf("离线时应当只保留本机保存的网址，实际 %+v", offline)
	}
}

// 设置页：简单模式下只留常用项，并且给一个「显示全部设置」的出口。
func TestSimpleSettingsHidesAdvanced(t *testing.T) {
	a := simpleApp(t)
	a.openSettingsAt(settingGeneral)
	texts, tt := frames(t, a, 1120, 780)
	for _, want := range []string{"简单模式", "显示全部设置"} {
		if !strings.Contains(texts, want) {
			t.Errorf("简单模式的设置页缺少 %q；texts = %s", want, texts)
		}
	}
	for _, no := range []string{"监听地址", "统一入口端口", "分流模式"} {
		if strings.Contains(texts, no) {
			t.Errorf("简单模式不该露出 %q；texts = %s", no, texts)
		}
	}
	if err := tt.Click("显示全部设置"); err != nil {
		t.Fatalf("点「显示全部设置」失败: %v", err)
	}
	tt.Frame()
	if a.simpleMode() {
		t.Error("「显示全部设置」应当关掉简单模式")
	}
	if texts := strings.Join(tt.Texts(), "|"); !strings.Contains(texts, "监听地址") {
		t.Errorf("关掉之后应当能看到专业设置；texts = %s", texts)
	}
}

// 「内网网站」页：一个输入框 + 磁贴，不出现本机项目的模式/执行文件那一套。
func TestSimpleSitesPage(t *testing.T) {
	a := simpleApp(t)
	a.tab = 3
	texts, _ := frames(t, a, 1120, 780)
	for _, want := range []string{"内网网站", "内网地址", "用代理浏览器打开"} {
		if !strings.Contains(texts, want) {
			t.Errorf("网站页缺少 %q；texts = %s", want, texts)
		}
	}
	for _, no := range []string{"＋ 添加项目", "搜索本机项目", "软件 TCP 接管"} {
		if strings.Contains(texts, no) {
			t.Errorf("简单模式的网站页不该出现 %q；texts = %s", no, texts)
		}
	}
}

// 切简单模式不能改任何接入点的独立端口：Manager 把它当重建条件，
// 改了就会把在线隧道拆了重登（WeCom / SSO 用户会掉回扫码）。
func TestSimpleModeKeepsSocksPorts(t *testing.T) {
	a := twoPointApp(t)
	want := make(map[string]int, len(a.cfg.Points))
	for _, p := range a.cfg.Points {
		want[p.ID] = p.SocksPort
	}
	for _, on := range []bool{true, false} {
		a.setSimpleMode(on)
		for _, p := range a.cfg.Points {
			if p.SocksPort != want[p.ID] {
				t.Errorf("简单模式=%v 时 %s 的端口变成了 %d（原本 %d）",
					on, p.Name, p.SocksPort, want[p.ID])
			}
		}
		if on && !a.cfg.Points[0].InPool {
			t.Error("简单模式应当让接入点参与统一入口")
		}
	}
}

// 多接入点退回列表时，失败汇总也不能跳到简单模式里不存在的 tab 2。
func TestSimpleFallbackLogEntry(t *testing.T) {
	a := twoPointApp(t)
	a.setSimpleMode(true)
	a.bus.Add(vpn.AccessFail, "生产报表数据库 127.0.0.1:3306 本地端口被占用")
	texts, tt := frames(t, a, 1120, 780)
	if !strings.Contains(texts, "最近 1 条访问失败") {
		t.Fatalf("失败汇总没有渲染；texts = %s", texts)
	}
	if err := tt.Click("最近 1 条访问失败"); err != nil {
		t.Fatalf("点失败汇总失败: %v", err)
	}
	tt.Frame()
	if a.tab == 2 {
		t.Error("简单模式没有「访问日志」页，不该跳到 tab 2")
	}
	if !a.settings.open || a.settings.section != settingLogs {
		t.Errorf("日志入口应当落到设置页的日志分区，实际 open=%v section=%d",
			a.settings.open, a.settings.section)
	}
}

type dialSuccessSession struct {
	stubSession
}

func (s dialSuccessSession) Info() vpn.SessionInfo {
	info := s.stubSession.Info()
	info.Resources = &workeripc.ResourceSnapshot{
		IPRules: []workeripc.IPRule{{Min: "10.20.0.1", Max: "10.20.0.1", PortMin: 443, PortMax: 443, Protocol: "tcp"}},
	}
	return info
}

func (s dialSuccessSession) DialVPN(context.Context, string, string) (net.Conn, error) {
	// 确保拨号延迟落在可展示的毫秒级。
	time.Sleep(2 * time.Millisecond)
	client, server := net.Pipe()
	_ = server.Close()
	return client, nil
}

// 简单模式多接入点在线时：行内证据与连接详情都隐藏代理地址，
// 但打开代理浏览器所用的 proxyFor 能力仍保留。
func TestSimpleModeMultiPointHidesPointProxyBeforeAndInDetail(t *testing.T) {
	a := twoPointApp(t)
	a.setSimpleMode(true)
	ports := freePorts(t, 3)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Settings.AggregatePort = ports[0]
		cfg.Points[0].SocksPort = ports[1]
		cfg.Points[1].SocksPort = ports[2]
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr = vpn.NewManager(
		func(ctx context.Context, p model.AccessPoint, creds vpn.Credentials) (vpn.Session, error) {
			return dialSuccessSession{stubSession: stubSession{ip: "10.10.1.23", apps: demoApps()}}, nil
		},
		a.credentials,
		a.bus,
		a.invalidate,
	)
	t.Cleanup(a.mgr.Close)
	a.mgr.Apply(a.cfg)
	if err := a.store.SetPassword("P1", "pw"); err != nil {
		t.Fatal(err)
	}
	a.mgr.Start()
	a.mgr.Connect("P1")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if online, _, _ := a.mgr.Counts(); online >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if online, _, _ := a.mgr.Counts(); online != 1 {
		t.Fatal("测试前提失败：P1 未上线")
	}
	agg := a.mgr.Aggregate()
	if !agg.Running || agg.Addr == "" {
		t.Fatalf("测试前提失败：统一入口未启动：%+v", agg)
	}
	conn, err := a.mgr.Dial(context.Background(), "tcp", "10.20.0.1:443")
	if err != nil {
		t.Fatalf("测试前提失败：拨号失败：%v", err)
	}
	conn.Close()
	v, ok := a.mgr.View("P1")
	if !ok || v.Latency < time.Millisecond {
		t.Fatalf("测试前提失败：P1 缺少可展示的拨号延迟：%+v", v)
	}
	proxy := a.proxyFor("P1")
	if proxy == "" {
		t.Fatal("简单模式仍应保留 proxyFor 取得代理地址的能力")
	}

	texts, tt := frames(t, a, 1120, 780)
	if strings.Contains(texts, agg.Addr) || strings.Contains(texts, proxy) {
		t.Errorf("简单模式在线接入点不应露出聚合/代理地址；texts = %s", texts)
	}
	if tt.HasText("接入点代理") {
		t.Errorf("简单模式在线接入点不应显示「接入点代理」；texts = %s", texts)
	}
	if err := tt.Click("打开连接详情 公司主网关"); err != nil {
		t.Fatalf("点击打开连接详情：%v", err)
	}
	tt.Frame()
	modalTexts := strings.Join(tt.Texts(), "|")
	if strings.Contains(modalTexts, agg.Addr) || strings.Contains(modalTexts, proxy) {
		t.Errorf("简单模式连接详情不应露出聚合/代理地址；texts = %s", modalTexts)
	}
	if strings.Contains(modalTexts, "代理地址") {
		t.Errorf("简单模式连接详情不应显示「代理地址」；texts = %s", modalTexts)
	}
	for _, want := range []string{"隧道 IP", "10.10.1.23", "拨号延迟"} {
		if !strings.Contains(modalTexts, want) {
			t.Errorf("简单模式连接详情缺少 %q；texts = %s", want, modalTexts)
		}
	}
}

// 简单模式多接入点退回列表时也不重新露出统一入口地址与复制按钮。
func TestSimpleModeMultiPointHidesUnifiedEntry(t *testing.T) {
	a := twoPointApp(t)
	a.setSimpleMode(true)
	a.cfg.Settings.AggregatePort = freePorts(t, 1)[0]
	a.mgr.Apply(a.cfg)
	a.mgr.Start()
	agg := a.mgr.Aggregate()
	if !agg.Running || agg.Addr == "" {
		t.Fatalf("测试前提失败：统一入口未启动：%+v", agg)
	}
	texts, tt := frames(t, a, 1120, 780)
	if strings.Contains(texts, agg.Addr) || strings.Contains(texts, "socks5://") {
		t.Errorf("简单模式多接入点不应显示统一入口地址；texts = %s", texts)
	}
	if tt.HasText("统一入口") {
		t.Errorf("简单模式多接入点不应显示统一入口状态；texts = %s", texts)
	}
	if _, ok := tt.Find("复制统一入口地址"); ok {
		t.Error("简单模式多接入点不应显示复制统一入口地址按钮")
	}
	for _, want := range []string{"公司主网关", "办公网线路"} {
		if !tt.HasText(want) {
			t.Errorf("简单模式多接入点仍应渲染接入点列表，缺少 %q；texts = %s", want, texts)
		}
	}
}

// 多接入点的「内网网站」页不能多出输入框：输入框绑的是同一份 a.siteURL，
// 每个点各画一份就会出现“填了但不知道从哪条隧道出去”的局面。
func TestSimpleSitesPageSingleInput(t *testing.T) {
	one := simpleApp(t)
	one.tab = 3
	oneTexts, _ := frames(t, one, 1120, 780)

	two := twoPointApp(t)
	two.setSimpleMode(true)
	two.tab = 3
	twoTexts, _ := frames(t, two, 1120, 780)

	// ui.Field 会把标题算成两个文本元素，所以不比绝对值，只盯「点数不影响个数」。
	if got, want := strings.Count(twoTexts, "内网地址"), strings.Count(oneTexts, "内网地址"); got != want {
		t.Errorf("内网地址输入框不该随接入点数量增加（单点 %d 次、双点 %d 次）；texts = %s",
			want, got, twoTexts)
	}
	// 磁贴按接入点分组时要能看出归属。
	if !strings.Contains(twoTexts, "公司主网关") || !strings.Contains(twoTexts, "办公网线路") {
		t.Errorf("磁贴分组应当标出接入点名；texts = %s", twoTexts)
	}
}

// 首屏在最小窗口里也不能越界：简单模式主打的是「一眼看完」，
// 溢出等于把关键按钮裁掉。
func TestSimpleHomeFitsNarrowWindow(t *testing.T) {
	a := simpleApp(t)
	for _, size := range []struct{ w, h int }{{880, 560}, {1120, 780}} {
		tt := ui.NewTester(a.view, size.w, size.h)
		tt.Frame()
		for _, label := range []string{"连接", "公司主网关", "网络接管", "内网地址", "用代理浏览器打开"} {
			r, ok := tt.Find(label)
			if !ok {
				t.Errorf("%dx%d 找不到 %q", size.w, size.h, label)
				continue
			}
			if r.X < -0.5 || r.Y < -0.5 ||
				r.X+r.W > float32(size.w)+0.5 || r.Y+r.H > float32(size.h)+0.5 {
				t.Errorf("%dx%d: %q 越出窗口 rect=%+v", size.w, size.h, label, r)
			}
		}
	}
}

// 护栏 1：简单模式不复制接管逻辑。平台/配置做不到的档位照样隐藏。
func TestSimpleHomeKeepsCaptureModes(t *testing.T) {
	if !supportsSystemProxy() {
		t.Skip("本平台没有系统代理这一档")
	}
	a := onePointApp(t, model.AccessPoint{
		ID: "E", Name: "河投商城", Server: "ec.corp.example", Port: 443,
		Username: "alice", AuthMode: string(model.AuthModePassword),
		Protocol: model.ProtocolEasyConnect,
	})
	a.setSimpleMode(true)
	texts, _ := frames(t, a, 1120, 780)
	if !strings.Contains(texts, captureSystem) {
		t.Errorf("首屏应当能切系统代理；texts = %s", texts)
	}
	if strings.Contains(texts, captureGlobalTUN) {
		t.Errorf("只有 EasyConnect 接入点时不该出现全局 TUN；texts = %s", texts)
	}
}

// 护栏：弹窗正文高度自适应必须为 Header、Footer 和 Panel Padding 预留安全空间，
// 防止在紧凑窗口下弹窗溢出视口导致底部操作按钮被截断。
func TestDialogBodyHeightFitsViewport(t *testing.T) {
	a := onePointApp(t, model.AccessPoint{
		ID: "E", Name: "测试点", Server: "ec.corp.example", Port: 443,
	})
	for _, winH := range []float32{480, 520, 560, 600, 720, 900} {
		a.windowH = winH
		bodyH := a.dialogBodyMaxHeight()
		if bodyH < dialogBodyMin || bodyH > dialogBodyMax {
			t.Errorf("winH=%.0f: bodyH=%.0f 超出上下限 [%.0f, %.0f]", winH, bodyH, dialogBodyMin, dialogBodyMax)
		}
		// 弹窗固定占用 (Header ~50 + Footer ~45 + Gaps ~20 + Padding ~40) 约 155 DIP，
		// 加上计算出的正文高度后，总高必须小于窗口高度，保证 Footer 永远完整露在视口内。
		const estimatedFixedOverhead float32 = 155
		totalH := bodyH + estimatedFixedOverhead
		if totalH > winH {
			t.Errorf("winH=%.0f: 弹窗预估总高 %.0f 超出视口！底部按钮将被截断", winH, totalH)
		}
	}
}
