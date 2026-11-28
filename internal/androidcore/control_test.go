package androidcore

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"testing"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/netpolicy"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
	"github.com/ehzyil/connect-hub/internal/workeripc"
	"github.com/miekg/dns"
)

func TestRoutePlanRestoresRejectionWithoutAuthorization(t *testing.T) {
	plan, guards, err := buildRoutePlan(RoutePlan{}, []string{"192.168.1.7/24"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(guards) != 0 || len(plan.Gateways) != 0 || len(plan.Routes) != 2 {
		t.Fatalf("unexpected grant: %+v", plan)
	}
	manager := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, SessionStates: vpn.NewMemorySessionStates()})
	defer manager.Close()
	c := NewTUNController(context.Background(), manager, NetworkPolicy{Epoch: 1}, func() uint64 { return 1 })
	defer c.Close()
	prepared, err := c.Prepare(1, PrepareTUN{PhysicalPrefixes: []string{"192.168.1.7/24"}, ApplicationMode: "all"})
	if err != nil {
		t.Fatal(err)
	}
	status, err := c.Abort(AbortTUN{PlanID: prepared.ID, Established: true})
	if err != nil || status.State != "failed_protected" {
		t.Fatalf("lost rejection after establish: %+v %v", status, err)
	}
}

func TestRoutePlanRejectsPhysicalOverlapAndKeepsHistory(t *testing.T) {
	gateway := routing.Gateway{ID: "p", Online: true, Current: &workeripc.ResourceSnapshot{IPRules: []workeripc.IPRule{{Min: "10.0.0.1", Max: "10.0.0.1", PortMin: 443, PortMax: 443, Protocol: "tcp"}}}}
	if _, _, err := buildRoutePlan(RoutePlan{}, []string{"10.0.0.2/24"}, nil, []routing.Gateway{gateway}); err == nil {
		t.Fatal("overlap accepted")
	}
	plan, guards, err := buildRoutePlan(RoutePlan{}, []string{"192.168.1.2/24"}, []netpolicy.Range{{Min: "10.0.0.1", Max: "10.0.0.1"}}, nil)
	if err != nil || len(guards) != 1 {
		t.Fatalf("history lost: %v %+v", err, guards)
	}
	found := false
	for _, route := range plan.Routes {
		if route == "10.0.0.1/32" {
			found = true
		}
	}
	if !found {
		t.Fatal("history route absent")
	}
}

