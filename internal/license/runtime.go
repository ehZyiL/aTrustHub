package license

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/mythologyli/zju-connect/hublicense"
)

const (
	desktopRenewalInterval = time.Hour
	desktopRenewalRetry    = 10 * time.Second
	desktopClockTolerance  = 5 * time.Second
	desktopObservationGap  = 30 * time.Second
)

type DesktopRunState string

const (
	DesktopRunLocked   DesktopRunState = "locked"
	DesktopRunActive   DesktopRunState = "active"
	DesktopRunDegraded DesktopRunState = "degraded"
	DesktopRunRevoking DesktopRunState = "revoking"
)

type DesktopRunView struct {
	State       DesktopRunState
	Deadline    time.Time
	Features    []string
	NextAttempt time.Time
	Sequence    int64
}

type DesktopRun struct {
	identity *DesktopIdentity
	trust    *hublicense.Trust
	subject  string
	ctx      context.Context
	cancel   context.CancelFunc
	now      func() time.Time

	network   sync.Mutex
	request   DesktopLeaseRequest
	operation string

	mu           sync.Mutex
	phase        DesktopRunState
	claims       DesktopLeaseClaims
	token        string
	deadline     time.Time
	nextAttempt  time.Time
	lastObserved time.Time
	clockEpoch   uint64
}

