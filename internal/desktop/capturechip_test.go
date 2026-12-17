package desktop

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/localapps"
	"github.com/ehzyil/connect-hub/internal/localapps/takeover"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// withATrustPoint 给测试配置加一个 aTrust 接入点：旧全局 TUN 只认 aTrust 会话。
func withATrustPoint(a *app) {
	a.cfg.Points = []model.AccessPoint{{ID: "A", Name: "A", Protocol: model.ProtocolATrust}}
}

// 接管方式是高频切换：点胶囊应当就地展开下拉，而不是跳去设置页。
func TestCaptureChipOpensMenuInPlace(t *testing.T) {
	a := testApp(t)
	withATrustPoint(a)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if err := tt.Click(captureOff); err != nil {
		t.Fatalf("点接管胶囊失败: %v", err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	visible := a.captureModes()
	// 有 aTrust 接入点就意味着全局 TUN 属于支持范围：即使还没登录也要列出来，
	// 让用户点下去得到「还差什么」的提示，而不是默默少一项。
	if supportsElevatedTUN() && !slices.Contains(visible, captureGlobalTUN) {
		t.Fatalf("有 aTrust 接入点时全局 TUN 应当列在下拉里：%v", visible)
	}
	for _, want := range append(slices.Clone(visible), captureSettingsEntry) {
		if !strings.Contains(texts, want) {
			t.Errorf("下拉里缺少 %q；texts = %s", want, texts)
		}
	}
	// 不可用的档位直接隐藏，而不是列出来给人点。
	for _, mode := range allCaptureModes {
		if slices.Contains(visible, mode) {
			continue
		}
		if strings.Contains(texts, mode) {
			t.Errorf("不可用的 %q 不该出现在下拉里；texts = %s", mode, texts)
		}
	}
	if a.settings.open {
		t.Error("点胶囊不该跳到设置页")
	}
	if !a.captureMenuOpen {
		t.Error("点胶囊后下拉应当是展开的")
	}
}

// 在下拉里选一项：菜单收起、页面不动、也不会打开设置页。
func TestCaptureChipPicksModeWithoutLeavingPage(t *testing.T) {
	a := testApp(t)
	withATrustPoint(a)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if err := tt.Click(captureOff); err != nil {
		t.Fatalf("点接管胶囊失败: %v", err)
	}
	tt.Frame()
	// 只点「还开不了」的档位：真正能生效的档位会写系统代理或起 TUN，测试里不碰。
	pick := ""
	for _, mode := range a.captureModes() {
		if mode == a.captureMode() {
			continue
		}
		if reason := a.captureBlocker(mode); reason != "" {
			pick = mode
			break
		}
	}
	if pick == "" {
		t.Skip("当前环境下没有可验证提示的档位")
	}
	if err := tt.Click(pick); err != nil {
		t.Fatalf("点下拉里的 %q 失败: %v", pick, err)
	}
	tt.Frame()
	// view() 把 toast 交给框架后会清空字段；拒绝原因同时写进运行日志。
	if !strings.Contains(tailLog(a.bus.Tail(10)), "未生效") {
		t.Errorf("点 %q 被拒绝时应当给出原因；log = %s", pick, tailLog(a.bus.Tail(10)))
	}
	if a.captureMenuOpen {
		t.Error("选完一项后下拉应当收起")
	}
	if a.settings.open {
		t.Error("就地切换不该进设置页")
	}
	if a.tab != 0 {
		t.Errorf("就地切换不该换页，tab = %d", a.tab)
	}
	// 提示是转瞬即逝的（下一帧就被 view() 消费掉），可查的是运行日志。
	found := ""
	for _, entry := range a.bus.Tail(50) {
		if strings.Contains(entry.Line, "未生效") && strings.Contains(entry.Line, pick) {
			found = entry.Line
		}
	}
	if found == "" {
		t.Errorf("点 %q 被拒绝时应当把原因写进运行日志；日志 = %+v", pick, a.bus.Tail(50))
	}
}

// 没登录时「全局 TUN」仍然列在下拉里，点它要说明缺什么、且不动当前模式。
func TestCaptureMenuPromptsForUnreadyMode(t *testing.T) {
	if !supportsElevatedTUN() {
		t.Skip("当前平台没有全局 TUN 档位")
	}
	a := testApp(t)
	withATrustPoint(a)
	if !slices.Contains(a.captureModes(), captureGlobalTUN) {
		t.Fatalf("有 aTrust 接入点时全局 TUN 应当列出：%v", a.captureModes())
	}
	if reason := a.captureBlocker(captureGlobalTUN); !strings.Contains(reason, "aTrust") {
		t.Fatalf("提示应当说明缺 aTrust 会话，实际 %q", reason)
	}
	a.applyCaptureMode(captureGlobalTUN)
	if a.tunOn.Load() || a.tunWanted.Load() {
		t.Fatalf("前置不足时不该进入 TUN 状态，tunOn=%v tunWanted=%v", a.tunOn.Load(), a.tunWanted.Load())
	}
	if !strings.Contains(a.lastToast(), "aTrust") {
		t.Errorf("预期提示缺少在线 aTrust 接入点，实际 toast=%q", a.lastToast())
	}
}

// 下拉在窄窗口里也不能跑出窗口：靠右的胶囊 + 200px 面板最容易撞边。
func TestCaptureMenuFitsNarrowWindow(t *testing.T) {
	a := testApp(t)
	withATrustPoint(a)
	a.captureMenuOpen = true
	for _, size := range []struct{ w, h int }{{880, 560}, {1120, 780}} {
		tt := ui.NewTester(a.view, size.w, size.h)
		tt.Frame()
		for _, label := range append(slices.Clone(a.captureModes()), captureSettingsEntry) {
			r, ok := tt.Find(label)
			if !ok {
				t.Errorf("%dx%d 找不到 %q", size.w, size.h, label)
				continue
			}
			if r.X < -0.5 || r.Y < -0.5 || r.X+r.W > float32(size.w)+0.5 || r.Y+r.H > float32(size.h)+0.5 {
				t.Errorf("%dx%d 的 %q 越出窗口 rect=%+v", size.w, size.h, label, r)
			}
		}
	}
}

// 接管方式下拉每行都从同一列开始：勾选标记占位一致，文字必须左对齐。
// ButtonBase 默认把内容居中，之前几行文字会随行宽左右飘。
func TestCaptureMenuRowsAreLeftAligned(t *testing.T) {
	a := testApp(t)
	withATrustPoint(a)
	// 让胶囊带上「· 未生效/已生效」后缀：当前档位名和下拉选项同名，
	// 否则 tt.Find 会先命中胶囊上的「不使用」，量到的不是菜单行。
	a.sysProxyOn.Store(true)
	a.captureMenuOpen = true
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	labels := append(slices.Clone(a.captureModes()), captureSettingsEntry)
	var left float32
	for i, label := range labels {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("下拉里找不到 %q；texts = %v", label, tt.Texts())
		}
		if i == 0 {
			left = r.X
			continue
		}
		if math.Abs(float64(r.X-left)) > 0.5 {
			t.Errorf("%q 未与首行左对齐：x=%.1f，首行 x=%.1f", label, r.X, left)
		}
	}
}

// 下拉最后一条和上面的选项同一套样式，但进的是设置页「网络与接管」。
func TestCaptureChipDeepLinkGoesToNetworkSettings(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if err := tt.Click(captureOff); err != nil {
		t.Fatalf("点接管胶囊失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click(captureSettingsEntry); err != nil {
		t.Fatalf("点设置入口失败: %v", err)
	}
	tt.Frame()
	if !a.settings.open {
		t.Fatal("深链接应当打开设置页")
	}
	if a.settings.section != settingNetwork {
		t.Errorf("深链接应当落在「网络与接管」，实际 section = %d", a.settings.section)
	}
	if a.captureMenuOpen {
		t.Error("进设置页后下拉应当收起")
	}
}

// 隐藏一项不能等于「悄悄少了个选项」：原因必须能在运行日志里查到。
func TestHiddenCaptureModesAreLogged(t *testing.T) {
	a := testApp(t)
	// 只有 EasyConnect 接入点：全局 TUN 用不了（旧组件只认 aTrust 会话）。
	a.cfg.Points = []model.AccessPoint{{ID: "B", Name: "B", Protocol: model.ProtocolEasyConnect}}
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	if err := tt.Click(captureOff); err != nil {
		t.Fatalf("点接管胶囊失败: %v", err)
	}
	tt.Frame()
	if slices.Contains(a.captureModes(), captureGlobalTUN) {
		t.Fatalf("只有 EasyConnect 接入点时全局 TUN 不该出现：%v", a.captureModes())
	}
	// 应用接管属于支持范围：即使此刻没登录也要列着，点它才提示还差什么。
	if supportsResourceTUN() && !slices.Contains(a.captureModes(), captureAppCapture) {
		t.Fatalf("应用接管应当列出（EasyConnect 的透明接管就靠它）：%v", a.captureModes())
	}
	found := ""
	for _, entry := range a.bus.Tail(20) {
		if strings.Contains(entry.Line, "接管方式里被隐藏") && strings.Contains(entry.Line, captureGlobalTUN) {
			found = entry.Line
		}
	}
	if found == "" {
		t.Fatalf("隐藏原因没有写进运行日志；日志 = %+v", a.bus.Tail(20))
	}
}

// 目标档位开不了的时候，正在生效的接管必须原样留着：先拆再开会让一次失败的
// 选择把能用的接管弄丢；而且不能把没生效的档位记进设置。
func TestCaptureRefusalKeepsCurrentMode(t *testing.T) {
	a := testApp(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Settings.CaptureMode = model.CaptureModeOff
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.sysProxyOn.Store(true)
	if got := a.captureMode(); got != captureSystem {
		t.Fatalf("初始接管方式应当为 %q，实际 %q", captureSystem, got)
	}
	// 没有在线接入点：应用接管开不了。
	a.applyCaptureMode(captureAppCapture)
	if !a.sysProxyOn.Load() {
		t.Fatal("切换失败不该把系统代理关掉")
	}
	if got := a.captureMode(); got != captureSystem {
		t.Errorf("切换失败后接管方式应当仍为 %q，实际 %q", captureSystem, got)
	}
	if a.lastToast() == "" {
		t.Error("切换失败应当给出原因")
	}
	if got := a.store.Config().Settings.CaptureMode; got != model.CaptureModeOff {
		t.Errorf("没切过去的档位不该写进设置，实际 %q", got)
	}
}

// 系统代理切不过去时必须报告「没动手」，调用方这才能把接管方式降回「不使用」。
func TestToggleSystemProxyReportsRefusal(t *testing.T) {
	a := testApp(t)
	// 统一入口没监听。
	if a.toggleSystemProxy() {
		t.Fatal("统一入口没监听时不该发起写入")
	}
	// 旧 TUN 还在接管。
	a.tunOn.Store(true)
	if a.toggleSystemProxy() {
		t.Fatal("全局 TUN 还在接管时不该发起写入")
	}
}

// 只记住真的生效的档位；退出过程一律不写（退出本来就会关代理、停 TUN）。
func TestRememberCaptureMode(t *testing.T) {
	a := testApp(t)
	defaultMode := a.store.Config().Settings.CaptureMode
	if defaultMode != model.CaptureModeSystem {
		t.Fatalf("默认接管方式应为系统代理，实际 %q", defaultMode)
	}
	a.quitRequested.Store(true)
	a.rememberCaptureMode(captureAppCapture)
	if got := a.store.Config().Settings.CaptureMode; got != defaultMode {
		t.Errorf("退出过程不该改记住的接管方式，实际 %q", got)
	}
	a.quitRequested.Store(false)
	a.rememberCaptureMode(captureAppCapture)
	if got := a.store.Config().Settings.CaptureMode; got != model.CaptureModeApp {
		t.Errorf("生效的档位应当落盘，实际 %q", got)
	}
}

// 切换是异步的：期间下拉要显示目标档位，等它落地或超时再交还给真实状态。
func TestCaptureSwitchPendingShowsTargetUntilItLands(t *testing.T) {
	a := testApp(t)
	if got := a.captureSwitchPending(); got != "" {
		t.Fatalf("没有切换时 pending = %q，want empty", got)
	}
	// 目标应用接管，但真实档位仍是「不使用」：切换没落地。
	a.captureSwitch.Store(&captureSwitch{target: captureAppCapture, at: time.Now()})
	if got := a.captureSwitchPending(); got != captureAppCapture {
		t.Fatalf("切换中 pending = %q，want %q", got, captureAppCapture)
	}
	// 超时：切换可能永远不落地（提权被拒、助手起不来），不能再拦着下拉。
	a.captureSwitch.Store(&captureSwitch{
		target: captureAppCapture,
		at:     time.Now().Add(-captureSwitchGrace - time.Second),
	})
	if got := a.captureSwitchPending(); got != "" {
		t.Fatalf("超时后仍报告切换中：%q", got)
	}
}

// 后台迟到的失败只能取消它自己那一次：用户可能已经在它报告之前又选了别的档位。
func TestCancelSwitchOnlyClearsItsOwnMode(t *testing.T) {
	a := testApp(t)
	a.captureSwitch.Store(&captureSwitch{target: captureSystem, at: time.Now()})
	a.cancelSwitch(captureGlobalTUN)
	if got := a.captureSwitchPending(); got != captureSystem {
		t.Fatalf("别的档位失败抹掉了进行中的切换：pending = %q", got)
	}
	a.cancelSwitch(captureSystem)
	if got := a.captureSwitchPending(); got != "" {
		t.Fatalf("自己失败后仍报告切换中：%q", got)
	}
	a.cancelSwitch(captureSystem)
	if a.captureSwitch.Load() != nil {
		t.Fatal("空状态下 cancelSwitch 不该写入")
	}
}

// UI 每帧读 pending，后台 TUN 启动在失败时取消切换：两者并发。这条用例在
// -race 下必须干净——两个裸字段的版本会在 Store 与 Load 之间撕裂。
func TestCaptureSwitchCancelIsRaceFree(t *testing.T) {
	a := testApp(t)
	stop := make(chan struct{})
	var reader sync.WaitGroup
	reader.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				_ = a.captureSwitchPending()
			}
		}
	})
	var writers sync.WaitGroup
	for range 100 {
		writers.Go(func() {
			a.captureSwitch.Store(&captureSwitch{target: captureGlobalTUN, at: time.Now()})
			a.cancelSwitch(captureGlobalTUN)
		})
	}
	writers.Wait()
	close(stop)
	reader.Wait()
}

