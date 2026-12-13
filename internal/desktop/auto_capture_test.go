package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/ehzyil/connect-hub/internal/capture"
	"github.com/ehzyil/connect-hub/internal/localapps"
	"github.com/ehzyil/connect-hub/internal/localapps/takeover"
	"github.com/ehzyil/connect-hub/internal/model"
)

// waitLogged waits for a line instead of sampling once: the log entry is written
// a few instructions after the state it describes becomes observable, so a single
// Tail right after waitAutoPhase can legitimately miss it.
func waitLogged(t *testing.T, a *app, needle string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if strings.Contains(tailLog(a.bus.Tail(60)), needle) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q was not logged: %s", needle, tailLog(a.bus.Tail(60)))
		}
		time.Sleep(time.Millisecond)
	}
}

func autoOnlineTargets(ids ...string) autoCaptureTargets {
	return autoCaptureTargets{count: len(ids), signature: strings.Join(ids, "\x00")}
}

func forceAutoCaptureSupported(t *testing.T) {
	t.Helper()
	prev := autoCaptureSupportedFn
	autoCaptureSupportedFn = func() (bool, string) { return true, "" }
	t.Cleanup(func() { autoCaptureSupportedFn = prev })
}

func stubAutoCaptureReady(t *testing.T, ids ...string) {
	t.Helper()
	prevOnline, prevHelper := autoCaptureOnlineFn, autoCaptureHelperReadyFn
	autoCaptureOnlineFn = func(*app) autoCaptureTargets { return autoOnlineTargets(ids...) }
	autoCaptureHelperReadyFn = func(context.Context) error { return nil }
	t.Cleanup(func() {
		autoCaptureOnlineFn, autoCaptureHelperReadyFn = prevOnline, prevHelper
	})
}

func setAutoRestoreSetting(t *testing.T, a *app, on bool) {
	t.Helper()
	forceAutoCaptureSupported(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Settings.AutoRestoreAppCapture = on
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.autoCapture.mu.Lock()
	a.autoCapture.enabled = a.cfg.Settings.AutoRestoreAppCapture
	a.autoCapture.mu.Unlock()
}

func autoTestController(a *app, start func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error)) *takeover.Controller {
	var c *takeover.Controller
	c = &takeover.Controller{
		Configs:      func() ([]localapps.CaptureConfig, error) { return nil, nil },
		StartCapture: start,
		SuspendProxy: func() (func() error, error) {
			return func() error { return nil }, nil
		},
		Changed: func() {
			a.noteAutoCaptureResult(c.View())
		},
	}
	a.resourceTUN = c
	return c
}

func waitAutoPhase(t *testing.T, a *app, want autoCapturePhase) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.autoCapture.mu.Lock()
		got := a.autoCapture.phase
		a.autoCapture.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	a.autoCapture.mu.Lock()
	got, reason, attempts := a.autoCapture.phase, a.autoCapture.lastErr, a.autoCapture.attempts
	a.autoCapture.mu.Unlock()
	t.Fatalf("auto phase = %s, want %s (err=%q attempts=%d)", got, want, reason, attempts)
}

func TestAutoRestoreSettingDefaultAndPersistence(t *testing.T) {
	// This case is about persisting and arming the intent, not about whether the
	// platform can capture at all: on Windows supportsAutoRestoreAppCapture()
	// reports false, and without the stub the assertion below would depend on
	// the host OS instead of on the code under test.
	forceAutoCaptureSupported(t)
	if model.DefaultSettings().AutoRestoreAppCapture {
		t.Fatal("auto restore must default to off")
	}
	s := model.DefaultSettings()
	s.AutoRestoreAppCapture = true
	s.Normalize()
	if !s.AutoRestoreAppCapture {
		t.Fatal("Normalize must preserve an explicit auto-restore choice")
	}
	minimal := model.Settings{AutoRestoreAppCapture: true}
	minimal.Normalize()
	if !minimal.AutoRestoreAppCapture {
		t.Fatal("Normalize must not wipe auto restore from a minimal config")
	}

	a := testApp(t)
	if err := a.setAutoRestoreAppCapture(true); err != nil {
		t.Fatal(err)
	}
	if !a.store.Config().Settings.AutoRestoreAppCapture {
		t.Fatal("enabling auto restore was not persisted")
	}
	if !a.autoCapture.armed {
		t.Fatal("enabling auto restore did not arm the state machine")
	}
	if err := a.setAutoRestoreAppCapture(false); err != nil {
		t.Fatal(err)
	}
	if a.store.Config().Settings.AutoRestoreAppCapture {
		t.Fatal("disabling auto restore was not persisted")
	}
	if a.autoCapture.armed {
		t.Fatal("disabling auto restore did not disarm the state machine")
	}
}

