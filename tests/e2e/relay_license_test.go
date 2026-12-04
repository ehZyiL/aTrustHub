package e2e

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/relay"
	"github.com/ehzyil/connect-hub/internal/relay/contract"
	relayprocess "github.com/ehzyil/connect-hub/internal/relay/process"
	"github.com/mythologyli/zju-connect/hublicense"
)

func TestRelayRuntimeLicenseStartupAndExpiry(t *testing.T) {
	signer, config := runtimeLicenseSigner(t)
	binary := buildLicensedRelay(t, config)
	for _, mode := range []string{"share", "import", "pair", "discovery"} {
		t.Run(mode+" rejects legacy startup", func(t *testing.T) {
			start := map[string]string{"mode": mode, "version": relayprocess.ProtocolVersion}
			if code, raw := runWorker(t, binary, string(workerLicenseJSON(t, start))); code != 1 || raw != "" {
				t.Fatalf("legacy start was accepted: exit %d, frame %q", code, raw)
			}
		})
	}
	t.Run("share rejects a discovery grant", func(t *testing.T) {
		pipe := startRelayLicensePipe(t, binary, "share")
		pipe.send(map[string]any{"operation": "license-grant", "proof": runtimeLicenseProof(t, signer, pipe.challenge, 60)})
		var exit *exec.ExitError
		if err := pipe.cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("relay accepted proof without relay.share: %v", err)
		}
	})
	t.Run("active share closes its listener on expiry", func(t *testing.T) {
		pipe := startRelayLicensePipe(t, binary, "share")
		pipe.send(map[string]any{"operation": "license-grant", "proof": runtimeLicenseProof(t, signer, pipe.challenge, 4, "relay.share")})
		pipe.expect("license-ready")
		identity, err := relay.GenerateIdentity("127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := relay.EncodeIdentity(identity)
		if err != nil {
			t.Fatal(err)
		}
		pipe.send(map[string]any{"mode": "share", "version": relayprocess.ProtocolVersion, "instanceId": "test-share", "identity": encoded,
			"brokerAddress": "127.0.0.1:1", "brokerToken": "test-broker-token", "shareId": "test-share", "token": "test-share-token"})
		ready := pipe.expect("ready")
		connection, err := net.DialTimeout("tcp", ready.Address, time.Second)
		if err != nil {
			t.Fatalf("authorized relay listener did not start: %v", err)
		}
		_ = connection.Close()
		if err := pipe.cmd.Wait(); err != nil {
			t.Fatalf("relay did not stop on license expiry: %v", err)
		}
		if connection, err := net.DialTimeout("tcp", ready.Address, time.Second); err == nil {
			_ = connection.Close()
			t.Fatal("expired relay is still listening")
		}
	})
}

func buildLicensedRelay(t *testing.T, config string) string {
	t.Helper()
	name := "relay"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(t.TempDir(), name)
	build := exec.CommandContext(t.Context(), filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-mod=readonly", "-o", binary, "-ldflags=-X main.desktopLicenseBuild="+config, "./cmd/app-relay")
	build.Dir, build.Env = filepath.Join("..", ".."), workerBuildEnv()
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build relay: %v\n%s", err, output)
	}
	return binary
}

type relayLicensePipe struct {
	cmd       *exec.Cmd
	close     func() error
	challenge hublicense.Challenge
	send      func(any)
	next      func() relayLicenseFrame
	expect    func(string) relayLicenseFrame
}

type relayLicenseFrame struct {
	Kind         string                 `json:"kind"`
	Address      string                 `json:"address"`
	ID           uint64                 `json:"id"`
	Error        string                 `json:"error"`
	Challenge    hublicense.Challenge   `json:"challenge"`
	PairProgress *contract.PairProgress `json:"pairProgress"`
}

func (pipe relayLicensePipe) grant(t *testing.T, signer *rsa.PrivateKey, feature string) func(hublicense.Challenge) hublicense.Proof {
	t.Helper()
	key := relayPeerKey(t)
	credential := runtimeLicenseToken(t, signer, key, 1, time.Now().Add(time.Minute).Unix(), feature)
	sign := func(challenge hublicense.Challenge) hublicense.Proof {
		t.Helper()
		proof, err := hublicense.SignProof(challenge, credential, key)
		if err != nil {
			t.Fatal(err)
		}
		return proof
	}
	pipe.send(map[string]any{"operation": "license-grant", "proof": sign(pipe.challenge)})
	pipe.expect("license-ready")
	return sign
}

func startRelayLicensePipe(t *testing.T, binary, mode string) relayLicensePipe {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	cmd := exec.CommandContext(ctx, binary)
	t.Cleanup(func() {
		cancel()
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	})
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	encoder, decoder := json.NewEncoder(input), json.NewDecoder(output)
	send := func(value any) {
		t.Helper()
		if err := encoder.Encode(value); err != nil {
			t.Fatal(err)
		}
	}
	next := func() relayLicenseFrame {
		t.Helper()
		var frame relayLicenseFrame
		if err := decoder.Decode(&frame); err != nil {
			t.Fatalf("read relay frame: %v", err)
		}
		return frame
	}
	expect := func(kind string) relayLicenseFrame {
		t.Helper()
		frame := next()
		if frame.Kind != kind || frame.Error != "" {
			t.Fatalf("expected %q, got %q (%s)", kind, frame.Kind, frame.Error)
		}
		return frame
	}
	send(map[string]string{"mode": "license", "work": mode, "version": relayprocess.ProtocolVersion, "instanceId": "test-relay"})
	challenge := expect("license-challenge").Challenge
	if challenge.Component != "relay-"+mode || challenge.Operation != "start" || challenge.Identity != "test-relay" {
		t.Fatalf("incorrect relay challenge: %+v", challenge)
	}
	return relayLicensePipe{cmd: cmd, close: input.Close, challenge: challenge, send: send, next: next, expect: expect}
}
