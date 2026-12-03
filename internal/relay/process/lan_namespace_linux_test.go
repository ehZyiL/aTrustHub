package process

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/relay"
	"github.com/ehzyil/connect-hub/internal/relay/contract"
	discovery "github.com/ehzyil/connect-hub/internal/relay/discovery/contract"
	vpncontract "github.com/ehzyil/connect-hub/internal/vpn/contract"
)

const namespaceShareID = "YWJjZGVmZ2hpamtsbW5vcA"

type namespaceShareState struct {
	Port int
	PIN  string
}

func TestLANShareNamespaceHost(t *testing.T) {
	executable := os.Getenv("CONNECT_HUB_TEST_NS_HOST_RELAY")
	if executable == "" {
		t.Skip("run scripts/test-lan-share-linux.sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	echo, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	source := newTestSource(echo.Addr().String())
	defer source.Close()
	const address = "10.75.0.1"
	identity, err := relay.GenerateIdentity(address)
	if err != nil {
		t.Fatal(err)
	}
	opts := relay.ServerOptions{Identity: identity, Source: source, ShareID: namespaceShareID,
		Token: "isolated-fixture-legacy-token", DeviceStore: &testDeviceStore{}}
	server, err := start(opts, executable)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close(context.Background()) }()
	opts.Port = server.Port()
	invite, err := server.PairControl(ctx, contract.PairCommand{Operation: "create"})
	if err != nil {
		t.Fatal(err)
	}
	runtime := NewDiscoveryRuntime(executable, nil, nil, nil)
	publisher := runtime.Publisher()
	defer func() {
		_ = runtime.Browser().Shutdown()
		_ = publisher.Close(context.Background())
	}()
	announcement := discovery.Announcement{Pairing: true, Generation: 1, ShareID: namespaceShareID,
		Name: "Namespace sharing test", ProtocolVersion: relay.ProtocolVersion, Address: address, Port: opts.Port,
		Interface: discovery.Interface{Name: "share0", IPv4: address, Subnet: "10.75.0.0/24"}}
	publisher.Set(announcement)
	waitNamespaceShare(t, ctx, "mDNS publish", func() bool { return publisher.Status().State == discovery.StatusPublished })
	output := json.NewEncoder(os.Stdout)
	if err := output.Encode(namespaceShareState{Port: opts.Port, PIN: invite.PIN}); err != nil {
		t.Fatal(err)
	}
	var deviceID string
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		switch input.Text() {
		case "approve":
			view, err := server.PairControl(ctx, contract.PairCommand{Operation: "list"})
			if err != nil || len(view.Requests) != 1 {
				t.Fatal("missing pending device", err)
			}
			request := view.Requests[0]
			deviceID = request.DeviceID
			_, err = server.PairControl(ctx, contract.PairCommand{Operation: "approve", ID: request.ID})
			if err != nil {
				t.Fatal(err)
			}
		case "stop":
			publisher.Clear()
			if err := server.Close(ctx); err != nil {
				t.Fatal(err)
			}
		case "restart":
			server, err = start(opts, executable)
			if err != nil {
				t.Fatal(err)
			}
			announcement.Generation++
			publisher.Set(announcement)
		case "revoke":
			if _, err := server.PairControl(ctx, contract.PairCommand{Operation: "revoke", ID: deviceID}); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("unexpected fixture command")
		}
		if err := output.Encode(true); err != nil {
			t.Fatal(err)
		}
	}
	if err := input.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestLANShareNamespace(t *testing.T) {
	peerPID, executable := os.Getenv("CONNECT_HUB_TEST_PEER_PID"), os.Getenv("CONNECT_HUB_TEST_RELAY")
	if peerPID == "" || executable == "" {
		t.Skip("run scripts/test-lan-share-linux.sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "nsenter", "--target", peerPID, "--net", os.Args[0], "-test.run", "^TestLANShareNamespaceHost$", "-test.timeout", "45s")
	command.Env = append(os.Environ(), "CONNECT_HUB_TEST_NS_HOST_RELAY="+executable)
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		_, _ = io.Copy(os.Stderr, output)
		if err := command.Wait(); err != nil {
			t.Error("sharing fixture failed", err)
		}
	}()
	decoder := json.NewDecoder(output)
	var host namespaceShareState
	if err := decoder.Decode(&host); err != nil {
		t.Fatal("read share state", err)
	}
	hostCommand := func(operation string) {
		t.Helper()
		if _, err := io.WriteString(input, operation+"\n"); err != nil {
			t.Fatal(err)
		}
		var acknowledged bool
		if err := decoder.Decode(&acknowledged); err != nil || !acknowledged {
			t.Fatalf("sharing fixture command %s failed: %v", operation, err)
		}
	}
	runtime := NewDiscoveryRuntime(executable, nil, nil, nil)
	browser := runtime.Browser()
	defer func() {
		_ = runtime.Publisher().Close(context.Background())
		_ = browser.Shutdown()
	}()
	if err := browser.Start([]discovery.Interface{{Name: "join0", IPv4: "10.75.0.2", Subnet: "10.75.0.0/24"}}); err != nil {
		t.Fatal(err)
	}
	var candidate discovery.Candidate
	discover := func() bool {
		for _, item := range browser.Snapshot().Candidates {
			if item.ShareID == namespaceShareID && item.Compatible() && item.Pairing {
				candidate = item
				return true
			}
		}
		return false
	}
	waitNamespaceShare(t, ctx, "mDNS discovery", discover)
	if candidate.Address != "10.75.0.1" || candidate.Port != host.Port || candidate.Interface != "join0" {
		t.Fatalf("unexpected discovered endpoint: %s:%d on %s", candidate.Address, candidate.Port, candidate.Interface)
	}
	target := contract.PairTarget{Host: candidate.Address, Port: candidate.Port, ShareID: candidate.ShareID, Name: "joining-device"}
	pair, err := StartPairing(ctx, executable, target, host.PIN)
	if err != nil {
		t.Fatal(err)
	}
	defer pair.Close()
	waitPairState(t, pair, "saving")
	if err := pair.Stored(ctx); err != nil {
		t.Fatal(err)
	}
	waitPairState(t, pair, "pending")
	hostCommand("approve")
	approved := waitPairState(t, pair, "approved")
	if approved.Code == nil {
		t.Fatal("missing approved device credential")
	}
	if err := pair.Ack(ctx); err != nil {
		t.Fatal(err)
	}
	point := model.AccessPoint{ID: "ns-paired", Protocol: model.ProtocolLANRelay, Server: target.Host, Port: target.Port,
		Relay: &model.RelayPointOptions{Version: 2, ShareID: target.ShareID, CertificateSHA256: approved.Code.Fingerprint}}
	connector := NewConnector(executable, nil)
	credentials := vpncontract.Credentials{Login: approved.Code.Token}
	checkAccess := func() {
		t.Helper()
		session, err := connector(ctx, point, credentials)
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		conn, err := session.(vpncontract.StrictSession).DialVPN(ctx, "tcp", "10.1.2.3:443")
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		const probe = "namespace relay probe"
		if _, err := io.WriteString(conn, probe); err != nil {
			t.Fatal(err)
		}
		data := make([]byte, len(probe))
		if _, err := io.ReadFull(conn, data); err != nil || string(data) != probe {
			t.Fatal("relay resource did not echo the probe", err)
		}
	}
	checkFailure := func(want contract.Code) {
		t.Helper()
		session, err := connector(ctx, point, credentials)
		if session != nil {
			if err == nil {
				_ = session.Close()
			}
			t.Fatal("failed login returned a session")
		}
		var failure *contract.Error
		if !errors.As(err, &failure) || failure.Code != want {
			t.Fatalf("share connection returned %v, wanted %s", err, want)
		}
	}
	checkAccess()
	hostCommand("stop")
	checkFailure(contract.CodeTargetUnreachable)
	waitNamespaceShare(t, ctx, "mDNS withdrawal", func() bool { return !discover() })
	hostCommand("restart")
	waitNamespaceShare(t, ctx, "mDNS rediscovery", discover)
	checkAccess()
	hostCommand("revoke")
	checkFailure(contract.CodeInvalidCredentials)
}

func waitNamespaceShare(t *testing.T, ctx context.Context, stage string, done func() bool) {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for !done() {
		select {
		case <-ctx.Done():
			t.Fatalf("%s: %v", stage, ctx.Err())
		case <-timer.C:
			t.Fatalf("%s timed out", stage)
		case <-ticker.C:
		}
	}
}
