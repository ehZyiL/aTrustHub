package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// ErrWebDAVUnsupported 表示服务端不支持我们依赖的方法，调用方要给出可读提示。
var ErrWebDAVUnsupported = errors.New("WebDAV 服务端不支持该操作")

// WebDAVConfig 是一台 WebDAV 服务器的连接参数。
type WebDAVConfig struct {
	Endpoint string `json:"endpoint"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// Dir 是远端根目录，默认 /connect-hub。
	Dir string `json:"dir,omitempty"`
}

// WebDAV 是一个尽量保守的客户端：只用 PUT/GET/MKCOL/MOVE/DELETE/PROPFIND，
// 并且假设服务端在某些细节上并不可靠（见 put 的注释）。
type WebDAV struct {
	base     *url.URL
	user     string
	password string
	dir      string
	client   *http.Client
}

// NewWebDAV 解析并校验连接参数。endpoint 允许省略 scheme，缺省按 https 处理。
func NewWebDAV(cfg WebDAVConfig) (*WebDAV, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		return nil, errors.New("WebDAV 地址不能为空")
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("WebDAV 地址无法解析：%w", err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("WebDAV 地址只支持 http 或 https")
	}
	if parsed.Host == "" {
		return nil, errors.New("WebDAV 地址缺少主机名")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	dir := strings.TrimSpace(cfg.Dir)
	if dir == "" {
		dir = "/connect-hub"
	}
	if !strings.HasPrefix(dir, "/") {
		dir = "/" + dir
	}
	return &WebDAV{
		base:     parsed,
		user:     cfg.Username,
		password: cfg.Password,
		dir:      strings.TrimRight(dir, "/"),
		client:   newHTTPClient(),
	}, nil
}

// newHTTPClient 固定用 HTTP/1.1。
//
// 实测（file.520217.xyz 那类服务端）在 HTTP/2 上会握手超时、PUT 返回 409、
// MOVE 直接 404；同一台服务器换成 HTTP/1.1 就一切正常。WebDAV 服务端实现
// 千差万别，这里宁可用最保守的协议版本。
func newHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     false,
		TLSNextProto:          map[string]func(string, *tls.Conn) http.RoundTripper{},
		TLSHandshakeTimeout:   25 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConnsPerHost:   2,
	}
	return &http.Client{Timeout: 120 * time.Second, Transport: transport}
}

// retryAttempts 是网络层失败的尝试次数。WebDAV 服务端经常偶发握手超时，
// 幂等请求重试一次比让用户手动再点一次划算。
const retryAttempts = 3

// Dir 是远端根目录。
func (c *WebDAV) Dir() string { return c.dir }

// Endpoint 返回规整后的地址，用于界面回显。
func (c *WebDAV) Endpoint() string { return c.base.String() }

// remotePath 把相对文件名拼到远端根目录上。
func (c *WebDAV) remotePath(name string) string {
	if name == "" {
		return c.dir
	}
	return c.dir + "/" + strings.TrimLeft(name, "/")
}

// resolve 返回绝对 URL，MOVE 的 Destination 需要它。
//
// 注意要保留 endpoint 自带的路径前缀（例如 /dav/ser8/webdav），
// 直接用远端路径覆盖会把这个前缀丢掉，写到别人家的根目录去。
func (c *WebDAV) resolve(p string) string {
	copied := *c.base
	copied.Path = strings.TrimRight(c.base.Path, "/") + p
	copied.RawQuery = ""
	copied.Fragment = ""
	return copied.String()
}

func (c *WebDAV) request(ctx context.Context, method, target string, body []byte, headers map[string]string) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt < retryAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			}
		}
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.resolve(target), reader)
		if err != nil {
			return nil, err
		}
		if c.user != "" || c.password != "" {
			req.SetBasicAuth(c.user, c.password)
		}
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		resp, err := c.client.Do(req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		// 请求上下文被取消就别再试了。
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

// call 发一次请求并在结束时关掉响应体。
//
// 对幂等方法额外重试 5xx：实测的这台服务端会偶发 502（上游网关抖动），
// 一次抖动不该让用户的「测试连接」直接失败。MOVE 不在此列——它不幂等，
// 重试可能把临时文件挪丢。
func (c *WebDAV) call(ctx context.Context, method, target string, body []byte, headers map[string]string) (int, []byte, error) {
	idempotent := method != "MOVE"
	attempts := 1
	if idempotent {
		attempts = 3
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return 0, nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 400 * time.Millisecond):
			}
		}
		status, data, err := c.callOnce(ctx, method, target, body, headers)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return 0, nil, ctx.Err()
			}
			continue
		}
		if idempotent && transientStatus(status) && attempt+1 < attempts {
			continue
		}
		return status, data, nil
	}
	if lastErr != nil {
		return 0, nil, lastErr
	}
	return 0, nil, ctx.Err()
}

// transientStatus 是值得重试的网关抖动。
func transientStatus(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable ||
		status == http.StatusGatewayTimeout
}

func (c *WebDAV) callOnce(ctx context.Context, method, target string, body []byte, headers map[string]string) (int, []byte, error) {
	resp, err := c.request(ctx, method, target, body, headers)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

func (c *WebDAV) statusError(status int, method, target string) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("WebDAV 认证失败（401），请检查账号密码；坚果云一类服务需要用应用专用密码")
	case http.StatusForbidden:
		return fmt.Errorf("WebDAV 拒绝访问（403）%s %s", method, target)
	case http.StatusInsufficientStorage:
		return fmt.Errorf("WebDAV 空间不足（507）%s %s", method, target)
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return fmt.Errorf("%w：%s %s", ErrWebDAVUnsupported, method, target)
	}
	return fmt.Errorf("WebDAV %s %s 返回 %d", method, target, status)
}

// EnsureDirs 逐级创建远端目录。已存在时服务端会返回 405/301，都算成功。
func (c *WebDAV) EnsureDirs(ctx context.Context) error {
	segments := strings.Split(strings.Trim(c.dir, "/"), "/")
	current := ""
	for _, segment := range segments {
		if segment == "" {
			continue
		}
		current += "/" + segment
		status, _, err := c.call(ctx, "MKCOL", current, nil, nil)
		if err != nil {
			return err
		}
		// 201 新建成功，405 已存在，301/302 重定向，401/403 才是真的不行。
		switch status {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent,
			http.StatusMethodNotAllowed, http.StatusMovedPermanently,
			http.StatusFound, http.StatusConflict:
		case http.StatusUnauthorized, http.StatusForbidden:
			return c.statusError(status, "MKCOL", current)
		default:
			if status >= 400 {
				return c.statusError(status, "MKCOL", current)
			}
		}
	}
	return nil
}

type multistatus struct {
	Responses []struct {
		Href     string `xml:"href"`
		Propstat []struct {
			Prop struct {
				ContentLength string `xml:"getcontentlength"`
				ETag          string `xml:"getetag"`
				ResourceType  struct {
					Collection *struct{} `xml:"collection"`
				} `xml:"resourcetype"`
			} `xml:"prop"`
			Status string `xml:"status"`
		} `xml:"propstat"`
	} `xml:"response"`
}

type statResult struct {
	exists  bool
	etag    string
	length  int64
	isDir   bool
	modTime time.Time
}

// Stat 用 PROPFIND depth 0 看远端文件在不在、有多大、ETag 是什么。
func (c *WebDAV) Stat(ctx context.Context, name string) (statResult, error) {
	target := c.remotePath(name)
	body := []byte(`<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop>` +
		`<d:getcontentlength/><d:getetag/><d:resourcetype/></d:prop></d:propfind>`)
	status, data, err := c.call(ctx, "PROPFIND", target, body, map[string]string{
		"Depth": "0", "Content-Type": "application/xml; charset=utf-8",
	})
	if err != nil {
		return statResult{}, err
	}
	if status == http.StatusNotFound {
		return statResult{}, nil
	}
	if status == http.StatusMultiStatus || status == http.StatusOK {
		var parsed multistatus
		if err := xml.Unmarshal(data, &parsed); err != nil {
			return statResult{}, fmt.Errorf("WebDAV 返回的 PROPFIND 无法解析：%w", err)
		}
		for _, response := range parsed.Responses {
			for _, propstat := range response.Propstat {
				if !strings.Contains(propstat.Status, "200") && propstat.Status != "" {
					continue
				}
				length := int64(0)
				fmt.Sscanf(strings.TrimSpace(propstat.Prop.ContentLength), "%d", &length)
				return statResult{exists: true, etag: strings.Trim(propstat.Prop.ETag, `"`),
					length: length, isDir: propstat.Prop.ResourceType.Collection != nil}, nil
			}
		}
		return statResult{exists: true}, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return statResult{}, c.statusError(status, "PROPFIND", target)
	}
	// 有服务端对 PROPFIND 返回 405，此时只能靠 GET 判断存在性。
	if status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented {
		return statResult{}, nil
	}
	return statResult{}, c.statusError(status, "PROPFIND", target)
}

