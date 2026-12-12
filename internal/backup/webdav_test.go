package backup

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeDAV 是一个可以故意坏掉的 WebDAV 服务端，用来复现真实环境里的怪癖。
type fakeDAV struct {
	mu      sync.Mutex
	files   map[string][]byte
	etags   map[string]string
	dirs    map[string]bool
	version int

	// buggyTruncate 复现「覆盖写不截断」：新内容更短时，尾部残留旧字节。
	buggyTruncate bool
	denyMove      bool
	denyPut       bool
	denyDelete    bool
	manglePut     bool
	requireAuth   bool
	user, pass    string
	requests      []string
}

func newFakeDAV() *fakeDAV {
	return &fakeDAV{files: map[string][]byte{}, etags: map[string]string{}, dirs: map[string]bool{}}
}

func (f *fakeDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)

	if f.requireAuth {
		user, pass, ok := r.BasicAuth()
		if !ok || user != f.user || pass != f.pass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}

	path := r.URL.Path
	switch r.Method {
	case "MKCOL":
		if f.dirs[path] {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		f.dirs[path] = true
		w.WriteHeader(http.StatusCreated)
	case "PROPFIND":
		f.propfind(w, r, path)
	case "GET":
		data, ok := f.files[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if match := r.Header.Get("If-None-Match"); match != "" && strings.Trim(match, `"`) == f.etags[path] {
			w.Header().Set("ETag", `"`+f.etags[path]+`"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if f.etags[path] != "" {
			w.Header().Set("ETag", `"`+f.etags[path]+`"`)
		}
		w.WriteHeader(http.StatusOK)
		w.Write(data)
	case "PUT":
		if f.denyPut {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body := readAll(r)
		if f.manglePut {
			body = append(body, []byte("junk")...)
		}
		if existing, ok := f.files[path]; ok && f.buggyTruncate {
			// 关键复现：不截断，只覆盖能覆盖的部分，尾部保留旧内容。
			out := append([]byte(nil), existing...)
			copy(out, body)
			f.files[path] = out
		} else {
			f.files[path] = body
		}
		f.version++
		f.etags[path] = fmt.Sprintf("v%d", f.version)
		w.WriteHeader(http.StatusCreated)
	case "MOVE":
		if f.denyMove {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		destination, err := url.Parse(r.Header.Get("Destination"))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data, ok := f.files[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.files[destination.Path] = data
		delete(f.files, path)
		delete(f.etags, path)
		f.version++
		f.etags[destination.Path] = fmt.Sprintf("v%d", f.version)
		w.WriteHeader(http.StatusCreated)
	case "DELETE":
		if f.denyDelete && f.files[path] != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if _, ok := f.files[path]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.files, path)
		delete(f.etags, path)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeDAV) propfind(w http.ResponseWriter, r *http.Request, path string) {
	depth := r.Header.Get("Depth")
	if r.URL.Path == "/" || depth == "1" {
		names := make([]string, 0, len(f.files))
		for name := range f.files {
			if strings.HasPrefix(name, path) {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		var b strings.Builder
		b.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`)
		if _, ok := f.files[path]; ok {
			b.WriteString(f.responseEntry(path))
		}
		for _, name := range names {
			b.WriteString(f.responseEntry(name))
		}
		b.WriteString(`</d:multistatus>`)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		if depth == "0" && len(names) == 0 {
			w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"></d:multistatus>`))
			return
		}
		w.Write([]byte(b.String()))
		return
	}
	data, ok := f.files[path]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusMultiStatus)
	w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">` + f.responseEntryWithLength(path, len(data)) + `</d:multistatus>`))
}

func (f *fakeDAV) responseEntry(path string) string {
	data, ok := f.files[path]
	if !ok {
		return ""
	}
	return f.responseEntryWithLength(path, len(data))
}

func (f *fakeDAV) responseEntryWithLength(path string, length int) string {
	return fmt.Sprintf(`<d:response><d:href>%s</d:href><d:propstat><d:prop>`+
		`<d:getcontentlength>%d</d:getcontentlength><d:getetag>"%s"</d:getetag>`+
		`<d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
		path, length, f.etags[path])
}

func readAll(r *http.Request) []byte {
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r.Body)
	return buf.Bytes()
}

func newTestClient(t *testing.T, handler http.Handler) (*WebDAV, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewWebDAV(WebDAVConfig{Endpoint: server.URL + "/dav", Username: "u", Password: "p"})
	if err != nil {
		t.Fatal(err)
	}
	return client, server
}

func TestWebDAVPutAndGetRoundTrip(t *testing.T) {
	server := newFakeDAV()
	client, _ := newTestClient(t, server)
	ctx := context.Background()

	first := []byte(`{"hello":"world","pad":"` + strings.Repeat("x", 64) + `"}`)
	if err := client.Put(ctx, "connect-hub.enc.json", first); err != nil {
		t.Fatalf("首次上传失败：%v", err)
	}
	got, err := client.Get(ctx, "connect-hub.enc.json", "")
	if err != nil || !got.Exists {
		t.Fatalf("下载失败：%v %v", got.Exists, err)
	}
	if !bytes.Equal(got.Data, first) {
		t.Fatalf("内容不一致：%q", got.Data)
	}
}

func TestWebDAVPutSurvivesTruncationBug(t *testing.T) {
	// 服务端覆盖写不截断时，先写临时文件再 MOVE 必须能拿到完全一致的内容。
	server := newFakeDAV()
	server.buggyTruncate = true
	client, _ := newTestClient(t, server)
	ctx := context.Background()

	long := []byte(strings.Repeat("L", 200))
	if err := client.Put(ctx, "connect-hub.enc.json", long); err != nil {
		t.Fatalf("首次上传失败：%v", err)
	}
	short := []byte("short")
	if err := client.Put(ctx, "connect-hub.enc.json", short); err != nil {
		t.Fatalf("覆盖上传失败：%v", err)
	}
	server.mu.Lock()
	stored := append([]byte(nil), server.files["/dav/connect-hub/connect-hub.enc.json"]...)
	server.mu.Unlock()
	if !bytes.Equal(stored, short) {
		t.Fatalf("覆盖后残留旧字节：%q", stored)
	}
}

func TestWebDAVPutFallsBackToDeleteWhenMoveUnsupported(t *testing.T) {
	server := newFakeDAV()
	server.buggyTruncate = true
	server.denyMove = true
	client, _ := newTestClient(t, server)
	ctx := context.Background()

	if err := client.Put(ctx, "f.enc.json", []byte(strings.Repeat("A", 100))); err != nil {
		t.Fatalf("首次上传失败：%v", err)
	}
	if err := client.Put(ctx, "f.enc.json", []byte("tiny")); err != nil {
		t.Fatalf("退化成 DELETE+PUT 后应成功：%v", err)
	}
	got, _ := client.Get(ctx, "f.enc.json", "")
	if string(got.Data) != "tiny" {
		t.Fatalf("内容不对：%q", got.Data)
	}
}

func TestWebDAVPutAbortsWhenDeleteForbidden(t *testing.T) {
	// 既不能 MOVE 也不能 DELETE 时，宁可失败也不能就地覆盖写坏文件。
	server := newFakeDAV()
	server.buggyTruncate = true
	server.denyMove = true
	server.denyDelete = true
	client, _ := newTestClient(t, server)
	ctx := context.Background()

	long := []byte(strings.Repeat("A", 100))
	if err := client.Put(ctx, "f.enc.json", long); err != nil {
		t.Fatal(err)
	}
	err := client.Put(ctx, "f.enc.json", []byte("tiny"))
	if err == nil {
		t.Fatal("应中止而不是就地覆盖")
	}
	server.mu.Lock()
	stored := append([]byte(nil), server.files["/dav/connect-hub/f.enc.json"]...)
	server.mu.Unlock()
	if !bytes.Equal(stored, long) {
		t.Fatalf("远端文件被写坏了：%q", stored)
	}
}

func TestWebDAVPutDetectsMangledUpload(t *testing.T) {
	server := newFakeDAV()
	server.manglePut = true
	client, _ := newTestClient(t, server)
	if err := client.Put(context.Background(), "f.enc.json", []byte("payload")); err == nil {
		t.Fatal("回读内容不一致应报错")
	}
}

func TestWebDAVConditionalGet(t *testing.T) {
	server := newFakeDAV()
	client, _ := newTestClient(t, server)
	ctx := context.Background()
	if err := client.Put(ctx, "f.enc.json", []byte("abc")); err != nil {
		t.Fatal(err)
	}
	first, err := client.Get(ctx, "f.enc.json", "")
	if err != nil || first.ETag == "" {
		t.Fatalf("应拿到 ETag：%+v %v", first, err)
	}
	second, err := client.Get(ctx, "f.enc.json", first.ETag)
	if err != nil {
		t.Fatal(err)
	}
	if !second.NotModified {
		t.Fatal("ETag 命中时应返回 304")
	}
}

func TestWebDAVStatMissingAndPresent(t *testing.T) {
	server := newFakeDAV()
	client, _ := newTestClient(t, server)
	ctx := context.Background()
	stat, err := client.Stat(ctx, "nope.enc.json")
	if err != nil {
		t.Fatal(err)
	}
	if stat.exists {
		t.Fatal("不存在的文件不该报存在")
	}
	if err := client.Put(ctx, "f.enc.json", []byte("abc")); err != nil {
		t.Fatal(err)
	}
	stat, err = client.Stat(ctx, "f.enc.json")
	if err != nil || !stat.exists || stat.length != 3 {
		t.Fatalf("存在性/大小不对：%+v %v", stat, err)
	}
}

func TestWebDAVEnsureDirsToleratesExisting(t *testing.T) {
	server := newFakeDAV()
	server.dirs["/dav/connect-hub"] = true
	client, _ := newTestClient(t, server)
	if err := client.EnsureDirs(context.Background()); err != nil {
		t.Fatalf("已存在的目录不该报错：%v", err)
	}
}

func TestWebDAVAuthFailureIsReadable(t *testing.T) {
	server := newFakeDAV()
	server.requireAuth = true
	server.user, server.pass = "right", "right"
	client, _ := newTestClient(t, server)
	_, err := client.Get(context.Background(), "f.enc.json", "")
	if err == nil {
		t.Fatal("认证失败应报错")
	}
	if !strings.Contains(err.Error(), "应用专用密码") {
		t.Fatalf("错误提示应可操作：%v", err)
	}
	if strings.Contains(err.Error(), "p") && strings.Contains(err.Error(), "密码 p") {
		t.Fatalf("错误信息不该回显口令：%v", err)
	}
}

func TestWebDAVPruneKeepsNewest(t *testing.T) {
	server := newFakeDAV()
	client, _ := newTestClient(t, server)
	ctx := context.Background()
	for _, name := range []string{"backup-20260101-000000", "backup-20260102-000000", "backup-20260103-000000"} {
		if err := client.Put(ctx, name+snapshotExt, []byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.Put(ctx, MainFile, []byte("main")); err != nil {
		t.Fatal(err)
	}
	removed, err := client.Prune(ctx, RotationPrefix, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != "backup-20260101-000000"+snapshotExt {
		t.Fatalf("应删掉最旧的一份：%v", removed)
	}
	names, _ := client.List(ctx)
	if len(names) != 3 { // 2 份滚动 + 主文件
		t.Fatalf("剩下文件数不对：%v", names)
	}
}

func TestWebDAVListParsesMultistatus(t *testing.T) {
	server := newFakeDAV()
	client, _ := newTestClient(t, server)
	ctx := context.Background()
	_ = client.Put(ctx, "a.enc.json", []byte("a"))
	_ = client.Put(ctx, "b.enc.json", []byte("b"))
	names, err := client.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 {
		t.Fatalf("目录列表不对：%v", names)
	}
}

func TestWebDAVNewRejectsBadEndpoint(t *testing.T) {
	if _, err := NewWebDAV(WebDAVConfig{Endpoint: "  "}); err == nil {
		t.Fatal("空地址应报错")
	}
	if _, err := NewWebDAV(WebDAVConfig{Endpoint: "ftp://x/y"}); err == nil {
		t.Fatal("非 http(s) 应报错")
	}
	client, err := NewWebDAV(WebDAVConfig{Endpoint: "file.520217.xyz/dav/ser8/webdav"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(client.Endpoint(), "https://") {
		t.Fatalf("缺省应补 https：%s", client.Endpoint())
	}
}

var _ = xml.Unmarshal

func TestWebDAVTestConnection(t *testing.T) {
	server := newFakeDAV()
	client, _ := newTestClient(t, server)
	if err := client.Test(context.Background()); err != nil {
		t.Fatalf("连接测试应通过：%v", err)
	}
	// 探测文件必须自己收干净。
	if names, _ := client.List(context.Background()); len(names) != 0 {
		t.Fatalf("探测文件没删掉：%v", names)
	}
}

func TestWebDAVTestConnectionRejectsBadAuth(t *testing.T) {
	server := newFakeDAV()
	server.requireAuth = true
	server.user, server.pass = "right", "right"
	client, _ := newTestClient(t, server) // 用错的账号
	err := client.Test(context.Background())
	if err == nil {
		t.Fatal("认证失败时连接测试必须报错")
	}
	if !strings.Contains(err.Error(), "应用专用密码") {
		t.Fatalf("错误提示要可操作：%v", err)
	}
}

func TestWebDAVTestConnectionRejectsReadOnlyShare(t *testing.T) {
	// 能读不能写（例如只读分享）也必须判失败。
	server := newFakeDAV()
	server.denyPut = true
	client, _ := newTestClient(t, server)
	if err := client.Test(context.Background()); err == nil {
		t.Fatal("不可写时连接测试必须报错")
	}
}
