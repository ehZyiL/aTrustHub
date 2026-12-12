package androidcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
)

// 一个够用的 WebDAV 假服务端：MKCOL/PUT/GET/MOVE/DELETE/PROPFIND。
type davStub struct {
	mu    sync.Mutex
	files map[string][]byte
	etags map[string]string
	n     int
}

func newDAVStub() *davStub {
	return &davStub{files: map[string][]byte{}, etags: map[string]string{}}
}

func (d *davStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch r.Method {
	case "MKCOL":
		w.WriteHeader(http.StatusCreated)
	case "PROPFIND":
		var entries strings.Builder
		if data, ok := d.files[r.URL.Path]; ok {
			fmt.Fprintf(&entries, `<d:response><d:href>%s</d:href><d:propstat><d:prop><d:getcontentlength>%d</d:getcontentlength><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, r.URL.Path, len(data))
		}
		if r.Header.Get("Depth") == "1" {
			for name, data := range d.files {
				if strings.HasPrefix(name, r.URL.Path) && name != r.URL.Path {
					fmt.Fprintf(&entries, `<d:response><d:href>%s</d:href><d:propstat><d:prop><d:getcontentlength>%d</d:getcontentlength><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, name, len(data))
				}
			}
		}
		w.WriteHeader(http.StatusMultiStatus)
		w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">` + entries.String() + `</d:multistatus>`))
	case "GET":
		data, ok := d.files[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write(data)
	case "PUT":
		body, _ := io.ReadAll(r.Body)
		d.files[r.URL.Path] = body
		d.n++
		d.etags[r.URL.Path] = fmt.Sprintf("v%d", d.n)
		w.WriteHeader(http.StatusCreated)
	case "MOVE":
		dest, _ := url.Parse(r.Header.Get("Destination"))
		d.files[dest.Path] = d.files[r.URL.Path]
		delete(d.files, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	case "DELETE":
		delete(d.files, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func newBackupTestRunner(t *testing.T) (*backupRunner, *store.Store, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	secrets, err := store.NewFileSecrets(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir, secrets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(func(cfg *model.Config) error {
		// 手机上配置校验要求「勾了统一入口」或「有独立的 SOCKS 端口」，
		// 测试数据必须满足，否则 Commit 会拒绝。
		cfg.Points = append(cfg.Points, model.AccessPoint{ID: "p1", Name: "接入点 A",
			Server: "a.example.com", Port: 443, Username: "u", InPool: true})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(newDAVStub())
	t.Cleanup(server.Close)
	return newBackupRunner(st, dir, "测试机"), st, server
}

func dirOf(st *store.Store) string { return st.Dir() }

func backupReq(t *testing.T, operation string, body any) coreipc.Message {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return coreipc.Message{Operation: operation, Payload: payload}
}

func TestBackupCommandConfigureAndLocal(t *testing.T) {
	runner, st, server := newBackupTestRunner(t)
	ctx := context.Background()

	value, err, _ := backupCommand(ctx, backupReq(t, "backup.configure", map[string]string{
		"endpoint": server.URL + "/dav", "user": "u1", "password": "dav-pw", "dir": "/connect-hub"}), runner)
	if err != nil {
		t.Fatalf("配置失败：%v", err)
	}
	if _, ok := value.(map[string]any); !ok {
		t.Fatalf("返回类型不对：%T", value)
	}
	cfg := st.Config()
	if cfg.Settings.BackupEndpoint != server.URL+"/dav" || cfg.Settings.BackupUser != "u1" {
		t.Fatalf("配置没写进去：%+v", cfg.Settings)
	}
	// 手机上 core 不持久化 WebDAV 密码：每次操作由界面带上来。
	if pw, _ := st.Secret("backup.webdav.password"); pw != "" {
		t.Fatalf("core 不该保存 WebDAV 密码：%q", pw)
	}
	if view := runner.snapshot(); !view.Configured {
		t.Fatalf("状态应显示已配置：%+v", view)
	}
	// 必须落盘：core 重启后远端配置不能丢。
	secrets2, err := store.NewFileSecrets(dirOf(st))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(dirOf(st), secrets2)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Config().Settings.BackupEndpoint; got != server.URL+"/dav" {
		t.Fatalf("远端地址没落盘：%q", got)
	}

	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.local", map[string]string{}), runner); err == nil {
		t.Fatal("没有口令应报错")
	}
	value, err, _ = backupCommand(ctx, backupReq(t, "backup.local", map[string]string{"passphrase": "口令123"}), runner)
	if err != nil {
		t.Fatalf("本地备份失败：%v", err)
	}
	result, _ := value.(map[string]any)
	if name, _ := result["name"].(string); name == "" {
		t.Fatalf("应返回备份文件名：%+v", result)
	}
	if len(runner.snapshot().Snapshots) != 1 {
		t.Fatalf("本地应有一份备份：%+v", runner.snapshot().Snapshots)
	}
}

func TestBackupCommandSyncPreviewApply(t *testing.T) {
	runner, st, server := newBackupTestRunner(t)
	ctx := context.Background()
	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.configure", map[string]string{
		"endpoint": server.URL + "/dav", "user": "u1", "password": "dav-pw"}), runner); err != nil {
		t.Fatal(err)
	}
	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.sync", map[string]string{"passphrase": "口令123", "password": "dav-pw"}), runner); err != nil {
		t.Fatalf("同步启动失败：%v", err)
	}
	waitIdle(t, runner, 5*time.Second)
	if view := runner.snapshot(); view.Failure != "" {
		t.Fatalf("同步失败：%s", view.Failure)
	}

	// 删掉接入点后从远端恢复。
	if _, err := st.Update(func(cfg *model.Config) error {
		cfg.Points = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.preview", map[string]string{"passphrase": "口令123", "password": "dav-pw"}), runner); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, runner, 5*time.Second)
	view := runner.snapshot()
	if view.Plan == nil || len(view.Plan.Added) == 0 {
		t.Fatalf("预览应列出要加回来的接入点：%+v", view.Plan)
	}

	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.apply", map[string]string{"passphrase": "口令123"}), runner); err != nil {
		t.Fatalf("恢复失败：%v (%v)", err, err.(*coreipc.Fault).Detail)
	}
	if len(st.Config().Points) != 1 {
		t.Fatalf("恢复后应有 1 个接入点：%+v", st.Config().Points)
	}
	if runner.snapshot().Plan != nil {
		t.Fatal("恢复后应清掉预览")
	}
}

func TestBackupCommandCancelAndGuards(t *testing.T) {
	runner, _, _ := newBackupTestRunner(t)
	ctx := context.Background()
	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.apply", map[string]string{"passphrase": "x"}), runner); err == nil {
		t.Fatal("没有预览时不该能恢复")
	}
	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.sync", map[string]string{"passphrase": "x"}), runner); err == nil {
		t.Fatal("没配置远端时不该能同步")
	}
	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.cancel", map[string]string{}), runner); err != nil {
		t.Fatalf("取消不该报错：%v", err)
	}
	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.bogus", map[string]string{}), runner); err == nil {
		t.Fatal("未知操作应被拒绝")
	}
}