func TestAutoCaptureFailuresKeepOffIntent(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	a.cfg.Settings.AutoRestoreAppCapture = true
	a.autoCapture.mu.Lock()
	a.autoCapture.enabled = true
	a.autoCapture.armed = true
	a.autoCapture.phase = autoCaptureWaiting
	a.autoCapture.mu.Unlock()

	if err := a.failAutoRestoreSetting(false, errors.New("disk full")); err == nil {
		t.Fatal("expected the persistence error to be returned")
	}
	if a.cfg.Settings.AutoRestoreAppCapture || a.autoRestoreEnabled() || a.autoCapture.armed {
		t.Fatal("a failed disable must still keep the in-session intent off")
	}

	a.autoCapture.mu.Lock()
	a.autoCapture.armed = false
	a.autoCapture.phase = autoCaptureOff
	a.autoCapture.mu.Unlock()
	if err := a.failAutoRestoreSetting(true, errors.New("disk full")); err == nil {
		t.Fatal("expected the persistence error to be returned")
	}
	if a.autoRestoreEnabled() || a.autoCapture.armed {
		t.Fatal("a failed enable must stay off")
	}
}

func TestAutoCaptureRechecksIntentBeforeStart(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	autoCaptureOnlineFn = func(*app) autoCaptureTargets { return autoOnlineTargets("A#1") }
	autoCaptureHelperReadyFn = func(context.Context) error {
		// The user unchecks the box while the helper probe is in flight.
		if err := a.setAutoRestoreAppCapture(false); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	t.Cleanup(func() {
		autoCaptureOnlineFn = func(a *app) autoCaptureTargets { return a.onlineResourceGateways() }
		autoCaptureHelperReadyFn = autoCaptureHelperReady
	})

	var starts atomic.Int32
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return &controllerRuntime{done: make(chan struct{})}, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 0 {
		t.Fatal("capture started after the user unchecked auto restore")
	}
	if a.autoRestoreEnabled() || a.autoCapture.armed {
		t.Fatal("unchecking during the helper probe did not disarm")
	}
}

func TestAutoCaptureLazyArmKeepsRunningPhase(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	// Simulate a controller that was manually started before the first tick.
	r := &controllerRuntime{done: make(chan struct{})}
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) { return r, nil })
	c.Start()
	waitController(t, c, func(s resourceTUNStatus) bool { return s.Running })
	t.Cleanup(func() { _ = a.resourceTUN.Close() })
	stubAutoCaptureReady(t, "A#1")

	a.maybeAutoRestoreAppCapture()
	waitAutoPhase(t, a, autoCaptureRunning)
}

