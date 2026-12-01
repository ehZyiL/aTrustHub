// Package accesslog records bounded, structured network operation outcomes.
// It never retains URLs, raw errors, credentials, or packet contents.
package accesslog

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/workeripc"
	"golang.org/x/net/idna"
)

const SchemaVersion = 1

type Target struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

type Attempt struct {
	PointID         string `json:"pointId,omitempty"`
	Generation      int    `json:"generation"`
	ResourceVersion string `json:"resourceVersion,omitempty"`
	Outcome         string `json:"outcome"`
	ErrorCode       string `json:"errorCode,omitempty"`
	ElapsedMS       int64  `json:"elapsedMs"`
}

type Event struct {
	SchemaVersion   int       `json:"schemaVersion"`
	RunID           string    `json:"runId"`
	Sequence        uint64    `json:"sequence"`
	EventID         string    `json:"eventId"`
	StartedAt       int64     `json:"startedAt"`
	FinishedAt      int64     `json:"finishedAt"`
	ElapsedMS       int64     `json:"elapsedMs"`
	Kind            string    `json:"kind"`
	Entry           string    `json:"entry"`
	Outcome         string    `json:"outcome"`
	Stage           string    `json:"stage"`
	ErrorCode       string    `json:"errorCode,omitempty"`
	Target          Target    `json:"target"`
	Managed         bool      `json:"managed"`
	RuleID          string    `json:"ruleId,omitempty"`
	PlannedPointIDs []string  `json:"plannedPointIds"`
	ActualPointID   string    `json:"actualPointId,omitempty"`
	Attempts        []Attempt `json:"attempts"`
	AttemptCount    int       `json:"attemptCount"`
	Omitted         bool      `json:"omitted"`
	NetworkEpoch    uint64    `json:"networkEpoch"`
	TUNEpoch        uint64    `json:"tunEpoch"`
}

type Observer interface{ Observe(Event) }
type contextKey struct{}
type operationKey struct{}
type Metadata struct {
	Entry                  string
	NetworkEpoch, TUNEpoch uint64
}

// WithMetadata is for trusted host adapters, never remote proxy metadata.
func WithMetadata(ctx context.Context, m Metadata) context.Context {
	return context.WithValue(ctx, contextKey{}, m)
}

type Operation struct {
	Event    Event
	started  time.Time
	observer Observer
	context  context.Context
	once     sync.Once
	failed   bool
}

// Begin reuses an enclosing operation. Only the owner calls Finish, so mapped
// capture and its nested route dial produce exactly one terminal event.
func Begin(ctx context.Context, observer Observer, kind, entry, network, address string) (context.Context, *Operation, bool) {
	if op, ok := ctx.Value(operationKey{}).(*Operation); ok {
		return ctx, op, false
	}
	meta, _ := ctx.Value(contextKey{}).(Metadata)
	if meta.Entry != "" {
		entry = meta.Entry
	}
	op := &Operation{started: time.Now(), observer: observer, context: ctx}
	op.Event = Event{SchemaVersion: SchemaVersion, StartedAt: op.started.UnixMilli(), Kind: kind, Entry: entry,
		Target: ParseTarget(network, address), PlannedPointIDs: []string{}, Attempts: []Attempt{},
		NetworkEpoch: meta.NetworkEpoch, TUNEpoch: meta.TUNEpoch}
	return context.WithValue(ctx, operationKey{}, op), op, true
}

func (o *Operation) AddAttempt(point string, generation int, version string, elapsed time.Duration, err error) {
	o.Event.AttemptCount++
	outcome, code := "success", ""
	if err != nil {
		outcome, code = "failure", ErrorCode(err)
		o.failed = true
	}
	if len(o.Event.Attempts) < 8 {
		o.Event.Attempts = append(o.Event.Attempts, Attempt{PointID: point, Generation: generation, ResourceVersion: version, Outcome: outcome, ErrorCode: code, ElapsedMS: max(0, elapsed.Milliseconds())})
	} else {
		o.Event.Omitted = true
	}
	if err == nil {
		o.Event.ActualPointID = point
	}
}

