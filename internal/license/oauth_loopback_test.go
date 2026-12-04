package license

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

const testIssuer = "https://auth.example.test"

func testCallbackRequest(t *testing.T, ctx context.Context, authorizeURL, method string) (*http.Request, url.Values) {
	t.Helper()
	authorize, err := url.Parse(authorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	params := authorize.Query()
	request, err := http.NewRequestWithContext(ctx, method, params.Get("redirect_uri"), nil)
	if err != nil {
		t.Fatal(err)
	}
	request.URL.RawQuery = url.Values{
		"state": {params.Get("state")}, "iss": {testIssuer}, "code": {"authorization-code"},
	}.Encode()
	return request, params
}

func TestAuthorizeCodeLoopback(t *testing.T) {
	var params url.Values
	var address string
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	transaction, err := AuthorizeCode(ctx, testIssuer, "desktop-client", func(ctx context.Context, target string) error {
		request, query := testCallbackRequest(t, ctx, target, http.MethodGet)
		params = query
		address = request.URL.Host
		if request.URL.Hostname() != "127.0.0.1" || request.URL.Port() == "" || request.URL.Path != desktopCallbackPath {
			t.Fatalf("unexpected listener address %s", request.URL)
		}
		for _, attempt := range []struct {
			method string
			path   string
			status int
		}{
			{http.MethodGet, "/favicon.ico", http.StatusNotFound},
			{http.MethodPost, desktopCallbackPath, http.StatusMethodNotAllowed},
			{http.MethodGet, desktopCallbackPath, http.StatusOK},
			{http.MethodGet, desktopCallbackPath, http.StatusGone},
		} {
			request.Method, request.URL.Path = attempt.method, attempt.path
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return err
			}
			body, err := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if err != nil {
				return err
			}
			if response.StatusCode != attempt.status || response.Header.Get("Cache-Control") != "no-store" ||
				strings.Contains(string(body), "authorization-code") {
				t.Fatalf("%s %s got %d", attempt.method, attempt.path, response.StatusCode)
			}
			if attempt.status != http.StatusOK {
				continue
			}
			// 成功页是自带样式的 HTML，携带尝试自动关闭的脚本；页面不得回显授权码。
			if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
				t.Fatalf("callback page content type = %q", contentType)
			}
			if csp := response.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
				t.Fatalf("callback page csp = %q", csp)
			}
			page := string(body)
			if !strings.Contains(page, "授权完成") || !strings.Contains(page, "window.close()") {
				t.Fatalf("callback page is missing its result markup")
			}
		}
		return nil
	})
	if err != nil || transaction.Code != "authorization-code" {
		t.Fatalf("authorization failed: %v", err)
	}
	challenge := sha256.Sum256([]byte(transaction.PKCEVerifier))
	if params.Get("code_challenge_method") != "S256" || params.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(challenge[:]) ||
		transaction.Nonce == "" || transaction.Nonce != params.Get("nonce") || transaction.RedirectURI != params.Get("redirect_uri") ||
		params.Get("scope") != desktopOAuthScopes || params.Get("client_id") != "desktop-client" ||
		params.Get("state") == transaction.Nonce || transaction.Nonce == transaction.PKCEVerifier {
		t.Fatal("invalid authorization transaction parameters")
	}
	if conn, err := net.DialTimeout("tcp4", address, time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("callback listener still open after completion")
	}
}

func TestAuthorizeCodeRejectsInvalidCallback(t *testing.T) {
	for _, scenario := range []struct {
		name string
		edit func(*http.Request, url.Values)
		want error
	}{
		{"state", func(_ *http.Request, query url.Values) { query.Set("state", "invalid") }, ErrOAuthCallback},
		{"issuer", func(_ *http.Request, query url.Values) { query.Set("iss", "https://other.test") }, ErrOAuthCallback},
		{"host", func(request *http.Request, _ url.Values) { request.Host = "127.0.0.1" }, ErrOAuthCallback},
		{"duplicate", func(_ *http.Request, query url.Values) { query.Add("code", "second-code") }, ErrOAuthCallback},
		{"denied", func(_ *http.Request, query url.Values) {
			query.Del("code")
			query.Set("error", "access_denied")
		}, ErrOAuthDenied},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			transaction, err := AuthorizeCode(ctx, testIssuer, "desktop-client", func(ctx context.Context, target string) error {
				request, _ := testCallbackRequest(t, ctx, target, http.MethodGet)
				query := request.URL.Query()
				scenario.edit(request, query)
				request.URL.RawQuery = query.Encode()
				response, err := http.DefaultClient.Do(request)
				if err != nil {
					return err
				}
				defer response.Body.Close()
				if response.StatusCode != http.StatusBadRequest {
					t.Fatalf("got status %d", response.StatusCode)
				}
				body, err := io.ReadAll(response.Body)
				if err != nil {
					return err
				}
				// 失败页给用户一个可读的原因，不尝试自动关闭（用户可能还需要看原因）。
				if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
					t.Fatalf("failure page content type = %q", contentType)
				}
				page := string(body)
				if !strings.Contains(page, "授权没有完成") || strings.Contains(page, "window.close()") {
					t.Fatalf("failure page markup is wrong")
				}
				return nil
			})
			if !errors.Is(err, scenario.want) || transaction != (AuthorizationCode{}) {
				t.Fatalf("got %v, want %v and no transaction", err, scenario.want)
			}
		})
	}
}

func TestAuthorizeCodeCancellationAndInvalidIssuer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := AuthorizeCode(ctx, testIssuer, "desktop-client", func(context.Context, string) error {
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v after cancellation", err)
	}
	for _, issuer := range []string{"http://auth.test", "https://auth.test/path", "https://auth.test?", "https://user@auth.test"} {
		_, err := AuthorizeCode(context.Background(), issuer, "desktop-client", func(context.Context, string) error {
			t.Fatal("opened a browser for an invalid issuer")
			return nil
		})
		if err == nil {
			t.Fatalf("accepted invalid issuer %q", issuer)
		}
	}
}

func TestAuthorizeCodeCancellationClosesListenerWhileBrowserLaunchIsBlocked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer http.DefaultClient.CloseIdleConnections()
	launchStarted := make(chan string, 1)
	finishLaunch := make(chan struct{})
	defer close(finishLaunch)
	finished := make(chan error, 1)
	go func() {
		_, err := AuthorizeCode(ctx, testIssuer, "desktop-client", func(_ context.Context, target string) error {
			launchStarted <- target
			<-finishLaunch
			return nil
		})
		finished <- err
	}()

	var address string
	select {
	case target := <-launchStarted:
		request, _ := testCallbackRequest(t, ctx, target, http.MethodGet)
		address = request.URL.Host
	case <-time.After(3 * time.Second):
		t.Fatal("browser launch never started")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v after cancellation", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("authorization waited for the blocked browser launch")
	}
	if conn, err := net.DialTimeout("tcp4", address, time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("callback listener still open after cancellation")
	}
}
