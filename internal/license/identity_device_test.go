package license

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/store"
)

// 解绑后服务端把设备留在 unbound。点「检查授权」必须重新提交申请，
// 否则客户端只会反复读到 unbound、界面上永远给不出可执行的下一步。
// 撤销（revoked）不能这样自动复活。
func TestEnsureDeviceReRegistersReleasedDevice(t *testing.T) {
	const subject = "account"
	var registrations atomic.Int32
	var state atomic.Value
	state.Store("")
	var thumbprint atomic.Value
	keychain := store.NewMemorySecrets()

	client := oauthTestClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/desktop/devices":
			if request.Method == http.MethodGet {
				current := state.Load().(string)
				if current == "" {
					_, _ = io.WriteString(writer, `{"devices":[]}`)
					return
				}
				_ = json.NewEncoder(writer).Encode(map[string]any{"devices": []map[string]any{{
					"id": "device-1", "name": "test", "state": current,
					"deviceJkt": thumbprint.Load().(string), "bindingGeneration": 2,
					// pending 状态的设备必须带 8 位申请码，否则客户端会判为无效响应。
					"requestCode": "ABCDEF12",
				}}})
				return
			}
			registrations.Add(1)
			_ = json.NewEncoder(writer).Encode(map[string]any{"device": map[string]any{
				"id": "device-1", "name": "test", "state": "pending",
				"deviceJkt": thumbprint.Load().(string), "requestCode": "ABCDEF12", "bindingGeneration": 1,
			}})
		case "/api/desktop/challenges":
			var body struct {
				Name      string          `json:"name"`
				PublicJWK devicePublicJWK `json:"publicJwk"`
			}
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Errorf("invalid challenge request: %v", err)
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			canonical, err := json.Marshal(body.PublicJWK)
			if err != nil {
				t.Errorf("marshal public jwk: %v", err)
				writer.WriteHeader(http.StatusInternalServerError)
				return
			}
			digest := sha256.Sum256(canonical)
			jkt := base64.RawURLEncoding.EncodeToString(digest[:])
			thumbprint.Store(jkt)
			nonce := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
			nameHash := sha256.Sum256([]byte(body.Name))
			payload, err := json.Marshal([]any{
				float64(1), testIssuer, subject, "desktop-client", desktopDeviceService, registerDeviceAction,
				nonce, jkt, nil, hex.EncodeToString(nameHash[:]),
			})
			if err != nil {
				t.Errorf("marshal proof payload: %v", err)
				writer.WriteHeader(http.StatusInternalServerError)
				return
			}
			writer.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"nonce": nonce, "expiresAt": time.Now().Add(time.Minute).Unix(), "proofPayload": string(payload),
			})
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	identity, err := OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.Remember(OAuthCredentials{Subject: subject, AccessToken: "access", RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}

	device, _, _, err := identity.EnsureDevice(context.Background(), "test", false)
	if err != nil || device.State != "pending" || registrations.Load() != 1 {
		t.Fatalf("first registration = %q, %d registrations, err %v", device.State, registrations.Load(), err)
	}

	for _, scenario := range []struct {
		name         string
		state        string
		reapply      bool
		wantState    string
		wantRegister int32
	}{
		{"unbound old device cannot reclaim a slot in background", "unbound", false, "unbound", 1},
		{"unbound device can reapply explicitly", "unbound", true, "pending", 2},
		{"pending device is only polled in background", "pending", false, "pending", 2},
		{"pending device can reapply after freeing quota", "pending", true, "pending", 3},
		{"revoked device is not resubmitted", "revoked", true, "revoked", 3},
		{"approved device is not resubmitted", "approved", true, "approved", 3},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			state.Store(scenario.state)
			device, _, _, err := identity.EnsureDevice(context.Background(), "test", scenario.reapply)
			if err != nil || device.State != scenario.wantState || registrations.Load() != scenario.wantRegister {
				t.Fatalf("got state %q, %d registrations, err %v", device.State, registrations.Load(), err)
			}
		})
	}
}
