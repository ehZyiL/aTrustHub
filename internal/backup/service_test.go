package backup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
)

// fakeStore 是内存版配置存储，行为与 store.Store 一致（带 revision 冲突检测）。
type fakeStore struct {
	dir     string
	cfg     model.Config
	rev     uint64
	secrets map[string]string
}

func newFakeStore(t *testing.T) *fakeStore {
	t.Helper()
	dir := t.TempDir()
	return &fakeStore{dir: dir, rev: 1, secrets: map[string]string{},
		cfg: model.Config{Version: model.CurrentVersion, Settings: model.DefaultSettings()}}
}

func (f *fakeStore) Dir() string { return f.dir }

func (f *fakeStore) Config() model.Config { return f.clone() }

func (f *fakeStore) clone() model.Config {
	data, _ := json.Marshal(f.cfg)
	var out model.Config
	_ = json.Unmarshal(data, &out)
	return out
}

func (f *fakeStore) ConfigSnapshot() (model.Config, uint64) { return f.clone(), f.rev }

func (f *fakeStore) Commit(expected uint64, fn func(*model.Config) error) (model.Config, uint64, error) {
	if expected != f.rev {
		return f.clone(), f.rev, errors.New("configuration revision conflict")
	}
	next := f.clone()
	if err := fn(&next); err != nil {
		return f.clone(), f.rev, err
	}
	f.cfg = next
	f.rev++
	return f.clone(), f.rev, nil
}

func (f *fakeStore) Password(id string) (string, error) {
	if value, ok := f.secrets["pw:"+id]; ok {
		return value, nil
	}
	return "", errors.New("not found")
}

func (f *fakeStore) SetPassword(id, cred string) error {
	if cred == "" {
		delete(f.secrets, "pw:"+id)
		return nil
	}
	f.secrets["pw:"+id] = cred
	return nil
}

func (f *fakeStore) TOTP(id string) (string, error) {
	if value, ok := f.secrets["totp:"+id]; ok {
		return value, nil
	}
	return "", errors.New("not found")
}

func (f *fakeStore) SetTOTP(id, secret string) error {
	if secret == "" {
		delete(f.secrets, "totp:"+id)
		return nil
	}
	f.secrets["totp:"+id] = secret
	return nil
}

func (f *fakeStore) DeleteSecrets(id string) error {
	delete(f.secrets, "pw:"+id)
	delete(f.secrets, "totp:"+id)
	return nil
}

