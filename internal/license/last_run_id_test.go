package license

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"
	"time"

	"github.com/mythologyli/zju-connect/hublicense"

	"github.com/ehzyil/connect-hub/internal/store"
)

// 「本机上一次的 run_id」从许可缓存里恢复：客户端据此把「上次没退干净」与
// 「另一台机器在运行」区分开，前者自动接管、后者才让用户确认。
func TestLastRunIDComesFromLeaseCache(t *testing.T) {
	newIdentity := func() *DesktopIdentity {
		return &DesktopIdentity{backend: store.NewMemorySecrets(), prefix: "test/last-run",
			credentials: OAuthCredentials{Subject: "account"}}
	}
	deviceKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, deviceJKT, err := desktopDeviceKey(deviceKey)
	if err != nil {
		t.Fatal(err)
	}
	device := DesktopDevice{
		ID: "00000000-0000-4000-8000-000000000001", State: "approved",
		DeviceJKT: deviceJKT, BindingGeneration: 1,
	}

	identity := newIdentity()
	identity.saveLease(cachedLease{RunID: "00000000-0000-4000-8000-00000000000a", DeviceJKT: deviceJKT})
	run, err := NewDesktopRun(identity, &hublicense.Trust{}, device, deviceKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := run.LastRunID(); got != "00000000-0000-4000-8000-00000000000a" {
		t.Fatalf("LastRunID = %q", got)
	}

	// 缓存属于另一台设备：不能当成「本机上一次」，否则会误接管。
	other := newIdentity()
	other.saveLease(cachedLease{RunID: "00000000-0000-4000-8000-00000000000b", DeviceJKT: "some-other-thumbprint"})
	otherRun, err := NewDesktopRun(other, &hublicense.Trust{}, device, deviceKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := otherRun.LastRunID(); got != "" {
		t.Fatalf("foreign cache adopted: %q", got)
	}

	// 没有缓存（首次运行）：空。
	fresh, err := NewDesktopRun(newIdentity(), &hublicense.Trust{}, device, deviceKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := fresh.LastRunID(); got != "" {
		t.Fatalf("fresh run reports a previous id: %q", got)
	}
	var nilRun *DesktopRun
	if got := nilRun.LastRunID(); got != "" {
		t.Fatalf("nil run reports a previous id: %q", got)
	}
}

// 拿到许可就落盘 run_id：崩溃、超时、强杀都不会走 lock()，只在那里记会让下次
// 启动认不出「占用者是自己上次那次」，用户得多点一次「在这台机器上继续」。
func TestLastRunIDSavedOnIssueWithoutLock(t *testing.T) {
	identity := &DesktopIdentity{backend: store.NewMemorySecrets(), prefix: "test/last-run-issue",
		credentials: OAuthCredentials{Subject: "account"}}
	now := time.Unix(1800000000, 0)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run := &DesktopRun{
		identity: identity, subject: "account", ctx: ctx, cancel: cancel,
		now: func() time.Time { return now }, phase: DesktopRunLocked,
		request: DesktopLeaseRequest{RunID: "00000000-0000-4000-8000-0000000000ff"},
	}
	if err := run.applyLease(0, "lease", DesktopLeaseClaims{Sequence: 1, Expires: now.Add(time.Hour).Unix()}, nil); err != nil {
		t.Fatal(err)
	}
	if got := identity.lastRunID(); got != "00000000-0000-4000-8000-0000000000ff" {
		t.Fatalf("last-run not persisted on issue: %q", got)
	}
}
