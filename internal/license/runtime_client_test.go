package license

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopRuntimeProof(t *testing.T) {
	deviceKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	runKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, deviceJKT, _ := desktopDeviceKey(deviceKey)
	runJWK, runJKT, _ := desktopDeviceKey(runKey)
	lease := DesktopLeaseRequest{
		DeviceID: "00000000-0000-4000-a000-000000000001", RunID: "00000000-0000-4000-a000-000000000002",
		OperationID: "00000000-0000-4000-a000-000000000003", BindingGeneration: 3, Build: 7, DeviceKey: deviceKey, RunKey: runKey,
	}
	credentials := OAuthCredentials{Subject: "subject", AccessToken: "desktop-access"}
	const nonce = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const testLicense = "header.payload.signature"
	for _, scenario := range []struct {
		name, action, method, endpoint, challengeRunID string
		generation                                     any
		want                                           error
	}{
		{"issue", "lease.issue", "POST", "/api/desktop/leases", lease.RunID, 3, nil},
		{"release", "lease.release", "DELETE", "/api/desktop/leases/current", lease.RunID, 3, nil},
		{"mismatched run", "lease.issue", "POST", "/api/desktop/leases", lease.OperationID, 3, ErrDesktopRuntime},
		{"missing binding", "lease.issue", "POST", "/api/desktop/leases", lease.RunID, nil, ErrDesktopRuntime},
		{"changed binding", "lease.release", "DELETE", "/api/desktop/leases/current", lease.RunID, 4, ErrDesktopRuntime},
		{"malformed binding", "lease.issue", "POST", "/api/desktop/leases", lease.RunID, map[string]int{"generation": 3}, ErrDesktopRuntime},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var sent atomic.Bool
			client := oauthTestClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				var data struct {
					desktopLeaseInput
					Action   string `json:"action"`
					Nonce    string `json:"nonce"`
					Proof    string `json:"proof"`
					RunProof string `json:"runProof"`
				}
				if request.Header.Get("Authorization") != "Bearer desktop-access" || json.NewDecoder(request.Body).Decode(&data) != nil ||
					data.desktopLeaseInput != (desktopLeaseInput{DeviceID: lease.DeviceID, RunID: lease.RunID, OperationID: lease.OperationID,
						ProtocolVersion: 1, Build: lease.Build, RunPublicJWK: runJWK}) {
					t.Error("invalid desktop runtime request")
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				canonical := `["` + lease.DeviceID + `","` + lease.RunID + `","` + lease.OperationID + `",1,7]`
				bodyHash := sha256.Sum256([]byte(canonical))
				fields := []any{1, testIssuer, "subject", "desktop-client", "connect-hub-desktop", scenario.action,
					nonce, deviceJKT, runJKT, hex.EncodeToString(bodyHash[:]), scenario.challengeRunID}
				if scenario.generation != nil {
					fields = append(fields, scenario.generation)
				}
				payload, _ := json.Marshal(fields)
				if request.URL.Path == "/api/desktop/challenges" {
					if request.Method != http.MethodPost || data.Action != scenario.action || data.Proof != "" || data.RunProof != "" {
						t.Error("incorrect challenge request")
					}
					writer.WriteHeader(http.StatusCreated)
					_ = json.NewEncoder(writer).Encode(desktopChallenge{nonce, time.Now().Add(time.Minute).UnixMilli(), string(payload)})
					return
				}
				sent.Store(true)
				if request.URL.Path != scenario.endpoint || request.Method != scenario.method || data.Nonce != nonce ||
					!verifyRuntimeTestProof(data.Proof, payload, &deviceKey.PublicKey) || !verifyRuntimeTestProof(data.RunProof, payload, &runKey.PublicKey) {
					t.Error("incorrect submitted runtime proof")
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(writer).Encode(map[string]any{"license": testLicense, "released": true})
			}))
			var operationError error
			if scenario.action == "lease.release" {
				operationError = client.ReleaseDesktopLease(context.Background(), credentials, lease)
			} else {
				var token string
				token, operationError = client.IssueDesktopLease(context.Background(), credentials, lease)
				if scenario.want == nil && token != testLicense {
					t.Errorf("unexpected lease response %q", token)
				}
			}
			if !errors.Is(operationError, scenario.want) || sent.Load() != (scenario.want == nil) {
				t.Fatalf("operation returned %v and sent proof %t", operationError, sent.Load())
			}
		})
	}
}

func verifyRuntimeTestProof(proof string, payload []byte, key *ecdsa.PublicKey) bool {
	parts := strings.Split(proof, ".")
	enc := base64.RawURLEncoding
	if len(parts) != 3 || parts[0] != enc.EncodeToString([]byte(desktopProofHeader)) || parts[1] != enc.EncodeToString(payload) {
		return false
	}
	signature, err := enc.Strict().DecodeString(parts[2])
	if err != nil || len(signature) != 64 {
		return false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:]))
}

// 用户在界面上确认接管后，下一次请求必须带上 takeover 并立刻到期重试。
func TestAllowTakeoverSchedulesImmediateRetry(t *testing.T) {
	run, now := desktopRunFixture(t)
	run.mu.Lock()
	run.nextAttempt = now.Add(time.Hour)
	run.mu.Unlock()
	const occupied = "00000000-0000-4000-8000-00000000000a"
	run.AllowTakeover(occupied)
	run.mu.Lock()
	takeover := run.request.TakeoverRunID
	next := run.nextAttempt
	run.mu.Unlock()
	if takeover != occupied {
		t.Fatal("takeover flag was not set")
	}
	if next.After(*now) {
		t.Fatalf("takeover did not schedule an immediate attempt: %v", next)
	}
}
