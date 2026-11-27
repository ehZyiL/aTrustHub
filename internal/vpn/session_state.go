package vpn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/ehzyil/connect-hub/internal/components"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
)

type SessionKey = contract.SessionKey
type SessionStateKind = contract.SessionStateKind
type SessionStateStore = contract.SessionStateStore

const (
	SessionAuth     = contract.SessionAuth
	SessionResource = contract.SessionResource
)

func SessionKeyFor(point model.AccessPoint) SessionKey {
	protocol := point.Protocol
	if protocol == "" {
		protocol = model.ProtocolATrust
	}
	port := point.Port
	if port == 0 {
		port = 443
	}
	return SessionKey{PointID: point.ID, Protocol: protocol, Server: strings.ToLower(strings.TrimSuffix(strings.TrimSpace(point.Server), ".")),
		Port: port, Username: point.Username, LoginDomain: point.LoginDomain}
}

func validateSessionKey(key SessionKey) error {
	if !components.ValidID(key.PointID) || (key.Protocol != model.ProtocolATrust && key.Protocol != model.ProtocolEasyConnect) ||
		key.Server == "" || len(key.Server) > 253 || strings.ContainsAny(key.Server, "/\\?#@\r\n\x00 ") || key.Port < 1 || key.Port > 65535 || len(key.Username) > 1024 || len(key.LoginDomain) > 1024 {
		return contract.ErrSessionScope
	}
	return nil
}

func validateSessionData(kind SessionStateKind, data []byte) error {
	if kind != SessionAuth && kind != SessionResource {
		return contract.ErrSessionScope
	}
	if len(data) == 0 || len(data) > contract.MaxSessionStateBytes || !json.Valid(data) {
		return contract.ErrSessionCorrupt
	}
	return nil
}

type sessionSlot struct {
	gate      chan struct{}
	epoch     uint64 // Protected by gate, including calls into the backing store.
	deleteErr error  // A failed cleanup blocks reuse until a successful retry.
}

// SessionStates serializes each point's backing operations without holding the
// Manager lock. A lease captured before logout cannot write after its Delete.
// The same instance must be injected into the Manager and all its connectors.
type SessionStates struct {
	store SessionStateStore
	mu    sync.Mutex
	slots map[string]*sessionSlot
}

func NewSessionStates(store SessionStateStore) *SessionStates {
	return &SessionStates{store: store, slots: make(map[string]*sessionSlot)}
}

func NewFileSessionStates(dir string) *SessionStates {
	return NewSessionStates(FileSessionStateStore{Dir: dir})
}

func (s *SessionStates) slot(id string) *sessionSlot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot := s.slots[id]; slot != nil {
		return slot
	}
	slot := &sessionSlot{gate: make(chan struct{}, 1)}
	s.slots[id] = slot
	return slot
}

func (s *sessionSlot) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *sessionSlot) release() { <-s.gate }

type sessionStateLease struct {
	owner *SessionStates
	key   SessionKey
	slot  *sessionSlot
	epoch uint64
}

func (s *SessionStates) lease(ctx context.Context, key SessionKey) (*sessionStateLease, error) {
	if s == nil || s.store == nil {
		return nil, contract.ErrSessionNotPersisted
	}
	if err := validateSessionKey(key); err != nil {
		return nil, err
	}
	slot := s.slot(key.PointID)
	if err := slot.acquire(ctx); err != nil {
		return nil, err
	}
	defer slot.release()
	if slot.deleteErr != nil {
		return nil, fmt.Errorf("previous session cleanup failed: %w", slot.deleteErr)
	}
	return &sessionStateLease{owner: s, key: key, slot: slot, epoch: slot.epoch}, nil
}

func (l *sessionStateLease) load(ctx context.Context, kind SessionStateKind) ([]byte, error) {
	if err := l.slot.acquire(ctx); err != nil {
		return nil, err
	}
	defer l.slot.release()
	if l.epoch != l.slot.epoch {
		return nil, contract.ErrSessionStale
	}
	data, err := l.owner.store.Load(ctx, l.key, kind)
	if err != nil {
		return nil, err
	}
	if err := validateSessionData(kind, data); err != nil {
		return nil, err
	}
	return append([]byte(nil), data...), nil
}