// 应用接管生命周期矩阵直接测生产用的 appCaptureState：Busy/CleanupPending 不是成功。
func TestAppCaptureStateMatrix(t *testing.T) {
	cases := []struct {
		name   string
		status resourceTUNStatus
		kind   captureRuntimeKind
		suffix string
		label  string
	}{
		{"已生效", resourceTUNStatus{Running: true}, captureRuntimeActive, "已生效", "应用接管生效中"},
		{"部分生效", resourceTUNStatus{Running: true, Error: "部分网关未接管：网关 B"}, captureRuntimePartial, "部分生效", "应用接管部分生效"},
		{"启动中", resourceTUNStatus{Busy: true}, captureRuntimeSwitching, "切换中…", "应用接管处理中…"},
		{"清理中", resourceTUNStatus{CleanupPending: true}, captureRuntimeSwitching, "切换中…", "应用接管正在停止…"},
		{"清理失败", resourceTUNStatus{CleanupPending: true, Error: "cleanup pending"}, captureRuntimeCleanupFailed, "清理未完成", "应用接管清理未完成"},
		{"未运行", resourceTUNStatus{}, captureRuntimeFailed, "未生效", "应用接管未生效"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := appCaptureState(tc.status)
			if got.Mode != captureAppCapture || got.Kind != tc.kind || got.Suffix != tc.suffix || got.Label != tc.label {
				t.Fatalf("appCaptureState(%+v) = %+v，想要 kind=%v suffix=%q label=%q",
					tc.status, got, tc.kind, tc.suffix, tc.label)
			}
		})
	}
}

