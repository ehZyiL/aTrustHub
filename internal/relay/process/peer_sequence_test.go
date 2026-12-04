package process

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/relay"
	"github.com/mythologyli/zju-connect/hublicense"
)

func TestPeerSequenceSurvivesNewShareBroker(t *testing.T) {
	source := newTestSource("")
	history := new(relay.PeerLicenseHistory)
	startBroker := func() (*broker, *remoteSource) {
		t.Helper()
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server := newBroker(listener, "test-broker-token", source, history)
		return server, newBrokerClient(listener.Addr().String(), "test-broker-token")
	}
	older := hublicense.Claims{DeviceID: "device", RunID: "run", Subject: "user", Sequence: 1, ID: "first",
		Features: []string{"relay.join"}, Expires: time.Now().Add(time.Minute).Unix()}
	newer := older
	newer.ID, newer.Sequence = "renewed", 2
	first, firstClient := startBroker()
	if err := firstClient.checkPeerSequence(t.Context(), newer); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, secondClient := startBroker()
	defer second.Close()
	if err := secondClient.checkPeerSequence(t.Context(), older); !errors.Is(err, hublicense.ErrLicense) {
		t.Fatalf("replacement broker accepted the old sequence: %v", err)
	}
	if err := secondClient.checkPeerSequence(t.Context(), newer); err != nil {
		t.Fatalf("replacement broker rejected the current sequence: %v", err)
	}
}
