package vpn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

type fakeSession struct {
	id      string
	info    SessionInfo
	dialErr error

	mu     sync.Mutex
	dials  []string
	done   chan struct{}
	close  sync.Once
	closed bool
}

func newFakeSession(id string) *fakeSession {
	return &fakeSession{id: id, info: SessionInfo{ClientIP: "10.0.0.1"}, done: make(chan struct{})}
}

func (f *fakeSession) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	f.mu.Lock()
	f.dials = append(f.dials, addr)
	err := f.dialErr
	closed := f.closed
	f.mu.Unlock()
	if closed {
		return nil, errors.New("closed")
	}
	if err != nil {
		return nil, err
	}
	a, b := net.Pipe()
	go func() {
		_, _ = io.WriteString(b, f.id)
		_ = b.Close()
	}()
	return a, nil
}

func (f *fakeSession) Info() SessionInfo { return f.info }

func (f *fakeSession) DialVPN(ctx context.Context, network, addr string) (net.Conn, error) {
	return f.Dial(ctx, network, addr)
}

func (f *fakeSession) Close() error {
	f.close.Do(func() {
		f.mu.Lock()
		f.closed = true
		f.mu.Unlock()
		close(f.done)
	})
	return nil
}

type fakeConnector struct {
	mu       sync.Mutex
	block    chan struct{}
	started  chan string
	fail     map[string]error
	sessions map[string]*fakeSession
}

func (f *fakeConnector) Connect(ctx context.Context, p model.AccessPoint, creds Credentials) (Session, error) {
	if f.started != nil {
		f.started <- p.ID
	}
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := f.fail[p.ID]; err != nil {
		return nil, err
	}
	s := newFakeSession(p.ID)
	f.mu.Lock()
	if f.sessions == nil {
		f.sessions = map[string]*fakeSession{}
	}
	f.sessions[p.ID] = s
	f.mu.Unlock()
	return s, nil
}

func (f *fakeConnector) session(id string) *fakeSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessions[id]
}

func testConfig(points ...model.AccessPoint) model.Config {
	s := model.DefaultSettings()
	s.AggregateEnabled = false
	s.HealthIntervalSec = 0
	cfg := model.Config{Version: model.CurrentVersion, Settings: s, Points: points}
	cfg.Normalize()
	for i := range cfg.Points {
		cfg.Points[i].SocksPort = 0
	}
	return cfg
}

func newTestManager(t *testing.T, c Connector, cfg model.Config) *Manager {
	t.Helper()
	bus := NewLogBus(100)
	m := NewManager(c, func(id string) (Credentials, error) {
		return Credentials{Login: "pw-for-test"}, nil
	}, bus, nil)
	t.Cleanup(m.Close)
	m.Apply(cfg)
	return m
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestConnectAllConcurrent(t *testing.T) {
	conn := &fakeConnector{
		block:   make(chan struct{}),
		started: make(chan string, 4),
	}
	cfg := testConfig(
		model.AccessPoint{ID: "a", Name: "A", Server: "a.example", Port: 443, Username: "u", AutoConnect: true, InPool: true},
		model.AccessPoint{ID: "b", Name: "B", Server: "b.example", Port: 443, Username: "u", AutoConnect: true, InPool: true},
	)
	m := newTestManager(t, conn.Connect, cfg)

	if n := m.ConnectAll(true); n != 2 {
		t.Fatalf("ConnectAll = %d", n)
	}
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case id := <-conn.started:
			seen[id] = true
		case <-time.After(3 * time.Second):
			t.Fatal("only one login started")
		}
	}
	if !seen["a"] || !seen["b"] {
		t.Errorf("started = %v", seen)
	}
	close(conn.block)
	waitFor(t, "both online", func() bool {
		online, _, _ := m.Counts()
		return online == 2
	})
	if _, _, total := m.Counts(); total != 2 {
		t.Errorf("total = %d", total)
	}
	m.DisconnectAll()
	waitFor(t, "both offline", func() bool {
		online, _, _ := m.Counts()
		return online == 0
	})
}

