package androidcore

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/relay/discovery"
)

type fakePublisher struct {
	set    []discovery.Announcement
	clears int
	status discovery.Status
	closed int
}

func (f *fakePublisher) Set(a discovery.Announcement) { f.set = append(f.set, a) }
func (f *fakePublisher) Clear()                       { f.clears++ }
func (f *fakePublisher) Status() discovery.Status     { return f.status }
func (f *fakePublisher) Close(context.Context) error  { f.closed++; return nil }

func TestShareAnnouncementUsesTheDefaultAliasAndPairingBit(t *testing.T) {
	snapshot := relaycontract.DiscoveryAnnouncement{
		Generation: 3, ShareID: shareID, ProtocolVersion: 1, Pairing: true,
		InterfaceName: "wlan0", Address: "192.168.1.24", Port: 8642,
	}
	announcement, err := shareAnnouncement(snapshot, discovery.Interface{Name: "wlan0", IPv4: "192.168.1.24", Subnet: "192.168.1.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	if announcement.Name == "" || announcement.Name == snapshot.ShareID {
		t.Fatalf("name = %q", announcement.Name)
	}
	if !announcement.Pairing {
		t.Fatal("the pairing capability bit was dropped")
	}
	if announcement.Interface.Name != "wlan0" || announcement.Address != "192.168.1.24" || announcement.Port != 8642 {
		t.Fatalf("announcement = %+v", announcement)
	}
	// The user's alias wins and is trimmed.
	snapshot.Name = "  lab-share  "
	announcement, err = shareAnnouncement(snapshot, discovery.Interface{Name: "wlan0", IPv4: "192.168.1.24"})
	if err != nil || announcement.Name != "lab-share" {
		t.Fatalf("name = %q, err = %v", announcement.Name, err)
	}
}

func TestShareAnnouncementRefusesAnUnpublishableInstance(t *testing.T) {
	valid := relaycontract.DiscoveryAnnouncement{
		Generation: 1, ShareID: shareID, ProtocolVersion: 1,
		InterfaceName: "wlan0", Address: "192.168.1.24", Port: 8642,
	}
	iface := discovery.Interface{Name: "wlan0", IPv4: "192.168.1.24"}
	for name, mutate := range map[string]func(*relaycontract.DiscoveryAnnouncement){
		"public address":  func(a *relaycontract.DiscoveryAnnouncement) { a.Address = "8.8.8.8" },
		"zero generation": func(a *relaycontract.DiscoveryAnnouncement) { a.Generation = 0 },
		"missing id":      func(a *relaycontract.DiscoveryAnnouncement) { a.ShareID = "" },
		"missing port":    func(a *relaycontract.DiscoveryAnnouncement) { a.Port = 0 },
		"bad version":     func(a *relaycontract.DiscoveryAnnouncement) { a.ProtocolVersion = 0 },
		"bad name":        func(a *relaycontract.DiscoveryAnnouncement) { a.Name = "bad\\name" },
	} {
		snapshot := valid
		mutate(&snapshot)
		if _, err := shareAnnouncement(snapshot, iface); err == nil {
			t.Fatalf("%s was published", name)
		}
	}
	if _, err := shareAnnouncement(valid, discovery.Interface{Name: "", IPv4: "192.168.1.24"}); err == nil {
		t.Fatal("an announcement without an interface was published")
	}
}

func TestShareDiscoverySuppressionBelongsToOneInstance(t *testing.T) {
	pub := &fakePublisher{status: discovery.Status{State: discovery.StatusIdle}}
	disc := &shareDiscovery{pub: pub, logf: func(string, ...any) {}}
	disc.suppress(5)
	if !disc.isSuppressed(5) {
		t.Fatal("suppression did not apply to its generation")
	}
	if disc.isSuppressed(6) {
		t.Fatal("a new share instance inherited the suppression")
	}
	disc.withdraw()
	if pub.clears == 0 {
		t.Fatal("withdraw did not clear the announcement")
	}
	disc.suppress(7)
	disc.resume()
	if disc.isSuppressed(7) {
		t.Fatal("resume did not clear the suppression")
	}
}

func TestShareDiscoveryViewReportsFailureWithoutLeakingItAsState(t *testing.T) {
	pub := &fakePublisher{status: discovery.Status{State: discovery.StatusFailed, Message: "组播不可用"}}
	disc := &shareDiscovery{pub: pub, logf: func(string, ...any) {}}
	view := disc.view()
	if view.State != "failed" || view.Failure != "组播不可用" || view.Suppressed {
		t.Fatalf("view = %+v", view)
	}
}

// A pairing response only carries the PIN of an explicit create operation.
func TestSharePairViewDropsThePINTail(t *testing.T) {
	raw := relaycontract.PairView{
		PIN:      "12345678",
		Requests: []relaycontract.PairRequest{{ID: "r1", DeviceID: "d1", Name: "laptop", State: "pending"}},
		Devices:  []relaycontract.PairedDevice{{ID: "dev1", Name: "old laptop", PublicKey: []byte("key")}},
	}
	created := sharePairView(raw, true)
	if created.PIN != "12345678" {
		t.Fatalf("create lost its PIN: %+v", created)
	}
	listed := sharePairView(raw, false)
	if listed.PIN != "" {
		t.Fatalf("a list response re-announced the PIN: %+v", listed)
	}
	// The public key never leaves the host: only names and identifiers do.
	encoded, err := json.Marshal(listed)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("key")) && bytes.Contains(encoded, []byte("PublicKey")) {
		t.Fatalf("pair view leaked the device key: %s", encoded)
	}
}

// The share snapshot and every non-code reply must be free of the bearer token.
func TestShareStatusNeverCarriesTheToken(t *testing.T) {
	status := ShareStatus{
		View: shareView(relaycontract.View{
			Enabled: true, State: relaycontract.StateRunning, Address: "192.168.1.24", Port: 8642,
			PointID: "p1", PointName: "公司 VPN", DiscoveryName: "lab",
		}),
		LANAddresses: []ShareLANAddress{{Interface: "wlan0", IPv4: "192.168.1.24", Subnet: "192.168.1.0/24"}},
		Discovery:    ShareDiscoveryView{State: "published"},
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"token", "Token", "pin", "PIN", "certificate", "identity"} {
		if bytes.Contains(encoded, []byte(forbidden)) {
			t.Fatalf("share status leaked %q: %s", forbidden, encoded)
		}
	}
}
