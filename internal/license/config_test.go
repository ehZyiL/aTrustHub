package license

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"testing"
	"time"
)

// buildConfigJSON 生成一份带真公钥的构建配置，避免每个用例重复拼 PEM。
func buildConfigJSON(t *testing.T, extra map[string]any) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	config := map[string]any{
		"issuer": testIssuer, "clientId": "desktop-client", "build": 1,
		"publicKeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))},
	}
	for name, value := range extra {
		config[name] = value
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// 多产品接入只需要换一份配置：product / audience / docsUrl 都要落到结构体里，
// 否则「关于 → 使用说明」和产品名只能写死在代码里。
// 只写 product（照方案文档的示例）也必须能用：客户端把它补成内核的 serviceId，
// 否则第二产品签发的许可会被内核按 Connect Hub 判为无效。
func TestParseDesktopBuildConfigInfersServiceIDFromProduct(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	jwk, err := json.Marshal(map[string]string{"kty": "RSA", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())})
	if err != nil {
		t.Fatal(err)
	}
	kid := base64.RawURLEncoding.EncodeToString(func() []byte { sum := sha256.Sum256(jwk); return sum[:] }())
	// 文档示例的字段集合：有 product、audience，没有 serviceId。
	raw, err := json.Marshal(map[string]any{
		"issuer": testIssuer, "clientId": "demo-client", "build": 2,
		"publicKeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))},
		"product":    "demo-studio-desktop", "audience": "demo-studio-runtime",
	})
	if err != nil {
		t.Fatal(err)
	}
	config, err := ParseDesktopBuildConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0)
	claims := map[string]any{
		"iss": testIssuer, "aud": "demo-studio-runtime", "sub": "account", "service_id": "demo-studio-desktop",
		"device_id": "00000000-0000-4000-8000-000000000001", "run_id": "00000000-0000-4000-8000-000000000002",
		"cnf":        map[string]string{"jkt": base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))},
		"device_jkt": base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)),
		"features":   []string{"desktop.use"}, "lease_seq": 1, "policy_revision": 1,
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Unix() + 4200,
		"jti": "00000000-0000-4000-8000-000000000003",
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	header := `{"alg":"RS256","kid":"` + kid + `","typ":"connect-hub-license+jwt"}`
	unsigned := base64.RawURLEncoding.EncodeToString([]byte(header)) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Trust.Verify(unsigned+"."+base64.RawURLEncoding.EncodeToString(signature), now); err != nil {
		t.Fatalf("product-only config rejected its own licence: %v", err)
	}
	if config.Product != "demo-studio-desktop" {
		t.Fatalf("product = %q", config.Product)
	}
}

func TestParseDesktopBuildConfigCarriesProductFields(t *testing.T) {
	raw := buildConfigJSON(t, map[string]any{
		"product":   "demo-studio-desktop",
		"audience":  "demo-studio-runtime",
		"serviceId": "demo-studio-desktop",
		"docsUrl":   "https://example.com/demo/quickstart",
	})
	config, err := ParseDesktopBuildConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if config.Product != "demo-studio-desktop" {
		t.Fatalf("product = %q", config.Product)
	}
	if config.DocsURL != "https://example.com/demo/quickstart" {
		t.Fatalf("docsUrl = %q", config.DocsURL)
	}
	if config.ClientID != "desktop-client" || config.Build != 1 {
		t.Fatalf("unexpected config %+v", config)
	}
}

func TestParseDesktopBuildConfigCarriesUpdateSource(t *testing.T) {
	config, err := ParseDesktopBuildConfig(buildConfigJSON(t, map[string]any{"updateChannel": "beta"}))
	if err != nil {
		t.Fatal(err)
	}
	// 更新清单与许可共用同一组 publicKeys：客户端只需要内置一套公钥，
	// 服务端只需要维护一把签名私钥。
	if len(config.UpdateKeys) != 1 {
		t.Fatalf("updateKeys = %d", len(config.UpdateKeys))
	}
	if config.UpdateEndpoint != testIssuer+"/api/public/desktop-updates" {
		t.Fatalf("endpoint = %q", config.UpdateEndpoint)
	}
	if config.UpdateChannel != "beta" {
		t.Fatalf("channel = %q", config.UpdateChannel)
	}
}

