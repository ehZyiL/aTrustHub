package androidcore

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
)

// fingerprint is a well-formed certificate digest.
var fingerprint = strings.Repeat("a", 64)

// shareID is a well-formed share identity: 16 random bytes in base64url.
var shareID = base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef"))

func openTestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	secrets, err := OpenShareSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir, secrets)
	if err != nil {
		t.Fatal(err)
	}
	return st, dir
}

func TestOpenShareSecretsIsPrivateAndScoped(t *testing.T) {
	st, dir := openTestStore(t)
	_ = st
	shareDir := filepath.Join(dir, ShareSecretDirectory)
	info, err := os.Stat(shareDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("share directory mode = %v", info.Mode().Perm())
	}
	adapter := store.RelayShareStore{Store: st}
	if err := adapter.SetSecret("lan-share:"+shareID+":token", "token-value"); err != nil {
		t.Fatal(err)
	}
	if err := adapter.SetSecret("atrust.pw.p1", "gateway-password"); err != nil {
		// Gateway credentials keep the existing memory policy; only their
		// location must stay outside the share file.
		t.Fatal(err)
	}
	info, err = os.Stat(filepath.Join(shareDir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("secret file mode = %v", info.Mode().Perm())
	}
	data, err := os.ReadFile(filepath.Join(shareDir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "gateway-password") {
		t.Fatal("a gateway password entered the share file")
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets.json")); err == nil {
		t.Fatal("the share secret escaped to the data directory root")
	}
}

// The identity must still be readable in a new core: the whole reason for the
// file backend is that the app-core process may be recreated.
func TestShareSecretSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	secrets, err := OpenShareSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir, secrets)
	if err != nil {
		t.Fatal(err)
	}
	adapter := store.RelayShareStore{Store: st}
	if err := adapter.SetSecret("lan-share:"+shareID+":identity", "pem-record"); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenShareSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := store.Open(dir, reopened)
	if err != nil {
		t.Fatal(err)
	}
	value, err := (store.RelayShareStore{Store: again}).GetSecret("lan-share:" + shareID + ":identity")
	if err != nil || value != "pem-record" {
		t.Fatalf("reopened identity = %q, %v", value, err)
	}
}

// A corrupt share file must be an error: a share identity is never silently
// recreated behind the user's back.
func TestCorruptShareSecretFileIsReported(t *testing.T) {
	dir := t.TempDir()
	shareDir := filepath.Join(dir, ShareSecretDirectory)
	if err := os.MkdirAll(shareDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "secrets.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenShareSecrets(dir); err == nil {
		t.Fatal("a corrupt share secret file was accepted")
	}
}

func TestOpenShareSecretsRequiresAbsoluteDirectory(t *testing.T) {
	if _, err := OpenShareSecrets("relative/dir"); err == nil {
		t.Fatal("a relative data directory was accepted")
	}
}

func TestPrepareShareStartupPausesAnEnabledShare(t *testing.T) {
	st, _ := openTestStore(t)
	if _, _, err := st.Commit(0, func(cfg *model.Config) error {
		cfg.Settings.LANShare = model.LANShareSettings{
			Enabled: true, PointID: "p1", ShareID: shareID, CertificateSHA256: fingerprint, BoundPort: 8443,
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	changed, err := PrepareShareStartup(st)
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	share := st.Config().Settings.LANShare
	if !share.Enabled || !share.Paused {
		t.Fatalf("startup did not pause the intent: %+v", share)
	}
	// Identity and binding survive: the resume must reuse them.
	if share.ShareID != shareID || share.CertificateSHA256 != fingerprint || share.BoundPort != 8443 {
		t.Fatalf("identity lost: %+v", share)
	}
	// A second call is a no-op.
	changed, err = PrepareShareStartup(st)
	if err != nil || changed {
		t.Fatalf("second call changed = %v, err = %v", changed, err)
	}
}

func TestPrepareShareStartupLeavesOffAndPausedSharesAlone(t *testing.T) {
	st, _ := openTestStore(t)
	if changed, err := PrepareShareStartup(st); err != nil || changed {
		t.Fatalf("off share: changed = %v, err = %v", changed, err)
	}
	if _, _, err := st.Commit(0, func(cfg *model.Config) error {
		cfg.Settings.LANShare = model.LANShareSettings{Enabled: true, Paused: true, PointID: "p1", ShareID: shareID}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, revision := st.ConfigSnapshot()
	if changed, err := PrepareShareStartup(st); err != nil || changed {
		t.Fatalf("paused share: changed = %v, err = %v", changed, err)
	}
	if _, after := st.ConfigSnapshot(); after != revision {
		t.Fatal("an already paused share rewrote the configuration")
	}
}

func TestPrepareShareStartupRejectsMissingStore(t *testing.T) {
	if _, err := PrepareShareStartup(nil); err == nil {
		t.Fatal("a missing store was accepted")
	}
}
