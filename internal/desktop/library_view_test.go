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
	countPoints := func(name string) (int, *quickTile) {
		count := 0
		var found *quickTile
		for i := range tiles {
			if tiles[i].label == name {
				count++
				found = &tiles[i]
			}
		}
		return count, found
	}
	onlineName, offlineName := a.cfg.Points[0].Name, a.cfg.Points[1].Name
	if n, _ := countPoints(onlineName); n != 1 {
		t.Fatalf("online quick entry count = %d, want 1", n)
	}
	if n, offline := countPoints(offlineName); n != 1 || offline == nil {
		t.Fatalf("offline pinned quick entry count = %d, want 1", n)
	} else {
		if offline.action.label == "连接" || offline.action.label == "断开" {
			t.Fatal("quick entry should not duplicate connect/disconnect actions")
		}
		offline.open()
	}
	if a.revealPointID != offlineID || a.editor.open {
		t.Fatal("quick entry did not locate point")
	}
	a.pinPoint(offlineID, false)
	tiles = a.quickTiles()
	if n, _ := countPoints(offlineName); n != 0 {
		t.Fatalf("unpinned offline quick entry count = %d, want 0", n)
	}
	if n, _ := countPoints(onlineName); n != 1 || !a.librarySnapshot().IsPinned(onlineID) {
		t.Fatal("unpin affected other points")
	}
}

func TestPinMenuDoesNotOpenPointEditor(t *testing.T) {
	a := layoutApp(t)
	v, _ := a.mgr.View(a.cfg.Points[1].ID)
	tt := ui.NewTester(func(c *ui.Context) { a.pointCard(c, v) }, 880, 520)
	tt.Frame()
	if _, ok := tt.Find("置顶 " + v.Name); ok {
		t.Fatal("置顶不应作为行内常驻按钮")
	}
	if err := tt.Click("更多操作 " + v.Name); err != nil {
		t.Fatalf("打开更多菜单：%v", err)
	}
	if err := tt.Click("置顶"); err != nil {
		t.Fatalf("点击置顶：%v", err)
	}
	tt.Frame()
	if a.editor.open || !a.librarySnapshot().IsPinned(v.ID) {
		t.Fatal("pin click also edited point or failed persistence")
	}
	if err := tt.Click("更多操作 " + v.Name); err != nil {
		t.Fatalf("重新打开更多菜单：%v", err)
	}
	if _, ok := tt.Find("取消置顶"); !ok {
		t.Fatal("pin state not reflected")
	}
}
