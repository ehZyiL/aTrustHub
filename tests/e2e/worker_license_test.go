package e2e

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"os/exec"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/workeripc"
	"github.com/mythologyli/zju-connect/hublicense"
)

func TestWorkerRuntimeLicenseHandshake(t *testing.T) {
	signer, config := runtimeLicenseSigner(t)
	licensed := buildWorker(t, "-ldflags=-X main.desktopLicenseBuild="+config)
	t.Run("legacy start is refused by licensed worker", func(t *testing.T) {
		start := workeripc.Message{Version: workeripc.Version, Session: "legacy", Type: "start", Config: &workeripc.Config{}}
		if code, raw := runWorker(t, licensed, string(workerLicenseJSON(t, start))); code != 1 || raw != "" {
			t.Fatalf("legacy start reached the configuration path: exit %d, frame %q", code, raw)
		}
	})
	t.Run("worker without trust cannot grant a license", func(t *testing.T) {
		legacy := buildWorker(t)
		begin := workeripc.Message{Version: workeripc.Version, Session: "legacy", Type: "license_begin"}
		if code, raw := runWorker(t, legacy, string(workerLicenseJSON(t, begin))); code != 1 || raw != "" {
			t.Fatalf("worker without trust answered a license challenge request: exit %d, frame %q", code, raw)
		}
	})
	t.Run("trusted proof permits configuration validation", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, licensed)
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
		defer func() {
			_ = input.Close()
			if cmd.ProcessState == nil {
				cancel()
				_ = cmd.Wait()
			}
		}()
		const session = "licensed-worker"
		encoder := json.NewEncoder(input)
		decoder := json.NewDecoder(output)
		send := func(message workeripc.Message) {
			message.Version, message.Session = workeripc.Version, session
			if err := encoder.Encode(message); err != nil {
				t.Fatal(err)
			}
		}
		expect := func(kind string) workeripc.Message {
			var message workeripc.Message
			if err := decoder.Decode(&message); err != nil {
				t.Fatalf("read %s: %v", kind, err)
			}
			if message.Type != kind || message.Version != workeripc.Version || message.Session != session {
				t.Fatalf("unexpected worker frame: type %q, version %d, session %q", message.Type, message.Version, message.Session)
			}
			return message
		}
		send(workeripc.Message{Type: "license_begin"})
		challenge := expect("license_challenge")
		if challenge.Kind != "start" {
			t.Fatalf("initial challenge operation = %q", challenge.Kind)
		}
		proof := runtimeLicenseProof(t, signer, hublicense.Challenge{
			Component: "worker", Identity: session, Operation: "start", Nonce: challenge.ChallengeID,
		}, 60)
		send(workeripc.Message{Type: "license_grant", LicenseProof: workerLicenseJSON(t, proof)})
		expect("license_ready")
		send(workeripc.Message{Type: "start", Config: &workeripc.Config{}})
		if response := expect("error"); response.Error != "VPN 服务器地址无效" {
			t.Fatalf("worker did not reach local configuration validation: %q", response.Error)
		}
		var exit *exec.ExitError
		if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("invalid configuration returned %v", err)
		}
	})
}

const testRuntimeIssuer = "https://auth.example.test"

func runtimeLicenseSigner(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	signer, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rawKey, err := x509.MarshalPKIXPublicKey(&signer.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	config := workerLicenseJSON(t, map[string]any{"issuer": testRuntimeIssuer, "publicKeys": []string{
		string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: rawKey})),
	}})
	return signer, base64.RawURLEncoding.EncodeToString(config)
}

func runtimeLicenseProof(t *testing.T, signer *rsa.PrivateKey, challenge hublicense.Challenge, seconds int64, extraFeatures ...string) hublicense.Proof {
	t.Helper()
	runKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := hublicense.SignProof(challenge, runtimeLicenseToken(t, signer, runKey, 1, time.Now().Unix()+seconds, extraFeatures...), runKey)
	if err != nil {
		t.Fatal(err)
	}
	return proof
}

func runtimeLicenseToken(t *testing.T, signer *rsa.PrivateKey, runKey *ecdsa.PrivateKey, sequence, expires int64, extraFeatures ...string) string {
	t.Helper()
	encode := base64.RawURLEncoding.EncodeToString
	runJWK := hublicense.PublicKey{Curve: "P-256", Type: "EC", X: encode(runKey.X.FillBytes(make([]byte, 32))), Y: encode(runKey.Y.FillBytes(make([]byte, 32)))}
	runDigest := sha256.Sum256(workerLicenseJSON(t, runJWK))
	runIDBytes := append([]byte(nil), runDigest[:16]...)
	runIDBytes[6] = runIDBytes[6]&0x0f | 0x40
	runIDBytes[8] = runIDBytes[8]&0x3f | 0x80
	runIDHex := hex.EncodeToString(runIDBytes)
	runID := runIDHex[:8] + "-" + runIDHex[8:12] + "-" + runIDHex[12:16] + "-" + runIDHex[16:20] + "-" + runIDHex[20:]
	deviceDigest := sha256.Sum256([]byte("separate test device"))
	issued := time.Now().Unix()
	claims := hublicense.Claims{
		Issuer: testRuntimeIssuer, Audience: "connect-hub-runtime", Subject: "tester", ServiceID: "connect-hub-desktop",
		DeviceID: "40000000-0000-4000-8000-000000000001", RunID: runID, ID: "40000000-0000-4000-8000-000000000003",
		DeviceJKT: encode(deviceDigest[:]), Features: append([]string{"desktop.use"}, extraFeatures...), Sequence: sequence, PolicyRevision: 1,
		IssuedAt: issued, NotBefore: issued, Expires: expires,
	}
	claims.Confirmation.JKT = encode(runDigest[:])
	publicKeyDigest := sha256.Sum256(workerLicenseJSON(t, map[string]string{
		"kty": "RSA", "n": encode(signer.N.Bytes()), "e": encode(big.NewInt(int64(signer.E)).Bytes()),
	}))
	header := workerLicenseJSON(t, map[string]string{"alg": "RS256", "typ": "connect-hub-license+jwt", "kid": encode(publicKeyDigest[:])})
	unsigned := encode(header) + "." + encode(workerLicenseJSON(t, claims))
	digest := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, signer, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return unsigned + "." + encode(signature)
}

func workerLicenseJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
