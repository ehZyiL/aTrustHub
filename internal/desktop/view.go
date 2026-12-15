package desktop

import (
	"fmt"
	"github.com/egoist/mygo/ui"
)

func (a *app) describeProgress() string {
	online, connecting, total := a.mgr.Counts()
	switch {
	case total == 0:
		return "还没有接入点"
	case connecting > 0:
		return fmt.Sprintf("%d 个在线，%d 个登录中", online, connecting)
	default:
		return fmt.Sprintf("%d / %d 个在线", online, total)
	}
}

// view builds one frame of the window: the header, the aggregate proxy,
// the access points and their log.
// ---- 样式基准 ----
//
// 字号只有 6 档（style.go 常量）：12 元信息/计数/辅助说明，13 正文与关键值，
// 14 分组/小节标题，15 区块与弹窗标题/品牌名，18 强调数字与页面标题，20 页面主标题。
// 圆角四档：8 控件与色块、12 卡片与面板、999 胶囊、圆点用尺寸的一半。
// 边框：t.Border 只给控件描边（按钮、芯片、输入框、可选中控件）；面板、卡片、
// 空态容器与装饰色块用 hairline(t)；面板内部与区块分隔用 divider(c) 发丝线。
// 间距：主尺度 4/8/12/16（图标与文字之间可留 6 作光学微调，2 仅用于极小内边距）；
// 窗口内边距 16，页面块间 12，卡片 12×16，弹窗内容 12。
// 滚动区：ScrollbarInsets(8,6,8,4)（弹窗正文用 6）；滑块 8 DIP、悬停才显示。
// 弹窗：dialogHeader + dialogFooter + 三档宽度（dialogWidth 按窗口收窄），
// 正文高度用 dialogBodyMaxHeight 兜底。

// pageShortcuts 的顺序与分段导航一致，日志从设置进入。
var pageShortcuts = []ui.Key{ui.Key1, ui.Key2, ui.Key3}

func (a *app) view(c *ui.Context) {
	// 主线程上用框架的可见性校正门控标记：藏在托盘时不再重建整树。
	a.syncWindowVisible()
	// 日志回调只能读原子快照，这里在主线程算一次「日志面板是否在画」。
	a.syncLogViewActive()
	// 后台只写 Store；配置的发布点只有这里，主线程读写 a.cfg。
	a.applyPendingConfigReload()
	a.drainCleanup()
	// The firewall rule follows the share's running state; this only acts when
	// that state changed and never prompts for elevation.
	a.syncLanShareFirewallIfNeeded()
	// 原型是暗色启动台，但颜色模式由设置里的偏好决定：
	// 跟随系统时听系统的，浅色 / 深色则把外观固定下来。
	c.SetTheme(a.appearanceTheme(c.Theme().Dark))
	t := c.Theme()
	a.drainToasts(c)
	if !a.desktopBusinessAllowed() {
		a.desktopAuthPage(c)
		a.cleanupRecoveryView(c)
		a.quitView(c)
		return
	}
	root := ui.Column(c).Fill().Padding(16).Gap(12).Background(t.Background)
	a.cleanupRecoveryView(c)
	if b := root.Bounds(); b.H > 0 {
		a.windowH = b.H
		a.windowW = b.W
	}
	root.OnShortcut(ui.Cmd, ui.KeyN, a.openNewEditor)
	root.OnShortcut(ui.Cmd, ui.KeyR, func() { a.mgr.ConnectAll(false) })
	// ⌘1–⌘n 跳到顶栏对应的段；简单模式不注册页面快捷键。
	for i, ref := range a.pages() {
		if i >= len(pageShortcuts) {
			break
		}
		page := ref.Tab
		root.OnShortcut(ui.Cmd, pageShortcuts[i], func() {
			a.goTab(page)
		})
	}
	root.Children(func() {
		if a.desktopAuth != nil && a.desktopAuth.view.Load().pendingSave {
			ui.Text(c, desktopCredentialWarning).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		}
		a.toolbar(c)
		// 操作栏与内容之间一条发丝线。
		divider(c)
		if !a.settings.open {
			a.lanShareStrip(c)
		}
		a.launcherBody(c)
		if !a.simpleMode() && (!a.settings.open || a.logViewsVisible()) {
			a.envStrip(c)
		}
	})
	// Esc 从设置页返回，和关闭弹窗的习惯一致。
	root.OnShortcut(0, ui.KeyEscape, func() {
		if a.settings.open {
			a.settings.open = false
			a.invalidate()
		}
	})
	a.editorView(c)
	a.dnsProbeView(c)
	a.routesView(c)
	if a.routeDetailOpen {
		ui.Modal(c, &a.routeDetailOpen, func() {
			ui.Column(c).Width(a.dialogWidth(dialogWide)).Gap(12).Children(func() {
				dialogHeader(c, "连接路由详情", "这一条请求为什么选了这个出口")
				ui.Scroll(c).MaxHeight(a.dialogBodyMaxHeight()).ScrollbarInsets(6, 2, 6, 0).Children(func() {
					ui.Text(c, a.routeDetail).FontSize(fontSizeBody).Wrap()
				})
				dialogFooter(c, func() {
					ui.Row(c).Grow(1)
					if ui.Button(c, "关闭详情").FontSize(fontSizeMeta).Clicked() {
						a.routeDetailOpen = false
					}
				})
			})
		})
	}
	if a.pointDetailOpen {
		ui.Modal(c, &a.pointDetailOpen, func() { a.pointDetailModal(c) })
	}
	a.deleteView(c)
	a.logoutView(c)
	a.quitView(c)
	a.appDetailView(c)
	a.catalogSourcesDialog(c)
	a.authenticationView(c)
	a.localAppEditorView(c)
	a.localAppDeleteView(c)
	a.libraryDialogs(c)
	a.certificateProbeView(c)
	a.lanShareView(c)
	a.drainLANDiscovery()
	a.relayImportView(c)
	a.relayDiagnoseView(c)
	a.relayPointView(c)
	a.relayHistoryConfirmView(c)
}

// qrCard was removed: WeCom's QR login now uses a WebView popup.

func appTabLabel(n int) string {
	if n > 0 {
		return fmt.Sprintf("内网服务 %d 个", n)
	}
	return "内网服务"
}

// toolbar 是窗口顶部唯一的操作栏：品牌、页面导航、许可、设置与主操作全在一行。
// 接管方式芯片移到了接入点页的状态摘要栏，顶栏不再重复同一个入口。
func (a *app) toolbar(c *ui.Context) {
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		if a.icon != nil {
			ui.Image(c, a.icon).Size(24, 24)
		}
		// 顶栏一行要放品牌、三段导航、许可、设置与主按钮。窗口收到最小
		// 宽度时，让品牌名先缩短，别把右侧按钮挤出可视区。
		ui.Text(c, appName).FontSize(fontSizeTitle).Bold().MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
		ui.Row(c).Grow(1)
		a.pageNav(c)
		a.licenseChip(c)
		iconButton(c, gearIcon, "设置", func() { a.openSettingsAt(a.settings.section) })
		add := ui.PrimaryButton(c, "").Label("添加接入点").FontSize(fontSizeMeta).Gap(6)
		add.Children(func() {
			ui.Icon(c, plusIcon).Size(16, 16).TextColor(c.Theme().AccentText)
			ui.Text(c, "接入点").FontSize(fontSizeMeta).TextColor(c.Theme().AccentText)
		})
		if add.Clicked() {
			a.openNewEditor()
		}
	})
}
