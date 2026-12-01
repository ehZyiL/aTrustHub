package vpn

import (
	"reflect"
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
)

func TestDirectoryBoundsSnapshotsAndStaleActions(t *testing.T) {
	ep := &endpoint{cfg: model.AccessPoint{ID: "p1", Name: "Office"}, state: StateOnline, gen: 3, resourceVersion: "v1",
		info: SessionInfo{Apps: []App{{ID: "a", Addresses: []AppAddress{{Host: "10.0.0.1", Port: "443"}}}, {ID: "b"}, {ID: "c"}}}}
	m := &Manager{order: []string{"p1"}, points: map[string]*endpoint{"p1": ep}}
	versions := m.DirectoryVersions()
	page := m.DirectorySnapshot(2, 1)
	if len(page) != 1 || len(page[0].Apps) != 1 || !page[0].Incomplete || page[0].Version.Count != 3 {
		t.Fatal("unbounded directory or missing truncation", page)
	}
	page[0].Apps[0].Addresses[0].Host = "changed"
	app, disabled, valid := m.DirectoryApp("p1", 3, "v1", "a")
	if !valid || disabled || app.Addresses[0].Host != "10.0.0.1" {
		t.Fatal("snapshot aliased manager")
	}
	app.Addresses[0].Host = "changed again"
	if ep.info.Apps[0].Addresses[0].Host != "10.0.0.1" {
		t.Fatal("action metadata aliased manager")
	}
	ep.cfg.DisabledApps = []string{"a"}
	if reflect.DeepEqual(versions, m.DirectoryVersions()) {
		t.Fatal("enable change did not invalidate index")
	}
	if _, disabled, ok := m.DirectoryApp("p1", 3, "v1", "a"); !ok || !disabled {
		t.Fatal("did not reread disable state")
	}
	for _, change := range []func(){func() { ep.gen++ }, func() { ep.resourceVersion = "v2" }, func() { ep.state = StateOffline }} {
		change()
		if _, _, ok := m.DirectoryApp("p1", 3, "v1", "a"); ok {
			t.Fatal("stale service accepted")
		}
	}
}
