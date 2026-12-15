package desktop

import (
	"fmt"
	"strings"
	"testing"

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
