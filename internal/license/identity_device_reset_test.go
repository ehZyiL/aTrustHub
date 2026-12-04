package license

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/store"
)

// 撤销设备或密钥已属于其他账号时，服务端永久拒绝旧密钥；本机唯一的自助出路
// 是删掉设备密钥、用新身份重新登记。
func TestForgetDeviceReplacesIdentity(t *testing.T) {
	client, err := NewOAuthClient(testIssuer, "desktop-client", (&net.Dialer{}).DialContext)
	if err != nil {
		t.Fatal(err)
	}
	keychain := store.NewMemorySecrets()
	identity, err := OpenDesktopIdentity(client, keychain)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.Remember(OAuthCredentials{Subject: "account", AccessToken: "access", RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}

	first, err := identity.DeviceKey("account")
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.ForgetDevice(); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("account"))
	deviceKeyID := identity.prefix + "/device/" + hex.EncodeToString(digest[:])
	if _, err := keychain.Get(deviceKeyID); !errors.Is(err, store.ErrSecretNotFound) {
		t.Fatalf("device key survived the reset: %v", err)
	}
	// 登录凭据不受影响：重置设备身份不等于退出登录。
	if identity.Current().Subject != "account" {
		t.Fatal("reset dropped the signed-in account")
	}

	second, err := identity.DeviceKey("account")
	if err != nil {
		t.Fatal(err)
	}
	if first.PublicKey.Equal(&second.PublicKey) {
		t.Fatal("reset reused the same device key")
	}

	// 没有登录时不允许删除（也就不会误删别的账号的密钥）。
	empty, err := OpenDesktopIdentity(client, store.NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(empty.ForgetDevice(), ErrOAuthIdentity) {
		t.Fatal("forget without a signed-in account was allowed")
	}
}

// 凭据库拒绝删除时要报错，而不是静默成功。只让设备密钥这一条删除失败：
// 登录凭据的删除（Remember 会先清旧的）必须照常成功。
type deviceDeleteFailure struct {
	store.SecretStore
}

func (keychain deviceDeleteFailure) Delete(key string) error {
	if strings.Contains(key, "/device/") {
		return errors.New("keychain locked")
	}
	return keychain.SecretStore.Delete(key)
}

func TestForgetDeviceReportsKeychainFailure(t *testing.T) {
	client, err := NewOAuthClient(testIssuer, "desktop-client", (&net.Dialer{}).DialContext)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := OpenDesktopIdentity(client, deviceDeleteFailure{store.NewMemorySecrets()})
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.Remember(OAuthCredentials{Subject: "account", AccessToken: "access", RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(identity.ForgetDevice(), ErrDesktopIdentityStore) {
		t.Fatal("keychain failure was reported as success")
	}
}
