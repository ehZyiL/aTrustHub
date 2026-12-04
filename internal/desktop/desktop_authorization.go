package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/ehzyil/connect-hub/internal/store"
)

var desktopLicenseBuild string

const (
	// 待审批设备每 60 秒查一次即可：15 秒会让每次检查都重新登记一次设备。
	desktopApprovalPoll = 60 * time.Second
	desktopAuthTick     = 250 * time.Millisecond
)

type desktopAuthAction uint8

const (
	desktopAuthLogin desktopAuthAction = iota
	desktopAuthRetry
	desktopAuthSignOut
	// desktopAuthResetDevice 删除本机设备密钥并重新登记，用于服务端永久拒绝
	// 旧密钥（revoked、或密钥已属于另一个账号）的恢复路径。
	desktopAuthResetDevice
	// desktopAuthTakeover 让用户确认「在这台机器上继续」，覆盖同设备上残留的
	// 运行会话（崩溃/强杀留下的）。默认不覆盖，避免两台机器共享密钥时互顶。
	desktopAuthTakeover
)

type desktopAuthView struct {
	state       license.DesktopRunState
	message     string
	requestCode string
	pendingSave bool
	busy        bool
	canLogin    bool
	canRetry    bool
	canSignOut  bool
	// diagnostic 表示当前是一个「需要看日志」的失败状态：只有这时授权页才
	// 提供打开数据目录的入口，正常的登录与待审批流程不摆排查按钮。
	diagnostic bool
	// autoRetry 决定后台是否每 15 秒自动重试。名额已满、策略停用、设备暂停这类
	// 错误不会自己恢复，必须等用户去网页处理，自动重试只会空转（每次都要重新
	// 登记设备）。手动「检查授权」按钮仍然可用。
	autoRetry bool
	// canResetDevice 只在服务端永久拒绝本机设备密钥时出现：撤销（revoked）与
	// 密钥属于其他账号（desktop_device_owned）。重置会换一把新密钥重新申请。
	canResetDevice bool
	// deadline 只用于比较：续期成功后截止时间变了，顶栏芯片要跟着重画。
	deadline time.Time
	// canTakeover 表示服务端报告「此设备已有运行会话」，等用户确认是否接管。
	canTakeover bool
}

type desktopAuthorization struct {
	client   *license.OAuthClient
	config   license.DesktopBuildConfig
	keychain store.SecretStore
	open     func(context.Context, string) error
	actions  chan desktopAuthAction
	view     atomic.Pointer[desktopAuthView]
	live     atomic.Pointer[license.DesktopRun]
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
}

func newDesktopAuthorization(encoded string, keychain store.SecretStore) *desktopAuthorization {
	if encoded == "" {
		return nil
	}
	auth := &desktopAuthorization{keychain: keychain, actions: make(chan desktopAuthAction, 1), done: make(chan struct{})}
	auth.ctx, auth.cancel = context.WithCancel(context.Background())
	view := desktopAuthView{state: license.DesktopRunLocked, message: "此安装包的授权配置无效。请联系管理员获取新的安装包。", diagnostic: true}
	raw, decodeErr := base64.RawURLEncoding.Strict().DecodeString(encoded)
	config, parseErr := license.ParseDesktopBuildConfig(raw)
	if decodeErr == nil && parseErr == nil {
		dialer := &net.Dialer{}
		client, err := license.NewOAuthClient(config.Issuer, config.ClientID, dialer.DialContext)
		if err == nil {
			auth.config, auth.client = config, client
			auth.open = func(ctx context.Context, target string) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				return mygo.Shell.OpenExternal(target)
			}
			view.message = "正在检查此设备的授权…"
		}
	}
	auth.view.Store(&view)
	return auth
}

func (auth *desktopAuthorization) submit(action desktopAuthAction) {
	select {
	case auth.actions <- action:
	default:
	}
}

type desktopAuthResult struct {
	identity *license.DesktopIdentity
	run      *license.DesktopRun
	device   license.DesktopDevice
	retry    time.Duration
	err      error
}

