package androidcore

import (
	"net"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
	relaycontract "github.com/ehzyil/connect-hub/internal/relay/contract"
)

func validCode() relaycontract.ShareCode {
	return relaycontract.ShareCode{
		Version: relaycontract.ShareVersion, Host: "192.168.1.101", Port: 34355,
		ShareID: shareID, Token: strings.Repeat("A", 43), Fingerprint: fingerprint, Name: "测试安卓",
	}
}

func TestParseRelayCodeAcceptsAV1ShareCode(t *testing.T) {
	imported, err := ParseRelayCode(validCode().String())
	if err != nil {
		t.Fatal(err)
	}
	if imported.Server != "192.168.1.101" || imported.Port != 34355 || imported.ShareID != shareID {
		t.Fatalf("import = %+v", imported)
	}
	if imported.Fingerprint != fingerprint || imported.Name != "测试安卓" || imported.Version != 1 {
		t.Fatalf("import = %+v", imported)
	}
	if imported.Token != strings.Repeat("A", 43) {
		t.Fatal("token was not returned for the host to store")
	}
}

func TestParseRelayCodeRejectsPublicAndMalformedCodes(t *testing.T) {
	for name, mutate := range map[string]func(*relaycontract.ShareCode){
		"public host":  func(c *relaycontract.ShareCode) { c.Host = "8.8.8.8" },
		"ipv6 host":    func(c *relaycontract.ShareCode) { c.Host = "fd00::1" },
		"bad port":     func(c *relaycontract.ShareCode) { c.Port = 0 },
		"bad share id": func(c *relaycontract.ShareCode) { c.ShareID = "s1" },
		"bad token":    func(c *relaycontract.ShareCode) { c.Token = "x" },
		"bad pin fp":   func(c *relaycontract.ShareCode) { c.Fingerprint = "abc" },
		"version 2":    func(c *relaycontract.ShareCode) { c.Version = 2 },
	} {
		code := validCode()
		mutate(&code)
		if _, err := ParseRelayCode(code.String()); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	if _, err := ParseRelayCode(""); err == nil {
		t.Fatal("an empty code was accepted")
	}
	if _, err := ParseRelayCode(strings.Repeat("x", 9000)); err == nil {
		t.Fatal("an oversized code was accepted")
	}
}

func TestRelayCommandParsesAndBoundsTheCode(t *testing.T) {
	payload := []byte(`{"code":` + jsonString(validCode().String()) + `}`)
	value, err, _ := relayCommand(coreipc.Message{Operation: "relay.parse", Payload: payload}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := value.(RelayImport); !ok {
		t.Fatalf("value = %T", value)
	}
	if _, err, _ := relayCommand(coreipc.Message{Operation: "relay.parse", Payload: []byte(`{"code":"nope"}`)}, nil, nil); err == nil {
		t.Fatal("a malformed code was accepted")
	} else if fault, ok := err.(*coreipc.Fault); !ok || fault.Code != "invalid_code" {
		t.Fatalf("fault = %v", err)
	}
	if _, err, _ := relayCommand(coreipc.Message{Operation: "relay.other"}, nil, nil); err == nil {
		t.Fatal("an unknown relay operation was accepted")
	}
}

func TestMobileConfigAcceptsOnlyWellFormedRelayPoints(t *testing.T) {
	cfg := model.Config{}
	cfg.Points = []model.AccessPoint{{
		ID: "relay1", Name: "分享", Protocol: model.ProtocolLANRelay,
		Server: "192.168.1.101", Port: 34355,
		Relay: &model.RelayPointOptions{Version: 1, ShareID: shareID, CertificateSHA256: fingerprint},
	}}
	if err := validateMobileConfig(cfg); err != nil {
		t.Fatalf("a valid relay point was rejected: %v", err)
	}
	// Identity is mandatory: a point without it can never authenticate.
	cfg.Points[0].Relay = nil
	if err := validateMobileConfig(cfg); err == nil {
		t.Fatal("a relay point without identity was accepted")
	}
	if ip := net.ParseIP("192.168.1.101"); ip == nil {
		t.Fatal("fixture address invalid")
	}
}

func jsonString(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
