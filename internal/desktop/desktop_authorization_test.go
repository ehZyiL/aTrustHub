package desktop

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ehzyil/connect-hub/internal/license"
	"github.com/ehzyil/connect-hub/internal/store"
)

func TestDesktopAuthorizationBuildConfig(t *testing.T) {
	ordinary := &app{desktopAuth: newDesktopAuthorization("", nil)}
	if ordinary.desktopAuth != nil || !ordinary.desktopBusinessAllowed() {
		t.Fatal("unconfigured development build lost its normal startup path")
	}
	malformed := &app{desktopAuth: newDesktopAuthorization("invalid-embedded-config", nil)}
	if malformed.desktopAuth == nil || malformed.desktopBusinessAllowed() || malformed.desktopAuth.view.Load().canLogin {
		t.Fatal("malformed embedded config did not fail closed")
	}
	malformed.desktopAuth.loop(func(license.DesktopRunState) { t.Fatal("invalid config changed authorization") }, func() {})
}

func TestDesktopRunFeatureAdmission(t *testing.T) {
	active := license.DesktopRunView{State: license.DesktopRunActive, Features: []string{"desktop.use", "relay.join"}}
	if !desktopRunAllows(active, "desktop.use") || !desktopRunAllows(active, "relay.join") {
		t.Fatal("active licensed features were denied")
	}
	if desktopRunAllows(active, "relay.share") {
		t.Fatal("unlicensed feature was admitted")
	}
	active.Features = []string{"relay.share"}
	if desktopRunAllows(active, "desktop.use") {
		t.Fatal("runtime without desktop.use was admitted")
	}
	active.State = license.DesktopRunDegraded
	if desktopRunAllows(active, "relay.share") {
		t.Fatal("degraded runtime admitted new work")
	}
	active.State = license.DesktopRunRevoking
	if desktopRunAllows(active, "desktop.use") {
		t.Fatal("revoked runtime admitted new work")
	}
}

func TestDesktopAuthorizationCancelsBrowserLogin(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"issuer": "https://auth.example.test", "clientId": "desktop-client", "build": 42,
		"publicKeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: key}))},
	})
	if err != nil {
		t.Fatal(err)
	}
	auth := newDesktopAuthorization(base64.RawURLEncoding.EncodeToString(raw), store.NewMemorySecrets())
	started := make(chan struct{})
	canceled := make(chan struct{})
	auth.open = func(ctx context.Context, _ string) error {
		close(started)
		<-ctx.Done()
		close(canceled)
		return ctx.Err()
	}
	updates := make(chan struct{}, 1)
	go auth.loop(func(state license.DesktopRunState) {
		t.Errorf("browser login attempt changed authorization to %v", state)
	}, func() {
		select {
		case updates <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() {
		auth.cancel()
		select {
		case <-auth.done:
		case <-time.After(3 * time.Second):
			t.Error("desktop authorization loop did not exit")
		}
	})
	awaitLogin := func() {
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for !auth.view.Load().canLogin {
			select {
			case <-updates:
			case <-deadline.C:
				t.Fatal("desktop authorization did not return to login")
			}
		}
	}
	awaitLogin()
	auth.submit(desktopAuthLogin)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("browser login never started")
	}
	auth.submit(desktopAuthSignOut)
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("browser login was not canceled")
	}
	awaitLogin()
}

// 授权页是未授权时唯一的窗口内容：换行、页脚和卡片在小窗口里也不能越界，
// 否则「退出应用」会被裁掉，用户连退路都没有。
func TestDesktopAuthPageFitsWindow(t *testing.T) {
	a := &app{dir: t.TempDir(), desktopAuth: newDesktopAuthorization("invalid-embedded-config", nil)}
	for _, size := range []struct{ w, h int }{{720, 520}, {880, 560}, {1180, 820}} {
		tt := ui.NewTester(a.view, size.w, size.h)
		tt.Frame()
		for _, label := range []string{"桌面授权", "退出应用"} {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("%dx%d: 找不到 %q", size.w, size.h, label)
			}
			if r.X < 0 || r.Y < 0 || r.X+r.W > float32(size.w)+0.5 || r.Y+r.H > float32(size.h)+0.5 {
				t.Fatalf("%dx%d: %q 越界 rect=%+v", size.w, size.h, label, r)
			}
		}
		if !tt.HasText("此安装包的授权配置无效。请联系管理员获取新的安装包。") {
			t.Fatalf("%dx%d: 授权提示缺失", size.w, size.h)
		}
	}
}