func (auth *desktopAuthorization) check(ctx context.Context, identity *license.DesktopIdentity, login bool) desktopAuthResult {
	result := desktopAuthResult{identity: identity}
	if result.identity == nil {
		result.identity, result.err = license.OpenDesktopIdentity(auth.client, auth.keychain)
		if result.err != nil {
			return result
		}
	}
	if login {
		credentials, err := auth.client.Login(ctx, auth.open)
		if err == nil && ctx.Err() == nil {
			err = result.identity.Remember(credentials)
		}
		if err != nil {
			result.err = err
			return result
		}
	} else if result.err = result.identity.RetryPersistence(); result.err != nil {
		return result
	}
	name, _ := os.Hostname()
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 80 || strings.ContainsFunc(name, func(character rune) bool { return character < 0x20 || character == 0x7f }) {
		name = appName
	}
	device, key, retry, err := result.identity.EnsureDevice(ctx, name)
	result.device, result.retry, result.err = device, retry, err
	if err == nil && device.State == "approved" && ctx.Err() == nil {
		result.run, result.err = license.NewDesktopRun(result.identity, auth.config.Trust, device, key, auth.config.Build)
	}
	return result
}

func (auth *desktopAuthorization) loop(transition func(license.DesktopRunState), redraw func()) {
	defer close(auth.done)
	if auth.client == nil {
		return
	}
	ticker := time.NewTicker(desktopAuthTick)
	defer ticker.Stop()
	var identity *license.DesktopIdentity
	var run *license.DesktopRun
	var pending <-chan desktopAuthResult
	var cancelJob context.CancelFunc
	var next time.Time
	var retryAfter time.Time
	var signOut bool
	var observedFeatures []string
	view := *auth.view.Load()
	publish := func() {
		previous := auth.view.Load()
		if *previous == view {
			return
		}
		snapshot := view
		auth.view.Store(&snapshot)
		if previous.state != view.state {
			transition(view.state)
		}
		redraw()
	}
	start := func(login, update bool) {
		job, cancel := context.WithCancel(auth.ctx)
		cancelJob = cancel
		result := make(chan desktopAuthResult, 1)
		pending = result
		if !update {
			view.busy, view.canLogin, view.canRetry = true, false, false
			if login {
				view.message, view.requestCode = "请在浏览器中完成登录。", ""
				view.canSignOut = true
			}
			publish()
		}
		go func(current *license.DesktopRun, account *license.DesktopIdentity) {
			if update {
				result <- desktopAuthResult{identity: account, run: current, err: current.Update(job)}
				return
			}
			result <- auth.check(job, account, login)
		}(run, identity)
	}
	logout := func() {
		closeDesktopRun(run)
		run = nil
		auth.live.Store(nil)
		view = desktopAuthView{state: license.DesktopRunLocked, message: "请登录并申请此设备的使用权限。", canLogin: true}
		if identity != nil && identity.Forget() != nil {
			view.message = "系统凭据库暂时无法删除登录记录。请解锁凭据库后重试退出授权。"
			view.canLogin, view.canSignOut = false, true
			view.diagnostic = true
		}
		signOut = false
		publish()
	}
	observe := func() {
		if run == nil || signOut {
			return
		}
		runView := run.View()
		stateChanged := runView.State != view.state
		featuresChanged := !slices.Equal(runView.Features, observedFeatures)
		if !stateChanged && !featuresChanged {
			return
		}
		observedFeatures = slices.Clone(runView.Features)
		state := runView.State
		view.state = state
		view.deadline = runView.Deadline
		switch state {
		case license.DesktopRunActive:
			if slices.Contains(runView.Features, "desktop.use") {
				view.message = "此设备已授权。"
			} else {
				view.message = "此账号未获得桌面使用权限。请联系管理员检查授权。"
			}
		case license.DesktopRunDegraded:
			view.message = "暂时无法续期，已暂停新连接。现有连接将在许可到期时关闭。"
		case license.DesktopRunRevoking:
			view.message = "正在撤销运行许可…"
		case license.DesktopRunLocked:
			view.message = "运行许可已失效，正在重新检查授权。"
		}
		publish()
		if !stateChanged && featuresChanged {
			transition(state)
		}
	}
	start(false, false)
	for {
		select {
		case <-auth.ctx.Done():
			if pending != nil {
				cancelJob()
				select {
				case result := <-pending:
					identity = result.identity
					if result.run != nil {
						run = result.run
					}
				case <-time.After(1500 * time.Millisecond):
				}
			}
			closeDesktopRun(run)
			if signOut && identity != nil {
				_ = identity.Forget()
			}
			return
		case action := <-auth.actions:
			switch action {
			case desktopAuthLogin:
				if pending == nil && view.canLogin {
					start(true, false)
				}
			case desktopAuthRetry:
				if pending == nil && view.canRetry && run == nil && !time.Now().Before(retryAfter) {
					start(false, false)
				}
			case desktopAuthTakeover:
				if pending != nil || run == nil {
					continue
				}
				run.AllowTakeover()
				view.canTakeover, view.message = false, "正在接管这台设备的运行会话…"
				publish()
				start(false, true)
			case desktopAuthResetDevice:
				if pending != nil || identity == nil || run != nil {
					continue
				}
				if err := identity.ForgetDevice(); err != nil {
					view.message = "无法删除本机的设备身份。请确认系统凭据库已解锁后重试。"
					view.diagnostic, view.canResetDevice = true, true
					publish()
					continue
				}
				view.message, view.requestCode = "正在用新的设备身份重新提交申请…", ""
				view.canResetDevice = false
				publish()
				start(false, false)
			case desktopAuthSignOut:
				if !view.canSignOut {
					continue
				}
				signOut, next = true, time.Time{}
				state := license.DesktopRunLocked
				if run != nil {
					run.Revoke()
					state = license.DesktopRunRevoking
				}
				view = desktopAuthView{state: state, message: "正在退出授权…", busy: true}
				if run != nil {
					run.Lock()
				}
				if pending != nil {
					cancelJob()
				}
				publish()
				if pending == nil {
					logout()
				}
			}
		case result := <-pending:
			cancelJob()
			pending, identity, run = nil, result.identity, result.run
			auth.live.Store(run)
			if signOut {
				logout()
				continue
			}
			view.busy = false
			view.canSignOut = identity != nil && identity.Current().Subject != ""
			if run != nil {
				observe()
				if view.state == license.DesktopRunLocked && result.err != nil {
					view.message = desktopAuthError(result.err)
					view.diagnostic = true
					view.canTakeover = takeoverOffered(result.err)
				}
				needsLogin := errors.Is(result.err, license.ErrOAuthRefresh) || errors.Is(result.err, license.ErrOAuthIdentity) ||
					(view.state == license.DesktopRunLocked && errors.Is(result.err, license.ErrOAuthRefreshUncertain))
				if needsLogin {
					run.Lock()
					run = nil
					auth.live.Store(nil)
					view.canLogin, view.canRetry = true, false
				} else {
					view.canRetry = false
				}
			} else {
				view = desktopDeviceView(result, view.canSignOut)
				next = time.Time{}
				retryAfter = time.Now().Add(result.retry)
				if !view.canLogin && view.canRetry && view.autoRetry {
					next = time.Now().Add(max(desktopApprovalPoll, result.retry))
				}
			}
			view.pendingSave = identity != nil && identity.PersistencePending()
			publish()
		case now := <-ticker.C:
			observe()
			if pending == nil {
				if run != nil && !now.Before(run.View().NextAttempt) {
					start(false, true)
				} else if run == nil && !next.IsZero() && !now.Before(next) {
					start(false, false)
				}
			}
		}
	}
}