func TestParseDesktopBuildConfigDefaultsUpdateChannel(t *testing.T) {
	config, err := ParseDesktopBuildConfig(buildConfigJSON(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if config.UpdateChannel != "stable" {
		t.Fatalf("channel = %q", config.UpdateChannel)
	}
}

// 写错的渠道等于把客户端铉定到一个不存在的发布线，打包门禁就该拦住。
func TestParseDesktopBuildConfigRejectsUnknownUpdateChannel(t *testing.T) {
	if _, err := ParseDesktopBuildConfig(buildConfigJSON(t, map[string]any{"updateChannel": "nightly"})); err == nil {
		t.Fatal("未知渠道应当被拒")
	}
}

func TestParseDesktopBuildConfigDefaultsToConnectHub(t *testing.T) {
	config, err := ParseDesktopBuildConfig(buildConfigJSON(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	// 老配置没有 product：按 Connect Hub 的缺省产品处理。这个值与
	// oauth_client.go 的回退规则一致，也直接参与更新清单请求。
	if config.Product != DefaultDesktopService || config.DocsURL != "" {
		t.Fatalf("product=%q docsUrl=%q", config.Product, config.DocsURL)
	}
}

// 用仓库里真正会拿去打包的那份配置跑一遍。这里验证的是「正式包到底会请求
// 哪个 product」：留空会在服务端变成 400，而这个错误只在打包后才会暴露。
func TestRepositoryLicenseConfigProducesUsableUpdateSource(t *testing.T) {
	raw, err := os.ReadFile("../../packaging/desktop-license/hub-license.json")
	if err != nil {
		t.Fatal(err)
	}
	config, err := ParseDesktopBuildConfig(raw)
	if err != nil {
		t.Fatalf("仓库里的正式配置无法解析：%v", err)
	}
	if config.Product != "connect-hub-desktop" {
		t.Fatalf("product = %q，更新清单会拼成 product= 空串", config.Product)
	}
	if config.UpdateEndpoint != "https://cf-auth.ehzyil.cc.cd/api/public/desktop-updates" {
		t.Fatalf("endpoint = %q", config.UpdateEndpoint)
	}
	if config.UpdateChannel != "stable" {
		t.Fatalf("channel = %q", config.UpdateChannel)
	}
	if len(config.UpdateKeys) == 0 {
		t.Fatal("没有更新清单验签公钥")
	}
}

func TestParseDesktopBuildConfigRejectsConflictingProduct(t *testing.T) {
	// 两个字段指向不同产品时，签发的许可和客户端期望的必然对不上。
	raw := buildConfigJSON(t, map[string]any{"product": "a"})
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	config["serviceId"] = "b"
	broken, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseDesktopBuildConfig(broken); err == nil {
		t.Fatal("conflicting product/serviceId was accepted")
	}
}

func TestParseDesktopBuildConfigRejectsUnsafeDocsURL(t *testing.T) {
	for _, docs := range []string{
		"http://example.com/docs",     // 文档由系统浏览器打开，只接受 https
		"javascript:alert(1)",         // 自定义 scheme 等于任意程序执行
		"file:///etc/passwd",          // 本地文件
		"https://user:pw@example.com", // 带凭据的链接
		"https://",
		"https://example.com/\nnext",
	} {
		if _, err := ParseDesktopBuildConfig(buildConfigJSON(t, map[string]any{"docsUrl": docs})); err == nil {
			t.Fatalf("unsafe docsUrl accepted: %q", docs)
		}
	}
	if _, err := ParseDesktopBuildConfig(buildConfigJSON(t, map[string]any{
		"docsUrl": "https://example.com/a/b?x=1#frag",
	})); err != nil {
		t.Fatalf("valid docsUrl rejected: %v", err)
	}
}

// 内核从同一份配置里读许可约定：audience/service_id 必须真的覆盖默认值，
// 否则第二个产品签发的许可会被当成「audience 不匹配」全部拒收。
func TestParseDesktopBuildConfigAppliesAudiencePolicy(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	jwk, err := json.Marshal(map[string]string{"kty": "RSA", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())})
	if err != nil {
		t.Fatal(err)
	}
	kid := base64.RawURLEncoding.EncodeToString(func() []byte { sum := sha256.Sum256(jwk); return sum[:] }())
	raw, err := json.Marshal(map[string]any{
		"issuer": testIssuer, "clientId": "demo-client", "build": 2,
		"publicKeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))},
		"product":    "demo-studio-desktop", "audience": "demo-studio-runtime", "serviceId": "demo-studio-desktop",
		"features": []string{"desktop.use", "studio.export"}, "maxTtlSeconds": 1800,
	})
	if err != nil {
		t.Fatal(err)
	}
	config, err := ParseDesktopBuildConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0)
	claims := map[string]any{
		"iss": testIssuer, "aud": "demo-studio-runtime", "sub": "account", "service_id": "demo-studio-desktop",
		"device_id": "00000000-0000-4000-8000-000000000001", "run_id": "00000000-0000-4000-8000-000000000002",
		// digestString 用严格 base64url，必须是 32 字节的真编码（全 A/全 B 的
		// 编码尾位非零会被判成非法摘要）。
		"cnf":        map[string]string{"jkt": base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))},
		"device_jkt": base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)),
		"features":   []string{"desktop.use", "studio.export"}, "lease_seq": 1, "policy_revision": 1,
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Unix() + 1800,
		"jti": "00000000-0000-4000-8000-000000000003",
	}
	sign := func(claims map[string]any) string {
		payload, err := json.Marshal(claims)
		if err != nil {
			t.Fatal(err)
		}
		header := `{"alg":"RS256","kid":"` + kid + `","typ":"connect-hub-license+jwt"}`
		unsigned := base64.RawURLEncoding.EncodeToString([]byte(header)) + "." + base64.RawURLEncoding.EncodeToString(payload)
		digest := sha256.Sum256([]byte(unsigned))
		signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature)
	}
	if _, err := config.Trust.Verify(sign(claims), now); err != nil {
		t.Fatalf("product licence rejected: %v", err)
	}
	// 换成 Connect Hub 的 audience 必须被拒：产品之间不能互认。
	otherAudience := map[string]any{}
	for k, v := range claims {
		otherAudience[k] = v
	}
	otherAudience["aud"] = "connect-hub-runtime"
	if _, err := config.Trust.Verify(sign(otherAudience), now); err == nil {
		t.Fatal("licence with the default audience was accepted")
	}
	// 配置里没有的 feature 也必须被拒，而不是静默当成允许。
	unknownFeature := map[string]any{}
	for k, v := range claims {
		unknownFeature[k] = v
	}
	unknownFeature["features"] = []string{"desktop.use", "relay.share"}
	if _, err := config.Trust.Verify(sign(unknownFeature), now); err == nil {
		t.Fatal("feature outside the product catalogue was accepted")
	}
}

