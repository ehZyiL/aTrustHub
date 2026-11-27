package androidcore

import (
	"context"
	"errors"
	"time"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
)

// HostStore transports scoped opaque records to VpnService. It never falls
// back to a file; the host owns explicit memory/encrypted-save policy.
type HostStore struct {
	connection *coreipc.Connection
	transfers  chan struct{}
	SessionKey func(string) (contract.SessionKey, bool)
	lifetime   context.Context
	cancel     context.CancelFunc
}

func NewHostStore(connection *coreipc.Connection) *HostStore {
	lifetime, cancel := context.WithCancel(context.Background())
	return &HostStore{connection: connection, transfers: make(chan struct{}, 2), lifetime: lifetime, cancel: cancel}
}

func (s *HostStore) Close() { s.cancel() }
func (s *HostStore) operation(ctx context.Context, budget time.Duration) (context.Context, func()) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	stop := context.AfterFunc(s.lifetime, cancel)
	if s.lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

func hostStoreError(err error) error {
	var fault *coreipc.Fault
	if !errors.As(err, &fault) {
		return err
	}
	switch fault.Code {
	case "not_found":
		return contract.ErrSessionNotFound
	case "storage_locked":
		return contract.ErrSessionLocked
	case "storage_corrupt":
		return contract.ErrSessionCorrupt
	case "storage_key_invalidated":
		return contract.ErrSessionKeyInvalidated
	case "storage_unavailable":
		return contract.ErrSessionUnavailable
	case "scope_mismatch":
		return contract.ErrSessionScope
	case "not_persisted":
		return contract.ErrSessionNotPersisted
	case "stale":
		return contract.ErrSessionStale
	}
	return err
}

func (s *HostStore) transfer(ctx context.Context) (context.Context, func(), error) {
	ctx, cancel := s.operation(ctx, 30*time.Second)
	select {
	case s.transfers <- struct{}{}:
		return ctx, func() { <-s.transfers; cancel() }, nil
	case <-ctx.Done():
		cancel()
		return nil, nil, ctx.Err()
	}
}

func (s *HostStore) Load(ctx context.Context, key contract.SessionKey, kind contract.SessionStateKind) ([]byte, error) {
	ctx, release, err := s.transfer(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	scope := coreipc.Message{Operation: "session.load", PointID: key.PointID}
	var response struct {
		Object coreipc.Object `json:"object"`
	}
	if err := s.connection.Request(ctx, scope, struct {
		Key  contract.SessionKey       `json:"key"`
		Kind contract.SessionStateKind `json:"kind"`
	}{key, kind}, &response); err != nil {
		return nil, hostStoreError(err)
	}
	data, err := s.connection.ReadObject(ctx, scope, response.Object)
	s.releaseObject(scope, response.Object.ID)
	return data, hostStoreError(err)
}

func (s *HostStore) Save(ctx context.Context, key contract.SessionKey, kind contract.SessionStateKind, data []byte) error {
	ctx, release, err := s.transfer(ctx)
	if err != nil {
		return err
	}
	defer release()
	object, err := coreipc.DescribeObject(data)
	if err != nil {
		return err
	}
	scope := coreipc.Message{Operation: "session.begin", PointID: key.PointID}
	defer s.releaseObject(scope, object.ID)
	var accepted struct {
		ID string `json:"id"`
	}
	if err := s.connection.Request(ctx, scope, struct {
		Key    contract.SessionKey       `json:"key"`
		Kind   contract.SessionStateKind `json:"kind"`
		Object coreipc.Object            `json:"object"`
	}{key, kind, object}, &accepted); err != nil {
		return hostStoreError(err)
	}
	if accepted.ID != object.ID {
		return coreipc.ErrStale
	}
	if err := s.connection.WriteObject(ctx, scope, object, data); err != nil {
		return hostStoreError(err)
	}
	scope.Operation = "session.commit"
	return hostStoreError(s.connection.Request(ctx, scope, struct {
		ID string `json:"id"`
	}{object.ID}, nil))
}

func (s *HostStore) Delete(ctx context.Context, key contract.SessionKey) error {
	ctx, cancel := s.operation(ctx, 15*time.Second)
	defer cancel()
	return hostStoreError(s.connection.Request(ctx, coreipc.Message{Operation: "session.delete", PointID: key.PointID}, struct {
		Key contract.SessionKey `json:"key"`
	}{key}, nil))
}

func (s *HostStore) secret(ctx context.Context, id, kind string) (string, error) {
	ctx, cancel := s.operation(ctx, 15*time.Second)
	defer cancel()
	var reply struct {
		Value string `json:"value"`
	}
	if s.SessionKey == nil {
		return "", contract.ErrSessionScope
	}
	key, ok := s.SessionKey(id)
	if !ok {
		return "", contract.ErrSessionScope
	}
	err := s.connection.Request(ctx, coreipc.Message{Operation: "secret.get", PointID: id}, struct {
		Kind string              `json:"kind"`
		Key  contract.SessionKey `json:"key"`
	}{kind, key}, &reply)
	var fault *coreipc.Fault
	if errors.As(err, &fault) && fault.Code == "not_found" {
		return "", store.ErrSecretNotFound
	}
	if err != nil {
		return "", hostStoreError(err)
	}
	if len(reply.Value) > 16384 {
		return "", coreipc.ErrProtocol
	}
	return reply.Value, nil
}

func (s *HostStore) releaseObject(scope coreipc.Message, id string) {
	if !coreipc.ValidID(id) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	scope.Operation = "object.release"
	_ = s.connection.Request(ctx, scope, struct {
		ID string `json:"id"`
	}{id}, nil)
}
func (s *HostStore) Password(ctx context.Context, id string) (string, error) {
	return s.secret(ctx, id, "password")
}
func (s *HostStore) TOTP(ctx context.Context, id string) (string, error) {
	return s.secret(ctx, id, "totp")
}