func closeDesktopRun(run *license.DesktopRun) {
	if run != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		_ = run.Close(ctx)
	}
}

func desktopDeviceView(result desktopAuthResult, signedIn bool) desktopAuthView {
	view := desktopAuthView{state: license.DesktopRunLocked, requestCode: result.device.RequestCode, canSignOut: signedIn, canRetry: true, autoRetry: true}
	switch {
	case !signedIn && errors.Is(result.err, license.ErrOAuthRefresh):
		view.message = "请登录并申请此设备的使用权限。"
		view.canLogin, view.canRetry = true, false
	case result.err != nil:
		view.message = desktopAuthError(result.err)
		view.diagnostic = true
		view.autoRetry = retryableDesktopError(result.err)
		var response *license.DesktopAPIError
		if errors.As(result.err, &response) && response.Code == "desktop_device_owned" {
			view.message = "此设备的密钥已属于另一个账号。可点『重置此设备身份』重新申请，或换回原账号登录。"
			view.canResetDevice = true
		}
		view.canLogin = !signedIn || errors.Is(result.err, license.ErrOAuthRefresh) || errors.Is(result.err, license.ErrOAuthRefreshUncertain)
	case result.device.State == "pending":
		view.message = "此设备等待审批。到网页个人中心用申请码换绑，或等管理员批准后自动继续。"
	case result.device.State == "unbound":
		view.message = "此设备已解绑。点『检查授权』重新提交申请，然后到网页个人中心用申请码确认。"
	case result.device.State == "revoked":
		view.message = "此设备的授权已被撤销。可点『重置此设备身份』用新的设备身份重新申请，或联系管理员解除撤销。"
		view.canResetDevice = true
	default:
		view.message = "正在检查运行许可…"
	}
	return view
}

