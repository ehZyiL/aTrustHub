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
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/ehzyil/connect-hub/internal/store"
)

var desktopLicenseBuild string

const (
	// 等待人工审批时后台每 60 秒读取一次设备状态。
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
	// autoRetry controls background checks while waiting for a device.
	autoRetry bool
	// canResetDevice 只在服务端永久拒绝本机设备密钥时出现：撤销（revoked）与
	// 密钥属于其他账号（desktop_device_owned）。重置会换一把新密钥重新申请。
	canResetDevice bool
	// deadline 只用于比较：续期成功后截止时间变了，顶栏芯片要跟着重画。
	deadline time.Time
	// canTakeover 表示服务端报告「此设备已有运行会话」，等用户确认是否接管。
	canTakeover bool
	// signingIn 表示浏览器登录流程正在进行：此时「退出授权」其实是取消这次登录。
	signingIn bool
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
	// logf 把授权失败写进 app.log。这类失败（许可验签、challenge 不匹配、
	// 服务端 5xx）之前既不展示也不落盘，用户只能看到「请检查网络连接」。
	logger     func(string, ...any)
	logMu      sync.Mutex
	lastLogKey string
	// autoTakeoverTried 保证「自动接管本机上一次会话」只试一次：失败就交给用户。
	autoTakeoverTried bool
}

func newDesktopAuthorization(encoded string, keychain store.SecretStore) *desktopAuthorization {
	if encoded == "" {
		return nil
	}
	auth := &desktopAuthorization{keychain: keychain, actions: make(chan desktopAuthAction, 1), done: make(chan struct{})}
	auth.ctx, auth.cancel = context.WithCancel(context.Background())
	view := desktopAuthView{state: license.DesktopRunLocked, message: "此安装包的授权配置无效。请联系管理员获取新的安装包。"}
	raw, decodeErr := base64.RawURLEncoding.Strict().DecodeString(encoded)
	config, parseErr := license.ParseDesktopBuildConfig(raw)
	if decodeErr == nil && parseErr == nil {
		dialer := &net.Dialer{}
		// 产品（service_id）来自构建配置：多产品部署下客户端要把自己的产品
		// 写进证明载荷，服务端据此校验挑战。
		client, err := license.NewOAuthClientForProduct(config.Issuer, config.ClientID, config.Product, dialer.DialContext)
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

// licenseRejectionReason 把包裹后的许可拒绝原因摘出来：ErrDesktopLicense 的错误
// 形如「invalid Connect Hub runtime license：<具体原因>」，界面上只留冒号后半句。
func licenseRejectionReason(err error) string {
	text := err.Error()
	if marker := strings.Index(text, "："); marker >= 0 {
		return text[marker+len("："):]
	}
	return text
}

// shortDeviceID 只留前 8 位：日志里要能和网页/审计里的设备对上，但不该整段
// UUID 反复刷屏。
func shortDeviceID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	if id == "" {
		return "-"
	}
	return id
}

// describeDesktopError 把一次授权失败整理成一行可对照的日志：错误码与状态码是唯一
// 能把界面文案和服务端实际响应对上号的信息。
func describeDesktopError(err error) string {
	if err == nil {
		return ""
	}
	var response *license.DesktopAPIError
	if errors.As(err, &response) {
		code := response.Code
		if code == "" {
			code = "-"
		}
		return fmt.Sprintf("%v（status=%d code=%s）", err, response.Status, code)
	}
	return err.Error()
}

// logf 允许没有接日志器（测试、开发构建），调用点不必到处判空。
func (auth *desktopAuthorization) logf(format string, args ...any) {
	if auth.logger == nil {
		return
	}
	auth.logger(format, args...)
}

// logOnce 按 key 去重落盘：同一条信息反复写会把真正有用的那几行埋掉。
func (auth *desktopAuthorization) logOnce(key, line string) {
	if auth.logger == nil || line == "" {
		return
	}
	auth.logMu.Lock()
	if auth.lastLogKey == key {
		auth.logMu.Unlock()
		return
	}
	auth.lastLogKey = key
	auth.logMu.Unlock()
	auth.logf("%s", line)
}

// logFailure 只在失败内容变化时落盘：运行会话每 10 秒重试一次，同样的失败写满
// 日志反而淹没真正有用的那一条。去重只看「阶段 + 原因」，运行身份（run/op）只
// 附在日志行里——每次重试都可能换 operation id，不能让它把去重打破。
func (auth *desktopAuthorization) logFailure(stage string, err error, runContext ...string) {
	if auth.logger == nil || err == nil {
		return
	}
	detail := describeDesktopError(err)
	if detail == "" {
		return
	}
	line := strings.TrimSpace(stage + "：" + detail)
	if len(runContext) > 0 {
		if joined := strings.TrimSpace(strings.Join(runContext, " ")); joined != "" {
			line += "（" + joined + "）"
		}
	}
	auth.logOnce(stage+"|"+detail, line)
}

type desktopAuthResult struct {
	identity *license.DesktopIdentity
	run      *license.DesktopRun
	device   license.DesktopDevice
	retry    time.Duration
	err      error
}

func (auth *desktopAuthorization) check(ctx context.Context, identity *license.DesktopIdentity, login, reapply bool) desktopAuthResult {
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
		if err != nil && !errors.Is(err, store.ErrSecretNotPersisted) {
			result.err = err
			return result
		}
	} else if err := result.identity.RetryPersistence(); err != nil && !errors.Is(err, store.ErrSecretNotPersisted) {
		result.err = err
		return result
	}
	name, _ := os.Hostname()
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 80 || strings.ContainsFunc(name, func(character rune) bool { return character < 0x20 || character == 0x7f }) {
		name = appName
	}
	device, key, retry, err := result.identity.EnsureDevice(ctx, name, reapply)
	result.device, result.retry, result.err = device, retry, err
	if err != nil && !login && !reapply && ctx.Err() == nil {
		result.run, result.err = license.RestoreDesktopRun(result.identity, auth.config, err)
	}
	if err == nil && device.State == "approved" && !device.Paused && ctx.Err() == nil {
		result.run, result.err = license.NewDesktopRun(result.identity, auth.config.Trust, device, key, auth.config.Build)
	}
	return result
}