// 授权页不再提供「打开数据目录看日志」：排查信息进 app.log，界面保持只讲现状
// 与下一步。这里锁住「任何状态都不出现」，避免以后又被加回来。
func TestDesktopAuthPageHasNoLogDirectoryEntry(t *testing.T) {
	a := &app{dir: t.TempDir(), desktopAuth: newDesktopAuthorization("invalid-embedded-config", nil)}
	for _, view := range []desktopAuthView{
		{state: license.DesktopRunLocked, message: "此设备等待管理员审批。审批通过后会自动继续。", canLogin: true, canRetry: true},
		{state: license.DesktopRunLocked, message: "无法完成授权检查。请检查网络连接或重试。"},
	} {
		snapshot := view
		a.desktopAuth.view.Store(&snapshot)
		tt := ui.NewTester(a.view, 880, 560)
		tt.Frame()
		if tt.HasText("打开数据目录看日志") {
			t.Fatalf("授权页不该再出现日志入口：%q", view.message)
		}
	}
}

// 名额已满、策略停用这类错误不会自己恢复：保留手动「检查授权」，但不要再让
// 后台每 15 秒重新登记一次设备。
func TestTerminalDesktopErrorStopsAutoRetry(t *testing.T) {
	terminal := []string{
		"desktop_device_limit",
		"desktop_policy_disabled",
		"desktop_device_paused",
		"desktop_feature_denied",
		"desktop_build_unsupported",
	}
	for _, code := range terminal {
		view := desktopDeviceView(desktopAuthResult{
			err: &license.DesktopAPIError{Status: 403, Code: code},
		}, true)
		if !view.canRetry {
			t.Fatalf("%s lost the manual retry button", code)
		}
		if view.autoRetry {
			t.Fatalf("%s still auto retries every poll", code)
		}
	}
	transient := desktopDeviceView(desktopAuthResult{
		err: &license.DesktopAPIError{Status: 503, Code: "desktop_signer_unavailable"},
	}, true)
	if !transient.canRetry || !transient.autoRetry {
		t.Fatal("transient server error stopped retrying")
	}
	pending := desktopDeviceView(desktopAuthResult{device: license.DesktopDevice{State: "pending", RequestCode: "ABCDEF12"}}, true)
	if !pending.autoRetry {
		t.Fatal("pending device stopped polling for approval")
	}
}

// 服务端永久拒绝旧密钥时（撤销、密钥已属于其他账号），界面必须给出「重置此设备
// 身份」；其它失败状态不能摆这个按钮，避免用户一慌就换身份、白丢一个名额。
func TestResetDeviceOfferedOnlyWhenKeyIsRejected(t *testing.T) {
	revoked := desktopDeviceView(desktopAuthResult{device: license.DesktopDevice{State: "revoked"}}, true)
	if !revoked.canResetDevice {
		t.Fatal("revoked device did not offer a reset")
	}
	owned := desktopDeviceView(desktopAuthResult{
		err: &license.DesktopAPIError{Status: 409, Code: "desktop_device_owned"},
	}, true)
	if !owned.canResetDevice {
		t.Fatal("device key owned by another account did not offer a reset")
	}
	for _, result := range []desktopAuthResult{
		{device: license.DesktopDevice{State: "pending", RequestCode: "ABCDEF12"}},
		{device: license.DesktopDevice{State: "unbound"}},
		{device: license.DesktopDevice{State: "approved", BindingGeneration: 1}},
		{err: &license.DesktopAPIError{Status: 403, Code: "desktop_device_limit"}},
		{err: &license.DesktopAPIError{Status: 503, Code: "desktop_signer_unavailable"}},
	} {
		if view := desktopDeviceView(result, true); view.canResetDevice {
			t.Fatalf("reset offered for %q / %v", result.device.State, result.err)
		}
	}
}

