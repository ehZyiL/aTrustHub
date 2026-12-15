package desktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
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
	title := fmt.Sprintf("需要处理 %d 项", len(fails))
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
	if len(fails2) != 4 || !tt2.HasText(fmt.Sprintf("需要处理 %d 项", len(fails2))) {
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
	for _, want := range []string{"连接详情", "名称", "地址", "状态", "协议", "延迟", "代理地址", "隧道地址"} {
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
			ui.Button(c, "全部登录")
		})
	}, 480, 100)
	tt.Frame()
	if !tt.HasText("3 个") || !tt.HasText("全部登录") {
		t.Fatalf("去标题后计数与动作应保留；texts = %v", tt.Texts())
	}
	if tt.HasText("接入点") {
		t.Fatalf("title 为空时不应渲染页标题；texts = %v", tt.Texts())
	}
}
