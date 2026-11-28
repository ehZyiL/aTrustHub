package vpn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
)

func TestSavedSessionScopeAndLogoutInvalidateLateWrites(t *testing.T) {
	ctx := context.Background()
	states := NewMemorySessionStates()
	key := SessionKeyFor(model.AccessPoint{ID: "point", Server: "VPN.Example.", Username: "user"})
	if key.Server != "vpn.example" || key.Port != 443 || key.Protocol != "atrust" {
		t.Fatal(key)
	}
	lease, err := states.lease(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.save(ctx, SessionAuth, []byte(`{"cookie":"marker"}`)); err != nil {
		t.Fatal(err)
	}
	wrong := key
	wrong.Username = "other"
	other, err := states.lease(ctx, wrong)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.load(ctx, SessionAuth); !errors.Is(err, contract.ErrSessionScope) {
		t.Fatal("scope mismatch accepted", err)
	}
	if err := states.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := lease.save(ctx, SessionAuth, []byte(`{"late":true}`)); !errors.Is(err, contract.ErrSessionStale) {
		t.Fatal("logout resurrected", err)
	}
	fresh, err := states.lease(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.load(ctx, SessionAuth); !errors.Is(err, contract.ErrSessionNotFound) {
		t.Fatal(err)
	}
}

func TestLegacyFileSessionRemainsReadableButMalformedIsNotMissing(t *testing.T) {
	dir := t.TempDir()
	key := SessionKeyFor(model.AccessPoint{ID: "point", Server: "vpn.example", Username: "user"})
	files := FileSessionStateStore{Dir: dir}
	path, err := files.path(key, SessionAuth)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"cookies":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := files.Load(context.Background(), key, SessionAuth); err != nil || len(data) == 0 {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{broken`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Load(context.Background(), key, SessionAuth); !errors.Is(err, contract.ErrSessionCorrupt) {
		t.Fatal("bad file treated as absent", err)
	}
}
