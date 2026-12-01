package accesslog

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"
)

const (
	MaxFailures   = 200
	MaxRecovered  = 50
	MaxEventBytes = 4096
	MaxPageBytes  = 48 << 10
	MaxCacheBytes = (MaxFailures + MaxRecovered) * MaxEventBytes
)

var ErrPage = errors.New("invalid access event page")

type Store struct {
	mu                            sync.Mutex
	runID                         string
	sequence, clearEpoch, evicted uint64
	events                        []Event
	sizes                         []int
	bytes                         int
}

func New(runID string) *Store {
	if !token(runID, 96) {
		runID = rand.Text()
	}
	return &Store{runID: runID, clearEpoch: 1}
}

func token(s string, limit int) bool {
	if s == "" || len(s) > limit {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func safeToken(s string, limit int) string {
	if token(s, limit) {
		return s
	}
	return ""
}

func (s *Store) Observe(e Event) {
	if e.Outcome != "failure" && e.Outcome != "recovered" {
		return
	}
	if e.Kind != "dns" && e.Kind != "connect" && e.Kind != "udp_ready" {
		return
	}
	if e.Entry != "tun" && e.Entry != "proxy" && e.Entry != "browser" && e.Entry != "service_probe" {
		e.Entry = "unknown"
	}
	if e.Outcome == "failure" && (!ValidCode(e.ErrorCode) || e.ErrorCode == "" || e.ErrorCode == "canceled") {
		return
	}
	if e.Outcome == "recovered" {
		e.ErrorCode = ""
	}
	if e.Target.Host != validHost(e.Target.Host) || e.Target.Host == "" || e.Target.Port < 1 || e.Target.Port > 65535 {
		e.Target = Target{}
	}
	if e.Target.Protocol != "tcp" && e.Target.Protocol != "udp" && e.Target.Protocol != "dns" {
		e.Target = Target{}
	}
	// Only known stages and bounded identifiers cross the diagnostic boundary.
	switch e.Stage {
	case "dns", "mapping", "policy", "session", "capacity", "connect", "tcp_established", "udp_ready", "dns_complete":
	default:
		e.Stage = Stage(e.ErrorCode)
	}
	e.RuleID, e.ActualPointID = safeToken(e.RuleID, 64), safeToken(e.ActualPointID, 64)
	points := make([]string, 0, min(16, len(e.PlannedPointIDs)))
	for _, p := range e.PlannedPointIDs {
		if len(points) == 16 {
			e.Omitted = true
			break
		}
		if token(p, 64) {
			points = append(points, p)
		}
	}
	e.PlannedPointIDs = points
	e.AttemptCount = max(e.AttemptCount, len(e.Attempts))
	e.Omitted = e.Omitted || len(e.Attempts) > 8
	e.Attempts = slices.Clone(e.Attempts[:min(8, len(e.Attempts))])
	if e.Attempts == nil {
		e.Attempts = []Attempt{}
	}
	for i := range e.Attempts {
		a := &e.Attempts[i]
		a.PointID, a.ResourceVersion = safeToken(a.PointID, 64), safeToken(a.ResourceVersion, 64)
		a.Generation, a.ElapsedMS = max(0, a.Generation), max(0, a.ElapsedMS)
		if a.Outcome != "success" {
			a.Outcome = "failure"
		}
		if !ValidCode(a.ErrorCode) {
			a.ErrorCode = "connect_failed"
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sequence++
	e.SchemaVersion, e.RunID, e.Sequence = SchemaVersion, s.runID, s.sequence
	e.EventID = s.runID + ":" + strconv.FormatUint(s.sequence, 10)
	encoded, _ := json.Marshal(e)
	for len(encoded) > MaxEventBytes && (len(e.Attempts) > 0 || len(e.PlannedPointIDs) > 0) {
		e.Omitted = true
		if len(e.Attempts) > 0 {
			e.Attempts = e.Attempts[:len(e.Attempts)-1]
		} else {
			e.PlannedPointIDs = e.PlannedPointIDs[:len(e.PlannedPointIDs)-1]
		}
		encoded, _ = json.Marshal(e)
	}
	s.events, s.sizes = append(s.events, e), append(s.sizes, len(encoded))
	s.bytes += len(encoded)
	limit, count := MaxFailures, 0
	if e.Outcome == "recovered" {
		limit = MaxRecovered
	}
	for _, old := range s.events {
		if old.Outcome == e.Outcome {
			count++
		}
	}
	if count > limit {
		oldest := -1
		for i, old := range s.events {
			if old.Outcome == e.Outcome {
				if oldest < 0 {
					oldest = i
				}
				// Public traffic must not evict evidence of managed failures
				// before a foreground client has had a chance to read it.
				if !old.Managed {
					oldest = i
					break
				}
			}
		}
		s.remove(oldest)
	}
	for s.bytes > MaxCacheBytes {
		s.remove(0)
	}
}

func (s *Store) remove(i int) {
	s.evicted = max(s.evicted, s.events[i].Sequence)
	s.bytes -= s.sizes[i]
	s.events = slices.Delete(s.events, i, i+1)
	s.sizes = slices.Delete(s.sizes, i, i+1)
}

type PageRequest struct {
	RunID       string `json:"runId"`
	Cursor      uint64 `json:"cursor"`
	ClearEpoch  uint64 `json:"clearEpoch"`
	Limit       int    `json:"limit"`
	Outcome     string `json:"outcome,omitempty"`
	ManagedOnly bool   `json:"managedOnly,omitempty"`
}

type Page struct {
	SchemaVersion  int     `json:"schemaVersion"`
	RunID          string  `json:"runId"`
	ClearEpoch     uint64  `json:"clearEpoch"`
	NextCursor     uint64  `json:"nextCursor"`
	LastSequence   uint64  `json:"lastSequence"`
	EvictedThrough uint64  `json:"evictedThrough"`
	HasMore        bool    `json:"hasMore"`
	Gap            bool    `json:"gap"`
	Reset          bool    `json:"reset"`
	Events         []Event `json:"events"`
}

func (s *Store) Page(r PageRequest) (Page, error) {
	if r.Limit < 0 || r.Limit > 64 || r.Outcome != "" && r.Outcome != "failure" && r.Outcome != "recovered" {
		return Page{}, ErrPage
	}
	if r.Limit == 0 {
		r.Limit = 32
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := Page{SchemaVersion: SchemaVersion, RunID: s.runID, ClearEpoch: s.clearEpoch, LastSequence: s.sequence, EvictedThrough: s.evicted, Events: []Event{}}
	if r.RunID != "" && r.RunID != s.runID || r.ClearEpoch != 0 && r.ClearEpoch != s.clearEpoch || r.Cursor > s.sequence {
		p.Reset = true
		r.Cursor = 0
	}
	p.Gap, p.NextCursor = s.evicted > r.Cursor, r.Cursor
	size := 512
	for i, e := range s.events {
		if e.Sequence <= r.Cursor {
			continue
		}
		if r.Outcome == "" || r.Outcome == e.Outcome {
			if !r.ManagedOnly || e.Managed {
				if len(p.Events) == r.Limit || size+s.sizes[i]+1 > MaxPageBytes {
					p.HasMore = true
					break
				}
				e.Attempts, e.PlannedPointIDs = slices.Clone(e.Attempts), slices.Clone(e.PlannedPointIDs)
				p.Events = append(p.Events, e)
				size += s.sizes[i] + 1
			}
		}
		p.NextCursor = e.Sequence
	}
	if !p.HasMore {
		p.NextCursor = s.sequence
	}
	return p, nil
}

func (s *Store) Clear(runID string, epoch uint64) (Page, error) {
	s.mu.Lock()
	if runID != s.runID || epoch != s.clearEpoch {
		s.mu.Unlock()
		return Page{}, ErrPage
	}
	s.events, s.sizes, s.bytes, s.evicted = nil, nil, 0, 0
	s.clearEpoch++
	s.mu.Unlock()
	return s.Page(PageRequest{})
}