// 客户端发出去的证明载荷里带的是「本产品」的 service_id：写死 Connect Hub 会让
// 第二个产品的挑战签名对不上，服务端一律判 desktop_challenge_invalid。
func TestOAuthClientUsesProductServiceID(t *testing.T) {
	client, err := NewOAuthClientForProduct(testIssuer, "desktop-client", "demo-studio-desktop", func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("unused")
	})
	if err != nil {
		t.Fatal(err)
	}
	if client.serviceID != "demo-studio-desktop" {
		t.Fatalf("serviceID = %q", client.serviceID)
	}
	client.SetAudience("demo-studio-runtime")
	if client.audienceOrDefault() != "demo-studio-runtime" {
		t.Fatalf("audience = %q", client.audienceOrDefault())
	}

	// 旧调用（不带产品）必须回到 Connect Hub 的约定。
	legacy, err := NewOAuthClient(testIssuer, "desktop-client", func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("unused")
	})
	if err != nil {
		t.Fatal(err)
	}
	if legacy.serviceIDOrDefault() != DefaultDesktopService || legacy.audienceOrDefault() != DefaultDesktopAudience {
		t.Fatalf("legacy defaults lost: %q %q", legacy.serviceIDOrDefault(), legacy.audienceOrDefault())
	}
}