func (auth *desktopAuthorization) loop(transition func(license.DesktopRunState), redraw func()) {
	defer close(auth.done)
	if auth.client == nil {
		return
	}
	// 第一行就把「这个二进制在跟谁说话」写清楚：issuer/clientId/build 与
	// npm run license:key 的检查结果对照，能立刻排除打包配置问题。
	auth.logf("授权配置：issuer=%s clientId=%s build=%d", auth.config.Issuer, auth.config.ClientID, auth.config.Build)
	ticker := time.NewTicker(desktopAuthTick)
	defer ticker.Stop()
	var identity *license.DesktopIdentity
	var run *license.DesktopRun
	var lastDeviceLine string
	var pending <-chan desktopAuthResult
	var cancelJob context.CancelFunc
	var next time.Time
	var retryAfter time.Time
	var pollRun bool
	var occupiedRun string
	var signOut bool
	var cancelledLogin bool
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
			auth.logf("许可状态：%s → %s（%s）", previous.state, view.state, view.message)
		}
		// 入口按钮自己出现又自己消失，是最容易让人困惑的一类变化；记下它和当时的说明。
		if previous.canLogin != view.canLogin || previous.canTakeover != view.canTakeover {
			auth.logf("授权入口：登录=%v 接管=%v（%s）", view.canLogin, view.canTakeover, view.message)
		}
		redraw()
	}
	start := func(login, update, reapply bool) {
		job, cancel := context.WithCancel(auth.ctx)
		cancelJob = cancel
		result := make(chan desktopAuthResult, 1)
		pending = result
		if update {
			view.canRetry = false
			publish()
		} else {
			view.busy, view.canLogin, view.canRetry = true, false, false
			if login {
				view.message, view.requestCode = "请在浏览器中完成登录。", ""
				view.canSignOut, view.signingIn = true, true
			}
			publish()
		}
		go func(current *license.DesktopRun, account *license.DesktopIdentity) {
			if update {
				result <- desktopAuthResult{identity: account, run: current, err: current.Update(job)}
				return
			}
			result <- auth.check(job, account, login, reapply)
		}(run, identity)
	}
	logout := func(cancelledLogin bool) {
		// 先切到锁定态，再在后台释放：跨区一次释放请求要 1–3 秒，用户点「退出授权」
		// 不该盯着转圈；超时也不影响本地立即停业务。
		released := run
		run = nil
		auth.live.Store(nil)
		if released != nil {
			go func() {
				if err := closeDesktopRun(released); err != nil {
					auth.logf("释放运行许可失败：%s", describeDesktopError(err))
				}
			}()
		}
		message := "请登录并申请此设备的使用权限。"
		if cancelledLogin {
			message = "已取消登录，可重新在浏览器中登录。"
		}
		view = desktopAuthView{state: license.DesktopRunLocked, message: message, canLogin: true}
		if identity != nil && identity.Forget() != nil {
			view.message = "系统凭据库暂时无法删除登录记录。请解锁凭据库后重试退出授权。"
			view.canLogin, view.canSignOut = false, true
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
		if !stateChanged && !featuresChanged && runView.Deadline.Equal(view.deadline) {
			return
		}
		observedFeatures = slices.Clone(runView.Features)
		state := runView.State
		view.state = state
		view.deadline = runView.Deadline
		switch state {
		case license.DesktopRunActive:
			auth.logf("许可生效：%s 截止=%s（剩余 %s）features=%v", run.Describe(),
				runView.Deadline.Format(time.RFC3339), time.Until(runView.Deadline).Round(time.Minute), runView.Features)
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
	start(false, false, false)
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
			if err := closeDesktopRun(run); err != nil {
				auth.logf("释放运行许可失败：%s", describeDesktopError(err))
			} else if run != nil {
				auth.logf("已释放运行许可：%s", run.Describe())
			}
			if signOut && identity != nil {
				_ = identity.Forget()
			}
			return
		case action := <-auth.actions:
			switch action {
			case desktopAuthLogin:
				if pending == nil && view.canLogin {
					auth.logf("用户动作：在浏览器中登录")
					auth.autoTakeoverTried = false
					start(true, false, true)
				}
			case desktopAuthRetry:
				if pending != nil || !view.canRetry || time.Now().Before(retryAfter) {
					continue
				}
				auth.logf("用户动作：检查授权")
				if run != nil {
					run.RequestRefresh()
					start(false, true, false)
				} else {
					start(false, false, true)
				}
			case desktopAuthTakeover:
				if pending != nil || run == nil || !view.canTakeover || time.Now().Before(retryAfter) {
					continue
				}
				// 先设标志再记录：Describe() 读的是 request.Takeover，日志里
				// 出现 takeover=false 会让人以为这次点击没生效。
				run.AllowTakeover(occupiedRun)
				auth.logf("用户动作：在这台机器上继续（接管残留会话）%s", run.Describe())
				view.canTakeover, view.message = false, "正在接管这台设备的运行会话…"
				publish()
				start(false, true, false)
			case desktopAuthResetDevice:
				if pending != nil || identity == nil || run != nil || !view.canResetDevice {
					continue
				}
				if err := identity.ForgetDevice(); err != nil {
					view.message = "无法删除本机的设备身份。请确认系统凭据库已解锁后重试。"
					view.canResetDevice = true
					publish()
					continue
				}
				auth.logf("用户动作：重置设备身份")
				view.message, view.requestCode = "正在用新的设备身份重新提交申请…", ""
				view.canResetDevice = false
				publish()
				start(false, false, true)
			case desktopAuthSignOut:
				if !view.canSignOut {
					continue
				}
				// 登录流程还没结束时，这个按钮其实是「取消登录」。
				cancelledLogin = view.signingIn
				if cancelledLogin {
					auth.logf("用户动作：取消登录")
				} else {
					auth.logf("用户动作：退出授权")
				}
				signOut, next = true, time.Time{}
				state := license.DesktopRunLocked
				if run != nil {
					run.Revoke()
					state = license.DesktopRunRevoking
				}
				message := "正在退出授权…"
				if cancelledLogin {
					message = "正在取消登录…"
				}
				view = desktopAuthView{state: state, message: message, busy: true}
				if run != nil {
					run.Lock()
				}
				if pending != nil {
					cancelJob()
				}
				publish()
				if pending == nil {
					logout(cancelledLogin)
				}
			}
		case result := <-pending:
			cancelJob()
			pending, identity, run = nil, result.identity, result.run
			if result.device.ID != "" {
				line := fmt.Sprintf("id=%s state=%s requestCode=%s", shortDeviceID(result.device.ID),
					result.device.State, result.device.RequestCode)
				if line != lastDeviceLine {
					lastDeviceLine = line
					auth.logf("设备：%s", line)
				}
			}
			auth.live.Store(run)
			if signOut {
				logout(cancelledLogin)
				continue
			}
			view.busy = false
			view.signingIn = false
			view.canSignOut = identity != nil && identity.Current().Subject != ""
			retryAfter = time.Now().Add(result.retry)
			var response *license.DesktopAPIError
			if errors.As(result.err, &response) && response.RetryAfter > result.retry {
				retryAfter = time.Now().Add(response.RetryAfter)
			}
			autoTook := false
			if run != nil {
				observe()
				pollRun = retryableDesktopError(result.err)
				view.canTakeover = false
				occupiedRun = occupiedRunID(result.err)
				// 静默换身份：服务端回收了这个 run（常见于上次退出的释放请求成功、
				// 响应丢了），客户端换新身份立刻重试，界面不用掉回锁定态。
				if result.err != nil && view.state != license.DesktopRunLocked {
					var stale *license.DesktopAPIError
					if errors.As(result.err, &stale) && (stale.Code == "desktop_run_stale" || stale.Code == "desktop_run_expired") {
						auth.logf("运行许可身份已被服务端回收（%s），已换新身份重试，界面保持运行", stale.Code)
					}
				}
				if view.state == license.DesktopRunLocked && result.err != nil {
					auth.logFailure("运行许可检查失败", result.err, run.Describe())
					autoTook = auth.tryAutoTakeover(run, result.err)
					if autoTook {
						view.message = "上次本机会话未正常结束，正在自动接管…"
						view.canTakeover = false
					} else {
						view.message = desktopAuthError(result.err)
						view.canTakeover = takeoverOffered(result.err)
					}
				}
				needsLogin := errors.Is(result.err, license.ErrOAuthRefresh) || errors.Is(result.err, license.ErrOAuthIdentity) ||
					(view.state == license.DesktopRunLocked && errors.Is(result.err, license.ErrOAuthRefreshUncertain))
				if needsLogin {
					run.Lock()
					run = nil
					auth.live.Store(nil)
					view.canLogin, view.canRetry = true, false
				} else if response != nil && (response.Code == "desktop_device_revoked" || response.Code == "desktop_device_unapproved" || response.Code == "desktop_binding_stale") {
					// 运行许可已经失效：丢掉当前 run 并立即重查设备状态。
					// 这里没有真实设备信息（update 任务的 result.device 是零值），
					// 所以只给错误文案，设备视图交给紧接着的补查填。
					run.Lock()
					run = nil
					auth.live.Store(nil)
					view.message = desktopAuthError(result.err)
					view.canTakeover, view.canRetry = false, false
					next = time.Now()
				} else {
					view.canRetry = !autoTook
				}
			} else {
				if result.err != nil {
					if errors.Is(result.err, license.ErrOAuthRefresh) || errors.Is(result.err, license.ErrOAuthIdentity) {
						// 冷启动本来就没有凭据：这是预期状态，记成「失败」会误导排查。
						auth.logOnce("pre-login", "尚未登录：等待在浏览器中完成授权")
					} else {
						auth.logFailure("设备授权检查失败", result.err)
					}
				}
				view = desktopDeviceView(result, view.canSignOut)
				next = time.Time{}
				if !view.canLogin && view.canRetry && view.autoRetry {
					next = time.Now().Add(max(desktopApprovalPoll, result.retry))
				}
			}
			view.pendingSave = identity != nil && identity.PersistencePending()
			publish()
			if autoTook {
				run.AllowTakeover(occupiedRun)
				start(false, true, false)
			}
		case now := <-ticker.C:
			observe()
			if pending == nil && !now.Before(retryAfter) {
				if run != nil && pollRun && !now.Before(run.View().NextAttempt) {
					start(false, true, false)
				} else if run == nil && !next.IsZero() && !now.Before(next) {
					start(false, false, false)
				}
			}
		}
	}
}

