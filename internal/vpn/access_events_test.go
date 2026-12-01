package vpn

import (
	"context"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/routing"
)

func TestAccessEventsOneTerminalPerRouteAndFallback(t *testing.T) {
	for _, recovered := range []bool{false, true} {
		a, b := routeTestSession("A"), routeTestSession("B")
		a.dial = func(context.Context) (net.Conn, error) { return nil, syscall.ECONNREFUSED }
		if !recovered {
			b.dial = func(context.Context) (net.Conn, error) { return nil, context.DeadlineExceeded }
		}
		settings := model.DefaultSettings()
		settings.Routing = model.RoutingFailover
		settings.SharedExits = []routing.Group{{ID: "same", Pattern: "b.test", Protocol: "tcp", PortMin: 443, PortMax: 443, Gateways: []string{"A", "B"}}}
		m := routeTestManager(t, settings, a, b)
		s := accesslog.New("run")
		m.accessObserver = s
		conn, _ := m.Dial(context.Background(), "tcp", "b.test:443")
		if conn != nil {
			conn.Close()
		}
		p, _ := s.Page(accesslog.PageRequest{})
		if len(p.Events) != 1 {
			t.Fatal(p)
		}
		e := p.Events[0]
		if e.AttemptCount != 2 || len(e.Attempts) != 2 || !e.Managed || e.Attempts[0].ErrorCode != "refused" {
			t.Fatal(e)
		}
		if recovered && (e.Outcome != "recovered" || e.ActualPointID != "B") || !recovered && (e.Outcome != "failure" || e.ErrorCode != "timeout") {
			t.Fatal(e)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _ = m.Dial(ctx, "tcp", "b.test:443")
		p, _ = s.Page(accesslog.PageRequest{})
		if len(p.Events) != 1 {
			t.Fatal("cancellation stored", p)
		}
	}
}

func TestAccessEventsBudgetPolicyOfflineAndMapping(t *testing.T) {
	session := routeTestSession("B")
	session.dial = func(ctx context.Context) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() }
	settings := model.DefaultSettings()
	settings.TotalTimeoutMS = 5
	settings.DialTimeoutMS = 100
	m := routeTestManager(t, settings, session)
	s := accesslog.New("run")
	m.accessObserver = s
	_, _ = m.Dial(context.Background(), "tcp", "b.test:443")
	_, _ = m.Dial(context.Background(), "tcp", "b.test:80")
	m.Disconnect("B")
	_, _ = m.Dial(context.Background(), "tcp", "b.test:443")
	ctx := WithOriginalDial(context.Background(), func(context.Context, string, string) (net.Conn, error) { t.Error("mapped escaped"); return nil, nil })
	ctx = accesslog.WithMetadata(ctx, accesslog.Metadata{Entry: "tun", NetworkEpoch: 3, TUNEpoch: 8})
	_, _ = m.DialCaptured(ctx, "tcp4", "198.19.0.4:443")
	p, _ := s.Page(accesslog.PageRequest{})
	if len(p.Events) != 4 {
		t.Fatal(p)
	}
	for i, want := range []string{"timeout", "policy_blocked", "gateway_offline", "mapping_expired"} {
		if p.Events[i].ErrorCode != want || !p.Events[i].Managed {
			t.Fatal(i, p.Events[i])
		}
	}
	if p.Events[3].Entry != "tun" || p.Events[3].TUNEpoch != 8 {
		t.Fatal(p.Events[3])
	}
	if p.Events[0].ElapsedMS > time.Second.Milliseconds() {
		t.Fatal("budget changed")
	}
}

func TestBoundPublicFailureDoesNotBecomeManagedByLauncherBinding(t *testing.T) {
	m := routeTestManager(t, model.DefaultSettings(), routeTestSession("B"))
	s := accesslog.New("run")
	m.accessObserver = s
	ctx := WithOriginalDial(context.Background(), func(context.Context, string, string) (net.Conn, error) { return nil, syscall.ECONNREFUSED })
	_, sessions, _ := m.routeSnapshot("B")
	bound := sessions["B"]
	_, _ = m.dialBound(ctx, "tcp", "public.test:443", "B", bound.gen, bound.endpoint, false)
	p, _ := s.Page(accesslog.PageRequest{})
	if len(p.Events) != 1 || p.Events[0].Managed || len(p.Events[0].PlannedPointIDs) != 0 {
		t.Fatal("bound public failure was called managed", p)
	}
}

func TestPublicUDPDoesNotEvictUnreadManagedFailure(t *testing.T) {
	session := routeTestSession("B")
	session.dial = func(context.Context) (net.Conn, error) { return nil, syscall.ECONNREFUSED }
	m := routeTestManager(t, model.DefaultSettings(), session)
	events := accesslog.New("run")
	m.accessObserver = events
	_, _ = m.Dial(context.Background(), "tcp", "b.test:443")
	ctx := WithOriginalDial(context.Background(), func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("public UDP should remain unsupported")
		return nil, nil
	})
	for range accesslog.MaxFailures {
		_, _ = m.DialCapturedUDP(ctx, "192.0.2.99:443")
	}
	page, err := events.Page(accesslog.PageRequest{ManagedOnly: true})
	if err != nil || len(page.Events) != 1 || page.Events[0].Target.Host != "b.test" || !page.Gap {
		t.Fatal("public UDP displaced unread intranet failure", page, err)
	}
}
