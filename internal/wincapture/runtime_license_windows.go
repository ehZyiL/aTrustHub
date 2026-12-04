package wincapture

import (
	"context"

	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/mythologyli/zju-connect/hublicense"
)

const windowsLicenseComponent = "windows-capture"

type windowsLicenseKey struct{}

func windowsAllowsWork(ctx context.Context) bool {
	guard, _ := ctx.Value(windowsLicenseKey{}).(*hublicense.Guard)
	return guard == nil || guard.AcceptsNewWork()
}

func windowsNeedsLicense(operation string) bool {
	switch operation {
	case "configure", "register", "attach", "publish", "system_on":
		return true
	default:
		return false
	}
}

func (s *Session) grantLicense(ctx context.Context, run *license.DesktopRun, id, operation string) (int64, error) {
	response, err := s.request(ctx, frame{Type: "license_begin"})
	if err != nil {
		return 0, err
	}
	challenge := response.Challenge
	if challenge == nil || challenge.Component != windowsLicenseComponent || challenge.Identity != id || challenge.Operation != operation {
		return 0, hublicense.ErrLicense
	}
	proof, sequence, err := run.SignComponent(*challenge, "desktop.use")
	if err != nil {
		return 0, err
	}
	if _, err := s.request(ctx, frame{Type: "license_grant", Proof: &proof}); err != nil {
		return 0, err
	}
	return sequence, nil
}
