package license

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"net/http"
	"time"

	"github.com/ehzyil/connect-hub/internal/store"
)

func (identity *DesktopIdentity) EnsureDevice(ctx context.Context, name string, reapply bool) (DesktopDevice, *ecdsa.PrivateKey, time.Duration, error) {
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
			if device.State != "approved" || device.Paused {
				identity.clearLease()
			}
			// 只有用户明确重试时才重新提交。后台轮询不能让已解绑的旧机取回名额。
			// 待审批设备也可以重试登记，让自动审批在腾出名额后重新评估。
			if reapply && (device.State == "unbound" || device.State == "pending") {
				break
			}
			// pending 直接返回：申请码不会变，状态由这次 GET 轮询；每轮都重新登记
			// 只会白写一次挑战和设备行。revoked 也不能自动复活，交给界面处理。
			return device, retry, nil
		}
		identity.clearLease()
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
	if err != nil && !errors.Is(err, store.ErrSecretNotPersisted) {
		return DesktopDevice{}, nil, 0, err
	}
	device, retry, err := fetch(credentials)
	return device, key, retry, err
}
