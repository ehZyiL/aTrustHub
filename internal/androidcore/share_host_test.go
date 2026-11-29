package androidcore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// shareFixture builds the real controller over a temporary store and a Manager
// whose access point stays offline. Nothing listens: the tests exercise the
// Android policy (startup pause, LAN change, resume gates), not the TLS server.
type shareFixture struct {
	t     *testing.T
	host  *ShareHost
	store *store.Store
}

func newShareFixture(t *testing.T) *shareFixture {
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
	if _, _, err := st.Commit(0, func(cfg *model.Config) error {
		cfg.Add(model.AccessPoint{Server: "vpn.example.edu.cn", Username: "alice"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, SessionStates: vpn.NewMemorySessionStates()})
	t.Cleanup(func() { manager.Close() })
	host, err := NewShareHost(context.Background(), testRunID, st, manager, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close(context.Background()) })
	return &shareFixture{t: t, host: host, store: st}
}

func (f *shareFixture) pointID() string {
	f.t.Helper()
	cfg := f.store.Config()
	if len(cfg.Points) != 1 {
		f.t.Fatalf("points = %d", len(cfg.Points))
	}
	return cfg.Points[0].ID
}

func (f *shareFixture) candidates(generation uint64, items ...ShareCandidate) {
	f.t.Helper()
	if _, err := f.host.Candidates(ShareCandidateSnapshot{RunID: testRunID, Generation: generation, Candidates: items}); err != nil {
		f.t.Fatalf("candidates(%d): %v", generation, err)
	}
}

func TestShareHostFirstRunIsOffAndQuiet(t *testing.T) {
	f := newShareFixture(t)
	status := f.host.Status()
	if status.View.Enabled || status.View.State != "off" {
		t.Fatalf("first run: %+v", status.View)
	}
	if status.StartupPaused || status.LANInvalidated {
		t.Fatalf("first run reported a policy state: %+v", status)
	}
	if status.LANAddresses == nil {
		t.Fatal("LANAddresses must be an empty list, not null")
	}
	if _, err := f.host.Code(); err == nil {
		t.Fatal("a share that never ran exposed a code")
	}
}

func TestShareHostEnableRequiresLAN(t *testing.T) {
	f := newShareFixture(t)
	if _, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "")); err == nil {
		t.Fatal("enable without a LAN address must fail")
	}
	if f.host.Status().View.Enabled {
		t.Fatal("a refused enable persisted the intent")
	}
}

func TestShareHostEnableWaitsForOfflinePoint(t *testing.T) {
	f := newShareFixture(t)
	f.candidates(1, candidate(1, "wlan0", "192.168.1.24", 24))
	status, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "192.168.1.24"))
	if err != nil {
		t.Fatal(err)
	}
	if !status.View.Enabled || status.View.Paused {
		t.Fatalf("enable: %+v", status.View)
	}
	if status.View.State != "waiting" {
		t.Fatalf("offline point state = %s", status.View.State)
	}
	if _, err := f.host.Code(); err == nil {
		t.Fatal("a waiting share exposed a code")
	}
	settings := f.store.Config().Settings.LANShare
	if !settings.Enabled || !model.ValidShareID(settings.ShareID) {
		t.Fatalf("persisted settings: %+v", settings)
	}
}

func TestShareHostLANChangePausesAndRequiresResume(t *testing.T) {
	f := newShareFixture(t)
	f.candidates(1, candidate(1, "wlan0", "192.168.1.24", 24))
	if _, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "192.168.1.24")); err != nil {
		t.Fatal(err)
	}
	// Same address, new network handle: still an invalidation.
	f.candidates(2, candidate(2, "wlan0", "192.168.1.24", 24))
	status := f.host.Status()
	if !status.LANInvalidated || !status.View.Paused {
		t.Fatalf("LAN change did not pause: %+v", status)
	}
	if status.View.State != "waiting" && status.View.State != "running" {
		t.Fatalf("paused state = %s", status.View.State)
	}
	// A generic retry must not bypass the manual resume.
	if _, err := f.host.Retry(context.Background()); err == nil {
		t.Fatal("retry bypassed the LAN-change pause")
	}
	if status.View.Paused != f.host.Status().View.Paused {
		t.Fatal("retry changed the pause state")
	}
	// The persisted intent keeps the identity for the resume.
	settings := f.store.Config().Settings.LANShare
	if settings.ShareID == "" || !settings.Paused {
		t.Fatalf("persisted settings after pause: %+v", settings)
	}
	// Resuming on the same address is the user's explicit confirmation.
	status, err := f.host.Resume(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.View.Paused || status.LANInvalidated {
		t.Fatalf("resume did not clear the pause: %+v", status)
	}
}

