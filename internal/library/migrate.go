package library

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/ehzyil/connect-hub/internal/model"
)

const (
	AndroidMigration = "android-sites-v1"
	DesktopMigration = "desktop-browser-projects-v1"
)

type LegacySite struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	PointID    string `json:"pointId"`
	Favorite   *bool  `json:"favorite,omitempty"`
	LastOpened int64  `json:"lastOpened,omitempty"`
}

// LegacyAndroid matches the old website-shortcuts file. PinnedPoint is the
// single explicitly copied preference, never a dump of SharedPreferences.
type LegacyAndroid struct {
	Schema      int          `json:"schema"`
	Sites       []LegacySite `json:"sites"`
	PinnedPoint string       `json:"pinnedPoint,omitempty"`
}

func sourceHash(value any) string {
	data, _ := json.Marshal(value)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// ImportAndroid is all-or-nothing: an invalid favorite never disappears behind
// a successful migration marker. The original files remain the host's backup.
// A completed marker takes precedence over changed legacy data on downgrade.
func (s *Store) ImportAndroid(expected uint64, source LegacyAndroid) (Document, error) {
	return s.Commit(expected, func(d *Document) error { return d.ImportAndroid(source) })
}

func (d *Document) ImportAndroid(source LegacyAndroid) error {
	if _, done := d.Local.Migrations[AndroidMigration]; done {
		return nil
	}
	if source.Schema != 1 {
		return ErrVersion
	}
	if len(source.Sites) > 100 {
		return ErrLimit
	}
	if !validRef(source.PinnedPoint) {
		return ErrInvalid
	}
	migration := Migration{SourceHash: sourceHash(source), SourceIDs: []string{}}
	seen := map[string]bool{}
	for _, legacy := range source.Sites {
		if !ValidID(legacy.ID) || !validRef(legacy.PointID) || !validName(legacy.Name) || !validTime(legacy.LastOpened) || seen[legacy.ID] {
			return ErrInvalid
		}
		seen[legacy.ID] = true
		u, err := NormalizeURL(legacy.URL)
		if err != nil {
			return err
		}
		ref, err := d.EnsurePoint(legacy.PointID)
		if err != nil {
			return err
		}
		favorite := legacy.Favorite == nil || *legacy.Favorite
		if favorite {
			if d.deleted(legacy.ID) {
				return ErrDeleted
			}
			if _, found := d.Site(legacy.ID); found {
				return ErrConflict
			}
			if len(d.Shared.Sites) >= MaxSites {
				return ErrLimit
			}
			stamp, err := d.stamp()
			if err != nil {
				return err
			}
			// The legacy schema has no creation/edit time; zero means unknown.
			d.Shared.Sites = append(d.Shared.Sites, Site{ID: legacy.ID, Name: legacy.Name, URL: u, PointRef: ref, Favorite: true, Stamp: stamp})
		}
		if legacy.LastOpened > 0 || !favorite {
			m := Mutation{URL: u, Name: legacy.Name, PointRef: ref, ActionID: legacy.ID, OpenedAt: legacy.LastOpened}
			if favorite {
				m.SiteID = legacy.ID
			}
			if err := d.opened(m); err != nil {
				return err
			}
			for i := range d.Local.Recents {
				if d.Local.Recents[i].ActionID == legacy.ID {
					d.Local.Recents[i].ID = legacy.ID
				}
			}
		}
		migration.SourceIDs = append(migration.SourceIDs, legacy.ID)
	}
	if source.PinnedPoint != "" {
		ref, err := d.EnsurePoint(source.PinnedPoint)
		if err != nil {
			return err
		}
		if err := d.pin(ref, true, 0); err != nil {
			return err
		}
	}
	d.sortRecents()
	if d.Local.Migrations == nil {
		d.Local.Migrations = map[string]Migration{}
	}
	d.Local.Migrations[AndroidMigration] = migration
	return nil
}

func (s *Store) ImportDesktop(expected uint64, cfg model.Config) (Document, error) {
	return s.Commit(expected, func(d *Document) error { return d.ImportDesktop(cfg) })
}

func (d *Document) ImportDesktop(cfg model.Config) error {
	if _, done := d.Local.Migrations[DesktopMigration]; done {
		return nil
	}
	// Hash only the migration's whitelisted input, not executable paths/args.
	type sourceItem struct{ ID, Name, URL, PointID string }
	source := []sourceItem{}
	for _, a := range cfg.LocalApps {
		if a.Mode == model.LocalAppBrowser {
			source = append(source, sourceItem{a.ID, a.Name, a.URL, a.PointID})
		}
	}
	migration := Migration{SourceHash: sourceHash(source), SourceIDs: []string{}}
	for _, a := range source {
		if !ValidID(a.ID) {
			return ErrInvalid
		}
		migration.SourceIDs = append(migration.SourceIDs, a.ID)
		u, err := NormalizeURL(a.URL)
		if err != nil {
			migration.Issues = append(migration.Issues, MigrationIssue{SourceID: a.ID, Code: "not_web_url"})
			continue
		}
		if !validName(a.Name) || !validRef(a.PointID) {
			migration.Issues = append(migration.Issues, MigrationIssue{SourceID: a.ID, Code: "invalid_metadata"})
			continue
		}
		ref, err := d.EnsurePoint(a.PointID)
		if err != nil {
			return err
		}
		id := ""
		for _, site := range d.Shared.Sites {
			if site.URL == u && site.PointRef == ref {
				id = site.ID
				break
			}
		}
		if id == "" {
			id, err = NewID()
			if err != nil {
				return err
			}
			if err := d.upsert(Mutation{ID: id, Name: a.Name, URL: u, PointRef: ref, Favorite: true}, 0); err != nil {
				return err
			}
		}
		d.Local.LaunchBindings = append(d.Local.LaunchBindings, LaunchBinding{SiteID: id, LocalAppID: a.ID})
	}
	if d.Local.Migrations == nil {
		d.Local.Migrations = map[string]Migration{}
	}
	d.Local.Migrations[DesktopMigration] = migration
	return nil
}

// PruneLocalBindings removes only associations to absent local objects. Shared
// bookmarks/preferences survive a device-local point or launcher deletion.
func (d *Document) PruneLocalBindings(cfg model.Config) {
	for i := range d.Local.PointBindings {
		b := &d.Local.PointBindings[i]
		if b.LocalPointID != "" && cfg.Find(b.LocalPointID) == nil {
			b.LocalPointID, b.ProfileHash, b.ProfileStamp = "", "", nil
		}
	}
	d.Local.LaunchBindings = slices.DeleteFunc(d.Local.LaunchBindings, func(b LaunchBinding) bool { return cfg.FindLocalApp(b.LocalAppID) == nil })
}