func TestPrepareKeepsGatewayUnderscoreNamesWithoutBlockingCapture(t *testing.T) {
	manager := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, SessionStates: vpn.NewMemorySessionStates()})
	defer manager.Close()
	c := NewTUNController(context.Background(), manager, NetworkPolicy{Epoch: 1}, func() uint64 { return 1 })
	defer c.Close()
	resourcePlan, _, err := buildRoutePlan(RoutePlan{}, []string{"192.168.1.7/24"}, nil,
		[]routing.Gateway{{ID: "point", Current: &workeripc.ResourceSnapshot{
			DomainRules: []workeripc.DomainRule{{Domain: "service_name.corp.test"}},
		}}})
	if err != nil || !slices.Contains(resourcePlan.GuardDomains, "service_name.corp.test") {
		t.Fatal("gateway attribution missing from route plan")
	}
	for _, mode := range []string{"all", "include"} {
		request := PrepareTUN{PhysicalPrefixes: []string{"192.168.1.7/24"}, ApplicationMode: mode,
			GuardDomains: append(slices.Clone(resourcePlan.GuardDomains), ".apps.corp.test", "*.other.corp.test")}
		if mode == "include" {
			request.Packages = []string{"example.app"}
		}
		plan, err := c.Prepare(1, request)
		if err != nil {
			t.Fatalf("%s capture blocked by a gateway DNS name: %v", mode, err)
		}
		if !slices.Contains(plan.GuardDomains, "service_name.corp.test") || len(plan.GuardDomains) != 3 {
			t.Fatal("gateway attribution was discarded")
		}
		if _, err := c.Abort(AbortTUN{PlanID: plan.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for _, domain := range []string{"", ".", "*", "*corp.test", "a..test", "bad/name.test", "bad\nname.test", "*."} {
		if _, err := c.Prepare(1, PrepareTUN{PhysicalPrefixes: []string{"192.168.1.7/24"}, ApplicationMode: "all", GuardDomains: []string{domain}}); err == nil {
			t.Fatal("malformed guard accepted")
		}
	}
}

func TestCaptureVersionIncludesHistoryAndRouteIdentity(t *testing.T) {
	gateway := routing.Gateway{ID: "point", Generation: 1, Version: "current", Online: true,
		Known: &workeripc.ResourceSnapshot{DomainRules: []workeripc.DomainRule{{Domain: "old.corp.test"}}}}
	before := captureVersion(1, versions([]routing.Gateway{gateway}))
	for _, change := range []func(*routing.Gateway){
		func(g *routing.Gateway) { g.ID = "other" },
		func(g *routing.Gateway) { g.Generation++ },
		func(g *routing.Gateway) { g.Version = "new" },
		func(g *routing.Gateway) { g.Online = false },
		func(g *routing.Gateway) { g.Excluded = true },
		func(g *routing.Gateway) { g.Known = nil },
	} {
		changed := gateway
		change(&changed)
		if captureVersion(1, versions([]routing.Gateway{changed})) == before {
			t.Fatal("route identity change did not invalidate capture version")
		}
	}
}

func TestTUNSnapshotVersionIncludesConfigurationAndExcludedGateways(t *testing.T) {
	manager := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, SessionStates: vpn.NewMemorySessionStates()})
	defer manager.Close()
	cfg := model.Config{Settings: model.DefaultSettings(), Points: []model.AccessPoint{{ID: "point", InPool: true}}}
	manager.Apply(cfg)
	revision := uint64(1)
	c := NewTUNController(context.Background(), manager, NetworkPolicy{Epoch: 1}, func() uint64 { return revision })
	defer c.Close()
	before, _ := json.Marshal(c.Snapshot())
	if !bytes.Equal(before, mustJSON(t, c.Snapshot())) {
		t.Fatal("unchanged policy changed its capture version")
	}
	// This policy change is absent from the old Android point signature.
	cfg.Points[0].InPool = false
	manager.Apply(cfg)
	after := mustJSON(t, c.Snapshot())
	if bytes.Equal(before, after) {
		t.Fatal("excluded gateway change is invisible to Android capture synchronization")
	}
	revision++
	if bytes.Equal(after, mustJSON(t, c.Snapshot())) {
		t.Fatal("configuration change is invisible to Android capture synchronization")
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type forbiddenUnderlay struct{ calls int }

func (f *forbiddenUnderlay) DialContext(context.Context, string, string) (net.Conn, error) {
	f.calls++
	return nil, errors.New("public attempt forbidden")
}
func (*forbiddenUnderlay) ExcludeIP(net.IP) {}
func (*forbiddenUnderlay) Close() error     { return nil }

func TestHistoricalAndStaleDNSNeverFallsBackToPublic(t *testing.T) {
	manager := vpn.NewManagerWithOptions(nil, nil, nil, nil, vpn.ManagerOptions{DeferredStart: true, SessionStates: vpn.NewMemorySessionStates()})
	defer manager.Close()
	for _, current := range []bool{true, false} {
		original := &forbiddenUnderlay{}
		engine := mobileDNS{manager: manager, original: original, domains: []string{"internal.example"}, servers: []string{"192.0.2.53"}, slots: make(chan struct{}, 1), current: func() bool { return current }}
		for name, code := range map[string]int{"service.internal.example.": dns.RcodeServerFailure, "service_name.internal.example.": dns.RcodeRefused} {
			if !current {
				code = dns.RcodeServerFailure
			}
			query := new(dns.Msg).SetQuestion(name, dns.TypeA)
			packet, _ := query.Pack()
			answer, err := engine.exchange(context.Background(), packet)
			if err != nil {
				t.Fatal(err)
			}
			response := new(dns.Msg)
			if response.Unpack(answer) != nil || response.Rcode != code || original.calls != 0 {
				t.Fatalf("public fallback: calls=%d answer=%v", original.calls, response)
			}
		}
	}
}

func TestPacketValidationChecksFullDatagram(t *testing.T) {
	packet := make([]byte, 24)
	packet[0] = 0x45
	binary.BigEndian.PutUint16(packet[2:4], 24)
	if !ipv4Packet(packet) {
		t.Fatal("valid datagram rejected")
	}
	for _, data := range [][]byte{nil, packet[:19], append(append([]byte{}, packet...), 0)} {
		if ipv4Packet(data) {
			t.Fatal("truncated/extended packet accepted")
		}
	}
	packet[0] = 0x4f
	if ipv4Packet(packet) {
		t.Fatal("IHL exceeds datagram accepted")
	}
}

func TestHostStorageErrorsRemainDistinct(t *testing.T) {
	for code, want := range map[string]error{"not_found": contract.ErrSessionNotFound, "storage_locked": contract.ErrSessionLocked, "storage_corrupt": contract.ErrSessionCorrupt, "storage_key_invalidated": contract.ErrSessionKeyInvalidated, "storage_unavailable": contract.ErrSessionUnavailable, "not_persisted": contract.ErrSessionNotPersisted} {
		if !errors.Is(hostStoreError(&coreipc.Fault{Code: code}), want) {
			t.Fatal(code)
		}
	}
}

func TestUnderlayRequiresConfirmedUIDAndCancellation(t *testing.T) {
	if _, err := UnderlayFactory(NetworkPolicy{Epoch: 1, DNSServers: []string{"192.0.2.53"}})(context.Background(), model.AccessPoint{}); err == nil {
		t.Fatal("unconfirmed exclusion accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := UnderlayFactory(NetworkPolicy{UIDExcluded: true, Epoch: 1, DNSServers: []string{"192.0.2.53"}})(ctx, model.AccessPoint{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
