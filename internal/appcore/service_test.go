package appcore

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir(), store.NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st.Commit(0, func(cfg *model.Config) error {
		cfg.Settings.AggregateEnabled = false
		cfg.Settings.AutoReconnect = false
		cfg.Settings.HealthIntervalSec = 0
		cfg.Settings.AutoLoginOptIn = true
		cfg.Points = []model.AccessPoint{{ID: "point", Name: "gateway", Protocol: model.ProtocolATrust, Server: "vpn.example", Port: 443, Username: "user", AuthMode: "psw", InPool: true, Monitor: new(bool)}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword("point", "test-password"); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestConfigDesiredAndAppliedRemainDistinctAfterFailure(t *testing.T) {
	st := testStore(t)
	reject := false
	s := NewConfigService(st, func(model.Config) error {
		if reject {
			return errors.New("apply failure")
		}
		return nil
	})
	initial := s.Sync()
	if initial.State != "applied" {
		t.Fatal(initial)
	}
	reject = true
	_, status, err := s.Commit(initial.DesiredRevision, func(cfg *model.Config) error { cfg.Points[0].Name = "changed"; return nil })
	if !errors.Is(err, ErrRuntimeApply) || status.State != "failed" || status.AppliedRevision != initial.AppliedRevision || status.DesiredRevision == status.AppliedRevision {
		t.Fatalf("status %+v error %v", status, err)
	}
	if st.Config().Points[0].Name != "changed" {
		t.Fatal("saved authority rolled back")
	}
	if _, _, err := s.Commit(initial.DesiredRevision, func(*model.Config) error { return nil }); !errors.Is(err, store.ErrConfigConflict) {
		t.Fatal("old revision accepted", err)
	}
	reject = false
	if status := s.Sync(); status.State != "applied" || status.DesiredRevision != status.AppliedRevision {
		t.Fatal(status)
	}
}

type closingSession struct {
	unblock chan struct{}
	once    sync.Once
}

func (*closingSession) Dial(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("no dial")
}
func (*closingSession) Info() vpn.SessionInfo { return vpn.SessionInfo{} }
func (s *closingSession) Close() error        { <-s.unblock; return nil }

func newService(t *testing.T, connector vpn.Connector, recover bool) *Service {
	t.Helper()
	st := testStore(t)
	s, err := New(Options{Store: st, Credentials: StoredCredentials{Store: st}, Connector: connector, RecoverTransient: recover, Manager: vpn.ManagerOptions{SessionStates: vpn.NewMemorySessionStates()}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func awaitPoint(t *testing.T, s *Service, state string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, p := range s.Snapshot().Points {
			if p.State == state {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("did not reach %s: %+v", state, s.Snapshot())
}

func closeService(t *testing.T, s *Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestConstructionPassiveAndCloseReportsDeadline(t *testing.T) {
	var attempts atomic.Int32
	session := &closingSession{unblock: make(chan struct{})}
	s := newService(t, func(context.Context, model.AccessPoint, vpn.Credentials) (vpn.Session, error) {
		attempts.Add(1)
		return session, nil
	}, false)
	if attempts.Load() != 0 || s.Snapshot().State != "idle" {
		t.Fatal("construction started work")
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if attempts.Load() != 0 {
		t.Fatal("start restored an unrequested connection")
	}
	if err := s.PointCommand("connect", "point"); err != nil {
		t.Fatal(err)
	}
	awaitPoint(t, s, "online")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := s.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocking close reported success: %v", err)
	}
	if snap := s.Snapshot(); snap.State != "stopping" || snap.FirstFailure != "shutdown_timeout" {
		t.Fatalf("false completion: %+v", snap)
	}
	close(session.unblock)
	closeService(t, s)
}

func TestRecoveryRetriesOnlyTypedNetworkAndHonorsSixAttemptBudget(t *testing.T) {
	var attempts atomic.Int32
	s := newService(t, func(context.Context, model.AccessPoint, vpn.Credentials) (vpn.Session, error) {
		attempts.Add(1)
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("unreachable")}
	}, true)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer closeService(t, s)
	if err := s.PointCommand("connect", "point"); err != nil {
		t.Fatal(err)
	}
	awaitPoint(t, s, "error")
	for expected := 1; expected <= 6; expected++ {
		s.commands.Lock()
		s.mu.Lock()
		s.recovery["point"].next = time.Now().Add(-time.Second)
		s.mu.Unlock()
		s.recoverPoints()
		s.commands.Unlock()
		awaitPoint(t, s, "error")
		if attempts.Load() != int32(expected+1) {
			t.Fatalf("attempt %d has %d logins", expected, attempts.Load())
		}
	}
	s.commands.Lock()
	s.recoverPoints()
	s.commands.Unlock()
	if attempts.Load() != 7 || s.Snapshot().Points[0].RecoveryState != "retryExhausted" {
		t.Fatalf("unbounded retry: %+v", s.Snapshot())
	}
	if err := s.PointCommand("disconnect", "point"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	remaining := len(s.recovery)
	s.mu.Unlock()
	if remaining != 0 {
		t.Fatal("disconnect retained intent")
	}
}

func TestAuthenticationAnswerBoundToOriginalAttempt(t *testing.T) {
	a := NewAuthentication(nil)
	scope := LoginScope{PointID: "point", AttemptID: "attempt", Generation: 3}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := a.Host(scope).Challenge(ctx, vpn.Challenge{Kind: "sms", Tip: "safe"}); result <- err }()
	var pending []PendingAuth
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		pending = a.Pending()
		if len(pending) == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatal("no pending challenge")
	}
	wrong := scope
	wrong.Generation++
	if err := a.Answer(pending[0].ID, wrong, "123", false); !errors.Is(err, ErrAuthStale) {
		t.Fatal("cross-generation answer accepted", err)
	}
	if err := a.Answer(pending[0].ID, scope, "", true); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := a.Answer(pending[0].ID, scope, "late", false); !errors.Is(err, ErrAuthStale) {
		t.Fatal("late answer accepted", err)
	}
}