// GetResult 是一次下载的结果。
type GetResult struct {
	Data        []byte
	ETag        string
	NotModified bool
	Exists      bool
}

// Get 下载文件；带上 etag 时用 If-None-Match，命中就返回 NotModified。
func (c *WebDAV) Get(ctx context.Context, name, etag string) (GetResult, error) {
	target := c.remotePath(name)
	headers := map[string]string{}
	if etag != "" {
		headers["If-None-Match"] = `"` + strings.Trim(etag, `"`) + `"`
	}
	resp, err := c.request(ctx, "GET", target, nil, headers)
	if err != nil {
		return GetResult{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		return GetResult{NotModified: true, ETag: etag, Exists: true}, nil
	case http.StatusNotFound:
		return GetResult{}, nil
	case http.StatusOK:
		data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			return GetResult{}, err
		}
		return GetResult{Data: data, ETag: strings.Trim(resp.Header.Get("ETag"), `"`), Exists: true}, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return GetResult{}, c.statusError(resp.StatusCode, "GET", target)
	}
	return GetResult{}, c.statusError(resp.StatusCode, "GET", target)
}

// Put 上传文件，并在上传后回读校验。
//
// 关键：不能直接 PUT 覆盖已有文件。有服务端（Netcatty #2223）覆盖时不截断，
// 新内容比旧的短就会留下尾部残留字节，JSON 直接解析失败。所以先写到临时文件
// 再 MOVE；服务端不支持 MOVE 时退化成 DELETE + PUT；DELETE 也失败就直接报错，
// 绝不就地覆盖。
func (c *WebDAV) Put(ctx context.Context, name string, data []byte) error {
	if err := c.EnsureDirs(ctx); err != nil {
		return err
	}
	target := c.remotePath(name)
	temp := c.remotePath(name + ".tmp-" + shortHash(data)[:8])

	status, _, err := c.call(ctx, "PUT", temp, data, map[string]string{
		"Content-Type": "application/octet-stream",
	})
	if err != nil {
		return err
	}
	if status != http.StatusCreated && status != http.StatusOK && status != http.StatusNoContent {
		return c.statusError(status, "PUT", temp)
	}

	moved := false
	status, _, err = c.call(ctx, "MOVE", temp, nil, map[string]string{
		"Destination": c.resolve(target),
		"Overwrite":   "T",
	})
	if err == nil && (status == http.StatusCreated || status == http.StatusNoContent || status == http.StatusOK) {
		moved = true
	}
	if !moved {
		// 退化成 DELETE + PUT：先删再写，就不会有尾部残留。
		status, _, err := c.call(ctx, "DELETE", target, nil, nil)
		if err != nil {
			return err
		}
		if status != http.StatusNoContent && status != http.StatusOK && status != http.StatusNotFound {
			// 删不掉就不能就地覆盖，宁可失败让用户知道。
			return fmt.Errorf("无法覆盖远端旧文件（DELETE 返回 %d），已中止以免写坏备份", status)
		}
		status, _, err = c.call(ctx, "PUT", target, data, map[string]string{
			"Content-Type": "application/octet-stream",
		})
		if err != nil {
			return err
		}
		if status != http.StatusCreated && status != http.StatusOK && status != http.StatusNoContent {
			return c.statusError(status, "PUT", target)
		}
		c.deleteQuietly(ctx, temp)
	}

	// 回读校验：不信 201，也不信 Content-Length。
	check, err := c.Get(ctx, name, "")
	if err != nil {
		return err
	}
	if !check.Exists {
		return errors.New("上传后回读不到备份文件")
	}
	if got, want := shortHash(check.Data), shortHash(data); got != want {
		return fmt.Errorf("上传后校验失败：远端 %s，本地 %s", got[:12], want[:12])
	}
	return nil
}

