package license

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestVerifyDesktopLease(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	binaryEncoding := base64.RawURLEncoding
	jwk, err := json.Marshal(map[string]string{"kty": "RSA", "n": binaryEncoding.EncodeToString(privateKey.N.Bytes()),
		"e": binaryEncoding.EncodeToString(big.NewInt(int64(privateKey.E)).Bytes())})
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := sha256.Sum256(jwk)
	kid := binaryEncoding.EncodeToString(fingerprint[:])
	configJSON, err := json.Marshal(map[string]any{"issuer": testIssuer, "clientId": "desktop-client", "build": 1,
		"publicKeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicKey}))}})
	if err != nil {
		t.Fatal(err)
	}
	config, err := ParseDesktopBuildConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	newKey := func() *ecdsa.PrivateKey {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	lease := DesktopLeaseRequest{DeviceID: "00000000-0000-4000-8000-000000000001", RunID: "00000000-0000-4000-8000-000000000002",
		DeviceKey: newKey(), RunKey: newKey()}
	_, deviceJKT, _ := desktopDeviceKey(lease.DeviceKey)
	_, runJKT, _ := desktopDeviceKey(lease.RunKey)
	now := time.Unix(1800000000, 0)
	client := &OAuthClient{issuer: testIssuer}
	header := `{"alg":"RS256","kid":"` + kid + `","typ":"connect-hub-license+jwt"}`
	for _, scenario := range []struct {
		name   string
		header string
		alter  func(map[string]any)
		want   error
	}{
		{"valid", header, func(map[string]any) {}, nil},
		{"regular JWT", strings.Replace(header, "connect-hub-license+jwt", "JWT", 1), func(map[string]any) {}, ErrDesktopLicense},
		{"unknown key", strings.Replace(header, kid, "other", 1), func(map[string]any) {}, ErrDesktopLicense},
		{"duplicate header", strings.Replace(header, "\"kid\"", `"kid":"other","kid"`, 1), func(map[string]any) {}, ErrDesktopLicense},
		{"wrong run key", header, func(claims map[string]any) { claims["cnf"] = map[string]string{"jkt": deviceJKT} }, ErrDesktopLicense},
		{"wrong audience", header, func(claims map[string]any) { claims["aud"] = []string{"connect-hub-runtime"} }, ErrDesktopLicense},
		{"missing feature", header, func(claims map[string]any) { claims["features"] = []string{"relay.join"} }, ErrDesktopLicense},
		{"expired", header, func(claims map[string]any) { claims["exp"] = now.Unix() }, ErrDesktopLicense},
		{"long TTL", header, func(claims map[string]any) { claims["exp"] = now.Unix() + 4201 }, ErrDesktopLicense},
		// 管理员改设备策略后 revision 会递增，许可必须继续可用：服务端每次签发都
		// 重新校验策略，客户端只该要求一个正数，不能钉死初始值 1。
		{"policy revision after admin edit", header, func(claims map[string]any) { claims["policy_revision"] = 7 }, nil},
		{"missing policy revision", header, func(claims map[string]any) { claims["policy_revision"] = 0 }, ErrDesktopLicense},
		// 签发端用自己的时钟盖 iat，客户端用本机时钟验。本机慢几十秒是常态
		// （Windows 未对齐 NTP 很常见），这段时间不该被判成伪造许可。
		{"issued slightly in the client's future", header, func(claims map[string]any) {
			claims["iat"] = now.Unix() + 30
			claims["nbf"] = now.Unix() + 30
		}, nil},
		{"issued far in the client's future", header, func(claims map[string]any) {
			claims["iat"] = now.Unix() + 7200
			claims["nbf"] = now.Unix() + 7200
			claims["exp"] = now.Unix() + 10800
		}, ErrDesktopLicense},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			payload := map[string]any{
				"iss": testIssuer, "aud": "connect-hub-runtime", "sub": "account", "service_id": "connect-hub-desktop",
				"device_id": lease.DeviceID, "run_id": lease.RunID, "cnf": map[string]string{"jkt": runJKT},
				"device_jkt": deviceJKT, "features": []string{"desktop.use", "relay.join"}, "lease_seq": 1, "policy_revision": 1,
				"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Unix() + 4200, "jti": "00000000-0000-4000-8000-000000000003",
			}
			scenario.alter(payload)
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			encoding := base64.RawURLEncoding
			unsigned := encoding.EncodeToString([]byte(scenario.header)) + "." + encoding.EncodeToString(raw)
			digest := sha256.Sum256([]byte(unsigned))
			signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
			if err != nil {
				t.Fatal(err)
			}
			claims, err := client.VerifyDesktopLease(unsigned+"."+encoding.EncodeToString(signature), config.Trust, "account", lease, now)
			if !errors.Is(err, scenario.want) || (err == nil && (claims.Sequence != 1 || claims.Expires != now.Unix()+4200)) {
				t.Fatalf("unexpected verification result %+v, %v", claims, err)
			}
			if _, err := client.VerifyDesktopLease(unsigned+".AA", config.Trust, "account", lease, now); !errors.Is(err, ErrDesktopLicense) {
				t.Fatalf("unexpected result for invalid signature: %v", err)
			}
		})
	}
}

// 拒绝原因必须能落到日志里。以前所有拒绝都只有一句 ErrLicense，线上只能靠猜
// 是本机时钟、issuer 还是签名问题——这个测试锁定「每种拒绝都说得出原因」。
func TestLeaseRejectionExplainsWhy(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	encoding := base64.RawURLEncoding
	jwk, err := json.Marshal(map[string]string{
		"kty": "RSA",
		"n":   encoding.EncodeToString(privateKey.N.Bytes()),
		"e":   encoding.EncodeToString(big.NewInt(int64(privateKey.E)).Bytes()),
	})
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := sha256.Sum256(jwk)
	kid := encoding.EncodeToString(fingerprint[:])
	configJSON, err := json.Marshal(map[string]any{
		"issuer": testIssuer, "clientId": "desktop-client", "build": 1,
		"publicKeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki}))},
	})
	if err != nil {
		t.Fatal(err)
	}
	config, err := ParseDesktopBuildConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	lease := DesktopLeaseRequest{
		DeviceID:  "00000000-0000-4000-8000-000000000001",
		RunID:     "00000000-0000-4000-8000-000000000002",
		DeviceKey: mustECKey(t),
		RunKey:    mustECKey(t),
	}
	_, deviceJKT, _ := desktopDeviceKey(lease.DeviceKey)
	_, runJKT, _ := desktopDeviceKey(lease.RunKey)
	now := time.Unix(1800000000, 0)
	client := &OAuthClient{issuer: testIssuer}
	sign := func(header string, alter func(map[string]any)) string {
		payload := map[string]any{
			"iss": testIssuer, "aud": "connect-hub-runtime", "sub": "account", "service_id": "connect-hub-desktop",
			"device_id": lease.DeviceID, "run_id": lease.RunID, "cnf": map[string]string{"jkt": runJKT},
			"device_jkt": deviceJKT, "features": []string{"desktop.use"}, "lease_seq": 1, "policy_revision": 1,
			"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Unix() + 4200,
			"jti": "00000000-0000-4000-8000-000000000003",
		}
		alter(payload)
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		unsigned := encoding.EncodeToString([]byte(header)) + "." + encoding.EncodeToString(raw)
		digest := sha256.Sum256([]byte(unsigned))
		signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return unsigned + "." + encoding.EncodeToString(signature)
	}
	header := `{"alg":"RS256","kid":"` + kid + `","typ":"connect-hub-license+jwt"}`
	for _, scenario := range []struct {
		name   string
		header string
		alter  func(map[string]any)
		reason string
	}{
		{"unknown key", strings.Replace(header, kid, "somebody-else", 1), func(map[string]any) {}, "签名校验失败"},
		{"foreign issuer", header, func(c map[string]any) { c["iss"] = "https://evil.example" }, "issuer"},
		{"duplicate header", strings.Replace(header, `"kid"`, `"kid":"x","kid"`, 1), func(map[string]any) {}, "重复字段"},
		{"client clock behind", header, func(c map[string]any) {
			c["iat"], c["nbf"] = now.Unix()+300, now.Unix()+300
		}, "本机时钟偏慢"},
		{"client clock ahead", header, func(c map[string]any) { c["exp"] = now.Unix() - 60 }, "已过期"},
		{"oversized ttl", header, func(c map[string]any) { c["exp"] = now.Unix() + 5000 }, "70 分钟"},
		{"unknown feature", header, func(c map[string]any) { c["features"] = []string{"desktop.use", "root.everything"} }, "未知 feature"},
		{"missing sequence", header, func(c map[string]any) { c["lease_seq"] = 0 }, "lease_seq"},
		{"wrong subject", header, func(c map[string]any) { c["sub"] = "someone-else" }, "登录账号"},
		{"wrong run", header, func(c map[string]any) { c["run_id"] = "00000000-0000-4000-8000-000000000009" }, "本次运行"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			token := sign(scenario.header, scenario.alter)
			_, err := client.VerifyDesktopLease(token, config.Trust, "account", lease, now)
			if !errors.Is(err, ErrDesktopLicense) {
				t.Fatalf("expected a license rejection, got %v", err)
			}
			if !strings.Contains(err.Error(), scenario.reason) {
				t.Fatalf("reason %q missing from %q", scenario.reason, err.Error())
			}
		})
	}
}

func mustECKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
