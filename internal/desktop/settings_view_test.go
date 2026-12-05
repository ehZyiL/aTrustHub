package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 授权模式（受管安装包）下暂时屏蔽更新与项目主页入口：不留点了没反应、
// 或把人带去 GitHub 装错包的按钮；普通构建里它们照旧存在。
//
// 直接渲染 aboutSection：伪装成授权模式会让主视图切到授权页（见
// desktopBusinessAllowed），那测的就不是「关于」页了。
func TestAboutHidesUpdateEntriesInLicenseMode(t *testing.T) {
	a := testApp(t)
	if a.updatesManagedByAdmin() {
		t.Fatal("普通构建不应被当作受管安装包")
	}
	texts := strings.Join(ui.NewTester(a.aboutSection, 900, 700).Texts(), "|")
	for _, want := range []string{"检查更新", "项目主页", "自动检查更新"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("普通构建缺少 %q：%q", want, texts)
		}
	}

	a.desktopAuth = newDesktopAuthorization("invalid-embedded-config", nil)
	if !a.updatesManagedByAdmin() {
		t.Fatal("授权模式应隐藏更新入口")
	}
	managedTexts := strings.Join(ui.NewTester(a.aboutSection, 900, 700).Texts(), "|")
	for _, hidden := range []string{"检查更新", "项目主页", "自动检查更新"} {
		if strings.Contains(managedTexts, hidden) {
			t.Fatalf("授权模式仍然显示 %q：%q", hidden, managedTexts)
		}
	}
	// 使用说明与数据目录不受影响：这两项与分发渠道无关。
	for _, want := range []string{"使用说明", "打开数据目录"} {
		if !strings.Contains(managedTexts, want) {
			t.Fatalf("授权模式缺少 %q：%q", want, managedTexts)
		}
	}
}