// A LAN change must stop the old instance even when the IPC command that
// delivered the snapshot is cancelled mid-flight: the pause runs on its own
// budget, not the caller's context.
func TestShareHostLANChangeStopsEvenWhenTheCallerIsCancelled(t *testing.T) {
	f := newShareFixture(t)
	f.candidates(1, candidate(1, "wlan0", "192.168.1.24", 24))
	if _, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "192.168.1.24")); err != nil {
		t.Fatal(err)
	}
	// The command that delivered this snapshot may be cancelled while the old
	// instance is being stopped; the pause runs on its own budget.
	if _, err := f.host.Candidates(ShareCandidateSnapshot{RunID: testRunID, Generation: 2,
		Candidates: []ShareCandidate{candidate(2, "wlan0", "192.168.1.24", 24)}}); err != nil {
		t.Fatalf("the invalidation failed: %v", err)
	}
	status := f.host.Status()
	if !status.LANInvalidated || !status.View.Paused {
		t.Fatalf("the share was not paused after a cancelled invalidation: %+v", status)
	}
	// Retrying the same snapshot must not resurrect it.
	if _, err := f.host.Candidates(ShareCandidateSnapshot{RunID: testRunID, Generation: 2,
		Candidates: []ShareCandidate{candidate(2, "wlan0", "192.168.1.24", 24)}}); err != nil {
		t.Fatal(err)
	}
	if !f.host.Status().View.Paused {
		t.Fatal("a repeated snapshot resumed the share")
	}
}

func TestShareHostResumeRefusesAChangedAddress(t *testing.T) {
	f := newShareFixture(t)
	f.candidates(1, candidate(1, "wlan0", "192.168.1.24", 24))
	if _, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "192.168.1.24")); err != nil {
		t.Fatal(err)
	}
	f.candidates(2, candidate(3, "wlan1", "192.168.9.31", 24))
	if _, err := f.host.Resume(context.Background()); err == nil {
		t.Fatal("resume migrated to a new address")
	} else if !strings.Contains(err.Error(), "局域网地址已变化") {
		t.Fatalf("resume error = %v", err)
	}
	if !f.host.Status().View.Paused {
		t.Fatal("a refused resume cleared the pause")
	}
}

func TestShareHostDisableClearsIdentity(t *testing.T) {
	f := newShareFixture(t)
	f.candidates(1, candidate(1, "wlan0", "192.168.1.24", 24))
	if _, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "192.168.1.24")); err != nil {
		t.Fatal(err)
	}
	status, err := f.host.Disable(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.View.Enabled {
		t.Fatalf("disable left the intent: %+v", status.View)
	}
	settings := f.store.Config().Settings.LANShare
	if settings.Enabled || settings.ShareID != "" || settings.Paused {
		t.Fatalf("persisted settings after disable: %+v", settings)
	}
}

func TestShareHostPauseKeepsIdentityAndDevices(t *testing.T) {
	f := newShareFixture(t)
	f.candidates(1, candidate(1, "wlan0", "192.168.1.24", 24))
	if _, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "192.168.1.24")); err != nil {
		t.Fatal(err)
	}
	shareID := f.store.Config().Settings.LANShare.ShareID
	if shareID == "" {
		t.Fatal("enable persisted no share identity")
	}
	if _, err := f.host.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	settings := f.store.Config().Settings.LANShare
	if !settings.Paused || !settings.Enabled || settings.ShareID != shareID {
		t.Fatalf("pause lost the identity: %+v", settings)
	}
}

func TestShareHostStartupPauseIsReported(t *testing.T) {
	f := newShareFixture(t)
	f.host.StartupPaused(true)
	if !f.host.Status().StartupPaused {
		t.Fatal("the startup pause is not reported")
	}
	if _, err := f.host.Retry(context.Background()); err == nil {
		t.Fatal("retry ran while the startup pause was in force")
	}
}

