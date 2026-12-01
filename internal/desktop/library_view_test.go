package desktop

import (
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func TestPinnedPointsSortWithoutChangingUnpinnedConfigOrder(t *testing.T) {
	d, err := library.New()
	if err != nil {
		t.Fatal(err)
	}
	d.Local.PointBindings = []library.PointBinding{{PointRef: "ref-a", LocalPointID: "a"}, {PointRef: "ref-b", LocalPointID: "b"}, {PointRef: "ref-c", LocalPointID: "c"}}
	for _, pin := range []struct {
		id string
		at int64
	}{{"b", 10}, {"a", 20}, {"c", 20}} {
		if err := d.Apply(library.Mutation{Operation: "point.pin", LocalPointID: pin.id, Pinned: true}, pin.at); err != nil {
			t.Fatal(err)
		}
	}
	views := []vpn.View{{ID: "first"}, {ID: "c"}, {ID: "b"}, {ID: "second"}, {ID: "a"}}
	before := slices.Clone(views)
	got := orderedPointViews(views, d)
	ids := []string{}
	for _, v := range got {
		ids = append(ids, v.ID)
	}
	if !reflect.DeepEqual(ids, []string{"a", "c", "b", "first", "second"}) || !reflect.DeepEqual(views, before) {
		t.Fatal("unstable order or source mutation", ids)
	}
}

func TestOfflinePinPersistsAndQuickEntryDoesNotDuplicateOnlinePoint(t *testing.T) {
	a := layoutApp(t)
	onlineID, offlineID := a.cfg.Points[0].ID, a.cfg.Points[1].ID
	_, configRevision := a.store.ConfigSnapshot()
	a.pinPoint(onlineID, true)
	a.pinPoint(offlineID, true)
	d := a.librarySnapshot()
	if !d.IsPinned(onlineID) || !d.IsPinned(offlineID) {
		t.Fatal("second pin cleared first")
	}
	_, after := a.store.ConfigSnapshot()
	if after != configRevision {
		t.Fatal("pin reapplied configuration")
	}
	reloaded := appcore.NewLibraryService(a.store, true)
	loaded, err := reloaded.Snapshot()
	if err != nil || !loaded.IsPinned(offlineID) {
		t.Fatal("pin not persisted", err)
	}
	tiles := a.quickTiles()
	if len(tiles) != 2 {
		t.Fatal("duplicate/missing quick entries", len(tiles))
	}
	var offline *quickTile
	for i := range tiles {
		if tiles[i].label == a.cfg.Points[1].Name {
			offline = &tiles[i]
		}
	}
	if offline == nil || offline.action.label != "连接" {
		t.Fatal("offline pinned point has no connect action")
	}
	offline.open()
	if a.revealPointID != offlineID || a.editor.open {
		t.Fatal("quick entry did not locate point")
	}
	a.pinPoint(offlineID, false)
	if len(a.quickTiles()) != 1 || !a.librarySnapshot().IsPinned(onlineID) {
		t.Fatal("unpin affected other points")
	}
}

func TestPinButtonDoesNotOpenPointEditor(t *testing.T) {
	a := layoutApp(t)
	v, _ := a.mgr.View(a.cfg.Points[1].ID)
	tt := ui.NewTester(func(c *ui.Context) { a.pointCard(c, v) }, 880, 520)
	tt.Frame()
	if err := tt.Click("置顶 " + v.Name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.editor.open || !a.librarySnapshot().IsPinned(v.ID) {
		t.Fatal("pin click also edited point or failed persistence")
	}
	if _, ok := tt.Find("取消置顶 " + v.Name); !ok {
		t.Fatal("pin state not reflected")
	}
}
