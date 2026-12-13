package desktop

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// maxPendingToasts 是后台提示的队列上限：错误风暴时不会无限增长。
	// 超出后丢最旧的一条——最新的通常最贴近用户刚做的操作。
	maxPendingToasts = 8
	// toastStaleAfter 是积压提示的最长存活时间。窗口藏在托盘时不画帧，
	// 这段时间攒下的消息在用户重新看到窗口时已经过期，弹出来只会误导
	// ——「刚打开就看到一条几十秒前的错误」。
	toastStaleAfter = 20 * time.Second
	// 显示时长按消息长度给：四秒读不完一条带错误原因的提示。
	toastBaseTimeout = 4 * time.Second
	toastPerRune     = 60 * time.Millisecond
	toastMaxTimeout  = 10 * time.Second
)

// toastNotice 是一条待显示的提示。at 用于丢弃过期消息。
type toastNotice struct {
	message string
	at      time.Time
}

// toastTimeout 按消息长度给出显示时长：短消息四秒，长消息每字加 60ms，
// 上限十秒。错误原因往往带一长串英文，四秒不够读。
func toastTimeout(message string) time.Duration {
	d := toastBaseTimeout + time.Duration(len([]rune(message)))*toastPerRune
	if d > toastMaxTimeout {
		return toastMaxTimeout
	}
	return d
}

// pushToast 把一条提示放进队列。任何 goroutine 都可以调用：它只碰
// toastMu 保护的切片，不碰 UI 字段。
func (a *app) pushToast(message string) {
	if message == "" {
		return
	}
	a.toastMu.Lock()
	// 连续重复的消息合并：重试失败每轮文案都一样，不该刷屏。
	if n := len(a.toasts); n > 0 && a.toasts[n-1].message == message {
		a.toastMu.Unlock()
		return
	}
	if len(a.toasts) >= maxPendingToasts {
		copy(a.toasts, a.toasts[1:])
		a.toasts = a.toasts[:len(a.toasts)-1]
	}
	a.toasts = append(a.toasts, toastNotice{message: message, at: time.Now()})
	a.toastMu.Unlock()
	// 用合并入口而不是 requestNow：提示不要求「点完立刻出结果」的即时性，
	// 而错误风暴时每秒可能有几十条不同文案，逐条立即重绘会把帧预算吃光。
	// 与 onLogEvent 走同一个 33ms 合并窗口。
	a.invalidateCoalesced()
}

// takeToastNotices 取走所有待显示的提示，并丢掉过期的。它不碰 UI，
// view 与测试共用同一条路径。
func (a *app) takeToastNotices() []toastNotice {
	var out []toastNotice
	if msg := a.toast; msg != "" {
		a.toast = ""
		out = append(out, toastNotice{message: msg, at: time.Now()})
	}
	a.toastMu.Lock()
	pending := a.toasts
	a.toasts = nil
	a.toastMu.Unlock()
	now := time.Now()
	for _, notice := range pending {
		if now.Sub(notice.at) > toastStaleAfter {
			continue
		}
		out = append(out, notice)
	}
	return out
}

// drainToasts 在主线程把两路提示交给框架的 toast 队列：单值字段（面板内
// 操作直接写，历史写法）与后台队列（setToast）。框架自己排队并按上限
// 显示，所以两条相邻消息不会再互相覆盖。
func (a *app) drainToasts(c *ui.Context) {
	for _, notice := range a.takeToastNotices() {
		a.showToast(c, notice.message, notice.at)
	}
}

// showToast 把一条消息交给框架。ID 带上入队时刻：同一条文案连续出现
// 两次时，第二次应当重新弹出，而不是被框架当成「替换正在显示的那条」。
func (a *app) showToast(c *ui.Context, message string, at time.Time) {
	c.AddToast(ui.Toast{
		ID:      fmt.Sprintf("notice-%d", at.UnixNano()),
		Title:   message,
		Timeout: toastTimeout(message),
	})
}
