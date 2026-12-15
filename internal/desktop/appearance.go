package desktop

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/model"
)

// 颜色模式：默认跟随系统，另外两档把窗口外观钉住。持久化在
// Settings.Appearance 里（"system" / "light" / "dark"），设置页打开时
// 用草稿值即时预览，取消就回落成已保存的值。

const (
	appearanceSystem = "system"
	appearanceLight  = "light"
	appearanceDark   = "dark"
)

// appearanceLabels 是设置页下拉的三档，顺序与 Select 选项一致。
func appearanceLabels() []string {
	return []string{"跟随系统", "浅色", "深色"}
}

// appearanceLabel 把配置值翻成下拉里显示的文案。
func appearanceLabel(pref string) string {
	switch pref {
	case appearanceLight:
		return "浅色"
	case appearanceDark:
		return "深色"
	default:
		return "跟随系统"
	}
}

// appearanceFromLabel 把下拉文案翻回配置值；未知文案按跟随系统处理。
func appearanceFromLabel(label string) string {
	switch label {
	case "浅色":
		return appearanceLight
	case "深色":
		return appearanceDark
	default:
		return appearanceSystem
	}
}

// savedAppearance 是配置里存的偏好，空值或异常值都按跟随系统处理。
func (a *app) savedAppearance() string {
	switch a.cfg.Settings.Appearance {
	case appearanceLight:
		return appearanceLight
	case appearanceDark:
		return appearanceDark
	default:
		return appearanceSystem
	}
}

// appearancePref 是这一帧生效的偏好：设置页打开时先按草稿画，便于即时预览。
func (a *app) appearancePref() string {
	if a.settings.open && a.settings.appearance != "" {
		return appearanceFromLabel(a.settings.appearance)
	}
	return a.savedAppearance()
}

// appearanceDark 决定这一帧用深色还是浅色主题：跟随系统时听系统的。
func (a *app) appearanceDark(systemDark bool) bool {
	switch a.appearancePref() {
	case appearanceLight:
		return false
	case appearanceDark:
		return true
	default:
		return systemDark
	}
}

// savedTheme 是配置里存的色系，空值或异常值都按默认（经典蓝白）处理。
func (a *app) savedTheme() string {
	switch a.cfg.Settings.Theme {
	case themeGreen, themePurple:
		return a.cfg.Settings.Theme
	default:
		return themeBlue
	}
}

// themePref 是这一帧生效的色系：设置页打开时先按草稿画，便于即时预览。
func (a *app) themePref() string {
	if a.settings.open {
		switch a.settings.theme {
		case themeGreen, themePurple, themeBlue:
			return a.settings.theme
		}
	}
	return a.savedTheme()
}

// appearanceTheme 按「外观模式 × 色系」挑一份预建好的主题。
func (a *app) appearanceTheme(systemDark bool) *ui.Theme {
	return appTheme(a.themePref(), a.appearanceDark(systemDark))
}

// themeCards 是三张色系预览卡：点哪张当场换色，也算一次设置改动。
func (a *app) themeCards(c *ui.Context) {
	t := c.Theme()
	d := &a.settings
	ui.Text(c, "主题配色").FontSize(fontSizeMeta).TextColor(t.TextMuted)
	ui.Row(c).Gap(8).Wrap().Children(func() {
		for _, name := range themeNames() {
			option := name
			active := d.theme == option
			label := themeLabel(option) + " " + themeBlurb(option)
			card := ui.Column(c).Width(186).Padding(12).Radius(radiusCard).Gap(4).
				Background(t.Surface).Border(1, hairline(t)).
				Focusable().Role(ui.RoleButton).Label(label).Cursor(ui.CursorPointer)
			if card.Pressed() {
				card = card.Background(t.SurfacePressed)
			} else if card.Hovered() {
				card = card.Background(t.SurfaceHover)
			}
			if active {
				card = card.Border(2, t.Accent)
			}
			card.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					// 小圆点用该色系自己的强调色，卡片本身就是预览。
					ui.Row(c).Size(9, 9).Radius(4.5).
						Background(appTheme(option, t.Dark).Accent)
					ui.Text(c, themeLabel(option)).FontSize(fontSizeMeta).Bold()
					ui.Row(c).Grow(1)
					if active {
						ui.Icon(c, checkIcon).Size(16, 16).TextColor(t.Accent)
					}
				})
				ui.Text(c, themeBlurb(option)).FontSize(fontSizeMeta).TextColor(t.TextMuted).Wrap()
			})
			if card.Clicked() {
				d.theme = option
				a.applySettingsIfChanged()
				a.invalidate()
			}
		}
	})
}

// ---- 界面缩放 ----
//
// 各面板的字号使用固定档位（见 style.go），缩放是用户唯一的整体放大手段：
// 高分屏、视力不佳、系统字号调大时都得靠它。持久化在 Settings.ZoomPercent
// 里，设置页打开时先用草稿值预览，改完立刻能看到效果。

// zoomLabels 是设置页下拉的选项，顺序与 model.ZoomPercents 一致。
func zoomLabels() []string {
	labels := make([]string, len(model.ZoomPercents))
	for i, percent := range model.ZoomPercents {
		labels[i] = zoomLabel(percent)
	}
	return labels
}

func zoomLabel(percent int) string {
	return fmt.Sprintf("%d%%", percent)
}

// zoomFromLabel 把下拉文案翻回百分比。配置里的值在加载时已被
// model.Normalize 吸附到档位，所以认不出来的一律回落到默认值。
func zoomFromLabel(label string) int {
	trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(label), "%"))
	percent, err := strconv.Atoi(trimmed)
	if err != nil {
		return model.DefaultZoomPercent
	}
	return model.NearestZoomPercent(percent)
}

// zoomPercentFactor 把配置里的百分比换成 SetZoom 的倍数：0 表示没选过，
// 按 100 算。
func zoomPercentFactor(percent int) float32 {
	if percent <= 0 {
		return 1
	}
	return float32(percent) / 100
}

// zoomPercent 返回配置里生效的百分比：0 表示没选过，按默认值算。
func (a *app) zoomPercent() int {
	if p := a.cfg.Settings.ZoomPercent; p > 0 {
		return p
	}
	return model.DefaultZoomPercent
}

func (a *app) zoomFactor() float32 {
	return zoomPercentFactor(a.zoomPercent())
}

// zoomPref 是这一帧生效的缩放：设置页打开时先按草稿画，改完立刻能看到效果。
func (a *app) zoomPref() float32 {
	if a.settings.open {
		return zoomPercentFactor(zoomFromLabel(a.settings.zoom))
	}
	return a.zoomFactor()
}

// applyZoom 把缩放交给框架，只在变化时调用：每帧重设同一值没有意义，
// 而且会白白触发一次框架侧的状态写入。
func (a *app) applyZoom(c *ui.Context) {
	z := a.zoomPref()
	if z == a.zoomApplied {
		return
	}
	c.SetZoom(z)
	a.zoomApplied = z
}
