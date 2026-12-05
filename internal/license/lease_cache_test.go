package license

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/mythologyli/zju-connect/hublicense"
)

type leaseCacheFixture struct {
	run       *DesktopRun
	identity  *DesktopIdentity
	trust     *hublicense.Trust
	now       *time.Time
	deviceKey *ecdsa.PrivateKey
	runKey    *ecdsa.PrivateKey
	sign      func(now time.Time, ttl time.Duration, mutate func(map[string]any)) string
}

func TestOfflineLeaseCacheAdoptsUnexpiredLease(t *testing.T) {
	fixture := newLeaseCacheFixture(t)
	now := *fixture.now

	// 许可必须与缓存里的 run_id / 运行密钥一致，所以先定身份再签发。
	fixture.run.request.RunID = "00000000-0000-4000-8000-0000000000aa"
	fixture.run.request.RunKey = fixture.runKey
	token := fixture.sign(now, 70*time.Minute, nil)
	fixture.run.token = token
	_, deviceJKT, err := desktopDeviceKey(fixture.deviceKey)
	if err != nil {
		t.Fatal(err)
	}
	fixture.run.claims = DesktopLeaseClaims{Sequence: 1, Expires: now.Add(70 * time.Minute).Unix(),
		DeviceJKT: deviceJKT, Features: []string{"desktop.use"}}
	fixture.run.persistLeaseCache()
	if _, ok := fixture.identity.loadLease(); !ok {
		t.Fatal("lease was not cached")
	}

	// 新进程：新的 run_id/run_key，拿不到服务端答复时用缓存许可顶上。
	restored := fixture.newRun()
	if err := restored.adoptCachedLease(now); err != nil {
		t.Fatalf("adopt failed: %v", err)
	}
	view := restored.View()
	if view.State != DesktopRunActive || view.Sequence != 1 {
		t.Fatalf("unexpected restored state %+v", view)
	}
	if restored.request.RunID != "00000000-0000-4000-8000-0000000000aa" {
		t.Fatalf("restored run did not reuse the cached run id: %q", restored.request.RunID)
	}
	if restored.token != token {
		t.Fatal("restored run did not keep the cached licence")
	}
}

func TestOfflineLeaseCacheRejectsExpiredAndClears(t *testing.T) {
	fixture := newLeaseCacheFixture(t)
	now := *fixture.now
	fixture.identity.saveLease(cachedLease{License: fixture.sign(now, time.Minute, nil),
		RunID: fixture.run.request.RunID, RunKey: pemKey(t, fixture.run.request.RunKey),
		Expires: now.Add(time.Minute).Unix()})
	if err := fixture.newRun().adoptCachedLease(now.Add(time.Minute)); err == nil {
		t.Fatal("expired cache was adopted")
	}
	if _, ok := fixture.identity.loadLease(); ok {
		t.Fatal("expired cache was not cleared")
	}
}

func TestOfflineLeaseCacheClearedOnLock(t *testing.T) {
	fixture := newLeaseCacheFixture(t)
	fixture.identity.saveLease(cachedLease{License: "x", RunID: "y", RunKey: "z", Expires: 1})
	fixture.run.lock()
	if _, ok := fixture.identity.loadLease(); ok {
		t.Fatal("lock kept the offline cache; a rejection must not be bypassed")
	}
}

func TestTransportErrorsOnly(t *testing.T) {
	adoptable := []error{errDesktopTransport, context.DeadlineExceeded, ErrOAuthNotSent,
		&DesktopAPIError{Status: 502}, &DesktopAPIError{Status: 503}, &DesktopAPIError{Status: 504}}
	for _, err := range adoptable {
		if !restoreableTransportError(err) {
			t.Fatalf("%v should allow the offline cache", err)
		}
	}
	blocked := []error{
		nil,
		context.Canceled,
		// 服务端自己的 500 是 bug，不能当成「服务暂时不可用」拿旧许可续命。
		&DesktopAPIError{Status: 500},
		&DesktopAPIError{Status: 501},
		&DesktopAPIError{Status: 403, Code: "desktop_device_paused"},
		&DesktopAPIError{Status: 409, Code: "desktop_run_stale"},
		ErrDesktopLicense,
		ErrDesktopIdentityStore,
		ErrDesktopRuntime,
		ErrOAuthDenied,
		ErrOAuthRefresh,
		ErrOAuthRefreshUncertain,
		ErrDesktopDevice,
	}
	for _, err := range blocked {
		if restoreableTransportError(err) {
			t.Fatalf("%v must not be masked by the offline cache", err)
		}
	}
}

