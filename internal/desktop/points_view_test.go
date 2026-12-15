package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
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
