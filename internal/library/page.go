package library

import "encoding/json"

const MaxPageBytes = 48 << 10

type PageRequest struct {
	Collection string `json:"collection"`
	Revision   uint64 `json:"revision"`
	Cursor     int    `json:"cursor"`
	Limit      int    `json:"limit"`
}

type Page struct {
	SchemaVersion int               `json:"schemaVersion"`
	Revision      uint64            `json:"revision"`
	Collection    string            `json:"collection"`
	Entries       []json.RawMessage `json:"entries"`
	NextCursor    int               `json:"nextCursor"`
	HasMore       bool              `json:"hasMore"`
	Total         int               `json:"total"`
}

func (s *Store) Page(request PageRequest) (Page, error) { return s.Snapshot().Page(request) }

func (d Document) Page(request PageRequest) (Page, error) {
	if request.Limit == 0 {
		request.Limit = 32
	}
	if request.Limit < 1 || request.Limit > 64 || request.Cursor < 0 {
		return Page{}, ErrInvalid
	}
	if request.Revision != 0 && request.Revision != d.Revision {
		return Page{}, ErrConflict
	}
	// Every page after the first must carry a revision, even in a new collection.
	if request.Cursor != 0 && request.Revision == 0 {
		return Page{}, ErrConflict
	}
	var count int
	var item func(int) any
	switch request.Collection {
	case "sites":
		count = len(d.Shared.Sites)
		item = func(i int) any { return d.Shared.Sites[i] }
	case "pointPreferences":
		count = len(d.Shared.PointPreferences)
		item = func(i int) any { return d.Shared.PointPreferences[i] }
	case "pointBindings":
		count = len(d.Local.PointBindings)
		item = func(i int) any { return d.Local.PointBindings[i] }
	case "launchBindings":
		count = len(d.Local.LaunchBindings)
		item = func(i int) any { return d.Local.LaunchBindings[i] }
	case "recents":
		count = len(d.Local.Recents)
		item = func(i int) any { return d.Local.Recents[i] }
	default:
		return Page{}, ErrInvalid
	}
	if request.Cursor > count {
		return Page{}, ErrConflict
	}
	out := Page{SchemaVersion: SchemaVersion, Revision: d.Revision, Collection: request.Collection, Entries: []json.RawMessage{}, NextCursor: request.Cursor, Total: count}
	for i := request.Cursor; i < min(count, request.Cursor+request.Limit); i++ {
		data, err := json.Marshal(item(i))
		if err != nil {
			return Page{}, err
		}
		out.Entries = append(out.Entries, data)
		out.NextCursor, out.HasMore = i+1, i+1 < count
		encoded, err := json.Marshal(out)
		if err != nil {
			return Page{}, err
		}
		if len(encoded) > MaxPageBytes {
			out.Entries = out.Entries[:len(out.Entries)-1]
			out.NextCursor, out.HasMore = i, true
			if len(out.Entries) == 0 {
				return Page{}, ErrLimit
			}
			break
		}
	}
	return out, nil
}
