package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// 状态摘要栏只属于接入点页：连接状态、统一入口和接管方式不在其它页面重复。
func TestPointsSummaryBarOnlyOnPointsPage(t *testing.T) {
	a := layoutApp(t)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	online, connecting, total := a.mgr.Counts()
	status := pointSummaryConnectionText(online, connecting, total)
	for _, want := range []string{status, "统一入口", "接管方式"} {
		if !tt.HasText(want) {
			t.Fatalf("接入点页摘要栏缺少 %q；texts = %v", want, tt.Texts())
		}
	}
	if mode, ok := tt.Find("接管方式"); !ok || mode.X < 700 {
		t.Fatalf("接管方式应靠摘要栏右侧：found=%v rect=%+v", ok, mode)
	}
	for _, tab := range []int{1, 3} {
		a.tab = tab
		tt.Frame()
		if tt.HasText("接管方式") {
			t.Errorf("tab %d 不应显示接入点摘要栏", tab)
		}
	}

	a.settings.open = true
	a.tab = 0
	tt.Frame()
	if tt.HasText("接管方式") {
		t.Error("设置页不应显示接入点摘要栏")
	}
}

// 快捷入口只提供打开网站、代理浏览器与运行中项目等快捷动作，
// 连接管理留在接入点行内。
func TestQuickEntriesHaveNoConnectOrDisconnectActions(t *testing.T) {
	a := layoutApp(t)
	for _, tile := range a.quickTiles() {
		if tile.action.label == "连接" || tile.action.label == "断开" {
			t.Errorf("快捷入口不应包含连接管理动作：%q %q", tile.label, tile.action.label)
		}
	}
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	for _, unwanted := range []string{"常用入口：连接", "常用入口：断开"} {
		if strings.Contains(texts, unwanted) {
			t.Errorf("快捷入口渲染了连接管理动作 %q；texts = %s", unwanted, texts)
		}
	}
	foundProxyAction := false
	for _, tile := range a.quickTiles() {
		if tile.label == a.cfg.Points[0].Name && tile.action.label == "代理浏览器" {
			foundProxyAction = true
		}
	}
	if !foundProxyAction {
		t.Fatal("在线接入点的快捷入口应保留代理浏览器动作")
	}
}

