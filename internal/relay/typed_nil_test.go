package relay

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

// A sink binds a concrete *T and converts it to Source on the way out, so its
// error path hands over a nil *T stored in a non-nil interface. These counters
// record every call on such a value: the controller must never make one.
var typedNilCalls int

type typedNilSource struct{}

func (s *typedNilSource) Snapshot(context.Context) (SourceSnapshot, error) {
	typedNilCalls++
	return SourceSnapshot{}, nil
}

func (s *typedNilSource) DialVPN(context.Context, string, string) (net.Conn, error) {
	typedNilCalls++
	return nil, errors.New("typed nil source")
}

func (s *typedNilSource) ExchangeDNS(context.Context, string, []byte) ([]byte, error) {
	typedNilCalls++
	return nil, errors.New("typed nil source")
}

func (s *typedNilSource) Changes() <-chan struct{} {
	typedNilCalls++
	return nil
}

func (s *typedNilSource) Done() <-chan struct{} {
	typedNilCalls++
	return nil
}

func (s *typedNilSource) Close() error {
	typedNilCalls++
	return nil
}

// typedNilSink is the shape of the real desktop sink: the access point exists
// but its VPN session is not up yet, and the manager refuses by returning
// (*vpn.RelayShareSource)(nil) with an error.
type typedNilSink struct{}

func (typedNilSink) AcquireSource(context.Context, string) (Source, error) {
	var source *typedNilSource
	return source, ErrPointNotReady
}

func (typedNilSink) PointName(string) string { return "接入点" }

func (typedNilSink) PointExists(string) bool { return true }

func TestCloseInstanceIgnoresTypedNilSource(t *testing.T) {
	typedNilCalls = 0
	var source *typedNilSource
	if err := closeInstance(context.Background(), nil, source); err != nil {
		t.Fatalf("closeInstance: %v", err)
	}
	if typedNilCalls != 0 {
		t.Fatalf("closed a typed nil source %d times; cleanup must treat it as absent", typedNilCalls)
	}
}

// TestRestoreWaitingPointIgnoresTypedNilSource is the restart shape that used to
// crash the window: a persisted share is resumed before its access point logs
// in, prepareInstance fails and its cleanup closes a typed nil source.
func TestRestoreWaitingPointIgnoresTypedNilSource(t *testing.T) {
	typedNilCalls = 0
	persistence := newFakePersistence()
	persistence.settings = Settings{
		Enabled:       true,
		PointID:       "point-1",
		InterfaceName: "lo-test",
		PreferredIPv4: "127.0.0.1",
		ShareID:       "share-1",
		Fingerprint:   strings.Repeat("a", 64),
	}
	nets := loopbackNets()
	controller := NewController(persistence, typedNilSink{}, nets, nil, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = controller.Shutdown(ctx)
	})
	if err := controller.Restore(context.Background()); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if typedNilCalls != 0 {
		t.Fatalf("restore touched a typed nil source %d times", typedNilCalls)
	}
	if got := controller.View().State; got != StateWaiting {
		t.Fatalf("state = %s, want %s while the access point is offline", got, StateWaiting)
	}
}
