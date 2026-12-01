package appcore

import (
	"errors"
	"sync"

	"github.com/ehzyil/connect-hub/internal/library"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
)

type LibraryStatus struct {
	Revision        uint64                   `json:"revision"`
	Code            string                   `json:"code,omitempty"`
	AndroidMigrated bool                     `json:"androidMigrated"`
	MigrationIssues []library.MigrationIssue `json:"migrationIssues,omitempty"`
}

// LibraryService serializes library commands only. Failed opening/migration is
// retained for the UI and can be retried; it never stops configuration commands.
type LibraryService struct {
	mu      sync.Mutex
	config  *store.Store
	desktop bool
	store   *library.Store
	err     error
}

func NewLibraryService(config *store.Store, desktop bool) *LibraryService {
	s := &LibraryService{config: config, desktop: desktop}
	_ = s.Retry()
	return s
}

func LibraryErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, library.ErrVersion):
		return "library_version"
	case errors.Is(err, library.ErrConflict):
		return "library_conflict"
	case errors.Is(err, library.ErrLimit):
		return "library_limit"
	case errors.Is(err, library.ErrDeleted):
		return "library_deleted"
	case errors.Is(err, library.ErrNotFound):
		return "library_not_found"
	case errors.Is(err, library.ErrInvalid):
		return "library_invalid"
	default:
		return "library_unavailable"
	}
}

func (s *LibraryService) Retry() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		opened, err := library.Open(s.config.Dir())
		if err != nil {
			s.err = err
			return err
		}
		s.store = opened
	}
	return s.reconcileLocked()
}

func (s *LibraryService) Reconcile() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return s.err
	}
	return s.reconcileLocked()
}

func (s *LibraryService) reconcileLocked() error {
	// A legacy adapter can commit config without the appcore command mutex.
	// Retry on its revision change; export also verifies the final pair.
	for range 3 {
		cfg, revision := s.config.ConfigSnapshot()
		_, err := s.store.Commit(0, func(d *library.Document) error {
			if s.desktop {
				if err := d.ImportDesktop(cfg); err != nil {
					return err
				}
			}
			return reconcileProfiles(d, cfg)
		})
		if err != nil {
			s.err = err
			return err
		}
		_, current := s.config.ConfigSnapshot()
		if current == revision {
			s.err = nil
			return nil
		}
	}
	s.err = library.ErrConflict
	return s.err
}

func (s *LibraryService) Status() LibraryStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := LibraryStatus{Code: LibraryErrorCode(s.err)}
	if s.store != nil {
		revision, migrations := s.store.Metadata()
		out.Revision = revision
		_, out.AndroidMigrated = migrations[library.AndroidMigration]
		for _, key := range []string{library.DesktopMigration, library.AndroidMigration} {
			out.MigrationIssues = append(out.MigrationIssues, migrations[key].Issues...)
		}
	}
	return out
}

func (s *LibraryService) Snapshot() (library.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return library.Document{}, s.err
	}
	return s.store.Snapshot(), s.err
}

func (s *LibraryService) Page(request library.PageRequest) (library.Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return library.Page{}, s.err
	}
	return s.store.Page(request)
}

func (s *LibraryService) Mutate(expected uint64, m library.Mutation) (LibraryStatus, error) {
	s.mu.Lock()
	if s.err != nil {
		err := s.err
		s.mu.Unlock()
		return s.Status(), err
	}
	// The association is presentation metadata, but a stale point pin must not
	// create a connectable-looking item for a deleted local point.
	cfg := s.config.Config()
	if m.LocalPointID != "" && cfg.Find(m.LocalPointID) == nil {
		s.mu.Unlock()
		return s.Status(), library.ErrNotFound
	}
	if m.Operation == "launch.bind" {
		d := s.store.Snapshot()
		site, exists := d.Site(m.SiteID)
		project := cfg.FindLocalApp(m.LocalAppID)
		matches := false
		if exists && project != nil && project.Mode == model.LocalAppBrowser {
			u, err := library.NormalizeURL(project.URL)
			matches = err == nil && u == site.URL && d.PointRef(project.PointID) == site.PointRef
		}
		if !matches {
			s.mu.Unlock()
			return s.Status(), library.ErrConflict
		}
	}
	_, err := s.store.Mutate(expected, m)
	s.mu.Unlock()
	return s.Status(), err
}

func (s *LibraryService) ImportAndroid(expected uint64, source library.LegacyAndroid) (LibraryStatus, error) {
	s.mu.Lock()
	if s.err != nil {
		err := s.err
		s.mu.Unlock()
		return s.Status(), err
	}
	cfg := s.config.Config()
	_, err := s.store.Commit(expected, func(d *library.Document) error {
		if err := d.ImportAndroid(source); err != nil {
			return err
		}
		return reconcileProfiles(d, cfg)
	})
	s.mu.Unlock()
	return s.Status(), err
}

func (s *LibraryService) ExportPortable() (PortableLibrary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return PortableLibrary{}, s.err
	}
	if err := s.reconcileLocked(); err != nil {
		return PortableLibrary{}, err
	}
	cfg, revision := s.config.ConfigSnapshot()
	out, err := portableSnapshot(cfg, s.store.Snapshot())
	if err != nil {
		return PortableLibrary{}, err
	}
	_, after := s.config.ConfigSnapshot()
	if after != revision {
		return PortableLibrary{}, library.ErrConflict
	}
	return out, nil
}

// AttachLibrary follows configuration publication. The two files do not form
// one transaction: a library failure is reported through LibraryStatus only.
func (s *ConfigService) AttachLibrary(libraryService *LibraryService) {
	s.commands.Lock()
	defer s.commands.Unlock()
	s.library = libraryService
}
