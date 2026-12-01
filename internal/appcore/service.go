package appcore

import (
	"context"
	"errors"
	"sync"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

var (
	ErrNotRunning    = errors.New("application core is not running")
	ErrClosed        = errors.New("application core is closed")
	ErrPointNotFound = errors.New("access point not found")
)

type Options struct {
	RunID                 string
	Store                 *store.Store
	Connector             vpn.Connector
	Credentials           CredentialStore
	Authentication        func(model.AccessPoint, LoginScope) AuthenticationHost
	PendingAuthentication func() []PendingAuth
	Manager               vpn.ManagerOptions
	Notify                func()
	// RecoverTransient is for hosts whose network coordinator exclusively
	// restarts the core. Manager AutoReconnect must remain disabled there.
	RecoverTransient bool
	PersistOnClose   bool
}

// Service is a passive application facade. Start creates the sole Manager;
// attaching another UI or reading Snapshot never starts another connection.
type Service struct {
	options          Options
	config           *ConfigService
	library          *LibraryService
	accessEvents     *accesslog.Store
	commands         sync.Mutex
	mu               sync.Mutex
	manager          *vpn.Manager
	state            string
	firstFailure     string
	recovery         map[string]*pointRecovery
	stopRecovery     context.CancelFunc
	recoveryDone     chan struct{}
	managerCloseDone chan struct{}
}

func New(options Options) (*Service, error) {
	if options.Store == nil || options.Connector == nil || options.Credentials == nil {
		return nil, errors.New("application core requires configuration, connector and credential host")
	}
	s := &Service{options: options, state: "idle", recovery: make(map[string]*pointRecovery)}
	s.accessEvents = accesslog.New(options.RunID)
	s.library = NewLibraryService(options.Store, false)
	s.config = NewConfigService(options.Store, func(cfg model.Config) error {
		s.mu.Lock()
		manager := s.manager
		s.mu.Unlock()
		if manager == nil {
			return ErrNotRunning
		}
		manager.Apply(cfg)
		return nil
	})
	s.config.AttachLibrary(s.library)
	return s, nil
}

func (s *Service) Library() *LibraryService { return s.library }

func (s *Service) AccessEvents() *accesslog.Store { return s.accessEvents }

func (s *Service) changed() {
	if s.options.Notify != nil {
		s.options.Notify()
	}
}

func (s *Service) Start(ctx context.Context) error {
	s.commands.Lock()
	defer s.commands.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if s.state == "running" {
		s.mu.Unlock()
		return nil
	}
	if s.state != "idle" {
		s.mu.Unlock()
		return ErrClosed
	}
	s.state = "starting"
	s.mu.Unlock()
	options := s.options.Manager
	options.AccessObserver = s.accessEvents
	options.DeferredStart = true
	options.Credentials = s.credentials
	manager := vpn.NewManagerWithOptions(s.options.Connector, nil, nil, s.changed, options)
	s.mu.Lock()
	s.manager = manager
	s.mu.Unlock()
	s.config.Sync()
	manager.Start()
	s.mu.Lock()
	s.state = "running"
	if s.options.RecoverTransient {
		lifetime, cancel := context.WithCancel(ctx)
		s.stopRecovery = cancel
		s.recoveryDone = make(chan struct{})
		go s.recoveryLoop(lifetime, s.recoveryDone)
	}
	s.mu.Unlock()
	s.changed()
	return nil
}

func (s *Service) credentials(ctx context.Context, id string) (vpn.Credentials, error) {
	cfg := s.options.Store.Config()
	point := cfg.Find(id)
	if point == nil {
		return vpn.Credentials{}, ErrPointNotFound
	}
	var host AuthenticationHost
	if s.options.Authentication != nil {
		s.mu.Lock()
		manager := s.manager
		s.mu.Unlock()
		view, ok := manager.View(id)
		if !ok {
			return vpn.Credentials{}, ErrPointNotFound
		}
		host = s.options.Authentication(*point, LoginScope{PointID: id, AttemptID: model.NewID(), Generation: view.Generation})
	}
	return Credentials(ctx, *point, s.options.Credentials, host)
}

// SyncConfig applies configuration that a host-side adapter committed directly
// to the store (a relay history marker, for example). Without it the applied
// revision would lag and every revision-gated command would answer "stale".
func (s *Service) SyncConfig() ConfigStatus { return s.config.Sync() }

func (s *Service) Commit(expectedRevision uint64, edit func(*model.Config) error) (ConfigStatus, error) {
	s.commands.Lock()
	defer s.commands.Unlock()
	if _, err := s.runningManager(); err != nil {
		return ConfigStatus{}, err
	}
	if expectedRevision == 0 {
		return ConfigStatus{}, store.ErrConfigConflict
	}
	_, status, err := s.config.Commit(expectedRevision, edit)
	s.changed()
	return status, err
}

func (s *Service) runningManager() (*vpn.Manager, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != "running" || s.manager == nil {
		return nil, ErrNotRunning
	}
	return s.manager, nil
}

func (s *Service) PointCommand(operation, id string) error {
	return s.pointCommand(operation, id, -1, 0)
}

func (s *Service) PointCommandAt(operation, id string, generation int, revision uint64) error {
	if generation < 0 || revision == 0 {
		return store.ErrConfigConflict
	}
	return s.pointCommand(operation, id, generation, revision)
}

func (s *Service) pointCommand(operation, id string, generation int, revision uint64) error {
	s.commands.Lock()
	defer s.commands.Unlock()
	if revision != 0 {
		_, current := s.options.Store.ConfigSnapshot()
		if revision != current {
			return store.ErrConfigConflict
		}
	}
	manager, err := s.runningManager()
	if err != nil {
		return err
	}
	if _, ok := manager.View(id); !ok {
		return ErrPointNotFound
	}
	switch operation {
	case "connect":
		err := manager.ConnectAt(id, generation)
		if err == nil {
			s.wantPoint(id, true)
		}
		return err
	case "disconnect":
		s.wantPoint(id, false)
		return manager.DisconnectAt(id, generation)
	case "logout":
		s.wantPoint(id, false)
		return manager.LogoutAt(id, generation)
	default:
		return errors.New("unsupported point operation")
	}
}

// Close is terminal for an instance. A timeout leaves "stopping" visible;
// a later Close can wait again, and never reports unconfirmed cleanup as done.
func (s *Service) Close(ctx context.Context) error {
	s.commands.Lock()
	defer s.commands.Unlock()
	s.mu.Lock()
	if s.state == "stopped" {
		s.mu.Unlock()
		return nil
	}
	s.state = "stopping"
	if s.stopRecovery != nil {
		s.stopRecovery()
	}
	recoveryDone := s.recoveryDone
	manager := s.manager
	s.mu.Unlock()
	s.changed()
	if recoveryDone != nil {
		select {
		case <-recoveryDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if manager != nil {
		s.mu.Lock()
		if s.managerCloseDone == nil {
			s.managerCloseDone = make(chan struct{})
			done := s.managerCloseDone
			go func() {
				if s.options.PersistOnClose {
					if err := manager.PersistSessionsContext(ctx); err != nil {
						s.mu.Lock()
						if s.firstFailure == "" {
							s.firstFailure = "not_persisted"
						}
						s.mu.Unlock()
					}
				}
				manager.Close()
				_ = manager.Wait(context.Background())
				close(done)
			}()
		}
		done := s.managerCloseDone
		s.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			s.mu.Lock()
			if s.firstFailure == "" {
				s.firstFailure = "shutdown_timeout"
			}
			s.mu.Unlock()
			s.changed()
			return ctx.Err()
		}
	}
	s.mu.Lock()
	s.state = "stopped"
	s.mu.Unlock()
	s.changed()
	return nil
}
