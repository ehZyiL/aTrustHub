package desktop

import (
	"context"
	"testing"

	"github.com/ehzyil/connect-hub/internal/vpn"
)

// A refused access point must reach the relay controller as an untyped nil.
// The controller closes whatever Source it receives on the error path, and a
// typed nil *vpn.RelayShareSource would panic there instead of leaving the
// share waiting for the access point to log in.
func TestAcquireRelaySourceReturnsNilInterfaceWhenManagerRefuses(t *testing.T) {
	manager := vpn.NewManagerWithOptions(nil, nil, vpn.NewLogBus(8), nil, vpn.ManagerOptions{DeferredStart: true})
	t.Cleanup(manager.Close)
	a := &app{mgr: manager}
	source, err := a.acquireRelaySource(context.Background(), "not-connected")
	if err == nil {
		t.Fatal("acquiring an unconnected access point reported success")
	}
	if source != nil {
		t.Fatalf("source = %T, want an untyped nil on the error path", source)
	}
}

func TestAcquireRelaySourceWithoutManagerReturnsNilInterface(t *testing.T) {
	a := &app{}
	source, err := a.acquireRelaySource(context.Background(), "point-1")
	if err == nil {
		t.Fatal("acquiring without a manager reported success")
	}
	if source != nil {
		t.Fatalf("source = %T, want an untyped nil", source)
	}
}
