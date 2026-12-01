package library

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidID also accepts legacy UUIDs. New identifiers always contain 128 random
// bits; a caller must not manufacture portable IDs from names or local IDs.
func ValidID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func validStamp(s Stamp) bool { return s.Counter > 0 && s.Counter < MaxCounter && ValidID(s.ActorID) }
func validTime(t int64) bool  { return t >= 0 && uint64(t) <= MaxCounter }
func validName(s string) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxNameRunes {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func validRef(s string) bool { return s == "" || ValidID(s) }

func validateSite(s Site) bool {
	u, err := NormalizeURL(s.URL)
	return err == nil && u == s.URL && ValidID(s.ID) && validName(s.Name) && validRef(s.PointRef) && validTime(s.CreatedAt) && validTime(s.UpdatedAt) && validStamp(s.Stamp)
}

func (s Shared) Validate() error {
	if len(s.Sites) > MaxSites {
		return ErrLimit
	}
	sites, pins, deleted := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, v := range s.Sites {
		if !validateSite(v) || sites[v.ID] {
			return ErrInvalid
		}
		sites[v.ID] = true
	}
	for _, v := range s.PointPreferences {
		if !ValidID(v.PointRef) || !validStamp(v.Stamp) || !validTime(v.PinnedAt) || pins[v.PointRef] {
			return ErrInvalid
		}
		pins[v.PointRef] = true
	}
	for _, v := range s.Tombstones {
		if v.Kind != "site" || !ValidID(v.ID) || !validStamp(v.Stamp) || !validTime(v.DeletedAt) || deleted[v.ID] || sites[v.ID] {
			return ErrInvalid
		}
		deleted[v.ID] = true
	}
	return nil
}

func (d Document) Validate() error {
	if d.SchemaVersion != SchemaVersion {
		return ErrVersion
	}
	if d.Revision == 0 || d.Revision > MaxCounter || !ValidID(d.Local.ActorID) || d.Local.NextCounter == 0 || d.Local.NextCounter > MaxCounter {
		return ErrInvalid
	}
	if err := d.Shared.Validate(); err != nil {
		return err
	}
	maxStamp := maxSharedCounter(d.Shared)
	refs, localIDs := map[string]bool{}, map[string]bool{}
	for _, b := range d.Local.PointBindings {
		if !ValidID(b.PointRef) || !validRef(b.LocalPointID) || refs[b.PointRef] || (b.LocalPointID != "" && localIDs[b.LocalPointID]) {
			return ErrInvalid
		}
		if b.ProfileStamp != nil {
			if !validStamp(*b.ProfileStamp) {
				return ErrInvalid
			}
			maxStamp = max(maxStamp, b.ProfileStamp.Counter)
		}
		if (b.ProfileHash == "") != (b.ProfileStamp == nil) {
			return ErrInvalid
		}
		if b.ProfileHash != "" {
			if raw, err := hex.DecodeString(b.ProfileHash); err != nil || len(raw) != 32 {
				return ErrInvalid
			}
		}
		refs[b.PointRef], localIDs[b.LocalPointID] = true, true
	}
	if d.Local.NextCounter <= maxStamp {
		return ErrInvalid
	}
	sites := map[string]Site{}
	for _, s := range d.Shared.Sites {
		sites[s.ID] = s
	}
	launchers := map[string]bool{}
	for _, b := range d.Local.LaunchBindings {
		if _, ok := sites[b.SiteID]; !ok || !ValidID(b.LocalAppID) || launchers[b.LocalAppID] {
			return ErrInvalid
		}
		launchers[b.LocalAppID] = true
	}
	if len(d.Local.Recents) > MaxRecents {
		return ErrLimit
	}
	recentIDs, recentKeys := map[string]bool{}, map[string]bool{}
	for _, r := range d.Local.Recents {
		u, err := NormalizeURL(r.URL)
		key := siteKey(r.URL, r.PointRef)
		if err != nil || u != r.URL || !ValidID(r.ID) || !ValidID(r.ActionID) || !validName(r.Name) || !validRef(r.PointRef) || !validTime(r.LastOpenedAt) || recentIDs[r.ID] || recentKeys[key] {
			return ErrInvalid
		}
		if r.SiteID != "" {
			if s, ok := sites[r.SiteID]; !ok || siteKey(s.URL, s.PointRef) != key {
				return ErrInvalid
			}
		}
		recentIDs[r.ID], recentKeys[key] = true, true
	}
	for k, v := range d.Local.Migrations {
		if !ValidID(k) {
			return ErrInvalid
		}
		if hash, err := hex.DecodeString(v.SourceHash); err != nil || len(hash) != 32 {
			return ErrInvalid
		}
		for _, id := range v.SourceIDs {
			if !ValidID(id) {
				return ErrInvalid
			}
		}
		for _, issue := range v.Issues {
			if !validRef(issue.SourceID) || !ValidID(issue.Code) {
				return ErrInvalid
			}
		}
	}
	return nil
}

// Decode rejects unknown persistent fields and duplicate keys instead of
// silently losing them during a subsequent write by an older application.
func Decode(data []byte) (Document, error) {
	var d Document
	if len(data) == 0 || len(data) > MaxBytes {
		return d, ErrLimit
	}
	if !utf8.Valid(data) {
		return d, ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := uniqueJSON(decoder, 0); err != nil {
		return d, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return d, ErrInvalid
	}
	var version struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if json.Unmarshal(data, &version) != nil {
		return d, ErrInvalid
	}
	if version.SchemaVersion != SchemaVersion {
		return d, ErrVersion
	}
	decoder = json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&d); err != nil {
		return Document{}, ErrInvalid
	}
	if err := d.Validate(); err != nil {
		return Document{}, err
	}
	return d, nil
}

func uniqueJSON(d *json.Decoder, depth int) error {
	if depth > 32 {
		return ErrInvalid
	}
	token, err := d.Token()
	if err != nil {
		return ErrInvalid
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return ErrInvalid
			}
			seen[name] = true
			if err := uniqueJSON(d, depth+1); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := uniqueJSON(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return ErrInvalid
	}
	end, err := d.Token()
	if err != nil || (delim == '{' && end != json.Delim('}')) || (delim == '[' && end != json.Delim(']')) {
		return ErrInvalid
	}
	return nil
}

// DecodeValue shares the bounded, strict JSON grammar with offline portable
// projections, which are files rather than 2 MiB IPC objects.
func DecodeValue(data []byte, target any) error {
	if len(data) == 0 || len(data) > MaxBytes {
		return ErrLimit
	}
	if !utf8.Valid(data) {
		return ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := uniqueJSON(decoder, 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return ErrInvalid
	}
	decoder = json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return ErrInvalid
	}
	return nil
}

func encode(d Document) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode user library: %w", err)
	}
	if len(data)+1 > MaxBytes {
		return nil, ErrLimit
	}
	return append(data, '\n'), nil
}

func siteKey(url, ref string) string { return ref + "\x00" + url }

func cleanName(name, normalizedURL string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		u, err := url.Parse(normalizedURL)
		if err != nil {
			return "", ErrInvalid
		}
		name = u.Hostname()
	}
	if !validName(name) {
		return "", ErrInvalid
	}
	return name, nil
}
