package library

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
)

func CompareStamp(a, b Stamp) int {
	if n := cmp.Compare(a.Counter, b.Counter); n != 0 {
		return n
	}
	return cmp.Compare(a.ActorID, b.ActorID)
}

// chooseRecord also resolves malformed peers that reuse a stamp for different
// contents. A deterministic tie-break preserves commutativity/associativity.
func chooseRecord[T any](a, b T, as, bs Stamp) T {
	n := CompareStamp(as, bs)
	if n == 0 {
		aa, _ := json.Marshal(a)
		bb, _ := json.Marshal(b)
		n = bytes.Compare(aa, bb)
	}
	if n >= 0 {
		return a
	}
	return b
}

// Merge is pure. Deletion dominates every live version of the same ID, even a
// later edit from a device that missed the deletion. Restore uses a fresh ID.
// Different IDs sharing a URL remain separate records, never guessed identities.
func Merge(a, b Shared) (Shared, error) {
	if err := a.Validate(); err != nil {
		return Shared{}, err
	}
	if err := b.Validate(); err != nil {
		return Shared{}, err
	}
	sites, pins, deleted := map[string]Site{}, map[string]PointPreference{}, map[string]Tombstone{}
	for _, source := range []Shared{a, b} {
		for _, s := range source.Sites {
			if old, ok := sites[s.ID]; ok {
				s = chooseRecord(old, s, old.Stamp, s.Stamp)
			}
			sites[s.ID] = s
		}
		for _, p := range source.PointPreferences {
			if old, ok := pins[p.PointRef]; ok {
				p = chooseRecord(old, p, old.Stamp, p.Stamp)
			}
			pins[p.PointRef] = p
		}
		for _, t := range source.Tombstones {
			if old, ok := deleted[t.ID]; ok {
				t = chooseRecord(old, t, old.Stamp, t.Stamp)
			}
			deleted[t.ID] = t
		}
	}
	out := Shared{Sites: []Site{}, PointPreferences: []PointPreference{}, Tombstones: []Tombstone{}}
	for id, s := range sites {
		if _, gone := deleted[id]; !gone {
			out.Sites = append(out.Sites, s)
		}
	}
	for _, p := range pins {
		out.PointPreferences = append(out.PointPreferences, p)
	}
	for _, t := range deleted {
		out.Tombstones = append(out.Tombstones, t)
	}
	slices.SortFunc(out.Sites, func(a, b Site) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(out.PointPreferences, func(a, b PointPreference) int { return cmp.Compare(a.PointRef, b.PointRef) })
	slices.SortFunc(out.Tombstones, func(a, b Tombstone) int { return cmp.Compare(a.ID, b.ID) })
	return out, out.Validate()
}

func maxSharedCounter(s Shared) uint64 {
	var n uint64
	for _, v := range s.Sites {
		n = max(n, v.Stamp.Counter)
	}
	for _, v := range s.PointPreferences {
		n = max(n, v.Stamp.Counter)
	}
	for _, v := range s.Tombstones {
		n = max(n, v.Stamp.Counter)
	}
	return n
}

func (d *Document) MergeShared(remote Shared) error {
	merged, err := Merge(d.Shared, remote)
	if err != nil {
		return err
	}
	d.Local.NextCounter = max(d.Local.NextCounter, maxSharedCounter(remote)+1)
	d.Shared = merged
	d.Local.LaunchBindings = slices.DeleteFunc(d.Local.LaunchBindings, func(b LaunchBinding) bool { _, ok := d.Site(b.SiteID); return !ok })
	d.Local.Recents = slices.DeleteFunc(d.Local.Recents, func(r Recent) bool { return r.SiteID != "" && d.deleted(r.SiteID) })
	for i := range d.Local.Recents {
		r := &d.Local.Recents[i]
		if r.SiteID == "" {
			continue
		}
		s, ok := d.Site(r.SiteID)
		if !ok || s.URL != r.URL || s.PointRef != r.PointRef {
			r.SiteID = ""
		}
	}
	return nil
}
