package library

import (
	"cmp"
	"slices"
	"time"
)

// Mutation is an intent, never a replacement snapshot. Timestamps for history
// describe the successful launch; retaining them and ActionID makes retries
// harmless even after another browser action completes.
type Mutation struct {
	Operation    string `json:"operation"`
	ID           string `json:"id,omitempty"`
	Name         string `json:"name,omitempty"`
	URL          string `json:"url,omitempty"`
	PointRef     string `json:"pointRef,omitempty"`
	LocalPointID string `json:"localPointId,omitempty"`
	LocalAppID   string `json:"localAppId,omitempty"`
	Favorite     bool   `json:"favorite,omitempty"`
	Pinned       bool   `json:"pinned,omitempty"`
	SiteID       string `json:"siteId,omitempty"`
	ActionID     string `json:"actionId,omitempty"`
	OpenedAt     int64  `json:"openedAt,omitempty"`
}

func (s *Store) Mutate(expected uint64, m Mutation) (Document, error) {
	return s.Commit(expected, func(d *Document) error { return d.Apply(m, time.Now().UnixMilli()) })
}

func (d *Document) Apply(m Mutation, now int64) error {
	if !validTime(now) {
		return ErrInvalid
	}
	if m.LocalPointID != "" {
		ref := d.PointRef(m.LocalPointID)
		if ref == "" || (m.PointRef != "" && ref != m.PointRef) {
			return ErrNotFound
		}
		m.PointRef = ref
	}
	switch m.Operation {
	case "site.upsert":
		return d.upsert(m, now)
	case "site.delete":
		return d.deleteSite(m.ID, now)
	case "point.pin":
		return d.pin(m.PointRef, m.Pinned, now)
	case "recent.opened":
		return d.opened(m)
	case "recent.clear":
		d.Local.Recents = []Recent{}
		return nil
	case "launch.bind":
		if _, ok := d.Site(m.SiteID); !ok || !ValidID(m.LocalAppID) {
			return ErrNotFound
		}
		for i := range d.Local.LaunchBindings {
			if d.Local.LaunchBindings[i].LocalAppID == m.LocalAppID {
				d.Local.LaunchBindings[i].SiteID = m.SiteID
				return nil
			}
		}
		d.Local.LaunchBindings = append(d.Local.LaunchBindings, LaunchBinding{SiteID: m.SiteID, LocalAppID: m.LocalAppID})
		return nil
	default:
		return ErrInvalid
	}
}

func (d Document) deleted(id string) bool {
	return slices.ContainsFunc(d.Shared.Tombstones, func(t Tombstone) bool { return t.Kind == "site" && t.ID == id })
}

func (d *Document) upsert(m Mutation, now int64) error {
	u, err := NormalizeURL(m.URL)
	if err != nil {
		return err
	}
	name, err := cleanName(m.Name, u)
	if err != nil || !validRef(m.PointRef) || !validRef(m.ID) {
		return ErrInvalid
	}
	if d.deleted(m.ID) {
		return ErrDeleted
	}
	index := -1
	for i, s := range d.Shared.Sites {
		if m.ID != "" && s.ID == m.ID {
			index = i
		}
	}
	// Legacy migration and merges preserve distinct IDs even when their URLs
	// normalize to the same key. Editing that explicit record must remain
	// possible; creating a duplicate or moving onto another key is a conflict.
	unchangedKey := index >= 0 && d.Shared.Sites[index].URL == u && d.Shared.Sites[index].PointRef == m.PointRef
	for i, s := range d.Shared.Sites {
		if s.URL == u && s.PointRef == m.PointRef {
			if m.ID != "" && m.ID != s.ID {
				if unchangedKey {
					continue
				}
				return ErrConflict
			}
			index, m.ID = i, s.ID
		}
	}
	if index >= 0 {
		s := d.Shared.Sites[index]
		if s.Name == name && s.URL == u && s.PointRef == m.PointRef && s.Favorite == m.Favorite {
			return nil
		}
		stamp, err := d.stamp()
		if err != nil {
			return err
		}
		s.Name, s.URL, s.PointRef, s.Favorite, s.UpdatedAt, s.Stamp = name, u, m.PointRef, m.Favorite, now, stamp
		d.Shared.Sites[index] = s
		// Historical launches remain snapshots, not retroactive edits.
		for i := range d.Local.Recents {
			r := &d.Local.Recents[i]
			if r.SiteID == s.ID && (r.URL != s.URL || r.PointRef != s.PointRef) {
				r.SiteID = ""
			}
		}
		return nil
	}
	if len(d.Shared.Sites) >= MaxSites {
		return ErrLimit
	}
	if m.ID == "" {
		m.ID, err = NewID()
		if err != nil {
			return err
		}
	}
	stamp, err := d.stamp()
	if err != nil {
		return err
	}
	d.Shared.Sites = append(d.Shared.Sites, Site{ID: m.ID, Name: name, URL: u, PointRef: m.PointRef, Favorite: m.Favorite, CreatedAt: now, UpdatedAt: now, Stamp: stamp})
	for i := range d.Local.Recents {
		if d.Local.Recents[i].URL == u && d.Local.Recents[i].PointRef == m.PointRef {
			d.Local.Recents[i].SiteID = m.ID
		}
	}
	return nil
}

