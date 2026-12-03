package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
)

func TestLinuxSSOCredentialsUseDetectedChromium(t *testing.T) {
	binDir := t.TempDir()
	chromium := filepath.Join(binDir, "chromium")
	if err := os.WriteFile(chromium, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	previous := chromiumBrowsers
	chromiumBrowsers = linuxChromiumBrowsers()
	t.Cleanup(func() { chromiumBrowsers = previous })
	if got := findChromium(); got != chromium {
		t.Fatalf("proxy browser = %q, want %q", got, chromium)
	}

	application := testApp(t)
	application.openNewEditor()
	application.editor.protocol = "aTrust"
	application.editor.address = "vpn.example.test"
	application.editor.authModeLabel = model.AuthModeSSO.Label()
	application.saveEditor()
	if application.editor.err != "" {
		t.Fatal(application.editor.err)
	}
	point := application.store.Config().Points[0]
	credentials, err := application.credentials(point.ID)
	if err != nil {
		t.Fatal(err)
	}
	if credentials.ExternalLogin == nil {
		t.Fatal("SSO credentials did not provide the browser login callback")
	}
}

func TestLinuxSSOBrowserReturnsAuthorizationCode(t *testing.T) {
	if os.Getenv("HUB_BROWSER_TEST") == "" || browserExecutable() == "" {
		t.Skip("需要 HUB_BROWSER_TEST=1 和 Chromium 浏览器")
	}
	var loginRequests atomic.Int32
	var callbackRequests atomic.Int32
	const callbackPath = "/passport/v1/auth/test?code=local-test-code"
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Cache-Control", "no-store")
		loginRequests.Add(1)
		http.Redirect(response, request, callbackPath, http.StatusFound)
	})
	mux.HandleFunc("/passport/v1/auth/test", func(response http.ResponseWriter, _ *http.Request) {
		callbackRequests.Add(1)
		response.WriteHeader(http.StatusOK)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	gateway, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(gateway.Port())
	if err != nil {
		t.Fatal(err)
	}
	application := testApp(t)
	point := &model.AccessPoint{ID: "sso-browser-test", Name: "Local SSO", Server: gateway.Hostname(), Port: port}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	callback, err := application.cdpLoginCallback(ctx, point, server.URL+"/login")
	if err != nil {
		t.Fatalf("browser SSO callback: %v", err)
	}
	if want := server.URL + callbackPath; callback != want {
		t.Fatalf("callback = %q, want %q", callback, want)
	}
	if got := callbackRequests.Load(); got != 0 {
		t.Fatalf("browser sent %d requests for the one-time callback", got)
	}
	if got := loginRequests.Load(); got != 1 {
		t.Fatalf("browser visited the login page %d times, want 1", got)
	}
}