// takeoverOffered 判断是否该给用户「在这台机器上继续」的入口：只有服务端明确
// 报告同设备上已有运行会话时才有意义。
func takeoverOffered(err error) bool {
	var response *license.DesktopAPIError
	return errors.As(err, &response) && response.Code == "desktop_run_occupied"
}

// retryableDesktopError 判断后台是否值得自动重试。名额已满、策略停用、设备暂停、
// 权限被收回、构建过旧都需要用户或管理员先动手，轮询不会自愈。
func retryableDesktopError(err error) bool {
	var response *license.DesktopAPIError
	if !errors.As(err, &response) {
		return true
	}
	switch response.Code {
	case "desktop_device_limit", "desktop_policy_disabled", "desktop_device_paused",
		"desktop_feature_denied", "desktop_build_unsupported":
		return false
	}
	return true
}

func desktopAuthError(err error) string {
	var response *license.DesktopAPIError
	switch {
	case errors.Is(err, license.ErrOAuthRefresh), errors.Is(err, license.ErrOAuthIdentity):
		return "请重新在浏览器中登录。"
	case errors.Is(err, license.ErrOAuthRefreshUncertain):
		return "登录凭据更新未能确认。请重新在浏览器中登录。"
	case errors.Is(err, license.ErrOAuthDenied):
		return "浏览器中的授权未完成。可重新登录。"
	case errors.Is(err, license.ErrDesktopIdentityStore), errors.Is(err, store.ErrSecretNotPersisted):
		return "无法保存授权凭据。请确认系统凭据库已解锁。"
	case errors.As(err, &response):
		switch response.Code {
		case "desktop_device_paused":
			return "此设备已暂停。请前往网页个人中心重新认证，再恢复此设备。"
		case "desktop_pending_limit":
			return "待审批的设备申请过多。请先在网页「我的设备」处理已有申请，或联系管理员。"
		case "desktop_run_occupied":
			return "此设备已在另一台机器上运行。若那是上次异常退出的实例，可以点『在这台机器上继续』接管。"
		case "desktop_device_limit":
			return "此账号的桌面设备名额已满" + desktopDeviceLimitDetail(response) +
				"。请到网页个人中心解绑一台旧设备，或联系管理员提高额度。"
		case "desktop_policy_disabled":
			return "此账号的桌面设备策略已停用。请联系管理员。"
		}
		switch response.Status {
		case http.StatusForbidden:
			return "此账号或设备当前无权运行。请在网页个人中心查看设备状态。"
		case http.StatusConflict:
			return "当前无法开始此运行会话。请在网页个人中心检查其他会话或恢复设备。"
		case http.StatusTooManyRequests:
			return "请求过于频繁，稍后将自动重试。"
		}
	}
	return "无法完成授权检查。请检查网络连接或重试。"
}

// desktopDeviceLimitDetail 把服务端返回的已占用设备名拼进提示。名额已满时用户
// 最需要知道的就是「到底是哪几台占着」，否则只能一台台去网页猜。
func desktopDeviceLimitDetail(response *license.DesktopAPIError) string {
	if response == nil || len(response.Details) == 0 {
		return ""
	}
	var details struct {
		MaxDevices int      `json:"maxDevices"`
		Devices    []string `json:"devices"`
	}
	if json.Unmarshal(response.Details, &details) != nil {
		return ""
	}
	names := make([]string, 0, len(details.Devices))
	for _, name := range details.Devices {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			names = append(names, trimmed)
		}
	}
	switch {
	case details.MaxDevices <= 0 && len(names) == 0:
		return ""
	case len(names) == 0:
		return fmt.Sprintf("（最多 %d 台）", details.MaxDevices)
	}
	return fmt.Sprintf("（最多 %d 台，已占用：%s）", details.MaxDevices, strings.Join(names, "、"))
}
