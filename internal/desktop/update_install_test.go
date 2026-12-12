package desktop

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 服务端只把 exe/dmg/tar.gz 放进清单，但客户端要自己再卡一道：
// 把 zip 当 NSIS 安装包执行只会留下一堆半成品文件。
func TestAutoInstallDecisionFollowsFormat(t *testing.T) {
	cases := []struct {
		platformSupports bool
		goos, format     string
		want             bool
	}{
		{true, "windows", "exe", true},
		{true, "windows", "zip", false},
		{true, "windows", "tar.gz", false},
		{true, "darwin", "dmg", true},
		{true, "darwin", "tar.gz", false},
		{true, "linux", "tar.gz", true},
		{true, "linux", "zip", false},
		// 平台本身不支持静默安装时，任何形态都不能自动装。
		{false, "windows", "exe", false},
		{false, "linux", "tar.gz", false},
	}
	for _, c := range cases {
		if got := autoInstallDecision(c.platformSupports, c.goos, c.format); got != c.want {
			t.Errorf("autoInstallDecision(%v,%q,%q)=%v want %v", c.platformSupports, c.goos, c.format, got, c.want)
		}
	}
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func downloadServer(t *testing.T, body []byte, wrap func([]byte) []byte) (*httptest.Server, *updateInfo) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := body
		if wrap != nil {
			payload = wrap(body)
		}
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)
	return server, &updateInfo{
		Version:  "9.9.9",
		Signed:   true,
		URL:      server.URL + "/artifact",
		SHA256:   digestOf(body),
		Size:     int64(len(body)),
		FileName: "connect-hub-setup-windows-amd64.exe",
		Format:   "exe",
	}
}

func TestDownloadArtifactVerifiesDigest(t *testing.T) {
	body := []byte("installer-bytes")
	server, info := downloadServer(t, body, nil)
	info.URL = server.URL + "/artifact"
	a := testApp(t)

	path, err := a.downloadArtifact(context.Background(), info)
	if err != nil {
		t.Fatalf("下载失败：%v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Fatalf("内容不一致：%q", got)
	}
	if filepath.Base(path) != info.FileName {
		t.Fatalf("文件名 = %q", filepath.Base(path))
	}
}

// 摘要不对的包必须删掉：留着一个坏文件，下一次「打开安装包」会把它当真的用。
func TestDownloadArtifactRejectsWrongDigestAndRemovesFile(t *testing.T) {
	body := []byte("installer-bytes")
	server, info := downloadServer(t, body, nil)
	info.URL = server.URL + "/artifact"
	info.SHA256 = strings.Repeat("a", 64)
	a := testApp(t)

	before := updateTempDirs(t)
	if _, err := a.downloadArtifact(context.Background(), info); err == nil {
		t.Fatal("摘要不匹配应当失败")
	} else if !strings.Contains(err.Error(), "摘要") {
		t.Fatalf("错误信息应说明摘要问题：%v", err)
	}
	for dir := range updateTempDirs(t) {
		if !before[dir] {
			t.Errorf("未通过校验的安装包留下了目录：%s", dir)
		}
	}
}

func updateTempDirs(t *testing.T) map[string]bool {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(os.TempDir(), "connect-hub-update-*"))
	if err != nil {
		t.Fatal(err)
	}
	set := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		set[dir] = true
	}
	return set
}

// 下载被截断（实际字节数少于清单声明）时同样不能拿去安装。
func TestDownloadArtifactRejectsTruncatedBody(t *testing.T) {
	body := []byte("installer-bytes")
	server, info := downloadServer(t, body, func(b []byte) []byte { return b[:len(b)-3] })
	info.URL = server.URL + "/artifact"
	info.Size = int64(len(body))
	a := testApp(t)

	if _, err := a.downloadArtifact(context.Background(), info); err == nil {
		t.Fatal("长度不符应当失败")
	}
}

func TestDownloadArtifactRejectsUnsafeName(t *testing.T) {
	server, info := downloadServer(t, []byte("x"), nil)
	info.URL = server.URL + "/artifact"
	info.FileName = "../escape.exe"
	a := testApp(t)
	if _, err := a.downloadArtifact(context.Background(), info); err == nil {
		t.Fatal("带路径分隔符的文件名应当被拒")
	}
}