func (o *Operation) Finish(err error) {
	o.once.Do(func() {
		if errors.Is(o.context.Err(), context.Canceled) {
			err = context.Canceled
		}
		o.Event.FinishedAt, o.Event.ElapsedMS = time.Now().UnixMilli(), max(0, time.Since(o.started).Milliseconds())
		o.Event.Outcome = "success"
		if err != nil {
			o.Event.Outcome, o.Event.ErrorCode = "failure", ErrorCode(err)
			if o.Event.ErrorCode == "canceled" {
				o.Event.Outcome = "canceled"
			}
			if o.Event.Stage == "" {
				o.Event.Stage = Stage(o.Event.ErrorCode)
			}
		} else {
			if o.failed {
				o.Event.Outcome = "recovered"
			}
			o.Event.Stage = map[string]string{"dns": "dns_complete", "connect": "tcp_established", "udp_ready": "udp_ready"}[o.Event.Kind]
		}
		if o.observer != nil {
			o.observer.Observe(o.Event)
		}
	})
}

type codedError struct {
	code  string
	cause error
}

func (e codedError) Error() string {
	if e.cause != nil {
		return e.cause.Error()
	}
	return e.code
}
func (e codedError) Unwrap() error          { return e.cause }
func WithCode(err error, code string) error { return codedError{code: code, cause: err} }
func Failure(code string) error             { return WithCode(nil, code) }

func ValidCode(code string) bool {
	switch code {
	case "", "canceled", "timeout", "refused", "unreachable", "connect_failed", "dns_failed", "dns_nxdomain", "dns_refused", "dns_query_unsupported", "dns_invalid_reply", "mapping_expired", "policy_blocked", "gateway_offline", "resource_changed", "flow_limit", "ownership_conflict", "unsupported", "invalid_target", "history_unverified":
		return true
	}
	return false
}

func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var coded codedError
	if errors.As(err, &coded) && coded.code != "" && ValidCode(coded.code) {
		return coded.code
	}
	if errors.Is(err, net.ErrClosed) {
		return "resource_changed"
	}
	var n net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &n) && n.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "unreachable"
	}
	var relayError *relaycontract.Error
	if errors.As(err, &relayError) && relayError != nil {
		switch relayError.Code {
		case relaycontract.CodeDialTimeout:
			return "timeout"
		case relaycontract.CodeResourceDenied, relaycontract.CodeDNSUnauthorized, relaycontract.CodeInvalidCredentials:
			return "policy_blocked"
		case relaycontract.CodeStaleResources, relaycontract.CodeShareClosed, relaycontract.CodeSessionExpired:
			return "resource_changed"
		case relaycontract.CodeVPNUnavailable:
			return "gateway_offline"
		case relaycontract.CodeBusy:
			return "flow_limit"
		case relaycontract.CodeProtocolUnsupported:
			return "unsupported"
		}
		// TargetUnreachable is a generic upstream failure in this contract;
		// its message cannot prove an IP reachability or refusal diagnosis.
		return "connect_failed"
	}
	r := workeripc.ConnectionResult(nil, err)
	if workeripc.ValidFlowResult(r) {
		if code := map[string]string{"dns": "dns_failed", "alias": "mapping_expired", "denied": "policy_blocked", "canceled": "canceled", "timeout": "timeout", "refused": "refused", "unreachable": "unreachable", "busy": "flow_limit"}[r.Failure]; code != "" {
			return code
		}
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		if dns.IsNotFound {
			return "dns_nxdomain"
		}
		return "dns_failed"
	}
	return "connect_failed"
}

func Stage(code string) string {
	switch code {
	case "dns_failed", "dns_nxdomain", "dns_refused", "dns_invalid_reply", "dns_query_unsupported":
		return "dns"
	case "policy_blocked", "ownership_conflict", "history_unverified", "unsupported", "invalid_target":
		return "policy"
	case "mapping_expired":
		return "mapping"
	case "gateway_offline", "resource_changed":
		return "session"
	case "flow_limit":
		return "capacity"
	case "canceled":
		return "canceled"
	default:
		return "connect"
	}
}

func ParseTarget(network, address string) Target {
	host, port, err := net.SplitHostPort(address)
	n, e := strconv.Atoi(port)
	protocol := strings.TrimSuffix(network, "4")
	if err != nil || e != nil || n < 1 || n > 65535 || protocol != "tcp" && protocol != "udp" && protocol != "dns" {
		return Target{}
	}
	host = validHost(host)
	if host == "" {
		return Target{}
	}
	return Target{Host: host, Port: n, Protocol: protocol}
}

func validHost(host string) string {
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is4() {
			return ip.String()
		}
		return ""
	}
	host, err := idna.Lookup.ToASCII(strings.TrimSuffix(strings.ToLower(host), "."))
	if err != nil || len(host) > 253 {
		return ""
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return ""
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return ""
			}
		}
	}
	return host
}
