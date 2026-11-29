package relay

import (
	"context"
	"testing"

	"github.com/ehzyil/connect-hub/internal/relay/discovery"
)

func boolPtr(value bool) *bool { return &value }

// seedShareIdentity writes a usable certificate and token for the persisted
// share ID, so a restored share can reach Running without an Enable call.
func seedShareIdentity(t *testing.T, p *fakePersistence) {
	t.Helper()
	if p.settings.ShareID == "" {
		id, err := randomShareID()
		if err != nil {
			t.Fatal(err)
		}
		p.settings.ShareID = id
	}
	identity, err := GenerateIdentity(p.settings.PreferredIPv4)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := EncodeIdentity(identity)
	if err != nil {
		t.Fatal(err)
	}
	p.secrets[IdentitySecretKey(p.settings.ShareID)] = stored
	p.settings.Fingerprint = identity.Fingerprint
	token, err := randomShareToken()
	if err != nil {
		t.Fatal(err)
	}
	p.secrets[ShareTokenKey(p.settings.ShareID)] = token
}

// A share restored from the persisted intent (new process) publishes with a real
// generation. Generation 0 is refused by the announcement boundary, which is how
// "未广播：缺少发布代次" reached a device before this regression test existed.
func TestRestoredSharePublishesWithANonZeroGeneration(t *testing.T) {
	p := newFakePersistence()
	sink := newFakeSink("p1")
	echo, closeEcho := echoServer(t)
	t.Cleanup(closeEcho)
	sink.echo = echo
	nets := loopbackNets()
	p.settings = Settings{
		Enabled: true, PointID: "p1", PreferredIPv4: "127.0.0.1", DiscoveryEnabled: boolPtr(true),
	}
	seedShareIdentity(t, p)
	c := newTestController(t, p, sink, nets)
	if err := c.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	view := c.View()
	if view.State != StateRunning {
		t.Fatalf("state = %s (%+v)", view.State, view)
	}
	if view.Operation == 0 {
		t.Fatal("a running share reported operation 0")
	}
	snapshot, ok := c.DiscoverySnapshot()
	if !ok {
		t.Fatal("a running share with discovery on produced no announcement")
	}
	if snapshot.Generation == 0 {
		t.Fatal("announcement generation is zero")
	}
	// The bound address is loopback in a unit test, which the publish boundary
	// refuses on purpose; the generation is what this test guards.
	announcement := discovery.Announcement{
		Generation: snapshot.Generation, ShareID: snapshot.ShareID, Name: "lab",
		ProtocolVersion: snapshot.ProtocolVersion, Pairing: snapshot.Pairing,
		Interface: discovery.Interface{Name: "wlan0", IPv4: "192.168.1.24"},
		Address:   "192.168.1.24", Port: snapshot.Port,
	}
	if err := announcement.Validate(); err != nil {
		t.Fatalf("announcement refused: %v", err)
	}
}

// Resuming after the Android startup pause is a new instance and must bump the
// generation the discovery announcement carries.
func TestResumeAfterPauseBumpsTheAnnouncementGeneration(t *testing.T) {
	p := newFakePersistence()
	sink := newFakeSink("p1")
	echo, closeEcho := echoServer(t)
	t.Cleanup(closeEcho)
	sink.echo = echo
	nets := loopbackNets()
	p.settings = Settings{
		Enabled: true, PointID: "p1", PreferredIPv4: "127.0.0.1", DiscoveryEnabled: boolPtr(true),
	}
	seedShareIdentity(t, p)
	c := newTestController(t, p, sink, nets)
	ctx := context.Background()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	first, ok := c.DiscoverySnapshot()
	if !ok || first.Generation == 0 {
		t.Fatalf("restored share generation = %d ok=%v", first.Generation, ok)
	}
	if err := c.PauseSharing(ctx); err != nil {
		t.Fatal(err)
	}
	if _, paused := c.DiscoverySnapshot(); paused {
		t.Fatal("a paused share still announced itself")
	}
	if err := c.ResumeSharing(ctx); err != nil {
		t.Fatal(err)
	}
	second, ok := c.DiscoverySnapshot()
	if !ok {
		t.Fatal("a resumed share produced no announcement")
	}
	if second.Generation == 0 || second.Generation <= first.Generation {
		t.Fatalf("resume generation = %d, first = %d", second.Generation, first.Generation)
	}
}
