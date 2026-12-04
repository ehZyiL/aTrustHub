package license

import (
	"context"
	"time"
)

func (run *DesktopRun) WatchComponent(done <-chan struct{}, sequence int64, renew func(context.Context) (int64, error), pause func(context.Context) error) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	paused := false
	for {
		select {
		case <-done:
			return nil
		case <-ticker.C:
		}
		view := run.View()
		switch view.State {
		case DesktopRunLocked, DesktopRunRevoking:
			return ErrDesktopLicense
		case DesktopRunDegraded:
			if paused {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), oauthHTTPBudget)
			err := pause(ctx)
			cancel()
			if err != nil {
				return err
			}
			paused = true
		case DesktopRunActive:
			if sequence == view.Sequence {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), oauthHTTPBudget)
			updatedSequence, err := renew(ctx)
			cancel()
			if err != nil {
				return err
			}
			sequence, paused = updatedSequence, false
		}
	}
}
