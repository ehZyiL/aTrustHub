package desktop

// lastToast 返回最近一条待显示的提示。测试用它断言「用户会看到什么」：
// 提示现在走两条路——面板内直接写单值字段、后台 goroutine 走 setToast 进
// 队列——断言不该关心是哪一条。
func (a *app) lastToast() string {
	if a.toast != "" {
		return a.toast
	}
	a.toastMu.Lock()
	defer a.toastMu.Unlock()
	if n := len(a.toasts); n > 0 {
		return a.toasts[n-1].message
	}
	return ""
}

// clearToasts 丢弃所有待显示的提示，让用例从干净状态开始。
func (a *app) clearToasts() {
	a.toast = ""
	a.toastMu.Lock()
	a.toasts = nil
	a.toastMu.Unlock()
}
