package license

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"net/http"
	"time"
)

func (identity *DesktopIdentity) EnsureDevice(ctx context.Context, name string) (DesktopDevice, *ecdsa.PrivateKey, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, oauthFlowBudget)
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
			// unbound：所有者解绑过，需要重新提交申请（服务端会把它转回 pending，
			// 或按策略直接自动批准）。
			if device.State == "unbound" {
				break
			}
			// pending 直接返回：申请码不会变，状态由这次 GET 轮询；每轮都重新登记
			// 只会白写一次挑战和设备行。revoked 也不能自动复活，交给界面处理。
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
