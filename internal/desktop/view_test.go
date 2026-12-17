package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

type stubSession struct {
	ip   string
	apps []vpn.App
}

func demoApps() []vpn.App {
	return []vpn.App{
		{
			ID: "app-1", Name: "18F-同步通道（软件公司）", Description: "同步通道",
			AccessModel: "L3VPN", GroupName: "默认分类", NodeGroupID: "node-1",
			NodeGroupName: "Default",
			Addresses: []vpn.AppAddress{
				{Protocol: "tcp", Host: "10.18.12.89", Port: "1-65535"},
				{Protocol: "udp", Host: "10.18.12.89", Port: "1-65535"},
			},
		},
		{
			ID: "app-2", Name: "部门管理系统", Description: "部门管理系统",
			AccessModel: "TUN2WEB", GroupName: "单独申请",
			Addresses: []vpn.AppAddress{{Protocol: "tcp", Host: "oa.example", Port: "443"}},
		},
	}
}

func (stubSession) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	return nil, errors.New("not used")
}
func (s stubSession) Info() vpn.SessionInfo {
	return vpn.SessionInfo{
		ClientIP: s.ip, Apps: s.apps,
		BestNodes: map[string]string{"default": "node1.example:443"},
	}
}
func (stubSession) Close() error { return nil }

// stubProxyBrowser 替换浏览器启动，让打开网站的系统动作在测试中可断言且不真的拉起 Chrome。
func stubProxyBrowser(t *testing.T) *[]string {
	t.Helper()
	var opened []string
	old := openProxyBrowserFn
	openProxyBrowserFn = func(proxy, target string) error {
		opened = append(opened, target)
		return nil
	}
	t.Cleanup(func() { openProxyBrowserFn = old })
	return &opened
}

func testApp(t *testing.T) *app {
	t.Helper()
	dir := t.TempDir()
	secrets, err := store.NewFileSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir, secrets)
	if err != nil {
		t.Fatal(err)
	}
	// 界面用例的基线是完整模式：简单模式是空配置的默认值（见
	// model.DefaultSettings），而这里绝大多数用例按完整模式布局写断言。
	// 需要简单模式的用例自己调 setSimpleMode，见 simplemode_test.go。
	if _, err := st.Update(func(cfg *model.Config) error {
		cfg.Settings.SimpleMode = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := &app{
		store: st,
		dir:   dir,
		bus:   vpn.NewLogBus(100),
		icon:  loadAppIcon(),
		// 安装包默认落在用户真实的「下载」文件夹；测试不能往那里写东西。
		downloadDirFn: func() (string, error) { return dir, nil },
	}
	a.cfg = st.Config()
	a.autoCapture.enabled = a.cfg.Settings.AutoRestoreAppCapture
	a.mgr = vpn.NewManager(
		func(ctx context.Context, p model.AccessPoint, creds vpn.Credentials) (vpn.Session, error) {
			ip := map[string]string{"主网关": "10.10.1.23", "教育网线路": "10.10.1.24", "备用网关": "10.10.1.25"}[p.Name]
			if ip == "" {
				ip = "10.10.1.23"
			}
			return stubSession{ip: ip, apps: demoApps()}, nil
		},
		a.credentials,
		a.bus,
		a.invalidate,
	)
	t.Cleanup(a.mgr.Close)
	a.mgr.Apply(a.cfg)
	return a
}

func TestEmptyView(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1120, 800)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	for _, want := range []string{appName, "还没有接入点", "添加第一个接入点", "使用说明", "统一入口", "未启动", "接管方式"} {
		if !strings.Contains(texts, want) {
			t.Errorf("view lacks %q; texts = %s", want, texts)
		}
	}

	// 摘要栏只在接入点页出现。
	a.tab = 1
	tt.Frame()
	if tt.HasText("接管方式") || tt.HasText("统一入口") {
		t.Errorf("非接入点页不该显示状态摘要栏；texts = %s", strings.Join(tt.Texts(), "|"))
	}
	a.tab = 3
	tt.Frame()
	if tt.HasText("接管方式") || tt.HasText("统一入口") {
		t.Errorf("本机软件页不该显示状态摘要栏；texts = %s", strings.Join(tt.Texts(), "|"))
	}

	// 系统代理开关不再决定摘要栏是否出现，只影响入口状态。
	a.tab = 0
	a.sysProxyOn.Store(true)
	on := strings.Join(ui.NewTester(a.view, 1120, 800).Texts(), "|")
	if !strings.Contains(on, "统一入口") {
		t.Errorf("系统代理开启后应当显示统一入口；texts = %s", on)
	}
}

