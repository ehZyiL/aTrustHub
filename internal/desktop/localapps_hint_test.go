package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 空态不能只描述现状：要给出「添加本机项目」这个下一步动作，并且点了能打开编辑器。
func TestLocalAppsEmptyOffersNextStep(t *testing.T) {
	a := testApp(t)
	if len(a.cfg.LocalApps) != 0 {
		t.Fatalf("测试基线应没有本机项目，实际 %d 个", len(a.cfg.LocalApps))
	}
	a.tab = 3
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()

	if _, ok := tt.Find("添加本机项目"); !ok {
		t.Fatalf("本机项目空态缺少下一步动作「添加本机项目」；texts = %v", tt.Texts())
	}
	if err := tt.Click("添加本机项目"); err != nil {
		t.Fatalf("点击「添加本机项目」失败：%v", err)
	}
	if !a.localEditor.open {
		t.Fatal("点击空态动作应当打开本机项目编辑器")
	}
}

// 「本机项目」首次出现处配一句具体解释：说明它是什么、连接后如何被访问或转发。
func TestLocalAppsHintExplainsLocalProject(t *testing.T) {
	hint := localAppsHint()
	for _, want := range []string{"本机项目", "接入点", "启动"} {
		if !strings.Contains(hint, want) {
			t.Fatalf("本机项目提示缺少 %q：%q", want, hint)
		}
	}
	if captureExperimentEnabled() {
		if !strings.Contains(hint, "网络助手") || !strings.Contains(hint, "IPv4 TCP") {
			t.Fatalf("软件接管提示缺少安装/协议说明：%q", hint)
		}
	} else if !strings.Contains(hint, "内网") || !strings.Contains(hint, "127.0.0.1") {
		t.Fatalf("本机项目提示缺少访问/转发说明：%q", hint)
	}

	a := testApp(t)
	a.tab = 3
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if !tt.HasText(hint) {
		t.Fatalf("本机项目页面没有渲染解释文本 %q；texts = %v", hint, tt.Texts())
	}
}

// 设置页里的内部术语要有具体解释：统一入口是什么，应用接管与网关各指什么。
func TestSettingsExplainsInternalTerms(t *testing.T) {
	a := testApp(t)
	a.openSettingsAt(settingGeneral)
	general := ui.NewTester(a.settingsPage, 980, 1200)
	general.Frame()
	if !general.HasText(unifiedEntryHint) {
		t.Fatalf("设置页缺少「统一入口」解释 %q；texts = %v", unifiedEntryHint, general.Texts())
	}

	if !supportsResourceTUN() {
		return
	}
	forceAutoCaptureSupported(t)
	a.openSettingsAt(settingNetwork)
	network := ui.NewTester(a.settingsPage, 1120, 900)
	network.Frame()
	if !network.HasText("在线接入点（网关）") {
		t.Fatalf("设置页没有解释「网关」即在线接入点；texts = %v", network.Texts())
	}

	focused := false
	for i := 0; i < 20; i++ {
		network.Key(0, ui.KeyTab)
		network.Frame()
		if network.Focused("启动 / 登录后自动恢复应用接管") {
			focused = true
			break
		}
	}
	if !focused {
		t.Fatalf("Tab 未能聚焦自动恢复应用接管开关；texts = %v", network.Texts())
	}
	if !network.HasText(appCaptureHint) {
		t.Fatalf("应用接管开关缺少术语 Tooltip %q；texts = %v", appCaptureHint, network.Texts())
	}
	for _, want := range []string{"网段", "域名", "本机软件"} {
		if !strings.Contains(appCaptureHint, want) {
			t.Fatalf("应用接管说明缺少 %q：%q", want, appCaptureHint)
		}
	}
	if strings.Contains(appCaptureHint, "选定软件") {
		t.Fatalf("应用接管说明不应再提「选定软件」：%q", appCaptureHint)
	}
}
