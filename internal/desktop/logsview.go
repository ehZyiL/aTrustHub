package desktop

// 日志是最便宜也最吵的事件源：跑流量时每建一条连接都会写一行。
// 这里决定「什么时候值得为一条日志重绘」，以及渲染多少行。
const (
	// logRenderLimit bounds layout work per page even during heavy traffic.
	logRenderLimit = 60
)

// logViewsVisible 只由主线程（view）调用，后台日志回调使用原子快照。
func (a *app) logViewsVisible() bool {
	return a.settings.open && a.settings.section == settingLogs
}

// syncLogViewActive 在主线程把判定结果快照进原子量：
// 日志回调跑在 logger 的 goroutine 上，不能直读 settings / tab。
func (a *app) syncLogViewActive() {
	a.logViewActive.Store(a.logViewsVisible())
}

// onLogEvent 是 logbus 的回调。正在看日志就按 30 FPS 合并刷新；
// 其它页面降到 1 秒一次——首屏的「最近的失败」最多慢一秒，不会停更。
func (a *app) onLogEvent() {
	if a.logViewActive.Load() {
		a.invalidateCoalesced()
		return
	}
	a.invalidateLogSlow()
}