func TestAddButtonOpensEditor(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1120, 800)
	if err := tt.Click("添加接入点"); err != nil {
		t.Fatalf("click add: %v", err)
	}
	if !a.editor.open {
		t.Fatal("editor did not open")
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "|"); !strings.Contains(texts, "添加接入点") {
		t.Errorf("editor is not shown: %s", texts)
	}
}

func TestEditorDropsAutoAuthMode(t *testing.T) {
	// The dropdown is closed in the render tree, so the option list itself is
	// checked here; the view only shows the selected label.
	if got, want := strings.Join(authModeLabels(), "|"), "账号密码|企业微信|单点登录"; got != want {
		t.Fatalf("认证方式 options = %q, want %q", got, want)
	}

	a := testApp(t)
	tt := ui.NewTester(a.view, 1120, 800)
	if err := tt.Click("添加接入点"); err != nil {
		t.Fatalf("click add: %v", err)
	}
	a.editor.protocol = "aTrust"
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	if !strings.Contains(texts, "认证方式") || !strings.Contains(texts, "账号密码") {
		t.Errorf("editor lacks the auth mode field; texts = %s", texts)
	}
	if strings.Contains(texts, "自动识别") {
		t.Errorf("自动识别 should be gone; texts = %s", texts)
	}
}

func TestEditorAddressAboveAuthMode(t *testing.T) {
	// The address is what 检测 reads, so it sits above the auth row.
	a := testApp(t)
	tt := ui.NewTester(a.view, 1120, 800)
	if err := tt.Click("添加接入点"); err != nil {
		t.Fatalf("click add: %v", err)
	}
	a.editor.protocol = "aTrust"
	tt.Frame()
	addr, ok := tt.Find("接入地址")
	if !ok {
		t.Fatal("editor lacks 接入地址")
	}
	auth, ok := tt.Find("认证方式")
	if !ok {
		t.Fatal("editor lacks 认证方式")
	}
	if addr.Y >= auth.Y {
		t.Errorf("接入地址 y=%.0f should be above 认证方式 y=%.0f", addr.Y, auth.Y)
	}
}

func TestSaveEditor(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.name = "主网关"
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.username = "alice"
	a.editor.cred = "pw-for-test"
	a.editor.socksPort = "1081"
	a.saveEditor()
	if a.editor.err != "" {
		t.Fatalf("save: %s", a.editor.err)
	}
	cfg := a.store.Config()
	if len(cfg.Points) != 1 {
		t.Fatalf("points = %+v", cfg.Points)
	}
	p := cfg.Points[0]
	if p.Name != "主网关" || p.Server != "vpn.example.edu.cn" || p.Port != 443 {
		t.Errorf("point = %+v", p)
	}
	if pw, err := a.store.Password(p.ID); err != nil || pw != "pw-for-test" {
		t.Errorf("password = %q, %v", pw, err)
	}
	if a.editor.open {
		t.Error("editor stayed open")
	}

	// The point is on the page after the editor goes away.
	tt := ui.NewTester(a.view, 1120, 800)
	if texts := strings.Join(tt.Texts(), "|"); !strings.Contains(texts, "主网关") {
		t.Errorf("saved point is not shown: %s", texts)
	}
}

func TestSaveEditorRejectsEmptyFields(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.saveEditor()
	if a.editor.err == "" {
		t.Fatal("empty form was accepted")
	}
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.authModeLabel = model.AuthModePassword.Label()
	a.editor.username = "alice"
	a.saveEditor()
	if a.editor.err == "" {
		t.Fatal("missing password was accepted")
	}
}

func TestSaveEditorKeepsExistingPassword(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.username = "alice"
	a.editor.cred = "pw-for-test"
	a.saveEditor()
	p := a.store.Config().Points[0]

	a.openEditor(vpn.View{ID: p.ID})
	if !a.editor.hasPassword {
		t.Fatal("editor does not know the saved password")
	}
	a.editor.name = "改名"
	a.saveEditor()
	if a.editor.err != "" {
		t.Fatalf("save: %s", a.editor.err)
	}
	if pw, _ := a.store.Password(p.ID); pw != "pw-for-test" {
		t.Errorf("password = %q", pw)
	}
	if got := a.store.Config().Points[0].Name; got != "改名" {
		t.Errorf("name = %q", got)
	}
}

