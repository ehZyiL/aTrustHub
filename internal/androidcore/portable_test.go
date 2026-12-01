package androidcore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
)

func mobileConfigFixture(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.Commit(0, func(c *model.Config) error {
		c.Settings.AggregateEnabled = false
		c.Settings.AutoReconnect = false
		c.Settings.SimpleMode = false
		c.Settings.CaptureMode = model.CaptureModeOff
		c.Settings.AutoLoginOptIn = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func desktopPortableFixture(t *testing.T) (appcore.PortableLibrary, *store.Store) {
	t.Helper()
	s, err := store.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.Commit(0, func(c *model.Config) error {
		c.Points = []model.AccessPoint{{ID: "desktop", Name: "工作网关", Protocol: model.ProtocolEasyConnect, Server: "vpn.example.test", Port: 443, Username: "alice", AuthMode: "psw", LoginDomain: "Radius", RemoteDNS: "10.0.0.53", InternalDomains: []string{"corp.test"}, HealthTarget: "app.corp.test:443", CertificateSHA256: strings.Repeat("01", 32), InPool: true, SocksPort: 1087, AutoConnect: true}}
		c.LocalApps = []model.LocalApp{{ID: "browser", Name: "门户", Mode: model.LocalAppBrowser, PointID: "desktop", URL: "https://app.corp.test/", Executable: "/private/chrome"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	l := appcore.NewLibraryService(s, true)
	if _, err = l.Mutate(0, library.Mutation{Operation: "point.pin", LocalPointID: "desktop", Pinned: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Mutate(0, library.Mutation{Operation: "recent.opened", ActionID: "opened", LocalPointID: "desktop", URL: "https://app.corp.test/", OpenedAt: 123}); err != nil {
		t.Fatal(err)
	}
	p, err := l.ExportPortable()
	if err != nil {
		t.Fatal(err)
	}
	return p, s
}

func TestPortableTwoDevicesAndReturnKeepStableRelationshipsWithoutAuthority(t *testing.T) {
	bundle, pc := desktopPortableFixture(t)
	before, revision := pc.ConfigSnapshot()
	encoded, _ := json.Marshal(bundle)
	bundle, err := appcore.DecodePortable(encoded)
	if err != nil {
		t.Fatal(err)
	}
	mobile := mobileConfigFixture(t)
	local, err := library.Open(mobile.Dir())
	if err != nil {
		t.Fatal(err)
	}
	initial := local.Snapshot()
	ref := bundle.Profiles[0].ID
	draft, err := appcore.PreparePortableImport(bundle, mobile.Config(), initial, []appcore.ProfileChoice{{PointRef: ref, LocalPointID: "android-local", InPool: true}}, validateMobileConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !draft.Library.IsPinned("android-local") || draft.Library.Shared.Sites[0].PointRef != ref || draft.Library.Local.ActorID == bundle.Profiles[0].Stamp.ActorID {
		t.Fatal("lost relationships or cloned device identity")
	}
	point := draft.Config.Points[0]
	if point.AutoConnect || point.SocksPort != 0 || point.CertificateSHA256 != "" || point.Relay != nil || len(draft.Config.LocalApps) > 0 || len(draft.Library.Local.Recents) > 0 || len(draft.Library.Local.LaunchBindings) > 0 {
		t.Fatal("local authority transferred")
	}
	if len(draft.Issues) != 1 || draft.Issues[0].Code != "certificate_confirmation_required" {
		t.Fatal(draft.Issues)
	}
	if !reflect.DeepEqual(local.Snapshot(), initial) || len(mobile.Config().Points) != 0 {
		t.Fatal("offline preparation performed a write")
	}
	// Simulate explicit application only inside disposable test directories.
	_, _, err = mobile.Commit(0, func(c *model.Config) error { *c = draft.Config; return validateMobileConfig(*c) })
	if err != nil {
		t.Fatal(err)
	}
	_, err = local.Commit(initial.Revision, func(d *library.Document) error { *d = draft.Library.Clone(); return nil })
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := library.Open(mobile.Dir())
	if err != nil {
		t.Fatal(err)
	}
	draft.Config, draft.Library = mobile.Config(), loaded.Snapshot()
	returnBundle, err := appcore.ExportPortableDraft(draft)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(returnBundle.Profiles, bundle.Profiles) || !reflect.DeepEqual(returnBundle.Shared, bundle.Shared) {
		t.Fatal("portable round-trip lost pending metadata", returnBundle.Profiles, bundle.Profiles)
	}
	third, err := library.New()
	if err != nil {
		t.Fatal(err)
	}
	back, err := appcore.PreparePortableImport(returnBundle, model.Config{Version: model.CurrentVersion, Settings: model.DefaultSettings()}, third, []appcore.ProfileChoice{{PointRef: ref, LocalPointID: "new-desktop", InPool: true}}, func(c model.Config) error { return c.Validate() })
	if err != nil {
		t.Fatal(err)
	}
	if !back.Library.IsPinned("new-desktop") || back.Config.Points[0].CertificateSHA256 != "" || back.Config.Points[0].Server != point.Server || back.Library.Local.ActorID == draft.Library.Local.ActorID {
		t.Fatal("return conversion changed semantics")
	}
	current, after := pc.ConfigSnapshot()
	if revision != after || !reflect.DeepEqual(before, current) {
		t.Fatal("source configuration mutated")
	}
	for _, word := range []string{"socksPort", "autoConnect", "localApps", "recents", "launchBindings", "/private/chrome", "password", "token", "privateKey"} {
		if bytes.Contains(encoded, []byte(word)) {
			t.Fatal("export includes local data", word)
		}
	}
}

func TestPortableRejectsUnknownDuplicateAndInvalidTargetWithoutPartialSuccess(t *testing.T) {
	bundle, _ := desktopPortableFixture(t)
	encoded, _ := json.Marshal(bundle)
	for _, data := range [][]byte{
		bytes.Replace(encoded, []byte(`"schemaVersion":1`), []byte(`"schemaVersion":1,"schemaVersion":1`), 1),
		bytes.Replace(encoded, []byte(`"schemaVersion":1`), []byte(`"schemaVersion":9`), 1),
		bytes.Replace(encoded, []byte(`"profiles":`), []byte(`"password":"secret","profiles":`), 1),
	} {
		if _, err := appcore.DecodePortable(data); err == nil {
			t.Fatal("ambiguous or future package accepted")
		}
	}
	mobile := mobileConfigFixture(t)
	d, _ := library.New()
	for i := range 65 {
		p := bundle.Profiles[0]
		p.ID = fmt.Sprintf("ref-%d", i)
		bundle.Profiles = append(bundle.Profiles, p)
	}
	choices := []appcore.ProfileChoice{}
	for i, p := range bundle.Profiles {
		choices = append(choices, appcore.ProfileChoice{PointRef: p.ID, LocalPointID: fmt.Sprintf("local-%d", i), InPool: true})
	}
	if draft, err := appcore.PreparePortableImport(bundle, mobile.Config(), d, choices, validateMobileConfig); err == nil || len(draft.Config.Points) != 0 {
		t.Fatal("target limit silently truncated")
	}
	if len(mobile.Config().Points) != 0 {
		t.Fatal("failed import changed target")
	}
}

func TestPortableRelayRemainsPendingAndConflictingLocalChoiceIsRejected(t *testing.T) {
	bundle, _ := desktopPortableFixture(t)
	p := bundle.Profiles[0]
	p.ID = "relay-ref"
	p.Protocol = model.ProtocolLANRelay
	p.PairingRequired = true
	p.Server = "192.168.1.10"
	p.CertificateHint = ""
	bundle.Profiles = append(bundle.Profiles, p)
	mobile := mobileConfigFixture(t)
	d, _ := library.New()
	draft, err := appcore.PreparePortableImport(bundle, mobile.Config(), d, nil, validateMobileConfig)
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Config.Points) != 0 || len(draft.Pending) != 2 {
		t.Fatal("unselected profile was activated")
	}
	back, err := appcore.ExportPortableDraft(draft)
	if err != nil || len(back.Profiles) != 2 {
		t.Fatal(err)
	}
	_, err = appcore.PreparePortableImport(bundle, mobile.Config(), d, []appcore.ProfileChoice{{PointRef: p.ID, LocalPointID: "relay-local", InPool: true}}, validateMobileConfig)
	if !errors.Is(err, appcore.ErrPairingRequired) {
		t.Fatal("relay bypassed pairing", err)
	}
	ref := bundle.Profiles[0].ID
	draft, err = appcore.PreparePortableImport(bundle, mobile.Config(), d, []appcore.ProfileChoice{{PointRef: ref, LocalPointID: "chosen", InPool: true}}, validateMobileConfig)
	if err != nil {
		t.Fatal(err)
	}
	draft.Config.Points[0].Server = "different.test"
	if _, err = appcore.ExportPortableDraft(draft); !errors.Is(err, library.ErrConflict) {
		t.Fatal("new metadata got old stamp", err)
	}
	_, err = appcore.PreparePortableImport(bundle, draft.Config, draft.Library, []appcore.ProfileChoice{{PointRef: ref, LocalPointID: "chosen", UseExisting: true}}, validateMobileConfig)
	if !errors.Is(err, library.ErrConflict) {
		t.Fatal("matching name replaced local connection", err)
	}
}

func TestPortableExistingChoiceDoesNotRewriteIndependentIdentity(t *testing.T) {
	bundle, _ := desktopPortableFixture(t)
	mobile := mobileConfigFixture(t)
	ref := bundle.Profiles[0].ID
	point, err := appcore.ProfileDraft(bundle.Profiles[0], "independent-local")
	if err != nil {
		t.Fatal(err)
	}
	point.InPool = true
	if _, _, err := mobile.Commit(0, func(c *model.Config) error {
		c.Points = append(c.Points, point)
		return validateMobileConfig(*c)
	}); err != nil {
		t.Fatal(err)
	}
	service := appcore.NewLibraryService(mobile, false)
	if _, err := service.Mutate(0, library.Mutation{Operation: "point.pin", LocalPointID: point.ID, Pinned: true}); err != nil {
		t.Fatal(err)
	}
	d, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	localRef := d.PointRef(point.ID)
	if localRef == ref || localRef == "" {
		t.Fatal("expected independently created identity")
	}
	_, err = appcore.PreparePortableImport(bundle, mobile.Config(), d, []appcore.ProfileChoice{{PointRef: ref, LocalPointID: point.ID, UseExisting: true}}, validateMobileConfig)
	if !errors.Is(err, library.ErrConflict) {
		t.Fatal("independent identity was silently reassigned", err)
	}
	after, err := service.Snapshot()
	if err != nil || !reflect.DeepEqual(after, d) || !after.IsPinned(point.ID) || after.PointRef(point.ID) != localRef {
		t.Fatal("rejected association changed local identity or preferences", err)
	}
}
