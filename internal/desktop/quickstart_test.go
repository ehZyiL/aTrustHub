package desktop

import (
	"github.com/ehzyil/connect-hub/internal/license"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 安装版把说明放在安装目录，macOS 打包在 Resources，便携版在 exe 旁边：
// 三条路径都要能命中，顺序以「离 exe 最近」优先。
func TestQuickstartPathsPreferInstallDir(t *testing.T) {
	dir := t.TempDir()
	exeDir := filepath.Join(dir, "install")
	resources := filepath.Join(dir, "res")
	for _, d := range []string{exeDir, resources} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := firstExisting(quickstartPaths(exeDir, resources)); got != "" {
		t.Fatalf("found %q with no README present", got)
	}

	resFile := filepath.Join(resources, "README.md")
	if err := os.WriteFile(resFile, []byte("# 说明"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := firstExisting(quickstartPaths(exeDir, resources)); got != resFile {
		t.Fatalf("Resources README not used: %q", got)
	}

	installFile := filepath.Join(exeDir, "README.md")
	if err := os.WriteFile(installFile, []byte("# 说明"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := firstExisting(quickstartPaths(exeDir, resources)); got != installFile {
		t.Fatalf("install dir README should win: %q", got)
	}

	// 目录不算命中：README.md 是文件夹时不能当说明打开。
	if err := os.Remove(installFile); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(installFile, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := firstExisting(quickstartPaths(exeDir, resources)); got != resFile {
		t.Fatalf("directory treated as a doc: %q", got)
	}
	if !strings.Contains(strings.Join(quickstartPaths(exeDir, resources), "|"), "QUICKSTART") {
		t.Fatal("development fallback to docs/*QUICKSTART.md is missing")
	}
}

// 产品声明了在线使用说明时，按钮应打开它，而不是随包 README：
// 同一个客户端骨架装成不同软件时，文档由授权服务器按产品下发。
func TestQuickstartPrefersProductDocsURL(t *testing.T) {
	a := testApp(t)
	if got := a.quickstartDocsURL(); got != "" {
		t.Fatalf("test app unexpectedly declares docs url: %q", got)
	}
	// 直接构造：newDesktopAuthorization("") 返回 nil，而这里只需要配置里的地址。
	a.desktopAuth = &desktopAuthorization{config: license.DesktopBuildConfig{
		DocsURL: "https://example.com/demo/quickstart",
	}}
	if got := a.quickstartDocsURL(); got != "https://example.com/demo/quickstart" {
		t.Fatalf("docs url = %q", got)
	}
}