// 关闭后的清理失败即使超过切换宽限，也不能把用户选择的「不使用」改写成别的档位。
func TestCaptureOffCleanupFailureStaysPending(t *testing.T) {
	a := testApp(t)
	r := &controllerRuntime{done: make(chan struct{})}
	r.cleanupFailures.Store(1)
	ctrl := &takeover.Controller{
		Configs:      func() ([]localapps.CaptureConfig, error) { return nil, nil },
		StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) { return r, nil },
		SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
	}
	a.resourceTUN = ctrl
	t.Cleanup(func() { _ = ctrl.Close() })
	ctrl.Start()
	waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running && s.Error == "" })
	a.applyCaptureMode(captureOff)
	waitController(t, ctrl, func(s resourceTUNStatus) bool {
		return !s.Running && !s.Busy && s.CleanupPending && s.Error != ""
	})
	// 模拟宽限已过：用户目标仍是「不使用」，显示必须保持「不使用 · 清理未完成」。
	a.captureSwitch.Store(&captureSwitch{target: captureOff, at: time.Now().Add(-captureSwitchGrace - time.Second)})
	if got := a.captureSwitchPending(); got != captureOff {
		t.Fatalf("清理失败时 pending = %q，想要 %q", got, captureOff)
	}
	if mode, text := a.captureChipStatus(); mode != captureOff || text != captureOff+" · 清理未完成" {
		t.Fatalf("宽限后清理失败芯片 = %q / %q", mode, text)
	}
}

