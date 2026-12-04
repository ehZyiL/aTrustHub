package license

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

const (
	desktopCallbackPath = "/desktop/oauth/callback"
	desktopOAuthScopes  = "openid profile email offline_access"
	desktopOAuthTimeout = 5 * time.Minute
)

var (
	ErrOAuthCallback = errors.New("invalid desktop authorization callback")
	ErrOAuthDenied   = errors.New("desktop authorization denied")
)

type AuthorizationCode struct {
	Code         string
	RedirectURI  string
	PKCEVerifier string
	Nonce        string
}

func oauthIssuer(issuer, clientID string) (*url.URL, error) {
	issuerURL, err := url.Parse(issuer)
	if err != nil || issuerURL.Scheme != "https" || issuerURL.Hostname() == "" ||
		issuerURL.User != nil || issuerURL.Path != "" || issuerURL.RawPath != "" ||
		issuerURL.String() != issuer || strings.ContainsAny(issuer, "?#") ||
		strings.TrimSpace(clientID) == "" {
		return nil, errors.New("invalid desktop OAuth configuration")
	}
	return issuerURL, nil
}

func AuthorizeCode(ctx context.Context, issuer, clientID string, openBrowser func(context.Context, string) error) (AuthorizationCode, error) {
	issuerURL, err := oauthIssuer(issuer, clientID)
	if err != nil {
		return AuthorizationCode{}, err
	}
	if openBrowser == nil {
		return AuthorizationCode{}, errors.New("invalid desktop OAuth configuration")
	}
	ctx, cancel := context.WithTimeout(ctx, desktopOAuthTimeout)
	defer cancel()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return AuthorizationCode{}, err
	}
	defer listener.Close()

	callbackHost := listener.Addr().String()
	transaction := AuthorizationCode{
		RedirectURI:  "http://" + callbackHost + desktopCallbackPath,
		PKCEVerifier: oauthRandomValue(),
		Nonce:        oauthRandomValue(),
	}
	state := oauthRandomValue()
	challenge := sha256.Sum256([]byte(transaction.PKCEVerifier))
	params := url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {transaction.RedirectURI},
		"scope":                 {desktopOAuthScopes},
		"state":                 {state},
		"nonce":                 {transaction.Nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	authorizeURL := issuerURL.ResolveReference(&url.URL{Path: "/oauth2/authorize", RawQuery: params.Encode()})

	type callbackResult struct {
		code string
		err  error
	}
	var consumed atomic.Bool
	callback := make(chan callbackResult, 1)
	server := &http.Server{
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      3 * time.Second,
		MaxHeaderBytes:    16 << 10,
		Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("Cache-Control", "no-store")
			writer.Header().Set("Referrer-Policy", "no-referrer")
			if request.URL.Path != desktopCallbackPath || request.URL.RawPath != "" || request.URL.IsAbs() {
				http.NotFound(writer, request)
				return
			}
			if request.Method != http.MethodGet {
				writer.Header().Set("Allow", http.MethodGet)
				http.Error(writer, "Method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if ctx.Err() != nil || !consumed.CompareAndSwap(false, true) {
				http.Error(writer, "Authorization already ended", http.StatusGone)
				return
			}
			code, err := validateOAuthCallback(request, callbackHost, state, issuer)
			if err != nil {
				http.Error(writer, "Authorization failed. Return to Connect Hub.", http.StatusBadRequest)
			} else {
				writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = writer.Write([]byte("Authorization complete. Return to Connect Hub."))
			}
			callback <- callbackResult{code: code, err: err}
		}),
	}
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- server.Serve(listener) }()
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), time.Second)
		defer shutdownCancel()
		if server.Shutdown(shutdownCtx) != nil {
			_ = server.Close()
		}
	}()
	if err := ctx.Err(); err != nil {
		return AuthorizationCode{}, err
	}
	launchResult := make(chan error, 1)
	go func() {
		if err := ctx.Err(); err != nil {
			launchResult <- err
			return
		}
		launchResult <- openBrowser(ctx, authorizeURL.String())
	}()
	select {
	case err := <-launchResult:
		if err != nil {
			return AuthorizationCode{}, err
		}
	case err := <-serverErrors:
		return AuthorizationCode{}, err
	case <-ctx.Done():
		return AuthorizationCode{}, ctx.Err()
	}

	select {
	case result := <-callback:
		if err := ctx.Err(); err != nil {
			return AuthorizationCode{}, err
		}
		if result.err != nil {
			return AuthorizationCode{}, result.err
		}
		transaction.Code = result.code
		return transaction, nil
	case err := <-serverErrors:
		return AuthorizationCode{}, err
	case <-ctx.Done():
		return AuthorizationCode{}, ctx.Err()
	}
}

func oauthRandomValue() string {
	var random [32]byte
	_, _ = rand.Read(random[:])
	return base64.RawURLEncoding.EncodeToString(random[:])
}

func validateOAuthCallback(request *http.Request, host, state, issuer string) (string, error) {
	if request.Host != host {
		return "", ErrOAuthCallback
	}
	query, err := url.ParseQuery(request.URL.RawQuery)
	if err != nil || len(query["state"]) != 1 || len(query["iss"]) != 1 ||
		subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 || query.Get("iss") != issuer {
		return "", ErrOAuthCallback
	}
	if len(query["error"]) == 1 && query.Get("error") != "" && !query.Has("code") {
		return "", ErrOAuthDenied
	}
	if len(query["code"]) != 1 || query.Get("code") == "" || query.Has("error") {
		return "", ErrOAuthCallback
	}
	return query.Get("code"), nil
}