func TestRestoreDesktopRunWhenDeviceLookupUnavailable(t *testing.T) {
	fixture := newLeaseCacheFixture(t)
	*fixture.now = time.Now()
	key, err := fixture.identity.DeviceKey("account")
	if err != nil {
		t.Fatal(err)
	}
	fixture.run.request.DeviceKey = key
	_, jkt, err := desktopDeviceKey(key)
	if err != nil {
		t.Fatal(err)
	}
	deadline := fixture.now.Add(time.Minute).Unix()
	fixture.run.request.BindingGeneration = 3
	fixture.run.token = fixture.sign(*fixture.now, time.Minute, func(claims map[string]any) { claims["device_jkt"] = jkt })
	fixture.run.claims = DesktopLeaseClaims{Expires: deadline, DeviceJKT: jkt}
	fixture.run.persistLeaseCache()
	config := DesktopBuildConfig{Trust: fixture.trust, Build: 1}
	restored, err := RestoreDesktopRun(fixture.identity, config, ErrOAuthNotSent)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.cancel()
	if view := restored.View(); view.State != DesktopRunActive || view.Deadline.Unix() != deadline || restored.request.BindingGeneration != 3 {
		t.Fatalf("restored run does not match the cached lease: %+v", view)
	}
	denied := &DesktopAPIError{Status: 403, Code: "desktop_service_denied"}
	if restored, err := RestoreDesktopRun(fixture.identity, config, denied); restored != nil || err != denied {
		t.Fatalf("restored after explicit denial: %v", err)
	}
	if _, ok := fixture.identity.loadLease(); ok {
		t.Fatal("denied startup left the cached lease intact")
	}
}

func newLeaseCacheFixture(t *testing.T) leaseCacheFixture {
	t.Helper()
	now := time.Unix(1800000000, 0)
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	jwk, err := json.Marshal(map[string]string{"kty": "RSA",
		"n": base64.RawURLEncoding.EncodeToString(privateKey.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privateKey.E)).Bytes())})
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := sha256.Sum256(jwk)
	kid := base64.RawURLEncoding.EncodeToString(fingerprint[:])
	config, err := ParseDesktopBuildConfig([]byte(`{"issuer":"` + testIssuer + `","clientId":"desktop-client","build":1,"publicKeys":["` +
		escapePEM(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})) + `"]}`))
	if err != nil {
		t.Fatal(err)
	}
	deviceKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, deviceJKT, err := desktopDeviceKey(deviceKey)
	if err != nil {
		t.Fatal(err)
	}
	identity := &DesktopIdentity{backend: store.NewMemorySecrets(), prefix: "test/desktop",
		credentials: OAuthCredentials{Subject: "account"}, client: &OAuthClient{issuer: testIssuer}}
	fixture := leaseCacheFixture{identity: identity, trust: config.Trust, now: &now, deviceKey: deviceKey}
	fixture.run = fixture.newRun()
	fixture.run.request.DeviceID = "00000000-0000-4000-8000-000000000001"
	fixture.run.request.BindingGeneration = 1
	fixture.run.request.Build = 1
	fixture.run.request.DeviceKey = deviceKey
	fixture.sign = func(at time.Time, ttl time.Duration, mutate func(map[string]any)) string {
		lease := fixture.run.request
		_, runJKT, err := desktopDeviceKey(lease.RunKey)
		if err != nil {
			t.Fatal(err)
		}
		payload := map[string]any{
			"iss": testIssuer, "aud": "connect-hub-runtime", "sub": "account",
			"service_id": "connect-hub-desktop", "device_id": lease.DeviceID, "run_id": lease.RunID,
			"cnf": map[string]string{"jkt": runJKT}, "device_jkt": deviceJKT,
			"features": []string{"desktop.use"}, "lease_seq": 1, "policy_revision": 1,
			"iat": at.Unix(), "nbf": at.Unix(), "exp": at.Unix() + int64(ttl.Seconds()),
			"jti": "00000000-0000-4000-8000-000000000003",
		}
		if mutate != nil {
			mutate(payload)
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		encoding := base64.RawURLEncoding
		header := `{"alg":"RS256","kid":"` + kid + `","typ":"connect-hub-license+jwt"}`
		unsigned := encoding.EncodeToString([]byte(header)) + "." + encoding.EncodeToString(raw)
		digest := sha256.Sum256([]byte(unsigned))
		signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return unsigned + "." + encoding.EncodeToString(signature)
	}
	return fixture
}

// newRun 造一个“刚启动”的运行状态：新的 run_id 与运行密钥，尚未取得许可。
func (fixture *leaseCacheFixture) newRun() *DesktopRun {
	runKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	fixture.runKey = runKey
	return &DesktopRun{
		identity: fixture.identity, trust: fixture.trust, subject: "account",
		ctx: ctx, cancel: cancel, now: func() time.Time { return *fixture.now }, phase: DesktopRunLocked,
		request: DesktopLeaseRequest{DeviceID: "00000000-0000-4000-8000-000000000001",
			BindingGeneration: 1, Build: 1, DeviceKey: fixture.deviceKey,
			RunID: "00000000-0000-4000-8000-0000000000bb", RunKey: runKey},
	}
}

