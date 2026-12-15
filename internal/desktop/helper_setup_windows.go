package desktop

import "github.com/egoist/mygo/ui"

type platformCaptureSetup struct{ expanded bool }

func (a *app) captureSetupView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Padding(12).Gap(8).Radius(radiusCard).Border(1, hairline(t)).Background(t.Surface).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Windows 网络助手").Bold().FontSize(fontSizeBody).Grow(1)
			ui.Text(c, "首次使用需授权").FontSize(fontSizeMeta).TextColor(t.Warning)
			label := "展开说明"
			if a.captureUI.expanded {
				label = "收起说明"
			}
			if ui.Button(c, label).Label(label + " Windows 网络助手").FontSize(fontSizeMeta).Clicked() {
				a.captureUI.expanded = !a.captureUI.expanded
				a.invalidate()
			}
		})
		if a.captureUI.expanded {
			ui.Text(c, "Windows 实验版：首次启动接管项目时，请在系统 UAC 窗口授权网络助手。主程序请使用普通权限运行；同一 VPN 下的后续软件共用助手。").FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
		}
	})
}
func (a *app) captureSetupBusy() bool { return false }
func (a *app) closeCaptureSetup()     {}
