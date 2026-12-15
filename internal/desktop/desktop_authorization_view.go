package desktop

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/license"
)

const desktopCredentialWarning = "登录凭据尚未保存到系统凭据库。请解锁凭据库，以免重启后需要重新登录。"

// shieldIcon 是授权页的插图：一面盾，表示「先取得许可再运行」。
var shieldIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3.2 19 6v6c0 4.2-2.9 7.2-7 8.8-4.1-1.6-7-4.6-7-8.8V6z"/><path d="m9 12 2.2 2.2L15.5 10"/></svg>`))

func desktopOptionalFeatures(view license.DesktopRunView, windows bool) string {
	featureLabel := func(label, scope string) string {
		if desktopRunAllows(view, scope) {
			return label + "已开通"
		}
		return label + "未开通"
	}
	labels := []string{featureLabel("开启分享", "relay.share"), featureLabel("加入分享", "relay.join")}
	if windows {
		labels = append(labels, featureLabel("清理残留", "cleanup.run"))
	}
	return strings.Join(labels, " · ")
}

func (a *app) desktopAuthPage(c *ui.Context) {
	theme := c.Theme()
	view := *a.desktopAuth.view.Load()
	ui.Column(c).Fill().Padding(16).Gap(12).Background(theme.Background).Children(func() {
		pageBar(c, "桌面授权", "", func() {
			if ui.Button(c, "退出应用").FontSize(fontSizeMeta).Clicked() {
				a.askQuit()
			}
		})
		ui.Column(c).Grow(1).MinHeight(0).Center().Children(func() {
			ui.Column(c).Width(520).Padding(16).Gap(12).Center().Radius(radiusCard).
				Background(theme.Surface).Border(1, hairline(theme)).
				Shadow(0, 2, 8, 0, cardShadow(theme)).Children(func() {
				ui.Row(c).Size(56, 56).Radius(radiusControl).Center().Background(theme.Accent.Alpha(0.10)).Children(func() {
					ui.Icon(c, shieldIcon).Size(26, 26).TextColor(theme.Accent)
				})
				ui.Text(c, view.message).FontSize(fontSizeTitle).Bold().Wrap().MaxWidth(440).Center()
				// 登录/检查/接管都要等一次跨区往返，没有动效会让人以为界面卡住。
				if view.busy {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c)
						ui.Text(c, "正在处理，请稍候…").FontSize(fontSizeMeta).TextColor(theme.TextMuted)
					})
				}
				if view.requestCode != "" {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "设备申请码").FontSize(fontSizeMeta).TextColor(theme.TextMuted)
						ui.Text(c, view.requestCode).Font("monospace").FontSize(fontSizeTitle).TextColor(theme.Text)
						iconButton(c, copyIcon, "复制设备申请码", func() { a.copyText(view.requestCode) })
					})
				}
				a.desktopAuthActions(c, view)
				// 授权页是许可失效时唯一能看到的界面。升级入口必须在这里也有一份：
				// 服务端抬高最低构建号后，旧客户端只能停在授权页，若升级只放在
				// 「关于」里，用户就永远走不到那个按钮。清单接口不需要登录。
				a.desktopAuthUpdateControls(c)
			})
		})
		// 清理恢复只放在设置 → 维护里：授权页是登录前的界面，不该摆需要提权的
		// 维护动作。恢复本身仍然不需要许可，只是入口不在这一页。
		a.desktopResetView(c)
	})
}

// desktopAuthUpdateControls 是授权页上的更新入口：与「关于」页共用同一套状态
// 与按钮，不另做一份。
func (a *app) desktopAuthUpdateControls(c *ui.Context) {
	theme := c.Theme()
	ui.Column(c).Gap(8).Width(440).Children(func() {
		a.updateControls(c)
		ui.Row(c).Gap(8).Wrap().Center().Children(func() {
			checkLabel := "检查更新"
			if a.updateChecking.Load() {
				checkLabel = "正在检查…"
			}
			if ui.Button(c, checkLabel).FontSize(fontSizeMeta).Clicked() {
				go a.checkForUpdate(true)
			}
			if a.desktopAuth.config.Issuer != "" && ui.Button(c, "历史版本").FontSize(fontSizeMeta).Clicked() {
				a.openReleases()
			}
		})
		// 只留用户能行动的那半句：授权页把人挡在门外时，「不用先修好授权也能更新」
		// 是他唯一的出路。签名机制是内部实现，用户拿它做不了任何决定。
		ui.Text(c, "检查更新不需要登录。").
			FontSize(fontSizeMeta).TextColor(theme.TextMuted).Wrap()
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
		if view.canSignOut && ui.Button(c, signOutLabel(view)).Clicked() {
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
		ui.Column(c).Width(a.dialogWidth(dialogNarrow)).Gap(12).Children(func() {
			dialogHeader(c, "重置此设备身份？",
				"本机会删除当前的设备密钥并重新提交申请，服务端会把它当成一台新设备。")
			ui.Text(c, "旧设备记录会保留。如果它占着名额，请先在网页「我的设备」解绑。"+
				"新申请按管理员设置审批。").
				FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
			dialogFooter(c, func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "取消").FontSize(fontSizeMeta).Clicked() {
					a.desktopResetAsk = false
				}
				if ui.Button(c, "确认重置").FontSize(fontSizeMeta).Background(t.Danger).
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

// signOutLabel 区分「取消登录」与「退出授权」：登录流程还没结束时点它只是取消。
func signOutLabel(view desktopAuthView) string {
	if view.signingIn {
		return "取消登录"
	}
	return "退出授权"
}
