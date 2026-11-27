package contract

import (
	"context"
	"errors"
)

var (
	ErrSessionNotFound       = errors.New("saved session not found")
	ErrSessionLocked         = errors.New("saved session store is locked")
	ErrSessionCorrupt        = errors.New("saved session is corrupt")
	ErrSessionScope          = errors.New("saved session scope mismatch")
	ErrSessionNotPersisted   = errors.New("session is usable but not persisted")
	ErrSessionStale          = errors.New("saved session operation is stale")
	ErrSessionKeyInvalidated = errors.New("saved session key is invalidated")
	ErrSessionUnavailable    = errors.New("saved session store is unavailable")
)

type SessionKey struct {
	PointID     string `json:"pointId"`
	Protocol    string `json:"protocol"`
	Server      string `json:"server"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	LoginDomain string `json:"loginDomain"`
}

type SessionStateKind string

const (
	SessionAuth          SessionStateKind = "auth"
	SessionResource      SessionStateKind = "resource"
	MaxSessionStateBytes                  = 2 << 20
)

// SessionStateStore persists opaque protocol data in a bounded endpoint scope.
// Implementations must honor context cancellation. Missing data is distinct
// from locked, corrupt or mismatched data; callers must not erase those errors.
type SessionStateStore interface {
	Load(context.Context, SessionKey, SessionStateKind) ([]byte, error)
	Save(context.Context, SessionKey, SessionStateKind, []byte) error
	Delete(context.Context, SessionKey) error
}
