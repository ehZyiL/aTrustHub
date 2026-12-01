package library

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func newDocument(t *testing.T) Document {
	t.Helper()
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func apply(t *testing.T, d *Document, m Mutation, now int64) {
	t.Helper()
	if err := d.Apply(m, now); err != nil {
		t.Fatal(err)
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestURLContract(t *testing.T) {
	data, err := os.ReadFile("testdata/url-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input  string `json:"input"`
		Output string `json:"output"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Input, func(t *testing.T) {
			got, err := NormalizeURL(c.Input)
			if c.Output == "" {
				if err == nil {
					t.Fatalf("accepted %q", got)
				}
				return
			}
			if err != nil || got != c.Output {
				t.Fatalf("got %q, %v; want %q", got, err, c.Output)
			}
		})
	}
	if _, err := NormalizeURL("https://host/" + strings.Repeat("x", MaxURLBytes)); err == nil {
		t.Fatal("oversized URL")
	}
	if PublishedWebURL("db.internal:5432", "192.0.2.1") != "" {
		t.Fatal("guessed a website from a network target")
	}
}

func TestLibraryRecordSemantics(t *testing.T) {
	d := newDocument(t)
	ref, err := d.EnsurePoint("local-point")
	if err != nil {
		t.Fatal(err)
	}
	apply(t, &d, Mutation{Operation: "site.upsert", ID: "saved", Name: "门户", URL: "HTTPS://PORTAL.TEST:443", PointRef: ref, Favorite: true}, 100)
	apply(t, &d, Mutation{Operation: "point.pin", LocalPointID: "local-point", Pinned: true}, 101)
	apply(t, &d, Mutation{Operation: "recent.opened", ActionID: "open-1", URL: "https://portal.test/", PointRef: ref, OpenedAt: 102}, 102)
	if d.Local.Recents[0].SiteID != "saved" || !d.IsPinned("local-point") {
		t.Fatal(d)
	}
	before := d.Clone()
	apply(t, &d, Mutation{Operation: "recent.opened", ActionID: "open-1", URL: "https://portal.test/", PointRef: ref, OpenedAt: 102}, 104)
	if !reflect.DeepEqual(before, d) {
		t.Fatal("retry was not idempotent")
	}
	apply(t, &d, Mutation{Operation: "site.upsert", ID: "saved", Name: "门户", URL: "https://portal.test/", PointRef: ref, Favorite: false}, 105)
	if len(d.Shared.Sites) != 1 || len(d.Local.Recents) != 1 {
		t.Fatal("unfavorite removed data")
	}
	apply(t, &d, Mutation{Operation: "recent.clear"}, 106)
	if len(d.Shared.Sites) != 1 || len(d.Local.Recents) != 0 || !d.IsPinned("local-point") {
		t.Fatal("clear removed shared records")
	}
	apply(t, &d, Mutation{Operation: "recent.opened", ActionID: "open-2", URL: "https://temporary.test/", OpenedAt: 107}, 107)
	if len(d.Shared.Sites) != 1 || d.Local.Recents[0].SiteID != "" {
		t.Fatal("temporary launch became a shared site")
	}
	apply(t, &d, Mutation{Operation: "site.delete", ID: "saved"}, 108)
	if len(d.Shared.Tombstones) != 1 {
		t.Fatal("missing deletion")
	}
	if err := d.Apply(Mutation{Operation: "site.upsert", ID: "saved", URL: "https://portal.test/"}, 109); !errors.Is(err, ErrDeleted) {
		t.Fatalf("resurrected record: %v", err)
	}
}

func TestRecentBoundAndPointIdentity(t *testing.T) {
	d := newDocument(t)
	for i := range MaxRecents + 3 {
		apply(t, &d, Mutation{Operation: "recent.opened", ActionID: fmt.Sprintf("open-%d", i), URL: fmt.Sprintf("https://host.test/%d", i), OpenedAt: int64(i + 1)}, int64(i+1))
	}
	if len(d.Local.Recents) != MaxRecents || d.Local.Recents[0].LastOpenedAt != 103 || d.Local.Recents[99].LastOpenedAt != 4 {
		t.Fatal("wrong eviction order")
	}
	apply(t, &d, Mutation{Operation: "site.upsert", ID: "one", URL: "https://host.test/", PointRef: "point-one"}, 105)
	apply(t, &d, Mutation{Operation: "site.upsert", ID: "two", URL: "https://host.test/", PointRef: "point-two"}, 105)
	if len(d.Shared.Sites) != 2 {
		t.Fatal("merged different point identities")
	}
}

func TestStoreFailureAndRevision(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	bytesBefore, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	s.write = func(string, []byte) error { return syscall.ENOSPC }
	_, err = s.Mutate(before.Revision, Mutation{Operation: "site.upsert", ID: "saved", URL: "portal.test"})
	if !errors.Is(err, syscall.ENOSPC) || !reflect.DeepEqual(before, s.Snapshot()) {
		t.Fatal("failed save published state", err)
	}
	bytesAfter, _ := os.ReadFile(filepath.Join(dir, FileName))
	if !bytes.Equal(bytesBefore, bytesAfter) {
		t.Fatal("failed save replaced file")
	}
	s.write = writeAtomic
	after, err := s.Mutate(before.Revision, Mutation{Operation: "site.upsert", ID: "saved", URL: "portal.test"})
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision+1 {
		t.Fatal("revision not persisted")
	}
	_, err = s.Mutate(before.Revision, Mutation{Operation: "site.delete", ID: "saved"})
	if !errors.Is(err, ErrConflict) {
		t.Fatal("stale edit accepted")
	}
	reopened, err := Open(dir)
	if err != nil || !reflect.DeepEqual(after, reopened.Snapshot()) {
		t.Fatal("restart lost committed data", err)
	}
	copy := s.Snapshot()
	copy.Shared.Sites[0].Name = "changed"
	if s.Snapshot().Shared.Sites[0].Name == "changed" {
		t.Fatal("snapshot aliases store")
	}
}

func TestCorruptAndUnknownFileNeverReplaced(t *testing.T) {
	base, _ := encode(newDocument(t))
	for name, data := range map[string][]byte{
		"empty": {}, "corrupt": []byte("{"),
		"future":    bytes.Replace(base, []byte(`"schemaVersion": 1`), []byte(`"schemaVersion": 2`), 1),
		"unknown":   bytes.Replace(base, []byte(`"revision": 1`), []byte(`"revision": 1, "futureField": true`), 1),
		"duplicate": bytes.Replace(base, []byte(`"revision": 1`), []byte(`"revision": 1, "revision": 2`), 1),
		"oversized": bytes.Repeat([]byte(" "), MaxBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, FileName)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(dir); err == nil {
				t.Fatal("invalid document accepted")
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(data, after) {
				t.Fatal("invalid source overwritten")
			}
		})
	}
}

func TestConcurrentCommandsAndReadIsolation(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Mutate(0, Mutation{Operation: "site.upsert", ID: fmt.Sprintf("site-%d", i), URL: fmt.Sprintf("https://host.test/%d", i)}); err != nil {
				t.Error(err)
			}
			if err := s.Snapshot().Validate(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(s.Snapshot().Shared.Sites) != 24 {
		t.Fatal("lost concurrent update")
	}
}

func TestMergeLawsAndDeletion(t *testing.T) {
	seed := newDocument(t)
	apply(t, &seed, Mutation{Operation: "site.upsert", ID: "site", URL: "https://host.test/", Name: "original"}, 1)
	a, b, c := seed.Clone(), seed.Clone(), seed.Clone()
	b.Local.ActorID, c.Local.ActorID = "actor-b", "actor-c"
	apply(t, &a, Mutation{Operation: "site.upsert", ID: "site", URL: "https://host.test/", Name: "a"}, 2)
	apply(t, &b, Mutation{Operation: "site.upsert", ID: "site", URL: "https://host.test/", Name: "b"}, 9)
	apply(t, &c, Mutation{Operation: "site.delete", ID: "site"}, 3)
	merge := func(x, y Shared) Shared {
		t.Helper()
		r, err := Merge(x, y)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if !reflect.DeepEqual(merge(a.Shared, b.Shared), merge(b.Shared, a.Shared)) {
		t.Fatal("not commutative")
	}
	if !reflect.DeepEqual(merge(merge(a.Shared, b.Shared), c.Shared), merge(a.Shared, merge(b.Shared, c.Shared))) {
		t.Fatal("not associative")
	}
	merged := merge(a.Shared, c.Shared)
	if len(merged.Sites) != 0 || len(merged.Tombstones) != 1 || !reflect.DeepEqual(merged, merge(merged, merged)) {
		t.Fatal("deletion/idempotence failed")
	}
	if err := b.MergeShared(c.Shared); err != nil {
		t.Fatal(err)
	}
	if b.Local.NextCounter <= c.Shared.Tombstones[0].Stamp.Counter {
		t.Fatal("remote counter not absorbed")
	}
}
