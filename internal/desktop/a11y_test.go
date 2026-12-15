package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// tabUntilFocused 连续按 Tab，直到指定标签（文本或无障碍名称）获得键盘焦点。
func tabUntilFocused(t *testing.T, tt *ui.Tester, label string, max int) {
	t.Helper()
	for i := 0; i < max; i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused(label) {
			return
		}
	}
	t.Fatalf("按 Tab %d 次仍未聚焦 %q；texts = %v", max, label, tt.Texts())
}

// 只用 Tab + Enter/Space 就能切换页面分段，不再依赖指针点击。
func TestPageNavKeyboardSwitchesTab(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()

	tabUntilFocused(t, tt, "内网服务", 12)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.tab != 1 {
		t.Fatalf("Enter 应当切到内网服务页，tab = %d", a.tab)
	}
	if a.settings.open {
		t.Fatal("切页不应打开设置页")
	}

	tabUntilFocused(t, tt, "本机软件", 12)
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if a.tab != 3 {
		t.Fatalf("Space 应当切到本机软件页，tab = %d", a.tab)
	}
}

// 顶栏齿轮是可聚焦按钮，Tab 到它按 Enter 能打开设置页。
func TestToolbarSettingsOpensByKeyboard(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()

	tabUntilFocused(t, tt, "设置", 16)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !a.settings.open {
		t.Fatal("Enter 应当打开设置页")
	}
}

// 简单模式 hero 的编辑入口只包名称区域，键盘能聚焦编辑，动作按钮是它的兄弟控件。
func TestSimpleHeroEditByKeyboardWithoutNestedButton(t *testing.T) {
	a := simpleApp(t)
	v := vpn.View{ID: "P1", Name: "公司主网关", State: vpn.StateOnline, Server: "atrust.corp.example", Port: 443}
	tt := ui.NewTester(func(c *ui.Context) { a.simpleHero(c, v) }, 720, 360)
	tt.Frame()
	for _, label := range []string{"编辑接入点 公司主网关", "代理浏览器 公司主网关", "断开 公司主网关"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("简单模式 hero 缺少控件 %q；texts = %v", label, tt.Texts())
		}
	}
	tabUntilFocused(t, tt, "编辑接入点 公司主网关", 8)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !a.editor.open || a.editor.editingID != "P1" {
		t.Fatalf("Enter 应打开接入点编辑：open=%v id=%q", a.editor.open, a.editor.editingID)
	}
}

// 设置页三张主题卡都在 Tab 顺序里，名称包含主题名与副标题，Enter/Space 可选主题。
func TestThemeCardsKeyboardSelectsTheme(t *testing.T) {
	a := testApp(t)
	a.openSettingsAt(settingGeneral)
	tt := ui.NewTester(func(c *ui.Context) {
		a.themeCards(c)
	}, 720, 360)
	tt.Frame()

	if _, ok := tt.Find(themeLabel(themeBlue) + " " + themeBlurb(themeBlue)); !ok {
		t.Fatal("主题卡的无障碍名称应当包含主题名与副标题")
	}

	tabUntilFocused(t, tt, themeLabel(themeBlue), 4)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.Focused(themeLabel(themeGreen)) {
		t.Fatal("第二次 Tab 应当聚焦到极客森绿主题卡")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.settings.theme != themeGreen || a.cfg.Settings.Theme != themeGreen {
		t.Fatalf("Enter 应选中极客森绿，草稿=%q 配置=%q", a.settings.theme, a.cfg.Settings.Theme)
	}

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.Focused(themeLabel(themePurple)) {
		t.Fatal("第三次 Tab 应当聚焦到柔和紫灰主题卡")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if a.settings.theme != themePurple || a.cfg.Settings.Theme != themePurple {
		t.Fatalf("Space 应选中柔和紫灰，草稿=%q 配置=%q", a.settings.theme, a.cfg.Settings.Theme)
	}
}
