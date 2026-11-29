package androidcore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
)

func callShare(t *testing.T, f *shareFixture, operation string, payload any) (ShareReply, error) {
	t.Helper()
	var data []byte
	if payload != nil {
		var err error
		data, err = json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
	}
	value, err, _ := shareCommand(context.Background(), coreipc.Message{Operation: operation, Payload: data}, f.store, f.host)
	if err != nil {
		return ShareReply{}, err
	}
	encoded, marshalErr := json.Marshal(value)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	var reply ShareReply
	if unmarshalErr := json.Unmarshal(encoded, &reply); unmarshalErr != nil {
		t.Fatal(unmarshalErr)
	}
	return reply, nil
}

func TestShareCommandCandidatesPublishesStatus(t *testing.T) {
	f := newShareFixture(t)
	reply, err := callShare(t, f, "share.candidates", ShareCandidateSnapshot{
		RunID: testRunID, Generation: 1,
		Candidates: []ShareCandidate{candidate(3, "wlan0", "192.168.1.24", 24)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Share.LANAddresses) != 1 || reply.Share.LANAddresses[0].IPv4 != "192.168.1.24" {
		t.Fatalf("reply = %+v", reply.Share)
	}
	if reply.Share.LANAddresses[0].Subnet != "192.168.1.0/24" {
		t.Fatalf("subnet = %q", reply.Share.LANAddresses[0].Subnet)
	}
	if reply.Revision == 0 {
		t.Fatal("reply carried no configuration revision")
	}
	if reply.Share.LANGeneration != 1 {
		t.Fatalf("generation = %d", reply.Share.LANGeneration)
	}
}

func TestShareCommandEnableAndCode(t *testing.T) {
	f := newShareFixture(t)
	if _, err := callShare(t, f, "share.candidates", ShareCandidateSnapshot{
		RunID: testRunID, Generation: 1,
		Candidates: []ShareCandidate{candidate(3, "wlan0", "192.168.1.24", 24)},
	}); err != nil {
		t.Fatal(err)
	}
	reply, err := callShare(t, f, "share.enable", map[string]any{
		"pointId": f.pointID(), "preferredIpv4": "192.168.1.24", "discovery": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reply.Share.View.Enabled || reply.Share.View.State != "waiting" {
		t.Fatalf("enable reply = %+v", reply.Share.View)
	}
	// A waiting share has no code and says so with a stable reason.
	if _, err := callShare(t, f, "share.code", nil); err == nil {
		t.Fatal("a waiting share returned a code")
	} else if fault := faultCode(err); fault != "not_running" {
		t.Fatalf("code fault = %s", fault)
	}
	// Retry on a healthy waiting share re-checks and stays waiting: it never
	// opens a listener the access point cannot serve.
	reply, err = callShare(t, f, "share.retry", nil)
	if err != nil {
		t.Fatal(err)
	}
	if reply.Share.View.State != "waiting" || reply.Share.View.Paused {
		t.Fatalf("retry changed the state: %+v", reply.Share.View)
	}
}

func TestShareCommandEnableWithoutLANReportsReason(t *testing.T) {
	f := newShareFixture(t)
	if _, err := callShare(t, f, "share.enable", map[string]any{"pointId": f.pointID()}); err == nil {
		t.Fatal("enable without a LAN succeeded")
	} else if fault := faultCode(err); fault != "lan_unavailable" {
		t.Fatalf("fault = %s", fault)
	}
}

func TestShareCommandCandidatesRejectsStaleRun(t *testing.T) {
	f := newShareFixture(t)
	if _, err := callShare(t, f, "share.candidates", ShareCandidateSnapshot{
		RunID: "foreign", Generation: 2,
	}); err == nil {
		t.Fatal("a foreign run snapshot was accepted")
	} else if fault := faultCode(err); fault != "stale" {
		t.Fatalf("fault = %s", fault)
	}
}

func TestShareCommandPairRejectsUnknownOperation(t *testing.T) {
	f := newShareFixture(t)
	if _, err := callShare(t, f, "share.pair", map[string]any{"operation": "rename"}); err == nil {
		t.Fatal("an unknown pairing operation was accepted")
	} else if fault := faultCode(err); fault != "invalid_request" {
		t.Fatalf("fault = %s", fault)
	}
}

func TestShareCommandRejectsOversizedInput(t *testing.T) {
	f := newShareFixture(t)
	long := make([]byte, 300)
	for index := range long {
		long[index] = 'a'
	}
	if _, err := callShare(t, f, "share.enable", map[string]any{"pointId": string(long)}); err == nil {
		t.Fatal("an over-long point id was accepted")
	} else if fault := faultCode(err); fault != "invalid_request" {
		t.Fatalf("fault = %s", fault)
	}
	if _, err := callShare(t, f, "share.discovery.update", map[string]any{"enabled": true, "name": string(long)}); err == nil {
		t.Fatal("an over-long discovery name was accepted")
	}
}

func TestShareCommandUnknownOperationIsUnsupported(t *testing.T) {
	f := newShareFixture(t)
	if _, err := callShare(t, f, "share.unknown", nil); err == nil {
		t.Fatal("an unknown share operation was accepted")
	} else if fault := faultCode(err); fault != "unsupported" {
		t.Fatalf("fault = %s", fault)
	}
}

// controlCommand routes every share.* operation to the share host.
func TestControlCommandRoutesShareOperations(t *testing.T) {
	f := newShareFixture(t)
	payload, _ := json.Marshal(ShareCandidateSnapshot{RunID: testRunID, Generation: 1,
		Candidates: []ShareCandidate{candidate(2, "wlan0", "192.168.1.24", 24)}})
	value, err, _ := controlCommand(context.Background(), coreipc.Message{Operation: "share.candidates", Payload: payload},
		controlDeps{store: f.store, share: f.host})
	if err != nil {
		t.Fatal(err)
	}
	if value == nil {
		t.Fatal("routing returned no payload")
	}
}

func TestMobileConfigAllowsHostSharingOnly(t *testing.T) {
	var cfg model.Config
	if err := validateMobileConfig(cfg); err != nil {
		t.Fatal(err)
	}
	// Host sharing is assembled now: the persisted intent must not stop the
	// next core from starting.
	cfg.Settings.LANShare.Enabled = true
	cfg.Settings.LANShare.Paused = true
	if err := validateMobileConfig(cfg); err != nil {
		t.Fatalf("enabled host sharing was rejected: %v", err)
	}
	// Desktop capabilities stay refused.
	cfg.Settings.AggregateEnabled = true
	if err := validateMobileConfig(cfg); err == nil {
		t.Fatal("aggregate capture was accepted")
	}
	cfg.Settings.AggregateEnabled = false
	// A relay access point is still an Android receiver feature (L4).
	cfg.Points = []model.AccessPoint{{ID: "p1", Name: "relay", Server: "192.168.1.9", Protocol: model.ProtocolLANRelay}}
	if err := validateMobileConfig(cfg); err == nil {
		t.Fatal("a lan_relay point was accepted before the receiver is wired")
	}
}

func TestPreserveShareSettingsKeepsIdentityOutOfConfigEdits(t *testing.T) {
	current := model.Config{}
	current.Settings.LANShare = model.LANShareSettings{
		Enabled: true, Paused: true, PointID: "p1", ShareID: shareID, CertificateSHA256: fingerprint,
	}
	edited := model.Config{}
	edited.Settings.LANShare = model.LANShareSettings{Enabled: false, ShareID: "attacker"}
	preserveShareSettings(&edited, current)
	if edited.Settings.LANShare != current.Settings.LANShare {
		t.Fatalf("config edit overwrote the share intent: %+v", edited.Settings.LANShare)
	}
}

func faultCode(err error) string {
	var fault *coreipc.Fault
	if errors.As(err, &fault) {
		return fault.Code
	}
	switch {
	case errors.Is(err, coreipc.ErrStale):
		return "stale"
	case errors.Is(err, coreipc.ErrProtocol), errors.Is(err, ErrShareCandidatesInvalid):
		return "invalid_request"
	}
	return ""
}
