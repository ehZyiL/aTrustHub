package e2e

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/relay"
	"github.com/ehzyil/connect-hub/internal/relay/contract"
	relayprocess "github.com/ehzyil/connect-hub/internal/relay/process"
	"github.com/mythologyli/zju-connect/hublicense"
)

type licensedTestSource struct {
	snapshot contract.SourceSnapshot
}

func (source licensedTestSource) Snapshot(context.Context) (contract.SourceSnapshot, error) {
	return source.snapshot, nil
}

func (source licensedTestSource) DialVPN(context.Context, string, string) (net.Conn, error) {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		_, _ = io.Copy(server, server)
	}()
	return client, nil
}

func (source licensedTestSource) ExchangeDNS(context.Context, string, []byte) ([]byte, error) {
	return nil, net.ErrClosed
}

func (source licensedTestSource) Changes() <-chan struct{} { return nil }
func (source licensedTestSource) Done() <-chan struct{}    { return nil }
func (source licensedTestSource) Close() error             { return nil }

func relayPeerKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func relayPeerTestSource() licensedTestSource {
	resources := &contract.ResourceSnapshot{IPRules: []contract.IPRule{{Min: "10.1.0.0", Max: "10.1.255.255", PortMin: 443, PortMax: 443, Protocol: "tcp"}}}
	resources.Normalize()
	caps := contract.Capabilities{StrictTCP: true}
	return licensedTestSource{snapshot: contract.SourceSnapshot{Epoch: 1, Revision: resources.Revision(caps), Resources: resources, Capabilities: caps}}
}

func TestRelayPeersRejectLegacyAndExpireExistingTunnel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	signer, config := runtimeLicenseSigner(t)
	trust, err := hublicense.ParseEmbeddedTrust(config)
	if err != nil {
		t.Fatal(err)
	}
	makePeer := func(feature string, expiry int64) (*relay.PeerLicenseOptions, *atomic.Pointer[string], *atomic.Bool, *ecdsa.PrivateKey) {
		key := relayPeerKey(t)
		var active atomic.Bool
		active.Store(true)
		var token atomic.Pointer[string]
		credential := runtimeLicenseToken(t, signer, key, 1, expiry, feature)
		token.Store(&credential)
		return &relay.PeerLicenseOptions{Trust: trust, Active: active.Load, Sign: func(_ context.Context, challenge hublicense.Challenge) (hublicense.Proof, error) {
			return hublicense.SignProof(challenge, *token.Load(), key)
		}}, &token, &active, key
	}
	hostAuth, _, _, _ := makePeer("relay.share", time.Now().Add(time.Minute).Unix())
	joinAuth, joinToken, joinActive, joinKey := makePeer("relay.join", time.Now().Add(14*time.Second).Unix())
	staleExpiry := joinToken.Load()
	identity, err := relay.GenerateIdentity("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	source := relayPeerTestSource()
	code := relay.ShareCode{Version: 1, Host: "127.0.0.1", ShareID: "dGVzdC1zaGFyZS0wMDAw", Token: "test-share-token", Fingerprint: identity.Fingerprint}
	start := func(options *relay.PeerLicenseOptions) int {
		server, err := relay.StartServer(relay.ServerOptions{Identity: identity, Source: source, Token: code.Token, ShareID: code.ShareID, PeerLicense: options})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = server.Close(context.Background()) })
		return server.Port()
	}
	open := func(code relay.ShareCode, options *relay.PeerLicenseOptions) *relay.Client {
		client, err := relay.NewClient(relay.ClientOptions{Code: code, PeerLicense: options})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.Close)
		return client
	}
	code.Port = start(hostAuth)
	legacyHost := code
	legacyHost.Port = start(nil)
	var protocolError *contract.Error
	if _, _, err := open(legacyHost, joinAuth).Open(ctx); !errors.As(err, &protocolError) || protocolError.Code != relay.CodeProtocolUnsupported {
		t.Fatalf("licensed client tried an old server: %v", err)
	}
	if _, _, err := open(code, nil).Open(ctx); !errors.As(err, &protocolError) || protocolError.Code != relay.CodeInvalidCredentials {
		t.Fatalf("licensed host accepted a client without a runtime license: %v", err)
	}
	client := open(code, joinAuth)
	state, token, err := client.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dial := func() (net.Conn, error) {
		return client.Dial(ctx, token, state.Epoch, state.Revision, "10.1.2.3:443")
	}
	stream, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	joinActive.Store(false)
	if extra, err := dial(); err == nil {
		_ = extra.Close()
		t.Fatal("degraded client admitted a new tunnel")
	}
	exchange := func() {
		t.Helper()
		_ = stream.SetDeadline(time.Now().Add(time.Second))
		if _, err := stream.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		var result [1]byte
		if _, err := io.ReadFull(stream, result[:]); err != nil || result[0] != 'x' {
			t.Fatalf("existing tunnel could not finish: %q, %v", result, err)
		}
	}
	exchange()
	expiry := time.Now().Add(12 * time.Second)
	renewed := runtimeLicenseToken(t, signer, joinKey, 2, expiry.Unix(), "relay.join")
	joinToken.Store(&renewed)
	joinActive.Store(true)
	time.Sleep(3 * time.Second)
	staleCredential := *staleExpiry
	staleClient := open(code, &relay.PeerLicenseOptions{Trust: trust, Active: func() bool { return true }, Sign: func(_ context.Context, challenge hublicense.Challenge) (hublicense.Proof, error) {
		return hublicense.SignProof(challenge, staleCredential, joinKey)
	}})
	if _, _, err := staleClient.Open(ctx); err == nil {
		t.Fatal("a replacement runtime channel accepted a previously issued sequence")
	}
	select {
	case <-time.After(3 * time.Second):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	exchange()
	_ = stream.SetReadDeadline(expiry.Add(3 * time.Second))
	var result [1]byte
	if _, err := stream.Read(result[:]); err == nil {
		t.Fatal("an expired runtime license kept the prior tunnel open")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatalf("expired tunnel deadlines elapsed without connection cleanup: %v", err)
	}
}

