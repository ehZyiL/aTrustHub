package desktop

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/localapps/takeover"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// captureTestSession is a relay-shaped session with a real resource snapshot.
// It implements the optional mapped-DNS capability so the capture config is
// assembled exactly like a production LAN relay node.
type captureTestSession struct{ resources *workeripc.ResourceSnapshot }

func (s *captureTestSession) Dial(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("not used")
}
func (s *captureTestSession) DialVPN(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("not used")
}
func (s *captureTestSession) Info() vpn.SessionInfo {
	return vpn.SessionInfo{ClientIP: "192.168.1.104", DNSServer: "10.0.0.53", Resources: s.resources}
}
func (s *captureTestSession) Close() error { return nil }
func (s *captureTestSession) ExchangeMappedDNS(context.Context, []byte, string) (workeripc.Message, error) {
	return workeripc.Message{}, errors.New("not used")
}

// TestResourceCaptureConfigsAcceptsOnlineLANRelay pins the two user-visible
// failures: a connected share was reported as "请先登录至少一个加入统一资源池
// 的网关", and its resources were skipped from app capture entirely.
func TestResourceCaptureConfigsAcceptsOnlineLANRelay(t *testing.T) {
	a := testApp(t)
	point := model.AccessPoint{
		ID: "relay-1", Name: "测试河投2", Protocol: model.ProtocolLANRelay,
		Server: "192.168.1.104", Port: 36917, InPool: true,
		Relay: &model.RelayPointOptions{Version: 1, ShareID: "share-1", CertificateSHA256: "fingerprint"},
	}
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = append(cfg.Points, point)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.SetPassword(point.ID, "share-token"); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	resources := &workeripc.ResourceSnapshot{
		Tunnel:          "ipv4-l3",
		InternalDomains: []string{"corp.test"},
		IPRules:         []workeripc.IPRule{{Min: "192.168.61.0", Max: "192.168.61.255", PortMin: 1, PortMax: 65535, Protocol: "tcp"}},
		DomainRules:     []workeripc.DomainRule{{Domain: "corp.test", PortMin: 443, PortMax: 443, Protocol: "tcp"}},
	}
	mgr := vpn.NewManager(func(context.Context, model.AccessPoint, vpn.Credentials) (vpn.Session, error) {
		return &captureTestSession{resources: resources}, nil
	}, a.credentials, a.bus, a.invalidate)
	t.Cleanup(mgr.Close)
	a.mgr = mgr
	mgr.Apply(a.cfg)
	mgr.Connect(point.ID)
	waitCondition(t, "relay online", func() bool {
		online, _, _ := mgr.Counts()
		return online == 1
	})

	configs, err := a.resourceCaptureConfigs()
	if err != nil {
		t.Fatalf("an online share gateway must satisfy the login requirement: %v", err)
	}
	if len(configs) != 1 {
		t.Fatalf("configs = %d, want one relay capture config", len(configs))
	}
	if configs[0].Key == "" || len(configs[0].Networks) == 0 || configs[0].Active == nil || !configs[0].Active() {
		t.Fatalf("relay capture config is incomplete: %+v", configs[0])
	}
	// These are exactly the capabilities StartSystemCapture/checkSystemConfig
	// require before it will install a DNS-mapped config.
	if configs[0].SelectDNS == nil || configs[0].MappedDNS == nil || configs[0].BeginPublication == nil || configs[0].ConfirmAliases == nil {
		t.Fatalf("relay capture config would be rejected by the platform precheck: %+v", configs[0])
	}
}