func assertCaptureChipText(t *testing.T, a *app, want string) {
	t.Helper()
	tt := ui.NewTester(a.view, 1120, 780)
	tt.Frame()
	for _, text := range tt.Texts() {
		if text == want {
			return
		}
	}
	t.Fatalf("芯片文案缺少 %q；texts = %s", want, strings.Join(tt.Texts(), "|"))
}

// blockingCloseRuntime 让真实控制器的 Close 停在清理中，用来验证「不使用 · 正在关闭」
// 这种短暂但关键的过渡态。只在测试内扩展，不改共享的 controllerRuntime。
type blockingCloseRuntime struct {
	*controllerRuntime
	started     chan struct{}
	release     chan struct{}
	startOnce   sync.Once
	releaseOnce sync.Once
}

func newBlockingCloseRuntime() *blockingCloseRuntime {
	return &blockingCloseRuntime{
		controllerRuntime: &controllerRuntime{done: make(chan struct{})},
		started:           make(chan struct{}),
		release:           make(chan struct{}),
	}
}

func (r *blockingCloseRuntime) Close() error {
	r.startOnce.Do(func() { close(r.started) })
	<-r.release
	return r.controllerRuntime.Close()
}

func (r *blockingCloseRuntime) unblock() { r.releaseOnce.Do(func() { close(r.release) }) }