func (c *WebDAV) deleteQuietly(ctx context.Context, target string) {
	_, _, _ = c.call(ctx, "DELETE", target, nil, nil)
}

// Delete 删除远端文件，不存在也算成功。
func (c *WebDAV) Delete(ctx context.Context, name string) error {
	status, _, err := c.call(ctx, "DELETE", c.remotePath(name), nil, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNoContent || status == http.StatusOK || status == http.StatusNotFound {
		return nil
	}
	return c.statusError(status, "DELETE", c.remotePath(name))
}

// List 列出远端根目录下的文件名，用于滚动备份清理。
func (c *WebDAV) List(ctx context.Context) ([]string, error) {
	body := []byte(`<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop>` +
		`<d:resourcetype/><d:getcontentlength/></d:prop></d:propfind>`)
	status, data, err := c.call(ctx, "PROPFIND", c.dir, body, map[string]string{
		"Depth": "1", "Content-Type": "application/xml; charset=utf-8",
	})
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, nil
	}
	if status != http.StatusMultiStatus && status != http.StatusOK {
		return nil, c.statusError(status, "PROPFIND", c.dir)
	}
	var parsed multistatus
	if err := xml.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("WebDAV 返回的目录列表无法解析：%w", err)
	}
	names := make([]string, 0, len(parsed.Responses))
	for _, response := range parsed.Responses {
		href := strings.TrimSuffix(response.Href, "/")
		if href == "" {
			continue
		}
		name := path.Base(href)
		if name == "." || name == "" || name == strings.TrimRight(c.dir, "/") {
			continue
		}
		isDir := false
		for _, propstat := range response.Propstat {
			if propstat.Prop.ResourceType.Collection != nil {
				isDir = true
			}
		}
		if isDir {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// Prune 只保留最近 keep 个以 prefix 开头的文件，其余删除。
func (c *WebDAV) Prune(ctx context.Context, prefix string, keep int) ([]string, error) {
	names, err := c.List(ctx)
	if err != nil {
		return nil, err
	}
	matched := make([]string, 0, len(names))
	for _, name := range names {
		if strings.HasPrefix(name, prefix) && !strings.Contains(name, ".tmp-") {
			matched = append(matched, name)
		}
	}
	// 文件名带时间戳，字典序就是时间序；从旧到新删到只剩 keep 个。
	sort.Strings(matched)
	if len(matched) <= keep {
		return nil, nil
	}
	removed := make([]string, 0, len(matched)-keep)
	for _, name := range matched[:len(matched)-keep] {
		if err := c.Delete(ctx, name); err != nil {
			return removed, err
		}
		removed = append(removed, name)
	}
	return removed, nil
}

func shortHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ProbeFile 是连接测试用的临时文件名，测完立刻删掉。
const ProbeFile = "connect-hub-probe.tmp"

// Test 验证这是一台能用的 WebDAV：目录建得出来、写得进去、读得回来、删得掉。
//
// 界面在保存远端配置前必须调它，测试不过就不该落盘——否则用户会带着一个
// 永远同步不了的地址离开页面。
func (c *WebDAV) Test(ctx context.Context) error {
	if err := c.EnsureDirs(ctx); err != nil {
		return err
	}
	probe := []byte("connect-hub probe " + shortHash([]byte(nowString()))[:8])
	if err := c.Put(ctx, ProbeFile, probe); err != nil {
		return err
	}
	got, err := c.Get(ctx, ProbeFile, "")
	if err != nil {
		_ = c.Delete(context.WithoutCancel(ctx), ProbeFile)
		return err
	}
	if !got.Exists || string(got.Data) != string(probe) {
		_ = c.Delete(context.WithoutCancel(ctx), ProbeFile)
		return errors.New("写进去的内容读不回来")
	}
	return c.Delete(ctx, ProbeFile)
}