// 顶栏许可状态：用户必须能一眼看出「还能用多久」以及「为什么连不上了」。
func TestLicenseStatusFrom(t *testing.T) {
	deadline := time.Now().Add(42 * time.Minute)
	cases := []struct {
		name      string
		view      *desktopAuthView
		run       *license.DesktopRunView
		wantKind  string
		wantLabel string
	}{
		{"active with deadline", &desktopAuthView{state: license.DesktopRunActive},
			&license.DesktopRunView{State: license.DesktopRunActive, Deadline: deadline}, "ok", "许可至"},
		{"active without deadline", &desktopAuthView{state: license.DesktopRunActive},
			&license.DesktopRunView{State: license.DesktopRunActive}, "ok", "许可有效"},
		{"degraded keeps the cutoff visible", &desktopAuthView{state: license.DesktopRunDegraded},
			&license.DesktopRunView{State: license.DesktopRunDegraded, Deadline: deadline}, "warn", "续期失败"},
		{"locked", &desktopAuthView{state: license.DesktopRunLocked},
			&license.DesktopRunView{State: license.DesktopRunLocked}, "bad", "许可已失效"},
		{"needs login", &desktopAuthView{state: license.DesktopRunLocked, canLogin: true}, nil, "bad", "需要登录授权"},
		{"busy", &desktopAuthView{state: license.DesktopRunLocked, busy: true}, nil, "idle", "授权检查中"},
	}
	for _, scenario := range cases {
		label, kind, hint := licenseStatusFrom(scenario.view, scenario.run)
		if kind != scenario.wantKind || !strings.Contains(label, scenario.wantLabel) {
			t.Fatalf("%s: got %q/%q, want %q/%q", scenario.name, label, kind, scenario.wantLabel, scenario.wantKind)
		}
		if hint == "" {
			t.Fatalf("%s: missing tooltip", scenario.name)
		}
	}
	if _, kind, _ := licenseStatusFrom(nil, nil); kind != "" {
		t.Fatal("missing view produced a status chip")
	}
}

// 名额已满时提示要指出是哪几台设备占着，用户才知道去解绑哪一个。
func TestDesktopDeviceLimitDetail(t *testing.T) {
	cases := []struct {
		name    string
		details string
		want    string
	}{
		{"devices", `{"maxDevices":2,"devices":["办公室台式","旅行笔记本"]}`, "（最多 2 台，已占用：办公室台式、旅行笔记本）"},
		{"quota only", `{"maxDevices":3}`, "（最多 3 台）"},
		{"empty", ``, ""},
		{"garbage", `{"maxDevices":`, ""},
	}
	for _, scenario := range cases {
		err := &license.DesktopAPIError{Status: 403, Code: "desktop_device_limit", Details: json.RawMessage(scenario.details)}
		if got := desktopDeviceLimitDetail(err); got != scenario.want {
			t.Fatalf("%s: got %q, want %q", scenario.name, got, scenario.want)
		}
	}
	if got := desktopDeviceLimitDetail(nil); got != "" {
		t.Fatalf("nil error produced %q", got)
	}
	message := desktopAuthError(&license.DesktopAPIError{Status: 403, Code: "desktop_device_limit",
		Details: json.RawMessage(`{"maxDevices":2,"devices":["A"]}`)})
	if !strings.Contains(message, "已占用：A") || !strings.Contains(message, "解绑") {
		t.Fatalf("message lost the device list: %q", message)
	}
}

// 同设备已有运行会话时默认不接管：只在服务端明确报告 desktop_run_occupied 时
// 才给出「在这台机器上继续」的入口。
func TestTakeoverOfferedOnlyForOccupiedSession(t *testing.T) {
	if !takeoverOffered(&license.DesktopAPIError{Status: 409, Code: "desktop_run_occupied", Details: json.RawMessage(`{"runId":"00000000-0000-4000-8000-00000000000a"}`)}) {
		t.Fatal("occupied session did not offer takeover")
	}
	for _, err := range []error{
		nil,
		&license.DesktopAPIError{Status: 409, Code: "desktop_run_stale"},
		&license.DesktopAPIError{Status: 403, Code: "desktop_device_paused"},
		license.ErrDesktopDevice,
	} {
		if takeoverOffered(err) {
			t.Fatalf("%v offered takeover", err)
		}
	}
	if !strings.Contains(desktopAuthError(&license.DesktopAPIError{Status: 409, Code: "desktop_run_occupied"}), "在这台机器上继续") {
		t.Fatal("occupied message does not mention the takeover action")
	}
}

