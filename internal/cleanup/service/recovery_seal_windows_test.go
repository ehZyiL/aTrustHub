//go:build windows

package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestTrustedRecoveryBindsBackupPathAndPayload(t *testing.T) {
	if !IsElevated() {
		t.Skip("requires administrator to write the test recovery receipt")
	}
	stage, remove, err := newRecoveryStaging()
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	backupDir := filepath.Join(stage, "fixture")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := BackupManifest{Version: 1, BackupID: "fixture"}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, "manifest.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, "payload.reg"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "fixture")
	if err := publishRecoveryBackup(context.Background(), backupDir, destination); err != nil {
		t.Fatal(err)
	}
	name, err := recoveryReceiptName(destination)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, recoveryReceiptKey, registry.SET_VALUE|registry.WOW64_64KEY)
		if err == nil {
			defer key.Close()
			_ = key.DeleteValue(name)
		}
	})
	manifestPath := filepath.Join(destination, "manifest.json")
	if err := RestoreTrustedBackup(context.Background(), manifestPath, nil); err != nil {
		t.Fatalf("valid local recovery record was rejected: %v", err)
	}
	if err := os.WriteFile(filepath.Join(destination, "payload.reg"), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreTrustedBackup(context.Background(), manifestPath, nil); err == nil || !strings.Contains(err.Error(), "备份内容") {
		t.Fatalf("unexpected result for modified backup: %v", err)
	}
}

func TestRestoreSingleFileUsesPinnedParent(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	if err := os.WriteFile(source, []byte("restored"), 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(dir, "nested", "target")
	if err := restoreSingleFile(source, destination); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(destination); err != nil || string(data) != "restored" {
		t.Fatalf("unexpected restore output: %q, %v", data, err)
	}

	link := filepath.Join(dir, "linked")
	if err := os.Symlink(filepath.Dir(destination), link); err != nil {
		t.Skipf("Windows symlink creation unavailable: %v", err)
	}
	// 提权恢复不能跟随重解析点：普通用户能替换的目录（如自己的 profile）一旦被换成
	// 指向受保护目录的 junction，提权进程就会往那里写文件。失败信息要能定位到具体目录。
	err := restoreSingleFile(source, filepath.Join(link, "target"))
	if err == nil {
		t.Fatal("restored through a reparse point")
	}
	if !strings.Contains(err.Error(), "重解析点") || !strings.Contains(err.Error(), "linked") {
		t.Fatalf("reparse-point rejection is not diagnosable: %v", err)
	}
}
