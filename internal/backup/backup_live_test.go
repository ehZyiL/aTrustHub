package backup

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
)

// 真实 WebDAV 验证默认跳过，设了环境变量才会真的联网写文件。
//
//	CONNECT_HUB_BACKUP_ENDPOINT=https://example.com/dav/user/webdav \
//	CONNECT_HUB_BACKUP_USER=user CONNECT_HUB_BACKUP_PASSWORD=pass \
//	go test ./internal/backup -run TestLive -v
func liveConfig(t *testing.T) (WebDAVConfig, bool) {
	t.Helper()
	endpoint := strings.TrimSpace(os.Getenv("CONNECT_HUB_BACKUP_ENDPOINT"))
	if endpoint == "" {
		t.Skip("未配置 CONNECT_HUB_BACKUP_ENDPOINT，跳过真实 WebDAV 验证")
	}
	// 真实环境用一个独立目录，别碰正式备份。
	dir := strings.TrimSpace(os.Getenv("CONNECT_HUB_BACKUP_DIR"))
	if dir == "" {
		dir = "/connect-hub-live-test"
	}
	return WebDAVConfig{Endpoint: endpoint,
		Username: os.Getenv("CONNECT_HUB_BACKUP_USER"),
		Password: os.Getenv("CONNECT_HUB_BACKUP_PASSWORD"),
		Dir:      dir}, true
}