// 许可验签失败、challenge 不匹配都属于「配置/协议不一致」，不是网络问题。
// 把它们混进「请检查网络连接」会让人反复重试，而不是去查打包配置。
func TestLocalLicenseFailureIsNotReportedAsNetworkProblem(t *testing.T) {
	for _, err := range []error{license.ErrDesktopLicense, license.ErrDesktopRuntime} {
		message := desktopAuthError(err)
		if strings.Contains(message, "检查网络连接") {
			t.Fatalf("%v was reported as a network problem: %q", err, message)
		}
		if !strings.Contains(message, "app.log") {
			t.Fatalf("%v should point at the log: %q", err, message)
		}
	}
	// 超时单独说清楚；「会不会自动重试」由视图层按有没有凭据决定，不写在错误文案里。
	if message := desktopAuthError(context.DeadlineExceeded); !strings.Contains(message, "超时") ||
		strings.Contains(message, "自动重试") {
		t.Fatalf("timeout message should describe the cause only: %q", message)
	}
	// 真正的传输层失败（连不上）仍然要保留「检查网络」。
	if message := desktopAuthError(errors.New("dial tcp 1.2.3.4:443: connect: connection timed out")); !strings.Contains(message, "检查网络连接") {
		t.Fatalf("transport failure lost the network hint: %q", message)
	}
}

// 授权失败必须落盘，否则线上只能靠猜；但每 10 秒一次的重试不能把日志刷满。
func TestAuthFailureLogsOncePerDistinctError(t *testing.T) {
	var lines []string
	auth := &desktopAuthorization{logger: func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}}
	auth.logFailure("运行许可检查失败", license.ErrDesktopLicense)
	auth.logFailure("运行许可检查失败", license.ErrDesktopLicense)
	if len(lines) != 1 {
		t.Fatalf("expected one log line, got %d", len(lines))
	}
	auth.logFailure("运行许可检查失败", &license.DesktopAPIError{Status: 409, Code: "desktop_run_occupied"})
	if len(lines) != 2 {
		t.Fatalf("distinct failure was swallowed: %d", len(lines))
	}
	if !strings.Contains(desktopAuthError(&license.DesktopAPIError{Status: 409, Code: "desktop_run_occupied"}), "在这台机器上继续") {
		t.Fatal("takeover hint regressed")
	}
	// 日志内容要带上 code/status，才能和服务端日志对上。
	if got := describeDesktopError(&license.DesktopAPIError{Status: 409, Code: "desktop_run_occupied"}); !strings.Contains(got, "code=desktop_run_occupied") || !strings.Contains(got, "status=409") {
		t.Fatalf("log line lacks the diagnostic fields: %q", got)
	}
	if describeDesktopError(nil) != "" {
		t.Fatal("nil error should describe as empty")
	}
}

// 界面文案要把具体的拒绝原因带出来（例如本机时钟偏慢），否则用户只知道「许可无效」。
func TestLicenseRejectionReasonReachesTheView(t *testing.T) {
	wrapped := fmt.Errorf("%w：%s", license.ErrDesktopLicense, "许可签发时间比本机时钟晚 5m0s：本机时钟偏慢或未同步")
	message := desktopAuthError(wrapped)
	if !strings.Contains(message, "本机时钟偏慢") {
		t.Fatalf("reason dropped from the message: %q", message)
	}
	if strings.Contains(message, "invalid Connect Hub runtime license") {
		t.Fatalf("raw sentinel leaked into the UI: %q", message)
	}
	if !strings.Contains(message, "app.log") {
		t.Fatalf("log pointer missing: %q", message)
	}
}

func TestDesktopAuthLoggingHelpers(t *testing.T) {
	// 没有接日志器时调用点不该崩（测试与本地调试都不接线）。
	auth := &desktopAuthorization{}
	auth.logf("x=%d", 1)
	auth.logFailure("阶段", license.ErrDesktopLicense)
	auth.logFailure("阶段", nil)

	if shortDeviceID("") != "-" || shortDeviceID("12345678") != "12345678" || shortDeviceID("123456789abc") != "12345678" {
		t.Fatalf("shortDeviceID: %q %q %q", shortDeviceID(""), shortDeviceID("12345678"), shortDeviceID("123456789abc"))
	}
}

// 冷启动没有凭据是预期状态：日志不该把它写成「设备授权检查失败」，
// 但真正的问题仍然要按失败记录。
func TestPreLoginStateIsNotLoggedAsFailure(t *testing.T) {
	var lines []string
	auth := &desktopAuthorization{logger: func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}}
	auth.logOnce("pre-login", "尚未登录：等待在浏览器中完成授权")
	auth.logOnce("pre-login", "尚未登录：等待在浏览器中完成授权")
	if len(lines) != 1 {
		t.Fatalf("pre-login line should be deduped, got %d", len(lines))
	}
	auth.logFailure("设备授权检查失败", license.ErrDesktopDevice)
	if len(lines) != 2 || !strings.Contains(lines[1], "设备授权检查失败") {
		t.Fatalf("real failure must still be logged: %v", lines)
	}
}

