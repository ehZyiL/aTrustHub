package androidcore

import (
	"errors"
	"os"
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// The receiver's first verified snapshot must persist the history, clear the
// unconfirmed marker of a paired node and set the history marker before the
// session is authorized.
func TestRelaySnapshotPersistsHistoryAndConfirmsThePairing(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, store.NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	pointID := "relay-point"
	if _, _, err := st.Commit(0, func(cfg *model.Config) error {
		cfg.Points = []model.AccessPoint{{
			ID: pointID, Name: "同事的分享", Protocol: model.ProtocolLANRelay,
			Server: "192.168.1.24", Port: 8642,
			Relay: &model.RelayPointOptions{Version: 2, ShareID: shareID, CertificateSHA256: fingerprint, PairingUnconfirmed: true},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	resources := &workeripc.ResourceSnapshot{IPRules: []workeripc.IPRule{{Min: "192.168.61.31", Max: "192.168.61.40", PortMin: 1, PortMax: 65535, Protocol: "tcp"}}}
	save := saveRelaySnapshot(st, func() *vpn.Manager { return nil })
	if err := save(pointID, relaycontract.RelaySnapshotSource{ShareID: shareID, Fingerprint: fingerprint}, resources); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(st.RelayKnownPath(pointID)); err != nil {
		t.Fatalf("history file missing: %v", err)
	}
	config := st.Config()
	point := config.Find(pointID)
	if point == nil || point.Relay == nil {
		t.Fatal("point disappeared")
	}
	if !point.Relay.HistoryInitialized {
		t.Fatal("history marker not persisted")
	}
	if point.Relay.PairingUnconfirmed {
		t.Fatal("a verified snapshot must confirm the pairing")
	}
	_, revision := st.ConfigSnapshot()
	// A second snapshot has nothing left to confirm and must not rewrite the
	// configuration again.
	if err := save(pointID, relaycontract.RelaySnapshotSource{ShareID: shareID, Fingerprint: fingerprint}, resources); err != nil {
		t.Fatal(err)
	}
	if _, after := st.ConfigSnapshot(); after != revision {
		t.Fatalf("second snapshot rewrote the configuration: %d -> %d", revision, after)
	}
	// A snapshot from a share identity the node no longer has is refused.
	err = save(pointID, relaycontract.RelaySnapshotSource{ShareID: "another-share-identity", Fingerprint: fingerprint}, resources)
	if !errors.Is(err, store.ErrRelayKnownStaleSource) {
		t.Fatalf("stale source err = %v", err)
	}
}
