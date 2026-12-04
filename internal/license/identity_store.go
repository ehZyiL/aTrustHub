package license

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"

	"github.com/ehzyil/connect-hub/internal/store"
)

var ErrDesktopIdentityStore = errors.New("desktop credential storage is unavailable")

type DesktopIdentity struct {
	mu          sync.Mutex
	client      *OAuthClient
	backend     store.SecretStore
	prefix      string
	credentials OAuthCredentials
	pendingSave bool
}

type desktopIdentityRecord struct {
	Subject      string `json:"subject"`
	RefreshToken string `json:"refreshToken"`
}

func OpenDesktopIdentity(client *OAuthClient, keychain store.SecretStore) (*DesktopIdentity, error) {
	if client == nil {
		return nil, ErrDesktopIdentityStore
	}
	if keychain == nil {
		keychain = store.NewMemorySecrets()
	}
	digest := sha256.Sum256([]byte(client.issuer + "\x00" + client.clientID))
	identity := &DesktopIdentity{client: client, backend: keychain, prefix: "desktop-license/" + hex.EncodeToString(digest[:])}
	encoded, err := keychain.Get(identity.prefix)
	if errors.Is(err, store.ErrSecretNotFound) {
		return identity, nil
	}
	var record desktopIdentityRecord
	if err != nil || len(encoded) > oauthBodyLimit || json.Unmarshal([]byte(encoded), &record) != nil || record.Subject == "" || record.RefreshToken == "" {
		return nil, ErrDesktopIdentityStore
	}
	identity.credentials = OAuthCredentials{Subject: record.Subject, RefreshToken: record.RefreshToken}
	return identity, nil
}

func (identity *DesktopIdentity) Current() OAuthCredentials {
	identity.mu.Lock()
	defer identity.mu.Unlock()
	return identity.credentials
}

func (identity *DesktopIdentity) PersistencePending() bool {
	identity.mu.Lock()
	defer identity.mu.Unlock()
	return identity.pendingSave
}

func (identity *DesktopIdentity) RetryPersistence() error {
	identity.mu.Lock()
	defer identity.mu.Unlock()
	if !identity.pendingSave {
		return nil
	}
	return identity.saveLocked(identity.credentials)
}

func (identity *DesktopIdentity) Remember(credentials OAuthCredentials) error {
	if credentials.Subject == "" || credentials.AccessToken == "" || credentials.RefreshToken == "" {
		return ErrOAuthExchange
	}
	identity.mu.Lock()
	defer identity.mu.Unlock()
	if err := identity.forgetLocked(); err != nil {
		return err
	}
	return identity.saveLocked(credentials)
}

func (identity *DesktopIdentity) Refresh(ctx context.Context, previous OAuthCredentials) (OAuthCredentials, error) {
	identity.mu.Lock()
	defer identity.mu.Unlock()
	current := identity.credentials
	if previous.Subject == "" || previous.Subject != current.Subject || current.RefreshToken == "" {
		return OAuthCredentials{}, ErrOAuthRefresh
	}
	if previous.RefreshToken != current.RefreshToken {
		if current.AccessToken == "" {
			return OAuthCredentials{}, ErrOAuthRefresh
		}
		return current, nil
	}
	if err := ctx.Err(); err != nil {
		return OAuthCredentials{}, err
	}
	if err := identity.forgetLocked(); err != nil {
		return OAuthCredentials{}, err
	}
	refreshed, err := identity.client.refresh(ctx, current)
	if err != nil {
		// When no connection was acquired, the server cannot have rotated the token.
		if errors.Is(err, ErrOAuthNotSent) {
			_ = identity.saveLocked(current)
		}
		return OAuthCredentials{}, err
	}
	return refreshed, identity.saveLocked(refreshed)
}

func (identity *DesktopIdentity) Forget() error {
	identity.mu.Lock()
	defer identity.mu.Unlock()
	identity.clearLease()
	return identity.forgetLocked()
}

func (identity *DesktopIdentity) saveLocked(credentials OAuthCredentials) error {
	encoded, err := json.Marshal(desktopIdentityRecord{credentials.Subject, credentials.RefreshToken})
	if err != nil || len(encoded) > oauthBodyLimit {
		return ErrDesktopIdentityStore
	}
	identity.credentials = credentials
	identity.pendingSave = identity.backend.Set(identity.prefix, string(encoded)) != nil
	if identity.pendingSave {
		return store.ErrSecretNotPersisted
	}
	return nil
}

func (identity *DesktopIdentity) forgetLocked() error {
	identity.credentials = OAuthCredentials{}
	identity.pendingSave = false
	if err := identity.backend.Delete(identity.prefix); err != nil && !errors.Is(err, store.ErrSecretNotFound) {
		return ErrDesktopIdentityStore
	}
	return nil
}

// ForgetDevice 删除本机的设备密钥，让下一次登记生成新的设备身份。用于服务端
// 永久拒绝旧密钥的情况（设备被撤销，或同一把密钥已属于另一个账号）——这两类
// 错误不会随时间恢复，用户唯一的自助出路就是换一个设备身份。
func (identity *DesktopIdentity) ForgetDevice() error {
	identity.mu.Lock()
	defer identity.mu.Unlock()
	subject := identity.credentials.Subject
	if subject == "" {
		return ErrOAuthIdentity
	}
	digest := sha256.Sum256([]byte(subject))
	keyID := identity.prefix + "/device/" + hex.EncodeToString(digest[:])
	if err := identity.backend.Delete(keyID); err != nil && !errors.Is(err, store.ErrSecretNotFound) {
		return ErrDesktopIdentityStore
	}
	identity.clearLease()
	return nil
}

func (identity *DesktopIdentity) DeviceKey(subject string) (*ecdsa.PrivateKey, error) {
	identity.mu.Lock()
	defer identity.mu.Unlock()
	if subject == "" || subject != identity.credentials.Subject {
		return nil, ErrOAuthIdentity
	}
	digest := sha256.Sum256([]byte(subject))
	keyID := identity.prefix + "/device/" + hex.EncodeToString(digest[:])
	encoded, err := identity.backend.Get(keyID)
	if err == nil {
		if len(encoded) > 512 {
			return nil, ErrDesktopIdentityStore
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
		if err != nil {
			return nil, ErrDesktopIdentityStore
		}
		key, err := x509.ParseECPrivateKey(raw)
		if err != nil || key.Curve != elliptic.P256() {
			return nil, ErrDesktopIdentityStore
		}
		return key, nil
	}
	if !errors.Is(err, store.ErrSecretNotFound) {
		return nil, ErrDesktopIdentityStore
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, ErrDesktopIdentityStore
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil || identity.backend.Set(keyID, base64.RawURLEncoding.EncodeToString(raw)) != nil {
		return nil, ErrDesktopIdentityStore
	}
	return key, nil
}
