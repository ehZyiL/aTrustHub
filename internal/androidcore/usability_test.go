package androidcore

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

func TestAccessParseUsesSharedGatewayAddressRules(t *testing.T) {
	for _, input := range []struct {
		address, server string
		port            int
	}{
		{"https://vpn.example:8443/portal", "vpn.example", 8443},
		{"vpn.example", "vpn.example", 443},
		{"[2001:db8::1]:443", "2001:db8::1", 443},
	} {
		payload, _ := json.Marshal(map[string]string{"address": input.address})
		value, err, _ := controlCommand(context.Background(), coreipc.Message{Operation: "access.parse", Payload: payload}, controlDeps{})
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(value)
		var response struct {
			Server string
			Port   int
		}
		if json.Unmarshal(data, &response) != nil || response.Server != input.server || response.Port != input.port {
			t.Fatal("gateway address did not use shared parsing")
		}
	}
	for _, address := range []string{"", "ftp://vpn.example/", "https://user:secret@vpn.example/", "vpn.example:70000", strings.Repeat("x", 2049)} {
		payload, _ := json.Marshal(map[string]string{"address": address})
		if _, err, _ := controlCommand(context.Background(), coreipc.Message{Operation: "access.parse", Payload: payload}, controlDeps{}); err == nil {
			t.Fatal("invalid gateway address accepted")
		}
	}
}

func TestPublishedWebsiteRequiresExplicitValidHTTPAddress(t *testing.T) {
	if got := publishedWebURL("10.0.0.0/24", "tcp service.example:443", "http://service.example:8080/path"); got != "http://service.example:8080/path" {
		t.Fatal("explicit website address lost")
	}
	for _, address := range []string{"10.0.0.1:443", "service.example", "https://user:secret@service.example/", "https://service.example:70000/", "https://service.example:/", "file:///private", "http://service.example/\nnext"} {
		if publishedWebURL(address) != "" {
			t.Fatal("invalid published website offered for browser opening")
		}
	}
}

func TestGatewayInspectionRejectsUnconfirmedUnderlayWithoutNetworking(t *testing.T) {
	payload, _ := json.Marshal(map[string]string{"address": "vpn.example", "protocol": "easyconnect", "kind": "certificate"})
	if _, err := inspectGateway(context.Background(), coreipc.Message{Payload: payload}, ControlOptions{}); err == nil {
		t.Fatal("gateway inspection accepted missing UID exclusion")
	}
}

type usabilitySession struct {
	info             vpn.SessionInfo
	strict, ordinary atomic.Int32
}

func (s *usabilitySession) Info() vpn.SessionInfo { return s.info }
func (s *usabilitySession) Close() error          { return nil }
func (s *usabilitySession) Dial(context.Context, string, string) (net.Conn, error) {
	s.ordinary.Add(1)
	return nil, errors.New("ordinary networking forbidden")
}
func (s *usabilitySession) DialVPN(context.Context, string, string) (net.Conn, error) {
	s.strict.Add(1)
	left, right := net.Pipe()
	_ = right.Close()
	return left, nil
}

