// Package catalog builds a bounded, immutable search directory from user
// records and current gateway summaries. It performs no network operations.
package catalog

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ehzyil/connect-hub/internal/library"
)

const (
	MaxServicesPerPoint = 4096
	MaxServices         = 16384
	MaxPage             = 64
)

type Service struct {
	ID                string   `json:"id"`
	PointID           string   `json:"pointId"`
	PointRef          string   `json:"pointRef,omitempty"`
	PointName         string   `json:"pointName"`
	Generation        int      `json:"gatewayGeneration"`
	ResourceVersion   string   `json:"resourceVersion"`
	Name              string   `json:"name"`
	Description       string   `json:"description,omitempty"`
	Tags              []string `json:"tags,omitempty"`
	URL               string   `json:"url,omitempty"`
	Addresses         []string `json:"addresses,omitempty"`
	Disabled          bool     `json:"disabled"`
	MetadataTruncated bool     `json:"metadataTruncated"`
}

type Point struct {
	ID, Name string
	Online   bool
}

type Input struct {
	Library  library.Document
	Points   []Point
	Services []Service
	// SeparateServices keeps published services as individual entries, so a
	// grouped gateway list and personal websites can share one search index.
	SeparateServices bool
	// Incomplete means some current gateways have not published a complete
	// snapshot. A zero search result must not imply absence at the gateway.
	Incomplete bool
	// Truncated means the directory itself dropped services or metadata because
	// of fixed capacity limits, invalid identities or oversized fields. Reloading
	// the same inputs cannot recover them.
	Truncated bool
}

// Entry retains every service identity and every saved identity after display
// deduplication, so actions are never reduced to the first matching gateway.
type Entry struct {
	Key          string           `json:"key"`
	Name         string           `json:"name"`
	URL          string           `json:"url,omitempty"`
	PointRef     string           `json:"pointRef,omitempty"`
	PointID      string           `json:"pointId,omitempty"`
	PointName    string           `json:"pointName,omitempty"`
	Online       bool             `json:"online"`
	Favorite     bool             `json:"favorite"`
	LastOpenedAt int64            `json:"lastOpenedAt"`
	Saved        []library.Site   `json:"saved"`
	Recents      []library.Recent `json:"recents"`
	Services     []Service        `json:"services"`
	Incomplete   bool             `json:"incomplete"`
}

type indexedEntry struct {
	entry Entry
	names []string
	text  string
}

type Index struct {
	entries    []indexedEntry
	incomplete bool
	truncated  bool
}

func bounded(value string, maxBytes int) (string, bool) {
	value = strings.ToValidUTF8(value, "")
	if len(value) <= maxBytes {
		return value, false
	}
	return strings.ToValidUTF8(value[:maxBytes], ""), true
}

func boundedService(s Service) Service {
	var truncated bool
	s.Name, truncated = bounded(s.Name, 1024)
	s.MetadataTruncated = s.MetadataTruncated || truncated
	s.PointName, truncated = bounded(s.PointName, 1024)
	s.MetadataTruncated = s.MetadataTruncated || truncated
	s.Description, truncated = bounded(s.Description, 2048)
	s.MetadataTruncated = s.MetadataTruncated || truncated
	if len(s.URL) > library.MaxURLBytes {
		s.URL = ""
		s.MetadataTruncated = true
	} else {
		s.URL = library.PublishedWebURL(s.URL)
	}
	if len(s.Addresses) > 16 {
		s.MetadataTruncated = true
	}
	s.Addresses = slices.Clone(s.Addresses[:min(16, len(s.Addresses))])
	for i := range s.Addresses {
		s.Addresses[i], truncated = bounded(s.Addresses[i], 512)
		s.MetadataTruncated = s.MetadataTruncated || truncated
	}
	if len(s.Tags) > 16 {
		s.MetadataTruncated = true
	}
	s.Tags = slices.Clone(s.Tags[:min(16, len(s.Tags))])
	for i := range s.Tags {
		s.Tags[i], truncated = bounded(s.Tags[i], 256)
		s.MetadataTruncated = s.MetadataTruncated || truncated
	}
	return s
}