type relayPairDeviceStore struct{ devices []contract.PairedDevice }

func (store *relayPairDeviceStore) LoadDevices(context.Context, string) ([]contract.PairedDevice, error) {
	return append([]contract.PairedDevice(nil), store.devices...), nil
}

func (store *relayPairDeviceStore) SaveDevices(_ context.Context, _ string, devices []contract.PairedDevice) error {
	store.devices = append([]contract.PairedDevice(nil), devices...)
	return nil
}

func TestRelayLicensedPairSidecarApprovalReconnectAndRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	signer, config := runtimeLicenseSigner(t)
	binary := buildLicensedRelay(t, config)
	trust, err := hublicense.ParseEmbeddedTrust(config)
	if err != nil {
		t.Fatal(err)
	}
	hostKey := relayPeerKey(t)
	hostCredential := runtimeLicenseToken(t, signer, hostKey, 1, time.Now().Add(time.Minute).Unix(), "relay.share")
	identity, err := relay.GenerateIdentity("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	const shareID = "dGVzdC1zaGFyZS0wMDAw"
	host, err := relay.StartServer(relay.ServerOptions{Identity: identity, Source: relayPeerTestSource(), ShareID: shareID, Token: "test-share-token",
		DeviceStore: &relayPairDeviceStore{}, PeerLicense: &relay.PeerLicenseOptions{Trust: trust, Active: func() bool { return true },
			Sign: func(_ context.Context, challenge hublicense.Challenge) (hublicense.Proof, error) {
				return hublicense.SignProof(challenge, hostCredential, hostKey)
			}}})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close(context.Background())
	control := func(operation, id string) contract.PairView {
		t.Helper()
		view, err := host.PairControl(ctx, contract.PairCommand{Operation: operation, ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	target := contract.PairTarget{Host: "127.0.0.1", Port: host.Port(), HostName: "test-host", ShareID: shareID, Name: "test-device"}
	invite := control("create", "")
	if legacy, err := relay.StartPair(ctx, target, invite.PIN); err == nil {
		_ = legacy.Close()
		t.Fatal("licensed host accepted pairing without a runtime license")
	}
	startPair := func() (relayLicensePipe, func(hublicense.Challenge) hublicense.Proof, func(string) contract.PairProgress) {
		t.Helper()
		pipe := startRelayLicensePipe(t, binary, "pair")
		sign := pipe.grant(t, signer, "relay.join")
		pipe.send(map[string]any{"mode": "pair", "version": relayprocess.ProtocolVersion, "pairTarget": target, "token": invite.PIN})
		waitProgress := func(state string) contract.PairProgress {
			t.Helper()
			for {
				frame := pipe.next()
				if frame.Kind == "license-sign" {
					if frame.ID == 0 || frame.Challenge.Component != "relay-peer-relay.join" ||
						(frame.Challenge.Operation != relay.PeerOperationAuthenticate && frame.Challenge.Operation != relay.PeerOperationPair) {
						t.Fatal("unexpected peer signing request")
					}
					pipe.send(map[string]any{"operation": "license-signed", "id": frame.ID, "proof": sign(frame.Challenge)})
				} else if progress := frame.PairProgress; progress != nil {
					if progress.Error != "" {
						t.Fatal(progress.Error)
					}
					if progress.Request.State == state {
						return *progress
					}
				}
			}
		}
		return pipe, sign, waitProgress
	}
	pipe, sign, waitProgress := startPair()
	if saved := waitProgress("saving"); saved.Code == nil || len(control("list", "").Requests) != 0 {
		t.Fatal("pairing did not wait for the device storage receipt")
	}
	pipe.send(map[string]string{"operation": "pair-stored"})
	pending := waitProgress("pending")
	control("approve", pending.Request.ID)
	approved := waitProgress("approved")
	if approved.Code == nil || approved.Request.Verification != pending.Request.Verification {
		t.Fatal("approval lost the verified device identity")
	}
	pipe.send(map[string]string{"operation": "pair-ack"})
	pipe.expect("pair-ack")
	if err := pipe.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	client, err := relay.NewClient(relay.ClientOptions{Code: *approved.Code, PeerLicense: &relay.PeerLicenseOptions{
		Trust: trust, Active: func() bool { return true },
		Sign: func(_ context.Context, challenge hublicense.Challenge) (hublicense.Proof, error) {
			return sign(challenge), nil
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, _, err := client.Open(ctx); err != nil {
		t.Fatalf("licensed device could not reconnect: %v", err)
	}
	control("revoke", pending.Request.DeviceID)
	var protocolError *contract.Error
	if _, _, err := client.Open(ctx); !errors.As(err, &protocolError) || protocolError.Code != relay.CodeInvalidCredentials {
		t.Fatalf("revoked device did not receive an authentication denial: %v", err)
	}
	abandoned, _, waitAbandoned := startPair()
	waitAbandoned("saving")
	abandoned.send(map[string]string{"operation": "pair-stored"})
	abandonedID := waitAbandoned("pending").Request.ID
	if err := abandoned.close(); err != nil {
		t.Fatal(err)
	}
	if err := abandoned.cmd.Wait(); err != nil {
		t.Fatalf("pair sidecar did not shut down with pending approval: %v", err)
	}
	for expired := false; !expired; {
		for _, request := range control("list", "").Requests {
			if request.ID == abandonedID && request.State == "expired" {
				expired = true
				break
			}
		}
		if !expired {
			select {
			case <-time.After(15 * time.Millisecond):
			case <-ctx.Done():
				t.Fatal("pending approval survived control channel closure")
			}
		}
	}
	view, err := host.PairControl(ctx, contract.PairCommand{Operation: "approve", ID: abandonedID})
	if err == nil || len(view.Devices) != 0 || view.Invitation.Approved != 1 {
		t.Fatal("approval after control loss persisted a device or consumed an invitation slot")
	}
}
