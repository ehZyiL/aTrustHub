package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 渲染崩溃后必须落到降级页，而不是让整棵树继续画或直接闪退。
func TestRenderPanicShowsFallback(t *testing.T) {
	a := testApp(t)
	msg := "boom: nil map write"
	a.renderPanic.Store(&msg)

	tt := ui.NewTester(a.renderView, 900, 600)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	if !strings.Contains(texts, "界面渲染出错") {
		t.Fatalf("缺少降级页标题: %s", texts)
	}
	if !strings.Contains(texts, msg) {
		t.Fatalf("降级页应显示 panic 原文: %s", texts)
	}
	if !strings.Contains(texts, "重新渲染") {
		t.Fatalf("降级页缺少重试入口: %s", texts)
	}
}

// 点「重新渲染」后标志要清掉，下一帧回到正常界面。
func TestRenderPanicRetryClearsFlag(t *testing.T) {
	a := testApp(t)
	msg := "boom"
	a.renderPanic.Store(&msg)

	tt := ui.NewTester(a.renderView, 900, 600)
	tt.Frame()
	if err := tt.Click("重新渲染"); err != nil {
		t.Fatalf("点击重试失败: %v", err)
	}
	tt.Frame()
	if got := a.currentRenderPanic(); got != "" {
		t.Fatalf("重试后 panic 标志未清: %q", got)
	}
	if strings.Contains(strings.Join(tt.Texts(), "|"), "界面渲染出错") {
		t.Fatal("重试后仍停留在降级页")
	}
}

// 前面两条只塞了标志位，测的是降级页排版；这条触发真实 panic，
// 证明 recover 真的接住了——修复本身成立与否看的是它。
func TestRenderViewRecoversPanic(t *testing.T) {
	a := testApp(t)
	// testApp 没有 desktopAuth（desktopBusinessAllowed 为 true），把 mgr
	// 置空后 launcherBody 会解引用 nil。dir 一并清空，让防火墙同步那条
	// 路径提前返回，避免它在后台 goroutine 里做与用例无关的事。
	//
	// 还原必须注册在 testApp 的 t.Cleanup(a.mgr.Close) 之后：Go 的
	// Cleanup 是后进先出，所以先还原 mgr，再执行 Close。
	oldMgr, oldDir := a.mgr, a.dir
	a.mgr, a.dir = nil, ""
	t.Cleanup(func() { a.mgr, a.dir = oldMgr, oldDir })

	tt := ui.NewTester(a.renderView, 900, 600)
	tt.Frame() // panic 不能冒泡到 tester

	if got := a.currentRenderPanic(); got == "" {
		t.Fatal("a.view 的 panic 没有被 recover 捕获")
	}
	if n := a.renderPanicCount.Load(); n != 1 {
		t.Fatalf("连续崩溃计数 = %d，想要 1", n)
	}

	tt.Frame()
	if texts := strings.Join(tt.Texts(), "|"); !strings.Contains(texts, "界面渲染出错") {
		t.Fatalf("未进入降级页：%s", texts)
	}
}

// 连续两次失败说明不是偶发：主出口要从「重新渲染」换成「打开日志目录」，
// 重试降为次要按钮，因为确定性 panic 下重试只会闪回。
func TestRenderPanicSecondFailureSwitchesPrimary(t *testing.T) {
	a := testApp(t)
	msg := "boom: deterministic"
	a.renderPanic.Store(&msg)
	a.renderPanicCount.Store(2)

	tt := ui.NewTester(a.renderView, 900, 600)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	if strings.Contains(texts, "重新渲染") {
		t.Fatalf("连续两次失败后不该再给「重新渲染」：%s", texts)
	}
	for _, want := range []string{"打开日志目录", "再次尝试", "已连续 2 次渲染失败"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("降级页缺少 %q：%s", want, texts)
		}
	}
	// 降级页不切页面：跳进设置页会重入 a.view，正是崩溃源。
	if strings.Contains(texts, "退出应用") {
		t.Fatalf("降级页不该混进别的页面控件：%s", texts)
	}
}

// 降级页自身崩清时不能再补帧：那是「崩 → 补帧 → 又画降级页 → 又崩」
// 的死循环，会烧 CPU。recover 现在覆盖降级页，这条保证必须有测试盯着。
func TestRenderPanicFromFallbackDoesNotRepaint(t *testing.T) {
	a := testApp(t)
	a.painter()
	_, _, drawsBefore, _, _ := a.redrawCounts()

	a.renderFallback = true
	a.noteRenderPanic("fallback boom")

	if n := a.renderPanicCount.Load(); n != 1 {
		t.Fatalf("连续崩溃计数 = %d，想要 1", n)
	}
	if msg := a.currentRenderPanic(); !strings.Contains(msg, "降级界面自身渲染失败") {
		t.Fatalf("降级页自身崩溃的消息没有区分开：%q", msg)
	}
	if _, _, drawsAfter, _, _ := a.redrawCounts(); drawsAfter != drawsBefore {
		t.Fatalf("降级页自身崩溃后不该补帧：draws %d → %d", drawsBefore, drawsAfter)
	}
}

// 降级页也要遵循用户缩放。用户调大字号就是为了看得清，偏偏在界面已经出
// 问题、最需要看清的时候退回 100% 说不过去。applyZoom 挪回 a.view 内部
// 会让这条红。
func TestRenderFallbackKeepsZoom(t *testing.T) {
	a := testApp(t)
	a.cfg.Settings.ZoomPercent = 150
	msg := "boom: deterministic"
	a.renderPanic.Store(&msg)

	var seen float32
	tt := ui.NewTester(func(c *ui.Context) {
		a.renderView(c)
		seen = c.Zoom()
	}, 900, 600)
	tt.Frame()
	if seen != 1.5 {
		t.Fatalf("降级页这一帧的缩放 = %v，want 1.5", seen)
	}
}