func Build(input Input) *Index {
	index := &Index{incomplete: input.Incomplete || input.Truncated, truncated: input.Truncated}
	points := map[string]Point{}
	for _, p := range input.Points {
		points[p.ID] = p
	}
	groups := map[string]*Entry{}
	webKey := func(url, ref, pointID string) string {
		if ref != "" {
			return "web:" + ref + "\x00" + url
		}
		// A gateway without a stable binding cannot merge with unrelated user
		// records or another gateway merely because both references are empty.
		return "web:local:" + pointID + "\x00" + url
	}
	get := func(key, name, url, ref, pointID string) *Entry {
		if existing := groups[key]; existing != nil {
			return existing
		}
		point := points[pointID]
		e := &Entry{Key: key, Name: name, URL: url, PointRef: ref, PointID: pointID, PointName: point.Name, Online: point.Online,
			Saved: []library.Site{}, Recents: []library.Recent{}, Services: []Service{}}
		groups[key] = e
		return e
	}
	for _, site := range input.Library.Shared.Sites {
		pointID := input.Library.LocalPointID(site.PointRef)
		e := get(webKey(site.URL, site.PointRef, pointID), site.Name, site.URL, site.PointRef, pointID)
		if site.Favorite && !e.Favorite {
			e.Name = site.Name
		}
		e.Favorite = e.Favorite || site.Favorite
		e.Saved = append(e.Saved, site)
	}
	for _, recent := range input.Library.Local.Recents {
		pointID := input.Library.LocalPointID(recent.PointRef)
		e := get(webKey(recent.URL, recent.PointRef, pointID), recent.Name, recent.URL, recent.PointRef, pointID)
		e.LastOpenedAt = max(e.LastOpenedAt, recent.LastOpenedAt)
		e.Recents = append(e.Recents, recent)
	}
	count, perPoint := 0, map[string]int{}
	seenServices := map[string]bool{}
	for _, raw := range input.Services {
		if count >= MaxServices {
			index.incomplete = true
			index.truncated = true
			break
		}
		if perPoint[raw.PointID] >= MaxServicesPerPoint {
			index.incomplete = true
			index.truncated = true
			continue
		}
		if !library.ValidID(raw.PointID) || len(raw.ID) == 0 || len(raw.ID) > 512 || raw.Generation < 0 || len(raw.ResourceVersion) > 128 {
			index.incomplete = true
			index.truncated = true
			continue
		}
		identity := fmt.Sprintf("service:%s\x00%d\x00%s\x00%s", raw.PointID, raw.Generation, raw.ResourceVersion, raw.ID)
		if seenServices[identity] {
			continue
		}
		seenServices[identity] = true
		s := boundedService(raw)
		// The current library binding is authoritative for display association.
		s.PointRef = input.Library.PointRef(s.PointID)
		key := identity
		if s.URL != "" && !input.SeparateServices {
			key = webKey(s.URL, s.PointRef, s.PointID)
		}
		e := get(key, s.Name, s.URL, s.PointRef, s.PointID)
		e.Services = append(e.Services, s)
		e.Incomplete = e.Incomplete || s.MetadataTruncated
		if s.MetadataTruncated {
			index.incomplete = true
			index.truncated = true
		}
		count++
		perPoint[s.PointID]++
	}
	for _, e := range groups {
		names := []string{strings.ToLower(e.Name)}
		fields := []string{e.Name, e.URL, e.PointName}
		for _, site := range e.Saved {
			names = append(names, strings.ToLower(site.Name))
			fields = append(fields, site.Name, site.URL)
		}
		for _, recent := range e.Recents {
			names = append(names, strings.ToLower(recent.Name))
			fields = append(fields, recent.Name, recent.URL)
		}
		for _, service := range e.Services {
			names = append(names, strings.ToLower(service.Name))
			fields = append(fields, service.Name, service.URL, service.PointName, service.Description)
			fields = append(fields, service.Tags...)
			fields = append(fields, service.Addresses...)
		}
		index.entries = append(index.entries, indexedEntry{entry: *e, names: names, text: strings.ToLower(strings.Join(fields, "\n"))})
	}
	slices.SortFunc(index.entries, func(a, b indexedEntry) int { return cmp.Compare(a.entry.Key, b.entry.Key) })
	return index
}