func TestLoginFailureIsReported(t *testing.T) {
	conn := &fakeConnector{fail: map[string]error{"a": errors.New("bad password")}}
	cfg := testConfig(model.AccessPoint{ID: "a", Name: "A", Server: "a.example", Port: 443, Username: "u", InPool: true})
	m := newTestManager(t, conn.Connect, cfg)
	m.Connect("a")
	waitFor(t, "error state", func() bool {
		v, _ := m.View("a")
		return v.State == StateError && v.Error != ""
	})
}

type drainingTestSession struct {
	*fakeSession
	draining chan struct{}
	release  chan struct{}
}

func (session *drainingTestSession) Close() error {
	close(session.draining)
	<-session.release
	return session.fakeSession.Close()
}

func TestApplyKeepsNewOfflinePointDisconnectedAfterEdit(t *testing.T) {
	const pointID = "point"
	config := testConfig(model.AccessPoint{ID: pointID, Server: "vpn.example.test", Port: 443, Username: "before", InPool: true})
	connector := &fakeConnector{}
	manager := newTestManager(t, connector.Connect, config)
	config.Points[0].Username = "after"
	manager.Apply(config)
	manager.taskWG.Wait()
	view, _ := manager.View(pointID)
	if view.State != StateOffline {
		t.Fatalf("state after editing an offline point = %s, want %s", view.State, StateOffline)
	}
}

func TestApplyReconnectHonorsDisconnectDuringSessionClose(t *testing.T) {
	for _, test := range []struct {
		name       string
		disconnect bool
		want       State
	}{
		{name: "settings change reconnects", want: StateOnline},
		{name: "manual disconnect cancels reconnect", disconnect: true, want: StateOffline},
	} {
		t.Run(test.name, func(t *testing.T) {
			const pointID = "point"
			oldSession := &drainingTestSession{
				fakeSession: newFakeSession(pointID),
				draining:    make(chan struct{}),
				release:     make(chan struct{}),
			}
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(oldSession.release) }) }
			config := testConfig(model.AccessPoint{ID: pointID, Server: "vpn.example.test", Port: 443, Username: "before", InPool: true})
			manager := newTestManager(t, func(_ context.Context, point model.AccessPoint, _ Credentials) (Session, error) {
				if point.Username == "before" {
					return oldSession, nil
				}
				return newFakeSession(point.ID), nil
			}, config)
			t.Cleanup(release)
			manager.Connect(pointID)
			waitFor(t, "original session online", func() bool {
				view, _ := manager.View(pointID)
				return view.State == StateOnline
			})
			config.Points[0].Username = "after"
			applied := make(chan struct{})
			go func() {
				defer close(applied)
				manager.Apply(config)
			}()
			select {
			case <-oldSession.draining:
			case <-time.After(2 * time.Second):
				t.Fatal("settings change did not stop the old session")
			}
			if test.disconnect {
				manager.Disconnect(pointID)
			}
			release()
			<-applied
			manager.taskWG.Wait()
			if test.disconnect {
				view, _ := manager.View(pointID)
				if view.State != test.want {
					t.Fatalf("state after manual disconnect = %s, want %s", view.State, test.want)
				}
				return
			}
			waitFor(t, "new session online", func() bool {
				view, _ := manager.View(pointID)
				return view.State == test.want
			})
		})
	}
}

type networkEndedSession struct {
	*drainingTestSession
	ended chan struct{}
}

func (s *networkEndedSession) Done() <-chan struct{} { return s.ended }

func (s *networkEndedSession) Err() error { return errors.New("network connection lost") }

