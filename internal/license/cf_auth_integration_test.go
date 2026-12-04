package license

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/mythologyli/zju-connect/hublicense"
)

type cfAuthLocalTransport struct{ target *url.URL }

func (transport cfAuthLocalTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	forward := request.Clone(request.Context())
	forward.URL.Scheme, forward.URL.Host = transport.target.Scheme, transport.target.Host
	forward.Host = transport.target.Host
	return http.DefaultTransport.RoundTrip(forward)
}

func TestCFAuthDesktopLifecycle(t *testing.T) {
	checkout := os.Getenv("CF_AUTH_TEST_CHECKOUT")
	if checkout == "" {
		t.Skip("set CF_AUTH_TEST_CHECKOUT to a cf-auth checkout with npm dependencies")
	}
	checkout, err := filepath.Abs(checkout)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	fixture := exec.CommandContext(ctx, "node", "testdata/cf_auth_desktop.mjs", checkout)
	fixture.Stderr = os.Stderr
	stdout, err := fixture.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = fixture.Wait() }()
	var session struct{ Address, Subject, AccessToken, AdminToken, UserToken, PublicKey string }
	if err := json.NewDecoder(stdout).Decode(&session); err != nil {
		t.Fatal("cannot start cf-auth fixture:", err)
	}
	local, err := url.Parse(session.Address)
	if err != nil {
		t.Fatal(err)
	}
	client := &OAuthClient{issuer: testIssuer, clientID: "desktop-client", http: &http.Client{Transport: cfAuthLocalTransport{local}}}
	credentials := OAuthCredentials{Subject: session.Subject, AccessToken: session.AccessToken, RefreshToken: "fixture-refresh"}
	configJSON, err := json.Marshal(map[string]any{"issuer": testIssuer, "clientId": "desktop-client", "build": 1, "publicKeys": []string{session.PublicKey}})
	if err != nil {
		t.Fatal(err)
	}
	config, err := ParseDesktopBuildConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	newKey := func() *ecdsa.PrivateKey {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	identity, err := OpenDesktopIdentity(client, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.Remember(credentials); err != nil {
		t.Fatal(err)
	}
	device, deviceKey, _, err := identity.EnsureDevice(ctx, "Cross-repo test desktop", false)
	if err != nil || device.State != "pending" {
		t.Fatalf("device registration: state %q, error %v", device.State, err)
	}
	approve := func() {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, testIssuer+"/api/admin/desktop/"+device.ID+"/approve", bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+session.AdminToken)
		request.Header.Set("Origin", testIssuer)
		request.Header.Set("Content-Type", "application/json")
		response, err := client.http.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("device approval: HTTP %d", response.StatusCode)
		}
	}
	approve()
	devices, _, err := client.DesktopDevices(ctx, credentials.AccessToken)
	if err != nil || len(devices) != 1 || devices[0].ID != device.ID || devices[0].State != "approved" {
		t.Fatalf("approved device lookup failed: %v", err)
	}
	lease := DesktopLeaseRequest{
		DeviceID: device.ID, BindingGeneration: devices[0].BindingGeneration, DeviceKey: deviceKey, RunKey: newKey(), Build: 1,
		RunID: "00000000-0000-4000-a000-000000000001", OperationID: "00000000-0000-4000-a000-000000000002",
	}
	issue := func(sequence int64) string {
		t.Helper()
		token, err := client.IssueDesktopLease(ctx, credentials, lease)
		if err != nil {
			t.Fatal(err)
		}
		claims, err := client.VerifyDesktopLease(token, config.Trust, credentials.Subject, lease, time.Now())
		if err != nil || claims.Sequence != sequence || !claims.Allows("desktop.use") {
			t.Fatalf("lease sequence %d: got %d, error %v", sequence, claims.Sequence, err)
		}
		return token
	}
	first := issue(1)
	if issue(1) != first {
		t.Fatal("idempotent retry returned a different token")
	}
	lease.OperationID = "00000000-0000-4000-a000-000000000003"
	issue(2)
	// 管理员调整设备额度会把 policy_revision 加一。许可仍然必须可用：旧客户端
	// 钉死初始值 1，会在任何一次策略调整后永久拒绝续期。
	policy, err := http.NewRequestWithContext(ctx, http.MethodPut, testIssuer+"/api/admin/desktop/"+device.ID+"/policy",
		bytes.NewBufferString(`{"maxDevices":3,"enabled":true}`))
	if err != nil {
		t.Fatal(err)
	}
	policy.Header.Set("Authorization", "Bearer "+session.AdminToken)
	policy.Header.Set("Origin", testIssuer)
	policy.Header.Set("Content-Type", "application/json")
	policyResponse, err := client.http.Do(policy)
	if err != nil {
		t.Fatal(err)
	}
	_ = policyResponse.Body.Close()
	if policyResponse.StatusCode != http.StatusOK {
		t.Fatalf("device policy update: HTTP %d", policyResponse.StatusCode)
	}
	lease.OperationID = "00000000-0000-4000-a000-000000000006"
	afterPolicy := issue(3)
	policyClaims, err := client.VerifyDesktopLease(afterPolicy, config.Trust, credentials.Subject, lease, time.Now())
	if err != nil || policyClaims.PolicyRevision < 2 {
		t.Fatalf("licence after policy change: revision %d, error %v", policyClaims.PolicyRevision, err)
	}
	lease.OperationID = "00000000-0000-4000-a000-000000000004"
	if err := client.ReleaseDesktopLease(ctx, credentials, lease); err != nil {
		t.Fatal(err)
	}
	lease.OperationID = "00000000-0000-4000-a000-000000000005"
	_, err = client.IssueDesktopLease(ctx, credentials, lease)
	var apiError *DesktopAPIError
	if !errors.As(err, &apiError) || apiError.Code != "desktop_run_stale" {
		t.Fatalf("released runtime reuse: %v", err)
	}
	lease.RunID = "00000000-0000-4000-a000-000000000007"
	lease.RunKey = newKey()
	lease.OperationID = "00000000-0000-4000-a000-000000000008"
	issue(4)
	occupied := lease.RunID
	lease.RunID = "00000000-0000-4000-a000-000000000009"
	lease.RunKey = newKey()
	lease.OperationID = "00000000-0000-4000-a000-000000000010"
	_, err = client.IssueDesktopLease(ctx, credentials, lease)
	if !errors.As(err, &apiError) || apiError.Code != "desktop_run_occupied" {
		t.Fatalf("expected runtime conflict: %v", err)
	}
	lease.TakeoverRunID = occupied
	issue(5)
	lease.OperationID = "00000000-0000-4000-a000-000000000011"
	if err := client.ReleaseDesktopLease(ctx, credentials, lease); err != nil {
		t.Fatal(err)
	}
	approved, _, _, err := identity.EnsureDevice(ctx, "Cross-repo test desktop", false)
	if err != nil || approved != devices[0] {
		t.Fatalf("active device lookup: %v", err)
	}
	run, err := NewDesktopRun(identity, config.Trust, approved, deviceKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer run.Lock()
	challenge, err := hublicense.NewChallenge("fixture", "component", "start")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := run.SignComponent(challenge, "desktop.use"); !errors.Is(err, ErrDesktopLicense) {
		t.Fatalf("locked run signed component proof: %v", err)
	}
	if err := run.Update(ctx); err != nil {
		t.Fatal(err)
	}
	proof, sequence, err := run.SignComponent(challenge, "desktop.use")
	if err != nil || sequence != 6 {
		t.Fatalf("component signature at sequence %d: %v", sequence, err)
	}
	if _, err := config.Trust.VerifyProof(challenge, proof, time.Now(), "desktop.use"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run.SignComponent(challenge, "relay.share"); !errors.Is(err, ErrDesktopLicense) {
		t.Fatalf("run signed for missing feature: %v", err)
	}
	unbind, err := http.NewRequestWithContext(ctx, http.MethodPost, testIssuer+"/api/session/desktop/devices/"+device.ID+"/unbind",
		bytes.NewBufferString(`{"bindingGeneration":1}`))
	if err != nil {
		t.Fatal(err)
	}
	unbind.AddCookie(&http.Cookie{Name: "__Host-cf_auth_session", Value: session.UserToken})
	unbind.Header.Set("Origin", testIssuer)
	unbind.Header.Set("Content-Type", "application/json")
	unboundResponse, err := client.http.Do(unbind)
	if err != nil {
		t.Fatal(err)
	}
	_ = unboundResponse.Body.Close()
	if unboundResponse.StatusCode != http.StatusOK {
		t.Fatalf("unbind: HTTP %d", unboundResponse.StatusCode)
	}
	run.RequestRefresh()
	err = run.Update(ctx)
	if !errors.As(err, &apiError) || apiError.Code != "desktop_device_unapproved" || run.View().State != DesktopRunLocked {
		t.Fatalf("old run kept its licence after unbind: %v", err)
	}
	unbound, _, _, err := identity.EnsureDevice(ctx, "Cross-repo test desktop", false)
	if err != nil || unbound.State != "unbound" || unbound.BindingGeneration <= approved.BindingGeneration {
		t.Fatalf("background device check did not preserve unbound state: %+v, %v", unbound, err)
	}
	reapplied, _, _, err := identity.EnsureDevice(ctx, "Cross-repo test desktop", true)
	if err != nil || reapplied.ID != device.ID || reapplied.State != "pending" || reapplied.BindingGeneration < unbound.BindingGeneration {
		t.Fatalf("explicit retry did not reapply for the same device: %+v, %v", reapplied, err)
	}
	approve()
	run.RequestRefresh()
	err = run.Update(ctx)
	if !errors.As(err, &apiError) || apiError.Code != "desktop_binding_stale" || run.View().State != DesktopRunLocked {
		t.Fatalf("old run reused a new binding: %v", err)
	}
	rebound, _, _, err := identity.EnsureDevice(ctx, "Cross-repo test desktop", false)
	if err != nil || rebound.State != "approved" || rebound.BindingGeneration <= approved.BindingGeneration {
		t.Fatalf("device check did not pick up the new binding: %+v, %v", rebound, err)
	}
	newRun, err := NewDesktopRun(identity, config.Trust, rebound, deviceKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer newRun.Lock()
	if err := newRun.Update(ctx); err != nil || newRun.View().State != DesktopRunActive {
		t.Fatalf("new binding cannot obtain a licence: %v", err)
	}
	if err := newRun.Close(ctx); err != nil || newRun.View().State != DesktopRunLocked {
		t.Fatalf("run did not close and lock: %v", err)
	}
}
