package library

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
)

// Store has one owner per application. It publishes only successfully replaced
// files. Hosts keep library errors separate from connection lifecycle errors.
type Store struct {
	mu       sync.Mutex
	path     string
	document Document
	write    func(string, []byte) error
}

func Open(directory string) (*Store, error) {
	if directory == "" {
		return nil, ErrInvalid
	}
	path := filepath.Join(directory, FileName)
	data, err := readBounded(path)
	var d Document
	if errors.Is(err, os.ErrNotExist) {
		d, err = New()
		if err != nil {
			return nil, err
		}
		data, err = encode(d)
		if err != nil {
			return nil, err
		}
		if err = writeAtomic(path, data); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else {
		d, err = Decode(data)
		if err != nil {
			return nil, err
		}
	}
	return &Store{path: path, document: d, write: writeAtomic}, nil
}

func readBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err == nil && len(data) > MaxBytes {
		err = ErrLimit
	}
	return data, err
}

func (s *Store) Snapshot() Document {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.document.Clone()
}

// Metadata supports cheap status polling without copying every saved URL.
func (s *Store) Metadata() (uint64, map[string]Migration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	migrations := maps.Clone(s.document.Local.Migrations)
	for key, m := range migrations {
		m.SourceIDs = slices.Clone(m.SourceIDs)
		m.Issues = slices.Clone(m.Issues)
		migrations[key] = m
	}
	return s.document.Revision, migrations
}

// Commit reserves expected=0 for trusted, in-process commands. Remote callers
// must supply their observed revision and validate the core instance as well.
func (s *Store) Commit(expected uint64, edit func(*Document) error) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := func() Document { return s.document.Clone() }
	if expected != 0 && expected != s.document.Revision {
		return current(), ErrConflict
	}
	next := s.document.Clone()
	if err := edit(&next); err != nil {
		return current(), err
	}
	if next.Revision != s.document.Revision || next.Local.ActorID != s.document.Local.ActorID {
		return current(), ErrInvalid
	}
	if reflect.DeepEqual(next, s.document) {
		return current(), nil
	}
	if next.Revision >= MaxCounter {
		return current(), ErrLimit
	}
	next.Revision++
	data, err := encode(next)
	if err != nil {
		return current(), err
	}
	if err = s.write(s.path, data); err != nil {
		return current(), err
	}
	s.document = next.Clone()
	return current(), nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".user-library-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
