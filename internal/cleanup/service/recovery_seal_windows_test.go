//go:build windows

package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTrustedRecoveryBindsBackupPathAndPayload(t *testing.T) {
	backupDir := filepath.Join(t.TempDir(), "fixture")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := BackupManifest{Version: 1, BackupID: "fixture"}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(backupDir, "manifest.json")
	if err := os.WriteFile(manifestPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, "payload.reg"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeRecoverySeal(backupDir); err != nil {
		t.Fatal(err)
	}
	if !TrustedRecovery(manifestPath) {
		t.Fatal("valid local recovery record was rejected")
	}
	if err := os.WriteFile(filepath.Join(backupDir, "payload.reg"), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if TrustedRecovery(manifestPath) {
		t.Fatal("modified recovery payload was accepted")
	}
}
