// Package appcore owns application commands shared by desktop and mobile hosts.
// It does not own windows, system routes or platform credential implementations.
package appcore

import (
	"errors"
	"sync"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
)

type ConfigStatus struct {
	DesiredRevision uint64 `json:"desiredRevision"`
	AppliedRevision uint64 `json:"appliedRevision"`
	State           string `json:"state"`
}

// ConfigService serializes persistence and runtime publication. Its constructor
// starts no tasks. Apply must not recursively submit a configuration command.
type ConfigService struct {
	store    *store.Store
	apply    func(model.Config) error
	commands sync.Mutex
	mu       sync.Mutex
	status   ConfigStatus
	library  *LibraryService
}

func NewConfigService(st *store.Store, apply func(model.Config) error) *ConfigService {
	return &ConfigService{store: st, apply: apply}
}

func (s *ConfigService) Snapshot() (model.Config, ConfigStatus) {
	cfg, revision := s.store.ConfigSnapshot()
	s.mu.Lock()
	status := s.status
	s.mu.Unlock()
	status.DesiredRevision = revision
	if status.AppliedRevision != revision && status.State != "failed" {
		status.State = "pending"
	}
	return cfg, status
}

func (s *ConfigService) Commit(expectedRevision uint64, edit func(*model.Config) error) (model.Config, ConfigStatus, error) {
	s.commands.Lock()
	defer s.commands.Unlock()
	cfg, revision, err := s.store.Commit(expectedRevision, edit)
	if err != nil {
		_, status := s.Snapshot()
		return cfg, status, err
	}
	status := s.publish(cfg, revision)
	if status.State == "failed" {
		return cfg, status, ErrRuntimeApply
	}
	return cfg, status, nil
}

// Sync applies the latest committed state after a desktop-only adapter changed
// it. It never writes a captured UI copy back over newer configuration.
func (s *ConfigService) Sync() ConfigStatus {
	s.commands.Lock()
	defer s.commands.Unlock()
	cfg, revision := s.store.ConfigSnapshot()
	s.mu.Lock()
	alreadyApplied := s.status.AppliedRevision == revision && s.status.State == "applied"
	status := s.status
	s.mu.Unlock()
	if alreadyApplied {
		return status
	}
	return s.publish(cfg, revision)
}

func (s *ConfigService) publish(cfg model.Config, revision uint64) ConfigStatus {
	s.mu.Lock()
	s.status.DesiredRevision, s.status.State = revision, "applying"
	s.mu.Unlock()
	var err error
	if s.apply != nil {
		err = s.apply(cfg.Clone())
	}
	if s.library != nil {
		_ = s.library.Reconcile()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.status.State = "failed"
	} else {
		s.status.AppliedRevision, s.status.State = revision, "applied"
	}
	return s.status
}

var ErrRuntimeApply = errors.New("configuration saved but runtime application failed")
