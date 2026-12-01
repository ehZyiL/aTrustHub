// Package library owns portable user records and their device-local bindings.
// It never changes network configuration or starts a connection.
package library

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
)

const (
	SchemaVersion = 1
	FileName      = "user-library.json"
	MaxSites      = 1000
	MaxRecents    = 100
	MaxBytes      = 4 << 20
	MaxURLBytes   = 4096
	MaxNameRunes  = 256
	// All counters must round-trip through JSON consumers using IEEE doubles.
	MaxCounter uint64 = 1<<53 - 1
)

var (
	ErrInvalid  = errors.New("invalid user library data")
	ErrVersion  = errors.New("unsupported user library schema")
	ErrConflict = errors.New("user library revision conflict")
	ErrLimit    = errors.New("user library capacity exceeded")
	ErrDeleted  = errors.New("user library entity was deleted")
	ErrNotFound = errors.New("user library entity not found")
)

type Stamp struct {
	Counter uint64 `json:"counter"`
	ActorID string `json:"actorId"`
}

type Site struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	PointRef  string `json:"pointRef,omitempty"`
	Favorite  bool   `json:"favorite"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
	Stamp     Stamp  `json:"stamp"`
}

type PointPreference struct {
	PointRef string `json:"pointRef"`
	Pinned   bool   `json:"pinned"`
	PinnedAt int64  `json:"pinnedAt"`
	Stamp    Stamp  `json:"stamp"`
}

type Tombstone struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	DeletedAt int64  `json:"deletedAt"`
	Stamp     Stamp  `json:"stamp"`
}

type Shared struct {
	Sites            []Site            `json:"sites"`
	PointPreferences []PointPreference `json:"pointPreferences"`
	Tombstones       []Tombstone       `json:"tombstones"`
}

type PointBinding struct {
	PointRef     string `json:"pointRef"`
	LocalPointID string `json:"localPointId,omitempty"`
	ProfileHash  string `json:"profileHash,omitempty"`
	ProfileStamp *Stamp `json:"profileStamp,omitempty"`
}

type LaunchBinding struct {
	SiteID     string `json:"siteId"`
	LocalAppID string `json:"localAppId"`
}

type Recent struct {
	ID           string `json:"id"`
	SiteID       string `json:"siteId,omitempty"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	PointRef     string `json:"pointRef,omitempty"`
	LastOpenedAt int64  `json:"lastOpenedAt"`
	ActionID     string `json:"actionId"`
}

type MigrationIssue struct {
	SourceID string `json:"sourceId"`
	Code     string `json:"code"`
}

type Migration struct {
	SourceHash string           `json:"sourceHash"`
	SourceIDs  []string         `json:"sourceIds"`
	Issues     []MigrationIssue `json:"issues,omitempty"`
}

type Local struct {
	ActorID        string               `json:"actorId"`
	NextCounter    uint64               `json:"nextCounter"`
	PointBindings  []PointBinding       `json:"pointBindings"`
	LaunchBindings []LaunchBinding      `json:"launchBindings"`
	Recents        []Recent             `json:"recents"`
	Migrations     map[string]Migration `json:"migrations"`
}

type Document struct {
	SchemaVersion int    `json:"schemaVersion"`
	Revision      uint64 `json:"revision"`
	Shared        Shared `json:"shared"`
	Local         Local  `json:"local"`
}

func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func New() (Document, error) {
	id, err := NewID()
	if err != nil {
		return Document{}, err
	}
	return Document{SchemaVersion: SchemaVersion, Revision: 1,
		Shared: Shared{Sites: []Site{}, PointPreferences: []PointPreference{}, Tombstones: []Tombstone{}},
		Local:  Local{ActorID: id, NextCounter: 1, PointBindings: []PointBinding{}, LaunchBindings: []LaunchBinding{}, Recents: []Recent{}, Migrations: map[string]Migration{}}}, nil
}

func (d Document) Clone() Document {
	d.Shared.Sites = slices.Clone(d.Shared.Sites)
	d.Shared.PointPreferences = slices.Clone(d.Shared.PointPreferences)
	d.Shared.Tombstones = slices.Clone(d.Shared.Tombstones)
	d.Local.PointBindings = slices.Clone(d.Local.PointBindings)
	for i, b := range d.Local.PointBindings {
		if b.ProfileStamp != nil {
			s := *b.ProfileStamp
			d.Local.PointBindings[i].ProfileStamp = &s
		}
	}
	d.Local.LaunchBindings = slices.Clone(d.Local.LaunchBindings)
	d.Local.Recents = slices.Clone(d.Local.Recents)
	d.Local.Migrations = maps.Clone(d.Local.Migrations)
	for k, m := range d.Local.Migrations {
		m.SourceIDs = slices.Clone(m.SourceIDs)
		m.Issues = slices.Clone(m.Issues)
		d.Local.Migrations[k] = m
	}
	return d
}

func (d *Document) stamp() (Stamp, error) {
	if d.Local.NextCounter == 0 || d.Local.NextCounter >= MaxCounter {
		return Stamp{}, ErrLimit
	}
	s := Stamp{Counter: d.Local.NextCounter, ActorID: d.Local.ActorID}
	d.Local.NextCounter++
	return s, nil
}

func (d Document) PointRef(localID string) string {
	if localID == "" {
		return ""
	}
	for _, b := range d.Local.PointBindings {
		if b.LocalPointID == localID {
			return b.PointRef
		}
	}
	return ""
}

func (d Document) LocalPointID(ref string) string {
	for _, b := range d.Local.PointBindings {
		if b.PointRef == ref {
			return b.LocalPointID
		}
	}
	return ""
}

func (d Document) Site(id string) (Site, bool) {
	for _, s := range d.Shared.Sites {
		if s.ID == id {
			return s, true
		}
	}
	return Site{}, false
}

func (d Document) IsPinned(localID string) bool {
	ref := d.PointRef(localID)
	for _, p := range d.Shared.PointPreferences {
		if p.PointRef == ref {
			return p.Pinned
		}
	}
	return false
}
