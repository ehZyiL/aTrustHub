package desktop

import (
	"fmt"
	"runtime/debug"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// renderView 是 ui.View 的入口：每帧在主线程上重建整棵树。
//
// 立即模式 UI 的所有面板都在这一帧里串行执行，任何一处 nil 解引用、
// 越界或断言失败都会让主线程 panic。Go 里未 recover 的 panic 会直接
// 结束进程——用户看到的是「点一下程序就没了」，而不是「这一屏坏了」。
//
// 容错必须装在这唯一的汇聚点上：一次 recover 兜住整帧，代价 O(1)。
// panic 后切到降级页，用户可以重试，而不是让窗口消失。
func (a *app) renderView(c *ui.Context) {
	// 每帧重置「正在画降级页」的标记：它是 noteRenderPanic 判断
	// 「这次崩溃来自降级页自身」的唯一依据。
	a.renderFallback = false
	// recover 覆盖整帧，包括降级页。R1 要防的是「任何一次 panic 都不杀
	// 进程」，而降级页恰恰是唯一没有保护网的那条路径——它很简单，但
	// 「很简单」不等于「不会崩」：主题、字体、尺寸计算都可能出问题。
	defer func() {
		if r := recover(); r != nil {
			a.noteRenderPanic(r)
		}
	}()
	// 缩放放在这里而不是 a.view 里：降级页不走 a.view，放在里面会让它
	// 按 100% 画——用户设了 150% 就是为了看得清，偏偏在需要看清的时候失效。
	a.applyZoom(c)
	if msg := a.currentRenderPanic(); msg != "" {
		a.renderFallback = true
		a.renderPanicPage(c, msg)
		return
	}
	a.view(c)
	// 整帧重建成功：清零连续崩溃计数，下一次崩溃重新从 1 计起。
	a.renderPanicCount.Store(0)
}

// noteRenderPanic 记录一次渲染崩溃：栈写进日志，消息留在内存里，
// 下一帧改画降级页。
func (a *app) noteRenderPanic(r any) {
	count := a.renderPanicCount.Add(1)
	msg := fmt.Sprint(r)
	stack := debug.Stack()
	fromFallback := a.renderFallback
	if fromFallback {
		// 降级页自己崩了：换文案让用户知道该重启，而不是继续等界面恢复。
		msg = "降级界面自身渲染失败：" + msg
	}
	// 先置标志再写日志：日志回调会走 invalidate，若标志还没置位，
	// 那次重绘仍会去跑 a.view，等于白崩一次。
	a.renderPanic.Store(&msg)
	if a.bus != nil {
		a.bus.Add("app", fmt.Sprintf("渲染异常（第 %d 次）：%v\n%s", count, msg, stack))
	}
	if fromFallback {
		// 不补帧：「补帧 → 又画降级页 → 又崩」是烧 CPU 的死循环。
		// 停在上一帧，用户下次交互（resize 等）再试一次即可。
		return
	}
	// 这一帧已被放弃，立刻补一帧把降级页画出来。
	a.invalidate()
}

func (a *app) currentRenderPanic() string {
	if p := a.renderPanic.Load(); p != nil {
		return *p
	}
	return ""
}

func (a *app) clearRenderPanic() {
	a.renderPanic.Store(nil)
}

// renderPanicPage 是渲染崩溃后的降级界面：只用最基础的控件，
// 保证它自己不会再崩。后台连接、TUN 与系统代理不受影响，
// 所以文案要讲清楚「网络还在，只是这一屏画不出来」。
//
// 出口按钮都不切换页面：a.view 的其它面板可能正是崩溃源，从降级页
// 跳进设置页会立刻再崩一次，用户只会看到闪回。
func (a *app) renderPanicPage(c *ui.Context, msg string) {
	t := c.Theme()
	count := a.renderPanicCount.Load()
	ui.Column(c).Fill().Padding(16).Gap(12).Center().Background(t.Background).Children(func() {
		ui.Text(c, "界面渲染出错").FontSize(fontSizeTitle).Bold().TextColor(t.Danger)
		ui.Text(c, "这一帧的界面状态不完整，已停止重建，避免反复崩溃。后台连接与网络接管仍在运行。").
			FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap().MaxWidth(520).Center()
		ui.Text(c, msg).Font("monospace").FontSize(fontSizeMeta).TextColor(t.TextMuted).
			Wrap().MaxWidth(520).Center()
		// 连续两次以上说明不是偶发：重试只会闪回，主出口换成日志目录。
		if count >= 2 {
			ui.Text(c, fmt.Sprintf("已连续 %d 次渲染失败。这通常意味着某条配置或某个面板的状态坏了，重试大概率仍会失败；请先看日志定位，必要时重启应用。", count)).
				FontSize(fontSizeMeta).TextColor(t.Warning).Wrap().MaxWidth(520).Center()
		}
		ui.Row(c).Gap(8).Children(func() {
			if count >= 2 {
				if ui.PrimaryButton(c, "打开日志目录").Clicked() {
					a.openLogDir()
				}
				if ui.Button(c, "再次尝试").FontSize(fontSizeMeta).Clicked() {
					a.clearRenderPanic()
					a.invalidate()
				}
				return
			}
			if ui.PrimaryButton(c, "重新渲染").Clicked() {
				a.clearRenderPanic()
				a.invalidate()
			}
			if ui.Button(c, "打开日志目录").FontSize(fontSizeMeta).Clicked() {
				a.openLogDir()
			}
		})
	})
}

// openLogDir 打开数据目录，app.log 与 stderr.log 都在这里。
// 它不改任何 UI 状态，从降级页调用不会重入崩溃。
func (a *app) openLogDir() {
	if a.dir == "" {
		return
	}
	if err := mygo.Shell.OpenPath(a.dir); err != nil {
		a.appLogf("打开数据目录失败：%v", err)
	}
}
