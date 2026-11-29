package androidcore

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// Losing the attribution cache after it was initialized must keep the protection
// gate closed: a current snapshot cannot prove which targets the lost history
// used to own, so the node stays out of the automatic login set and its known
// targets never fall back to the direct network.
func TestRelaySnapshotKeepsTheGateWhenTheCacheWasLost(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, store.NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	pointID := "relay-point"
	if _, _, err := st.Commit(0, func(cfg *model.Config) error {
		cfg.Points = []model.AccessPoint{{
			ID: pointID, Name: "同事的分享", Protocol: model.ProtocolLANRelay,
			Server: "192.168.1.24", Port: 8642, InPool: true,
			Relay: &model.RelayPointOptions{Version: 2, ShareID: shareID, CertificateSHA256: fingerprint},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, SessionStates: vpn.NewMemorySessionStates()})
	defer manager.Close()
	manager.Apply(st.Config())
	save := saveRelaySnapshot(st, func() *vpn.Manager { return manager })
	source := relaycontract.RelaySnapshotSource{ShareID: shareID, Fingerprint: fingerprint}
	first := &workeripc.ResourceSnapshot{IPRules: []workeripc.IPRule{{Min: "10.102.20.1", Max: "10.102.20.254", PortMin: 1, PortMax: 65535, Protocol: "tcp"}}}
	if err := save(pointID, source, first); err != nil {
		t.Fatal(err)
	}
	if manager.RelayAutoConnectBlocked(pointID) {
		t.Fatal("a healthy first snapshot blocked the node")
	}
	// Simulate the cache being lost while the node was already initialized.
	if err := os.Remove(st.RelayKnownPath(pointID)); err != nil {
		t.Fatal(err)
	}
	if err := save(pointID, source, &workeripc.ResourceSnapshot{}); err != nil {
		t.Fatal(err)
	}
	if !manager.RelayAutoConnectBlocked(pointID) {
		t.Fatal("a lost history did not keep the protection gate closed")
	}
	data, err := os.ReadFile(st.RelayKnownPath(pointID))
	if err != nil {
		t.Fatal(err)
	}
	var known struct {
		Incomplete bool `json:"incomplete"`
	}
	if err := json.Unmarshal(data, &known); err != nil {
		t.Fatal(err)
	}
	if !known.Incomplete {
		t.Fatal("the stored cache does not record that it is incomplete")
	}
	// A restart seeds the incomplete marker, so the gate survives the process.
	restarted := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, SessionStates: vpn.NewMemorySessionStates()})
	defer restarted.Close()
	restarted.Apply(st.Config())
	seedRelayHistory(st, restarted)
	if !restarted.RelayAutoConnectBlocked(pointID) {
		t.Fatal("the restart forgot that the history was lost")
	}
}