func closeDesktopRun(run *license.DesktopRun) error {
	if run == nil {
		return nil
	}
	// 释放是一次跨区写请求（TLS + D1，实测 1-3 秒）。原来给 1.5 秒，
	// 退出时几乎必然超时 → 服务端会话继续有效 → 下次启动被判成
	// desktop_run_occupied「另一台机器在运行」。给到 shutdown 等待窗口的一半。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return run.Close(ctx)
}

func desktopDeviceView(result desktopAuthResult, signedIn bool) desktopAuthView {
	view := desktopAuthView{state: license.DesktopRunLocked, requestCode: result.device.RequestCode, canSignOut: signedIn, canRetry: true, autoRetry: true}
	switch {
	case !signedIn && errors.Is(result.err, license.ErrOAuthRefresh):
		view.message = "请登录并申请此设备的使用权限。"
		view.canLogin, view.canRetry = true, false
	case result.err != nil:
		view.message = desktopAuthError(result.err)
		view.autoRetry = retryableDesktopError(result.err)
		var response *license.DesktopAPIError
		if errors.As(result.err, &response) && response.Code == "desktop_device_owned" {
			view.message = "此设备的密钥已属于另一个账号。可点『重置此设备身份』重新申请，或换回原账号登录。"
			view.canResetDevice = true
		}
		if response != nil && response.Code == "desktop_device_revoked" {
			view.canResetDevice = true
		}
		view.canLogin = !signedIn || errors.Is(result.err, license.ErrOAuthRefresh) || errors.Is(result.err, license.ErrOAuthRefreshUncertain)
		switch {
		case view.canResetDevice:
			// 自定义文案已经给出下一步，不再追加。
		case view.canLogin:
			// 没有可用凭据：后台重试只会再返回“请登录”，不如让用户直接重来。
			view.autoRetry = false
			view.message += "请点『在浏览器中登录』重试。"
		case view.autoRetry:
			view.message += "稍后会自动重试。"
		}
	case result.device.State == "pending":
		view.message = "此设备等待审批。到网页个人中心用申请码换绑，或等管理员批准后自动继续。"
	case result.device.State == "unbound":
		view.message = "此设备已解绑。如需继续使用，请点『检查授权』重新申请。"
		view.autoRetry = false
	case result.device.State == "revoked":
		view.message = desktopDeviceRevokedMessage
		view.canResetDevice = true
		view.autoRetry = false
	case result.device.Paused:
		view.message = desktopDevicePausedMessage
		view.autoRetry = false
	default:
		view.message = "正在检查运行许可…"
	}
	return view
}

