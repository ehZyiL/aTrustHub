package desktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ehzyil/connect-hub/internal/license"
)

// licenseStatus 汇总顶栏要显示的许可状态。开发构建（没有内嵌授权配置）返回空。
//
// 这里只给绝对时间，不给倒计时：许可截止点只在续期成功时变化，界面跟着状态
// 变化重绘就够了，不必每秒重画一次窗口。
func (a *app) licenseStatus() (label, kind, hint string) {
	if a.desktopAuth == nil {
		return "", "", ""
	}
	var run *license.DesktopRunView
	if live := a.desktopAuth.live.Load(); live != nil {
		view := live.View()
		run = &view
	}
	return licenseStatusFrom(a.desktopAuth.view.Load(), run)
}

// licenseStatusFrom 是 licenseStatus 的纯函数版本：便于用假数据覆盖各状态。
func licenseStatusFrom(view *desktopAuthView, run *license.DesktopRunView) (label, kind, hint string) {
	if run != nil {
		switch run.State {
		case license.DesktopRunActive:
			if run.Deadline.IsZero() {
				return "许可有效", "ok", "桌面运行许可有效，后台每小时自动续期。"
			}
			left := time.Until(run.Deadline)
			return "许可至 " + run.Deadline.Local().Format("15:04"), "ok",
				"许可有效至 " + run.Deadline.Local().Format("2006-01-02 15:04") +
					"（剩余约 " + describeDuration(left) + "），后台每小时自动续期。"
		case license.DesktopRunDegraded:
			if run.Deadline.IsZero() {
				return "续期失败，暂停新连接", "warn", "续期暂时失败，新连接已暂停；已有连接会在许可到期时关闭。"
			}
			return "续期失败，" + run.Deadline.Local().Format("15:04") + " 断开", "warn",
				"续期暂时失败，新连接已暂停；已有连接会在 " +
					run.Deadline.Local().Format("15:04") + " 断开。恢复网络后会自动重试。"
		case license.DesktopRunRevoking:
			return "正在退出授权", "warn", "正在撤销本机的运行许可。"
		case license.DesktopRunLocked:
			return "许可已失效", "bad", "运行许可已失效，业务已停止；点开授权页重新登录或检查授权。"
		}
	}
	switch {
	case view == nil:
		return "", "", ""
	case view.busy:
		return "授权检查中", "idle", hintOr(view.message, "正在检查此设备的授权。")
	case view.canLogin:
		return "需要登录授权", "bad", hintOr(view.message, "打开设置里的「桌面授权」，在浏览器中登录。")
	default:
		return "许可未生效", "warn", hintOr(view.message, "打开设置里的「桌面授权」查看原因。")
	}
}

// describeDuration 把剩余时间压成一句话，避免在提示里出现 1h23m45.6s 这种精度。
func describeDuration(d time.Duration) string {
	if d < time.Minute {
		return "不足 1 分钟"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分钟", int(d.Minutes()))
	}
	hours := int(d.Hours())
	minutes := int(d.Minutes()) - hours*60
	if minutes == 0 {
		return fmt.Sprintf("%d 小时", hours)
	}
	return fmt.Sprintf("%d 小时 %d 分钟", hours, minutes)
}

// licenseChip 在顶栏显示许可状态；点开进入设置的「桌面授权」分组。
func (a *app) licenseChip(c *ui.Context) {
	label, kind, hint := a.licenseStatus()
	if label == "" {
		return
	}
	t := c.Theme()
	dot := t.TextMuted
	switch kind {
	case "ok":
		dot = t.Success
	case "warn":
		dot = t.Warning
	case "bad":
		dot = t.Danger
	}
	chip := ui.ButtonBase(c).Padding(4, 8).Radius(radiusControl).Background(t.Surface).
		Border(1, t.Border).AlignItems(ui.Center).Gap(6).
		Label(label).Tooltip(hint).Cursor(ui.CursorPointer)
	if chip.Pressed() {
		chip = chip.Background(t.SurfacePressed)
	} else if chip.Hovered() {
		chip = chip.Background(t.SurfaceHover)
	}
	chip.Children(func() {
		ui.Row(c).Size(6, 6).Radius(3).Background(dot)
		ui.Text(c, label).FontSize(fontSizeMeta).TextColor(t.TextMuted)
	})
	if chip.Clicked() {
		a.openSettingsAt(settingGeneral)
	}
}

// hintOr 保证芯片总有可读的说明：状态文案可能是空的（刚启动、刚退出授权）。
func hintOr(message, fallback string) string {
	if strings.TrimSpace(message) == "" {
		return fallback
	}
	return message
}
