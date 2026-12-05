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
	// desktopRenewalLead 是「许可比 1 小时还短」时的提前量：授权截止点早于续期
	// 间隔时，等到期那一刻再续会先被 observe() 锁一下，界面闪一次「许可已失效」。
	desktopRenewalLead    = 5 * time.Minute
	desktopClockTolerance = 5 * time.Second
	desktopObservationGap = 30 * time.Second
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
	// lastRunID 是本机凭据库里记着的上一次成功运行的 run_id：启动时若服务端
	// 报告「已有运行会话」且 id 正是它，说明是上次没退干净，可以直接接管。
	lastRunID string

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
	// 缓存里的 run_id 只在设备指纹一致时才算「本机上一次」；许可缓存被清掉后
	// （用户主动退出、被拒绝）仍要从独立记录里兜底，否则下次登录只能让用户
	// 自己判断「是不是我上次那次」。
	if cached, ok := identity.loadLease(); ok && cached.DeviceJKT == device.DeviceJKT {
		run.lastRunID = cached.RunID
	} else {
		run.lastRunID = identity.lastRunID()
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

// LastRunID 返回本机上一次成功运行的 run_id（可能为空）。
func (run *DesktopRun) LastRunID() string {
	if run == nil {
		return ""
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.lastRunID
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

// Describe 给日志用：携带服务端审计里有的 run_id / operation_id，便于两边对账。
// 只输出短前缀与序号，不输出密钥、许可正文或 operation 全文。
func (run *DesktopRun) Describe() string {
	if run == nil {
		return "run=- op=- seq=0"
	}
	run.network.Lock()
	defer run.network.Unlock()
	run.mu.Lock()
	defer run.mu.Unlock()
	short := func(value string) string {
		if value == "" {
			return "-"
		}
		if len(value) > 8 {
			return value[:8]
		}
		return value
	}
	return fmt.Sprintf("run=%s op=%s seq=%d takeover=%v",
		short(run.request.RunID), short(run.operation), run.claims.Sequence, run.request.TakeoverRunID != "")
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
	// 记住这次运行的 run_id：用户主动退出后重新登录时，服务端会报
	// desktop_run_occupied，客户端据此认出「占用者就是本机上次那次」并自动接管。
	run.identity.saveLastRunID(run.request.RunID)
	// 锁定通常意味着服务端明确拒绝（撤销、权限收回、绑定变化）：许可缓存必须作废，
	// 否则下次离线启动会绕过这次拒绝。
	run.identity.clearLease()
}

// AllowTakeover 让下一次请求带上 takeover 标志：用户在界面上确认「在这台机器上
// 继续」后，用它覆盖同设备上残留的运行会话。锁顺序与 Update 一致（先 network）。
func (run *DesktopRun) AllowTakeover(occupiedRunID string) {
	run.network.Lock()
	defer run.network.Unlock()
	run.mu.Lock()
	defer run.mu.Unlock()
	run.request.TakeoverRunID = occupiedRunID
	run.nextAttempt = run.now()
}

// RequestRefresh makes the next Update check the current run immediately.
func (run *DesktopRun) RequestRefresh() {
	run.mu.Lock()
	defer run.mu.Unlock()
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
	ctx, cancel := context.WithTimeout(ctx, oauthFlowBudget)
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
	if errors.Is(err, ErrOAuthRefreshUncertain) {
		if !run.deadline.IsZero() {
			run.phase = DesktopRunDegraded
			run.nextAttempt = run.deadline
			return err
		}
		// 冷启动时凭据轮换结果未知（超时、响应丢失）：缓存里的许可还在有效期内就
		// 先接着用。网络抖一下就把人锁回登录页，代价比多等一次续期大得多。
		if adoptErr := run.adoptCachedLease(now); adoptErr == nil {
			run.phase = DesktopRunDegraded
			run.nextAttempt = now.Add(desktopRenewalRetry)
			return err
		}
	}
	if err == nil {
		// 这三条以前都归成一个 ErrDesktopLicense，日志里只剩「许可无效」。
		// 分开写：序号回退、时钟偏差、账号切换的处理方式完全不同。
		current := run.identity.Current().Subject
		switch {
		case current != run.subject:
			err = reject("授权检查期间登录账号从 %q 变成了 %q", run.subject, current)
		case claims.Expires <= now.Unix():
			err = reject("许可已过期（本机时钟比签发端快 %s）",
				time.Duration(now.Unix()-claims.Expires)*time.Second)
		case claims.Sequence <= run.claims.Sequence:
			err = reject("许可序号 %d 不大于已生效的 %d（服务端会话可能被重建过）",
				claims.Sequence, run.claims.Sequence)
		default:
			run.operation = ""
			run.request.TakeoverRunID = ""
			run.claims = claims
			run.token = token
			run.phase = DesktopRunActive
			// 一拿到许可就记下 run_id：崩溃、超时、强杀都不会走 lock()，
			// 只在那里落盘会让下次启动认不出「占用者是自己上次那次」，
			// 用户就得多点一次「在这台机器上继续」。
			run.identity.saveLastRunID(run.request.RunID)
			run.deadline = now.Add(time.Unix(claims.Expires, 0).Sub(now))
			run.nextAttempt = now.Add(desktopRenewalInterval)
			if remaining := run.deadline.Sub(now); run.deadline.Before(run.nextAttempt) {
				// 短期授权（feature 截止点不到 1 小时）：提前续，留出重试余量，
				// 也避免到期瞬间「先锁后补」的抖动。许可本身比两个提前量还短时
				// 取剩余时间的一半，既不会一拿到就重续，也一定赶在到期之前。
				lead := desktopRenewalLead
				if remaining < 2*lead {
					lead = remaining / 2
				}
				run.nextAttempt = run.deadline.Add(-lead)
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
		if response.Status >= 400 && response.Status < 500 && response.Status != http.StatusTooManyRequests {
			run.request.TakeoverRunID = ""
		}
		if response.Code == "desktop_run_expired" || response.Code == "desktop_run_stale" {
			// 这个运行身份已被服务端回收（典型：上次退出的释放请求成功了、响应丢了）。
			// 换一个新的立刻重试，而不是先掉回 locked：那会停掉统一入口、重启一次，
			// 正在用的连接跟着断，而恢复只需要一秒。
			claims, token := run.claims, run.token
			run.identity.clearLease()
			if replacementErr := run.newRunIdentity(); replacementErr != nil {
				run.lock()
				return replacementErr
			}
			// 换身份期间旧许可仍在有效期内：继续用它签证明，免得组件在这一秒里
			// 集体报「许可无效」。序号由服务端按设备递增，新的只会更大。
			if !run.deadline.IsZero() && now.Before(run.deadline) {
				run.claims, run.token = claims, token
			}
			run.operation = ""
			run.request.TakeoverRunID = ""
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

// releaseNeedsRefresh 判断释放失败是否只是访问令牌过期：退出时应用常常已经闲置
// 超过访问令牌的 15 分钟有效期。
func releaseNeedsRefresh(err error) bool {
	var response *DesktopAPIError
	return errors.As(err, &response) && response.Status == http.StatusUnauthorized
}

func (run *DesktopRun) Close(ctx context.Context) error {
	run.network.Lock()
	defer run.network.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	credentials := run.identity.Current()
	if credentials.Subject != run.subject || credentials.AccessToken == "" {
		run.lockAfterRelease(false)
		return nil
	}
	operation, err := desktopRandomID()
	if err != nil {
		run.lockAfterRelease(false)
		return ErrDesktopRuntime
	}
	request := run.request
	request.OperationID = operation
	releaseErr := run.identity.client.ReleaseDesktopLease(ctx, credentials, request)
	if releaseNeedsRefresh(releaseErr) {
		// 退出时应用常常已经闲置超过访问令牌的 15 分钟有效期：不刷新就 401，
		// 会话会一直留到 leased_until，下次启动变「此设备已有运行会话」。
		if refreshed, refreshErr := run.refresh(ctx, credentials); refreshErr == nil {
			releaseErr = run.identity.client.ReleaseDesktopLease(ctx, refreshed, request)
		}
	}
	run.lockAfterRelease(releaseErr == nil)
	return releaseErr
}

// lockAfterRelease 在释放之后收尾：无论成功与否都锁住运行，但只有真正释放成功
// 才丢弃本地许可缓存——失败时留着，下一次启动才能认出「这是本机上一次的会话」
// 并自动接管。
func (run *DesktopRun) lockAfterRelease(released bool) {
	run.cancel()
	run.mu.Lock()
	run.phase = DesktopRunLocked
	run.deadline = time.Time{}
	run.token = ""
	run.mu.Unlock()
	if released {
		run.identity.clearLease()
	}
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
