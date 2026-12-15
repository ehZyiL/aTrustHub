package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 弹窗宽度必须收进窗口：最小 720 的窗口下，640 的宽弹窗还要给 Modal 自己
// 留边距，不能贴到窗口边缘。删掉 dialogWidth 里的收窄分支这条会红。
func TestDialogWidthFitsWindow(t *testing.T) {
	a := &app{}
	if got := a.dialogWidth(dialogWide); got != dialogWide {
		t.Fatalf("没量到窗口宽度时应用原档位，实际 %v", got)
	}
	a.windowW = 720
	if got, want := a.dialogWidth(dialogWide), float32(720)-dialogMargin; got != want {
		t.Fatalf("720 窗口下宽弹窗应为 %v，实际 %v", want, got)
	}
	// 窄档位本来就小于可用宽度，不该被改动。
	if got := a.dialogWidth(dialogNarrow); got != dialogNarrow {
		t.Fatalf("窄弹窗不该被收窄，实际 %v", got)
	}
	// 窗口异常小时用原档位，绝不返回非正宽度。
	a.windowW = 40
	if got := a.dialogWidth(dialogWide); got <= 0 {
		t.Fatalf("宽度必须为正，实际 %v", got)
	}
}

// 图标按钮要有 32×32 热区、用 tooltip 作无障碍名称，Tab 能聚焦，Enter/Space 能触发。
func TestIconButtonIsFocusableAndNamed(t *testing.T) {
	clicks := 0
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Padding(8).Children(func() {
			iconButton(c, copyIcon, "复制地址", func() { clicks++ })
		})
	}, 200, 120)
	tt.Frame()
	r, ok := tt.Find("复制地址")
	if !ok {
		t.Fatal("图标按钮应当以 tooltip 作为无障碍名称")
	}
	if r.W < 31.5 || r.W > 32.5 || r.H < 31.5 || r.H > 32.5 {
		t.Fatalf("图标按钮热区应为 32×32，实际 %+v", r)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.Focused("复制地址") {
		t.Fatal("Tab 应当能聚焦到图标按钮")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if clicks != 1 {
		t.Fatalf("Enter 应触发一次点击，实际 %d", clicks)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if clicks != 2 {
		t.Fatalf("Space 应触发一次点击，实际 %d", clicks)
	}
}

// 分组头整行可聚焦，名称随折叠状态在「折叠/展开 + 分组名」之间切换。
func TestGroupBarIsFocusableAndNamed(t *testing.T) {
	collapsed := false
	toggles := 0
	tt := ui.NewTester(func(c *ui.Context) {
		groupBar(c, collapsed, ui.Transparent, "研发分组", "", "2 项", func() {
			collapsed = !collapsed
			toggles++
		}, nil)
	}, 360, 120)
	tt.Frame()
	if _, ok := tt.Find("折叠 研发分组"); !ok {
		t.Fatal("展开态的分组头应当命名为「折叠 + 名称」")
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.Focused("折叠 研发分组") {
		t.Fatal("Tab 应当能聚焦到分组头")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if toggles != 1 || !collapsed {
		t.Fatalf("Enter 应切换折叠状态，toggles=%d collapsed=%v", toggles, collapsed)
	}
	if _, ok := tt.Find("展开 研发分组"); !ok {
		t.Fatal("折叠后的分组头应当命名为「展开 + 名称」")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if toggles != 2 || collapsed {
		t.Fatalf("Space 应切换折叠状态，toggles=%d collapsed=%v", toggles, collapsed)
	}
}
