package vpn

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
)

func TestManagerWorkAuthorizationBlocksAndResumes(t *testing.T) {
	portProbe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := portProbe.Addr().(*net.TCPAddr).Port
	pointProbe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		portProbe.Close()
		t.Fatal(err)
	}
	pointPort := pointProbe.Addr().(*net.TCPAddr).Port
	_ = pointProbe.Close()
	_ = portProbe.Close()

	configuration := model.Config{Settings: model.DefaultSettings()}
	configuration.Settings.ListenHost = "0.0.0.0"
	configuration.Settings.ProxyPassword = "0123456789abcdef"
	configuration.Settings.AggregatePort = port
	configuration.Settings.AggregateEnabled = true
	configuration.Settings.HealthIntervalSec = 0
	configuration.Points = []model.AccessPoint{{ID: "point", SocksPort: pointPort}}
	connector := &fakeConnector{}
	manager := NewManagerWithOptions(connector.Connect, func(string) (Credentials, error) {
		return Credentials{Login: "test-password"}, nil
	}, nil, nil, ManagerOptions{RequireWorkAuthorization: true})
	defer manager.Close()
	manager.Apply(configuration)
	manager.Start()
	if manager.Aggregate().Running || manager.ConnectAll(false) != 0 {
		t.Fatal("locked manager started business")
	}
	if err := manager.ConnectAt("point", -1); !errors.Is(err, ErrWorkAuthorization) {
		t.Fatalf("locked connect returned %v", err)
	}
	if _, _, err := manager.SelectMappedDNS(nil); !errors.Is(err, ErrWorkAuthorization) {
		t.Fatalf("locked mapped DNS returned %v", err)
	}
	if _, err := manager.ExchangeResourceDNS(t.Context(), nil); !errors.Is(err, ErrWorkAuthorization) {
		t.Fatalf("locked DNS exchange returned %v", err)
	}
	var dialCount atomic.Int32
	peer := make(chan net.Conn, 1)
	ctx := WithOriginalDial(t.Context(), func(context.Context, string, string) (net.Conn, error) {
		dialCount.Add(1)
		conn, otherEnd := net.Pipe()
		peer <- otherEnd
		return conn, nil
	})
	addr := "192.0.2.22:443"
	if _, err := manager.Dial(ctx, "tcp", addr); !errors.Is(err, ErrWorkAuthorization) || dialCount.Load() != 0 {
		t.Fatalf("locked manager reached the original network: %v", err)
	}
	manager.SetWorkAuthorized(true)
	aggregate := manager.Aggregate()
	host, _, err := net.SplitHostPort(aggregate.Addr)
	if !aggregate.Running || err != nil || host != "127.0.0.1" {
		t.Fatalf("authorized aggregate did not bind to loopback: %+v", aggregate)
	}
	if err := manager.ConnectAt("point", -1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "point online", func() bool {
		view, _ := manager.View("point")
		return view.State == StateOnline
	})
	manager.mu.RLock()
	proxyAddr := manager.points["point"].proxy.Addr()
	manager.mu.RUnlock()
	if host, _, err := net.SplitHostPort(proxyAddr.String()); err != nil || host != "127.0.0.1" {
		t.Fatalf("authorized per-point listener bound to %v", proxyAddr)
	}
	conn, err := manager.Dial(ctx, "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	otherEnd := <-peer
	defer otherEnd.Close()
	manager.SetWorkAuthorized(false)
	if manager.Aggregate().Running {
		t.Fatal("aggregate remained open after revocation")
	}
	if err := otherEnd.SetReadDeadline(time.Now().Add(time.Second)); err != nil && !errors.Is(err, net.ErrClosed) && err.Error() != "io: read/write on closed pipe" {
		t.Fatal(err)
	}
	var received [1]byte
	if _, err := otherEnd.Read(received[:]); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("previously established flow did not close: %v", err)
	} else if networkErr, ok := err.(net.Error); ok && networkErr.Timeout() {
		t.Fatalf("previously established flow timed out instead of closing: %v", err)
	}
	manager.SetWorkAuthorized(true)
	if !manager.Aggregate().Running {
		t.Fatal("aggregate did not resume after reauthorization")
	}
}

func TestManagerWorkAuthorizationDropsLateDialAfterReauthorization(t *testing.T) {
	manager := NewManagerWithOptions(nil, nil, nil, nil, ManagerOptions{RequireWorkAuthorization: true})
	defer manager.Close()
	manager.SetWorkAuthorized(true)
	started := make(chan struct{})
	finishDial := make(chan struct{})
	conn, peer := net.Pipe()
	defer peer.Close()
	ctx := WithOriginalDial(t.Context(), func(context.Context, string, string) (net.Conn, error) {
		close(started)
		<-finishDial
		return conn, nil
	})
	result := make(chan error, 1)
	go func() {
		_, err := manager.Dial(ctx, "tcp", "192.0.2.22:443")
		result <- err
	}()
	select {
	case <-started:
	case err := <-result:
		t.Fatalf("dial exited before entering original network: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("original dial did not start")
	}
	manager.SetWorkAuthorized(false)
	manager.SetWorkAuthorized(true)
	close(finishDial)
	if err := <-result; !errors.Is(err, ErrWorkAuthorization) {
		t.Fatalf("old run published a connection: %v", err)
	}
}
