package license

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// desktopDeviceService 是未声明产品时的服务标识；实际取值走
	// client.serviceID（多产品后由构建配置决定）。
	desktopDeviceService = DefaultDesktopService
	registerDeviceAction = "device.register"
	desktopProofHeader   = `{"alg":"ES256","typ":"connect-hub-device-proof+jws"}`
)

var ErrDesktopDevice = errors.New("desktop device request failed")
var errDesktopTransport = fmt.Errorf("desktop authorization connection failed: %w", ErrDesktopDevice)

type DesktopDevice struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	State             string `json:"state"`
	DeviceJKT         string `json:"deviceJkt"`
	RequestCode       string `json:"requestCode"`
	BindingGeneration int64  `json:"bindingGeneration"`
	Paused            bool   `json:"paused"`
}

type DesktopAPIError struct {
	Status     int
	RetryAfter time.Duration
	Code       string
	// Details 是服务端给出的结构化补充（例如名额已满时已占用的设备名）。
	// 客户端只用来补充提示文案，不参与任何授权判断。
	Details json.RawMessage
}

func (err *DesktopAPIError) Error() string {
	return fmt.Sprintf("desktop device request returned HTTP %d", err.Status)
}

type devicePublicJWK struct {
	Curve   string `json:"crv"`
	KeyType string `json:"kty"`
	X       string `json:"x"`
	Y       string `json:"y"`
}

type desktopChallenge struct {
	Nonce        string `json:"nonce"`
	ExpiresAt    int64  `json:"expiresAt"`
	ProofPayload string `json:"proofPayload"`
}

func (challenge desktopChallenge) matches(expected []any) bool {
	enc := base64.RawURLEncoding
	nonce, err := enc.Strict().DecodeString(challenge.Nonce)
	if err != nil || len(nonce) != 32 || enc.EncodeToString(nonce) != challenge.Nonce || challenge.ExpiresAt <= 0 {
		return false
	}
	var payload []any
	return json.Unmarshal([]byte(challenge.ProofPayload), &payload) == nil && slices.Equal(payload, expected)
}

func signDesktopProof(payload string, key *ecdsa.PrivateKey) (string, error) {
	enc := base64.RawURLEncoding
	message := enc.EncodeToString([]byte(desktopProofHeader)) + "." + enc.EncodeToString([]byte(payload))
	digest := sha256.Sum256([]byte(message))
	rValue, sValue, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", ErrDesktopDevice
	}
	var signature [64]byte
	rValue.FillBytes(signature[:32])
	sValue.FillBytes(signature[32:])
	return message + "." + enc.EncodeToString(signature[:]), nil
}

func desktopDeviceKey(key *ecdsa.PrivateKey) (devicePublicJWK, string, error) {
	if key == nil || key.Curve != elliptic.P256() || key.X == nil || key.Y == nil ||
		!key.Curve.IsOnCurve(key.X, key.Y) || key.D == nil || key.D.Sign() <= 0 || key.D.Cmp(key.Curve.Params().N) >= 0 {
		return devicePublicJWK{}, "", ErrDesktopDevice
	}
	enc := base64.RawURLEncoding
	jwk := devicePublicJWK{
		Curve: "P-256", KeyType: "EC",
		X: enc.EncodeToString(key.X.FillBytes(make([]byte, 32))),
		Y: enc.EncodeToString(key.Y.FillBytes(make([]byte, 32))),
	}
	canonical, err := json.Marshal(jwk)
	if err != nil {
		return devicePublicJWK{}, "", ErrDesktopDevice
	}
	thumbprint := sha256.Sum256(canonical)
	return jwk, enc.EncodeToString(thumbprint[:]), nil
}

