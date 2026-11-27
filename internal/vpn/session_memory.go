package vpn

import (
	"context"
	"sync"

	"github.com/ehzyil/connect-hub/internal/vpn/contract"
)

type memorySessionRecord struct {
	key  SessionKey
	data map[SessionStateKind][]byte
}

// MemorySessionStateStore is the explicit no-persistence adapter for tests and
// early Android hosting. It is never silently replaced with a plaintext file.
type MemorySessionStateStore struct {
	mu     sync.Mutex
	points map[string]*memorySessionRecord
}

func NewMemorySessionStates() *SessionStates {
	return NewSessionStates(&MemorySessionStateStore{points: make(map[string]*memorySessionRecord)})
}

func (s *MemorySessionStateStore) Load(ctx context.Context, key SessionKey, kind SessionStateKind) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateSessionKey(key); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record := s.points[key.PointID]
	if record == nil {
		return nil, contract.ErrSessionNotFound
	}
	if record.key != key {
		return nil, contract.ErrSessionScope
	}
	data, ok := record.data[kind]
	if !ok {
		return nil, contract.ErrSessionNotFound
	}
	return append([]byte(nil), data...), nil
}

func (s *MemorySessionStateStore) Save(ctx context.Context, key SessionKey, kind SessionStateKind, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateSessionKey(key); err != nil {
		return err
	}
	if err := validateSessionData(kind, data); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.points == nil {
		s.points = make(map[string]*memorySessionRecord)
	}
	record := s.points[key.PointID]
	if record != nil && record.key != key {
		return contract.ErrSessionScope
	}
	if record == nil {
		record = &memorySessionRecord{key: key, data: make(map[SessionStateKind][]byte)}
		s.points[key.PointID] = record
	}
	record.data[kind] = append([]byte(nil), data...)
	return nil
}

func (s *MemorySessionStateStore) Delete(ctx context.Context, key SessionKey) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateSessionKey(key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.points, key.PointID)
	return nil
}
