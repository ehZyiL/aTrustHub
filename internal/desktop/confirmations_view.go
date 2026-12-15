package desktop

import (
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func (a *app) deleteView(c *ui.Context) {
	if a.deleting == "" {
		return
	}
	t := c.Theme()
	var p *model.AccessPoint
	for i := range a.cfg.Points {
		if a.cfg.Points[i].ID == a.deleting {
			p = &a.cfg.Points[i]
			break
		}
	}
	open := a.deleting != ""
	ui.Modal(c, &open, func() {
		ui.Column(c).Width(a.dialogWidth(dialogNarrow)).Gap(12).Children(func() {
			dialogHeader(c, "删除接入点", "只影响这个接入点，其他配置不变")
			name := "这个接入点"
			if p != nil {
				name = "「" + p.Name + "」"
			}
			ui.Text(c, "删除 "+name+" 会断开它的登录，并删除保存的密码和 TOTP 密钥。").
				FontSize(fontSizeBody).TextColor(t.Text)
			dialogFooter(c, func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "取消").FontSize(fontSizeMeta).Clicked() {
					a.deleting = ""
				}
				if ui.PrimaryButton(c, "确认删除").FontSize(fontSizeMeta).Clicked() {
					a.removePoint(a.deleting)
					a.deleting = ""
				}
			})
		})
	})
	if !open {
		a.deleting = ""
	}
}

// canLogout reports whether "退出登录" is offered for a point: only a login
// that came from an external page leaves a session worth discarding by hand.
// That is the WeCom QR login, single sign-on, and the legacy "auto" mode —
// which, without a stored password, is the WeCom login too. A point that logs
// in with a password has nothing to discard, so it shows no such button.
func (a *app) canLogout(p *model.AccessPoint) bool {
	if p == nil {
		return false
	}
	switch model.AuthMode(p.AuthMode) {
	case model.AuthModeWeCom, model.AuthModeSSO:
		return true
	case model.AuthModeAuto:
		// 老配置的 auto：有密码就走密码，没有密码才落到企业微信。
		_, err := a.store.Password(p.ID)
		return errors.Is(err, store.ErrSecretNotFound)
	}
	return false
}

// askLogout refuses while the global TUN owns the session, then opens the
// confirmation: forgetting the authentication forces a new QR scan.
func (a *app) askLogout(v vpn.View) {
	if a.tunOn.Load() {
		for _, id := range splitIDs(a.tunPoints) {
			if id == v.ID {
				a.toast = "这个接入点正被全局 TUN 使用，先关闭 TUN 再退出登录"
				return
			}
		}
	}
	a.win.Update(func() { a.logoutAsk = v.ID })
}

// logoutView confirms forgetting a point's saved login.
func (a *app) logoutView(c *ui.Context) {
	if a.logoutAsk == "" {
		return
	}
	t := c.Theme()
	name := "这个接入点"
	var point *model.AccessPoint
	for i := range a.cfg.Points {
		if a.cfg.Points[i].ID == a.logoutAsk {
			name = "「" + a.cfg.Points[i].Name + "」"
			point = &a.cfg.Points[i]
		}
	}
	// 只有单点登录的会话存在浏览器里，才需要连浏览器数据一起清掉。
	usesBrowser := point != nil && model.AuthMode(point.AuthMode) == model.AuthModeSSO
	body := "退出 " + name + " 会清除本地暂存的认证信息，下次登录需要重新认证。"
	hint := "如果只是想暂时断开、稍后继续用同一个账号，点「断开」即可，" +
		"那样下次登录会直接复用这次认证，不用重新扫码。"
	if usesBrowser {
		body = "退出 " + name + " 会清除本地暂存的认证信息与浏览器登录数据（cookie），下次登录需要重新认证。"
		hint = "如果只是想暂时断开、稍后继续用同一个账号，点「断开」即可，" +
			"那样下次登录会直接复用这次认证，不会重新打开浏览器认证。"
	}
	open := a.logoutAsk != ""
	ui.Modal(c, &open, func() {
		ui.Column(c).Width(a.dialogWidth(dialogNarrow)).Gap(12).Children(func() {
			dialogHeader(c, "退出登录", body)
			ui.Text(c, hint).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
			dialogFooter(c, func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "取消").FontSize(fontSizeMeta).Clicked() {
					a.logoutAsk = ""
				}
				if ui.Button(c, "确认退出登录").FontSize(fontSizeMeta).Background(t.Danger).
					TextColor(t.AccentText).Clicked() {
					id := a.logoutAsk
					a.logoutAsk = ""
					go func() {
						a.mgr.Logout(id)
						// 企业微信的认证不在浏览器里，清配置目录反而会丢掉
						// 有用的东西；只有单点登录需要连浏览器会话一起清。
						if p := a.cfg.Find(id); p != nil && logoutClearsBrowser(model.AuthMode(p.AuthMode)) {
							a.clearBrowserLoginProfile(id)
						}
					}()
					a.toast = "已退出登录，下次登录需要重新认证"
				}
			})
		})
	})
	if !open {
		a.logoutAsk = ""
	}
}

