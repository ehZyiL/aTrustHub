package androidcore

import (
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/store"
)

// A host that routes the write through its configuration service must apply the
// same mapping and skip the direct store commit; a stale applied revision is
// what produced "连接信息已更新" on the device.
func TestServiceShareStoreCommitsThroughTheService(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, store.NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	var committed bool
	adapter := serviceShareStore{
		RelayShareStore: store.RelayShareStore{Store: st},
		commit: func(_ uint64, edit func(*model.Config) error) error {
			committed = true
			// Mirror appcore.ConfigService: the edit is applied to the current
			// configuration and the store advances its revision.
			_, _, err := st.Commit(0, edit)
			return err
		},
	}
	discovery := true
	settings := relaycontract.Settings{
		Enabled: true, Paused: true, PointID: "p1", PreferredIPv4: "192.168.1.24",
		ShareID: "UvQt9Exo17lFKpXsxeDLnQ", DiscoveryEnabled: &discovery, DiscoveryName: "lab",
	}
	_, before := st.ConfigSnapshot()
	if err := adapter.SaveShareSettings(settings); err != nil {
		t.Fatal(err)
	}
	if !committed {
		t.Fatal("the share settings bypassed the configuration service")
	}
	after, revision := st.ConfigSnapshot()
	if revision <= before {
		t.Fatalf("revision did not advance: %d -> %d", before, revision)
	}
	share := after.Settings.LANShare
	if !share.Enabled || !share.Paused || share.PointID != "p1" || share.ShareID != settings.ShareID {
		t.Fatalf("settings = %+v", share)
	}
	if share.DiscoveryEnabled == nil || !*share.DiscoveryEnabled || share.DiscoveryName != "lab" {
		t.Fatalf("discovery = %+v", share)
	}
	if got := (store.RelayShareStore{Store: st}).ShareSettings(); got.ShareID != settings.ShareID || !got.Paused {
		t.Fatalf("adapter round trip = %+v", got)
	}
}

func TestServiceShareStoreUsesTheDefaultWriterWithoutAService(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, store.NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	adapter := serviceShareStore{RelayShareStore: store.RelayShareStore{Store: st}}
	if err := adapter.SaveShareSettings(relaycontract.Settings{Enabled: true, Paused: true, PointID: "p1"}); err != nil {
		t.Fatal(err)
	}
	if share := st.Config().Settings.LANShare; !share.Enabled || share.PointID != "p1" {
		t.Fatalf("settings = %+v", share)
	}
}