func TestAutoCaptureHelperRecoveryRearmsPaused(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	autoCaptureOnlineFn = func(*app) autoCaptureTargets { return autoOnlineTargets("A#1") }
	helperReady := true
	autoCaptureHelperReadyFn = func(context.Context) error {
		if helperReady {
			return nil
		}
		return errors.New("helper down")
	}
	now := time.Now()
	autoCaptureNowFn = func() time.Time { return now }
	t.Cleanup(func() {
		autoCaptureOnlineFn = func(a *app) autoCaptureTargets { return a.onlineResourceGateways() }
		autoCaptureHelperReadyFn = autoCaptureHelperReady
		autoCaptureNowFn = time.Now
	})

	var starts atomic.Int32
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return nil, errors.New("route conflict")
	})
	t.Cleanup(func() { _ = c.Close() })

	// Exhaust the retry budget with a working helper.
	for i := 0; i < autoCaptureMaxAttempts; i++ {
		a.maybeAutoRestoreAppCapture()
		if i == 0 {
			waitAutoPhase(t, a, autoCaptureBackoff)
		} else if i == 1 {
			now = now.Add(5 * time.Second)
			a.maybeAutoRestoreAppCapture()
			waitAutoPhase(t, a, autoCaptureBackoff)
		} else {
			now = now.Add(15 * time.Second)
			a.maybeAutoRestoreAppCapture()
			waitAutoPhase(t, a, autoCapturePaused)
		}
	}
	if starts.Load() != 3 {
		t.Fatalf("starts = %d, want 3", starts.Load())
	}

	// The helper drops while paused. It must not consume attempts, and its
	// recovery must reset the pause and try again.
	helperReady = false
	now = now.Add(16 * time.Second)
	a.maybeAutoRestoreAppCapture()
	a.autoCapture.mu.Lock()
	phase := a.autoCapture.phase
	lastHelper := a.autoCapture.lastHelper
	a.autoCapture.mu.Unlock()
	if phase != autoCapturePaused || lastHelper {
		t.Fatalf("helper outage changed pause state: phase=%s lastHelper=%v", phase, lastHelper)
	}

	helperReady = true
	now = now.Add(16 * time.Second)
	a.maybeAutoRestoreAppCapture()
	waitAutoPhase(t, a, autoCaptureBackoff)
	if starts.Load() != 4 {
		t.Fatalf("helper recovery did not rearm: starts = %d", starts.Load())
	}
}

func TestAutoCaptureStartsWhenConditionsAreReady(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	stubAutoCaptureReady(t, "A#1")

	var starts atomic.Int32
	r := &controllerRuntime{done: make(chan struct{})}
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return r, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	waitController(t, c, func(s resourceTUNStatus) bool { return s.Running })
	waitAutoPhase(t, a, autoCaptureRunning)
	waitLogged(t, a, "自动恢复应用接管已就绪")
	if got := a.autoCaptureStatusLine(); !strings.Contains(got, "已生效") {
		t.Fatalf("status = %q", got)
	}
	// Once the controller is active, the ticker must not start a second one.
	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 1 {
		t.Fatalf("capture was started twice: %d", starts.Load())
	}
}

func TestAutoCaptureWaitsForOnlineGatewayThenStarts(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	online := autoOnlineTargets()
	autoCaptureOnlineFn = func(*app) autoCaptureTargets { return online }
	autoCaptureHelperReadyFn = func(context.Context) error { return nil }
	t.Cleanup(func() {
		autoCaptureOnlineFn = func(a *app) autoCaptureTargets { return a.onlineResourceGateways() }
		autoCaptureHelperReadyFn = autoCaptureHelperReady
	})

	var starts atomic.Int32
	r := &controllerRuntime{done: make(chan struct{})}
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return r, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 0 {
		t.Fatal("capture started without an online resource gateway")
	}
	if got := a.autoCaptureStatusLine(); !strings.Contains(got, "等待网关登录") {
		t.Fatalf("status = %q", got)
	}

	online = autoOnlineTargets("A#1")
	a.maybeAutoRestoreAppCapture()
	waitController(t, c, func(s resourceTUNStatus) bool { return s.Running })
	waitAutoPhase(t, a, autoCaptureRunning)
	if starts.Load() != 1 {
		t.Fatalf("starts = %d, want 1", starts.Load())
	}
}