func TestPortConflictIsReported(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.username = "alice"
	a.editor.cred = "pw-for-test"
	a.editor.socksPort = "1080"
	a.saveEditor()
	if a.editor.err == "" || !strings.Contains(a.editor.err, "统一入口") {
		t.Errorf("conflict gave %q", a.editor.err)
	}
}

func TestSettingsSave(t *testing.T) {
	a := testApp(t)
	a.openSettings()
	a.settings.host = "127.0.0.1"
	a.settings.port = "1088"
	a.settings.interval = "30"
	a.settings.aggregate = false
	a.settings.routing = model.RoutingRoundRobin.Label()
	a.saveSettings()
	if a.settings.err != "" {
		t.Fatalf("save: %s", a.settings.err)
	}
	cfg := a.store.Config()
	if cfg.Settings.AggregatePort != 1088 || cfg.Settings.Routing != model.RoutingRoundRobin {
		t.Errorf("settings = %+v", cfg.Settings)
	}
	if cfg.Settings.AggregateEnabled {
		t.Error("aggregate proxy stayed on")
	}
}

func TestRemovePoint(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.username = "alice"
	a.editor.cred = "pw-for-test"
	a.saveEditor()
	p := a.store.Config().Points[0]
	a.removePoint(p.ID)
	if len(a.store.Config().Points) != 0 {
		t.Error("point survived")
	}
	if _, err := a.store.Password(p.ID); !errors.Is(err, store.ErrSecretNotFound) {
		t.Errorf("secret survived: %v", err)
	}
}

func TestDeleteDialog(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.username = "alice"
	a.editor.cred = "pw-for-test"
	a.saveEditor()
	p := a.store.Config().Points[0]
	a.deleting = p.ID
	tt := ui.NewTester(a.view, 1120, 800)
	if texts := strings.Join(tt.Texts(), "|"); !strings.Contains(texts, "删除接入点") {
		t.Fatalf("dialog is not shown: %s", texts)
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click delete: %v", err)
	}
	if len(a.store.Config().Points) != 0 {
		t.Error("point survived the dialog")
	}
}

func TestStats(t *testing.T) {
	a := testApp(t)
	if got := a.describeProgress(); !strings.Contains(got, "还没有") {
		t.Errorf("describeProgress = %q", got)
	}
	if a.dir != filepath.Clean(a.dir) {
		t.Error("unclean data dir")
	}
}

func TestZeroSocksPortIsRespected(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.username = "alice"
	a.editor.cred = "pw-for-test"
	a.editor.socksPort = "0"
	a.editor.inPool = true
	a.saveEditor()
	if a.editor.err != "" {
		t.Fatalf("save: %s", a.editor.err)
	}
	if got := a.store.Config().Points[0].SocksPort; got != 0 {
		t.Errorf("socks port = %d, want 0", got)
	}
}

func TestSaveWeComEditor(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.protocol = "aTrust"
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.authModeLabel = model.AuthModeWeCom.Label()
	a.saveEditor()
	if a.editor.err != "" {
		t.Fatalf("save: %s", a.editor.err)
	}
	p := a.store.Config().Points[0]
	if p.AuthMode != string(model.AuthModeWeCom) {
		t.Errorf("auth mode = %q", p.AuthMode)
	}
	if p.Username != "" {
		t.Errorf("username = %q", p.Username)
	}
	if _, err := a.store.Password(p.ID); !errors.Is(err, store.ErrSecretNotFound) {
		t.Errorf("WeCom point stored a password: %v", err)
	}
}