func TestLiveWebDAVRoundTrip(t *testing.T) {
	cfg, ok := liveConfig(t)
	if !ok {
		return
	}
	client, err := NewWebDAV(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	if err := client.EnsureDirs(ctx); err != nil {
		t.Fatalf("创建目录失败：%v", err)
	}
	name := "live-roundtrip.enc.json"
	defer client.Delete(context.Background(), name)

	long := bytes.Repeat([]byte("long-payload-"), 64)
	if err := client.Put(ctx, name, long); err != nil {
		t.Fatalf("上传失败：%v", err)
	}
	got, err := client.Get(ctx, name, "")
	if err != nil || !got.Exists {
		t.Fatalf("下载失败：%v", err)
	}
	if !bytes.Equal(got.Data, long) {
		t.Fatalf("首次上传内容不一致：%d/%d", len(got.Data), len(long))
	}

	// 关键验证：真实服务端覆盖写不截断，短内容覆盖后必须仍然是短内容。
	short := []byte("short")
	if err := client.Put(ctx, name, short); err != nil {
		t.Fatalf("覆盖上传失败：%v", err)
	}
	got, err = client.Get(ctx, name, "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Data, short) {
		t.Fatalf("覆盖后残留了旧字节：%q", got.Data)
	}

	// 条件 GET 命中 304。
	if got.ETag == "" {
		t.Log("服务端没有返回 ETag，跳过条件 GET 验证")
	} else {
		again, err := client.Get(ctx, name, got.ETag)
		if err != nil {
			t.Fatal(err)
		}
		if !again.NotModified {
			t.Fatal("ETag 命中时应返回 304")
		}
	}

	// 目录列表与清理。
	names, err := client.List(ctx)
	if err != nil {
		t.Fatalf("目录列表失败：%v", err)
	}
	found := false
	for _, item := range names {
		if item == name {
			found = true
		}
	}
	if !found {
		t.Fatalf("目录列表里看不到刚上传的文件：%v", names)
	}
	if err := client.Delete(ctx, name); err != nil {
		t.Fatalf("删除失败：%v", err)
	}
	stat, err := client.Stat(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if stat.exists {
		t.Fatal("删除后文件应不存在")
	}
}

func TestLiveServiceSyncTwoDevices(t *testing.T) {
	cfg, ok := liveConfig(t)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	client, err := NewWebDAV(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.EnsureDirs(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		names, _ := client.List(context.Background())
		for _, name := range names {
			if strings.HasSuffix(name, snapshotExt) {
				_ = client.Delete(context.Background(), name)
			}
		}
	}()

	storeA := newFakeStore(t)
	storeA.addPoint(t, model.AccessPoint{ID: "live-a", Name: "接入点 A", Server: "a.example.com",
		Port: 443, Username: "u1"})
	storeA.secrets["pw:live-a"] = "secret-a"
	serviceA := newTestService(t, storeA, cfg.Endpoint, "live-台式机")
	if err := serviceA.SetWebDAV(cfg); err != nil {
		t.Fatal(err)
	}
	first, err := serviceA.Sync(ctx, "live-口令", false)
	if err != nil {
		t.Fatalf("真实服务器首次同步失败：%v", err)
	}
	t.Logf("首次上传：rev=%d uploaded=%v", first.Rev, first.Uploaded)

	storeB := newFakeStore(t)
	storeB.addPoint(t, model.AccessPoint{ID: "live-b", Name: "接入点 B", Server: "b.example.com",
		Port: 443, Username: "u2"})
	serviceB := newTestService(t, storeB, cfg.Endpoint, "live-笔记本")
	if err := serviceB.SetWebDAV(cfg); err != nil {
		t.Fatal(err)
	}
	second, err := serviceB.Sync(ctx, "live-口令", false)
	if err != nil {
		t.Fatalf("第二台设备同步失败：%v", err)
	}
	t.Logf("第二台合并：uploaded=%v added=%d removed=%d changed=%d", second.Uploaded,
		second.Added, second.Removed, second.Changed)
	if len(storeB.Config().Points) != 2 {
		t.Fatalf("第二台设备应拿到两个接入点：%+v", storeB.Config().Points)
	}
	if storeB.secrets["pw:live-a"] != "secret-a" {
		t.Fatalf("密码没有跨设备带过来：%+v", storeB.secrets)
	}

	// 第一台再同步，应拿到 B 的接入点。
	if _, err := serviceA.Sync(ctx, "live-口令", false); err != nil {
		t.Fatal(err)
	}
	if len(storeA.Config().Points) != 2 {
		t.Fatalf("第一台设备应拿到对方的接入点：%+v", storeA.Config().Points)
	}

	// 错误口令必须被拒绝。
	if _, err := serviceA.Sync(ctx, "wrong-口令", false); err == nil {
		t.Fatal("错误口令应被拒绝")
	}
}

func TestLiveRestorePreview(t *testing.T) {
	cfg, ok := liveConfig(t)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	client, err := NewWebDAV(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.EnsureDirs(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		names, _ := client.List(context.Background())
		for _, name := range names {
			if strings.HasSuffix(name, snapshotExt) {
				_ = client.Delete(context.Background(), name)
			}
		}
	}()

	store := newFakeStore(t)
	store.addPoint(t, model.AccessPoint{ID: "live-r", Name: "恢复用", Server: "r.example.com",
		Port: 443, Username: "u"})
	service := newTestService(t, store, cfg.Endpoint, "live-恢复")
	if err := service.SetWebDAV(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Sync(ctx, "live-口令", false); err != nil {
		t.Fatal(err)
	}
	store.removePoint(t, "live-r")

	plan, err := service.PreviewRemote(ctx, "live-口令")
	if err != nil {
		t.Fatalf("预览失败：%v", err)
	}
	if len(plan.Added) == 0 {
		t.Fatalf("预览应列出会被加回来的接入点：%+v", plan)
	}
	if _, err := service.Apply("live-口令", plan); err != nil {
		t.Fatalf("恢复失败：%v", err)
	}
	if len(store.Config().Points) == 0 {
		t.Fatal("恢复后配置仍是空的")
	}
	if _, err := service.PreviewRemote(ctx, "wrong"); err == nil {
		t.Fatal("错误口令应被拒绝")
	}
}

func TestLiveWebDAVTestConnection(t *testing.T) {
	cfg, ok := liveConfig(t)
	if !ok {
		return
	}
	client, err := NewWebDAV(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := client.Test(ctx); err != nil {
		t.Fatalf("真实服务器连接测试失败：%v", err)
	}
	// 探测文件不该留在服务器上。
	names, err := client.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name == ProbeFile {
			t.Fatalf("探测文件没删掉：%v", names)
		}
	}
	t.Logf("真实服务器连接测试通过，目录 %q 现有 %d 个文件", client.Dir(), len(names))
}