func TestAutoCaptureWaitsForHelperThenRecovers(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	autoCaptureOnlineFn = func(*app) autoCaptureTargets { return autoOnlineTargets("A#1") }
	helperReady := false
	autoCaptureHelperReadyFn = func(context.Context) error {
		if helperReady {
			return nil
		}
		return errors.New("helper not running")
	}
	now := time.Now()
	autoCaptureNowFn = func() time.Time { return now }
	t.Cleanup(func() {
		autoCaptureOnlineFn = func(a *app) autoCaptureTargets { return a.onlineResourceGateways() }
		autoCaptureHelperReadyFn = autoCaptureHelperReady
		autoCaptureNowFn = time.Now
	})

	var starts atomic.Int32
	r := &controllerRuntime{done: make(chan struct{})}
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return r, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 0 {
		t.Fatal("capture started without a ready helper")
	}
	if got := a.autoCaptureStatusLine(); !strings.Contains(got, "等待网络助手就绪") {
		t.Fatalf("status = %q", got)
	}

	helperReady = true
	now = now.Add(16 * time.Second) // expire the helper probe cache
	a.maybeAutoRestoreAppCapture()
	waitController(t, c, func(s resourceTUNStatus) bool { return s.Running })
	waitAutoPhase(t, a, autoCaptureRunning)
	if starts.Load() != 1 {
		t.Fatalf("starts = %d, want 1", starts.Load())
	}
}

func TestAutoCaptureBacksOffThenPausesAndRearmsOnLogin(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	online := autoOnlineTargets("A#1")
	autoCaptureOnlineFn = func(*app) autoCaptureTargets { return online }
	autoCaptureHelperReadyFn = func(context.Context) error { return nil }
	now := time.Now()
	autoCaptureNowFn = func() time.Time { return now }
	t.Cleanup(func() {
		autoCaptureOnlineFn = func(a *app) autoCaptureTargets { return a.onlineResourceGateways() }
		autoCaptureHelperReadyFn = autoCaptureHelperReady
		autoCaptureNowFn = time.Now
	})

	var starts atomic.Int32
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return nil, errors.New("route conflict")
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	waitAutoPhase(t, a, autoCaptureBackoff)
	if starts.Load() != 1 {
		t.Fatalf("starts = %d, want 1", starts.Load())
	}

	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 1 {
		t.Fatalf("retried before the backoff expired: starts = %d", starts.Load())
	}

	now = now.Add(5 * time.Second)
	a.maybeAutoRestoreAppCapture()
	waitAutoPhase(t, a, autoCaptureBackoff)
	if starts.Load() != 2 {
		t.Fatalf("starts = %d, want 2", starts.Load())
	}

	now = now.Add(15 * time.Second)
	a.maybeAutoRestoreAppCapture()
	waitAutoPhase(t, a, autoCapturePaused)
	if starts.Load() != 3 {
		t.Fatalf("starts = %d, want 3", starts.Load())
	}
	waitLogged(t, a, "自动恢复应用接管已暂停")
	// The retry button is a fresh opportunity even after the budget ran out.
	a.retryAutoCapture()
	a.maybeAutoRestoreAppCapture()
	waitAutoPhase(t, a, autoCaptureBackoff)
	if starts.Load() != 4 {
		t.Fatalf("retry did not rearm the attempt: starts = %d", starts.Load())
	}

	// A fresh login of the same gateway changes its generation even though the
	// online count stays at one; it must still rearm.
	online = autoOnlineTargets("A#2")
	a.maybeAutoRestoreAppCapture()
	waitAutoPhase(t, a, autoCaptureBackoff)
	if starts.Load() != 5 {
		t.Fatalf("login did not rearm the attempt: starts = %d", starts.Load())
	}
}

func TestAutoCaptureManualOffDisablesSettingAndStops(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	stubAutoCaptureReady(t, "A#1")

	r := &controllerRuntime{done: make(chan struct{})}
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		return r, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	waitController(t, c, func(s resourceTUNStatus) bool { return s.Running })

	a.applyCaptureMode(captureOff)
	waitController(t, c, func(s resourceTUNStatus) bool { return !s.Running && !s.Busy })
	if a.store.Config().Settings.AutoRestoreAppCapture {
		t.Fatal("manual switch to off did not clear the persisted auto-restore setting")
	}
	if a.autoCapture.armed {
		t.Fatal("manual switch to off did not disarm auto restore")
	}
}