func (client *OAuthClient) RegisterDevice(ctx context.Context, credentials OAuthCredentials, name string, key *ecdsa.PrivateKey) (DesktopDevice, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, oauthFlowBudget)
	defer cancel()
	name = strings.Trim(name, " ")
	if credentials.Subject == "" || !utf8.ValidString(name) || name == "" ||
		len(utf16.Encode([]rune(name))) > 80 || strings.ContainsFunc(name, func(value rune) bool { return value < 0x20 || value == 0x7f }) {
		return DesktopDevice{}, 0, ErrDesktopDevice
	}
	jwk, thumbprint, err := desktopDeviceKey(key)
	if err != nil {
		return DesktopDevice{}, 0, err
	}
	type registration struct {
		Name      string          `json:"name"`
		PublicJWK devicePublicJWK `json:"publicJwk"`
	}
	device := registration{Name: name, PublicJWK: jwk}
	var challenge desktopChallenge
	retry, err := client.desktopJSON(ctx, credentials.AccessToken, http.MethodPost, "/api/desktop/challenges", struct {
		registration
		Action string `json:"action"`
	}{device, registerDeviceAction}, &challenge, http.StatusCreated)
	if err != nil {
		return DesktopDevice{}, retry, err
	}
	bodyHash := sha256.Sum256([]byte(name))
	if !challenge.matches([]any{
		float64(1), client.issuer, credentials.Subject, client.clientID, client.serviceID, registerDeviceAction,
		challenge.Nonce, thumbprint, nil, hex.EncodeToString(bodyHash[:]),
	}) {
		return DesktopDevice{}, 0, ErrDesktopDevice
	}
	proof, err := signDesktopProof(challenge.ProofPayload, key)
	if err != nil {
		return DesktopDevice{}, 0, ErrDesktopDevice
	}
	var result struct {
		Device DesktopDevice `json:"device"`
	}
	retry, err = client.desktopJSON(ctx, credentials.AccessToken, http.MethodPost, "/api/desktop/devices", struct {
		registration
		Nonce string `json:"nonce"`
		Proof string `json:"proof"`
	}{device, challenge.Nonce, proof}, &result, http.StatusOK)
	if err != nil {
		return DesktopDevice{}, retry, err
	}
	if result.Device.DeviceJKT != thumbprint || !validDesktopDevice(result.Device) {
		return DesktopDevice{}, 0, ErrDesktopDevice
	}
	return result.Device, retry, nil
}

func (client *OAuthClient) DesktopDevices(ctx context.Context, accessToken string) ([]DesktopDevice, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, oauthHTTPBudget)
	defer cancel()
	var result struct {
		Devices []DesktopDevice `json:"devices"`
	}
	retry, err := client.desktopJSON(ctx, accessToken, http.MethodGet, "/api/desktop/devices", nil, &result, http.StatusOK)
	if err != nil {
		return nil, retry, err
	}
	if result.Devices == nil {
		return nil, 0, ErrDesktopDevice
	}
	for _, device := range result.Devices {
		if !validDesktopDevice(device) {
			return nil, 0, ErrDesktopDevice
		}
	}
	return result.Devices, retry, nil
}

func validDesktopDevice(device DesktopDevice) bool {
	if device.ID == "" || device.DeviceJKT == "" {
		return false
	}
	switch device.State {
	case "pending":
		return len(device.RequestCode) == 8
	case "approved":
		return validBindingGeneration(device.BindingGeneration)
	case "unbound", "revoked":
		return true
	}
	return false
}

func (client *OAuthClient) desktopJSON(ctx context.Context, token, method, path string, input, output any, expectedStatus int) (time.Duration, error) {
	if token == "" {
		return 0, ErrDesktopDevice
	}
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return 0, ErrDesktopDevice
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, client.issuer+path, body)
	if err != nil {
		return 0, ErrDesktopDevice
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.http.Do(request)
	if err != nil {
		if timeout := requestTimeoutError(ctx, method, path); timeout != nil {
			return 0, timeout
		}
		return 0, errDesktopTransport
	}
	defer response.Body.Close()
	seconds, _ := strconv.ParseUint(response.Header.Get("Retry-After"), 10, 31)
	retry := time.Duration(seconds) * time.Second
	if response.StatusCode != expectedStatus {
		var failure struct {
			Code    string          `json:"code"`
			Details json.RawMessage `json:"details"`
		}
		if json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&failure) != nil {
			failure.Code = ""
		}
		return retry, &DesktopAPIError{Status: response.StatusCode, RetryAfter: retry,
			Code: failure.Code, Details: failure.Details}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, oauthBodyLimit+1))
	if err != nil && ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if err != nil || len(raw) > oauthBodyLimit || json.Unmarshal(raw, output) != nil {
		return 0, ErrDesktopDevice
	}
	return retry, nil
}
