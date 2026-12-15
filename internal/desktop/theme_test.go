package desktop

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/store"
)

// 三套色系 × 深浅两版都要真的不同：强调色、底色、选中底色逐一对上预期。
func TestThemeRegistryCoversThreePalettes(t *testing.T) {
	want := map[string]struct{ light, dark string }{
		themeBlue:   {"#2563eb", "#60a5fa"},
		themeGreen:  {"#2f6b4f", "#c4e7a0"},
		themePurple: {"#725dd4", "#b0a0ef"},
	}
	seen := map[ui.Color]bool{}
	for name, accents := range want {
		light := appTheme(name, false)
		dark := appTheme(name, true)
		if got := light.Accent; got != ui.Hex(accents.light) {
			t.Errorf("%s 浅色强调色 = %v，想要 %s", name, got, accents.light)
		}
		if got := dark.Accent; got != ui.Hex(accents.dark) {
			t.Errorf("%s 深色强调色 = %v，想要 %s", name, got, accents.dark)
		}
		if light.Dark || !dark.Dark {
			t.Errorf("%s 的深浅标记不对：light.Dark=%v dark.Dark=%v", name, light.Dark, dark.Dark)
		}
		// 布局参数与色系无关，三套必须一致。
		if light.Radius != radiusControl || dark.Radius != radiusControl || light.Spacing != 4 || light.FontSize != 13 {
			t.Errorf("%s 的布局参数漂了：radius=%v spacing=%v font=%v",
				name, light.Radius, light.Spacing, light.FontSize)
		}
		for _, t2 := range []*ui.Theme{light, dark} {
			if seen[t2.Background] {
				t.Errorf("%s 的底色与另一套重复：%v", name, t2.Background)
			}
			seen[t2.Background] = true
		}
		if light.Background == dark.Background {
			t.Errorf("%s 的深浅两版底色相同", name)
		}
	}
	// 未知色系退回默认，不 panic。
	if got := appTheme("chartreuse", true); got != appTheme(themeBlue, true) {
		t.Error("未知色系应当退回默认色系")
	}
}

// 默认色系是经典蓝白；配置里的脏值也按默认处理。
func TestSavedThemeDefaultsToBlue(t *testing.T) {
	a := testApp(t)
	for _, raw := range []string{"", "system", "chartreuse"} {
		a.cfg.Settings.Theme = raw
		if got := a.savedTheme(); got != themeBlue {
			t.Errorf("Theme=%q 时 savedTheme = %q，想要 %q", raw, got, themeBlue)
		}
	}
	for _, raw := range []string{themeGreen, themePurple} {
		a.cfg.Settings.Theme = raw
		if got := a.savedTheme(); got != raw {
			t.Errorf("Theme=%q 时 savedTheme = %q", raw, got)
		}
	}
}

// 设置页「通用」里要有三张色系卡，默认选中经典蓝白。
func TestThemeCardsShownInSettings(t *testing.T) {
	a := testApp(t)
	a.openSettings()
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"主题配色", "经典蓝白", "极客森绿", "柔和紫灰", "官方蓝白，沉稳权威"} {
		if !strings.Contains(texts, want) {
			t.Errorf("设置页缺少 %q；texts = %s", want, texts)
		}
	}
	if a.settings.theme != themeBlue {
		t.Errorf("打开设置页应当选中默认色系，实际 %q", a.settings.theme)
	}
}