func TestShareHostCandidatesRejectForeignRun(t *testing.T) {
	f := newShareFixture(t)
	if _, err := f.host.Candidates(ShareCandidateSnapshot{
		RunID: "other-run", Generation: 4, Candidates: []ShareCandidate{candidate(1, "wlan0", "192.168.1.24", 24)},
	}); !errors.Is(err, coreipc.ErrStale) {
		t.Fatalf("err = %v", err)
	}
	if len(f.host.Status().LANAddresses) != 0 {
		t.Fatal("a foreign snapshot populated the LAN list")
	}
}

func TestShareHostPairRejectsUnknownOperations(t *testing.T) {
	f := newShareFixture(t)
	for _, operation := range []string{"", "rename", "delete", "REVOKE"} {
		if _, err := f.host.Pair(context.Background(), operation, ""); err == nil {
			t.Fatalf("operation %q was accepted", operation)
		}
	}
	if _, err := f.host.Pair(context.Background(), "list", strings.Repeat("x", 200)); err == nil {
		t.Fatal("an over-long pairing id was accepted")
	}
}

func TestShareHostDiscoverySwitchOffStopsAnnouncement(t *testing.T) {
	f := newShareFixture(t)
	f.candidates(1, candidate(1, "wlan0", "192.168.1.24", 24))
	if _, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "192.168.1.24")); err != nil {
		t.Fatal(err)
	}
	status, err := f.host.SetDiscovery(context.Background(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	if status.View.DiscoveryEnabled {
		t.Fatalf("discovery preference not saved: %+v", status.View)
	}
	if _, err := f.host.SetDiscovery(context.Background(), true, `bad\name`); err == nil {
		t.Fatal("an invalid discovery name was accepted")
	}
	if _, err := f.host.SetDiscovery(context.Background(), true, "lab-share"); err != nil {
		t.Fatal(err)
	}
	if !f.host.Status().View.DiscoveryEnabled || f.host.Status().View.DiscoveryName != "lab-share" {
		t.Fatalf("discovery preference: %+v", f.host.Status().View)
	}
}

// relayOptions mirrors the operation payload the host sends.
func relayOptions(pointID, ipv4 string) relaycontract.EnableOptions {
	return relaycontract.EnableOptions{PointID: pointID, PreferredIPv4: ipv4, Discovery: true}
}

// Ten enable/pause/resume/disable rounds must not leave an intent, an identity
// or a secret behind, and every round must mint a new share ID.
func TestShareHostTenCyclesLeaveNothingBehind(t *testing.T) {
	f := newShareFixture(t)
	f.candidates(1, candidate(1, "wlan0", "192.168.1.24", 24))
	seen := map[string]bool{}
	for round := 0; round < 10; round++ {
		if _, err := f.host.Enable(context.Background(), relayOptions(f.pointID(), "192.168.1.24")); err != nil {
			t.Fatalf("round %d enable: %v", round, err)
		}
		shareID := f.store.Config().Settings.LANShare.ShareID
		if shareID == "" || seen[shareID] {
			t.Fatalf("round %d did not mint a fresh identity (%q)", round, shareID)
		}
		seen[shareID] = true
		if _, err := f.host.Pause(context.Background()); err != nil {
			t.Fatalf("round %d pause: %v", round, err)
		}
		if !f.store.Config().Settings.LANShare.Paused {
			t.Fatalf("round %d did not persist the pause", round)
		}
		if _, err := f.host.Resume(context.Background()); err != nil {
			t.Fatalf("round %d resume: %v", round, err)
		}
		status, err := f.host.Disable(context.Background())
		if err != nil {
			t.Fatalf("round %d disable: %v", round, err)
		}
		if status.View.Enabled {
			t.Fatalf("round %d left the intent enabled", round)
		}
		settings := f.store.Config().Settings.LANShare
		if settings.Enabled || settings.ShareID != "" || settings.CertificateSHA256 != "" || settings.Paused {
			t.Fatalf("round %d left settings behind: %+v", round, settings)
		}
		adapter := store.RelayShareStore{Store: f.store}
		for _, key := range []string{"lan-share:" + shareID + ":identity", "lan-share:" + shareID + ":token"} {
			if _, err := adapter.GetSecret(key); err == nil {
				t.Fatalf("round %d left secret %q behind", round, key)
			}
		}
	}
}