// 自动安装起不来时必须回退到手动路径，并且不能退出应用：用户还没拿到能装的东西。
func TestPerformUpdateFallsBackToManualWhenInstallFails(t *testing.T) {
	body := []byte("installer-bytes")
	server, info := downloadServer(t, body, nil)
	info.URL = server.URL + "/artifact"

	a := testApp(t)
	a.autoInstallFn = func(*updateInfo) bool { return true }
	installed := 0
	a.applyUpdateFn = func(string, *updateInfo) error { installed++; return errUpdateManualOnly }
	var manualPath string
	a.manualInstallFn = func(path string, got *updateInfo) string {
		manualPath = path
		if got != info {
			t.Errorf("手动安装拿到的不是同一份清单")
		}
		return "已下载，请手动安装"
	}

	a.performUpdate(context.Background(), info, true)

	if installed != 1 {
		t.Fatalf("应当尝试过一次自动安装，实际 %d 次", installed)
	}
	if manualPath == "" {
		t.Fatal("自动安装失败后没有回退到手动路径")
	}
	if a.quitRequested.Load() {
		t.Fatal("自动安装失败时不应退出应用")
	}
	if _, err := os.Stat(manualPath); err != nil {
		t.Fatalf("回退路径应当保留已校验的安装包：%v", err)
	}
}

// 用户点「只下载安装包」时不该尝试自动安装。
func TestPerformUpdateManualOnlySkipsInstaller(t *testing.T) {
	body := []byte("installer-bytes")
	server, info := downloadServer(t, body, nil)
	info.URL = server.URL + "/artifact"

	a := testApp(t)
	a.autoInstallFn = func(*updateInfo) bool { return true }
	called := false
	a.applyUpdateFn = func(string, *updateInfo) error { called = true; return nil }
	a.manualInstallFn = func(string, *updateInfo) string { return "ok" }

	a.performUpdate(context.Background(), info, false)

	if called {
		t.Fatal("只下载时不应启动安装程序")
	}
	if a.quitRequested.Load() {
		t.Fatal("只下载时不应退出应用")
	}
}

func TestUpdateAttemptFailureText(t *testing.T) {
	cases := map[string]string{
		"wait-timeout":      "退出超时",
		"installer-timeout": "超时未结束",
		"installer-exit":    "退出码 1",
		"script-error":      "权限不足",
	}
	for stage, want := range cases {
		code := 1
		text := updateAttemptFailureText(&updateAttemptResult{
			Stage: stage, Version: "0.4.0", Message: "权限不足", ExitCode: &code,
		})
		if !strings.Contains(text, want) {
			t.Errorf("阶段 %s 的提示 %q 里应包含 %q", stage, text, want)
		}
		if !strings.Contains(text, "v0.4.0") {
			t.Errorf("阶段 %s 的提示应点名版本：%q", stage, text)
		}
	}
}

// 用户被提示框引导着手动装上之后，那条失败记录不能再当成「还没升级」报一次。
func TestPendingFailureOnlyReportedWhenStillBehind(t *testing.T) {
	result := &updateAttemptResult{Version: "0.4.0", Stage: "installer-exit"}
	if !pendingFailureStillRelevant(result, "0.3.0") {
		t.Fatal("仍然停在旧版本时应当提示")
	}
	if pendingFailureStillRelevant(result, "0.4.0") {
		t.Fatal("已经装上同一版本时不该再报失败")
	}
	if pendingFailureStillRelevant(result, "0.5.0") {
		t.Fatal("已经跑上更新版本时不该再报失败")
	}
}

// Windows 的 Set-Content -Encoding UTF8 会写 BOM，直接 json.Unmarshal 会失败。
func TestReadUpdateAttemptAcceptsBOM(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "result.json")
	payload, _ := json.Marshal(updateAttemptResult{OK: false, Stage: "installer-exit", Version: "0.4.0"})
	if err := os.WriteFile(path, append([]byte{0xef, 0xbb, 0xbf}, payload...), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := readUpdateAttempt(path)
	if err != nil {
		t.Fatal(err)
	}
	if result.Stage != "installer-exit" || result.Version != "0.4.0" {
		t.Fatalf("%+v", result)
	}
	if _, err := readUpdateAttempt(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("文件不存在时应返回错误")
	}
}

// 授权页是许可失效时唯一能看到的界面，升级入口必须在这里也存在。
func TestLicensePageOffersUpdateEntry(t *testing.T) {
	a := testApp(t)
	a.desktopAuth = newDesktopAuthorization(testLicenseConfig(t), nil)
	if a.desktopAuth.config.Product != "connect-hub-desktop" {
		t.Fatalf("product = %q", a.desktopAuth.config.Product)
	}
	texts := strings.Join(ui.NewTester(a.desktopAuthPage, 900, 700).Texts(), "|")
	for _, want := range []string{"检查更新", "历史版本"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("授权页缺少 %q：%q", want, texts)
		}
	}
}