// occupiedRunID 取服务端报的「占用者」run_id。run_id 每次进程启动重新生成，
// 只在本机凭据库里有记录，因此它能区分「上次没退干净」与「另一台机器」。
func occupiedRunID(err error) string {
	var response *license.DesktopAPIError
	if !errors.As(err, &response) || len(response.Details) == 0 {
		return ""
	}
	var details struct {
		RunID string `json:"runId"`
	}
	if json.Unmarshal(response.Details, &details) != nil {
		return ""
	}
	return details.RunID
}

// tryAutoTakeover 判断这次 desktop_run_occupied 是不是本机上一次的运行会话：
// 是就直接接管，不再让用户点「在这台机器上继续」。退出时的释放请求是跨区写，
// 超时/强杀都会留下这种会话，让用户分辨只会造成误解。
func (auth *desktopAuthorization) tryAutoTakeover(run *license.DesktopRun, err error) bool {
	if auth.autoTakeoverTried {
		return false
	}
	occupied := occupiedRunID(err)
	last := run.LastRunID()
	if occupied == "" || last == "" || occupied != last {
		return false
	}
	auth.autoTakeoverTried = true
	auth.logf("上次本机会话未正常结束（run=%s），自动接管", shortDeviceID(occupied))
	return true
}

// takeoverOffered 判断是否该给用户「在这台机器上继续」的入口：只有服务端明确
// 报告同设备上已有运行会话时才有意义。
func takeoverOffered(err error) bool {
	var response *license.DesktopAPIError
	return errors.As(err, &response) && response.Code == "desktop_run_occupied" && occupiedRunID(err) != ""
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
		"desktop_feature_denied", "desktop_service_denied", "desktop_build_unsupported", "desktop_run_occupied",
		"desktop_device_owned", "desktop_device_revoked", "desktop_device_unapproved", "desktop_pending_limit":
		return false
	}
	return true
}

