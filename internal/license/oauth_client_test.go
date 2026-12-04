package license

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func signTestIdentity(t *testing.T, key *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	encode := func(value map[string]any) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(data)
	}
	message := encode(header) + "." + encode(claims)
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func oauthTestClient(t *testing.T, handler http.Handler) *OAuthClient {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	port := server.Listener.Addr().String()
	client, err := NewOAuthClient(testIssuer, "desktop-client", func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "auth.example.test:443" {
			t.Errorf("unexpected OAuth address %s", address)
			return nil, net.ErrClosed
		}
		return (&net.Dialer{}).DialContext(ctx, network, port)
	})
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	client.http.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com"}
	return client
}

func TestOAuthExchangeVerifiesIDToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	identityKey := identityJWK{
		KeyID: "current", KeyType: "RSA", Use: "sig", Algorithm: "RS256",
		Modulus:  base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		Exponent: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}
	trans := AuthorizationCode{
		Code: "authorization-code", Nonce: "desktop-nonce", PKCEVerifier: "verifier",
		RedirectURI: "http://127.0.0.1:49152/desktop/oauth/callback",
	}
	now := time.Now().Unix()
	for _, scenario := range []struct {
		name         string
		edit         func(header, claims map[string]any)
		keys         []identityJWK
		badSignature bool
		wantError    error
	}{
		{name: "valid"},
		{name: "issuer", edit: func(_, claims map[string]any) { claims["iss"] = "https://wrong.test" }, wantError: ErrOAuthIdentity},
		{name: "audience", edit: func(_, claims map[string]any) { claims["aud"] = "other" }, wantError: ErrOAuthIdentity},
		{name: "authorized party", edit: func(_, claims map[string]any) { claims["azp"] = "other" }, wantError: ErrOAuthIdentity},
		{name: "nonce", edit: func(_, claims map[string]any) { claims["nonce"] = "wrong" }, wantError: ErrOAuthIdentity},
		{name: "expired", edit: func(_, claims map[string]any) { claims["exp"] = now - 1 }, wantError: ErrOAuthIdentity},
		{name: "hs256", edit: func(header, _ map[string]any) { header["alg"] = "HS256" }, wantError: ErrOAuthIdentity},
		{name: "unknown kid", edit: func(header, _ map[string]any) { header["kid"] = "unknown" }, wantError: ErrOAuthIdentity},
		{name: "external JWKS", edit: func(header, _ map[string]any) { header["jku"] = "https://other.test/jwks" }, wantError: ErrOAuthIdentity},
		{name: "duplicate keys", keys: []identityJWK{identityKey, identityKey}, wantError: ErrOAuthIdentity},
		{name: "invalid signature", badSignature: true, wantError: ErrOAuthIdentity},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			header := map[string]any{"alg": "RS256", "typ": "JWT", "kid": "current"}
			claims := map[string]any{
				"iss": testIssuer, "aud": "desktop-client", "azp": "desktop-client", "sub": "account",
				"nonce": trans.Nonce, "iat": now - 10, "exp": now + 60,
			}
			if scenario.edit != nil {
				scenario.edit(header, claims)
			}
			identity := signTestIdentity(t, key, header, claims)
			if scenario.badSignature {
				identity = identity[:strings.LastIndexByte(identity, '.')+1] + "AA"
			}
			keys := scenario.keys
			if keys == nil {
				keys = []identityJWK{identityKey}
			}
			client := oauthTestClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch request.URL.Path {
				case "/oauth2/token":
					if err := request.ParseForm(); err != nil || request.Method != http.MethodPost ||
						request.Form.Get("code") != trans.Code || request.Form.Get("code_verifier") != trans.PKCEVerifier ||
						request.Form.Get("client_id") != "desktop-client" || request.Form.Get("redirect_uri") != trans.RedirectURI ||
						request.Form.Get("grant_type") != "authorization_code" || request.Form.Has("client_secret") {
						t.Error("unexpected code exchange request")
						writer.WriteHeader(http.StatusBadRequest)
						return
					}
					_ = json.NewEncoder(writer).Encode(map[string]string{
						"id_token": identity, "access_token": "access", "refresh_token": "refresh", "token_type": "Bearer",
					})
				case "/.well-known/jwks.json":
					_ = json.NewEncoder(writer).Encode(map[string]any{"keys": keys})
				default:
					http.NotFound(writer, request)
				}
			}))
			credentials, err := client.exchange(context.Background(), trans)
			if !errors.Is(err, scenario.wantError) {
				t.Fatalf("exchange error = %v, want %v", err, scenario.wantError)
			}
			want := OAuthCredentials{}
			if scenario.wantError == nil {
				want = OAuthCredentials{Subject: "account", AccessToken: "access", RefreshToken: "refresh"}
			}
			if credentials != want {
				t.Fatal("unexpected credentials after exchange")
			}
		})
	}
}

