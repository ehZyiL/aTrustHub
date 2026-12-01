package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
)

func TestAndroidMigrationRetainsIdentityHistoryAndPin(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	no := false
	source := LegacyAndroid{Schema: 1, PinnedPoint: "vpn-old", Sites: []LegacySite{
		{ID: "6889ee89-6141-4e5c-81b3-b77f15e257d9", Name: "门户", URL: "https://portal.test", PointID: "vpn-old", LastOpened: 1796054400000},
		{ID: "recent-only", Name: "临时", URL: "https://temp.test/", Favorite: &no, LastOpened: 123},
	}}
	d, err := s.ImportAndroid(1, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Shared.Sites) != 1 || len(d.Local.Recents) != 2 || d.Shared.Sites[0].ID != source.Sites[0].ID || !d.IsPinned("vpn-old") {
		t.Fatal(d)
	}
	if d.Shared.Sites[0].CreatedAt != 0 || d.Local.Recents[0].LastOpenedAt != source.Sites[0].LastOpened || d.Local.Recents[0].ID != source.Sites[0].ID {
		t.Fatal("fabricated/lost timestamps or identity")
	}
	ref := d.Shared.Sites[0].PointRef
	// The old point is absent from current config. Preserve its portable
	// identity but never silently bind the website to an arbitrary new point.
	d, err = s.Commit(d.Revision, func(d *Document) error { d.PruneLocalBindings(model.Config{}); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if d.LocalPointID(ref) != "" || len(d.Shared.Sites) != 1 {
		t.Fatal("orphan handling lost site")
	}
	source.Sites[0].Name = "stale downgrade edit"
	after, err := s.ImportAndroid(d.Revision, source)
	if err != nil || !reflect.DeepEqual(d, after) {
		t.Fatal("reimport overwrote new library", err)
	}
}

func TestAndroidMigrationFailureLeavesNoMarkerOrPartialData(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := LegacyAndroid{Schema: 1, Sites: []LegacySite{{ID: "valid", URL: "portal.test"}, {ID: "invalid", URL: "ftp://file.test"}}}
	before := s.Snapshot()
	if _, err := s.ImportAndroid(1, source); err == nil {
		t.Fatal("invalid migration passed")
	}
	if !reflect.DeepEqual(before, s.Snapshot()) {
		t.Fatal("partial migration published")
	}
	source.Sites = source.Sites[:1]
	s.write = func(string, []byte) error { return syscall.ENOSPC }
	if _, err := s.ImportAndroid(1, source); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, s.Snapshot()) {
		t.Fatal("marker survived failed save")
	}
	s.write = writeAtomic
	d, err := s.ImportAndroid(1, source)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := s.ImportAndroid(d.Revision, source)
	if err != nil || !reflect.DeepEqual(d, retry) {
		t.Fatal("lost response retry duplicated migration", err)
	}
}

func TestMigratedEquivalentURLsRemainIndividuallyEditable(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.ImportAndroid(1, LegacyAndroid{Schema: 1, Sites: []LegacySite{
		{ID: "first", Name: "First", URL: "https://portal.test", PointID: "point"},
		{ID: "second", Name: "Second", URL: "https://PORTAL.test:443/", PointID: "point"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	ref := d.PointRef("point")
	d, err = s.Mutate(d.Revision, Mutation{Operation: "site.upsert", ID: "first", Name: "Renamed", URL: "https://portal.test/", PointRef: ref})
	if err != nil {
		t.Fatal("cannot edit a migrated duplicate by identity", err)
	}
	first, _ := d.Site("first")
	second, _ := d.Site("second")
	if first.Name != "Renamed" || first.Favorite || second.Name != "Second" || !second.Favorite || len(d.Shared.Sites) != 2 {
		t.Fatal("editing one identity modified its peer", d.Shared.Sites)
	}
	if _, err := s.Mutate(d.Revision, Mutation{Operation: "site.upsert", ID: "new", Name: "Duplicate", URL: first.URL, PointRef: ref}); !errors.Is(err, ErrConflict) {
		t.Fatal("new duplicate was accepted", err)
	}
	if _, err := s.Mutate(d.Revision, Mutation{Operation: "site.upsert", URL: first.URL, PointRef: ref}); !errors.Is(err, ErrConflict) {
		t.Fatal("ambiguous implicit update picked an identity", err)
	}
	d, err = s.Mutate(d.Revision, Mutation{Operation: "site.upsert", ID: "third", Name: "Third", URL: "https://other.test/", PointRef: ref})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mutate(d.Revision, Mutation{Operation: "site.upsert", ID: "third", URL: first.URL, PointRef: ref}); !errors.Is(err, ErrConflict) {
		t.Fatal("changing a target created a duplicate", err)
	}
}

func TestDesktopMigrationPreservesProjectsAndMultipleLaunchers(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := model.Config{LocalApps: []model.LocalApp{
		{ID: "browser-a", Name: "门户 A", Mode: model.LocalAppBrowser, PointID: "point", URL: "https://portal.test", Executable: "/custom/browser"},
		{ID: "browser-b", Name: "门户 B", Mode: model.LocalAppBrowser, PointID: "point", URL: "https://PORTAL.test:443/", WorkDir: "/custom/work"},
		{ID: "blank", Name: "空白页", Mode: model.LocalAppBrowser, URL: "about:blank", PointID: "point"},
		{ID: "database", Name: "数据库", Mode: model.LocalAppTCPForward, RemoteAddress: "db.test:5432", PointID: "point"},
	}}
	before := cfg.Clone()
	d, err := s.ImportDesktop(1, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, cfg) {
		t.Fatal("migration modified source configuration")
	}
	if len(d.Shared.Sites) != 1 || len(d.Local.LaunchBindings) != 2 || len(d.Local.Recents) != 0 {
		t.Fatal(d)
	}
	if len(d.Local.Migrations[DesktopMigration].Issues) != 1 {
		t.Fatal("missing skip report")
	}
	data, err := os.ReadFile(filepath.Join(s.path))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "/custom/") || strings.Contains(string(data), "db.test") {
		t.Fatal("device launch configuration leaked into library")
	}
	cfg.LocalApps = nil
	d, err = s.Commit(d.Revision, func(d *Document) error { d.PruneLocalBindings(cfg); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Local.LaunchBindings) != 0 || len(d.Shared.Sites) != 1 {
		t.Fatal("local deletion deleted shared bookmark")
	}
}

func TestPageByteLimitAndRevision(t *testing.T) {
	d := newDocument(t)
	for i := range 64 {
		apply(t, &d, Mutation{Operation: "site.upsert", ID: fmt.Sprintf("site-%d", i), Name: strings.Repeat("名", 256), URL: "https://host.test/?q=" + strings.Repeat("&", 3500) + fmt.Sprint(i)}, 1)
	}
	seen, cursor := 0, 0
	for {
		page, err := d.Page(PageRequest{Collection: "sites", Cursor: cursor, Revision: d.Revision, Limit: 64})
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(page)
		if len(data) > MaxPageBytes || len(page.Entries) == 0 {
			t.Fatal("unbounded or nonprogressing page")
		}
		seen += len(page.Entries)
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if seen != 64 {
		t.Fatal("page lost entries", seen)
	}
	if _, err := d.Page(PageRequest{Collection: "sites", Cursor: 1}); !errors.Is(err, ErrConflict) {
		t.Fatal("unversioned continuation")
	}
	if _, err := d.Page(PageRequest{Collection: "sites", Revision: d.Revision + 1}); !errors.Is(err, ErrConflict) {
		t.Fatal("stale continuation")
	}
}

func TestLibraryFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/user-library-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if d.Shared.Sites[0].Name != "工作门户" || !d.IsPinned("local-desktop-point") || d.Local.Recents[0].SiteID != d.Shared.Sites[0].ID {
		t.Fatal("fixture relation failed")
	}
	encoded, err := encode(d)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip, err := Decode(encoded)
	if err != nil || !reflect.DeepEqual(d, roundTrip) {
		t.Fatal("fixture round-trip lost fields", err)
	}
}