func simpleHeroTexts(a *app) string {
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			a.simpleHero(c, vpn.View{Name: "网关", State: vpn.StateOnline})
		})
	}, 720, 480)
	tt.Frame()
	return strings.Join(tt.Texts(), "|")
}

func captureStatusTexts(a *app) string {
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() { a.captureStatus(c) })
	}, 720, 300)
	tt.Frame()
	return strings.Join(tt.Texts(), "|")
}

// 用真实 takeover.Controller 的启动、阻塞、部分失败与清理失败转场验证芯片展示。
func TestCaptureChipAppCaptureLifecycle(t *testing.T) {
	t.Run("Busy", func(t *testing.T) {
		a := testApp(t)
		release := make(chan struct{})
		ctrl := &takeover.Controller{
			Configs: func() ([]localapps.CaptureConfig, error) { return nil, nil },
			StartCapture: func(ctx context.Context, _ []localapps.CaptureConfig) (localapps.SystemCapture, error) {
				select {
				case <-release:
					return &controllerRuntime{done: make(chan struct{})}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			},
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() { _ = ctrl.Close() })
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Busy })
		if mode, text := a.captureChipStatus(); mode != captureAppCapture || text != captureAppCapture+" · 切换中…" {
			t.Fatalf("Busy 时芯片 = %q / %q", mode, text)
		}
		assertCaptureChipText(t, a, captureAppCapture+" · 切换中…")
	})

	t.Run("部分生效", func(t *testing.T) {
		a := testApp(t)
		r := &controllerRuntime{done: make(chan struct{})}
		ctrl := &takeover.Controller{
			Configs: func() ([]localapps.CaptureConfig, error) {
				return nil, takeover.PartialError{Reasons: []string{"网关 B：不可用"}}
			},
			StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
				return r, nil
			},
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() { _ = ctrl.Close() })
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running && s.Error != "" })
		if mode, text := a.captureChipStatus(); mode != captureAppCapture || text != captureAppCapture+" · 部分生效" {
			t.Fatalf("部分错误时芯片 = %q / %q", mode, text)
		}
		assertCaptureChipText(t, a, captureAppCapture+" · 部分生效")
	})

	t.Run("清理失败", func(t *testing.T) {
		a := testApp(t)
		r := &controllerRuntime{done: make(chan struct{})}
		r.cleanupFailures.Store(1)
		ctrl := &takeover.Controller{
			Configs:      func() ([]localapps.CaptureConfig, error) { return nil, nil },
			StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) { return r, nil },
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() { _ = ctrl.Close() })
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running && s.Error == "" })
		if err := ctrl.StopAndWait(); err == nil {
			t.Fatal("预期清理失败")
		}
		waitController(t, ctrl, func(s resourceTUNStatus) bool {
			return !s.Running && !s.Busy && s.CleanupPending && s.Error != ""
		})
		if mode, text := a.captureChipStatus(); mode != captureAppCapture || text != captureAppCapture+" · 清理未完成" {
			t.Fatalf("清理失败时芯片 = %q / %q", mode, text)
		}
		assertCaptureChipText(t, a, captureAppCapture+" · 清理未完成")
	})
	t.Run("用户选择不使用后正在关闭", func(t *testing.T) {
		a := testApp(t)
		r := newBlockingCloseRuntime()
		ctrl := &takeover.Controller{
			Configs:      func() ([]localapps.CaptureConfig, error) { return nil, nil },
			StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) { return r, nil },
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() {
			r.unblock()
			_ = ctrl.Close()
		})
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running && s.Error == "" })
		a.applyCaptureMode(captureOff)
		select {
		case <-r.started:
		case <-time.After(time.Second):
			t.Fatal("控制器没有开始清理")
		}
		if mode, text := a.captureChipStatus(); mode != captureOff || text != captureOff+" · 正在关闭" {
			t.Fatalf("关闭中芯片 = %q / %q", mode, text)
		}
		assertCaptureChipText(t, a, captureOff+" · 正在关闭")
		r.unblock()
		waitController(t, ctrl, func(s resourceTUNStatus) bool {
			return !s.Running && !s.Busy && !s.CleanupPending
		})
		if mode, text := a.captureChipStatus(); mode != captureOff || text != captureOff {
			t.Fatalf("关闭完成后芯片 = %q / %q", mode, text)
		}
		assertCaptureChipText(t, a, captureOff)
	})
	t.Run("用户选择不使用后清理失败", func(t *testing.T) {
		a := testApp(t)
		r := &controllerRuntime{done: make(chan struct{})}
		r.cleanupFailures.Store(1)
		ctrl := &takeover.Controller{
			Configs:      func() ([]localapps.CaptureConfig, error) { return nil, nil },
			StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) { return r, nil },
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() { _ = ctrl.Close() })
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running && s.Error == "" })
		a.applyCaptureMode(captureOff)
		waitController(t, ctrl, func(s resourceTUNStatus) bool {
			return !s.Running && !s.Busy && s.CleanupPending && s.Error != ""
		})
		if mode, text := a.captureChipStatus(); mode != captureOff || text != captureOff+" · 清理未完成" {
			t.Fatalf("清理失败时芯片 = %q / %q", mode, text)
		}
		assertCaptureChipText(t, a, captureOff+" · 清理未完成")
	})
}