func TestUncheckingAutoRestoreDoesNotStopRunningCapture(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	stubAutoCaptureReady(t, "A#1")

	r := &controllerRuntime{done: make(chan struct{})}
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		return r, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	waitController(t, c, func(s resourceTUNStatus) bool { return s.Running })

	if err := a.setAutoRestoreAppCapture(false); err != nil {
		t.Fatal(err)
	}
	if !c.View().Running {
		t.Fatal("unchecking auto restore must not stop an already running capture")
	}
	if a.autoCapture.armed {
		t.Fatal("unchecking auto restore must disarm future attempts")
	}
}

func TestAutoCaptureDoesNotStartWhileTunIsActive(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	a.tunOn.Store(true)
	autoCaptureOnlineFn = func(*app) autoCaptureTargets { return autoOnlineTargets("A#1") }
	autoCaptureHelperReadyFn = func(context.Context) error { return nil }
	t.Cleanup(func() {
		a.tunOn.Store(false)
		autoCaptureOnlineFn = func(a *app) autoCaptureTargets { return a.onlineResourceGateways() }
		autoCaptureHelperReadyFn = autoCaptureHelperReady
	})

	var starts atomic.Int32
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return &controllerRuntime{done: make(chan struct{})}, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 0 {
		t.Fatal("capture started while global TUN was active")
	}
	if got := a.autoCaptureStatusLine(); !strings.Contains(got, "全局 TUN") {
		t.Fatalf("status = %q", got)
	}
}

func TestAutoCaptureOwnsFailureResult(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	a.autoCapture.mu.Lock()
	a.autoCapture.armed = true
	a.autoCapture.phase = autoCaptureStarting
	a.autoCapture.starting = true
	a.autoCapture.mu.Unlock()
	if !a.noteAutoCaptureResult(resourceTUNStatus{Error: "route conflict"}) {
		t.Fatal("an enabled auto restore must own the failure result")
	}
	waitAutoPhase(t, a, autoCaptureBackoff)
	a.autoCapture.mu.Lock()
	attempts := a.autoCapture.attempts
	a.autoCapture.mu.Unlock()
	// The controller repeats the same error; it must not consume the budget.
	if !a.noteAutoCaptureResult(resourceTUNStatus{Error: "route conflict"}) {
		t.Fatal("repeated failure should stay owned by auto restore")
	}
	a.autoCapture.mu.Lock()
	repeated := a.autoCapture.attempts
	a.autoCapture.mu.Unlock()
	if repeated != attempts {
		t.Fatalf("repeated error consumed an attempt: %d -> %d", attempts, repeated)
	}

	if err := a.setAutoRestoreAppCapture(false); err != nil {
		t.Fatal(err)
	}
	if a.noteAutoCaptureResult(resourceTUNStatus{Error: "route conflict"}) {
		t.Fatal("a disabled auto restore must leave manual failure handling alone")
	}
}

func TestAutoCaptureRearmsAfterTunStops(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	a.tunOn.Store(true)
	autoCaptureOnlineFn = func(*app) autoCaptureTargets { return autoOnlineTargets("A#1") }
	autoCaptureHelperReadyFn = func(context.Context) error { return nil }
	t.Cleanup(func() {
		a.tunOn.Store(false)
		autoCaptureOnlineFn = func(a *app) autoCaptureTargets { return a.onlineResourceGateways() }
		autoCaptureHelperReadyFn = autoCaptureHelperReady
	})

	var starts atomic.Int32
	r := &controllerRuntime{done: make(chan struct{})}
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return r, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 0 {
		t.Fatal("capture started while global TUN was active")
	}
	a.tunOn.Store(false)
	a.maybeAutoRestoreAppCapture()
	waitController(t, c, func(s resourceTUNStatus) bool { return s.Running })
	waitAutoPhase(t, a, autoCaptureRunning)
	if starts.Load() != 1 {
		t.Fatalf("TUN stop did not rearm capture: starts = %d", starts.Load())
	}
}

