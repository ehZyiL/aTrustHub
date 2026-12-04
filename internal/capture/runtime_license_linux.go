package capture

import (
	"context"
	"time"

	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/mythologyli/zju-connect/hublicense"
)

const captureLicenseComponent = "linux-capture"

type captureGuardKey struct{}

func captureAllowsWork(ctx context.Context) bool {
	guard, _ := ctx.Value(captureGuardKey{}).(*hublicense.Guard)
	return guard == nil || guard.AcceptsNewWork()
}

func captureNeedsLicense(operation string) bool {
	switch operation {
	case "system_start", "system_sync", "system_publish", "alias_prepare", "alias_publish", "attach":
		return true
	default:
		return false
	}
}

func (c *controlClient) grantLicense(ctx context.Context, run *license.DesktopRun, challenge *hublicense.Challenge, operation string) (int64, error) {
	if challenge == nil || challenge.Component != captureLicenseComponent || challenge.Identity != c.token || challenge.Operation != operation {
		return 0, ErrHelperIncompatible
	}
	proof, sequence, err := run.SignComponent(*challenge, "desktop.use")
	if err != nil {
		return 0, err
	}
	if _, err := c.call(ctx, frame{Type: "license_grant", Proof: &proof}); err != nil {
		return 0, err
	}
	return sequence, nil
}

func (c *controlClient) syncLicense(run *license.DesktopRun, sequence int64) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	paused := false
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
		}
		view := run.View()
		switch view.State {
		case license.DesktopRunLocked, license.DesktopRunRevoking:
			c.close()
			return
		case license.DesktopRunDegraded:
			if !paused {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, err := c.call(ctx, frame{Type: "license_pause"})
				cancel()
				if err != nil {
					c.close()
					return
				}
				paused = true
			}
		case license.DesktopRunActive:
			if sequence != view.Sequence {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				res, err := c.call(ctx, frame{Type: "license_begin"})
				if err == nil {
					sequence, err = c.grantLicense(ctx, run, res.Challenge, "renew")
				}
				cancel()
				if err != nil {
					c.close()
					return
				}
				paused = false
			}
		}
	}
}
