//go:build linux || windows

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"testing"
)

// embeddedTrustConfig 造一份和 buildtool 注入格式相同的公开配置：
// 固定 HTTPS issuer 加一把 RSA 公钥，再整体 base64url。
func embeddedTrustConfig(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"issuer":     "https://auth.example.test",
		"publicKeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))},
	})
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// 打包脚本用 --authorization-required 判定发布包是否带信任配置，这里钉住三件事：
// 开发构建说 no、正式配置说 yes、坏配置直接报错（不能悄悄变成 no）。
func TestAuthorizationStateReportsEmbeddedTrust(t *testing.T) {
	previous := desktopLicenseBuild
	t.Cleanup(func() { desktopLicenseBuild = previous })

	desktopLicenseBuild = ""
	if state, err := authorizationState(); err != nil || state != "no" {
		t.Fatalf("development build reported %q, %v", state, err)
	}

	desktopLicenseBuild = embeddedTrustConfig(t)
	if state, err := authorizationState(); err != nil || state != "yes" {
		t.Fatalf("release build reported %q, %v", state, err)
	}

	desktopLicenseBuild = "not-a-trust-payload"
	if state, err := authorizationState(); err == nil || state != "" {
		t.Fatalf("broken trust payload reported %q, %v", state, err)
	}
}
