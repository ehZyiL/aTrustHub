package license

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/store"
)

func TestDesktopIdentityKeepsRefreshTokenWhenDialFails(t *testing.T) {
	keychain := store.NewMemorySecrets()
	client, err := NewOAuthClient(testIssuer, "desktop-client", func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("offline")
	})
	if err != nil {
		t.Fatal(err)
	}
	identity, err := OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	previous := OAuthCredentials{Subject: "account", RefreshToken: "refresh"}
	if err := identity.Remember(OAuthCredentials{Subject: previous.Subject, RefreshToken: previous.RefreshToken, AccessToken: "access"}); err != nil {
		t.Fatal(err)
	}
	identity, err = OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := identity.Refresh(context.Background(), previous); !errors.Is(err, ErrOAuthNotSent) {
		t.Fatalf("refresh during dial failure: %v", err)
	}
	reopened, err := OpenDesktopIdentity(client, keychain)
	if err != nil || reopened.Current() != previous {
		t.Fatalf("offline refresh lost the stored credentials: %v", err)
	}
}

func TestDesktopIdentityStoresOnlyRefreshAndStableAccountDeviceKey(t *testing.T) {
	keychain := store.NewMemorySecrets()
	client := &OAuthClient{issuer: testIssuer, clientID: "desktop-client"}
	profile, err := OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	first := OAuthCredentials{Subject: "first", AccessToken: "access-first", RefreshToken: "refresh-first"}
	if err := profile.Remember(first); err != nil {
		t.Fatal(err)
	}
	key, err := profile.DeviceKey(first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := keychain.Get(profile.prefix)
	if err != nil || strings.Contains(serialized, first.AccessToken) {
		t.Fatal("access token was persisted")
	}
	reopened, err := OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Current(); got != (OAuthCredentials{Subject: first.Subject, RefreshToken: first.RefreshToken}) {
		t.Fatal("wrong restored credentials")
	}
	same, err := reopened.DeviceKey(first.Subject)
	if err != nil || !same.Equal(key) {
		t.Fatal("device key changed after restart")
	}
	second := OAuthCredentials{Subject: "second", AccessToken: "access-second", RefreshToken: "refresh-second"}
	if err := reopened.Remember(second); err != nil {
		t.Fatal(err)
	}
	other, err := reopened.DeviceKey(second.Subject)
	if err != nil || other.Equal(key) {
		t.Fatal("accounts shared a device key")
	}
	if _, err := reopened.DeviceKey(first.Subject); !errors.Is(err, ErrOAuthIdentity) {
		t.Fatalf("wrong-account device key lookup returned %v", err)
	}
	if err := reopened.Forget(); err != nil {
		t.Fatal(err)
	}
	if _, err := keychain.Get(profile.prefix); !errors.Is(err, store.ErrSecretNotFound) {
		t.Fatalf("logout did not delete persisted credentials: %v", err)
	}
}

type lockedIdentityKeychain struct {
	store.SecretStore
	locked bool
}

func (keychain *lockedIdentityKeychain) Set(key, value string) error {
	if keychain.locked {
		return errors.New("keychain locked")
	}
	return keychain.SecretStore.Set(key, value)
}

func TestDesktopIdentityRetriesPendingCredentialPersistence(t *testing.T) {
	keychain := &lockedIdentityKeychain{SecretStore: store.NewMemorySecrets(), locked: true}
	client := &OAuthClient{issuer: testIssuer, clientID: "desktop-client"}
	identity, err := OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	credentials := OAuthCredentials{Subject: "tester", AccessToken: "access-token", RefreshToken: "refresh-token"}
	if err := identity.Remember(credentials); !errors.Is(err, store.ErrSecretNotPersisted) || !identity.PersistencePending() {
		t.Fatalf("save failure was not reported: %v", err)
	}
	if err := identity.RetryPersistence(); !errors.Is(err, store.ErrSecretNotPersisted) || !identity.PersistencePending() {
		t.Fatalf("retry while locked was not reported: %v", err)
	}
	keychain.locked = false
	if err := identity.RetryPersistence(); err != nil || identity.PersistencePending() {
		t.Fatalf("retry after unlock failed: %v", err)
	}
	restored, err := OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	if got := restored.Current(); got.Subject != credentials.Subject || got.RefreshToken != credentials.RefreshToken || got.AccessToken != "" {
		t.Fatal("reopened credentials did not match the refresh-only record")
	}
	keychain.locked = true
	if err := identity.Remember(credentials); !errors.Is(err, store.ErrSecretNotPersisted) {
		t.Fatalf("save while locked: %v", err)
	}
	if err := identity.Forget(); err != nil {
		t.Fatal(err)
	}
	keychain.locked = false
	if err := identity.RetryPersistence(); err != nil || identity.PersistencePending() {
		t.Fatalf("retry after logout: %v", err)
	}
	if _, err := keychain.Get(identity.prefix); !errors.Is(err, store.ErrSecretNotFound) {
		t.Fatal("logout left credentials queued for persistence")
	}
}

func TestDesktopIdentitySerializesRefreshAndDiscardsUncertainToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	identityKey := identityJWK{
		KeyID: "current", KeyType: "RSA", Use: "sig", Algorithm: "RS256",
		Modulus:  base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		Exponent: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}
	var calls atomic.Int32
	first := OAuthCredentials{Subject: "account", AccessToken: "access", RefreshToken: "original"}
	keychain := store.NewMemorySecrets()
	client := oauthTestClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/oauth2/token":
			if request.ParseForm() != nil || request.Form.Get("grant_type") != "refresh_token" || request.Form.Get("client_id") != "desktop-client" {
				t.Error("incorrect OAuth refresh request")
			}
			if calls.Add(1) > 1 {
				_, _ = io.WriteString(writer, `{"partial":`)
				return
			}
			if request.Form.Get("refresh_token") != "original" {
				t.Error("incorrect refresh credential")
			}
			now := time.Now().Unix()
			jwt := signTestIdentity(t, key, map[string]any{"alg": "RS256", "typ": "JWT", "kid": "current"},
				map[string]any{"iss": testIssuer, "aud": "desktop-client", "sub": first.Subject, "iat": now, "exp": now + 30})
			_ = json.NewEncoder(writer).Encode(oauthTokenResponse{"Bearer", "renewed-access", "rotated", jwt})
		case "/.well-known/jwks.json":
			_ = json.NewEncoder(writer).Encode(map[string]any{"keys": []identityJWK{identityKey}})
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	profile, err := OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.Remember(first); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			refreshed, err := profile.Refresh(context.Background(), first)
			if err == nil && (refreshed.Subject != first.Subject || refreshed.RefreshToken != "rotated" || refreshed.AccessToken != "renewed-access") {
				err = errors.New("wrong rotated credentials")
			}
			results <- err
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("refresh was submitted multiple times")
	}
	current := profile.Current()
	if _, err := profile.Refresh(context.Background(), current); !errors.Is(err, ErrOAuthRefresh) {
		t.Fatalf("unexpected error after an ambiguous refresh: %v", err)
	}
	if _, err := profile.Refresh(context.Background(), current); !errors.Is(err, ErrOAuthRefresh) || calls.Load() != 2 {
		t.Fatal("an uncertain refresh token was used again")
	}
	if _, err := keychain.Get(profile.prefix); !errors.Is(err, store.ErrSecretNotFound) {
		t.Fatalf("uncertain refresh token remained persisted: %v", err)
	}
}
