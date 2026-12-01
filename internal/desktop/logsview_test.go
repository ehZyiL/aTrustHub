package desktop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 只有设置中的日志分区可见时才使用日志刷新频率。
func TestLogEventRoutesByVisibleViews(t *testing.T) {
	cases := []struct {
		name     string
		tab      int
		settings bool
		section  int
		wantLog  bool
	}{
		{"接入点页", 0, false, 0, false},
		{"旧访问页号", 2, false, 0, false},
		{"日志分区", 0, true, settingLogs, true},
		{"关闭设置", 0, false, settingLogs, false},
		{"设置页通用分区", 0, true, settingGeneral, false},
	}
	for _, c := range cases {
		a := &app{}
		a.tab = c.tab
		a.settings.open = c.settings
		a.settings.section = c.section
		if got := a.logViewsVisible(); got != c.wantLog {
			t.Errorf("%s：logViewsVisible = %v，想要 %v", c.name, got, c.wantLog)
		}
	}
}

// 事件源按档排队：日志页排 33ms，其它页面排 1 秒。
// 用注入的假时钟断言「排了哪一档」——只看到点后画了几帧的话，没到点永远都是 0。
func TestLogEventUsesTheRightScheduler(t *testing.T) {
	a := &app{}
	a.painter()
	fast, slow := &fakeSchedule{}, &fakeSchedule{}
	a.redrawFast.schedule = fast.schedule
	a.redrawSlow.schedule = slow.schedule

	// 接入点页：只排慢档。
	a.tab = 0
	a.syncLogViewActive()
	a.onLogEvent()
	if fast.armed() {
		t.Error("非日志页不该排快档")
	}
	if !slow.armed() {
		t.Fatal("非日志页应当排 1 秒档")
	}
	if slow.delay != redrawSlowInterval {
		t.Errorf("慢档间隔 = %v，想要 %v", slow.delay, redrawSlowInterval)
	}
	slow.fire()

	// 访问日志页：只排快档。
	a.settings.open, a.settings.section = true, settingLogs
	a.syncLogViewActive()
	a.onLogEvent()
	if !fast.armed() {
		t.Error("日志页应当排 33ms 档")
	}
	if fast.delay != redrawFastInterval {
		t.Errorf("快档间隔 = %v，想要 %v", fast.delay, redrawFastInterval)
	}
}

// 判定在主线程算成原子快照，回调只读快照：日志 goroutine 不碰 settings / tab。
func TestLogViewSnapshotDrivesCallback(t *testing.T) {
	a := &app{}
	a.painter()
	fast, slow := &fakeSchedule{}, &fakeSchedule{}
	a.redrawFast.schedule = fast.schedule
	a.redrawSlow.schedule = slow.schedule

	a.settings.open, a.settings.section = true, settingLogs
	a.syncLogViewActive()
	if !a.logViewActive.Load() {
		t.Fatal("访问日志页的快照应当为 true")
	}
	a.onLogEvent()
	if !fast.armed() || slow.armed() {
		t.Error("日志页应当只排快档")
	}
	fast.fire()

	a.settings.open = false
	a.syncLogViewActive()
	if a.logViewActive.Load() {
		t.Fatal("离开日志页后快照应当为 false")
	}
	a.onLogEvent()
	if !slow.armed() || fast.armed() {
		t.Error("离开日志页后应当只排慢档")
	}
}

// 日志面板：排版 60 行、文案如实说明、复制按钮还在。
func TestLogPanelRendersLastSixty(t *testing.T) {
	a := testApp(t)
	for i := 0; i < 100; i++ {
		a.bus.Add("app", fmt.Sprintf("marker-%03d", i))
	}
	// 运行日志面板在设置页的「日志」分区里。
	a.openSettingsAt(settingLogs)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"marker-099", "marker-040", "第 1 / 2 页", "复制筛选结果"} {
		if !strings.Contains(texts, want) {
			t.Errorf("日志面板缺少 %q", want)
		}
	}
	for _, unwanted := range []string{"marker-000", "marker-039"} {
		if strings.Contains(texts, unwanted) {
			t.Errorf("第 41 条之前的日志不该被排版：%q 出现了", unwanted)
		}
	}
}
