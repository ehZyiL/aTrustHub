package desktop

import "github.com/egoist/mygo/ui"

// updateControls 是「关于」页里版本下方的那一块：下载进度、升级按钮、
// 或者旧链路下唯一能做的「打开下载页」。
func (a *app) updateControls(c *ui.Context) {
	info := a.update
	if info == nil {
		return
	}
	t := c.Theme()

	if a.updateBusy.Load() {
		ui.Text(c, a.updateStageText()).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		ui.Progress(c, float64(a.updateProgressPercent())/100)
		return
	}
	// 下载结束后阶段文案还会保留一阵：失败原因和「已下载，请按提示安装」
	// 都要留在界面上，不能一闪而过。
	if stage := a.updateStageText(); stage != "" {
		ui.Text(c, stage).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
	}

	// 旧链路只有发布页：没有可以校验的产物，只能开浏览器。
	if !info.Signed {
		if ui.PrimaryButton(c, "下载 v"+info.Version).FontSize(fontSizeMeta).Clicked() {
			a.openUpdate()
		}
		return
	}

	if info.ForceUpdate || info.Outdated {
		ui.Text(c, "此版本必须升级后才能继续使用。").
			FontSize(fontSizeMeta).TextColor(t.Danger).Wrap()
	}
	// 有新版本时这一块只留「升级」这一个动作：更新说明在 cf-auth 的
	// 历史版本页上看，「关于」页的「历史版本」按钮就是入口。
	ui.Row(c).Gap(8).Wrap().Children(func() {
		// 只有「平台能静默装 + 拿到的是能装的形态」时才承诺自动升级；
		// 否则按钮说的是「下载安装包」，点了不会关应用。
		canAuto := a.canAutoInstall(info)
		label := "升级到 v" + info.Version
		if !canAuto {
			label = "下载 v" + info.Version + " 安装包"
		}
		if ui.PrimaryButton(c, label).FontSize(fontSizeMeta).Clicked() {
			a.startUpdate()
		}
		if canAuto && ui.Button(c, "只下载安装包").FontSize(fontSizeMeta).Clicked() {
			a.downloadOnly()
		}
	})
}
