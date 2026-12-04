package vpn

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/ehzyil/connect-hub/internal/workeripc"
	"github.com/mythologyli/zju-connect/hublicense"
)

const workerLicenseBudget = 5 * time.Second

func (s *processSession) sendWorkerLicense(ctx context.Context, run *license.DesktopRun, operation string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, workerLicenseBudget)
	defer cancel()
	if err := s.send(ctx, workeripc.Message{Type: "license_begin"}); err != nil {
		return 0, err
	}
	challenge, err := s.awaitLicenseEvent(ctx)
	if err != nil {
		return 0, err
	}
	if challenge.Type != "license_challenge" || challenge.Kind != operation {
		return 0, ErrWorkAuthorization
	}
	proof, sequence, err := run.SignComponent(hublicense.Challenge{
		Component: "worker", Identity: s.session, Operation: operation, Nonce: challenge.ChallengeID,
	}, "desktop.use")
	if err != nil {
		return 0, err
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		return 0, err
	}
	if err := s.send(ctx, workeripc.Message{Type: "license_grant", LicenseProof: raw}); err != nil {
		return 0, err
	}
	result, err := s.awaitLicenseEvent(ctx)
	if err != nil {
		return 0, err
	}
	if result.Type != "license_ready" {
		return 0, ErrWorkAuthorization
	}
	return sequence, nil
}

func (s *processSession) awaitLicenseEvent(ctx context.Context) (workeripc.Message, error) {
	select {
	case event := <-s.licenseEvents:
		return event, nil
	case <-ctx.Done():
		return workeripc.Message{}, ctx.Err()
	case <-s.done:
		return workeripc.Message{}, ErrWorkAuthorization
	case <-s.stopping:
		return workeripc.Message{}, ErrWorkAuthorization
	}
}

func (s *processSession) syncWorkerLicense(run *license.DesktopRun, sequence int64) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	paused := false
	for {
		select {
		case <-s.done:
			return
		case <-s.stopping:
			return
		case <-ticker.C:
			view := run.View()
			switch view.State {
			case license.DesktopRunLocked, license.DesktopRunRevoking:
				_ = s.Close()
				return
			case license.DesktopRunDegraded:
				if !paused {
					ctx, cancel := context.WithTimeout(context.Background(), workerLicenseBudget)
					err := s.send(ctx, workeripc.Message{Type: "license_pause"})
					cancel()
					if err != nil {
						_ = s.Close()
						return
					}
					paused = true
				}
			case license.DesktopRunActive:
				if view.Sequence != sequence {
					updatedSequence, err := s.sendWorkerLicense(context.Background(), run, "renew")
					if err != nil {
						_ = s.Close()
						return
					}
					sequence, paused = updatedSequence, false
				}
			}
		}
	}
}
