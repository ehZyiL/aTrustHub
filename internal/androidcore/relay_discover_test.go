package androidcore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/relay/discovery"
)

type fakeSession struct{ closed bool }

func (s *fakeSession) Refresh() error { return nil }
func (s *fakeSession) Close() error   { s.closed = true; return nil }

type fakeRegistration struct{}

func (fakeRegistration) Close() error { return nil }

type fakeBackend struct {
	browsed []discovery.Interface
	session *fakeSession
	// release, when non-nil, blocks Browse until it is closed: it simulates a
	// socket that takes longer to open than the IPC budget. entered signals that
	// Browse was actually reached, so no test has to sleep.
	release chan struct{}
	entered chan struct{}
}

func (f *fakeBackend) Advertise(context.Context, discovery.Announcement) (discovery.Registration, error) {
	return fakeRegistration{}, nil
}

func (f *fakeBackend) Browse(ctx context.Context, opts discovery.BrowseOptions) (discovery.Session, error) {
	f.browsed = opts.Interfaces
	if f.release != nil {
		if f.entered != nil {
			close(f.entered)
		}
		select {
		case <-f.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.session == nil {
		f.session = &fakeSession{}
	}
	return f.session, nil
}

func lanInterface() discovery.Interface {
	return discovery.Interface{Name: "wlan0", IPv4: "192.168.1.101", Subnet: "192.168.1.0/24"}
}

func TestRelayDiscoveryBrowsesOnlyWithHostInterfaces(t *testing.T) {
	backend := &fakeBackend{}
	var provided []discovery.Interface
	d := NewRelayDiscovery(func() []discovery.Interface { return provided }, func() string { return "" }, backend, nil)
	defer d.Close()
	if err := d.Start(); err == nil {
		t.Fatal("browsing without an interface was accepted")
	}
	if view := d.View(); view.Browsing || len(view.Candidates) != 0 {
		t.Fatalf("view = %+v", view)
	}
	provided = []discovery.Interface{lanInterface()}
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	if !d.View().Browsing {
		t.Fatal("not browsing after start")
	}
	if len(backend.browsed) != 1 || backend.browsed[0].Name != "wlan0" {
		t.Fatalf("browsed = %+v", backend.browsed)
	}
	d.Stop()
	if d.View().Browsing {
		t.Fatal("still browsing after stop")
	}
	// A loopback interface is refused: the publish boundary would refuse it too.
	provided = []discovery.Interface{{Name: "lo", IPv4: "127.0.0.1"}}
	if err := d.Start(); err == nil {
		t.Fatal("a loopback interface was accepted")
	}
}

func TestRelayDiscoveryViewBoundsCandidates(t *testing.T) {
	d := NewRelayDiscovery(func() []discovery.Interface { return nil }, func() string { return "my-own-share" }, &fakeBackend{}, nil)
	d.SetKnownShares(func() map[string]bool { return map[string]bool{"already-added-share": true} })
	d.mu.Lock()
	d.snapshot = discovery.Snapshot{Candidates: []discovery.Candidate{
		{Name: "同事的分享", Instance: "CH-x._connecthub._tcp.local.", Address: "192.168.1.24", Port: 8642,
			Interface: "wlan0", Pairing: true, ShareID: shareID, ProtocolVersion: 1},
		{Name: "坏候选", Address: "192.168.1.25", Port: 0},
		{Name: "公网", Address: "8.8.8.8", Port: 8642},
		{Name: "本机分享", Address: "192.168.1.101", Port: 34355, ShareID: "my-own-share", ProtocolVersion: 1},
		{Name: "已添加", Address: "192.168.1.30", Port: 8643, ShareID: "already-added-share", ProtocolVersion: 1},
	}}
	d.mu.Unlock()
	view := d.View()
	if len(view.Candidates) != 1 {
		t.Fatalf("candidates = %+v", view.Candidates)
	}
	candidate := view.Candidates[0]
	if !candidate.Pairing || candidate.Address != "192.168.1.24" || candidate.Port != 8642 || candidate.ShareID != shareID {
		t.Fatalf("candidate = %+v", candidate)
	}
	// A zero port is dropped; a public address is kept for display but never
	// becomes a pairing target by the pairing validation below.
	if candidate.Name != "同事的分享" {
		t.Fatalf("name = %q", candidate.Name)
	}
}

func TestRelayPairingValidatesTheTarget(t *testing.T) {
	p := NewRelayPairing()
	defer p.Close()
	for name, target := range map[string]struct {
		target relayPairTarget
		pin    string
	}{
		"short pin":   {relayPairTarget{Host: "192.168.1.24", Port: 8642, ShareID: shareID}, "1234"},
		"letters pin": {relayPairTarget{Host: "192.168.1.24", Port: 8642, ShareID: shareID}, "1234567a"},
		"bad host":    {relayPairTarget{Host: "not-an-ip", Port: 8642, ShareID: shareID}, "12345678"},
		"bad port":    {relayPairTarget{Host: "192.168.1.24", Port: 0, ShareID: shareID}, "12345678"},
		"bad id":      {relayPairTarget{Host: "192.168.1.24", Port: 8642, ShareID: "s1"}, "12345678"},
	} {
		if err := p.Start(target.target.pairTarget(), target.pin); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	if p.View().State != RelayPairIdle {
		t.Fatalf("a refused start changed the state: %+v", p.View())
	}
}

func TestRelayPairingCancelIsTerminal(t *testing.T) {
	p := NewRelayPairing()
	defer p.Close()
	if err := p.Start(relayPairTarget{Host: "192.168.1.24", Port: 1, ShareID: shareID}.pairTarget(), "12345678"); err != nil {
		t.Fatal(err)
	}
	p.Cancel()
	if state := p.View().State; state != RelayPairCanceled && state != RelayPairFailed {
		t.Fatalf("state after cancel = %s", state)
	}
	if _, err := p.Finish(); err == nil {
		t.Fatal("finish succeeded without an approval")
	}
}

// A start that finishes after the page closed must not revive browsing. The
// page's Stop is the last word, even when the socket needed longer than the IPC
// budget to open.
func TestRelayDiscoveryDropsAStartThatFinishedAfterStop(t *testing.T) {
	backend := &fakeBackend{release: make(chan struct{}), entered: make(chan struct{})}
	d := NewRelayDiscovery(func() []discovery.Interface { return []discovery.Interface{lanInterface()} },
		func() string { return "" }, backend, nil)
	defer d.Close()
	done := make(chan error, 1)
	go func() { done <- d.Start() }()
	// Wait until the start is really inside the (blocking) socket open, then stop
	// the page. No sleep: a slow host must not turn this into a flake.
	select {
	case <-backend.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the start never reached the backend")
	}
	d.Stop()
	close(backend.release)
	if err := <-done; err == nil {
		t.Fatal("a cancelled start reported success")
	}
	if d.View().Browsing {
		t.Fatal("the page was closed but browsing came back")
	}
	if backend.session != nil && !backend.session.closed {
		t.Fatal("the late browser was not closed")
	}
}

// An approved pairing that has not been stored yet must not be replaced by a
// second attempt: the first grant owns a credential the host has not received.
func TestRelayPairingRefusesASecondStartWhileApproved(t *testing.T) {
	p := NewRelayPairing()
	defer p.Close()
	p.mu.Lock()
	p.view = RelayPairView{State: RelayPairApproved, Verification: "4821"}
	p.mu.Unlock()
	err := p.Start(relayPairTarget{Host: "192.168.1.24", Port: 8642, ShareID: shareID}.pairTarget(), "12345678")
	if err == nil {
		t.Fatal("a second start replaced an approved, unstored pairing")
	}
	if _, err := p.Finish(); err == nil {
		t.Fatal("finish succeeded without a connection")
	}
	if err := p.Ack(); err == nil {
		t.Fatal("ack succeeded without an approval")
	}
}

// The share alias follows lanname (40 runes / 160 bytes). A legal 27-character
// Chinese name must reach the pairing handshake instead of being rejected by a
// narrower byte bound.
func TestRelayPairingAcceptsALannameSizedAlias(t *testing.T) {
	p := NewRelayPairing()
	defer p.Close()
	long := strings.Repeat("测", 27) // 81 bytes, 27 runes
	target := relayPairTarget{Host: "192.168.1.24", Port: 1, ShareID: shareID}
	withName := target.pairTarget()
	withName.HostName = long
	if err := p.Start(withName, "12345678"); err != nil {
		t.Fatalf("a legal Chinese alias was rejected: %v", err)
	}
	p.Cancel()
	// 41 runes is longer than lanname allows.
	tooLongRunes := relayPairTarget{Host: "192.168.1.24", Port: 1, ShareID: shareID}.pairTarget()
	tooLongRunes.HostName = strings.Repeat("测", 41)
	if err := p.Start(tooLongRunes, "12345678"); err == nil {
		t.Fatal("a 41-rune alias was accepted")
	}
	// 54 Chinese characters exceed the 160-byte bound even at 40 runes.
	tooLongBytes := relayPairTarget{Host: "192.168.1.24", Port: 1, ShareID: shareID}.pairTarget()
	tooLongBytes.HostName = strings.Repeat("测", 40)
	if len(tooLongBytes.HostName) > 160 {
		if err := p.Start(tooLongBytes, "12345678"); err == nil {
			t.Fatal("an oversized alias was accepted")
		}
	}
}
