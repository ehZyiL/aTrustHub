package relay

import (
	"context"
	"errors"
	"testing"
)

// deleteFailPersistence refuses secret deletion until the test allows it.
type deleteFailPersistence struct {
	*fakePersistence
	failDelete bool
}

func (p *deleteFailPersistence) DeleteSecret(key string) error {
	if p.failDelete {
		return errors.New("秘密存储只读（测试注入）")
	}
	return p.fakePersistence.DeleteSecret(key)
}

// TestDisableReportsFailedSecretDeletion: a close whose identity deletion failed
// must not claim that all local material is gone, and the retry must finish it
// without restoring the share.
func TestDisableReportsFailedSecretDeletion(t *testing.T) {
	base, sink, nets, c, _ := setupShare(t)
	p := &deleteFailPersistence{fakePersistence: base}
	c.persist = p
	ctx := context.Background()
	if err := c.Enable(ctx, EnableOptions{PointID: "p1"}); err != nil {
		t.Fatal(err)
	}
	p.failDelete = true
	err := c.Disable(ctx)
	if err == nil {
		t.Fatal("a failed secret deletion must be reported")
	}
	view := c.View()
	if view.FailureCode != "secrets" || !view.SecretDeletionPending {
		t.Fatalf("view did not report the pending deletion: %+v", view)
	}
	if view.Enabled || view.State != StateOff {
		t.Fatalf("a failed deletion must still leave the share closed: %+v", view)
	}
	if base.secretCount() == 0 {
		t.Fatal("the injected failure did not keep the secrets")
	}
	// A new enable must not overwrite the pending deletion with another share.
	if err := c.Enable(ctx, EnableOptions{PointID: "p1"}); err == nil {
		t.Fatal("a new enable was accepted while the previous identity was pending deletion")
	}
	p.failDelete = false
	if err := c.RetryDropSecrets(); err != nil {
		t.Fatalf("RetryDropSecrets: %v", err)
	}
	if base.secretCount() != 0 {
		t.Fatalf("retry left %d secrets", base.secretCount())
	}
	if view := c.View(); view.FailureCode != "" || view.SecretDeletionPending || view.Enabled {
		t.Fatalf("retry did not clear the pending deletion: %+v", view)
	}
	// The retry never restarts a listener.
	if view := c.View(); view.State != StateOff {
		t.Fatalf("retry restarted the share: %+v", view)
	}
	c2 := newTestController(t, base, sink, nets)
	if err := c2.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if view := c2.View(); view.State != StateOff || view.Enabled {
		t.Fatalf("a closed share restored itself: %+v", view)
	}
}

// A share that was never closed has nothing pending.
func TestRetryDropSecretsIsANoOpWithoutPendingDeletion(t *testing.T) {
	_, _, _, c, _ := setupShare(t)
	if err := c.RetryDropSecrets(); err != nil {
		t.Fatalf("RetryDropSecrets: %v", err)
	}
	if c.View().SecretDeletionPending {
		t.Fatal("no deletion was pending")
	}
}

// A freshly built controller with a persisted enabled intent reports Waiting,
// never an empty state, without opening a listener.
func TestNewControllerReportsWaitingForPersistedIntent(t *testing.T) {
	p := newFakePersistence()
	p.settings = Settings{Enabled: true, Paused: true, ShareID: "share-1", Fingerprint: "f", PreferredIPv4: "192.168.1.2"}
	c := NewController(p, newFakeSink("p1"), &fakeNets{list: []Interface{{Name: "wlan0", IPv4: "192.168.1.2"}}}, nil, nil)
	if got := c.View().State; got != StateWaiting {
		t.Fatalf("state = %q, want waiting", got)
	}
	if c.View().Paused != true || !c.View().Enabled {
		t.Fatalf("view lost the intent: %+v", c.View())
	}
}