// 失败汇总的数量必须与 recentFailures 统计的最近失败条数一致，点击落到日志。
func TestFailureSummaryMatchesRecentFailuresAndOpensLogs(t *testing.T) {
	a := testApp(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Add(model.AccessPoint{Name: "离线网关", Server: "vpn.example.test", Port: 443, AuthMode: string(model.AuthModePassword)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr.Apply(a.cfg)
	a.bus.Add(vpn.AccessFail, "生产报表数据库 127.0.0.1:3306 本地端口被占用")
	a.bus.Add(vpn.AccessFail, "IntelliJ IDEA 接管失败：出口接入点已失效")
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	fails := a.bus.TailMatching(4, func(e vpn.LogEntry) bool { return e.Source == vpn.AccessFail })
	title := fmt.Sprintf("最近 %d 条访问失败", len(fails))
	if len(fails) != 2 {
		t.Fatalf("测试前提失败：最近失败 = %d", len(fails))
	}
	if _, ok := tt.Find(title); !ok {
		t.Fatalf("顶部缺少失败汇总 %q；texts = %v", title, tt.Texts())
	}
	if err := tt.Click(title); err != nil {
		t.Fatalf("点击失败汇总：%v", err)
	}
	tt.Frame()
	if !a.settings.open || a.settings.section != settingLogs || a.logCategory != logCategoryAccess {
		t.Fatalf("点击失败汇总应进入访问日志：open=%v section=%d category=%d", a.settings.open, a.settings.section, a.logCategory)
	}

	// 超过 4 条时仍按 recentFailures 的窗口计数，不把 N 报成全部历史数量。
	a2 := layoutApp(t)
	for i := 0; i < 6; i++ {
		a2.bus.Add(vpn.AccessFail, fmt.Sprintf("失败记录 %d", i))
	}
	tt2 := ui.NewTester(a2.view, 1120, 780)
	tt2.Frame()
	fails2 := a2.bus.TailMatching(4, func(e vpn.LogEntry) bool { return e.Source == vpn.AccessFail })
	if len(fails2) != 4 || !tt2.HasText(fmt.Sprintf("最近 %d 条访问失败", len(fails2))) {
		t.Fatalf("失败汇总应使用 recentFailures 窗口计数：count=%d texts=%v", len(fails2), tt2.Texts())
	}
}

// 行名是独立的详情入口：点击打开连接详情弹窗，与编辑配置分开。
func TestPointDetailModalShowsViewFieldsAndEditIsSeparate(t *testing.T) {
	a := layoutApp(t)
	id := a.cfg.Points[0].ID
	v, ok := a.mgr.View(id)
	if !ok || v.State != vpn.StateOnline {
		t.Fatalf("测试前提失败：接入点状态 = %v", v.State)
	}
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if err := tt.Click("打开连接详情 " + v.Name); err != nil {
		t.Fatalf("点击行名打开详情：%v", err)
	}
	tt.Frame()
	if !a.pointDetailOpen || a.pointDetailID != id {
		t.Fatalf("连接详情未打开：open=%v id=%q", a.pointDetailOpen, a.pointDetailID)
	}
	if a.editor.open {
		t.Fatal("打开连接详情不应同时打开编辑器")
	}
	for _, want := range []string{"连接详情", "名称", "地址", "状态", "协议", "代理地址", "隧道 IP", "连接"} {
		if !tt.HasText(want) {
			t.Errorf("详情弹窗缺少字段 %q；texts = %v", want, tt.Texts())
		}
	}
	for _, want := range []string{v.Name, addrOf(v), v.State.Label(), protocolLabel(v.Protocol)} {
		if !tt.HasText(want) {
			t.Errorf("详情弹窗未展示 vpn.View 值 %q；texts = %v", want, tt.Texts())
		}
	}
	if proxy := a.pointProxy(v); proxy != "" && !tt.HasText(proxy) {
		t.Errorf("详情弹窗缺少代理地址 %q；texts = %v", proxy, tt.Texts())
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("关闭详情：%v", err)
	}
	tt.Frame()
	if a.pointDetailOpen {
		t.Fatal("关闭后连接详情仍打开")
	}

	if err := tt.Click("更多操作 " + v.Name); err != nil {
		t.Fatalf("打开更多菜单：%v", err)
	}
	if _, ok := tt.Find("编辑配置"); !ok {
		t.Fatal("更多菜单缺少编辑配置")
	}
	if err := tt.Click("编辑配置"); err != nil {
		t.Fatalf("点击编辑配置：%v", err)
	}
	tt.Frame()
	if !a.editor.open || a.editor.editingID != id || a.pointDetailOpen {
		t.Fatalf("编辑入口未独立打开编辑器：open=%v editing=%q detail=%v", a.editor.open, a.editor.editingID, a.pointDetailOpen)
	}
}

// 置顶不再作为行内常驻按钮，而是收进更多菜单；点击菜单项不改写编辑器状态。
func TestPointPinLivesInMoreMenuNotInline(t *testing.T) {
	a := layoutApp(t)
	v, _ := a.mgr.View(a.cfg.Points[1].ID)
	tt := ui.NewTester(func(c *ui.Context) { a.pointCard(c, v) }, 880, 520)
	tt.Frame()
	if _, ok := tt.Find("置顶 " + v.Name); ok {
		t.Fatal("置顶不应作为行内常驻按钮")
	}
	if _, ok := tt.Find("取消置顶 " + v.Name); ok {
		t.Fatal("取消置顶不应作为行内常驻按钮")
	}
	if err := tt.Click("更多操作 " + v.Name); err != nil {
		t.Fatalf("打开更多菜单：%v", err)
	}
	for _, item := range []string{"编辑配置", "置顶", "复制地址"} {
		if _, ok := tt.Find(item); !ok {
			t.Errorf("更多菜单缺少 %q", item)
		}
	}
	// 菜单按内容定宽并从触发按钮左边缘展开，不能为了对齐右边缘而往左甩出去。
	trigger, ok := tt.Find("更多操作 " + v.Name)
	if !ok {
		t.Fatalf("找不到触发按钮“更多操作 %s”", v.Name)
	}
	first, ok := tt.Find("编辑配置")
	if !ok {
		t.Fatal("更多菜单缺少编辑配置")
	}
	if first.X < trigger.X-0.5 {
		t.Errorf("更多菜单应从触发按钮左边缘展开：菜单 x=%.1f，按钮 x=%.1f", first.X, trigger.X)
	}
	if err := tt.Click("置顶"); err != nil {
		t.Fatalf("点击置顶：%v", err)
	}
	tt.Frame()
	if a.editor.open || !a.librarySnapshot().IsPinned(v.ID) {
		t.Fatal("置顶菜单项应只修改置顶状态")
	}
	if err := tt.Click("更多操作 " + v.Name); err != nil {
		t.Fatalf("重新打开更多菜单：%v", err)
	}
	if _, ok := tt.Find("取消置顶"); !ok {
		t.Fatal("置顶后菜单应显示取消置顶")
	}
}

type routeResourceSession struct {
	stubSession
	resources *workeripc.ResourceSnapshot
}

func (s routeResourceSession) Info() vpn.SessionInfo {
	info := s.stubSession.Info()
	info.Resources = s.resources
	return info
}

// DialVPN 让这个会话满足 StrictSession，路由失败时才会带上结构化 Route 日志。
func (s routeResourceSession) DialVPN(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("fixture unreachable")
}

// failureTargetPoint 只认结构化路由证据：Actual/Planned/RuleID 指向接入点 ID 才定位；
// 名称相似或没有证据时不猜测归属。
func TestFailureTargetPointUsesStructuredRoute(t *testing.T) {
	views := []vpn.View{
		{ID: "P1", Name: "公司主网关", State: vpn.StateError},
		{ID: "P2", Name: "办公网线路", State: vpn.StateOnline},
	}
	fail := func(line string, route *vpn.RouteEvent) vpn.LogEntry {
		return vpn.LogEntry{Source: vpn.AccessFail, Line: line, Route: route}
	}
	cases := []struct {
		name  string
		fails []vpn.LogEntry
		want  string
	}{
		{"Actual", []vpn.LogEntry{fail("连接失败", &vpn.RouteEvent{Actual: "P2"})}, "P2"},
		{"Planned", []vpn.LogEntry{fail("连接失败", &vpn.RouteEvent{Planned: "P1"})}, "P1"},
		{"RuleID", []vpn.LogEntry{fail("连接失败", &vpn.RouteEvent{RuleID: "unknown/rule; P1/resource-rule"})}, "P1"},
		{"Planned 与 RuleID 去重后唯一", []vpn.LogEntry{fail("连接失败", &vpn.RouteEvent{Planned: "P1", RuleID: "P1/resource-rule"})}, "P1"},
		{"只看最后一条：最后一条无 Route", []vpn.LogEntry{
			fail("较早的路由失败", &vpn.RouteEvent{Actual: "P2"}),
			fail("本地端口被占用", nil),
		}, ""},
		{"Planned 多个候选歧义", []vpn.LogEntry{fail("连接失败", &vpn.RouteEvent{Planned: "P1,P2"})}, ""},
		{"RuleID 多个候选歧义", []vpn.LogEntry{fail("连接失败", &vpn.RouteEvent{RuleID: "P1/rule; P2/rule"})}, ""},
		{"Actual 优先", []vpn.LogEntry{fail("连接失败", &vpn.RouteEvent{Actual: "P2", Planned: "P1,P2", RuleID: "P1/rule"})}, "P2"},
		{"名称相似无结构化证据", []vpn.LogEntry{fail("公司主网关 连接失败", nil)}, ""},
		{"Route 指向名称而非 ID", []vpn.LogEntry{fail("连接失败", &vpn.RouteEvent{Actual: "公司主网关"})}, ""},
		{"Route 不匹配任何接入点", []vpn.LogEntry{fail("公司主网关 连接失败", &vpn.RouteEvent{Actual: "ghost", Planned: "原网络", RuleID: "未命中受管规则"})}, ""},
	}
	a := &app{}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := a.failureTargetPoint(views, c.fails); got != c.want {
				t.Fatalf("failureTargetPoint = %q，期望 %q", got, c.want)
			}
		})
	}
}