func pemKey(t *testing.T, key *ecdsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func escapePEM(value []byte) string {
	encoded, _ := json.Marshal(string(value))
	return string(encoded[1 : len(encoded)-1])
}

// 用户主动退出（lock）会清掉许可缓存，但必须留下 run_id：下次登录时服务端报
// desktop_run_occupied，客户端要能认出「占用者就是本机上次那次」并自动接管。
func TestLastRunSurvivesLock(t *testing.T) {
	fixture := newLeaseCacheFixture(t)
	run := fixture.run
	run.request.RunID = "00000000-0000-4000-8000-0000000000cc"
	run.lock()
	if _, ok := fixture.identity.loadLease(); ok {
		t.Fatal("lock kept the licence cache")
	}
	if got := fixture.identity.lastRunID(); got != run.request.RunID {
		t.Fatalf("last run id = %q, want %q", got, run.request.RunID)
	}
	// 新进程（缓存已空）仍能从独立记录里拿到「本机上一次」。
	_, deviceJKT, err := desktopDeviceKey(fixture.deviceKey)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := NewDesktopRun(fixture.identity, fixture.trust, DesktopDevice{
		ID: "00000000-0000-4000-8000-000000000001", State: "approved",
		DeviceJKT: deviceJKT, BindingGeneration: 1,
	}, fixture.deviceKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	if restored.lastRunID != run.request.RunID {
		t.Fatalf("new run lost the previous run id: %q", restored.lastRunID)
	}
}

// 冷启动时凭据轮换结果未知（超时、响应丢失）：缓存许可还在有效期内就先接着用，
// 而不是把用户直接锁回登录页。网络抖一下不该等于「重新登录」。
func TestUncertainRefreshKeepsCachedLeaseOnColdStart(t *testing.T) {
	fixture := newLeaseCacheFixture(t)
	now := *fixture.now
	fixture.run.request.RunID = "00000000-0000-4000-8000-0000000000ab"
	fixture.run.request.RunKey = fixture.runKey
	fixture.run.token = fixture.sign(now, 70*time.Minute, nil)
	_, deviceJKT, err := desktopDeviceKey(fixture.deviceKey)
	if err != nil {
		t.Fatal(err)
	}
	fixture.run.claims = DesktopLeaseClaims{Sequence: 1, Expires: now.Add(70 * time.Minute).Unix(),
		DeviceJKT: deviceJKT, Features: []string{"desktop.use"}}
	fixture.run.persistLeaseCache()

	restored := fixture.newRun()
	err = restored.applyLease(0, "", DesktopLeaseClaims{}, ErrOAuthRefreshUncertain)
	if !errors.Is(err, ErrOAuthRefreshUncertain) {
		t.Fatalf("err = %v", err)
	}
	if view := restored.View(); view.State != DesktopRunDegraded {
		t.Fatalf("state = %v, want degraded (kept running on cached lease)", view.State)
	}
}

// 服务端回收了这个 run（典型：上次退出的释放请求成功、响应丢了）时，换新身份
// 立刻重试，不要先掉回 locked：那会停掉统一入口并重启，正在用的连接断一下。
func TestStaleRunRotatesIdentityWithoutLocking(t *testing.T) {
	fixture := newLeaseCacheFixture(t)
	now := *fixture.now
	run := fixture.run
	oldRunID := "00000000-0000-4000-8000-0000000000cd"
	run.request.RunID = oldRunID
	run.request.RunKey = fixture.runKey
	run.token = fixture.sign(now, 70*time.Minute, nil)
	_, deviceJKT, err := desktopDeviceKey(fixture.deviceKey)
	if err != nil {
		t.Fatal(err)
	}
	run.claims = DesktopLeaseClaims{Sequence: 5, Expires: now.Add(70 * time.Minute).Unix(),
		DeviceJKT: deviceJKT, Features: []string{"desktop.use"}}
	run.deadline = now.Add(70 * time.Minute)
	run.phase = DesktopRunActive

	err = run.applyLease(0, "", DesktopLeaseClaims{}, &DesktopAPIError{Status: http.StatusConflict, Code: "desktop_run_stale"})
	if err == nil {
		t.Fatal("stale error should be reported so the caller can log it")
	}
	if view := run.View(); view.State != DesktopRunActive {
		t.Fatalf("state = %v, want active (no lock flicker)", view.State)
	}
	if run.request.RunID == oldRunID {
		t.Fatal("run identity was not rotated")
	}
	if run.token == "" {
		t.Fatal("old lease was dropped: components would report invalid license during the swap")
	}
	if run.identity.lastRunID() == oldRunID {
		t.Fatal("released run was recorded as last run: it must not be auto-taken-over later")
	}
}
