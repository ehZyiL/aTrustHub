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

// captureChipStatus 汇总芯片这一帧要显示的档位与运行时状态。统一走
// captureRuntimeState：切换中的目标档位、关闭过程与清理失败都和设置页/简单
// 模式共用同一份生命周期判断。
func (a *app) captureChipStatus() (mode, text string) {
	rt := a.captureRuntimeState()
	mode = rt.Mode
	if rt.Suffix != "" {
		return mode, mode + " · " + rt.Suffix
	}
	return mode, mode
}

// captureChip 是顶栏的「状态 + 切接管」胶囊与它的下拉。
func (a *app) captureChip(c *ui.Context) {
	t := c.Theme()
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
		dotMark(c, 6, dot)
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
	ui.PopoverBase(c, chip, &a.captureMenuOpen, func(panel ui.Element) {
		panel = menuPanel(c, panel)
		panel.Children(func() {
			for _, label := range a.captureModes() {
				option := label
				menuRow(c, "切换到 "+option, func() {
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
			menuRow(c, "打开"+captureSettingsEntry, func() {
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
