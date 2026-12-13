package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 授权构建也要能检查更新，但不再把人带去 GitHub：那个仓库以后可能是闭源的，
// 用户从那里装到的包也不一定匹配公司授权。入口换成同域名下的历史版本页。
//
// 直接渲染 aboutSection：伪装成授权模式会让主视图切到授权页（见
// desktopBusinessAllowed），那测的就不是「关于」页了。
func TestAboutUpdateEntriesFollowDistribution(t *testing.T) {
	a := testApp(t)
	if !a.projectPageVisible() {
		t.Fatal("普通构建应当显示项目主页")
	}
	texts := strings.Join(ui.NewTester(a.aboutSection, 900, 700).Texts(), "|")
	for _, want := range []string{"检查更新", "项目主页", "自动检查更新"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("普通构建缺少 %q：%q", want, texts)
		}
	}

	a.desktopAuth = newDesktopAuthorization("invalid-embedded-config", nil)
	if a.projectPageVisible() {
		t.Fatal("授权构建不应再显示 GitHub 项目主页")
	}
	managedTexts := strings.Join(ui.NewTester(a.aboutSection, 900, 700).Texts(), "|")
	// 更新入口保留：现在它查的是 cf-auth 的签名清单，与 GitHub 无关。
	for _, want := range []string{"检查更新", "自动检查更新", "历史版本"} {
		if !strings.Contains(managedTexts, want) {
			t.Fatalf("授权构建缺少 %q：%q", want, managedTexts)
		}
	}
	if strings.Contains(managedTexts, "项目主页") {
		t.Fatalf("授权构建仍显示 GitHub 项目主页：%q", managedTexts)
	}
	// 使用说明与数据目录不受影响：这两项与分发渠道无关。
	for _, want := range []string{"使用说明", "打开数据目录"} {
		if !strings.Contains(managedTexts, want) {
			t.Fatalf("授权构建缺少 %q：%q", want, managedTexts)
		}
	}
}

// TestSettingsTabsKeepSectionIDsAligned 守住「标签下标 ≠ 分区 id」这个坑：
// Linux/macOS 没有「维护」标签，之前的写法会让「备份」点到 Windows 的清理页。
func TestSettingsTabsKeepSectionIDsAligned(t *testing.T) {
	tabs := settingsTabs()
	byID := map[int]string{}
	for _, tab := range tabs {
		byID[tab.id] = tab.label
	}
	if byID[settingBackup] != "备份" {
		t.Fatalf("备份分区的标签不对：%+v", tabs)
	}
	if byID[settingGeneral] != "通用" || byID[settingNetwork] != "网络与接管" ||
		byID[settingLogs] != "日志" || byID[settingAbout] != "关于" {
		t.Fatalf("基础分区标签错了：%+v", tabs)
	}
	if supportsCleanup() {
		if byID[settingMaintenance] != "维护" {
			t.Fatalf("Windows 应有维护分区：%+v", tabs)
		}
	} else {
		if _, ok := byID[settingMaintenance]; ok {
			t.Fatalf("非 Windows 不该出现维护分区：%+v", tabs)
		}
	}
	// 「关于」按惯例收在最后，备份排在它前面（下标与 id 不是恒等关系，
	// 这正是当初 Linux 上「备份」点进清理页的来源）。
	last := tabs[len(tabs)-1]
	if last.id != settingAbout || last.label != "关于" {
		t.Fatalf("「关于」应在最后：%+v", tabs)
	}
	backupIndex := -1
	for i, tab := range tabs {
		if tab.id == settingBackup {
			backupIndex = i
		}
	}
	if backupIndex < 0 || backupIndex >= len(tabs)-1 {
		t.Fatalf("备份应在「关于」之前：%+v", tabs)
	}
}

// TestBackupTabRendersBackupSection 点「备份」必须进备份页，不能串到清理页。
func TestBackupTabRendersBackupSection(t *testing.T) {
	a := testApp(t)
	a.settings.open = true
	a.settings.section = settingBackup
	texts := strings.Join(ui.NewTester(a.settingsPage, 980, 900).Texts(), "|")
	if !strings.Contains(texts, "备份") {
		t.Fatalf("没进备份页：%q", texts)
	}
	if strings.Contains(texts, "深信服") {
		t.Fatalf("备份页串到了清理页：%q", texts)
	}
	if !supportsCleanup() && strings.Contains(texts, "维护") {
		t.Fatalf("非 Windows 不该出现维护标签：%q", texts)
	}
}
