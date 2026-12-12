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
