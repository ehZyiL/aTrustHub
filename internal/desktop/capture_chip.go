package desktop

import "github.com/egoist/mygo/ui"

// 接管方式是高频的运行时动作（查内网、跑 git/docker、临时走公网），
// 所以它不能藏在设置页：顶栏这颗胶囊左边是连通状态，中间是当前方式，
// 右边一个小箭头——点开就地下拉，选一项立刻生效，最后一条才进设置。

// captureChipLabel 给下拉里的一项做当前标记，顺便统一文案。
func captureChipLabel(mode string) string {
	return mode
}

// captureSettingsEntry 是下拉最后一行：真的需要配网段/DNS 时才进设置页。
// 名字跟设置页的分区标题「网络与接管」对齐，免得两个地方叫两个名字。
const captureSettingsEntry = "网络与接管设置"

// captureChipDotColor 只表示连接状态：有在线接入点用成功色，否则用弱化色。
// 接管方式与它无关，免得绿灯替接管状态背书。
func captureChipDotColor(t *ui.Theme, online int) ui.Color {
	if online > 0 {
		return t.Success
	}
	return t.TextMuted
}

// captureChipSuffix 是芯片的生效后缀。传入的 active 是该档位自己的运行时
// 标志，pending 是该档位正在切换，ready 是 captureReady 对前置条件的判断：
// 标志已置但前置不满足时显示「未生效」，而不是把意图说成已经生效。
func captureChipSuffix(mode string, active, pending, ready bool) string {
	if mode == captureOff {
		return ""
	}
	switch {
	case pending:
		return "切换中…"
	case active && ready:
		return "已生效"
	case active:
		return "未生效"
	}
	return ""
}

// captureChipText 是芯片文案：当前档位文案 + 生效后缀；「不使用」不显示后缀。
func captureChipText(mode string, active, pending, ready bool) string {
	if suffix := captureChipSuffix(mode, active, pending, ready); suffix != "" {
		return mode + " · " + suffix
	}
	return mode
}

// captureAppCaptureSuffix 只根据控制器的真实生命周期状态给应用接管档位定后缀。
// resourceTUNActive 包含 Busy/CleanupPending，它表示“占用中”而不是“已成功”：
// 只有 Running 且没有错误才是已生效；Running 同时带错误说明部分资源接管失败；
// 正在启动/停止/清理都算切换中；清理失败或没在运行则是未生效。
func captureAppCaptureSuffix(running, busy, cleanupPending bool, errText string, switching bool) string {
	switch {
	case switching || busy:
		return "切换中…"
	case cleanupPending:
		if errText == "" {
			return "切换中…"
		}
		return "未生效"
	case running:
		if errText != "" {
			return "部分生效"
		}
		return "已生效"
	default:
		return "未生效"
	}
}

// captureChipStatus 汇总芯片这一帧要显示的档位与运行时状态。切换中的目标
// 档位优先于 captureMode() 回读到的旧档位，和设置页里的下拉保持一致。
func (a *app) captureChipStatus() (mode, text string) {
	pendingMode := a.captureSwitchPending()
	mode = a.captureMode()
	if pendingMode != "" {
		mode = pendingMode
	}
	if mode == captureOff {
		return mode, captureChipText(mode, false, false, false)
	}
	if mode == captureAppCapture {
		status := resourceTUNStatus{}
		if a.resourceTUN != nil {
			status = a.resourceTUN.View()
		}
		suffix := captureAppCaptureSuffix(status.Running, status.Busy, status.CleanupPending,
			status.Error, pendingMode == captureAppCapture)
		return mode, mode + " · " + suffix
	}
	active, pending := false, pendingMode == mode
	switch mode {
	case captureSystem:
		active = a.sysProxyOn.Load()
	case captureGlobalTUN:
		active = a.tunOn.Load()
		pending = pending || a.tunPending.Load()
	}
	ready, _ := a.captureReady(mode)
	return mode, captureChipText(mode, active, pending, ready)
}

// captureChip 是顶栏的「状态 + 切接管」胶囊与它的下拉。
func (a *app) captureChip(c *ui.Context) {
	t := c.Theme()
	// 下拉里每一行都用这一个样式：选项和底部入口是同类，入口不是按钮。
	row := func(label string, onClick func(), children func()) {
		item := ui.ButtonBase(c).Padding(4, 8).Radius(radiusControl).Gap(8).AlignItems(ui.Center).Label(label)
		if item.Hovered() {
			item = item.Background(t.SurfaceHover)
		}
		if item.Pressed() {
			item = item.Background(t.SurfacePressed)
		}
		item.Children(children)
		if item.Clicked() {
			onClick()
		}
	}
	online, _, _ := a.mgr.Counts()
	dot := captureChipDotColor(t, online)
	mode, chipText := a.captureChipStatus()
	chip := ui.ButtonBase(c).Padding(4, 8).Radius(radiusControl).Background(t.Surface).
		Border(1, t.Border).AlignItems(ui.Center).Gap(6).
		Tooltip("切换接管方式").
		Label("切换接管方式，当前：" + chipText)
	if chip.Hovered() {
		chip = chip.Background(t.SurfaceHover)
	}
	if chip.Pressed() {
		chip = chip.Background(t.SurfacePressed)
	}
	chip.Children(func() {
		ui.Row(c).Size(6, 6).Radius(3).Background(dot)
		ui.Text(c, chipText).FontSize(fontSizeMeta).TextColor(t.Text)
		ui.Icon(c, chevronDownIcon).Size(16, 16).TextColor(t.TextMuted)
	})
	if chip.Clicked() {
		a.captureMenuOpen = !a.captureMenuOpen
		if a.captureMenuOpen {
			// 下拉里没出现的档位要能查到原因。
			a.logHiddenCaptureModes()
		}
		a.invalidate()
	}
	ui.Popover(c, chip, &a.captureMenuOpen, func() {
		panel := ui.Column(c).Width(200).Padding(4).Gap(4).Radius(radiusCard).
			Background(t.Surface).Border(1, hairline(t)).
			Shadow(0, 8, 24, 0, cardShadow(t))
		panel.Children(func() {
			for _, label := range a.captureModes() {
				option := label
				row("切换到 "+option, func() {
					a.applyCaptureMode(option)
					a.captureMenuOpen = false
					a.invalidate()
				}, func() {
					if option == mode {
						ui.Icon(c, checkIcon).Size(16, 16).TextColor(t.Accent)
					} else {
						ui.Row(c).Width(16)
					}
					ui.Text(c, captureChipLabel(option)).FontSize(fontSizeMeta)
				})
			}
			divider(c)
			row(captureSettingsEntry, func() {
				a.captureMenuOpen = false
				a.openSettingsAt(settingNetwork)
			}, func() {
				// 左边留出与勾选列同宽的空位，文字才能与上面几行对齐。
				ui.Row(c).Width(16)
				ui.Text(c, captureSettingsEntry).FontSize(fontSizeMeta)
			})
		})
	})
}
