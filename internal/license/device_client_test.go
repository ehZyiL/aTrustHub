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

func TestRegisterDeviceProof(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const name = "旅行电脑 <2026>"
	const nonce = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	credentials := OAuthCredentials{Subject: "subject", AccessToken: "desktop-access"}
	for _, scenario := range []struct {
		name    string
		subject string
		want    error
	}{
		{"authorized subject", "subject", nil},
		{"wrong subject", "someone-else", ErrDesktopDevice},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var sentProof atomic.Bool
			client := oauthTestClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				var data struct {
					Name   string            `json:"name"`
					JWK    map[string]string `json:"publicJwk"`
					Action string            `json:"action"`
					Nonce  string            `json:"nonce"`
					Proof  string            `json:"proof"`
				}
				if request.Method != http.MethodPost || request.Header.Get("Authorization") != "Bearer desktop-access" ||
					json.NewDecoder(request.Body).Decode(&data) != nil || data.Name != name || len(data.JWK) != 4 {
					t.Error("invalid device request")
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				canonical, _ := json.Marshal(data.JWK)
				jwkHash := sha256.Sum256(canonical)
				thumbprint := base64.RawURLEncoding.EncodeToString(jwkHash[:])
				bodyHash := sha256.Sum256([]byte(name))
				payload, _ := json.Marshal([]any{1, testIssuer, scenario.subject, "desktop-client", "connect-hub-desktop",
					"device.register", nonce, thumbprint, nil, hex.EncodeToString(bodyHash[:])})
				writer.Header().Set("Content-Type", "application/json")
				switch request.URL.Path {
				case "/api/desktop/challenges":
					if data.Action != "device.register" || data.Proof != "" {
						t.Error("invalid challenge request")
					}
					writer.WriteHeader(http.StatusCreated)
					_ = json.NewEncoder(writer).Encode(map[string]any{"nonce": nonce, "expiresAt": time.Now().Add(time.Minute).UnixMilli(), "proofPayload": string(payload)})
				case "/api/desktop/devices":
					sentProof.Store(true)
					parts := strings.Split(data.Proof, ".")
					if len(parts) != 3 || data.Nonce != nonce {
						t.Error("invalid proof format")
						writer.WriteHeader(http.StatusBadRequest)
						return
					}
					header, _ := base64.RawURLEncoding.DecodeString(parts[0])
					signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
					messageHash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
					if string(header) != `{"alg":"ES256","typ":"connect-hub-device-proof+jws"}` ||
						parts[1] != base64.RawURLEncoding.EncodeToString(payload) || len(signature) != 64 ||
						!ecdsa.Verify(&key.PublicKey, messageHash[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
						t.Error("invalid registration proof signature")
					}
					writer.Header().Set("Retry-After", "5")
					_ = json.NewEncoder(writer).Encode(map[string]any{"device": DesktopDevice{ID: "device", State: "pending", RequestCode: "ABCDEF12", DeviceJKT: thumbprint}})
				default:
					writer.WriteHeader(http.StatusNotFound)
				}
			}))
			device, retry, err := client.RegisterDevice(context.Background(), credentials, name, key)
			if !errors.Is(err, scenario.want) {
				t.Fatalf("registration returned %v, want %v", err, scenario.want)
			}
			if scenario.want == nil && (device.ID != "device" || retry != 5*time.Second || !sentProof.Load()) {
				t.Fatal("pending registration response was not accepted")
			}
			if scenario.want != nil && sentProof.Load() {
				t.Fatal("client signed a challenge for another account")
			}
		})
	}
}

func TestDesktopDevicesRateLimit(t *testing.T) {
	client := oauthTestClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/api/desktop/devices" {
			t.Error("invalid device query")
		}
		writer.Header().Set("Retry-After", "12")
		writer.WriteHeader(http.StatusTooManyRequests)
	}))
	devices, _, err := client.DesktopDevices(context.Background(), "access")
	var responseError *DesktopAPIError
	if devices != nil || !errors.As(err, &responseError) || responseError.Status != 429 || responseError.RetryAfter != 12*time.Second {
		t.Fatalf("device query returned %v", err)
	}
}