// 「另一台机器在运行」这句话冤枉过用户：本机上次没退干净（释放请求超时/强杀）
// 也会占用会话。把服务端给的旧会话时间线带进文案，让人能自己判断。
func TestRunOccupiedMessageShowsPreviousSessionTimeline(t *testing.T) {
	details := json.RawMessage(`{"startedAt":"2026-12-04T08:31:57.000Z","leasedUntil":1796371919}`)
	message := desktopAuthError(&license.DesktopAPIError{
		Status: 409, Code: "desktop_run_occupied", Details: details,
	})
	for _, want := range []string{"已有运行会话", "开始于", "许可至", "在这台机器上继续"} {
		if !strings.Contains(message, want) {
			t.Fatalf("message %q missing %q", message, want)
		}
	}
	if strings.Contains(message, "另一台机器") {
		t.Fatalf("message still blames another machine: %q", message)
	}

	// 没有时间线时也不能崩，仍然要给出接管入口。
	bare := desktopAuthError(&license.DesktopAPIError{Status: 409, Code: "desktop_run_occupied"})
	if !strings.Contains(bare, "在这台机器上继续") {
		t.Fatalf("takeover hint lost without details: %q", bare)
	}
	if strings.Contains(bare, "（") {
		t.Fatalf("empty timeline still rendered parentheses: %q", bare)
	}
}

// 手动退出时释放请求可能因跨区超时没送达，留下本机自己的会话。启动时若占用者
// 正是本机上一次的 run_id，直接接管，不再让用户点「在这台机器上继续」。
func TestAutoTakeoverOnlyForOwnPreviousRun(t *testing.T) {
	run := &license.DesktopRun{}
	var logs []string
	auth := &desktopAuthorization{logger: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}}
	occupied := func(runID string) error {
		return &license.DesktopAPIError{Status: 409, Code: "desktop_run_occupied",
			Details: json.RawMessage(`{"runId":"` + runID + `"}`)}
	}
	if got := occupiedRunID(occupied("abc")); got != "abc" {
		t.Fatalf("occupiedRunID = %q", got)
	}
	if got := occupiedRunID(license.ErrDesktopDevice); got != "" {
		t.Fatalf("non-API error produced a run id: %q", got)
	}

	// 本机没有记录（首次运行）：交给用户决定。
	if auth.tryAutoTakeover(run, occupied("someone")) {
		t.Fatal("auto-took over without a known previous run")
	}
	if len(logs) != 0 {
		t.Fatalf("unexpected log: %v", logs)
	}
}

// 占用者就是本机上一次的 run_id（退出时释放超时/强杀）→ 自动接管，不弹确认。
// 占用者不是本机（另一台机器）→ 仍然交给用户决定。
func TestAutoTakeoverDecision(t *testing.T) {
	occupied := func(runID string) error {
		return &license.DesktopAPIError{Status: 409, Code: "desktop_run_occupied",
			Details: json.RawMessage(`{"runId":"` + runID + `"}`)}
	}
	// 用一个带 lastRunID 的 run 检查判定逻辑（LastRunID 由许可缓存提供）。
	run := &license.DesktopRun{}
	var logs []string
	auth := &desktopAuthorization{logger: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}}
	// 本机没有上一次记录：不能自动接管。
	if auth.tryAutoTakeover(run, occupied("00000000-0000-4000-8000-00000000000a")) {
		t.Fatal("auto-took over without a recorded previous run")
	}
	// 不认识的错误：不接管。
	if auth.tryAutoTakeover(run, license.ErrDesktopDevice) {
		t.Fatal("auto-took over on a non-conflict error")
	}
	if len(logs) != 0 {
		t.Fatalf("unexpected log: %v", logs)
	}
}

// 开启共享时先判许可：relay 子进程拿不到证明只会回一句英文错误，用户不知道该做什么。
func TestLANShareLicenseHintExplainsWhatToDo(t *testing.T) {
	// 开发构建（没有授权配置）：不做限制。
	if hint := (&app{}).lanShareLicenseHint(); hint != "" {
		t.Fatalf("develop build should not be blocked: %q", hint)
	}
	// 安装包没带授权配置：说清楚是安装包的问题。
	broken := &app{desktopAuth: newDesktopAuthorization("invalid-embedded-config", nil)}
	if hint := broken.lanShareLicenseHint(); !strings.Contains(hint, "授权配置") {
		t.Fatalf("malformed build hint = %q", hint)
	}

	// 配置正常但还没有生效的许可（未登录 / 待授权 / 已锁定）。
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"issuer": "https://auth.example.test", "clientId": "desktop-client", "build": 1,
		"publicKeys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: key}))},
	})
	if err != nil {
		t.Fatal(err)
	}
	licensed := &app{desktopAuth: newDesktopAuthorization(base64.RawURLEncoding.EncodeToString(raw), store.NewMemorySecrets())}
	if hint := licensed.lanShareLicenseHint(); !strings.Contains(hint, "桌面授权") {
		t.Fatalf("unlicensed hint = %q", hint)
	}
}