// 带结构化 Route 的失败日志应定位到对应接入点；名称相似但没有证据时进入访问日志。
func TestFailureSummaryLocatesStructuredRouteAndIgnoresNameOnly(t *testing.T) {
	a := testApp(t)
	const id = "route-point"
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Add(model.AccessPoint{
			ID: id, Name: "公司主网关", Server: "vpn.example.test", Port: 443,
			Username: "alice", AuthMode: string(model.AuthModePassword), InPool: true,
			SocksPort: freePorts(t, 1)[0],
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr = vpn.NewManager(
		func(ctx context.Context, p model.AccessPoint, creds vpn.Credentials) (vpn.Session, error) {
			return routeResourceSession{
				stubSession: stubSession{ip: "10.10.1.23"},
				resources: &workeripc.ResourceSnapshot{
					IPRules: []workeripc.IPRule{{Min: "10.20.0.1", Max: "10.20.0.1", PortMin: 443, PortMax: 443, Protocol: "tcp"}},
				},
			}, nil
		},
		a.credentials,
		a.bus,
		a.invalidate,
	)
	t.Cleanup(a.mgr.Close)
	a.mgr.Apply(a.cfg)
	if err := a.store.SetPassword(id, "pw"); err != nil {
		t.Fatal(err)
	}
	a.mgr.Connect(id)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if online, _, _ := a.mgr.Counts(); online >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if online, _, _ := a.mgr.Counts(); online != 1 {
		t.Fatal("测试前提失败：接入点未上线")
	}
	ctx := vpn.WithOriginalDial(context.Background(), func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("fixture unreachable")
	})
	_, _ = a.mgr.DialCaptured(ctx, "tcp", "10.20.0.1:443")
	fails := a.failureEntries()
	if len(fails) == 0 || fails[len(fails)-1].Route == nil {
		t.Fatalf("应产生带 Route 的访问失败日志：%+v", fails)
	}
	if got := a.failureTargetPoint(a.mgr.Views(), fails); got != id {
		t.Fatalf("结构化路由应定位到 %q，实际 %q；route=%+v", id, got, fails[len(fails)-1].Route)
	}
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	title := fmt.Sprintf("最近 %d 条访问失败", len(fails))
	if err := tt.Click(title); err != nil {
		t.Fatalf("点击失败汇总：%v", err)
	}
	tt.Frame()
	if a.settings.open || a.tab != 0 {
		t.Fatalf("结构化定位应留在接入点页，实际 settings=%v tab=%d", a.settings.open, a.tab)
	}

	// 名称相似但日志没有结构化 Route：不能猜接入点，必须进入访问日志。
	a.bus.ClearMatching(func(e vpn.LogEntry) bool { return e.Source == vpn.AccessFail })
	a.bus.Add(vpn.AccessFail, "公司主网关 连接失败")
	tt.Frame()
	if err := tt.Click("最近 1 条访问失败"); err != nil {
		t.Fatalf("点击失败汇总：%v", err)
	}
	tt.Frame()
	if !a.settings.open || a.settings.section != settingLogs || a.logCategory != logCategoryAccess {
		t.Fatalf("无结构化证据时应进入访问日志：open=%v section=%d category=%d", a.settings.open, a.settings.section, a.logCategory)
	}

	// 多条失败时只认最新一条：较早记录带 Route，最新记录是本地端口占用，
	// 摘要原因与点击落点都必须跟随最新记录，不能跳回更早的接入点。
	a.settings.open = false
	a.tab = 0
	a.revealPointID = ""
	a.bus.ClearMatching(func(e vpn.LogEntry) bool { return e.Source == vpn.AccessFail })
	_, _ = a.mgr.DialCaptured(ctx, "tcp", "10.20.0.1:443")
	const localReason = "生产报表数据库 127.0.0.1:3306 本地端口被占用"
	a.bus.Add(vpn.AccessFail, localReason)
	fails = a.failureEntries()
	if len(fails) != 2 || fails[0].Route == nil || fails[1].Route != nil {
		t.Fatalf("测试前提失败：应为较早带 Route、最新无 Route 的两条失败：%+v", fails)
	}
	if got := a.failureTargetPoint(a.mgr.Views(), fails); got != "" {
		t.Fatalf("最新失败无 Route 时不应定位到较早接入点，实际 %q", got)
	}
	tt.Frame()
	if !tt.HasText(localReason) {
		t.Fatalf("摘要应显示最新失败原因 %q；texts = %v", localReason, tt.Texts())
	}
	if err := tt.Click("最近 2 条访问失败"); err != nil {
		t.Fatalf("点击失败汇总：%v", err)
	}
	tt.Frame()
	if !a.settings.open || a.settings.section != settingLogs || a.logCategory != logCategoryAccess {
		t.Fatalf("最新失败无归属时应进入访问日志：open=%v section=%d category=%d", a.settings.open, a.settings.section, a.logCategory)
	}
	if a.revealPointID != "" {
		t.Fatalf("最新失败无归属时不应定位到接入点，实际 reveal=%q", a.revealPointID)
	}
}

// 连接详情弹窗里隧道 IP 与拨号延迟只由 pointFacts 展示一次，meta 行不再重复。
func TestPointDetailModalFactsDoNotDuplicateFields(t *testing.T) {
	a := testApp(t)
	v := vpn.View{
		ID: "detail", Name: "详情网关", Server: "vpn.example.test", Port: 443,
		Protocol: model.ProtocolATrust, State: vpn.StateOnline,
		Username: "alice", ClientIP: "10.20.30.40", Latency: 28 * time.Millisecond,
	}
	a.pointDetailID = v.ID
	a.pointDetailSnapshot = v
	a.pointDetailOpen = true
	tt := ui.NewTester(func(c *ui.Context) { a.pointDetailModal(c) }, 720, 560)
	tt.Frame()
	for _, want := range []string{
		"连接详情", "名称", "地址", "状态", "协议", "代理地址",
		"隧道 IP", "10.20.30.40", "拨号延迟", "28ms",
	} {
		if !tt.HasText(want) {
			t.Errorf("连接详情缺少字段或值 %q；texts = %v", want, tt.Texts())
		}
	}
	counts := make(map[string]int)
	for _, text := range tt.Texts() {
		counts[text]++
	}
	for _, removed := range []string{"隧道地址", "延迟"} {
		if counts[removed] != 0 {
			t.Errorf("meta 行不应再重复展示 %q；count=%d texts=%v", removed, counts[removed], tt.Texts())
		}
	}
	for _, once := range []string{"隧道 IP", "拨号延迟", "代理地址"} {
		if counts[once] != 1 {
			t.Errorf("%q 应恰好出现一次，实际 %d；texts=%v", once, counts[once], tt.Texts())
		}
	}
}

// 已连接行就地展示证据：隧道地址、接入点代理和拨号延迟都来自现有值。
func TestOnlinePointShowsEvidenceRow(t *testing.T) {
	a := layoutApp(t)
	v, ok := a.mgr.View(a.cfg.Points[0].ID)
	if !ok {
		t.Fatal("缺少测试接入点")
	}
	v.Latency = 28 * time.Millisecond
	tt := ui.NewTester(func(c *ui.Context) { a.pointCard(c, v) }, 880, 520)
	tt.Frame()
	for _, want := range []string{"隧道地址", "接入点代理", "拨号延迟"} {
		if !tt.HasText(want) {
			t.Errorf("已连接行缺少证据字段 %q；texts = %v", want, tt.Texts())
		}
	}
	if v.ClientIP != "" && !tt.HasText(v.ClientIP) {
		t.Errorf("证据行缺少隧道地址 %q", v.ClientIP)
	}
	if proxy := a.pointProxy(v); proxy != "" && !tt.HasText(proxy) {
		t.Errorf("证据行缺少接入点代理 %q", proxy)
	}
	if !tt.HasText("28ms") {
		t.Errorf("证据行缺少拨号延迟 28ms；texts = %v", tt.Texts())
	}
}

// pageBar 的 title 传空即不渲染页标题，只保留计数与动作。
func TestPageBarOmitsEmptyTitle(t *testing.T) {
	tt := ui.NewTester(func(c *ui.Context) {
		pageBar(c, "", "3 个", func() {
			ui.Button(c, "管理")
		})
	}, 480, 100)
	tt.Frame()
	if !tt.HasText("3 个") || !tt.HasText("管理") {
		t.Fatalf("去标题后计数与动作应保留；texts = %v", tt.Texts())
	}
	if tt.HasText("接入点") {
		t.Fatalf("title 为空时不应渲染页标题；texts = %v", tt.Texts())
	}
}

// 接入点页不再保留「全部登录」和它左侧的计数。
func TestAccessPointsPageHasNoBatchLoginOrCount(t *testing.T) {
	a := layoutApp(t)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if _, ok := tt.Find("全部接入点重新登录"); ok {
		t.Fatal("接入点页不应保留全部登录入口")
	}
	if _, ok := tt.Find("全部登录"); ok {
		t.Fatal("接入点页不应保留全部登录按钮")
	}
	count := fmt.Sprintf("%d 个", len(a.mgr.Views()))
	for _, text := range tt.Texts() {
		if text == count {
			t.Fatalf("接入点页不应保留独立计数 %q；texts=%v", count, tt.Texts())
		}
	}
}
