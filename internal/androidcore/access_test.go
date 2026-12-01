package androidcore

import (
	"context"
	"encoding/json"
	"net"
	"testing"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/miekg/dns"
)

type dnsReplyUnderlay struct{ rcode int }

func (d *dnsReplyUnderlay) DialContext(context.Context, string, string) (net.Conn, error) {
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		wire := &dns.Conn{Conn: b}
		q, err := wire.ReadMsg()
		if err != nil {
			return
		}
		_ = wire.WriteMsg(new(dns.Msg).SetRcode(q, d.rcode))
	}()
	return a, nil
}
func (*dnsReplyUnderlay) ExcludeIP(net.IP) {}
func (*dnsReplyUnderlay) Close() error     { return nil }

func TestDNSResponseFailuresNoDataAndCancellation(t *testing.T) {
	for _, rcode := range []int{dns.RcodeSuccess, dns.RcodeNameError, dns.RcodeRefused, dns.RcodeServerFailure} {
		events := accesslog.New("run")
		m := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, AccessObserver: events})
		d := mobileDNS{manager: m, original: &dnsReplyUnderlay{rcode}, servers: []string{"192.0.2.53"}, slots: make(chan struct{}, 1), current: func() bool { return true }}
		query, _ := new(dns.Msg).SetQuestion("public.test.", dns.TypeA).Pack()
		result, err := d.exchange(context.Background(), query)
		if err != nil || len(result) == 0 {
			t.Fatal(err)
		}
		p, _ := events.Page(accesslog.PageRequest{})
		if rcode == dns.RcodeSuccess {
			if len(p.Events) != 0 {
				t.Fatal("no-data is not failure", p)
			}
		} else {
			if len(p.Events) != 1 || p.Events[0].Managed || p.Events[0].Kind != "dns" || p.Events[0].AttemptCount != 1 {
				t.Fatal(p)
			}
			want := map[int]string{dns.RcodeNameError: "dns_nxdomain", dns.RcodeRefused: "dns_refused", dns.RcodeServerFailure: "dns_failed"}[rcode]
			if p.Events[0].ErrorCode != want {
				t.Fatal(p)
			}
		}
		m.Close()
	}
}

func TestDNSGuardLimitRestrictedAndCancelAreDistinct(t *testing.T) {
	events := accesslog.New("run")
	m := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, AccessObserver: events})
	defer m.Close()
	d := mobileDNS{manager: m, original: &forbiddenUnderlay{}, domains: []string{"private.test"}, slots: make(chan struct{}, 1), current: func() bool { return true }}
	query, _ := new(dns.Msg).SetQuestion("app.private.test.", dns.TypeA).Pack()
	_, _ = d.exchange(context.Background(), query)
	d.slots <- struct{}{}
	_, _ = d.exchange(context.Background(), query)
	<-d.slots
	any, _ := new(dns.Msg).SetQuestion("app.private.test.", dns.TypeANY).Pack()
	_, _ = d.exchange(context.Background(), any)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = d.exchange(ctx, query)
	p, _ := events.Page(accesslog.PageRequest{})
	if len(p.Events) != 3 {
		t.Fatal(p)
	}
	for i, want := range []string{"gateway_offline", "flow_limit", "dns_query_unsupported"} {
		if p.Events[i].ErrorCode != want || !p.Events[i].Managed {
			t.Fatal(p.Events[i])
		}
	}
}

func TestAccessCommandCursorsIndependentFromConfig(t *testing.T) {
	s := accesslog.New("run")
	s.Observe(accesslog.Event{Kind: "connect", Entry: "tun", Outcome: "failure", ErrorCode: "timeout"})
	request := coreipc.Message{Operation: "access.page", ConfigRevision: 999, Payload: json.RawMessage(`{"limit":32}`)}
	value, err := accessCommand(request, s)
	if err != nil {
		t.Fatal(err)
	}
	p := value.(accesslog.Page)
	request.Operation = "access.clear"
	request.Payload, _ = json.Marshal(map[string]any{"runId": p.RunID, "clearEpoch": p.ClearEpoch})
	if _, err = accessCommand(request, s); err != nil {
		t.Fatal(err)
	}
	if _, err = accessCommand(request, s); err == nil {
		t.Fatal("stale clear accepted")
	}
}