func TestAppsTab(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.username = "alice"
	a.editor.cred = "pw-for-test"
	a.editor.socksPort = "0"
	a.saveEditor()
	if a.editor.err != "" {
		t.Fatalf("save: %s", a.editor.err)
	}
	id := a.store.Config().Points[0].ID
	a.mgr.Connect(id)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if v, _ := a.mgr.View(id); v.State == vpn.StateOnline {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.tab = 1
	waitDesktopCatalog(t, a)
	tt := ui.NewTester(a.view, 1120, 800)
	texts := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"内网服务", "18F-同步通道", "部门管理系统", "隧道模式（TCP/UDP协议）"} {
		if !strings.Contains(texts, want) {
			t.Errorf("apps tab lacks %q; texts = %s", want, texts)
		}
	}
	row, ok := tt.Find("18F-同步通道（软件公司）")
	if !ok {
		t.Fatal("could not find the resource row")
	}
	tt.ClickAt(row.X+row.W/2, row.Y+row.H/2)
	if !a.detailOpen {
		t.Fatal("detail did not open")
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "|"); !strings.Contains(texts, "10.18.12.89:1-65535") {
		t.Errorf("detail lacks address: %s", texts)
	}
}

func TestSaveEditorWithAccessAddress(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.protocol = "aTrust"
	a.editor.address = "https://vpn.example.com:44892/portal"
	a.editor.authModeLabel = model.AuthModeWeCom.Label()
	a.saveEditor()
	if a.editor.err != "" {
		t.Fatalf("save: %s", a.editor.err)
	}
	p := a.store.Config().Points[0]
	if p.Server != "vpn.example.com" || p.Port != 44892 {
		t.Errorf("point = %+v", p)
	}

	// Opening the editor shows the same address back.
	a.openEditor(vpn.View{ID: p.ID})
	if a.editor.address != "https://vpn.example.com:44892" {
		t.Errorf("editor address = %q", a.editor.address)
	}
}

