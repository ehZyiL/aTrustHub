package store

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

// shareID is one well-formed share identity (16 random bytes, base64url).
var shareID = base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef"))

func TestShareSecretKeyScope(t *testing.T) {
	valid := []string{
		"lan-share:" + shareID + ":identity",
		"lan-share:" + shareID + ":token",
	}
	for _, key := range valid {
		if !ShareSecretKey(key) {
			t.Fatalf("%q must be a share key", key)
		}
	}
	invalid := []string{
		"",
		"lan-share:",
		"lan-share:abc",
		"lan-share:abc:",
		"lan-share::token",
		"lan-share:" + shareID + ":password",
		"lan-share:" + shareID + "/x:token",
		"atrust.pw.p1",
		"atrust.totp.p1",
	}
	for _, key := range invalid {
		if ShareSecretKey(key) {
			t.Fatalf("%q must not be a share key", key)
		}
	}
}

// The file backend is scoped: a gateway credential or a session record can
// never be written through the share path.
func TestShareSecretsRefusesForeignKeys(t *testing.T) {
	dir := t.TempDir()
	file, err := NewFileSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	scoped := ShareSecrets{Backend: file}
	if err := scoped.Set("atrust.pw.p1", "secret"); err == nil {
		t.Fatal("a gateway password must not enter the share backend")
	}
	if _, err := scoped.Get("atrust.pw.p1"); err == nil {
		t.Fatal("reading a foreign key must fail")
	}
	if err := scoped.Delete("atrust.pw.p1"); err == nil {
		t.Fatal("deleting a foreign key must fail")
	}
	if err := scoped.Set("lan-share:"+shareID+":token", "token-value"); err != nil {
		t.Fatal(err)
	}
	got, err := scoped.Get("lan-share:" + shareID + ":token")
	if err != nil || got != "token-value" {
		t.Fatalf("get = %q, %v", got, err)
	}
	// The file is 0600 and lives in the directory it was opened for.
	info, err := os.Stat(filepath.Join(dir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("secret file mode = %v", info.Mode().Perm())
	}
}

func TestRoutedSecretsKeepScopesApart(t *testing.T) {
	dir := t.TempDir()
	share, err := NewFileSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	other := NewMemorySecrets()
	r := RoutedSecrets{Share: ShareSecrets{Backend: share}, Other: other}
	if err := r.Set("lan-share:"+shareID+":identity", "cert"); err != nil {
		t.Fatal(err)
	}
	if err := r.Set("atrust.pw.p1", "pw"); err != nil {
		t.Fatal(err)
	}
	if _, err := share.Get("atrust.pw.p1"); err == nil {
		t.Fatal("a gateway password leaked into the share file")
	}
	if _, err := other.Get("lan-share:" + shareID + ":identity"); err == nil {
		t.Fatal("a share identity leaked into the memory scope")
	}
	if got, err := r.Get("lan-share:" + shareID + ":identity"); err != nil || got != "cert" {
		t.Fatalf("get share = %q, %v", got, err)
	}
	if got, err := r.Get("atrust.pw.p1"); err != nil || got != "pw" {
		t.Fatalf("get other = %q, %v", got, err)
	}
	if err := r.Delete("lan-share:" + shareID + ":identity"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get("lan-share:" + shareID + ":identity"); err != ErrSecretNotFound {
		t.Fatalf("delete did not remove the share identity: %v", err)
	}
}

// A missing backend in the routed pair is a scope error, never a silent success.
func TestRoutedSecretsMissingBackend(t *testing.T) {
	r := RoutedSecrets{Other: NewMemorySecrets()}
	if err := r.Set("lan-share:"+shareID+":token", "v"); err != ErrSecretScope {
		t.Fatalf("err = %v", err)
	}
}
