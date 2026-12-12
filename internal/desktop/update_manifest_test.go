package desktop

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/license"
)

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// signManifest 用真实算法产出一份 compact JWS：头、载荷、签名都按
// RFC 7515 拼装，验签 caminho 必须走 crypto/rsa，不能在测试里打桩。
func signManifest(t *testing.T, key *rsa.PrivateKey, header, payload map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	signing := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(payloadJSON)
	digest := sha256.Sum256([]byte(signing))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func manifestHeader() map[string]any {
	return map[string]any{"alg": "RS256", "kid": "test-key", "typ": updateManifestType}
}

func TestVerifyManifestToken(t *testing.T) {
	key := testKey(t)
	token := signManifest(t, key, manifestHeader(), map[string]any{"version": "0.4.0"})

	payload, err := verifyManifestToken(token, []*rsa.PublicKey{&key.PublicKey})
	if err != nil {
		t.Fatalf("签名清单被拒：%v", err)
	}
	if !strings.Contains(string(payload), `"version":"0.4.0"`) {
		t.Fatalf("载荷不对：%s", payload)
	}

	// 换一把公钥就不该通过：这正是「客户端内置公钥」的意义。
	other := testKey(t)
	if _, err := verifyManifestToken(token, []*rsa.PublicKey{&other.PublicKey}); err == nil {
		t.Fatal("陌生公钥验签应当失败")
	}

	parts := strings.Split(token, ".")
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"version":"9.9.9"}`)) + "." + parts[2]
	if _, err := verifyManifestToken(tampered, []*rsa.PublicKey{&key.PublicKey}); err == nil {
		t.Fatal("被改过的载荷应当验签失败")
	}

	for _, header := range []map[string]any{
		{"alg": "HS256", "typ": updateManifestType},
		{"alg": "none", "typ": updateManifestType},
		{"alg": "RS256", "typ": "JWT"},
	} {
		bad := signManifest(t, key, header, map[string]any{"version": "0.4.0"})
		if _, err := verifyManifestToken(bad, []*rsa.PublicKey{&key.PublicKey}); err == nil {
			t.Fatalf("头 %v 应当被拒绝", header)
		}
	}

	if _, err := verifyManifestToken("not-a-jws", []*rsa.PublicKey{&key.PublicKey}); err == nil {
		t.Fatal("非法格式应当被拒绝")
	}
}

func TestValidArtifactName(t *testing.T) {
	yes := []string{"connect-hub-setup-windows-amd64.exe", "Connect.Hub-0.3.0.tar.gz", "app+beta.dmg"}
	no := []string{"", "../etc/passwd", "a/b.exe", `a"b.exe`, "a b.exe", ".hidden", "-dash", strings.Repeat("a", 200)}
	for _, name := range yes {
		if !validArtifactName(name) {
			t.Errorf("%q 应当合法", name)
		}
	}
	for _, name := range no {
		if validArtifactName(name) {
			t.Errorf("%q 应当被拒绝", name)
		}
	}
}

// 用仓库里真正会拿去打包的配置拼一次请求地址。这条链路曾把 product 拼成空串，
// 而服务端对空 product 直接返回 400，正式包根本查不到更新。
func TestRepositoryLicenseConfigBuildsUsableManifestURL(t *testing.T) {
	raw, err := os.ReadFile("../../packaging/desktop-license/hub-license.json")
	if err != nil {
		t.Fatal(err)
	}
	config, err := license.ParseDesktopBuildConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	source := manifestSource{
		Endpoint: config.UpdateEndpoint,
		Product:  config.Product,
		Platform: "windows",
		Arch:     "amd64",
		Channel:  config.UpdateChannel,
		Keys:     config.UpdateKeys,
	}
	parsed, err := url.Parse(manifestURL(source))
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Query().Get("product"); got != "connect-hub-desktop" {
		t.Fatalf("product 参数是 %q，服务端会直接 400", got)
	}
	if got := parsed.Query().Get("platform"); got != "windows" {
		t.Fatalf("platform 参数是 %q", got)
	}
	if got := parsed.Query().Get("channel"); got != "stable" {
		t.Fatalf("channel 参数是 %q", got)
	}
}

func TestFetchManifestReportsMissingReleaseSeparately(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":"release_not_found"}`))
	}))
	defer server.Close()

	source := manifestSource{
		Endpoint: server.URL + "/api/public/desktop-updates",
		Product:  "connect-hub-desktop",
		Platform: "windows",
		Arch:     "amd64",
		Channel:  "stable",
		Keys:     []*rsa.PublicKey{&testKey(t).PublicKey},
	}
	_, err := fetchManifest(context.Background(), &http.Client{Timeout: 5 * time.Second}, source)
	// 「渠道没有包」与「网络挂了」必须可区分：前者要清掉旧升级按钮。
	if !errors.Is(err, errReleaseNotFound) {
		t.Fatalf("404 应当映射成 errReleaseNotFound，得到 %v", err)
	}
}

// 产品没登记是配置错误，不能和「暂时没包」混在一起：混了之后构建配置写错
// 只会表现为「永远没有新版本」，没人能查出来。
func TestFetchManifestDistinguishesUnregisteredProduct(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":"desktop_product_not_found"}`))
	}))
	defer server.Close()

	source := manifestSource{
		Endpoint: server.URL + "/api/public/desktop-updates",
		Product:  "typo-product",
		Platform: "windows",
		Arch:     "amd64",
		Channel:  "stable",
		Keys:     []*rsa.PublicKey{&testKey(t).PublicKey},
	}
	_, err := fetchManifest(context.Background(), &http.Client{Timeout: 5 * time.Second}, source)
	if !errors.Is(err, errUpdateConfig) {
		t.Fatalf("未登记产品应当映射成 errUpdateConfig，得到 %v", err)
	}
}

