package desktop

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
)

// 两条相邻消息都必须留下。原来的单值字段实现会直接覆盖，前一条从来没被
// 显示过。
func TestPushToastKeepsEveryMessage(t *testing.T) {
	a := testApp(t)
	a.clearToasts()
	a.setToast("第一条")
	a.setToast("第二条")
	got := a.takeToastNotices()
	if len(got) != 2 || got[0].message != "第一条" || got[1].message != "第二条" {
		t.Fatalf("提示 = %+v，want 两条都在且保持顺序", got)
	}
}

// 连续相同的消息合并：重试失败每轮文案都一样，不该刷屏。
func TestPushToastMergesRepeats(t *testing.T) {
	a := testApp(t)
	a.clearToasts()
	a.setToast("连接失败")
	a.setToast("连接失败")
	if n := len(a.takeToastNotices()); n != 1 {
		t.Fatalf("重复消息入队 %d 条，want 1", n)
	}
}

// 队列有上限，且丢的是最旧的：错误风暴时不能无限增长。
func TestPushToastKeepsNewest(t *testing.T) {
	a := testApp(t)
	a.clearToasts()
	for i := range maxPendingToasts + 3 {
		a.setToast(fmt.Sprintf("第 %d 条", i))
	}
	got := a.takeToastNotices()
	if len(got) != maxPendingToasts {
		t.Fatalf("队列长度 = %d，want %d", len(got), maxPendingToasts)
	}
	if want := fmt.Sprintf("第 %d 条", maxPendingToasts+2); got[len(got)-1].message != want {
		t.Fatalf("最后一条 = %q，want %q", got[len(got)-1].message, want)
	}
}

// 过期消息被丢弃：窗口藏在托盘时不画帧，攒下的消息在用户重新看到窗口时
// 已经过时，弹出来只会误导。
func TestTakeToastNoticesDropsStale(t *testing.T) {
	a := testApp(t)
	a.clearToasts()
	a.toastMu.Lock()
	a.toasts = []toastNotice{
		{message: "很久以前", at: time.Now().Add(-toastStaleAfter - time.Minute)},
		{message: "刚刚", at: time.Now()},
	}
	a.toastMu.Unlock()
	got := a.takeToastNotices()
	if len(got) != 1 || got[0].message != "刚刚" {
		t.Fatalf("提示 = %+v，want 只留下没过期的那条", got)
	}
}

// 面板内直接写单值字段的路径也要进同一个出口，否则它仍然会被覆盖。
func TestTakeToastNoticesIncludesDirectField(t *testing.T) {
	a := testApp(t)
	a.clearToasts()
	a.toast = "面板内提示"
	got := a.takeToastNotices()
	if len(got) != 1 || got[0].message != "面板内提示" {
		t.Fatalf("提示 = %+v，want 单值字段那条", got)
	}
	if a.toast != "" {
		t.Fatal("取走之后单值字段应当清空")
	}
}

// 长消息多留一会儿：四秒读不完一条带错误原因的提示。
func TestToastTimeoutGrowsWithLength(t *testing.T) {
	short := toastTimeout("失败")
	long := toastTimeout("连接 10.0.0.1:443 失败：dial tcp: i/o timeout（已重试 3 次）")
	if long <= short {
		t.Fatalf("长消息 timeout = %v，应当大于短消息的 %v", long, short)
	}
	if capped := toastTimeout(string(make([]rune, 2000))); capped != toastMaxTimeout {
		t.Fatalf("超长消息 timeout = %v，want 上限 %v", capped, toastMaxTimeout)
	}
}

// setToast 可能来自 TUN 启动、系统代理回写等任意 goroutine，同时主线程在取：
// 两者并发必须干净。这条在 -race 下有证明力。
func TestPushToastIsRaceFree(t *testing.T) {
	a := testApp(t)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			a.setToast(fmt.Sprintf("消息 %d", i))
			_ = a.takeToastNotices()
		})
	}
	wg.Wait()
}

// 缩放档位与文案必须能往返：设置页显示的值、落盘的值、实际生效的倍数是
// 同一个数。
func TestZoomLabelRoundTrip(t *testing.T) {
	for _, percent := range model.ZoomPercents {
		if got := zoomFromLabel(zoomLabel(percent)); got != percent {
			t.Errorf("%d%% 往返成 %d%%", percent, got)
		}
	}
	if got := zoomFromLabel(""); got != model.DefaultZoomPercent {
		t.Errorf("空文案 = %d%%，want 默认 %d%%", got, model.DefaultZoomPercent)
	}
	if got := zoomPercentFactor(0); got != 1 {
		t.Errorf("未设置时倍率 = %v，want 1", got)
	}
	if got := zoomPercentFactor(125); got != 1.25 {
		t.Errorf("125%% 的倍率 = %v，want 1.25", got)
	}
}

// 设置页里改缩放要立刻能看到效果：草稿优先于已保存的值。
func TestZoomPrefFollowsSettingsDraft(t *testing.T) {
	a := testApp(t)
	a.cfg.Settings.ZoomPercent = 100
	if got := a.zoomPref(); got != 1 {
		t.Fatalf("默认倍率 = %v，want 1", got)
	}
	a.settings.open = true
	a.settings.zoom = zoomLabel(125)
	if got := a.zoomPref(); got != 1.25 {
		t.Fatalf("草稿预览倍率 = %v，want 1.25", got)
	}
	a.settings.open = false
	if got := a.zoomPref(); got != 1 {
		t.Fatalf("关掉设置页后倍率 = %v，want 回到已保存的 1", got)
	}
}

// applyZoom 要真的交给框架。这条删掉 SetZoom 那行就会红。
func TestApplyZoomReachesContext(t *testing.T) {
	a := testApp(t)
	a.cfg.Settings.ZoomPercent = 125
	var seen float32
	tt := ui.NewTester(func(c *ui.Context) {
		a.applyZoom(c)
		seen = c.Zoom()
	}, 880, 600)
	tt.Frame()
	if seen != 1.25 {
		t.Fatalf("这一帧的缩放 = %v，want 1.25", seen)
	}
	if a.zoomApplied != 1.25 {
		t.Fatalf("zoomApplied = %v，want 1.25", a.zoomApplied)
	}
}