// 历史版本页必须带上产品与渠道，否则第二个产品会看到别人的版本列表，
// 普通用户也永远切不到 beta。
func TestReleasesPageCarriesProductAndChannel(t *testing.T) {
	a := testApp(t)
	a.desktopAuth = newDesktopAuthorization(testLicenseConfig(t), nil)
	page := a.releasesPage()
	for _, want := range []string{
		"https://cf-auth.example.com/desktop-releases.html",
		"product=connect-hub-desktop",
		"channel=stable",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("历史版本页地址缺少 %q：%s", want, page)
		}
	}
}

// 版本说明是 Markdown，直接塞进按钮旁边会带一堆 # 和 ** 。这里只取第一行正文。
func TestSummaryLineSkipsMarkdownNoise(t *testing.T) {
	cases := map[string]string{
		"## Connect Hub v0.4.0\n\n本版修复上传速度。": "本版修复上传速度。",
		"- 修复 A\n- 修复 B":                     "修复 A",
		"**加粗**说明":                           "加粗说明",
		"# 只有标题":                             "",
		"":                                   "",
	}
	for input, want := range cases {
		if got := summaryLine(input); got != want {
			t.Errorf("summaryLine(%q)=%q want %q", input, got, want)
		}
	}
	long := strings.Repeat("修", 100)
	if got := summaryLine(long); len([]rune(got)) != 81 {
		t.Errorf("超长摘要应截到 80 字加省略号，实际 %d 字", len([]rune(got)))
	}
}

// 更新入口旁边要能跳到本版本的更新日志；历史页按 #v<版本> 分块。
func TestReleasesPageForAnchorsVersion(t *testing.T) {
	a := testApp(t)
	a.desktopAuth = newDesktopAuthorization(testLicenseConfig(t), nil)
	page := a.releasesPageFor("v0.4.0")
	for _, want := range []string{"product=connect-hub-desktop", "channel=stable", "#v0.4.0"} {
		if !strings.Contains(page, want) {
			t.Fatalf("更新说明链接缺少 %q：%s", want, page)
		}
	}
}

// 发现新版本时，「关于」页与授权页都要能看到「更新说明」。
func TestUpdateControlsOfferChangelogEntry(t *testing.T) {
	a := testApp(t)
	a.desktopAuth = newDesktopAuthorization(testLicenseConfig(t), nil)
	a.update = &updateInfo{Version: "0.4.0", Signed: true, Format: "tar.gz", Notes: "修复上传吞吐"}
	texts := strings.Join(ui.NewTester(a.updateControls, 900, 400).Texts(), "|")
	for _, want := range []string{"0.4.0", "更新说明"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("更新控件缺少 %q：%q", want, texts)
		}
	}
}

// 管理员下架新版本后，再次检查会得到一个不比本机新的版本：旧的升级按钮必须消失。
func TestNoNewerVersionClearsStaleUpdate(t *testing.T) {
	a := testApp(t)
	a.update = &updateInfo{Version: "99.0.0", Signed: true}

	a.applyUpdateCheck(false, &updateInfo{Version: appBuild, Source: "cf-auth.example.com"})

	if a.update != nil {
		t.Fatalf("已无可用新版本，仍保留 %v", a.update.Version)
	}
	if a.updateStage.Load() != nil {
		t.Fatal("旧状态文案应被清掉")
	}
}

// 渠道暂时没有发布记录与网络异常要分开处理：前者清状态，后者不清。
func TestReleaseNotFoundClearsUpdateButNetworkErrorKeepsIt(t *testing.T) {
	a := testApp(t)
	a.update = &updateInfo{Version: "99.0.0", Signed: true}
	a.reportUpdateFailure(false, errReleaseNotFound)
	if a.update != nil {
		t.Fatal("渠道无可用版本时应清掉升级目标")
	}

	a.update = &updateInfo{Version: "99.0.0", Signed: true}
	a.reportUpdateFailure(false, context.DeadlineExceeded)
	if a.update == nil {
		t.Fatal("网络异常不应清掉已经查到的版本，否则界面会闪一下又消失")
	}
}

// testLicenseConfig 生成一份可用的嵌入配置，走的是正式包同一条解析路径。
func testLicenseConfig(t *testing.T) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"issuer":     "https://cf-auth.example.com",
		"clientId":   "connect-hub-desktop",
		"build":      1,
		"publicKeys": []string{testPublicPEM(t)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func testPublicPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}
