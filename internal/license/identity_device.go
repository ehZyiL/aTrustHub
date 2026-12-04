package license

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"net/http"
	"time"
)

func (identity *DesktopIdentity) EnsureDevice(ctx context.Context, name string) (DesktopDevice, *ecdsa.PrivateKey, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, oauthHTTPBudget)
	defer cancel()
	credentials := identity.Current()
	if credentials.Subject == "" {
		return DesktopDevice{}, nil, 0, ErrOAuthRefresh
	}
	key, err := identity.DeviceKey(credentials.Subject)
	if err != nil {
		return DesktopDevice{}, nil, 0, err
	}
	_, thumbprint, err := desktopDeviceKey(key)
	if err != nil {
		return DesktopDevice{}, nil, 0, err
	}
	fetch := func(credentials OAuthCredentials) (DesktopDevice, time.Duration, error) {
		devices, retry, err := identity.client.DesktopDevices(ctx, credentials.AccessToken)
		if err != nil {
			return DesktopDevice{}, retry, err
		}
		for _, device := range devices {
			if device.DeviceJKT != thumbprint {
				continue
			}
			// pending：还没批准；unbound：所有者解绑过，需要重新提交申请（服务端会
			// 把 unbound 转回 pending，或按策略直接自动批准）。revoked 不能自动复活，
			// 必须由管理员处理。
			if device.State == "pending" || device.State == "unbound" {
				break
			}
			return device, retry, nil
		}
		return identity.client.RegisterDevice(ctx, credentials, name, key)
	}
	if credentials.AccessToken != "" {
		device, retry, err := fetch(credentials)
		var response *DesktopAPIError
		if !errors.As(err, &response) || response.Status != http.StatusUnauthorized {
			return device, key, retry, err
		}
	}
	credentials, err = identity.Refresh(ctx, credentials)
	if err != nil {
		return DesktopDevice{}, nil, 0, err
	}
	device, retry, err := fetch(credentials)
	return device, key, retry, err
}