func (d *Document) deleteSite(id string, now int64) error {
	if !ValidID(id) {
		return ErrInvalid
	}
	if d.deleted(id) {
		return nil
	}
	if _, ok := d.Site(id); !ok {
		return ErrNotFound
	}
	stamp, err := d.stamp()
	if err != nil {
		return err
	}
	d.Shared.Sites = slices.DeleteFunc(d.Shared.Sites, func(s Site) bool { return s.ID == id })
	d.Shared.Tombstones = append(d.Shared.Tombstones, Tombstone{Kind: "site", ID: id, DeletedAt: now, Stamp: stamp})
	d.Local.LaunchBindings = slices.DeleteFunc(d.Local.LaunchBindings, func(b LaunchBinding) bool { return b.SiteID == id })
	d.Local.Recents = slices.DeleteFunc(d.Local.Recents, func(r Recent) bool { return r.SiteID == id })
	return nil
}

func (d *Document) pin(ref string, pinned bool, now int64) error {
	if !ValidID(ref) {
		return ErrInvalid
	}
	for i, p := range d.Shared.PointPreferences {
		if p.PointRef != ref {
			continue
		}
		if p.Pinned == pinned {
			return nil
		}
		s, err := d.stamp()
		if err != nil {
			return err
		}
		d.Shared.PointPreferences[i] = PointPreference{PointRef: ref, Pinned: pinned, PinnedAt: now, Stamp: s}
		return nil
	}
	s, err := d.stamp()
	if err != nil {
		return err
	}
	d.Shared.PointPreferences = append(d.Shared.PointPreferences, PointPreference{PointRef: ref, Pinned: pinned, PinnedAt: now, Stamp: s})
	return nil
}

func (d *Document) opened(m Mutation) error {
	if !ValidID(m.ActionID) || !validTime(m.OpenedAt) || !validRef(m.PointRef) {
		return ErrInvalid
	}
	u, err := NormalizeURL(m.URL)
	if err != nil {
		return err
	}
	name, err := cleanName(m.Name, u)
	if err != nil {
		return err
	}
	if m.SiteID != "" {
		s, ok := d.Site(m.SiteID)
		if !ok || s.URL != u || s.PointRef != m.PointRef {
			return ErrNotFound
		}
	} else {
		for _, s := range d.Shared.Sites {
			if s.URL == u && s.PointRef == m.PointRef {
				m.SiteID = s.ID
				break
			}
		}
	}
	for i, r := range d.Local.Recents {
		if r.ActionID == m.ActionID {
			return nil
		}
		if r.URL != u || r.PointRef != m.PointRef {
			continue
		}
		if r.LastOpenedAt > m.OpenedAt || (r.LastOpenedAt == m.OpenedAt && r.ActionID >= m.ActionID) {
			return nil
		}
		d.Local.Recents[i] = Recent{ID: r.ID, SiteID: m.SiteID, Name: name, URL: u, PointRef: m.PointRef, LastOpenedAt: m.OpenedAt, ActionID: m.ActionID}
		d.sortRecents()
		return nil
	}
	id, err := NewID()
	if err != nil {
		return err
	}
	d.Local.Recents = append(d.Local.Recents, Recent{ID: id, SiteID: m.SiteID, Name: name, URL: u, PointRef: m.PointRef, LastOpenedAt: m.OpenedAt, ActionID: m.ActionID})
	d.sortRecents()
	return nil
}

func (d *Document) sortRecents() {
	slices.SortFunc(d.Local.Recents, func(a, b Recent) int {
		if n := cmp.Compare(b.LastOpenedAt, a.LastOpenedAt); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
	if len(d.Local.Recents) > MaxRecents {
		d.Local.Recents = d.Local.Recents[:MaxRecents]
	}
}

// EnsurePoint creates an identity only for an explicitly supplied local ID.
// Reconciliation with the current config decides whether it is connectable.
func (d *Document) EnsurePoint(localID string) (string, error) {
	if localID == "" {
		return "", nil
	}
	if !ValidID(localID) {
		return "", ErrInvalid
	}
	if ref := d.PointRef(localID); ref != "" {
		return ref, nil
	}
	ref, err := NewID()
	if err != nil {
		return "", err
	}
	d.Local.PointBindings = append(d.Local.PointBindings, PointBinding{PointRef: ref, LocalPointID: localID})
	return ref, nil
}

// BindPoint never infers identity from name, server or account. Importers must
// supply an explicit association after selecting or creating a local point.
func (d *Document) BindPoint(ref, localID string) error {
	if !ValidID(ref) || !ValidID(localID) {
		return ErrInvalid
	}
	if old := d.PointRef(localID); old != "" && old != ref {
		return ErrConflict
	}
	for i, b := range d.Local.PointBindings {
		if b.PointRef == ref {
			if b.LocalPointID != "" && b.LocalPointID != localID {
				return ErrConflict
			}
			d.Local.PointBindings[i].LocalPointID = localID
			return nil
		}
	}
	d.Local.PointBindings = append(d.Local.PointBindings, PointBinding{PointRef: ref, LocalPointID: localID})
	return nil
}

// SetProfileHash runs after a successful config commit and before export. It
// does not make config+library a cross-file atomic transaction.
func (d *Document) SetProfileHash(localID, hash string) error {
	ref, err := d.EnsurePoint(localID)
	if err != nil {
		return err
	}
	for i := range d.Local.PointBindings {
		b := &d.Local.PointBindings[i]
		if b.PointRef != ref {
			continue
		}
		if b.ProfileHash == hash {
			return nil
		}
		s, err := d.stamp()
		if err != nil {
			return err
		}
		b.ProfileHash, b.ProfileStamp = hash, &s
		return nil
	}
	return ErrNotFound
}