func TestAutoCaptureUserCancelDisablesAndStops(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	stubAutoCaptureReady(t, "A#1")

	r := &controllerRuntime{done: make(chan struct{})}
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		return r, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	waitController(t, c, func(s resourceTUNStatus) bool { return s.Running })
	a.stopAppCaptureByUser()
	waitController(t, c, func(s resourceTUNStatus) bool { return !s.Running && !s.Busy })
	if a.store.Config().Settings.AutoRestoreAppCapture {
		t.Fatal("cancel did not clear the persisted auto-restore setting")
	}
	if a.autoRestoreEnabled() || a.autoCapture.armed {
		t.Fatal("cancel did not disarm auto restore")
	}
	if got := a.store.Config().Settings.CaptureMode; got != model.CaptureModeOff {
		t.Fatalf("cancel should remember off, got %q", got)
	}
}

func TestAutoCaptureUnsupportedPlatformStaysOff(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	autoCaptureSupportedFn = func() (bool, string) { return false, "not supported" }
	t.Cleanup(func() { autoCaptureSupportedFn = supportsAutoRestoreAppCapture })

	var starts atomic.Int32
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return &controllerRuntime{done: make(chan struct{})}, nil
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 0 {
		t.Fatal("capture started on an unsupported platform")
	}
}

func TestSettingsPageShowsPausedAutoRestoreAndRetry(t *testing.T) {
	a := testApp(t)
	forceAutoCaptureSupported(t)
	a.cfg.Settings.AutoRestoreAppCapture = true
	a.autoCapture.mu.Lock()
	a.autoCapture.enabled = true
	a.autoCapture.armed = true
	a.autoCapture.phase = autoCapturePaused
	a.autoCapture.attempts = autoCaptureMaxAttempts
	a.autoCapture.lastErr = "route conflict"
	a.autoCapture.mu.Unlock()
	a.openSettingsAt(settingNetwork)

	tt := ui.NewTester(a.view, 1120, 800)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	if !strings.Contains(texts, "自动恢复已暂停") || !strings.Contains(texts, "route conflict") {
		t.Fatalf("paused status missing: %s", texts)
	}
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click retry: %v", err)
	}
	tt.Frame()
	a.autoCapture.mu.Lock()
	phase, attempts := a.autoCapture.phase, a.autoCapture.attempts
	a.autoCapture.mu.Unlock()
	if phase != autoCaptureWaiting || attempts != 0 {
		t.Fatalf("retry did not rearm: phase=%s attempts=%d", phase, attempts)
	}
}

func TestSettingsPageExplainsUnsupportedAutoRestore(t *testing.T) {
	a := testApp(t)
	autoCaptureSupportedFn = func() (bool, string) { return false, "需要管理员授权" }
	t.Cleanup(func() { autoCaptureSupportedFn = supportsAutoRestoreAppCapture })
	a.openSettingsAt(settingNetwork)
	tt := ui.NewTester(a.view, 1120, 800)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	if !strings.Contains(texts, "自动恢复不可用：需要管理员授权") {
		t.Fatalf("unsupported reason missing: %s", texts)
	}
	// 没有这个开关时也要说清后果，否则用户只能对着「不使用」猜。
	if !strings.Contains(texts, "重启后接管方式会回到「不使用」") {
		t.Fatalf("unsupported consequence missing: %s", texts)
	}
	if strings.Contains(texts, "启动 / 登录后自动恢复应用接管") {
		t.Fatalf("unsupported platform must not show the checkbox: %s", texts)
	}
}