func TestOAuthExchangeRejectsRedirectAndOversizedResponse(t *testing.T) {
	var leaked atomic.Bool
	for _, response := range []string{"redirect", "oversized"} {
		t.Run(response, func(t *testing.T) {
			client := oauthTestClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path != "/oauth2/token" {
					leaked.Store(true)
					return
				}
				if response == "redirect" {
					http.Redirect(writer, request, "/redirect", http.StatusTemporaryRedirect)
					return
				}
				_, _ = io.WriteString(writer, strings.Repeat(" ", oauthBodyLimit+1)+"{}")
			}))
			err := client.readJSON(context.Background(), http.MethodPost, "/oauth2/token", url.Values{"code": {"secret"}}, new(any))
			if !errors.Is(err, ErrOAuthExchange) || leaked.Load() {
				t.Fatalf("unexpected result for %s: %v", response, err)
			}
		})
	}
}

func TestOAuthLoginUsesBrowserTransaction(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var transactionMu sync.Mutex
	var transactionParams url.Values
	client := oauthTestClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/oauth2/token":
			transactionMu.Lock()
			params := transactionParams
			transactionMu.Unlock()
			if err := request.ParseForm(); err != nil {
				t.Error(err)
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			challenge := sha256.Sum256([]byte(request.Form.Get("code_verifier")))
			if request.Form.Get("redirect_uri") != params.Get("redirect_uri") ||
				request.Form.Get("code") != "authorization-code" ||
				base64.RawURLEncoding.EncodeToString(challenge[:]) != params.Get("code_challenge") {
				t.Error("exchange did not use its browser transaction")
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			now := time.Now().Unix()
			identity := signTestIdentity(t, key, map[string]any{"alg": "RS256", "typ": "JWT", "kid": "current"}, map[string]any{
				"iss": testIssuer, "aud": "desktop-client", "sub": "account", "nonce": params.Get("nonce"),
				"iat": now, "exp": now + 60,
			})
			_ = json.NewEncoder(writer).Encode(map[string]string{
				"id_token": identity, "access_token": "access", "refresh_token": "refresh", "token_type": "Bearer",
			})
		case "/.well-known/jwks.json":
			_ = json.NewEncoder(writer).Encode(map[string]any{"keys": []identityJWK{{
				KeyID: "current", KeyType: "RSA", Use: "sig", Algorithm: "RS256",
				Modulus:  base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				Exponent: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}}})
		default:
			http.NotFound(writer, request)
		}
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	credentials, err := client.Login(ctx, func(ctx context.Context, target string) error {
		request, params := testCallbackRequest(t, ctx, target, http.MethodGet)
		transactionMu.Lock()
		transactionParams = params
		transactionMu.Unlock()
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("callback returned %d", response.StatusCode)
		}
		return nil
	})
	if err != nil || credentials != (OAuthCredentials{Subject: "account", AccessToken: "access", RefreshToken: "refresh"}) {
		t.Fatalf("desktop login failed: %v", err)
	}
}

// 超时必须是可定位的：只说 context deadline exceeded，日志里看不出是哪个请求。
func TestRequestTimeoutErrorNamesTheRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-ctx.Done()
	err := requestTimeoutError(ctx, http.MethodPost, "/api/desktop/devices")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lost the deadline sentinel: %v", err)
	}
	for _, want := range []string{"POST", "/api/desktop/devices", "超时"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("timeout message %q missing %q", err, want)
		}
	}
	if requestTimeoutError(context.Background(), "GET", "/x") != nil {
		t.Fatal("live context must not produce a timeout error")
	}
	cancelled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := requestTimeoutError(cancelled, "GET", "/x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation should stay cancellation: %v", err)
	}
}

// 跨区链路下两次往返共用 5 秒会误判成不可达：预算必须留出余量。
func TestFlowBudgetExceedsSingleRequestBudget(t *testing.T) {
	if oauthFlowBudget <= oauthHTTPBudget {
		t.Fatalf("flow budget %s must exceed request budget %s", oauthFlowBudget, oauthHTTPBudget)
	}
	if oauthHTTPBudget < 10*time.Second {
		t.Fatalf("single-request budget %s is too tight for cross-region links", oauthHTTPBudget)
	}
}

// 复用连接是延迟的主要来源：跨区每次 TLS 握手 0.5-1 秒，流程内要两次往返。
// 但也不能永久保活——隧道切换网络后旧连接会僵死，所以必须有短空闲超时。
func TestOAuthTransportReusesConnectionsBriefly(t *testing.T) {
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	client, err := NewOAuthClient("https://auth.example.test", "desktop-client", dial)
	if err != nil {
		t.Fatal(err)
	}
	transport, ok := client.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport %T", client.http.Transport)
	}
	if transport.DisableKeepAlives {
		t.Fatal("keep-alives disabled: every request pays a fresh TLS handshake")
	}
	if transport.IdleConnTimeout <= 0 || transport.IdleConnTimeout > 30*time.Second {
		t.Fatalf("idle timeout %s must be short enough to drop stale tunnel connections", transport.IdleConnTimeout)
	}
	if transport.MaxIdleConnsPerHost < 1 {
		t.Fatal("no idle connection per host: the challenge → lease pair cannot reuse a connection")
	}
}
