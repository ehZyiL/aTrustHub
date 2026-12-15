package desktop

// 视觉回归用的截图生成器：默认跳过，需要时设置 EASYCONNECT_SHOTS=1 运行，
// 会在 build/shots 下把四个页面与四个弹窗渲染成 PNG，方便逐张核对样式。
//
//	EASYCONNECT_SHOTS=1 go test -run TestLayoutShots ./internal/desktop
//
// 注意：默认输出 build/shots 会覆盖仓库里的截图基线。渲染新版截图前先设置
// EASYCONNECT_SHOTS_DIR 指向另一个输出目录（绝对或相对路径均可），避免覆盖基线：
//
//	EASYCONNECT_SHOTS=1 EASYCONNECT_SHOTS_DIR=build/shots-new go test -run TestLayoutShots ./internal/desktop
//
// 与普通单元测试分开：它写文件、只适合人工看，不适合 CI。

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func TestLayoutShots(t *testing.T) {
	if os.Getenv("EASYCONNECT_SHOTS") != "1" {
		t.Skip("设置 EASYCONNECT_SHOTS=1 才渲染截图")
	}
	a := layoutApp(t)
	waitDesktopCatalog(t, a)
	a.bus.Add(vpn.AccessFail, "生产报表数据库 127.0.0.1:3306 本地端口被占用")
	a.bus.Add(vpn.AccessFail, "IntelliJ IDEA 接管失败：出口接入点已失效")

	out := os.Getenv("EASYCONNECT_SHOTS_DIR")
	if out == "" {
		out = filepath.Join(desktopRepoRoot(t), "build", "shots")
	} else if !filepath.IsAbs(out) {
		// 相对路径按仓库根解析：go test 的工作目录是包目录，不能让截图落进 internal/desktop/build。
		out = filepath.Join(desktopRepoRoot(t), out)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	shot := func(name string, tab int, dark bool, w, h int) {
		a.tab = tab
		tt := ui.NewTester(a.view, w, h)
		tt.SetDark(dark)
		tt.Frame()
		f, err := os.Create(filepath.Join(out, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
		t.Logf("wrote %s.png (%dx%d dark=%v)", name, w, h, dark)
	}

	shot("01-points", 0, false, 1120, 780)
	shot("02-resources", 1, false, 1120, 780)
	a.openLogs(logCategoryAccess)
	shot("03-access", 0, false, 1120, 780)
	a.settings.open = false
	shot("04-localapps", 3, false, 1120, 780)
	shot("05-points-narrow", 0, false, 880, 560)
	shot("06-localapps-narrow", 3, false, 880, 560)
	shot("07-points-dark", 0, true, 1120, 780)
	shot("08-localapps-dark", 3, true, 1120, 780)
	shot("09-resources-dark", 1, true, 1120, 780)
	shot("25-points-min", 0, false, 720, 520)
	shot("26-resources-min", 1, false, 720, 520)
	a.openLogs(logCategoryAccess)
	shot("27-access-dark", 0, true, 880, 560)
	a.settings.open = false
	shot("28-localapps-min", 3, false, 720, 520)

	a.openLocalAppEditor(a.cfg.LocalApps[0].ID)
	shot("10-dialog-localapp-editor", 3, false, 1120, 780)
	shot("15-dialog-localapp-editor-min", 3, false, 880, 560)
	a.localEditor.open = false

	a.openSettingsAt(settingGeneral)
	shot("11-settings-general", 0, false, 1120, 780)
	shot("12-settings-general-dark", 0, true, 1120, 780)
	shot("16-settings-general-min", 0, false, 880, 560)
	a.openSettingsAt(settingNetwork)
	shot("18-settings-network", 0, false, 1120, 780)
	a.openSettingsAt(settingLogs)
	shot("19-settings-logs", 0, false, 1120, 780)
	a.openSettingsAt(settingAbout)
	shot("20-settings-about", 0, false, 1120, 780)
	a.quitAsk = true
	shot("31-dialog-quit", 0, false, 720, 520)
	shot("29-dialog-quit-dark", 0, true, 720, 520)
	a.quitAsk = false
	a.settings.open = false

	// 接管胶囊展开的样子：就地切换不进设置页，也留一条进设置的深链接。
	a.captureMenuOpen = true
	shot("21-capture-menu", 0, false, 1120, 780)
	shot("22-capture-menu-dark", 0, true, 1120, 780)
	a.captureMenuOpen = false

	// 三套色系各出一张，加绿色系的深色一张：同一份代码、不同的色板。
	for _, name := range themeNames() {
		a.cfg.Settings.Theme = name
		shot("23-theme-"+name, 0, false, 1120, 780)
	}
	a.cfg.Settings.Theme = themeGreen
	shot("24-theme-green-dark", 0, true, 1120, 780)
	a.cfg.Settings.Theme = themeBlue

	if apps := a.allApps(); len(apps) > 0 {
		a.openAppDetail(apps[0])
		shot("13-dialog-app-detail", 1, false, 1120, 780)
		a.detailOpen = false
	}
	if v, ok := a.mgr.View(a.cfg.Points[0].ID); ok {
		a.openEditor(v)
		shot("14-dialog-point-editor", 0, false, 1120, 780)
		shot("17-dialog-point-editor-min", 0, false, 880, 560)
		a.editor.detailsOpen = true
		shot("33-dialog-point-details", 0, false, 880, 560)
		a.editor.open = false
	}
	a.bus.ClearAccess()
	a.sysProxyOn.Store(false)
	a.mgr.Start()
	a.openLogs(logCategoryAccess)
	shot("30-access-empty", 0, false, 880, 560)
	a.settings.open = false
	a.cfg.Settings.SimpleMode = true
	shot("32-simple-multi", 0, false, 720, 520)
	t.Logf("shots dir: %s", out)
}