func NewDesktopRun(identity *DesktopIdentity, trust *hublicense.Trust, device DesktopDevice, deviceKey *ecdsa.PrivateKey, build int64) (*DesktopRun, error) {
	if identity == nil || trust == nil || device.State != "approved" || build < 1 ||
		!desktopIDPattern.MatchString(device.ID) || !validBindingGeneration(device.BindingGeneration) {
		return nil, ErrDesktopRuntime
	}
	current := identity.Current()
	_, thumbprint, err := desktopDeviceKey(deviceKey)
	if err != nil || thumbprint != device.DeviceJKT || current.Subject == "" {
		return nil, ErrDesktopRuntime
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &DesktopRun{
		identity: identity, trust: trust, subject: current.Subject, phase: DesktopRunLocked, ctx: ctx, cancel: cancel, now: time.Now,
		request: DesktopLeaseRequest{DeviceID: device.ID, BindingGeneration: device.BindingGeneration, Build: build, DeviceKey: deviceKey},
	}
	if err := run.newRunIdentity(); err != nil {
		cancel()
		return nil, err
	}
	return run, nil
}

func (run *DesktopRun) newRunIdentity() error {
	runID, err := desktopRandomID()
	if err != nil {
		return ErrDesktopRuntime
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return ErrDesktopRuntime
	}
	run.request.RunID, run.request.RunKey = runID, key
	run.operation = ""
	run.claims = DesktopLeaseClaims{}
	run.token = ""
	return nil
}

func (run *DesktopRun) View() DesktopRunView {
	run.mu.Lock()
	defer run.mu.Unlock()
	run.observe(run.now())
	switch run.phase {
	case DesktopRunLocked:
		return DesktopRunView{State: run.phase, NextAttempt: run.nextAttempt}
	case DesktopRunRevoking:
		// A revoked run keeps its generation visible so late results for the old
		// licence can be told apart, but carries no deadline and no features.
		return DesktopRunView{State: run.phase, Sequence: run.claims.Sequence}
	}
	return DesktopRunView{State: run.phase, Deadline: run.deadline, Features: slices.Clone(run.claims.Features), NextAttempt: run.nextAttempt, Sequence: run.claims.Sequence}
}

func (run *DesktopRun) SignComponent(challenge hublicense.Challenge, feature string) (hublicense.Proof, int64, error) {
	run.mu.Lock()
	defer run.mu.Unlock()
	run.observe(run.now())
	if run.phase != DesktopRunActive || !slices.Contains(run.claims.Features, feature) {
		return hublicense.Proof{}, 0, ErrDesktopLicense
	}
	proof, err := hublicense.SignProof(challenge, run.token, run.request.RunKey)
	return proof, run.claims.Sequence, err
}

func (run *DesktopRun) observe(now time.Time) {
	if run.phase == DesktopRunRevoking {
		// Revocation is caller driven: Lock finishes it, not the cancelled context.
		return
	}
	if run.ctx.Err() != nil {
		run.lock()
		return
	}
	if !run.lastObserved.IsZero() {
		elapsed := now.Sub(run.lastObserved)
		wallElapsed := now.Round(0).Sub(run.lastObserved.Round(0))
		if elapsed < 0 || elapsed > desktopObservationGap || wallElapsed < 0 || (wallElapsed-elapsed).Abs() > desktopClockTolerance {
			run.lock()
			run.nextAttempt = time.Time{}
			run.clockEpoch++
		}
	}
	run.lastObserved = now
	if !run.deadline.IsZero() && (!now.Before(run.deadline) || now.Unix() >= run.claims.Expires) {
		run.lock()
		run.nextAttempt = time.Time{}
	}
}

func (run *DesktopRun) lock() {
	run.phase = DesktopRunLocked
	run.deadline = time.Time{}
	run.token = ""
	// 锁定通常意味着服务端明确拒绝（撤销、权限收回、绑定变化）：缓存必须作废，
	// 否则下次离线启动会绕过这次拒绝。
	run.identity.clearLease()
}

// AllowTakeover 让下一次请求带上 takeover 标志：用户在界面上确认「在这台机器上
// 继续」后，用它覆盖同设备上残留的运行会话。锁顺序与 Update 一致（先 network）。
func (run *DesktopRun) AllowTakeover() {
	run.network.Lock()
	defer run.network.Unlock()
	run.mu.Lock()
	defer run.mu.Unlock()
	run.request.Takeover = true
	run.nextAttempt = run.now()
}

func (run *DesktopRun) Update(ctx context.Context) error {
	run.network.Lock()
	defer run.network.Unlock()
	run.mu.Lock()
	now := run.now()
	run.observe(now)
	due := !now.Before(run.nextAttempt)
	clockEpoch := run.clockEpoch
	run.mu.Unlock()
	if !due || run.ctx.Err() != nil {
		return run.ctx.Err()
	}
	_ = run.identity.RetryPersistence()
	if run.operation == "" {
		operation, err := desktopRandomID()
		if err != nil {
			return ErrDesktopRuntime
		}
		run.operation = operation
	}
	request := run.request
	request.OperationID = run.operation
	ctx, cancel := context.WithTimeout(ctx, oauthHTTPBudget)
	stop := context.AfterFunc(run.ctx, cancel)
	defer func() { stop(); cancel() }()
	credentials := run.identity.Current()
	if credentials.Subject != run.subject {
		return run.applyLease(clockEpoch, "", DesktopLeaseClaims{}, ErrOAuthIdentity)
	}
	var verified DesktopLeaseClaims
	token, err := run.issue(ctx, credentials, request)
	if err == nil {
		verified, err = run.identity.client.VerifyDesktopLease(token, run.trust, run.subject, request, run.now())
	}
	leaseErr := run.applyLease(clockEpoch, token, verified, err)
	if leaseErr == nil {
		// 缓存写入放在 applyLease 之外：那里持着 run.mu，凭据库慢会卡住其它读锁。
		run.persistLeaseCache()
	}
	return leaseErr
}

func (run *DesktopRun) issue(ctx context.Context, credentials OAuthCredentials, request DesktopLeaseRequest) (string, error) {
	if credentials.AccessToken == "" {
		credentials, err := run.refresh(ctx, credentials)
		if err != nil {
			return "", err
		}
		return run.identity.client.IssueDesktopLease(ctx, credentials, request)
	}
	token, err := run.identity.client.IssueDesktopLease(ctx, credentials, request)
	var response *DesktopAPIError
	if !errors.As(err, &response) || response.Status != http.StatusUnauthorized {
		return token, err
	}
	credentials, err = run.refresh(ctx, credentials)
	if err != nil {
		return "", err
	}
	return run.identity.client.IssueDesktopLease(ctx, credentials, request)
}

func (run *DesktopRun) refresh(ctx context.Context, previous OAuthCredentials) (OAuthCredentials, error) {
	credentials, err := run.identity.Refresh(ctx, previous)
	if errors.Is(err, store.ErrSecretNotPersisted) {
		return credentials, nil
	}
	return credentials, err
}

func (run *DesktopRun) applyLease(clockEpoch uint64, token string, claims DesktopLeaseClaims, err error) error {
	run.mu.Lock()
	defer run.mu.Unlock()
	now := run.now()
	run.observe(now)
	if run.ctx.Err() != nil {
		return run.ctx.Err()
	}
	if clockEpoch != run.clockEpoch {
		return ErrDesktopRuntime
	}
	if errors.Is(err, ErrOAuthRefreshUncertain) && !run.deadline.IsZero() {
		run.phase = DesktopRunDegraded
		run.nextAttempt = run.deadline
		return err
	}
	if err == nil {
		if claims.Sequence <= run.claims.Sequence || claims.Expires <= now.Unix() || run.identity.Current().Subject != run.subject {
			err = ErrDesktopLicense
		} else {
			run.operation = ""
			run.claims = claims
			run.token = token
			run.phase = DesktopRunActive
			run.deadline = now.Add(time.Unix(claims.Expires, 0).Sub(now))
			run.nextAttempt = now.Add(desktopRenewalInterval)
			if run.deadline.Before(run.nextAttempt) {
				run.nextAttempt = run.deadline
			}
			return nil
		}
	}
	if run.claims.Sequence == 0 && restoreableTransportError(err) {
		// 启动时够不着服务端：用上次的许可顶到它自己的 exp，续期会继续重试。
		if adoptErr := run.adoptCachedLease(now); adoptErr == nil {
			return nil
		}
	}
	run.nextAttempt = now.Add(desktopRenewalRetry)
	var response *DesktopAPIError
	if errors.As(err, &response) {
		if response.RetryAfter > desktopRenewalRetry {
			run.nextAttempt = now.Add(response.RetryAfter)
		}
		if response.Code == "desktop_operation_stale" {
			run.operation = ""
		}
		if response.Code == "desktop_run_expired" || response.Code == "desktop_run_stale" {
			run.lock()
			if replacementErr := run.newRunIdentity(); replacementErr != nil {
				return replacementErr
			}
			run.nextAttempt = now
			return err
		}
		if response.Status >= 400 && response.Status < 500 && response.Status != http.StatusTooManyRequests {
			run.lock()
			return err
		}
	}
	if errors.Is(err, ErrDesktopLicense) || errors.Is(err, ErrOAuthIdentity) || errors.Is(err, ErrOAuthRefresh) {
		run.lock()
	} else if !run.deadline.IsZero() {
		run.phase = DesktopRunDegraded
	}
	return err
}

func (run *DesktopRun) Close(ctx context.Context) error {
	run.Lock()
	run.network.Lock()
	defer run.network.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	credentials := run.identity.Current()
	if credentials.Subject != run.subject || credentials.AccessToken == "" {
		return nil
	}
	operation, err := desktopRandomID()
	if err != nil {
		return ErrDesktopRuntime
	}
	request := run.request
	request.OperationID = operation
	return run.identity.client.ReleaseDesktopLease(ctx, credentials, request)
}

func (run *DesktopRun) Lock() {
	run.cancel()
	run.mu.Lock()
	run.lock()
	run.mu.Unlock()
}

// Revoke takes the run out of service immediately and keeps it observable as
// revoking until Lock finishes the transition. Nothing new is signed or renewed
// while the previous licence is torn down, so a late result for the old run
// cannot be applied to a later one.
func (run *DesktopRun) Revoke() {
	run.cancel()
	run.mu.Lock()
	if run.phase != DesktopRunRevoking && run.phase != DesktopRunLocked {
		run.phase = DesktopRunRevoking
	}
	run.deadline = time.Time{}
	run.token = ""
	run.mu.Unlock()
}

func desktopRandomID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", bytes[:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:]), nil
}
