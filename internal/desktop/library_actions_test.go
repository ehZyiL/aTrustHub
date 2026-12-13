package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/library"
)

func TestBrowserLaunchHistoryRecordsOnlySuccessfulLaunch(t *testing.T) {
	a := layoutApp(t)
	id := a.cfg.Points[0].ID
	launches := 0
	launch := func() error { launches++; return nil }
	if err := a.launchWebsite("门户", "https://portal.test/", id, "", launch); err != nil {
		t.Fatal(err)
	}
	d := a.librarySnapshot()
	if launches != 1 || len(d.Local.Recents) != 1 || d.Local.Recents[0].Name != "门户" || d.Local.Recents[0].PointRef != d.PointRef(id) {
		t.Fatal("successful launch not recorded once")
	}
	if err := a.launchWebsite("失败", "https://failed.test/", id, "", func() error { return errors.New("test launch failure") }); err == nil {
		t.Fatal("launch error hidden")
	}
	if len(a.librarySnapshot().Local.Recents) != 1 {
		t.Fatal("failed launch added history")
	}
	if err := a.launchWebsite("", "about:blank", id, "", launch); err != nil {
		t.Fatal(err)
	}
	if len(a.librarySnapshot().Local.Recents) != 1 {
		t.Fatal("blank page became a website")
	}
}

func TestHistorySaveFailureDoesNotRelaunchBrowser(t *testing.T) {
	a := layoutApp(t)
	a.libraryCommands()
	path := filepath.Join(a.store.Dir(), library.FileName)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "block"), []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	launches := 0
	if err := a.launchWebsite("门户", "https://portal.test/", a.cfg.Points[0].ID, "", func() error { launches++; return nil }); err != nil {
		t.Fatal("successful launch became a launch failure", err)
	}
	if launches != 1 || !strings.Contains(a.lastToast(), "已打开，但最近记录未保存") || len(a.librarySnapshot().Local.Recents) != 0 {
		t.Fatal("save failure caused retry or false history", a.lastToast())
	}
}

func TestReopeningUnboundRecentRetainsOrganizationalPointReference(t *testing.T) {
	a := layoutApp(t)
	a.browserOpened("旧门户", "https://old.test/", "", "", "portable-orphan-ref")
	d := a.librarySnapshot()
	if len(d.Local.Recents) != 1 || d.Local.Recents[0].PointRef != "portable-orphan-ref" {
		t.Fatal("lost orphan identity while opening through a chosen route")
	}
}