func (f *fakeStore) addPoint(t *testing.T, p model.AccessPoint) {
	t.Helper()
	_, _, err := f.Commit(f.rev, func(next *model.Config) error {
		next.Points = append(next.Points, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fakeStore) removePoint(t *testing.T, id string) {
	t.Helper()
	_, _, err := f.Commit(f.rev, func(next *model.Config) error {
		kept := next.Points[:0]
		for _, p := range next.Points {
			if p.ID != id {
				kept = append(kept, p)
			}
		}
		next.Points = kept
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func davServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func newTestService(t *testing.T, store *fakeStore, endpoint, device string) *Service {
	t.Helper()
	service, err := NewService(store, Options{DataDir: store.Dir(), DeviceName: device,
		WebDAV: WebDAVConfig{Endpoint: endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestBackupLocalThenPreviewAndApply(t *testing.T) {
	store := newFakeStore(t)
	store.addPoint(t, point("a", "接入点 A", "a.example.com"))
	store.secrets["pw:a"] = "secret-a"
	service := newTestService(t, store, "", "台式机")

	result, err := service.BackupLocal("口令123")
	if err != nil {
		t.Fatalf("本地备份失败：%v", err)
	}
	if !strings.HasSuffix(result.Name, snapshotExt) || result.Points != 1 {
		t.Fatalf("备份结果不对：%+v", result)
	}

	// 删掉接入点，再用备份恢复。
	store.removePoint(t, "a")
	if len(store.Config().Points) != 0 {
		t.Fatal("删除失败")
	}
	plan, err := service.PreviewSnapshot("口令123", result.Name)
	if err != nil {
		t.Fatalf("预览失败：%v", err)
	}
	if len(plan.Added) != 1 || plan.Added[0].ID != "a" {
		t.Fatalf("预览应列出会被加回来的接入点：%+v", plan.Added)
	}
	protective, err := service.Apply("口令123", plan)
	if err != nil {
		t.Fatalf("恢复失败：%v", err)
	}
	if len(store.Config().Points) != 1 || store.Config().Points[0].ID != "a" {
		t.Fatalf("恢复后配置不对：%+v", store.Config().Points)
	}
	if store.secrets["pw:a"] != "secret-a" {
		t.Fatalf("密码没恢复：%+v", store.secrets)
	}
	if protective.Name == "" {
		t.Fatal("恢复前应留下保护性备份")
	}
}

func TestPreviewRejectsWrongPassphrase(t *testing.T) {
	store := newFakeStore(t)
	store.addPoint(t, point("a", "A", "a.example.com"))
	service := newTestService(t, store, "", "台式机")
	result, err := service.BackupLocal("right")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.PreviewSnapshot("wrong", result.Name); !errors.Is(err, ErrBadPassphrase) {
		t.Fatalf("错误口令应被拒绝，实际 %v", err)
	}
}

func TestSyncFirstUploadThenSecondDeviceMerges(t *testing.T) {
	dav := newFakeDAV()
	server := davServer(t, dav)
	ctx := context.Background()

	storeA := newFakeStore(t)
	storeA.addPoint(t, point("a", "A", "a.example.com"))
	serviceA := newTestService(t, storeA, server.URL+"/dav", "台式机")
	if _, err := serviceA.Sync(ctx, "口令123", false); err != nil {
		t.Fatalf("首次同步失败：%v", err)
	}

	storeB := newFakeStore(t)
	storeB.addPoint(t, point("b", "B", "b.example.com"))
	serviceB := newTestService(t, storeB, server.URL+"/dav", "笔记本")
	if _, err := serviceB.Sync(ctx, "口令123", false); err != nil {
		t.Fatalf("第二台设备同步失败：%v", err)
	}
	if ids := storeB.Config().Points; len(ids) != 2 {
		t.Fatalf("第二台设备应同时拿到两个接入点：%+v", ids)
	}

	// 第一台再同步一次，应拿到 B 的接入点。
	if _, err := serviceA.Sync(ctx, "口令123", false); err != nil {
		t.Fatalf("第一台设备再次同步失败：%v", err)
	}
	if len(storeA.Config().Points) != 2 {
		t.Fatalf("第一台设备应拿到对方的接入点：%+v", storeA.Config().Points)
	}
}

func TestSyncPropagatesDeletion(t *testing.T) {
	dav := newFakeDAV()
	server := davServer(t, dav)
	ctx := context.Background()

	storeA := newFakeStore(t)
	storeA.addPoint(t, point("a", "A", "a.example.com"))
	serviceA := newTestService(t, storeA, server.URL+"/dav", "台式机")
	if _, err := serviceA.Sync(ctx, "口令123", false); err != nil {
		t.Fatal(err)
	}

	storeB := newFakeStore(t)
	serviceB := newTestService(t, storeB, server.URL+"/dav", "笔记本")
	if _, err := serviceB.Sync(ctx, "口令123", false); err != nil {
		t.Fatal(err)
	}
	if len(storeB.Config().Points) != 1 {
		t.Fatal("第二台设备应先拿到接入点")
	}

	// A 删掉并同步，B 再同步时应跟着删掉。
	time.Sleep(5 * time.Millisecond)
	storeA.removePoint(t, "a")
	if _, err := serviceA.Sync(ctx, "口令123", false); err != nil {
		t.Fatal(err)
	}
	if _, err := serviceB.Sync(ctx, "口令123", false); err != nil {
		t.Fatal(err)
	}
	if len(storeB.Config().Points) != 0 {
		t.Fatalf("删除没有传到第二台设备：%+v", storeB.Config().Points)
	}
}

func TestSyncReportsConflictAndKeepsBoth(t *testing.T) {
	dav := newFakeDAV()
	server := davServer(t, dav)
	ctx := context.Background()

	storeA := newFakeStore(t)
	storeA.addPoint(t, point("a", "A", "base.example.com"))
	serviceA := newTestService(t, storeA, server.URL+"/dav", "台式机")
	if _, err := serviceA.Sync(ctx, "口令123", false); err != nil {
		t.Fatal(err)
	}

	storeB := newFakeStore(t)
	serviceB := newTestService(t, storeB, server.URL+"/dav", "笔记本")
	if _, err := serviceB.Sync(ctx, "口令123", false); err != nil {
		t.Fatal(err)
	}

	// 两台设备各改一个字段，制造真正的冲突。
	time.Sleep(5 * time.Millisecond)
	_, _, _ = storeA.Commit(storeA.rev, func(next *model.Config) error {
		next.Points[0].Server = "a-side.example.com"
		return nil
	})
	if _, err := serviceA.Sync(ctx, "口令123", false); err != nil {
		t.Fatal(err)
	}

	time.Sleep(5 * time.Millisecond)
	_, _, _ = storeB.Commit(storeB.rev, func(next *model.Config) error {
		next.Points[0].Server = "b-side.example.com"
		return nil
	})
	result, err := serviceB.Sync(ctx, "口令123", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Conflicts) == 0 {
		t.Fatalf("应报告冲突：%+v", result)
	}
	if len(storeB.Config().Points) != 2 {
		t.Fatalf("冲突应保留两份：%+v", storeB.Config().Points)
	}
}

func TestSyncRequiresPassphraseAndEndpoint(t *testing.T) {
	store := newFakeStore(t)
	service := newTestService(t, store, "", "台式机")
	if _, err := service.Sync(context.Background(), "x", false); err == nil {
		t.Fatal("没有 WebDAV 地址时应报错")
	}
	service = newTestService(t, store, "https://example.com/dav", "台式机")
	if _, err := service.Sync(context.Background(), "  ", false); err == nil {
		t.Fatal("没有口令时应报错")
	}
}

func TestSyncUploadsRotationBackupAndPrunes(t *testing.T) {
	dav := newFakeDAV()
	server := davServer(t, dav)
	ctx := context.Background()
	store := newFakeStore(t)
	store.addPoint(t, point("a", "A", "a.example.com"))
	service := newTestService(t, store, server.URL+"/dav", "台式机")

	for index := 0; index < RemoteKeep+3; index++ {
		body := Body{Rev: int64(index + 1), Payload: service.localPayload()}
		raw, _, err := Encrypt("口令123", body)
		if err != nil {
			t.Fatal(err)
		}
		name := RotationPrefix + time.Now().Add(time.Duration(index)*time.Second).Format(rotationFormat) + snapshotExt
		if err := service.WebDAV().Put(ctx, name, raw); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := service.WebDAV().Prune(ctx, RotationPrefix, RemoteKeep)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 3 {
		t.Fatalf("应清掉多出的 3 份：%v", removed)
	}
}

func service0(t *testing.T, endpoint string) *Service {
	t.Helper()
	store := newFakeStore(t)
	service, err := NewService(store, Options{DataDir: store.Dir(), DeviceName: "x",
		WebDAV: WebDAVConfig{Endpoint: endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestStatusReportsCounts(t *testing.T) {
	store := newFakeStore(t)
	store.addPoint(t, point("a", "A", "a.example.com"))
	service := newTestService(t, store, "", "台式机")
	if _, err := service.BackupLocal("口令123"); err != nil {
		t.Fatal(err)
	}
	status := service.Status()
	if status.Points != 1 || status.Snapshots != 1 {
		t.Fatalf("状态不对：%+v", status)
	}
	if status.DeviceName != "台式机" || status.DeviceID == "" {
		t.Fatalf("设备信息不对：%+v", status)
	}
}

func TestSnapshotsPruneKeepsRecent(t *testing.T) {
	dir := t.TempDir()
	snapshots := NewSnapshots(dir)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for index := 0; index < LocalKeep+5; index++ {
		if _, err := snapshots.Save([]byte("x"), base.Add(time.Duration(index)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	items, err := snapshots.List()
	if err != nil {
		t.Fatal(err)
	}
	// 同一天只留 1 份 + 最近 LocalKeep 份，共 LocalKeep 份。
	if len(items) != LocalKeep {
		t.Fatalf("滚动清理不对，剩 %d 份", len(items))
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", items[0].Name)); err != nil {
		t.Fatalf("最新一份应在：%v", err)
	}
}