const desktopDeviceRevokedMessage = "此设备的授权已被撤销。请联系管理员解除撤销，或重置设备身份后重新申请。"
const desktopDevicePausedMessage = "此设备已暂停。请打开『管理我的设备』，验证身份并恢复设备，然后点『检查授权』。"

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
	case errors.Is(err, context.DeadlineExceeded):
		// 跨区链路慢、或刚断开 VPN 后系统代理/虚拟网卡还没恢复，都会表现成超时。
		// 只说清楚现象；「会不会自动重试」由视图层按当前状态决定，避免文案与
		// 实际行为不一致（没有凭据时后台重试只会再返回“请登录”）。
		return "与授权服务器的通信超时（网络较慢，或刚断开 VPN 后系统代理/虚拟网卡尚未恢复）。"
	case errors.Is(err, license.ErrDesktopLicense):
		// 验签、issuer 或 claims 与本机配置对不上。这不是网络问题，把「请检查
		// 网络连接」换成能指向根本原因的文案，否则只会让人反复重试。
		return "运行许可未通过本机校验：" + licenseRejectionReason(err) + "。详情已写入 app.log。"
	case errors.Is(err, license.ErrDesktopRuntime):
		return "服务端响应与预期不一致（challenge 或许可格式不符）。" +
			"通常是客户端与服务端的协议/打包配置不匹配；详情已写入 app.log。"
	case errors.As(err, &response):
		switch response.Code {
		case "desktop_device_paused":
			return desktopDevicePausedMessage
		case "desktop_device_revoked":
			return desktopDeviceRevokedMessage
		case "desktop_device_unapproved", "desktop_binding_stale":
			return "此设备的绑定状态已变化。点『检查授权』查看当前状态或重新申请。"
		case "desktop_feature_denied", "desktop_service_denied":
			return "此账号没有桌面使用权限。请联系管理员开通，然后点『检查授权』。"
		case "desktop_build_unsupported":
			return "此版本已停止授权。请安装新版 Connect Hub。"
		case "desktop_pending_limit":
			return "待审批的设备申请过多。请先在网页「我的设备」处理已有申请，或联系管理员。"
		case "desktop_run_occupied":
			// 常见的是「本机上次没退干净」（释放请求超时、强杀、崩溃），说成
			// 「另一台机器」会让人以为设备被人抢用。带上旧会话时间线，让人能判断。
			return "此设备已有运行会话" + desktopRunOccupiedDetail(response) +
				"。若那是上次异常退出的实例，可以点『在这台机器上继续』接管。"
		case "desktop_device_limit":
			return "此账号的桌面设备名额已满" + desktopDeviceLimitDetail(response) +
				"。请在『管理我的设备』解绑一台旧设备，或联系管理员提高额度，再点『检查授权』。"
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

// desktopRunOccupiedDetail 把旧会话的开始与截止时间拼进提示：用户看到时间点就能
// 判断「这是我刚才那次」还是「确实有人在用」。
func desktopRunOccupiedDetail(response *license.DesktopAPIError) string {
	if response == nil || len(response.Details) == 0 {
		return ""
	}
	var details struct {
		StartedAt   string `json:"startedAt"`
		LeasedUntil int64  `json:"leasedUntil"`
	}
	if json.Unmarshal(response.Details, &details) != nil {
		return ""
	}
	until := ""
	if details.LeasedUntil > 0 {
		until = time.Unix(details.LeasedUntil, 0).Format("15:04")
	}
	started := ""
	if parsed, err := time.Parse(time.RFC3339, details.StartedAt); err == nil {
		// 只给时分时，"开始于 14:06" 会被误读成今天的未来时间；跨天要带日期。
		local := parsed.Local()
		now := time.Now()
		switch {
		case local.Format("2006-01-02") == now.Format("2006-01-02"):
			started = local.Format("15:04")
		case local.Format("2006-01-02") == now.AddDate(0, 0, -1).Format("2006-01-02"):
			started = "昨天 " + local.Format("15:04")
		default:
			started = local.Format("01-02 15:04")
		}
	}
	switch {
	case started != "" && until != "":
		return "（开始于 " + started + "，许可至 " + until + "）"
	case until != "":
		return "（许可至 " + until + "）"
	default:
		return ""
	}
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