func TestNetworkReconnectDoesNotRetryNewerLogin(t *testing.T) {
	const id = "network"
	previous := &networkEndedSession{
		drainingTestSession: &drainingTestSession{fakeSession: newFakeSession(id), draining: make(chan struct{}), release: make(chan struct{})},
		ended:               make(chan struct{}),
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(previous.release) }) }
	attempts := make(chan struct{}, 4)
	manualErr := errors.New("manual login rejected")
	manager := newTestManager(t, func(context.Context, model.AccessPoint, Credentials) (Session, error) {
		attempts <- struct{}{}
		select {
		case <-previous.ended:
			return nil, manualErr
		default:
			return previous, nil
		}
	}, testConfig(model.AccessPoint{ID: id, Server: "vpn.example.test", Port: 443, Username: "user"}))
	t.Cleanup(release)
	manager.reconnectDelay = time.Millisecond
	manager.Connect(id)
	waitFor(t, "original login", func() bool { view, _ := manager.View(id); return view.State == StateOnline })
	<-attempts
	close(previous.ended)
	select {
	case <-previous.draining:
	case <-time.After(2 * time.Second):
		t.Fatal("old session did not begin cleanup")
	}
	manager.Connect(id)
	waitFor(t, "manual login failure", func() bool { view, _ := manager.View(id); return view.Error == manualErr.Error() })
	<-attempts
	release()
	manager.connectWG.Wait()
	manager.taskWG.Wait()
	manager.connectWG.Wait()
	select {
	case <-attempts:
		t.Fatal("the previous session retried the newer failed login")
	default:
	}
}

func TestNetworkReconnectFollowsCurrentSettings(t *testing.T) {
	for _, test := range []struct {
		name       string
		disable    bool
		retryError error
		want       State
	}{
		{name: "network restored", want: StateOnline},
		{name: "network still unavailable", retryError: errors.New("network still unavailable"), want: StateError},
		{name: "auto reconnect disabled while waiting", disable: true, want: StateError},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const pointID = "gateway"
				previous := &networkEndedSession{
					drainingTestSession: &drainingTestSession{fakeSession: newFakeSession(pointID), draining: make(chan struct{}), release: make(chan struct{})},
					ended:               make(chan struct{}),
				}
				close(previous.release)
				config := testConfig(model.AccessPoint{ID: pointID, Server: "vpn.example.test", Port: 443, Username: "user"})
				attempts := 0
				manager := newTestManager(t, func(context.Context, model.AccessPoint, Credentials) (Session, error) {
					attempts++
					if attempts == 1 {
						return previous, nil
					}
					if test.retryError != nil {
						return nil, test.retryError
					}
					return newFakeSession(pointID), nil
				}, config)
				manager.Connect(pointID)
				synctest.Wait()
				close(previous.ended)
				synctest.Wait()
				view, _ := manager.View(pointID)
				if view.State != StateError || !view.RetryPending || view.Error != previous.Err().Error() {
					t.Fatalf("unexpected view while waiting to retry: %+v", view)
				}
				wantAttempts := 2
				if test.disable {
					config.Settings.AutoReconnect = false
					manager.Apply(config)
					view, _ = manager.View(pointID)
					if view.RetryPending || view.Error != previous.Err().Error() {
						t.Fatalf("disabling auto reconnect should keep only the failure reason: %+v", view)
					}
					config.Settings.AutoReconnect = true
					manager.Apply(config)
					wantAttempts = 1
				}
				time.Sleep(time.Minute)
				synctest.Wait()
				view, _ = manager.View(pointID)
				if view.State != test.want || view.RetryPending || attempts != wantAttempts {
					t.Fatalf("state=%v, retry pending=%v, attempts=%d; want %v, false, %d", view.State, view.RetryPending, attempts, test.want, wantAttempts)
				}
				if test.retryError != nil && view.Error != test.retryError.Error() {
					t.Fatalf("error = %q, want %q", view.Error, test.retryError)
				}
			})
		})
	}
}

type aliveTestSession struct {
	*fakeSession
	err error
}

func (session *aliveTestSession) CheckAlive(context.Context) (AliveStatus, error) {
	return AliveStatus{Code: 401, Message: "session expired"}, session.err
}

