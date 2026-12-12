package desktop

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/backup"
	"github.com/ehzyil/connect-hub/internal/model"
)

// desktopDAV 是桌面端测试用的极简 WebDAV：够备份同步跑完一轮。
type desktopDAV struct {
	mu          sync.Mutex
	files       map[string][]byte
	n           int
	requireAuth bool
	user, pass  string
}

func (d *desktopDAV) authorized(r *http.Request) bool {
	if !d.requireAuth {
		return true
	}
	user, pass, ok := r.BasicAuth()
	return ok && user == d.user && pass == d.pass
}

func (d *desktopDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.authorized(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case "MKCOL":
		w.WriteHeader(http.StatusCreated)
	case "PROPFIND":
		var body strings.Builder
		if data, ok := d.files[r.URL.Path]; ok {
			fmt.Fprintf(&body, `<d:response><d:href>%s</d:href><d:propstat><d:prop><d:getcontentlength>%d</d:getcontentlength><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, r.URL.Path, len(data))
		}
		if r.Header.Get("Depth") == "1" {
			for name, data := range d.files {
				if strings.HasPrefix(name, r.URL.Path) && name != r.URL.Path {
					fmt.Fprintf(&body, `<d:response><d:href>%s</d:href><d:propstat><d:prop><d:getcontentlength>%d</d:getcontentlength><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, name, len(data))
				}
			}
		}
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">` + body.String() + `</d:multistatus>`))
	case "GET":
		data, ok := d.files[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(data)
	case "PUT":
		data, _ := io.ReadAll(r.Body)
		d.files[r.URL.Path] = data
		d.n++
		w.WriteHeader(http.StatusCreated)
	case "MOVE":
		destination, _ := url.Parse(r.Header.Get("Destination"))
		d.files[destination.Path] = d.files[r.URL.Path]
		delete(d.files, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	case "DELETE":
		delete(d.files, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// configureBackupForTest 走和界面一样的路径配置远端，但不等后台线程。
func configureBackupForTest(t *testing.T, a *app, endpoint, user, password, passphrase string) {
	t.Helper()
	p := &a.backupPanel
	p.mu.Lock()
	p.endpoint = endpoint
	p.user = user
	p.remoteDir = ""
	p.password = password
	p.passphrase = passphrase
	p.remember = true
	p.loaded = true
	p.mu.Unlock()
	a.applyBackupSettings()
}

// waitBackup 轮询等待后台操作结束。
func waitBackup(t *testing.T, a *app, timeout time.Duration, done func(backupView) bool) backupView {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		view := a.viewBackup()
		if !view.busy && done(view) {
			return view
		}
		time.Sleep(20 * time.Millisecond)
	}
	view := a.viewBackup()
	t.Fatalf("等待备份操作超时：message=%q failure=%q", view.message, view.failure)
	return view
}

func TestBackupPanelLocalAndSyncThroughApp(t *testing.T) {
	a := testApp(t)
	dav := &desktopDAV{files: map[string][]byte{}}
	server := httptest.NewServer(dav)
	defer server.Close()

	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = append(cfg.Points, model.AccessPoint{ID: "p1", Name: "接入点 A",
			Server: "a.example.com", Port: 443, Username: "u", InPool: true})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.setConfig(a.store.Config())
	configureBackupForTest(t, a, server.URL+"/dav", "u1", "dav-pw", "口令123")

	// 本地备份：写出文件。
	a.backupLocalAction()
	waitBackup(t, a, 20*time.Second, func(view backupView) bool {
		return len(view.snapshots) > 0
	})
	entries, err := os.ReadDir(filepath.Join(a.dir, "backups"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("本地应有一份备份：%v %v", entries, err)
	}

	// 同步：上传主文件并写回状态。
	a.backupSyncAction(false)
	view := waitBackup(t, a, 60*time.Second, func(view backupView) bool {
		return view.status.LastSyncAt > 0
	})
	if view.failure != "" {
		t.Fatalf("同步失败：%s", view.failure)
	}
	dav.mu.Lock()
	_, uploaded := dav.files["/dav/connect-hub/connect-hub.enc.json"]
	dav.mu.Unlock()
	if !uploaded {
		t.Fatalf("远端应有主文件：%v", dav.files)
	}

	// 删掉接入点后从远端恢复：先预览再确认。
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.setConfig(a.store.Config())
	a.backupPreviewRemoteAction()
	waitBackup(t, a, 60*time.Second, func(view backupView) bool { return view.plan != nil })

	a.backupApplyAction()
	waitBackup(t, a, 60*time.Second, func(view backupView) bool { return view.plan == nil })
	if len(a.store.Config().Points) != 1 {
		t.Fatalf("恢复后应有 1 个接入点：%+v", a.store.Config().Points)
	}
}

// TestBackupPanelLiveWebDAV 用真实服务器跑一遍界面上会走的路径。
//
//	CONNECT_HUB_BACKUP_ENDPOINT=... CONNECT_HUB_BACKUP_USER=... CONNECT_HUB_BACKUP_PASSWORD=... \
//	go test ./internal/desktop -run TestBackupPanelLiveWebDAV -v
func TestBackupPanelLiveWebDAV(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("CONNECT_HUB_BACKUP_ENDPOINT"))
	if endpoint == "" {
		t.Skip("未配置 CONNECT_HUB_BACKUP_ENDPOINT，跳过真实 WebDAV 桌面端验证")
	}
	a := testApp(t)
	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = append(cfg.Points, model.AccessPoint{ID: "live1", Name: "接入点 LIVE",
			Server: "live.example.com", Port: 443, Username: "u", InPool: true})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.setConfig(a.store.Config())
	configureBackupForTest(t, a, endpoint, os.Getenv("CONNECT_HUB_BACKUP_USER"),
		os.Getenv("CONNECT_HUB_BACKUP_PASSWORD"), "live-口令-123")
	// 远端用独立目录，别碰正式备份。
	p := &a.backupPanel
	p.mu.Lock()
	p.remoteDir = "/connect-hub-desktop-test"
	p.mu.Unlock()
	a.applyBackupSettings()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	_ = ctx

	a.backupLocalAction()
	waitBackup(t, a, 2*time.Minute, func(view backupView) bool { return len(view.snapshots) > 0 })

	a.backupSyncAction(false)
	view := waitBackup(t, a, 4*time.Minute, func(view backupView) bool {
		return view.status.LastSyncAt > 0
	})
	if view.failure != "" {
		t.Fatalf("真实服务器同步失败：%s", view.failure)
	}
	t.Logf("真实服务器同步完成：rev=%d 消息=%q", view.status.Rev, view.message)

	a.backupPreviewRemoteAction()
	view = waitBackup(t, a, 4*time.Minute, func(view backupView) bool { return view.plan != nil })
	t.Logf("预览：新增 %d 删除 %d 修改 %d", len(view.plan.Added), len(view.plan.Removed), len(view.plan.Changed))
	a.backupCancelPlan()

	// 清理远端测试目录里的文件。
	if client := a.backupServiceOrNil(); client != nil {
		if items, err := client.WebDAV().List(context.Background()); err == nil {
			for _, name := range items {
				if strings.HasSuffix(name, ".enc.json") {
					_ = client.WebDAV().Delete(context.Background(), name)
				}
			}
		}
	}
}

func (a *app) backupServiceOrNil() *backup.Service {
	service, err := a.backupService()
	if err != nil {
		return nil
	}
	return service
}

// TestAutoSyncDebounce 覆盖两个时机：启动后推一次，改完配置静默一会儿再推一次。
func TestAutoSyncDebounce(t *testing.T) {
	startDelay, debounce := BackupStartDelay, BackupDebounce
	BackupStartDelay, BackupDebounce = 10*time.Millisecond, 40*time.Millisecond
	defer func() { BackupStartDelay, BackupDebounce = startDelay, debounce }()

	a := testApp(t)
	dav := &desktopDAV{files: map[string][]byte{}}
	server := httptest.NewServer(dav)
	defer server.Close()

	if _, err := a.store.Update(func(cfg *model.Config) error {
		cfg.Points = append(cfg.Points, model.AccessPoint{ID: "p1", Name: "接入点 A",
			Server: "a.example.com", Port: 443, Username: "u", InPool: true})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.setConfig(a.store.Config())
	configureBackupForTest(t, a, server.URL+"/dav", "u1", "dav-pw", "口令123")

	// 打开自动同步。
	p := &a.backupPanel
	p.mu.Lock()
	p.autoSync = true
	p.mu.Unlock()
	a.applyBackupSettings()
	if !a.store.Config().Settings.BackupAutoSync {
		t.Fatal("自动同步开关没写进配置")
	}

	a.startBackupScheduler()
	first := waitBackup(t, a, 30*time.Second, func(view backupView) bool {
		return view.status.LastSyncAt > 0
	})
	if first.failure != "" {
		t.Fatalf("启动后自动同步失败：%s", first.failure)
	}
	revAfterStart := first.status.Rev

	// 改一次配置，防抖到点后应再推一次（rev 变大）。
	if _, err := a.commitConfig(func(cfg *model.Config) error {
		cfg.Points[0].Server = "changed.example.com"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	second := waitBackup(t, a, 30*time.Second, func(view backupView) bool {
		return view.status.Rev > revAfterStart
	})
	if second.failure != "" {
		t.Fatalf("改动后的自动同步失败：%s", second.failure)
	}
}

// TestVerifyAndSaveBackupRequiresPassingTest 覆盖「测试通过才保存」。
func TestVerifyAndSaveBackupRequiresPassingTest(t *testing.T) {
	a := testApp(t)
	// 先给一台要认证的服务器，密码故意填错。
	server := &desktopDAV{files: map[string][]byte{}, requireAuth: true, user: "u1", pass: "right"}
	ts := httptest.NewServer(server)
	defer ts.Close()

	p := &a.backupPanel
	p.mu.Lock()
	p.endpoint = ts.URL + "/dav"
	p.user = "u1"
	p.password = "wrong"
	p.remoteDir = ""
	p.loaded = true
	p.mu.Unlock()

	a.verifyAndSaveBackup()
	view := waitBackup(t, a, 60*time.Second, func(view backupView) bool { return !view.testing })
	if view.failure == "" {
		t.Fatal("认证失败时应该报错")
	}
	if got := a.store.Config().Settings.BackupEndpoint; got != "" {
		t.Fatalf("测试没过就不该保存：%q", got)
	}

	// 改对密码再来一次。
	p.mu.Lock()
	p.password = "right"
	p.mu.Unlock()
	a.verifyAndSaveBackup()
	view = waitBackup(t, a, 60*time.Second, func(view backupView) bool { return !view.testing })
	if view.failure != "" {
		t.Fatalf("测试通过后不该报错：%s", view.failure)
	}
	if got := a.store.Config().Settings.BackupEndpoint; got != ts.URL+"/dav" {
		t.Fatalf("测试通过后应保存地址：%q", got)
	}
}
