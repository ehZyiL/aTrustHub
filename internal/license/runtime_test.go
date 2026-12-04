package license

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"github.com/ehzyil/connect-hub/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mythologyli/zju-connect/hublicense"
)

func desktopRunFixture(t *testing.T) (*DesktopRun, *time.Time) {
	t.Helper()
	now := time.Unix(1800000000, 0)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run := &DesktopRun{
		identity: &DesktopIdentity{credentials: OAuthCredentials{Subject: "account"}},
		subject:  "account", ctx: ctx, cancel: cancel, now: func() time.Time { return now }, phase: DesktopRunLocked,
	}
	return run, &now
}

func TestComponentWatchPausesRenewsAndStopsWithRun(t *testing.T) {
	run, now := desktopRunFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if ComponentRun(WithComponentRun(ctx, run)) != run || ComponentRun(ctx) != nil {
		t.Fatal("component run was not scoped to the derived context")
	}
	claims := DesktopLeaseClaims{Sequence: 1, Expires: now.Add(time.Hour).Unix()}
	if err := run.applyLease(0, "first-lease", claims, nil); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("connection unavailable")
	if err := run.applyLease(0, "", DesktopLeaseClaims{}, failure); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	paused, renewed := make(chan struct{}, 1), make(chan struct{}, 1)
	result := make(chan error, 1)
	go func() {
		result <- run.WatchComponent(ctx.Done(), 1, func(context.Context) (int64, error) {
			renewed <- struct{}{}
			return 2, nil
		}, func(context.Context) error {
			paused <- struct{}{}
			return nil
		})
	}()
	wait := func(event <-chan struct{}) {
		t.Helper()
		select {
		case <-event:
		case err := <-result:
			t.Fatalf("component watch ended early: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	wait(paused)
	claims.Sequence = 2
	if err := run.applyLease(0, "renewed-lease", claims, nil); err != nil {
		t.Fatal(err)
	}
	wait(renewed)
	run.Lock()
	select {
	case err := <-result:
		if !errors.Is(err, ErrDesktopLicense) {
			t.Fatalf("locked run did not stop component watch: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := run.WatchComponent(ctx.Done(), 2, nil, nil); !errors.Is(err, ErrDesktopLicense) {
		t.Fatalf("locked run remained watchable: %v", err)
	}
	cancel()
	if err := run.WatchComponent(ctx.Done(), 2, nil, nil); err != nil {
		t.Fatalf("closed component watch returned %v", err)
	}
}

func TestDesktopRunDegradesAndClosesAtDeadline(t *testing.T) {
	run, now := desktopRunFixture(t)
	deadline := now.Add(20 * time.Second)
	if err := run.applyLease(0, "signed-lease", DesktopLeaseClaims{Sequence: 1, Expires: deadline.Unix()}, nil); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(5 * time.Second)
	failure := errors.New("connection unavailable")
	if err := run.applyLease(0, "", DesktopLeaseClaims{}, failure); !errors.Is(err, failure) {
		t.Fatalf("unexpected error: %v", err)
	}
	view := run.View()
	if view.State != DesktopRunDegraded || !view.Deadline.Equal(deadline) || !view.NextAttempt.Equal(now.Add(desktopRenewalRetry)) {
		t.Fatalf("degraded license changed its deadline or retry: %+v", view)
	}
	*now = deadline.Add(-time.Nanosecond)
	if run.View().State != DesktopRunDegraded {
		t.Fatal("license closed early")
	}
	*now = deadline
	if view = run.View(); view.State != DesktopRunLocked || !view.Deadline.IsZero() || !view.NextAttempt.IsZero() {
		t.Fatalf("expired license did not lock immediately: %+v", view)
	}
}

func TestDesktopRunRenewalMayShortenDeadline(t *testing.T) {
	run, now := desktopRunFixture(t)
	first := DesktopLeaseClaims{Sequence: 1, Expires: now.Add(4200 * time.Second).Unix(), Features: []string{"desktop.use", "relay.share"}}
	if err := run.applyLease(0, "signed-lease", first, nil); err != nil {
		t.Fatal(err)
	}
	view := run.View()
	if view.State != DesktopRunActive || !view.NextAttempt.Equal(now.Add(time.Hour)) {
		t.Fatalf("initial renewal not scheduled after one hour: %+v", view)
	}
	*now = now.Add(time.Second)
	short := DesktopLeaseClaims{Sequence: 2, Expires: now.Add(5 * time.Second).Unix(), Features: []string{"desktop.use"}}
	if err := run.applyLease(0, "shorter-lease", short, nil); err != nil {
		t.Fatal(err)
	}
	view = run.View()
	// 5 秒的许可不可能等到到期再续：续期必须排在到期之前（取剩余时间的一半）。
	if view.Deadline.Unix() != short.Expires || len(view.Features) != 1 || view.Features[0] != "desktop.use" ||
		!view.NextAttempt.Before(view.Deadline) || view.NextAttempt.Sub(*now) < time.Second {
		t.Fatalf("renewal kept old feature or deadline: %+v", view)
	}
	if err := run.applyLease(0, "signed-lease", first, nil); !errors.Is(err, ErrDesktopLicense) || run.View().State != DesktopRunLocked {
		t.Fatalf("stale signed renewal was accepted: %v", err)
	}
}

func TestDesktopRunRejectsResultsFromBeforeClockDiscontinuity(t *testing.T) {
	for _, delta := range []time.Duration{-time.Second, desktopObservationGap + time.Second} {
		t.Run(delta.String(), func(t *testing.T) {
			run, now := desktopRunFixture(t)
			first := DesktopLeaseClaims{Sequence: 1, Expires: now.Add(time.Hour).Unix()}
			if err := run.applyLease(0, "signed-lease", first, nil); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(delta)
			if run.View().State != DesktopRunLocked {
				t.Fatal("clock discontinuity left existing work authorized")
			}
			second := DesktopLeaseClaims{Sequence: 2, Expires: now.Add(time.Hour).Unix()}
			if err := run.applyLease(0, "second-lease", second, nil); !errors.Is(err, ErrDesktopRuntime) || run.View().State != DesktopRunLocked {
				t.Fatalf("old response reopened a locked run: %v", err)
			}
			if err := run.applyLease(1, "second-lease", second, nil); err != nil || run.View().State != DesktopRunActive {
				t.Fatalf("fresh response did not recover the run: %v", err)
			}
			run.Lock()
			second.Sequence++
			if err := run.applyLease(1, "second-lease", second, nil); !errors.Is(err, context.Canceled) || run.View().State != DesktopRunLocked {
				t.Fatalf("canceled run accepted a late result: %v", err)
			}
		})
	}
}

func TestDesktopRunDefinitiveDenialAndRunReplacement(t *testing.T) {
	run, now := desktopRunFixture(t)
	if err := run.newRunIdentity(); err != nil {
		t.Fatal(err)
	}
	if err := run.applyLease(0, "signed-lease", DesktopLeaseClaims{Sequence: 1, Expires: now.Add(time.Hour).Unix()}, nil); err != nil {
		t.Fatal(err)
	}
	denied := &DesktopAPIError{Status: http.StatusForbidden, RetryAfter: time.Minute}
	if err := run.applyLease(0, "", DesktopLeaseClaims{}, denied); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	if view := run.View(); view.State != DesktopRunLocked || !view.NextAttempt.Equal(now.Add(time.Minute)) {
		t.Fatalf("denial did not lock immediately or preserve retry time: %+v", view)
	}
	previous := run.request
	stale := &DesktopAPIError{Status: http.StatusConflict, Code: "desktop_run_stale"}
	if err := run.applyLease(0, "", DesktopLeaseClaims{}, stale); !errors.Is(err, stale) {
		t.Fatal(err)
	}
	if run.request.RunID == previous.RunID || run.request.RunKey == previous.RunKey || run.claims.Sequence != 0 {
		t.Fatal("replacement retained the stale running identity")
	}
}

func TestDesktopManualRefreshPreservesCurrentLease(t *testing.T) {
	run, now := desktopRunFixture(t)
	claims := DesktopLeaseClaims{Sequence: 1, Expires: now.Add(time.Hour).Unix(), Features: []string{"desktop.use"}}
	if err := run.applyLease(0, "signed-lease", claims, nil); err != nil {
		t.Fatal(err)
	}
	before := run.View()
	run.RequestRefresh()
	after := run.View()
	if after.State != DesktopRunActive || after.Sequence != before.Sequence || !after.Deadline.Equal(before.Deadline) || !after.NextAttempt.Equal(*now) {
		t.Fatalf("manual check changed admission before a reply: %+v", after)
	}
}

func TestRevokeStopsWorkUntilLockFinishes(t *testing.T) {
	run, now := desktopRunFixture(t)
	claims := DesktopLeaseClaims{Sequence: 4, Expires: now.Add(time.Hour).Unix(), Features: []string{"desktop.use"}}
	if err := run.applyLease(0, "signed-lease", claims, nil); err != nil {
		t.Fatal(err)
	}
	run.Revoke()
	view := run.View()
	if view.State != DesktopRunRevoking || view.Sequence != claims.Sequence || !view.Deadline.IsZero() || view.Features != nil {
		t.Fatalf("revoked run did not keep its generation visible: %+v", view)
	}
	if _, _, err := run.SignComponent(hublicense.Challenge{}, "desktop.use"); !errors.Is(err, ErrDesktopLicense) {
		t.Fatalf("revoked run signed a component proof: %v", err)
	}
	if err := run.Update(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("revoked run renewed its licence: %v", err)
	}
	if err := run.applyLease(0, "late-lease", DesktopLeaseClaims{Sequence: 5, Expires: now.Add(time.Hour).Unix()}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("revoked run accepted a late result: %v", err)
	}
	result := make(chan error, 1)
	go func() { result <- run.WatchComponent(make(chan struct{}), claims.Sequence, nil, nil) }()
	select {
	case err := <-result:
		if !errors.Is(err, ErrDesktopLicense) {
			t.Fatalf("component watch survived revocation: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("component watch survived revocation")
	}
	run.Lock()
	if view := run.View(); view.State != DesktopRunLocked {
		t.Fatalf("lock did not finish the revocation: %+v", view)
	}
}

// 日志要能和 cf-auth 审计里的 run_id / operation_id 对上，但只输出短前缀。
func TestDesktopRunDescribeForLogs(t *testing.T) {
	var nilRun *DesktopRun
	if got := nilRun.Describe(); got != "run=- op=- seq=0" {
		t.Fatalf("nil run describe: %q", got)
	}
	run := &DesktopRun{
		request:   DesktopLeaseRequest{RunID: "0123456789abcdef", TakeoverRunID: "previous"},
		operation: "fedcba9876543210",
		claims:    DesktopLeaseClaims{Sequence: 3},
	}
	got := run.Describe()
	for _, want := range []string{"run=01234567", "op=fedcba98", "seq=3", "takeover=true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("describe %q missing %q", got, want)
		}
	}
	if strings.Contains(got, "0123456789abcdef") {
		t.Fatalf("describe leaked the full run id: %q", got)
	}
}

// 续期节奏：常规 70 分钟许可在 1 小时后开始续（距到期还有 10 分钟）；
// 比 1 小时更短的许可要提前 5 分钟续，不能等到到期那一刻才动。
func TestRenewalSchedule(t *testing.T) {
	cases := []struct {
		name  string
		ttl   time.Duration
		check func(t *testing.T, now, next time.Time)
	}{
		{"70 分钟许可", 70 * time.Minute, func(t *testing.T, now, next time.Time) {
			if !next.Equal(now.Add(time.Hour)) {
				t.Fatalf("next = %s, want %s", next, now.Add(time.Hour))
			}
		}},
		{"30 分钟许可", 30 * time.Minute, func(t *testing.T, now, next time.Time) {
			want := now.Add(25 * time.Minute)
			if !next.Equal(want) {
				t.Fatalf("next = %s, want %s", next, want)
			}
			// 必须在到期前，否则 observe() 会先把运行锁住。
			if !next.Before(now.Add(30 * time.Minute)) {
				t.Fatalf("renewal scheduled at/after expiry: %s", next)
			}
		}},
		{"2 分钟许可", 2 * time.Minute, func(t *testing.T, now, next time.Time) {
			// 提前量大于有效期时不能退化成每个 tick 都续。
			if !next.Equal(now.Add(time.Minute)) {
				t.Fatalf("next = %s, want %s", next, now.Add(time.Minute))
			}
		}},
	}
	for _, scenario := range cases {
		t.Run(scenario.name, func(t *testing.T) {
			run, now := desktopRunFixture(t)
			claims := DesktopLeaseClaims{Sequence: 1, Expires: now.Add(scenario.ttl).Unix(),
				Features: []string{"desktop.use"}, PolicyRevision: 1}
			if err := run.applyLease(0, "lease", claims, nil); err != nil {
				t.Fatal(err)
			}
			if got := run.View(); got.State != DesktopRunActive {
				t.Fatalf("state = %s", got.State)
			}
			scenario.check(t, *now, run.View().NextAttempt)
		})
	}
}

// 释放失败（例如访问令牌过期返回 401）时不能丢掉本地许可缓存：下一次启动要靠它
// 认出「这是本机上一次的会话」并自动接管。
func TestFailedReleaseKeepsLeaseCacheForAutoTakeover(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
	}))
	defer server.Close()

	deviceKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, deviceJKT, err := desktopDeviceKey(deviceKey)
	if err != nil {
		t.Fatal(err)
	}
	identity := &DesktopIdentity{
		backend: store.NewMemorySecrets(), prefix: "test/close",
		credentials: OAuthCredentials{Subject: "account", AccessToken: "token"},
		client:      &OAuthClient{issuer: server.URL, clientID: "desktop-client", http: server.Client()},
	}
	identity.saveLease(cachedLease{RunID: "00000000-0000-4000-8000-00000000000c", DeviceJKT: deviceJKT})
	device := DesktopDevice{
		ID: "00000000-0000-4000-8000-000000000001", State: "approved",
		DeviceJKT: deviceJKT, BindingGeneration: 1,
	}
	run, err := NewDesktopRun(identity, &hublicense.Trust{}, device, deviceKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Close(t.Context()); err == nil {
		t.Fatal("close reported success against a failing server")
	}
	if cached, ok := identity.loadLease(); !ok || cached.RunID != "00000000-0000-4000-8000-00000000000c" {
		t.Fatalf("lease cache dropped on failed release: %+v %v", cached, ok)
	}
	if run.View().State != DesktopRunLocked {
		t.Fatalf("run stayed %s after close", run.View().State)
	}
}

// 只有 401 才值得刷新后重试；其他失败（409/500）刷新也解决不了。
func TestReleaseNeedsRefreshOnlyForExpiredToken(t *testing.T) {
	if !releaseNeedsRefresh(&DesktopAPIError{Status: http.StatusUnauthorized, Code: "invalid_token"}) {
		t.Fatal("401 must trigger a refresh")
	}
	for _, err := range []error{
		nil,
		&DesktopAPIError{Status: http.StatusConflict, Code: "desktop_run_stale"},
		&DesktopAPIError{Status: http.StatusInternalServerError},
		ErrDesktopRuntime,
	} {
		if releaseNeedsRefresh(err) {
			t.Fatalf("%v should not refresh", err)
		}
	}
}