func TestSettingsPageShowsAutoRestoreCheckbox(t *testing.T) {
	a := testApp(t)
	forceAutoCaptureSupported(t)
	a.openSettingsAt(settingNetwork)
	tt := ui.NewTester(a.view, 1120, 800)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"启动 / 登录后自动恢复应用接管", "网络助手就绪"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("settings page lacks %q: %s", want, texts)
		}
	}
	if err := tt.Click("启动 / 登录后自动恢复应用接管"); err != nil {
		t.Fatalf("click checkbox: %v", err)
	}
	tt.Frame()
	if !a.store.Config().Settings.AutoRestoreAppCapture {
		t.Fatal("clicking the checkbox did not persist auto restore")
	}
	if !a.autoCapture.armed {
		t.Fatal("clicking the checkbox did not arm auto restore")
	}
}

// onlineGatewayApp 让管理器里真的有一个在线接入点：应用接管的前置条件就是
// 「至少一个网关在线」。端口必须自选，否则开着应用跑测试会撞上 1080/1081。
func onlineGatewayApp(t *testing.T) *app {
	t.Helper()
	a := testApp(t)
	ports := freePorts(t, 2)
	var id string
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Settings.AggregatePort = ports[0]
		id = cfg.Add(model.AccessPoint{
			Name: "网关", Server: "gw.example", Port: 443, Username: "u",
			AuthMode: string(model.AuthModePassword), InPool: true, SocksPort: ports[1],
		}).ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.mgr.Apply(a.cfg)
	if err := a.store.SetPassword(id, "pw"); err != nil {
		t.Fatal(err)
	}
	a.mgr.Connect(id)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if online, _, _ := a.mgr.Counts(); online >= 1 {
			return a
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("接入点没有上线，应用接管的前置条件不成立")
	return nil
}

// stampResourceTUN 装一个假的应用接管控制器，避免测试真的去拉起提权助手。
func stampResourceTUN(t *testing.T, a *app) *takeover.Controller {
	t.Helper()
	r := &controllerRuntime{done: make(chan struct{})}
	a.resourceTUN = &takeover.Controller{
		Configs: func() ([]localapps.CaptureConfig, error) { return nil, nil },
		StartCapture: func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
			return r, nil
		},
		SuspendProxy: func() (func() error, error) { return func() error { return nil }, nil },
	}
	t.Cleanup(func() { a.resourceTUN.Close() })
	return a.resourceTUN
}

// D：用户手动选中「应用接管」，就把「下次启动自动恢复」的意图记下来。
// 否则重启后会静默回到「不使用」，与用户的显式选择相反。
func TestManualAppCaptureSelectionRemembersAutoRestore(t *testing.T) {
	forceAutoCaptureSupported(t)
	a := onlineGatewayApp(t)
	ctrl := stampResourceTUN(t, a)
	if a.autoRestoreEnabled() || a.store.Config().Settings.AutoRestoreAppCapture {
		t.Fatal("默认状态应当是「不自动恢复」")
	}

	a.applyCaptureMode(captureAppCapture)

	if !a.store.Config().Settings.AutoRestoreAppCapture {
		t.Error("手动选中应用接管后，设置里应当记下「下次自动恢复」")
	}
	if !a.autoRestoreEnabled() {
		t.Error("意图记下后，本次运行也要进入自动恢复状态")
	}
	waitLogged(t, a, "已记下")
	waitController(t, ctrl, func(s resourceTUNStatus) bool { return s.Running })
}

// 用户显式取消勾选后再手动选回应用接管：最近一次显式意图优先，重新记下。
// 这跟「取消勾选只影响以后」是同一套语义，必须写死，免得以后被改成静默忽略。
func TestManualAppCaptureSelectionOverridesUncheckedIntent(t *testing.T) {
	forceAutoCaptureSupported(t)
	a := onlineGatewayApp(t)
	stampResourceTUN(t, a)
	if err := a.setAutoRestoreAppCapture(false); err != nil {
		t.Fatal(err)
	}
	if a.autoRestoreEnabled() {
		t.Fatal("取消勾选后不该还开着自动恢复")
	}

	a.applyCaptureMode(captureAppCapture)

	if !a.store.Config().Settings.AutoRestoreAppCapture || !a.autoRestoreEnabled() {
		t.Error("再次手动选中应用接管应当重新记下自动恢复意图")
	}
}