func usabilityService(t *testing.T) (*appcore.Service, *usabilitySession, coreipc.Message) {
	t.Helper()
	st, err := store.Open(t.TempDir(), store.NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st.Commit(0, func(cfg *model.Config) error {
		cfg.Settings.AggregateEnabled, cfg.Settings.AutoReconnect = false, false
		cfg.Settings.HealthIntervalSec, cfg.Settings.AutoLoginOptIn = 0, true
		cfg.Points = []model.AccessPoint{{ID: "point", Name: "fixture", Server: "vpn.example", Port: 443,
			Protocol: model.ProtocolATrust, AuthMode: "psw", Username: "fixture", InPool: true, Monitor: new(bool)}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetPassword("point", "fixture"); err != nil {
		t.Fatal(err)
	}
	session := &usabilitySession{info: vpn.SessionInfo{Resources: &workeripc.ResourceSnapshot{
		IPRules: []workeripc.IPRule{{Min: "192.0.2.20", Max: "192.0.2.40", PortMin: 443, PortMax: 443, Protocol: "tcp"}},
	}}}
	for i := 0; i < 40; i++ {
		session.info.Apps = append(session.info.Apps, vpn.App{ID: "app" + strconv.Itoa(i), Name: "service " + strconv.Itoa(i)})
	}
	app := &session.info.Apps[0]
	app.Description = strings.Repeat("d", 1100)
	for i := 0; i < 17; i++ {
		app.Addresses = append(app.Addresses, vpn.AppAddress{Protocol: "tcp", Host: "192.0.2." + strconv.Itoa(20+i), Port: "443"})
	}
	session.info.Apps[1].AccessEntry = "http://service.example:8080/"
	service, err := appcore.New(appcore.Options{Store: st, Credentials: appcore.StoredCredentials{Store: st},
		Connector: func(context.Context, model.AccessPoint, vpn.Credentials) (vpn.Session, error) { return session, nil },
		Manager:   vpn.ManagerOptions{SessionStates: vpn.NewMemorySessionStates()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := service.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	if err = service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = service.PointCommand("connect", "point"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, point := range service.Snapshot().Points {
			if point.State == "online" {
				return service, session, coreipc.Message{PointID: point.ID, Generation: point.Generation, ResourceVersion: point.ResourceVersion}
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("fixture did not connect")
	return nil, nil, coreipc.Message{}
}

func TestServicePaginationSeparatesApplicationsAndMarksAbbreviatedMetadata(t *testing.T) {
	service, _, message := usabilityService(t)
	first, err := resourcePage(service, message, ResourcePageRequest{Limit: 32, Kind: "applications"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != 40 || first.NextOffset != 32 || len(first.Entries) != 32 {
		t.Fatal("application pagination mixed network rules")
	}
	app := first.Entries[0].Application
	if app == nil || !app.MetadataTruncated || app.AddressCount != 17 || len(app.Addresses) != 16 || len(app.Description) != 1024 || app.URL != "" {
		t.Fatal("abbreviated metadata was presented as complete or a network rule became a website")
	}
	if first.Entries[1].Application.URL != "http://service.example:8080/" {
		t.Fatal("published website lost")
	}
	last, err := resourcePage(service, message, ResourcePageRequest{Offset: first.NextOffset, Limit: 32, Kind: "applications"})
	if err != nil || last.NextOffset != -1 || len(last.Entries) != 8 {
		t.Fatal("service pagination did not finish")
	}
	mixed, err := resourcePage(service, message, ResourcePageRequest{Limit: 32})
	if err != nil || mixed.Total != 41 || mixed.Entries[0].Kind != "ip" {
		t.Fatal("diagnostic rules were removed")
	}
	message.Generation++
	if _, err := resourcePage(service, message, ResourcePageRequest{Limit: 32, Kind: "applications"}); err == nil {
		t.Fatal("old service identity accepted")
	}
}

func TestServiceProbeUsesBoundAuthorizationAndHonorsDisable(t *testing.T) {
	service, session, message := usabilityService(t)
	message.Payload, _ = json.Marshal(map[string]string{"applicationId": "app0"})
	result, err := probeService(context.Background(), service, message)
	if err != nil || len(result.Targets) != 4 || session.strict.Load() != 4 || session.ordinary.Load() != 0 {
		t.Fatal("service probe did not use bounded authorized targets")
	}
	for _, target := range result.Targets {
		if !target.Connected {
			t.Fatal("fixture strict dial was not used")
		}
	}
	status := service.Snapshot().Config
	// A published public website is metadata, not an authorization grant.
	message.Payload, _ = json.Marshal(map[string]string{"applicationId": "app1"})
	if result, err := probeService(context.Background(), service, message); err != nil || len(result.Targets) != 1 || result.Targets[0].Connected || session.strict.Load() != 4 || session.ordinary.Load() != 0 {
		t.Fatal("published metadata was used as a public network grant")
	}
	events, err := service.AccessEvents().Page(accesslog.PageRequest{})
	if err != nil || len(events.Events) != 1 || events.Events[0].ErrorCode != "policy_blocked" || events.Events[0].Entry != "service_probe" || events.Events[0].Attempts[0].ErrorCode != "policy_blocked" {
		t.Fatal("service probe lost the typed authorization failure", events, err)
	}
	if _, err := service.Commit(status.DesiredRevision, func(cfg *model.Config) error { cfg.Points[0].DisabledApps = []string{"app0"}; return nil }); err != nil {
		t.Fatal(err)
	}
	message.Payload, _ = json.Marshal(map[string]string{"applicationId": "app0"})
	if _, err := probeService(context.Background(), service, message); err == nil || session.strict.Load() != 4 {
		t.Fatal("disabled service was probed")
	}
}