// 简单模式与设置页对 Busy / 部分失败使用同一套生命周期语义，不能误报绿色生效。
func TestCaptureSimpleAndSettingsLifecycleStatus(t *testing.T) {
	t.Run("简单模式 Busy 显示处理中", func(t *testing.T) {
		a := testApp(t)
		release := make(chan struct{})
		ctrl := &takeover.Controller{
			Configs: func() ([]localapps.CaptureConfig, error) { return nil, nil },
			StartCapture: func(ctx context.Context, _ []localapps.CaptureConfig) (localapps.SystemCapture, error) {
				select {
				case <-release:
					return &controllerRuntime{done: make(chan struct{})}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			},
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() {
			close(release)
			_ = ctrl.Close()
		})
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Busy })
		texts := simpleHeroTexts(a)
		if strings.Contains(texts, "生效中") {
			t.Fatalf("Busy 时简单模式不该显示生效中：%s", texts)
		}
		if !strings.Contains(texts, "应用接管处理中…") {
			t.Fatalf("Busy 时简单模式应显示处理中：%s", texts)
		}
	})

	t.Run("简单模式部分失败不显示生效中", func(t *testing.T) {
		a := testApp(t)
		r := &controllerRuntime{done: make(chan struct{})}
		ctrl := &takeover.Controller{
			Configs: func() ([]localapps.CaptureConfig, error) {
				return nil, takeover.PartialError{Reasons: []string{"网关 B：不可用"}}
			},
			StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) { return r, nil },
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() { _ = ctrl.Close() })
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running && s.Error != "" })
		texts := simpleHeroTexts(a)
		if strings.Contains(texts, "应用接管生效中") {
			t.Fatalf("部分失败时简单模式不该显示已生效：%s", texts)
		}
		if !strings.Contains(texts, "应用接管部分生效") {
			t.Fatalf("部分失败时简单模式应显示部分生效：%s", texts)
		}
	})

	t.Run("设置页 Busy 不显示已接管", func(t *testing.T) {
		if !supportsResourceTUN() {
			t.Skip("当前平台不支持应用接管")
		}
		a := testApp(t)
		release := make(chan struct{})
		ctrl := &takeover.Controller{
			Configs: func() ([]localapps.CaptureConfig, error) { return nil, nil },
			StartCapture: func(ctx context.Context, _ []localapps.CaptureConfig) (localapps.SystemCapture, error) {
				select {
				case <-release:
					return &controllerRuntime{done: make(chan struct{})}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			},
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() {
			close(release)
			_ = ctrl.Close()
		})
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Busy })
		texts := captureStatusTexts(a)
		if strings.Contains(texts, "应用接管：已接管") {
			t.Fatalf("Busy 时设置页不该显示已接管：%s", texts)
		}
		if !strings.Contains(texts, "应用接管：处理中…") {
			t.Fatalf("Busy 时设置页应显示处理中：%s", texts)
		}
	})

	t.Run("设置页部分失败不显示已接管", func(t *testing.T) {
		if !supportsResourceTUN() {
			t.Skip("当前平台不支持应用接管")
		}
		a := testApp(t)
		r := &controllerRuntime{done: make(chan struct{})}
		ctrl := &takeover.Controller{
			Configs: func() ([]localapps.CaptureConfig, error) {
				return nil, takeover.PartialError{Reasons: []string{"网关 B：不可用"}}
			},
			StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) { return r, nil },
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() { _ = ctrl.Close() })
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running && s.Error != "" })
		texts := captureStatusTexts(a)
		if strings.Contains(texts, "应用接管：已接管") {
			t.Fatalf("部分失败时设置页不该显示已接管：%s", texts)
		}
		if !strings.Contains(texts, "应用接管：部分生效，需检查") {
			t.Fatalf("部分失败时设置页应提示需检查：%s", texts)
		}
	})

	t.Run("设置页清理失败", func(t *testing.T) {
		if !supportsResourceTUN() {
			t.Skip("当前平台不支持应用接管")
		}
		a := testApp(t)
		r := &controllerRuntime{done: make(chan struct{})}
		r.cleanupFailures.Store(1)
		ctrl := &takeover.Controller{
			Configs:      func() ([]localapps.CaptureConfig, error) { return nil, nil },
			StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) { return r, nil },
			SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
		}
		a.resourceTUN = ctrl
		t.Cleanup(func() { _ = ctrl.Close() })
		ctrl.Start()
		waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running && s.Error == "" })
		if err := ctrl.StopAndWait(); err == nil {
			t.Fatal("预期清理失败")
		}
		waitController(t, ctrl, func(s resourceTUNStatus) bool {
			return !s.Running && !s.Busy && s.CleanupPending && s.Error != ""
		})
		texts := captureStatusTexts(a)
		if !strings.Contains(texts, "应用接管：清理未完成") {
			t.Fatalf("清理失败时设置页应显示清理未完成：%s", texts)
		}
	})
}