// quitView asks before closing the app. The confirmation only claims what this
// quit will actually interrupt: with the licence gate locked or nothing running,
// "退出会断开所有隧道" would be describing tunnels that do not exist.
func (a *app) quitView(c *ui.Context) {
	if !a.quitAsk {
		return
	}
	t := c.Theme()
	line, hint := a.quitImpact()
	open := a.quitAsk
	ui.Modal(c, &open, func() {
		ui.Column(c).Width(a.dialogWidth(dialogNarrow)).Gap(12).Children(func() {
			dialogHeader(c, "退出 "+appName+"？", line)
			if hint != "" {
				ui.Text(c, hint).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
			}
			dialogFooter(c, func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "取消").FontSize(fontSizeMeta).Clicked() {
					a.quitAsk = false
				}
				if ui.Button(c, "确认退出").FontSize(fontSizeMeta).Background(t.Danger).
					TextColor(t.AccentText).Clicked() {
					a.quitAsk = false
					a.doQuit()
				}
			})
		})
	})
	if !open {
		a.quitAsk = false
	}
}

// quitImpact 汇总这次退出真正会打断的东西。未授权（门禁锁定）时任何业务都还没
// 启动，正常的空闲状态也不该被描述成"正在断开隧道"。
func (a *app) quitImpact() (string, string) {
	if a.desktopAuth != nil && !a.desktopBusinessAllowed() {
		return "退出后需要重新登录并取得授权才能使用。", a.savedPointsHint()
	}
	online, connecting, _ := a.mgr.Counts()
	agg := a.mgr.Aggregate()
	listening := agg.Running && agg.Addr != ""
	locals := 0
	for _, project := range a.cfg.LocalApps {
		if a.localView(project.ID).Running {
			locals++
		}
	}
	sharing := a.lanShare != nil && a.lanShare.View().Enabled
	tun := a.tunOn.Load()

	var parts []string
	if online > 0 {
		parts = append(parts, fmt.Sprintf("%d 个接入点在线", online))
	}
	if connecting > 0 {
		parts = append(parts, fmt.Sprintf("%d 个正在连接", connecting))
	}
	if tun {
		parts = append(parts, "全局 TUN 接管中")
	}
	if listening {
		parts = append(parts, "统一入口在监听")
	}
	if sharing {
		parts = append(parts, "局域网分享已开启")
	}
	if locals > 0 {
		parts = append(parts, fmt.Sprintf("%d 个本机项目运行中", locals))
	}
	if len(parts) == 0 {
		return "当前没有正在运行的连接。", a.savedPointsHint()
	}
	line := "退出会断开：" + strings.Join(parts, "、") + "。"
	if tun {
		line += "系统 DNS 与代理恢复原状。"
	}
	return line, "正在运行的转发和接管会停止，已打开的软件窗口会保留。"
}

// savedPointsHint 只在真的有东西被保存时才安慰用户。全新安装说"已保存的接入点
// 不会丢失"是在描述不存在的东西。
func (a *app) savedPointsHint() string {
	if saved := len(a.cfg.Points); saved > 0 {
		return fmt.Sprintf("已保存的 %d 个接入点与配置不会丢失。", saved)
	}
	return ""
}

// logoutClearsBrowser reports whether discarding a login must also wipe the
// browser data. Only single sign-on keeps its session in a browser; the WeCom
// login lives in the app's own window and its files are not worth touching.
func logoutClearsBrowser(mode model.AuthMode) bool {
	return mode == model.AuthModeSSO
}
