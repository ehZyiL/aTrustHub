package desktop

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const desktopCredentialWarning = "登录凭据尚未保存到系统凭据库。请解锁凭据库，以免重启后需要重新登录。"

// shieldIcon 是授权页的插图：一面盾，表示「先取得许可再运行」。
var shieldIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3.2 19 6v6c0 4.2-2.9 7.2-7 8.8-4.1-1.6-7-4.6-7-8.8V6z"/><path d="m9 12 2.2 2.2L15.5 10"/></svg>`))

func (a *app) desktopAuthPage(c *ui.Context) {
	theme := c.Theme()
	view := *a.desktopAuth.view.Load()
	ui.Column(c).Fill().Padding(24).Gap(12).Background(theme.Background).Children(func() {
		pageBar(c, "桌面授权", "", func() {
			if ui.Button(c, "退出应用").FontSize(12).Clicked() {
				a.askQuit()
			}
		})
		ui.Column(c).Grow(1).MinHeight(0).Center().Children(func() {
			ui.Column(c).Width(520).Padding(28, 32).Gap(14).Center().Radius(18).
				Background(theme.Surface).Border(1, theme.Border).
				Shadow(0, 2, 8, 0, cardShadow(theme)).Children(func() {
				ui.Row(c).Size(56, 56).Radius(18).Center().Background(theme.Accent.Alpha(0.10)).Children(func() {
					ui.Icon(c, shieldIcon).Size(26, 26).TextColor(theme.Accent)
				})
				ui.Text(c, view.message).FontSize(15).Bold().Wrap().MaxWidth(440).Center()
				if view.requestCode != "" {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "设备申请码").FontSize(11).TextColor(theme.TextMuted)
						ui.Text(c, view.requestCode).Font("monospace").FontSize(15).TextColor(theme.Text)
						iconButton(c, copyIcon, "复制设备申请码", func() { a.copyText(view.requestCode) })
					})
				}
				a.desktopAuthActions(c, view)
			})
		})
		a.desktopResetView(c)
		// 数据目录里的 app.log / stderr.log 是这张页面唯一能给的排查手段。
		// 它只在真出错时出现，正常登录与待审批流程不摆这个按钮。
		if view.diagnostic || view.pendingSave {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "打开数据目录看日志").FontSize(11).Clicked() {
					if err := mygo.Shell.OpenPath(a.dir); err != nil {
						a.toast = "无法打开数据目录。"
					}
				}
			})
		}
	})
}

func (a *app) desktopAuthActions(c *ui.Context, view desktopAuthView) {
	ui.Row(c).Gap(8).Wrap().Children(func() {
		if view.canLogin && ui.Button(c, "在浏览器中登录").Clicked() {
			a.desktopAuth.submit(desktopAuthLogin)
		}
		if view.canRetry && ui.Button(c, "检查授权").Clicked() {
			a.desktopAuth.submit(desktopAuthRetry)
		}
		if a.desktopAuth.config.Issuer != "" && ui.Button(c, "管理我的设备").Clicked() {
			if err := mygo.Shell.OpenExternal(a.desktopAuth.config.Issuer + "/desktop-devices.html"); err != nil {
				a.toast = "无法打开授权网站。"
			}
		}
		if view.canTakeover && ui.Button(c, "在这台机器上继续").Clicked() {
			a.desktopAuth.submit(desktopAuthTakeover)
		}
		if view.canResetDevice && ui.Button(c, "重置此设备身份").Clicked() {
			a.desktopResetAsk = true
		}
		if view.canSignOut && ui.Button(c, "退出授权").Clicked() {
			a.desktopAuth.submit(desktopAuthSignOut)
		}
	})
}

// desktopResetView 确认「重置此设备身份」。服务端撤销设备或密钥已属于其他账号时
// 旧密钥不会自己恢复，重置是本机唯一的自助出路：删掉设备密钥后重新登记，服务端
// 会把它当成一台新设备（名额未满时自动批准）。
func (a *app) desktopResetView(c *ui.Context) {
	if !a.desktopResetAsk {
		return
	}
	t := c.Theme()
	open := a.desktopResetAsk
	ui.Modal(c, &open, func() {
		ui.Column(c).Width(dialogNarrow).Gap(10).Children(func() {
			dialogHeader(c, "重置此设备身份？",
				"本机会删除当前的设备密钥并重新提交申请，服务端会把它当成一台新设备。")
			ui.Text(c, "旧的设备记录仍留在服务端：如果它占着名额，请到网页「我的设备」解绑；"+
				"名额未满时会自动批准，否则需要管理员审批。").
				FontSize(11).TextColor(t.TextMuted).Wrap()
			dialogFooter(c, func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "取消").FontSize(11).Clicked() {
					a.desktopResetAsk = false
				}
				if ui.Button(c, "确认重置").FontSize(11).Background(t.Danger).
					TextColor(t.AccentText).Clicked() {
					a.desktopResetAsk = false
					a.desktopAuth.submit(desktopAuthResetDevice)
				}
			})
		})
	})
	if !open {
		a.desktopResetAsk = false
	}
}