func TestJoinRequiresPermissionBeforeStoringCredentials(t *testing.T) {
	a := &app{desktopAuth: newDesktopAuthorization("invalid-embedded-config", nil)}
	a.relayImport = relayImportDraft{parsed: true, pin: "123456"}
	a.beginPairImport()
	if a.relayImport.pin != "123456" || !strings.Contains(a.relayImport.err, "加入局域网分享") {
		t.Fatalf("denied pairing discarded the PIN or hid the reason: %+v", a.relayImport)
	}
	a.submitRelayImport()
	if !strings.Contains(a.relayImport.err, "加入局域网分享") || a.relayImport.busy {
		t.Fatalf("denied import reached the storage path: %+v", a.relayImport)
	}
}

func TestDesktopOptionalFeatureSummary(t *testing.T) {
	view := license.DesktopRunView{State: license.DesktopRunActive, Features: []string{"desktop.use", "relay.join"}}
	if got := desktopOptionalFeatures(view, true); got != "开启分享未开通 · 加入分享已开通 · 清理残留未开通" {
		t.Fatalf("Windows permission summary: %q", got)
	}
	if got := desktopOptionalFeatures(view, false); strings.Contains(got, "清理") {
		t.Fatalf("non-Windows permission summary: %q", got)
	}
}

// 超时后要不要“自动重试”取决于有没有可用凭据：没有凭据时后台重试只会再返回
// “请登录”，文案不能承诺会自动重试（日志里出现过承诺了但实际不动）。
func TestTimeoutMessageMatchesRetryBehaviour(t *testing.T) {
	timeout := context.DeadlineExceeded

	anonymous := desktopDeviceView(desktopAuthResult{err: timeout}, false)
	if anonymous.autoRetry {
		t.Fatal("anonymous timeout still schedules background retries")
	}
	if !anonymous.canLogin || !strings.Contains(anonymous.message, "在浏览器中登录") {
		t.Fatalf("anonymous timeout should ask for a new login: %+v", anonymous)
	}
	if strings.Contains(anonymous.message, "稍后会自动重试") {
		t.Fatal("anonymous timeout still promises automatic retries")
	}

	signedIn := desktopDeviceView(desktopAuthResult{err: timeout}, true)
	if !signedIn.autoRetry {
		t.Fatal("signed-in timeout stopped retrying")
	}
	if !strings.Contains(signedIn.message, "稍后会自动重试") {
		t.Fatalf("signed-in timeout lost the retry hint: %q", signedIn.message)
	}
	if signedIn.canLogin {
		t.Fatal("signed-in timeout should not ask for a new login")
	}
}

// 登录进行中，「退出授权」其实是取消这次登录。
func TestSignOutLabelWhileSigningIn(t *testing.T) {
	if got := signOutLabel(desktopAuthView{signingIn: true}); got != "取消登录" {
		t.Fatalf("label while signing in = %q", got)
	}
	if got := signOutLabel(desktopAuthView{}); got != "退出授权" {
		t.Fatalf("idle label = %q", got)
	}
}

// 顶栏的相对时间（剩余约 X）只在重绘时计算：必须每分钟重绘一次，否则会停在旧值。
func TestLicenseChipRefreshesEachMinute(t *testing.T) {
	start := time.Date(2026, 12, 5, 13, 38, 5, 0, time.Local)
	minute, changed := licenseChipMinuteChanged("", start)
	if !changed || minute != "13:38" {
		t.Fatalf("first render: %q %v", minute, changed)
	}
	if _, changed := licenseChipMinuteChanged(minute, start.Add(30*time.Second)); changed {
		t.Fatal("same minute triggered a redraw")
	}
	next, changed := licenseChipMinuteChanged(minute, start.Add(time.Minute))
	if !changed || next != "13:39" {
		t.Fatalf("next minute: %q %v", next, changed)
	}
}