func TestSessionProbeRequiresConsecutiveInvalidReplies(t *testing.T) {
	const pointID = "gateway"
	session := &aliveTestSession{fakeSession: newFakeSession(pointID)}
	config := testConfig(model.AccessPoint{ID: pointID, Server: "vpn.example.test", Port: 443, Username: "user"})
	config.Settings.AutoReconnect = false
	manager := newTestManager(t, func(context.Context, model.AccessPoint, Credentials) (Session, error) {
		return session, nil
	}, config)
	manager.Connect(pointID)
	waitFor(t, "point online", func() bool { view, _ := manager.View(pointID); return view.State == StateOnline })
	manager.checkSession(pointID, pointID, session)
	session.err = context.DeadlineExceeded
	manager.checkSession(pointID, pointID, session)
	view, _ := manager.View(pointID)
	if view.State != StateOnline || view.Alive != "无法确认" || view.AliveErr != session.err.Error() {
		t.Fatalf("unexpected view after probe timeout: %+v", view)
	}
	session.err = nil
	manager.checkSession(pointID, pointID, session)
	if view, _ := manager.View(pointID); view.State != StateOnline {
		t.Fatalf("first invalid reply after a timeout disconnected the point: %+v", view)
	}
	manager.checkSession(pointID, pointID, session)
	if view, _ := manager.View(pointID); view.State != StateError || view.RetryPending || view.Alive != "已失效" {
		t.Fatalf("unexpected view after two consecutive invalid replies: %+v", view)
	}
}

func TestLegacyTunReleaseRestoresPointSession(t *testing.T) {
	const pointID = "gateway"
	connector := &fakeConnector{}
	manager := newTestManager(t, connector.Connect, testConfig(model.AccessPoint{ID: pointID, Server: "vpn.example.test", Port: 443, Username: "user"}))
	manager.Connect(pointID)
	waitFor(t, "point online before handover", func() bool { view, _ := manager.View(pointID); return view.State == StateOnline })
	previous := connector.session(pointID)
	manager.SetTunServed([]string{pointID})
	manager.SetTunServed(nil)
	if view, _ := manager.View(pointID); view.State == StateOnline && connector.session(pointID) == previous {
		t.Fatalf("point stayed online without a replacement session: %+v", view)
	}
	waitFor(t, "new point session online after TUN release", func() bool {
		view, _ := manager.View(pointID)
		return view.State == StateOnline && connector.session(pointID) != previous
	})
}

func TestAggregateFailover(t *testing.T) {
	conn := &fakeConnector{}
	cfg := testConfig(
		model.AccessPoint{ID: "a", Name: "A", Server: "a.example", Port: 443, Username: "u", InPool: true},
		model.AccessPoint{ID: "b", Name: "B", Server: "b.example", Port: 443, Username: "u", InPool: true},
	)
	cfg.Settings.Routing = model.RoutingFailover
	cfg.Settings.SharedExits = []routing.Group{{ID: "intranet", Pattern: "intranet.example", Protocol: "tcp", PortMin: 443, PortMax: 443, Gateways: []string{"a", "b"}}}
	m := newTestManager(t, conn.Connect, cfg)
	m.Connect("a")
	m.Connect("b")
	waitFor(t, "online", func() bool { online, _, _ := m.Counts(); return online == 2 })

	conn.session("a").mu.Lock()
	conn.session("a").dialErr = errors.New("tunnel down")
	conn.session("a").mu.Unlock()
	m.mu.Lock()
	for _, id := range []string{"a", "b"} {
		m.points[id].info.Resources = &workeripc.ResourceSnapshot{DomainRules: []workeripc.DomainRule{{Domain: "intranet.example", PortMin: 443, PortMax: 443, Protocol: "tcp"}}}
	}
	m.mu.Unlock()

	c, err := m.Dial(context.Background(), "tcp", "intranet.example:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	buf := make([]byte, 1)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "b" {
		t.Errorf("dial went through %q, want b", buf)
	}
	if got := len(conn.session("a").dials); got != 1 {
		t.Errorf("A tried %d times", got)
	}
	if got := len(conn.session("b").dials); got != 1 {
		t.Errorf("B tried %d times", got)
	}
}

func TestAggregateNoOnline(t *testing.T) {
	m := newTestManager(t, (&fakeConnector{}).Connect, testConfig())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Dial(ctx, "tcp", "x:1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled unmanaged request: %v", err)
	}
}

func TestMissingCredentials(t *testing.T) {
	conn := &fakeConnector{}
	cfg := testConfig(model.AccessPoint{ID: "a", Name: "A", Server: "a.example", Port: 443, Username: "u", InPool: true})
	bus := NewLogBus(50)
	m := NewManager(conn.Connect, func(string) (Credentials, error) {
		return Credentials{}, ErrNoCredentials
	}, bus, nil)
	t.Cleanup(m.Close)
	m.Apply(cfg)
	m.Connect("a")
	waitFor(t, "missing credentials", func() bool {
		v, _ := m.View("a")
		return v.State == StateError
	})
	v, _ := m.View("a")
	if v.Error == "" {
		t.Error("no message about the missing credentials")
	}
}

