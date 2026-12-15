package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/localapps"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func TestCaptureLogShortcutShowsRecordedFailure(t *testing.T) {
	a := testApp(t)
	const reason = "capture-regression: no online gateway"
	a.captureRefuse(captureAppCapture, reason)
	a.clearToasts()
	a.openTUNLog()
	if !a.settings.open || a.settings.section != settingLogs {
		t.Fatalf("capture log shortcut did not open settings logs; toast=%q", a.lastToast())
	}
	tester := ui.NewTester(a.view, 720, 520)
	if !strings.Contains(strings.Join(tester.Texts(), "|"), reason) {
		t.Fatal("recorded capture failure is absent from the log view")
	}
}

func TestApplicationCaptureControllerFailureReachesCaptureLog(t *testing.T) {
	if !supportsResourceTUN() {
		t.Skip("system application capture is unavailable on this platform")
	}
	a := testApp(t)
	a.local = localapps.NewManager(nil)
	t.Cleanup(func() { _ = a.local.Close() })
	a.setupResourceTUN()
	const failure = "fixture capture preparation failed"
	a.resourceTUN.Configs = func() ([]localapps.CaptureConfig, error) { return nil, errors.New(failure) }
	a.resourceTUN.Start()
	waitLogged(t, a, failure)
	if err := a.resourceTUN.Close(); err != nil {
		t.Fatal(err)
	}
	a.openTUNLog()
	entries := filterLogEntries(a.bus.Tail(0), a.logCategory, a.accessFilter)
	if !strings.Contains(formatLogEntries(entries), failure) {
		t.Fatal("controller failure was not classified as capture")
	}
}

func TestSoftwareCaptureFailureReachesCaptureCategory(t *testing.T) {
	a := testApp(t)
	a.logLocalAppError("IDE", errors.New("capture fixture failed"))
	a.openTUNLog()
	if entries := filterLogEntries(a.bus.Tail(0), a.logCategory, a.accessFilter); len(entries) != 1 {
		t.Fatalf("software capture error missing from capture category: %+v", entries)
	}
}

func TestUnifiedLogCategoriesPaginationAndCopy(t *testing.T) {
	a := testApp(t)
	a.bus = vpn.NewLogBus(600)
	a.appLogf("runtime-only")
	a.tunLogf("capture-only")
	for i := 0; i < 70; i++ {
		a.bus.Add(vpn.AccessFail, fmt.Sprintf("access-failure-%03d", i))
	}
	a.bus.Add(vpn.AccessOK, "access-success")
	a.openLogs(logCategoryAccess)
	tt := ui.NewTester(a.view, 720, 520)
	if tt.HasText("runtime-only") || tt.HasText("capture-only") || !tt.HasText("access-success") {
		t.Fatal("access category mixed runtime records")
	}
	if err := tt.Click("下一页"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("access-failure-000") || tt.HasText("access-success") {
		t.Fatal("older accesses are not reachable on the next page")
	}
	if err := tt.Click("失败"); err != nil {
		t.Fatal(err)
	}
	if a.logPage != 0 || !tt.HasText("access-failure-069") {
		t.Fatal("changing result filter did not reset pagination")
	}
	copy := formatLogEntries(filterLogEntries(a.bus.Tail(0), a.logCategory, a.accessFilter))
	if strings.Count(copy, "\n") != 70 || !strings.Contains(copy, "access-failure-000") || strings.Contains(copy, "access-success") {
		t.Fatalf("copy must contain all matching pages: %q", copy)
	}
	if err := tt.Click("TUN／接管"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("capture-only") || tt.HasText("runtime-only") || tt.HasText("access-failure-069") {
		t.Fatal("capture filter is incorrect")
	}
	if err := tt.Click("清空筛选结果"); err != nil {
		t.Fatal(err)
	}
	if len(a.bus.Tail(0)) != 72 {
		t.Fatal("clearing capture removed other categories")
	}
	if err := tt.Click("运行"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("runtime-only") || tt.HasText("access-success") {
		t.Fatal("runtime category is incorrect")
	}
	if err := tt.Click("全部"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("access-success") {
		t.Fatal("a hidden access-failure filter leaked into all categories")
	}
}

func TestUnifiedLogsKeepRouteDetailsAndNavigation(t *testing.T) {
	a := testApp(t)
	ctx := vpn.WithOriginalDial(context.Background(), func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("fixture unreachable")
	})
	_, _ = a.mgr.DialCaptured(ctx, "tcp", "10.11.12.13:443")
	a.openLogs(logCategoryAccess)
	tt := ui.NewTester(a.view, 720, 520)
	var entry *vpn.LogEntry
	for _, e := range a.bus.Tail(0) {
		if e.Route != nil {
			entry = &e
			break
		}
	}
	if entry == nil {
		t.Fatal("captured connection did not produce route evidence")
	}
	if err := tt.Click("路由详情 " + entry.Line); err != nil {
		t.Fatal(err)
	}
	if !a.routeDetailOpen || a.routeDetail != entry.Route.Detail() {
		t.Fatal("unified logs lost route details")
	}
	if err := tt.Click("关闭详情"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("本机软件"); err != nil {
		t.Fatal(err)
	}
	if a.settings.open || a.tab != 3 {
		t.Fatal("navigation from logs did not return to local applications")
	}
	for _, p := range a.pages() {
		if p.Tab == 2 || p.Label == "访问日志" {
			t.Fatal("old access page remains in top navigation")
		}
	}
}

func TestUnifiedLogsControlsFitMinimumWindow(t *testing.T) {
	a := testApp(t)
	a.bus = vpn.NewLogBus(600)
	for i := 0; i < 80; i++ {
		a.bus.Add(vpn.AccessFail, fmt.Sprintf("%03d %s", i, strings.Repeat("long-resource.test ", 12)))
	}
	a.openLogs(logCategoryAccess)
	tt := ui.NewTester(a.view, 720, 520)
	for _, label := range []string{"日志分类", "筛选访问结果", "复制筛选结果", "清空筛选结果", "上一页", "下一页", "关闭设置", "本机项目 0 个运行中"} {
		r, ok := tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > 720.5 || r.Y+r.H > 520.5 {
			t.Errorf("control %q is inaccessible: found=%v rect=%+v", label, ok, r)
		}
	}
	tt.Scroll(400, 400, 0, 500)
	if err := tt.Click("TUN／接管"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("还没有 TUN／接管记录") {
		t.Fatal("empty capture state must remain discoverable after scrolling")
	}
}

func TestUnifiedLogLongRouteDetailsRemainClosable(t *testing.T) {
	a := testApp(t)
	a.openLogs(logCategoryAccess)
	// The user opens details from the already rendered log page. Its measured
	// window size is needed by the shared dialog height policy.
	tt := ui.NewTester(a.view, 720, 520)
	event := vpn.RouteEvent{Target: "service.test:443", RuleID: strings.Repeat("gateway/resource-rule; ", 100), Reason: "matched resources"}
	a.routeDetail, a.routeDetailOpen = event.Detail(), true
	tt.Frame()
	r, ok := tt.Find("关闭详情")
	if !ok || r.W <= 0 || r.H <= 0 || r.Y < 0 || r.Y+r.H > 520 {
		t.Fatalf("long route detail hides its close button: found=%v rect=%+v", ok, r)
	}
	if err := tt.Click("关闭详情"); err != nil || a.routeDetailOpen {
		t.Fatalf("route details cannot be closed: %v", err)
	}
}
