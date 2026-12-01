package appcore

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
)

func libraryConfig(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st.Commit(0, func(c *model.Config) error {
		c.Points = []model.AccessPoint{{ID: "desktop-point", Name: "测试点", Protocol: model.ProtocolEasyConnect, Server: "vpn.example.test", Port: 443, Username: "user", AuthMode: "psw", InPool: true,
			AutoConnect: true, SocksPort: 1083, CertificateSHA256: strings.Repeat("01", 32), RemoteDNS: "10.0.0.1", InternalDomains: []string{"example.test"}, HealthTarget: "portal.example.test:443"}}
		c.LocalApps = []model.LocalApp{{ID: "local-browser", Name: "门户", PointID: "desktop-point", Mode: model.LocalAppBrowser, URL: "https://portal.example.test/", Executable: "/private/browser"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestLibraryCommandsNeverApplyNetworkConfiguration(t *testing.T) {
	st := libraryConfig(t)
	before, revision := st.ConfigSnapshot()
	applyCount := 0
	cfg := NewConfigService(st, func(model.Config) error { applyCount++; return nil })
	libraryService := NewLibraryService(st, true)
	cfg.AttachLibrary(libraryService)
	if code := libraryService.Status().Code; code != "" {
		t.Fatal(code)
	}
	d, err := libraryService.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := libraryService.Mutate(d.Revision, library.Mutation{Operation: "point.pin", LocalPointID: "desktop-point", Pinned: true}); err != nil {
		t.Fatal(err)
	}
	after, nextRevision := st.ConfigSnapshot()
	if applyCount != 0 || revision != nextRevision || !reflect.DeepEqual(before, after) {
		t.Fatal("library write reapplied network config")
	}
}

func TestPortableProjectionRoundTripsRelationshipsWithoutLocalAuthority(t *testing.T) {
	source := libraryConfig(t)
	l := NewLibraryService(source, true)
	if _, err := l.Mutate(0, library.Mutation{Operation: "point.pin", LocalPointID: "desktop-point", Pinned: true}); err != nil {
		t.Fatal(err)
	}
	bundle, err := l.ExportPortable()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(bundle)
	for _, banned := range []string{"/private/browser", "autoConnect", "socksPort", "actorId\":\"local", "launchBindings", "recents", "localPointId", "config.json", "session", "password"} {
		if bytes.Contains(data, []byte(banned)) {
			t.Fatalf("portable projection contains local field %q", banned)
		}
	}
	p := bundle.Profiles[0]
	draft, err := ProfileDraft(p, "android-point")
	if err != nil {
		t.Fatal(err)
	}
	if draft.ID == "desktop-point" || draft.AutoConnect || draft.SocksPort != 0 || draft.InPool || draft.CertificateSHA256 != "" || draft.Relay != nil {
		t.Fatal("draft carried local authority", draft)
	}
	if p.CertificateHint == "" {
		t.Fatal("lost pending certificate information")
	}
	target, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := target.Commit(1, func(d *library.Document) error {
		if err := d.MergeShared(bundle.Shared); err != nil {
			return err
		}
		return d.BindPoint(p.ID, draft.ID)
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.Shared.Sites[0].PointRef != p.ID || !d.IsPinned("android-point") || d.IsPinned("desktop-point") || d.Local.ActorID == p.Stamp.ActorID {
		t.Fatal("incorrect target identity binding")
	}
	if d.Shared.Sites[0].URL != bundle.Shared.Sites[0].URL {
		t.Fatal("website lost in portable conversion")
	}
	copy, err := ProfileDraft(p, "another-desktop-point")
	if err != nil {
		t.Fatal(err)
	}
	if copy.Server != draft.Server || copy.Username != draft.Username || !reflect.DeepEqual(copy.InternalDomains, draft.InternalDomains) {
		t.Fatal("portable metadata changed between hosts")
	}
	p.Protocol, p.PairingRequired = model.ProtocolLANRelay, true
	if _, err := ProfileDraft(p, "relay"); !errors.Is(err, ErrPairingRequired) {
		t.Fatal("relay authorization was transferable", err)
	}
}

func TestConfigCommitSurvivesLibraryFailureAndRestartReconciles(t *testing.T) {
	st := libraryConfig(t)
	l := NewLibraryService(st, true)
	old, err := l.ExportPortable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(st.Dir(), library.FileName)
	backup := filepath.Join(st.Dir(), "library-test-backup")
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	// A nonempty directory at the destination makes atomic replacement fail,
	// including when tests run as a privileged user (unlike chmod-only tests).
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "block"), []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	applied := ""
	commands := NewConfigService(st, func(c model.Config) error { applied = c.Points[0].Name; return nil })
	commands.AttachLibrary(l)
	_, _, err = commands.Commit(0, func(c *model.Config) error { c.Points[0].Name = "新名字"; return nil })
	if err != nil || applied != "新名字" || st.Config().Points[0].Name != "新名字" {
		t.Fatal("library error blocked configuration", err)
	}
	if l.Status().Code != "library_unavailable" {
		t.Fatal("missing library warning")
	}
	if _, err := l.ExportPortable(); err == nil {
		t.Fatal("export accepted new metadata with old stamp")
	}
	if err := os.Remove(filepath.Join(path, "block")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, path); err != nil {
		t.Fatal(err)
	}
	restarted := NewLibraryService(st, true)
	current, err := restarted.ExportPortable()
	if err != nil {
		t.Fatal(err)
	}
	if current.Profiles[0].Name != "新名字" || current.Profiles[0].ID != old.Profiles[0].ID || library.CompareStamp(current.Profiles[0].Stamp, old.Profiles[0].Stamp) <= 0 {
		t.Fatal("restart did not reconcile profile identity/stamp")
	}
}

func TestUnknownLibraryDoesNotBlockConfiguration(t *testing.T) {
	st := libraryConfig(t)
	path := filepath.Join(st.Dir(), library.FileName)
	data := []byte(`{"schemaVersion":99}`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewLibraryService(st, true)
	if l.Status().Code != "library_version" {
		t.Fatal(l.Status())
	}
	commands := NewConfigService(st, nil)
	commands.AttachLibrary(l)
	if _, _, err := commands.Commit(0, func(c *model.Config) error { c.Points[0].Name = "changed"; return nil }); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(data, after) {
		t.Fatal("future library overwritten")
	}
}