func TestApplyRemovesPoint(t *testing.T) {
	conn := &fakeConnector{}
	cfg := testConfig(model.AccessPoint{ID: "a", Name: "A", Server: "a.example", Port: 443, Username: "u", InPool: true})
	m := newTestManager(t, conn.Connect, cfg)
	m.Connect("a")
	waitFor(t, "online", func() bool { online, _, _ := m.Counts(); return online == 1 })

	m.Apply(testConfig())
	if len(m.Views()) != 0 {
		t.Error("removed point still shown")
	}
	if s := conn.session("a"); s != nil {
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if !closed {
			t.Error("removed point was not disconnected")
		}
	}
}

func TestViewsOrder(t *testing.T) {
	cfg := testConfig(
		model.AccessPoint{ID: "a", Name: "A", Server: "a.example", Port: 443, Username: "u"},
		model.AccessPoint{ID: "b", Name: "B", Server: "b.example", Port: 443, Username: "u"},
	)
	m := newTestManager(t, (&fakeConnector{}).Connect, cfg)
	views := m.Views()
	if len(views) != 2 || views[0].ID != "a" || views[1].ID != "b" {
		t.Errorf("views = %+v", views)
	}
}

func TestNodeSummary(t *testing.T) {
	v := View{BestNodes: map[string]string{"z": "1.1.1.1:443", "a": "2.2.2.2:443"}}
	lines := NodeSummary(v)
	if len(lines) != 2 || lines[0] != "a → 2.2.2.2:443" {
		t.Errorf("lines = %v", lines)
	}
}

var _ = fmt.Sprint

func TestLatencyModeSamplesEveryPoint(t *testing.T) {
	cfg := testConfig(
		model.AccessPoint{ID: "a", Name: "A", Server: "a.example", Port: 443, Username: "u", InPool: true},
		model.AccessPoint{ID: "b", Name: "B", Server: "b.example", Port: 443, Username: "u", InPool: true},
	)
	cfg.Settings.Routing = model.RoutingLatency
	m := newTestManager(t, (&fakeConnector{}).Connect, cfg)
	pool := m.online()
	if len(pool) != 0 {
		t.Fatal("points are online without a login")
	}
	m.mu.Lock()
	m.points["a"].state = StateOnline
	m.points["a"].sess = newFakeSession("a")
	m.points["b"].state = StateOnline
	m.points["b"].sess = newFakeSession("b")
	m.mu.Unlock()

	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		c, ok := m.pick(m.online(), model.RoutingLatency, map[string]bool{})
		if !ok {
			t.Fatal("no candidate")
		}
		seen[c.id] = true
	}
	if !seen["a"] || !seen["b"] {
		t.Errorf("latency mode picked %v before any measurement", seen)
	}

	m.recordSuccess("a", 10*time.Millisecond)
	m.recordSuccess("b", 50*time.Millisecond)
	for i := 0; i < 3; i++ {
		c, ok := m.pick(m.online(), model.RoutingLatency, map[string]bool{})
		if !ok || c.id != "a" {
			t.Fatalf("pick = %v, %v; want a", c.id, ok)
		}
	}
}

// A takeover must not be retried forever, and the delays must grow.
func TestLoginRetryDelays(t *testing.T) {
	if len(loginRetryDelays) == 0 {
		t.Fatal("重连退避不能为空")
	}
	prev := time.Duration(0)
	for i, d := range loginRetryDelays {
		if d <= 0 {
			t.Fatalf("第 %d 个退避必须为正，实际 %v", i, d)
		}
		if d < prev {
			t.Fatalf("退避应递增，第 %d 个 %v < %v", i, d, prev)
		}
		prev = d
	}
	if loginRetryDelays[0] > time.Minute {
		t.Fatalf("首次重试不应超过 1 分钟，实际 %v", loginRetryDelays[0])
	}
}
