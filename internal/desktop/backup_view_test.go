package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/backup"
	"github.com/ehzyil/connect-hub/internal/model"
)

func TestBackupSectionRenders(t *testing.T) {
	a := testApp(t)
	texts := strings.Join(ui.NewTester(a.backupSection, 980, 900).Texts(), "|")
	for _, want := range []string{"WebDAV 远端", "服务器地址", "用户名", "远端目录",
		"测试连接并保存", "备份口令", "立即本地备份", "同步到云端", "从云端恢复"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("备份分区缺少 %q：%q", want, texts)
		}
	}
	if !strings.Contains(texts, "还没有配置远端") {
		t.Fatalf("未配置时应说明状态：%q", texts)
	}
}

func TestSaveBackupSettingsKeepsSecretsOutOfConfig(t *testing.T) {
	a := testApp(t)
	p := &a.backupPanel
	p.endpoint = " https://file.example.com/dav/u/webdav "
	p.user = " u1 "
	p.remoteDir = "/connect-hub"
	p.password = "webdav-secret"
	p.passphrase = "备份口令123"
	p.remember = true
	a.applyBackupSettings()

	cfg := a.store.Config()
	if cfg.Settings.BackupEndpoint != "https://file.example.com/dav/u/webdav" {
		t.Fatalf("地址没写进配置：%q", cfg.Settings.BackupEndpoint)
	}
	if cfg.Settings.BackupUser != "u1" {
		t.Fatalf("账号没写进配置：%q", cfg.Settings.BackupUser)
	}
	if got, err := a.store.Secret(secretBackupPassword); err != nil || got != "webdav-secret" {
		t.Fatalf("WebDAV 密码应进凭据库：%q %v", got, err)
	}
	if got, err := a.store.Secret(secretBackupPassphrase); err != nil || got != "备份口令123" {
		t.Fatalf("口令应进凭据库：%q %v", got, err)
	}
	raw, err := os.ReadFile(filepath.Join(a.dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "webdav-secret") || strings.Contains(string(raw), "备份口令123") {
		t.Fatalf("凭据不该落到 config.json：%s", raw)
	}

	// 取消「记住口令」后要清掉。
	p.remember = false
	a.applyBackupSettings()
	if got, _ := a.store.Secret(secretBackupPassphrase); got != "" {
		t.Fatalf("取消记住后应清掉口令：%q", got)
	}
}

func TestBackupSectionShowsRestorePreview(t *testing.T) {
	a := testApp(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = append(cfg.Points, model.AccessPoint{ID: "p1", Name: "接入点 A",
			Server: "a.example.com", Port: 443, Username: "u"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.setConfig(a.store.Config())

	service, err := a.backupService()
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.BackupLocal("口令123")
	if err != nil {
		t.Fatal(err)
	}
	// 删掉接入点，预览里应出现「会被加回来」。
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.setConfig(a.store.Config())

	plan, err := service.PreviewSnapshot("口令123", result.Name)
	if err != nil {
		t.Fatal(err)
	}
	p := &a.backupPanel
	p.mu.Lock()
	p.plan = &plan
	p.passphrase = "口令123"
	p.loaded = true
	p.mu.Unlock()

	texts := strings.Join(ui.NewTester(a.backupSection, 980, 1200).Texts(), "|")
	for _, want := range []string{"恢复预览", "接入点 A", "确认恢复", "取消"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("恢复预览缺少 %q：%q", want, texts)
		}
	}
}

func TestBackupStatusLineSummarises(t *testing.T) {
	line := (&app{}).backupStatusLine(backupView{status: backup.Status{Points: 3, Rev: 7, Conflicts: 1}})
	for _, want := range []string{"3 个接入点", "版本 7", "1 条待处理冲突"} {
		if !strings.Contains(line, want) {
			t.Fatalf("状态行缺少 %q：%q", want, line)
		}
	}
}

func TestBackupLocalActionRequiresPassphrase(t *testing.T) {
	a := testApp(t)
	a.backupLocalAction()
	p := &a.backupPanel
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.Contains(p.failure, "口令") {
		t.Fatalf("没有口令时应提示：%q", p.failure)
	}
}

// 等待与失败提示应在备份页顶部、操作区之前，不能在操作卡片底部才看见。
func TestBackupStatusMessageAtTop(t *testing.T) {
	a := testApp(t)
	p := &a.backupPanel
	p.mu.Lock()
	p.busy = true
	p.message = "正在同步…"
	p.mu.Unlock()
	tt := ui.NewTester(a.backupSection, 980, 900)
	tt.Frame()
	message, ok := tt.Find("正在同步…")
	header, okHeader := tt.Find("WebDAV 远端")
	if !ok || !okHeader {
		t.Fatalf("备份等待提示或远端分组缺失：message=%v header=%v", ok, okHeader)
	}
	if message.Y >= header.Y {
		t.Fatalf("等待提示应位于操作区域之前：message=%+v header=%+v", message, header)
	}
	p.mu.Lock()
	p.busy = false
	p.message = ""
	p.failure = "同步失败"
	p.mu.Unlock()
	tt.Frame()
	failure, ok := tt.Find("同步失败")
	if !ok || failure.Y >= header.Y {
		t.Fatalf("失败提示也应位于操作区域之前：found=%v failure=%+v header=%+v", ok, failure, header)
	}
}