// B 的另一半：提示不能只闪一下 toast，设置页那一栏要能一直看到原因。
func TestSettingsShowsAppCaptureNotRestoredHint(t *testing.T) {
	a := testApp(t)
	forceAutoCaptureSupported(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Settings.CaptureMode = model.CaptureModeApp
		cfg.Settings.AutoRestoreAppCapture = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.cfg = a.store.Config()
	a.openSettingsAt(settingNetwork)
	tt := ui.NewTester(a.view, 1120, 800)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "|")
	if !strings.Contains(texts, "上次使用的是「应用接管」，本次未自动接管") {
		t.Fatalf("设置页缺少「未自动接管」的说明: %s", texts)
	}

	// 勾选自动恢复后这句说明就该消失：它描述的是「没有恢复」这个状态。
	if err := a.setAutoRestoreAppCapture(true); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := strings.Join(tt.Texts(), "|"); strings.Contains(got, "本次未自动接管") {
		t.Fatalf("勾选后说明应当消失: %s", got)
	}
}

// forceAutoCaptureUnsupported 把平台能力谎报成「不支持」，用来验证文案分支。
// Windows 真机默认就是这一支，这个钩子让 Linux 上也能覆盖同一段代码。
func forceAutoCaptureUnsupported(t *testing.T, reason string) {
	t.Helper()
	prev := autoCaptureSupportedFn
	autoCaptureSupportedFn = func() (bool, string) { return false, reason }
	t.Cleanup(func() { autoCaptureSupportedFn = prev })
}

// 平台不支持自动恢复时，手动选中应用接管不能写一个永远不会生效、界面上也
// 看不到的设置项——那只会让配置里多出一个无法解释也无法撤销的字段。
func TestManualAppCaptureSelectionDoesNotPersistWhenUnsupported(t *testing.T) {
	forceAutoCaptureUnsupported(t, "需要管理员授权")
	a := onlineGatewayApp(t)
	stampResourceTUN(t, a)

	a.applyCaptureMode(captureAppCapture)

	if a.store.Config().Settings.AutoRestoreAppCapture {
		t.Error("本平台不支持自动恢复，不该写进设置")
	}
	if a.autoRestoreEnabled() {
		t.Error("本平台不支持自动恢复，运行时也不该开启")
	}
	waitLogged(t, a, "本平台不支持自动恢复应用接管")
}

// TestAutoCapturePausesOnLicenseMismatch：助手与当前程序的许可要求对不上时，
// 重试三轮也是白搭。第一次失败就该暂停并把原因写清楚。
func TestAutoCapturePausesOnLicenseMismatch(t *testing.T) {
	a := testApp(t)
	setAutoRestoreSetting(t, a, true)
	stubAutoCaptureReady(t, "point-1")
	var starts atomic.Int32
	c := autoTestController(a, func(context.Context, []localapps.CaptureConfig) (localapps.SystemCapture, error) {
		starts.Add(1)
		return nil, fmt.Errorf("capture: %w", capture.ErrHelperLicenseMismatch)
	})
	t.Cleanup(func() { _ = c.Close() })

	a.maybeAutoRestoreAppCapture()
	waitAutoPhase(t, a, autoCapturePaused)
	if starts.Load() != 1 {
		t.Fatalf("许可不匹配不该重试：starts=%d", starts.Load())
	}
	waitLogged(t, a, "许可要求与当前程序不一致")

	// 再调一次也不该重新发起。
	a.maybeAutoRestoreAppCapture()
	if starts.Load() != 1 {
		t.Fatalf("暂停后仍在重试：starts=%d", starts.Load())
	}
}