func waitIdle(t *testing.T, runner *backupRunner, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !runner.snapshot().Busy {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("后台操作超时未结束")
}

var _ = bytes.Equal

func TestBackupConfigureRequiresPassingTest(t *testing.T) {
	runner, st, server := newBackupTestRunner(t)
	ctx := context.Background()
	// 先连一个不存在的端口：必须失败，且配置不能落盘。
	_, err, _ := backupCommand(ctx, backupReq(t, "backup.configure", map[string]string{
		"endpoint": "http://127.0.0.1:1/dav", "user": "u", "password": "p"}), runner)
	if err == nil {
		t.Fatal("连不上时不该保存")
	}
	fault, ok := err.(*coreipc.Fault)
	if !ok || fault.Code != "backup_test_failed" {
		t.Fatalf("应返回 backup_test_failed：%v", err)
	}
	if got := st.Config().Settings.BackupEndpoint; got != "" {
		t.Fatalf("测试没过却保存了：%q", got)
	}

	// 连得上才保存。
	if _, err, _ := backupCommand(ctx, backupReq(t, "backup.configure", map[string]string{
		"endpoint": server.URL + "/dav", "user": "u", "password": "p"}), runner); err != nil {
		t.Fatalf("连得上时应该保存：%v", err)
	}
	if got := st.Config().Settings.BackupEndpoint; got != server.URL+"/dav" {
		t.Fatalf("没保存地址：%q", got)
	}
}