// TestResourceCaptureConfigsReportsNoCapturableResources keeps the two errors
// distinct: "not logged in" must not be shown when the only gateway is online
// but cannot feed this capture path.
func TestResourceCaptureConfigsReportsNoCapturableResources(t *testing.T) {
	a := testApp(t)
	point := model.AccessPoint{
		ID: "relay-2", Name: "只读分享", Protocol: model.ProtocolLANRelay,
		Server: "192.168.1.20", Port: 12345, InPool: true,
		Relay: &model.RelayPointOptions{Version: 1, ShareID: "share-2", CertificateSHA256: "fingerprint"},
	}
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = append(cfg.Points, point)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.SetPassword(point.ID, "share-token"); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	mgr := vpn.NewManager(func(context.Context, model.AccessPoint, vpn.Credentials) (vpn.Session, error) {
		return &captureTestSession{resources: &workeripc.ResourceSnapshot{Tunnel: "ipv4-l3"}}, nil
	}, a.credentials, a.bus, a.invalidate)
	t.Cleanup(mgr.Close)
	a.mgr = mgr
	mgr.Apply(a.cfg)
	mgr.Connect(point.ID)
	waitCondition(t, "relay online", func() bool {
		online, _, _ := mgr.Counts()
		return online == 1
	})

	if _, err := a.resourceCaptureConfigs(); err == nil {
		t.Fatal("a gateway without resources must not be reported as capturable")
	} else if err.Error() == "请先登录至少一个加入统一资源池的网关" {
		t.Fatal("a logged-in gateway was still reported as logged out")
	}
}

// TestResourceCaptureConfigsKeepsUsableGatewayWhenAnotherIsSkipped pins the
// partial path: one gateway failing to provide resources must not discard the
// usable relay config, and the status must still name the skipped gateway.
func TestResourceCaptureConfigsKeepsUsableGatewayWhenAnotherIsSkipped(t *testing.T) {
	a := testApp(t)
	relay := model.AccessPoint{
		ID: "relay-good", Name: "可用分享", Protocol: model.ProtocolLANRelay,
		Server: "192.168.1.30", Port: 23456, InPool: true,
		Relay: &model.RelayPointOptions{Version: 1, ShareID: "share-good", CertificateSHA256: "fingerprint"},
	}
	broken := model.AccessPoint{
		ID: "gateway-broken", Name: "坏网关", Protocol: model.ProtocolATrust,
		Server: "vpn.example.com", Port: 443, Username: "u", InPool: true,
	}
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = append(cfg.Points, relay, broken)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, point := range []model.AccessPoint{relay, broken} {
		if err := a.store.SetPassword(point.ID, "secret"); err != nil {
			t.Fatal(err)
		}
	}
	a.cfg = a.store.Config()
	resources := &workeripc.ResourceSnapshot{
		Tunnel:  "ipv4-l3",
		IPRules: []workeripc.IPRule{{Min: "192.168.61.0", Max: "192.168.61.255", PortMin: 1, PortMax: 65535, Protocol: "tcp"}},
	}
	mgr := vpn.NewManager(func(_ context.Context, p model.AccessPoint, _ vpn.Credentials) (vpn.Session, error) {
		if p.ID == relay.ID {
			return &captureTestSession{resources: resources}, nil
		}
		return &captureTestSession{resources: nil}, nil
	}, a.credentials, a.bus, a.invalidate)
	t.Cleanup(mgr.Close)
	a.mgr = mgr
	mgr.Apply(a.cfg)
	for _, point := range []model.AccessPoint{relay, broken} {
		mgr.Connect(point.ID)
	}
	waitCondition(t, "both gateways online", func() bool {
		online, _, _ := mgr.Counts()
		return online == 2
	})

	configs, err := a.resourceCaptureConfigs()
	if len(configs) != 1 || configs[0].Key == "" {
		t.Fatalf("usable relay config was dropped: %d configs (err=%v)", len(configs), err)
	}
	var partial takeover.PartialError
	if !errors.As(err, &partial) {
		t.Fatalf("skipped gateway did not produce a partial result: %v", err)
	}
	if !strings.Contains(err.Error(), "坏网关") {
		t.Fatalf("partial result does not name the skipped gateway: %v", err)
	}
}
