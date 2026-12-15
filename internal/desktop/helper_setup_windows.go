package desktop

import "github.com/egoist/mygo/ui"

type platformCaptureSetup struct{ expanded bool }

func (a *app) captureSetupView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Padding(14).Gap(6).Radius(12).Border(1, t.Border).Background(t.Surface).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Windows 网络助手").Bold().FontSize(13).Grow(1)
			ui.Text(c, "需要授权").FontSize(12).TextColor(t.Warning)
			label := "展开说明"
			if a.captureUI.expanded {
				label = "收起说明"
			}
			if ui.Button(c, label).Label(label + " Windows 网络助手").FontSize(12).Clicked() {
				a.captureUI.expanded = !a.captureUI.expanded
				a.invalidate()
			}
		})
		if a.captureUI.expanded {
			ui.Text(c, "Windows 实验版：首次启动接管项目时，请在系统 UAC 窗口授权网络助手。主程序请使用普通权限运行；同一 VPN 下的后续软件共用助手。").FontSize(11).TextColor(t.TextMuted).Wrap()
		}
	})
}
func (a *app) captureSetupBusy() bool { return false }
func (a *app) closeCaptureSetup()     {}