func TestFetchManifestRejectsWrongScope(t *testing.T) {
	key := testKey(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := map[string]any{
			"iss": "http://" + r.Host, "product": "connect-hub-desktop",
			"channel": "stable", "platform": "linux", "arch": "amd64",
			"version": "0.4.0", "size": 10, "sha256": strings.Repeat("a", 64),
			"fileName": "connect-hub-linux-amd64.tar.gz", "format": "tar.gz",
			"url": "http://" + r.Host + "/api/public/desktop-updates/download",
		}
		_, _ = w.Write([]byte(`{"manifest":"` + signManifest(t, key, manifestHeader(), payload) + `"}`))
	}))
	defer server.Close()

	source := manifestSource{
		Endpoint: server.URL + "/api/public/desktop-updates",
		Product:  "connect-hub-desktop",
		Platform: "windows", // 服务端给的是 linux：说明清单被错配
		Arch:     "amd64",
		Channel:  "stable",
		Keys:     []*rsa.PublicKey{&key.PublicKey},
	}
	client := &http.Client{Timeout: 5 * time.Second}
	if _, err := fetchManifest(context.Background(), client, source); err == nil {
		t.Fatal("平台不一致的清单必须被拒")
	}
}

func TestFetchManifestAcceptsSignedRelease(t *testing.T) {
	key := testKey(t)
	var serverURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/public/desktop-updates" {
			http.NotFound(w, r)
			return
		}
		// 签名里的下载地址必须与签发域名一致，客户端才会采信。
		if got := r.URL.Query().Get("platform"); got != "windows" {
			t.Errorf("platform 查询参数 = %q", got)
		}
		payload := map[string]any{
			"iss": serverURL, "product": "connect-hub-desktop",
			"channel": "stable", "platform": "windows", "arch": "amd64",
			"version": "0.4.0", "size": 4096, "sha256": strings.Repeat("b", 64),
			"fileName": "connect-hub-setup-windows-amd64.exe", "format": "exe",
			"notes": "第一行\n第二行", "minBuild": 3, "forceUpdate": true,
			"url": serverURL + "/api/public/desktop-updates/download?version=0.4.0",
		}
		_, _ = w.Write([]byte(`{"manifest":"` + signManifest(t, key, manifestHeader(), payload) + `"}`))
	}))
	defer server.Close()
	serverURL = server.URL

	source := manifestSource{
		Endpoint: server.URL + "/api/public/desktop-updates",
		Product:  "connect-hub-desktop",
		Platform: "windows",
		Arch:     "amd64",
		Channel:  "stable",
		Keys:     []*rsa.PublicKey{&key.PublicKey},
		Build:    1,
	}
	info, err := fetchManifest(context.Background(), &http.Client{Timeout: 5 * time.Second}, source)
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "0.4.0" || !info.Signed || info.SHA256 != strings.Repeat("b", 64) {
		t.Fatalf("%+v", info)
	}
	if info.Size != 4096 || info.FileName != "connect-hub-setup-windows-amd64.exe" || info.Format != "exe" {
		t.Fatalf("%+v", info)
	}
	if info.Notes != "第一行" {
		t.Fatalf("notes 只应保留第一行，得到 %q", info.Notes)
	}
	// 构建号 1 低于清单要求的 3：这份客户端必须先升级才能继续用。
	if !info.Outdated || !info.ForceUpdate {
		t.Fatalf("%+v", info)
	}
}

func TestManifestValidatePinsHostAndPlatform(t *testing.T) {
	source := manifestSource{
		Endpoint: "https://cf-auth.example.com/api/public/desktop-updates",
		Product:  "connect-hub-desktop", Platform: "windows", Arch: "amd64", Channel: "stable",
	}
	valid := updateManifest{
		Issuer: "https://cf-auth.example.com", Product: "connect-hub-desktop",
		Platform: "windows", Arch: "amd64", Channel: "stable",
		Version: "0.4.0", Size: 10, SHA256: strings.Repeat("a", 64),
		FileName: "setup.exe", Format: "exe",
		URL: "https://cf-auth.example.com/api/public/desktop-updates/download?x=1",
	}
	if err := valid.validate(source); err != nil {
		t.Fatalf("合法清单被拒：%v", err)
	}

	mutations := map[string]func(*updateManifest){
		"外部域名":       func(m *updateManifest) { m.URL = "https://cdn.evil.example/download" },
		"http 下载":    func(m *updateManifest) { m.URL = "http://cf-auth.example.com/api/public/desktop-updates/download" },
		"别的平台":       func(m *updateManifest) { m.Platform = "linux" },
		"别的产品":       func(m *updateManifest) { m.Product = "other-desktop" },
		"摘要不是十六进制":   func(m *updateManifest) { m.SHA256 = strings.Repeat("z", 64) },
		"大小为零":       func(m *updateManifest) { m.Size = 0 },
		"文件名带分隔符":    func(m *updateManifest) { m.FileName = "../setup.exe" },
		"issuer 不一致": func(m *updateManifest) { m.Issuer = "https://other.example.com" },
	}
	for name, mutate := range mutations {
		bad := valid
		mutate(&bad)
		if err := bad.validate(source); err == nil {
			t.Errorf("%s 应当被拒绝", name)
		}
	}
}