func (l *sessionStateLease) save(ctx context.Context, kind SessionStateKind, data []byte) error {
	if err := validateSessionData(kind, data); err != nil {
		return err
	}
	if err := l.slot.acquire(ctx); err != nil {
		return err
	}
	defer l.slot.release()
	if l.epoch != l.slot.epoch {
		return contract.ErrSessionStale
	}
	return l.owner.store.Save(ctx, l.key, kind, append([]byte(nil), data...))
}

func (s *SessionStates) Delete(ctx context.Context, key SessionKey) error {
	if s == nil || s.store == nil {
		return contract.ErrSessionNotPersisted
	}
	if err := validateSessionKey(key); err != nil {
		return err
	}
	slot := s.slot(key.PointID)
	if err := slot.acquire(ctx); err != nil {
		return err
	}
	defer slot.release()
	slot.epoch++
	slot.deleteErr = s.store.Delete(ctx, key)
	return slot.deleteErr
}

// FileSessionStateStore keeps the desktop helper's existing JSON layout.
// Legacy files have no scope metadata; Android must never select this adapter.
type FileSessionStateStore struct{ Dir string }

func (s FileSessionStateStore) path(key SessionKey, kind SessionStateKind) (string, error) {
	if runtime.GOOS == "android" {
		return "", contract.ErrSessionNotPersisted
	}
	if err := validateSessionKey(key); err != nil {
		return "", err
	}
	if s.Dir == "" {
		return "", contract.ErrSessionNotFound
	}
	suffix := ".json"
	if kind == SessionResource {
		suffix = ".resource.json"
	} else if kind != SessionAuth {
		return "", contract.ErrSessionScope
	}
	return filepath.Join(s.Dir, "atrust", key.PointID+suffix), nil
}

func (s FileSessionStateStore) Load(ctx context.Context, key SessionKey, kind SessionStateKind) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := s.path(key, kind)
	if err != nil {
		return nil, err
	}
	if err := s.checkScope(key); err != nil {
		return nil, err
	}
	data, err := readSessionBounded(path, contract.MaxSessionStateBytes)
	if err != nil {
		return nil, err
	}
	if err := validateSessionData(kind, data); err != nil {
		return nil, err
	}
	return data, ctx.Err()
}

func (s FileSessionStateStore) checkScope(key SessionKey) error {
	data, err := readSessionBounded(filepath.Join(s.Dir, "atrust", key.PointID+".scope.json"), 4096)
	if errors.Is(err, contract.ErrSessionNotFound) {
		return nil
	} // Explicit legacy desktop compatibility.
	if err != nil {
		return err
	}
	var record struct {
		Schema int        `json:"schema"`
		Key    SessionKey `json:"key"`
	}
	if len(data) > 4096 || json.Unmarshal(data, &record) != nil || record.Schema != 1 {
		return contract.ErrSessionCorrupt
	}
	if record.Key != key {
		return contract.ErrSessionScope
	}
	return nil
}

func (s FileSessionStateStore) Save(ctx context.Context, key SessionKey, kind SessionStateKind, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateSessionData(kind, data); err != nil {
		return err
	}
	path, err := s.path(key, kind)
	if errors.Is(err, contract.ErrSessionNotFound) {
		return contract.ErrSessionNotPersisted
	}
	if err != nil {
		return err
	}
	if err := s.checkScope(key); err != nil {
		return err
	}
	metadata, _ := json.Marshal(struct {
		Schema int        `json:"schema"`
		Key    SessionKey `json:"key"`
	}{1, key})
	if err := writeSessionAtomic(ctx, filepath.Join(s.Dir, "atrust", key.PointID+".scope.json"), metadata); err != nil {
		return err
	}
	return writeSessionAtomic(ctx, path, data)
}

func (s FileSessionStateStore) Delete(ctx context.Context, key SessionKey) error {
	if runtime.GOOS == "android" {
		return contract.ErrSessionNotPersisted
	}
	if err := validateSessionKey(key); err != nil {
		return err
	}
	if s.Dir == "" {
		return nil
	}
	var failures []error
	for _, suffix := range []string{".json", ".resource.json"} {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		err := os.Remove(filepath.Join(s.Dir, "atrust", key.PointID+suffix))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	// Keep the scope guard if any payload remains. A failed deletion must not
	// turn scoped data into apparently unscoped legacy data on the next launch.
	if len(failures) == 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(s.Dir, "atrust", key.PointID+".scope.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func readSessionBounded(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, contract.ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, contract.ErrSessionCorrupt
	}
	return data, nil
}

func writeSessionAtomic(ctx context.Context, path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0o600); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	return nil
}