// 芯片文案跟着真实运行时标志走：生效 / 切换中 / 未生效 / 不使用。
func TestCaptureChipShowsRuntimeState(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*testing.T) *app
		want  string
	}{
		{
			name:  "不使用",
			setup: func(t *testing.T) *app { return testApp(t) },
			want:  captureOff,
		},
		{
			name: "系统代理已生效",
			setup: func(t *testing.T) *app {
				a := testApp(t)
				a.cfg.Settings.AggregateEnabled = true
				a.cfg.Settings.AggregatePort = freePorts(t, 1)[0]
				a.mgr.Apply(a.cfg)
				a.mgr.Start()
				a.sysProxyOn.Store(true)
				return a
			},
			want: captureSystem + " · 已生效",
		},
		{
			name: "系统代理切换中",
			setup: func(t *testing.T) *app {
				a := testApp(t)
				a.captureSwitch.Store(&captureSwitch{target: captureSystem, at: time.Now()})
				return a
			},
			want: captureSystem + " · 切换中…",
		},
		{
			name: "系统代理未生效",
			setup: func(t *testing.T) *app {
				a := testApp(t)
				// 系统代理标志还开着，但统一入口没监听：captureReady 不成立。
				a.sysProxyOn.Store(true)
				return a
			},
			want: captureSystem + " · 未生效",
		},
		{
			name: "全局 TUN 已生效",
			setup: func(t *testing.T) *app {
				a := onlineGatewayApp(t)
				a.tunOn.Store(true)
				return a
			},
			want: captureGlobalTUN + " · 已生效",
		},
		{
			name: "全局 TUN 切换中",
			setup: func(t *testing.T) *app {
				a := testApp(t)
				a.tunPending.Store(true)
				return a
			},
			want: captureGlobalTUN + " · 切换中…",
		},
		{
			name: "全局 TUN 未生效",
			setup: func(t *testing.T) *app {
				a := testApp(t)
				// 没有在线的 aTrust 接入点：TUN 标志在，但前置条件不满足。
				a.tunOn.Store(true)
				return a
			},
			want: captureGlobalTUN + " · 未生效",
		},
		{
			name: "应用接管已生效",
			setup: func(t *testing.T) *app {
				a := testApp(t)
				ctrl := stampResourceTUN(t, a)
				ctrl.Start()
				waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running })
				return a
			},
			want: captureAppCapture + " · 已生效",
		},
		{
			name: "应用接管切换中",
			setup: func(t *testing.T) *app {
				a := testApp(t)
				a.captureSwitch.Store(&captureSwitch{target: captureAppCapture, at: time.Now()})
				return a
			},
			want: captureAppCapture + " · 切换中…",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := tc.setup(t)
			tt := ui.NewTester(a.view, 1120, 780)
			tt.Frame()
			found := false
			for _, text := range tt.Texts() {
				if text == tc.want {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("芯片文案缺少 %q；texts = %s", tc.want, strings.Join(tt.Texts(), "|"))
			}
			// 圆点仍然只看接入点是否在线，不跟着接管状态变色。
			theme := appTheme(themeBlue, false)
			if got := captureChipDotColor(theme, 0); got != theme.TextMuted {
				t.Errorf("离线圆点 = %v, want TextMuted %v", got, theme.TextMuted)
			}
			if got := captureChipDotColor(theme, 1); got != theme.Success {
				t.Errorf("在线圆点 = %v, want Success %v", got, theme.Success)
			}
		})
	}
}