type Query struct {
	Text          string
	Filter        string // all, sites, favorites, recent, services
	Enabled       string // all, on, off; applies only to service-only results
	Offset, Limit int
}

type Page struct {
	Entries           []Entry
	Total, NextOffset int
	Incomplete        bool
	Truncated         bool
}

func (index *Index) Search(query Query) Page {
	text := strings.ToLower(strings.TrimSpace(query.Text))
	if len(text) > 1024 || !utf8.ValidString(text) {
		return Page{Entries: []Entry{}, NextOffset: -1, Incomplete: index.incomplete, Truncated: index.truncated}
	}
	words := strings.Fields(text)
	type match struct {
		rank  int
		entry Entry
	}
	found := []match{}
	for _, indexed := range index.entries {
		e := indexed.entry
		switch query.Filter {
		case "sites":
			if len(e.Saved) == 0 && len(e.Recents) == 0 {
				continue
			}
		case "favorites":
			if !e.Favorite {
				continue
			}
		case "recent":
			if len(e.Recents) == 0 {
				continue
			}
		case "services":
			if len(e.Services) == 0 {
				continue
			}
		}
		if query.Enabled == "on" || query.Enabled == "off" {
			if len(e.Services) == 0 {
				continue
			}
			if !slices.ContainsFunc(e.Services, func(s Service) bool { return s.Disabled == (query.Enabled == "off") }) {
				continue
			}
		}
		if !matchesWords(words, indexed.text) {
			continue
		}
		rank := 2
		if text != "" {
			for _, name := range indexed.names {
				if name == text {
					rank = 0
					break
				}
				if strings.HasPrefix(name, text) {
					rank = 1
				}
			}
		}
		found = append(found, match{rank, e})
	}
	slices.SortFunc(found, func(a, b match) int {
		if n := cmp.Compare(a.rank, b.rank); n != 0 {
			return n
		}
		if query.Filter != "recent" && a.entry.Favorite != b.entry.Favorite {
			if a.entry.Favorite {
				return -1
			}
			return 1
		}
		if n := cmp.Compare(b.entry.LastOpenedAt, a.entry.LastOpenedAt); n != 0 {
			return n
		}
		if n := cmp.Compare(a.entry.Name, b.entry.Name); n != 0 {
			return n
		}
		return cmp.Compare(a.entry.Key, b.entry.Key)
	})
	limit := query.Limit
	if limit <= 0 {
		limit = 32
	}
	limit = min(limit, MaxPage)
	start := min(max(query.Offset, 0), len(found))
	end := min(start+limit, len(found))
	page := Page{Entries: []Entry{}, Total: len(found), NextOffset: -1, Incomplete: index.incomplete, Truncated: index.truncated}
	for _, match := range found[start:end] {
		e := match.entry
		e.Saved = slices.Clone(e.Saved)
		e.Recents = slices.Clone(e.Recents)
		e.Services = slices.Clone(e.Services)
		for i := range e.Services {
			e.Services[i].Addresses = slices.Clone(e.Services[i].Addresses)
			e.Services[i].Tags = slices.Clone(e.Services[i].Tags)
		}
		page.Entries = append(page.Entries, e)
	}
	if end < len(found) {
		page.NextOffset = end
	}
	return page
}
