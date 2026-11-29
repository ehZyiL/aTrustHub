package contract

import (
	"context"
	"errors"
	"net"
	"reflect"
)

// Reasons a source cannot be bound. The controller maps them to Waiting or
// Blocked instead of guessing.
var (
	// ErrPointMissing means the access point is gone from the configuration.
	ErrPointMissing = errors.New("接入点不存在")
	// ErrPointNotReady means the point exists but is not logged in yet.
	ErrPointNotReady = errors.New("接入点尚未连接")
	// ErrPointUnsupported means the point cannot prove strict dialing.
	ErrPointUnsupported = errors.New("接入点缺少严格分享能力")
	// ErrPointTunOwned means the old global TUN owns the tunnel.
	ErrPointTunOwned = errors.New("接入点已移交给系统 TUN")
	// ErrPointIsRelay refuses sharing a relay node, which would loop.
	ErrPointIsRelay = errors.New("不能分享局域网中继接入点")
)

// IsNil reports whether v holds nothing, including a typed nil pointer stored in
// an interface. A sink that returns a nil *T together with an error hands the
// controller an interface that is not nil: closing it would panic inside a
// constructor that only meant to refuse the access point.
func IsNil(v any) bool {
	if v == nil {
		return true
	}
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Func, reflect.Slice, reflect.Chan:
		return value.IsNil()
	}
	return false
}

// Source is the sharing host's view of one bound access point. The vpn package
// implements it; the relay server only knows this narrow shape.
//
// A Source is pinned to one endpoint pointer, ID and generation at acquisition.
// It never follows a reconnect: the controller finishes the old instance and
// acquires a new Source for the same access point.
type Source interface {
	// Snapshot returns the current effective (TCP-published) rules, epoch and
	// revision. It must fail rather than return a widened guess.
	Snapshot(ctx context.Context) (SourceSnapshot, error)
	// DialVPN opens a strict connection through the bound VPN for revision.
	// direct, blocked and unknown targets are refused, never dialed locally.
	DialVPN(ctx context.Context, revision, target string) (net.Conn, error)
	// ExchangeDNS resolves inside the bound session. ok is false when the
	// source cannot answer internal DNS at all.
	ExchangeDNS(ctx context.Context, revision string, query []byte) ([]byte, error)
	// Changes coalesces resource changes. The consumer re-reads Snapshot; it
	// does not count edges.
	Changes() <-chan struct{}
	// Done closes when the bound session or endpoint generation is gone.
	Done() <-chan struct{}
	// Close releases the adapter. It never logs out the VPN.
	Close() error
}

// Sink is what the controller needs from the outside world: secrets, interface
// discovery and the bound source factory. Tests inject fakes.
type Sink interface {
	// AcquireSource binds one access point. It fails when the point is not a
	// live, strictly capable, locally hosted VPN session.
	AcquireSource(ctx context.Context, pointID string) (Source, error)
	// PointName is the display name of an access point.
	PointName(pointID string) string
	// PointExists reports whether the configuration still has the point.
	PointExists(pointID string) bool
}