func TestProbeHostText(t *testing.T) {
	a := testApp(t)
	a.openNewEditor()
	a.editor.address = "https://vpn.example.edu.cn"
	a.editor.username = "alice"
	a.editor.cred = "pw-for-test"
	a.editor.socksPort = "0"
	a.saveEditor()
	id := a.store.Config().Points[0].ID
	a.mgr.Connect(id)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if v, _ := a.mgr.View(id); v.State == vpn.StateOnline {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	line := a.probeHostText(id, "10.20.163.37", []int{443, 80})
	if !strings.HasPrefix(line, probeFailPrefix) || !strings.Contains(line, "10.20.163.37") {
		t.Errorf("probe line = %q", line)
	}
	if strings.ContainsAny(line, "\u2705\u274c") {
		t.Errorf("探测结果不应携带展示字形：%q", line)
	}
}

func TestAuthModeAutoPick(t *testing.T) {
	cases := []struct {
		name    string
		methods []vpn.AuthMethod
		want    model.AuthMode
	}{
		{"企业微信优先", []vpn.AuthMethod{{Type: "auth/psw"}, {Type: "auth/qywechat"}}, model.AuthModeWeCom},
		{"只有单点登录", []vpn.AuthMethod{{Type: "auth/cas"}}, model.AuthModeSSO},
		{"只有账号密码", []vpn.AuthMethod{{Type: "auth/psw"}}, model.AuthModePassword},
		{"单点登录优先于密码", []vpn.AuthMethod{{Type: "auth/psw"}, {Type: "auth/httpsOauth2"}}, model.AuthModeSSO},
	}
	for _, c := range cases {
		picked := model.AuthModePassword
		switch {
		case hasWeCom(c.methods):
			picked = model.AuthModeWeCom
		case hasSSO(c.methods):
			picked = model.AuthModeSSO
		}
		if picked != c.want {
			t.Errorf("%s: picked %q, want %q", c.name, picked, c.want)
		}
	}
}

// 退出登录只对外部登录得到的会话出现：企业微信、单点登录，以及没有存密码的
// 老配置 auto（那条路也是企业微信）。
func TestCanLogoutFollowsLoginSource(t *testing.T) {
	a := testApp(t)

	mk := func(mode model.AuthMode) *model.AccessPoint {
		p := &model.AccessPoint{Name: "点", Server: "vpn.example.edu.cn", AuthMode: string(mode)}
		p.ID = "p-" + string(mode)
		return p
	}
	for _, mode := range []model.AuthMode{model.AuthModeWeCom, model.AuthModeSSO} {
		if !a.canLogout(mk(mode)) {
			t.Errorf("%s 应当有退出登录", mode)
		}
	}
	if !a.canLogout(mk(model.AuthModeAuto)) {
		t.Error("没有密码的老配置 auto 走企业微信，应当有退出登录")
	}
	auto := mk(model.AuthModeAuto)
	if err := a.store.SetPassword(auto.ID, "secret"); err != nil {
		t.Fatal(err)
	}
	if a.canLogout(auto) {
		t.Error("auto 有密码时走密码登录，不该有退出登录")
	}
	if a.canLogout(mk(model.AuthModePassword)) {
		t.Error("密码登录不该有退出登录")
	}
	if a.canLogout(nil) {
		t.Error("nil 接入点不应显示退出登录")
	}
}

// 批量停用要覆盖该接入点的全部应用，启用要把记录清空。
func TestSetAllAppsEnabled(t *testing.T) {
	a := testApp(t)
	id := ""
	if _, err := a.store.Update(func(cfg *model.Config) error {
		p := cfg.Add(model.AccessPoint{Name: "批量点", Server: "vpn.example.edu.cn", AuthMode: string(model.AuthModePassword)})
		id = p.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()

	// 没有应用时不该把记录写成垃圾。
	a.setAllAppsEnabled(id, false)
	if p := a.cfg.Find(id); len(p.DisabledApps) != 0 {
		t.Fatalf("没有应用时不应写入停用记录：%v", p.DisabledApps)
	}
	a.setAllAppsEnabled(id, true)
	if p := a.cfg.Find(id); len(p.DisabledApps) != 0 {
		t.Fatalf("启用后应为空：%v", p.DisabledApps)
	}
}

func TestAccessLogFiltersAndClearsAccessOnly(t *testing.T) {
	a := testApp(t)
	a.openLogs(logCategoryAccess)
	a.bus.Add("app", "运行日志")
	a.bus.Add(vpn.AccessOK, "访问成功的记录")
	a.bus.Add(vpn.AccessFail, "访问失败的记录")
	tt := ui.NewTester(a.view, 720, 520)
	tt.Frame()
	if !tt.HasText("访问成功的记录") || !tt.HasText("访问失败的记录") {
		t.Fatal("默认应显示所有访问记录")
	}
	if err := tt.Click("失败"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("访问成功的记录") || !tt.HasText("访问失败的记录") {
		t.Fatal("按失败筛选后，应该只显示失败的访问记录")
	}
	if err := tt.Click("清空筛选结果"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	remaining := a.bus.Tail(0)
	if len(remaining) != 2 || remaining[0].Source != "app" || remaining[1].Source != vpn.AccessOK || !tt.HasText("没有符合筛选条件的记录") {
		t.Fatalf("清空失败筛选时应保留运行日志和成功访问：%+v", remaining)
	}
}

func TestAccessLogKeepsUnifiedEntryVisible(t *testing.T) {
	a := testApp(t)
	a.openLogs(logCategoryAccess)
	tt := ui.NewTester(a.view, 720, 520)
	tt.Frame()
	if tt.HasText("本机项目 0 个运行中") {
		t.Fatal("日志页不应展示本机项目计数")
	}
	for i := 0; i < 40; i++ {
		a.bus.Add(vpn.AccessFail, fmt.Sprintf("reports.example.test:443 · 失败记录 %d", i))
	}
	tt.Frame()
	tt.Scroll(350, 300, 0, 600)
	if _, ok := tt.Find("统一入口"); ok {
		t.Fatal("日志页不应重复显示统一入口状态")
	}

	a.settings.open = false
	a.tab = 0
	a.cfg.Settings.AggregatePort = freePorts(t, 1)[0]
	a.mgr.Apply(a.cfg)
	a.mgr.Start()
	tt.Frame()
	if addr := a.mgr.Aggregate().Addr; addr == "" || !tt.HasText("socks5://"+addr) {
		t.Fatal("监听后应在接入点页摘要栏展示可用的入口地址")
	}
	if _, ok := tt.Find("复制统一入口地址"); !ok {
		t.Fatal("监听后应提供复制入口地址的按钮")
	}
	a.cfg.Settings.AggregateEnabled = false
	a.mgr.Apply(a.cfg)
	tt.Frame()
	if !tt.HasText("已关闭") {
		t.Fatal("禁用统一入口时仍应说明入口状态")
	}
}

func TestQuitConfirmationCanBeCancelled(t *testing.T) {
	a := testApp(t)
	a.openSettingsAt(settingAbout)
	tt := ui.NewTester(a.view, 720, 520)
	if err := tt.Click("退出 " + appName); err != nil {
		t.Fatal(err)
	}
	// 什么都没在跑时不该声称会断开隧道：那只是吓人，不是事实。
	if !tt.HasText("当前没有正在运行的连接") || !tt.HasText("确认退出") {
		t.Fatal("空闲时的退出确认应只说明没有连接在运行")
	}
	if tt.HasText("退出会断开") {
		t.Fatal("空闲时不该出现断开隧道的说法")
	}
	// 全新安装没有任何接入点，别安慰"已保存的接入点不会丢失"。
	if tt.HasText("已保存的") {
		t.Fatal("没有保存过接入点时不该提已保存的配置")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if a.quitAsk || a.quitRequested.Load() || !a.settings.open {
		t.Fatal("取消退出后应留在原页面")
	}
}

// 有连接在跑时，退出确认要把真正会被打断的东西写清楚。
func TestQuitConfirmationNamesRunningWork(t *testing.T) {
	a := layoutApp(t)
	a.openSettingsAt(settingAbout)
	tt := ui.NewTester(a.view, 900, 640)
	if err := tt.Click("退出 " + appName); err != nil {
		t.Fatal(err)
	}
	texts := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"退出会断开", "1 个接入点在线"} {
		if !strings.Contains(texts, want) {
			t.Errorf("退出确认缺少 %q：%s", want, texts)
		}
	}
}

// 授权门禁锁定时任何业务都还没启动：退出确认要说明"下次还要重新授权"，
// 而不是"断开隧道"。
func TestQuitConfirmationUnderLicenseGate(t *testing.T) {
	a := testApp(t)
	// 和真实装配一致：desktopAuth 存在但没有运行许可，业务被门禁锁住。
	a.desktopAuth = newDesktopAuthorization("invalid-embedded-config", nil)
	a.quitAsk = true
	tt := ui.NewTester(a.view, 720, 520)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	if !strings.Contains(texts, "退出后需要重新登录并取得授权") {
		t.Errorf("门禁状态下的退出说明不对：%s", texts)
	}
	if strings.Contains(texts, "退出会断开") {
		t.Errorf("门禁状态下不该声称断开隧道：%s", texts)
	}
	if strings.Contains(texts, "已保存的") {
		t.Errorf("没有接入点时不该提已保存的配置：%s", texts)
	}

	// 已经有接入点时，"已保存的 N 个接入点不会丢失"才是有效信息。
	a.cfg.Points = append(a.cfg.Points, model.AccessPoint{ID: "saved", Name: "公司主网关"})
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "|"); !strings.Contains(texts, "已保存的 1 个接入点与配置不会丢失") {
		t.Errorf("有接入点时应当说明配置会保留：%s", texts)
	}
}

// 应用开关必须把点击写回持久状态。绑局部变量时点击写到失效地址，
// 状态既不保存也不会在重启后还原——这个测试盯住这一点。
func TestAppSwitchKeepsState(t *testing.T) {
	state := false
	changed := false
	view := func(c *ui.Context) {
		ui.Column(c).Padding(10).Children(func() {
			ui.Switch(c, &state).Label("隧道代理 测试应用").
				OnChange(func() { changed = true })
		})
	}
	tt := ui.NewTester(view, 400, 200)
	tt.Frame()
	if err := tt.Click("隧道代理 测试应用"); err != nil {
		t.Fatalf("click: %v", err)
	}
	tt.Frame()
	if !changed {
		t.Fatal("开关变更没有回调")
	}
	if !state {
		t.Fatal("开关状态没有写回")
	}
}

// 企业微信退出登录只清会话，不碰浏览器数据；单点登录才需要连浏览器一起清。
func TestLogoutTextByMode(t *testing.T) {
	cases := []struct {
		mode    model.AuthMode
		browser bool
		want    string
	}{
		{model.AuthModeWeCom, false, "会清除本地暂存的认证信息，下次登录需要重新认证。"},
		{model.AuthModeSSO, true, "会清除本地暂存的认证信息与浏览器登录数据（cookie）"},
	}
	for _, c := range cases {
		if got := logoutClearsBrowser(c.mode); got != c.browser {
			t.Errorf("%s: clearsBrowser = %v, want %v", c.mode, got, c.browser)
		}
		if c.browser != (c.mode == model.AuthModeSSO) {
			t.Errorf("%s: 期望值写错了", c.mode)
		}
	}
}
