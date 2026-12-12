package desktop

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// updateControls 是「关于」页里版本下方的那一块：下载进度、升级按钮、
// 或者旧链路下唯一能做的「打开下载页」。
func (a *app) updateControls(c *ui.Context) {
	info := a.update
	if info == nil {
		return
	}
	t := c.Theme()

	if a.updateBusy.Load() {
		ui.Text(c, a.updateStageText()).FontSize(12).TextColor(t.TextMuted).Wrap()
		ui.Progress(c, float64(a.updateProgressPercent())/100)
		return
	}
	// 下载结束后阶段文案还会保留一阵：失败原因和「已下载，请按提示安装」
	// 都要留在界面上，不能一闪而过。
	if stage := a.updateStageText(); stage != "" {
		ui.Text(c, stage).FontSize(12).TextColor(t.TextMuted).Wrap()
	}

	// 旧链路只有发布页：没有可以校验的产物，只能开浏览器。
	if !info.Signed {
		if ui.PrimaryButton(c, "下载 v"+info.Version).FontSize(12).Clicked() {
			a.openUpdate()
		}
		return
	}

	if info.ForceUpdate || info.Outdated {
		ui.Text(c, "此版本必须升级后才能继续使用。").
			FontSize(12).TextColor(t.Danger).Wrap()
	}
	if info.Notes != "" {
		ui.Text(c, info.Notes).FontSize(11).TextColor(t.TextMuted).Wrap()
	}
	ui.Row(c).Gap(8).Wrap().Children(func() {
		// 只有「平台能静默装 + 拿到的是能装的形态」时才承诺自动升级；
		// 否则按钮说的是「下载安装包」，点了不会关应用。
		canAuto := a.canAutoInstall(info)
		label := "升级到 v" + info.Version
		if !canAuto {
			label = "下载 v" + info.Version + " 安装包"
		}
		if ui.PrimaryButton(c, label).FontSize(12).Clicked() {
			a.startUpdate()
		}
		if canAuto && ui.Button(c, "只下载安装包").FontSize(12).Clicked() {
			a.downloadOnly()
		}
		// 版本说明是 Markdown，写在服务端的历史页里；这里只负责跳过去。
		if a.desktopAuth != nil && a.desktopAuth.config.Issuer != "" &&
			ui.Button(c, "更新说明").FontSize(12).Clicked() {
			if err := mygo.Shell.OpenExternal(a.releasesPageFor(info.Version)); err != nil {
				a.toast = "打不开更新说明：" + err.Error()
			}
		}
	})
}
