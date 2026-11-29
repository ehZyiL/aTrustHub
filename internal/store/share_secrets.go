package store

import (
	"errors"
	"strings"

	"github.com/ehzyil/connect-hub/internal/model"
)

// ErrSecretScope means a secret backend was asked for a key outside the scope it
// was opened for. It is a programming error, never a transient failure.
var ErrSecretScope = errors.New("secret outside its allowed scope")

// ShareSecretKey reports whether key belongs to a LAN share's long-lived
// identity. Only the certificate private key and the v1 bearer token qualify;
// gateway passwords, TOTP seeds and session records never do.
func ShareSecretKey(key string) bool {
	const prefix = "lan-share:"
	if !strings.HasPrefix(key, prefix) {
		return false
	}
	rest := key[len(prefix):]
	id, kind, ok := strings.Cut(rest, ":")
	if !ok || !model.ValidShareID(id) {
		return false
	}
	return kind == "identity" || kind == "token"
}

// ShareSecrets restricts a backend to LAN-share keys. Android persists share
// identities in a private file and must never let that path accept gateway
// credentials; a refused key is reported instead of silently stored.
type ShareSecrets struct {
	Backend SecretStore
}

func (s ShareSecrets) Get(key string) (string, error) {
	if !ShareSecretKey(key) {
		return "", ErrSecretScope
	}
	return s.Backend.Get(key)
}

func (s ShareSecrets) Set(key, value string) error {
	if !ShareSecretKey(key) {
		return ErrSecretScope
	}
	return s.Backend.Set(key, value)
}

func (s ShareSecrets) Delete(key string) error {
	if !ShareSecretKey(key) {
		return ErrSecretScope
	}
	return s.Backend.Delete(key)
}

// RoutedSecrets sends share keys to Share and everything else to Other. The
// existing credential policy of the other scope is unchanged: Android keeps
// gateway secrets in the host's memory/Keystore path.
type RoutedSecrets struct {
	Share SecretStore
	Other SecretStore
}

func (r RoutedSecrets) backend(key string) SecretStore {
	if ShareSecretKey(key) {
		return r.Share
	}
	return r.Other
}

func (r RoutedSecrets) Get(key string) (string, error) { return r.backend(key).Get(key) }

func (r RoutedSecrets) Set(key, value string) error {
	if r.backend(key) == nil {
		return ErrSecretScope
	}
	return r.backend(key).Set(key, value)
}

func (r RoutedSecrets) Delete(key string) error {
	if r.backend(key) == nil {
		return ErrSecretScope
	}
	return r.backend(key).Delete(key)
}
