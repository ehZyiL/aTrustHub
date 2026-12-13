package desktop

import "testing"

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
