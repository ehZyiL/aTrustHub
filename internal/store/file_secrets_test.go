package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A failed write must not leave the in-memory copy ahead of the file: otherwise
// a later Delete of "the value that is already gone" reports success while the
// disk still holds the secret (the reason a share identity could survive its
// own deletion and a retry could lie).
func TestFileSecretsRollBackAFailedWrite(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a POSIX permission model and a non-root user")
	}
	dir := t.TempDir()
	file, err := NewFileSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Set("lan-share:s1:token", "original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if err := file.Set("lan-share:s1:token", "replacement"); err == nil {
		t.Fatal("a write into a read-only directory was reported as saved")
	}
	if value, err := file.Get("lan-share:s1:token"); err != nil || value != "original" {
		t.Fatalf("memory did not roll back: %q %v", value, err)
	}
	if err := file.Delete("lan-share:s1:token"); err == nil {
		t.Fatal("a delete that could not be written was reported as done")
	}
	if value, err := file.Get("lan-share:s1:token"); err != nil || value != "original" {
		t.Fatalf("delete did not roll back: %q %v", value, err)
	}
	// The disk still holds the original value, so a reopened backend must see it.
	reopenedFile, err := NewFileSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := reopenedFile.Get("lan-share:s1:token"); err != nil || value != "original" {
		t.Fatalf("disk lost the secret: %q %v", value, err)
	}
	// Once the directory is writable again the delete really happens.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := file.Delete("lan-share:s1:token"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "{\n\n}\n" && string(data) != "{}\n" && string(data) != "{\n}\n" {
		t.Fatalf("secret survived the delete: %s", data)
	}
}