// 点卡片就地换色：窗口主题立刻变，配置同时落盘，设置页不关。
func TestThemeCardSwitchesLive(t *testing.T) {
	a := testApp(t)
	a.openSettings()
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if err := tt.Click("极客森绿"); err != nil {
		t.Fatalf("点色系卡失败: %v", err)
	}
	tt.Frame()
	if a.settings.theme != themeGreen {
		t.Fatalf("草稿色系 = %q，想要 green", a.settings.theme)
	}
	if got := a.appearanceTheme(false); got != appTheme(themeGreen, false) {
		t.Error("点卡片后应当立刻用绿色系渲染")
	}
	if !a.settings.open {
		t.Error("换色系不该关掉设置页")
	}
	secrets, err := store.NewFileSecrets(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(a.dir, secrets)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Config().Settings.Theme; got != themeGreen {
		t.Errorf("落盘的色系 = %q，想要 green", got)
	}
}

// 色系与外观模式互不干扰：绿色系也能固定在深色下。
func TestThemeCombinesWithAppearance(t *testing.T) {
	a := testApp(t)
	a.cfg.Settings.Theme = themeGreen
	a.cfg.Settings.Appearance = appearanceDark
	if got := a.appearanceTheme(false); got != appTheme(themeGreen, true) {
		t.Error("深色偏好下绿色系应当取深色版")
	}
	a.cfg.Settings.Appearance = appearanceLight
	if got := a.appearanceTheme(true); got != appTheme(themeGreen, false) {
		t.Error("浅色偏好下绿色系应当取浅色版，即使系统是深色")
	}
	a.cfg.Settings.Appearance = appearanceSystem
	if got := a.appearanceTheme(true); got != appTheme(themeGreen, true) {
		t.Error("跟随系统时应当听系统的")
	}
}

// contrastRatio 按 WCAG 相对亮度计算两色的对比度；忽略 alpha（这些角色都是不透明色）。
func contrastRatio(a, b ui.Color) float64 {
	luminance := func(c ui.Color) float64 {
		channel := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
	}
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// 对比度助手自身：黑白约 21:1，同色为 1:1。
func TestContrastRatio(t *testing.T) {
	black := ui.RGB(0, 0, 0)
	white := ui.RGB(255, 255, 255)
	if got := contrastRatio(black, white); math.Abs(got-21) > 0.001 {
		t.Errorf("黑白对比度 = %.4f，想要 21", got)
	}
	if got := contrastRatio(white, black); math.Abs(got-21) > 0.001 {
		t.Errorf("白黑对比度 = %.4f，想要 21", got)
	}
	same := ui.Hex("#725dd4")
	if got := contrastRatio(same, same); math.Abs(got-1) > 1e-9 {
		t.Errorf("同色对比度 = %.6f，想要 1", got)
	}
}

// 六套主题的文本角色对 Surface/Background 均需 ≥ 4.5；控件描边对 Surface ≥ 3.0；
// hairline 是分隔线与面板色，只要求与控件描边不同，不参与 3:1 断言。
func TestThemeContrastAndBorders(t *testing.T) {
	for _, name := range themeNames() {
		for _, dark := range []bool{false, true} {
			th := appTheme(name, dark)
			key := themeKey(name, dark)
			roles := []struct {
				name string
				c    ui.Color
			}{
				{"text", th.Text},
				{"muted", th.TextMuted},
				{"accent", th.Accent},
				{"danger", th.Danger},
				{"warning", th.Warning},
				{"success", th.Success},
			}
			backs := []struct {
				name string
				c    ui.Color
			}{
				{"Surface", th.Surface},
				{"Background", th.Background},
			}
			for _, role := range roles {
				for _, back := range backs {
					if got := contrastRatio(role.c, back.c); got < 4.5 {
						t.Errorf("%s 的 %s 对 %s 对比度 %.3f < 4.5", key, role.name, back.name, got)
					}
				}
			}
			if got := contrastRatio(th.Border, th.Surface); got < 3.0 {
				t.Errorf("%s 的 t.Border 对 Surface 对比度 %.3f < 3.0", key, got)
			}
			h := hairline(th)
			if want := palettes(name, dark).borderHairline; h != want {
				t.Errorf("%s 的 hairline = %v，想要 borderHairline %v", key, h, want)
			}
			if h == th.Border {
				t.Errorf("%s 的 hairline 与 t.Border 相同，分隔线应与控件描边分开", key)
			}
		}
	}
}

// 未知主题的 hairline 回退到自身描边色，不 panic。
func TestHairlineUnknownFallback(t *testing.T) {
	custom := &ui.Theme{Border: ui.Hex("#123456")}
	if got := hairline(custom); got != custom.Border {
		t.Errorf("未知主题 hairline = %v，想要回退到 Border %v", got, custom.Border)
	}
}
