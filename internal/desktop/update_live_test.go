package desktop

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"
)

// 对着一个真正跑起来的 cf-auth 做一次完整取包：查询清单、验签、下载、校验摘要。
// 需要本地起 Worker 并先发布一个版本：
//
//	cd cf-auth && npx wrangler dev --port 8787
//	CONNECT_HUB_UPDATE_ENDPOINT=http://127.0.0.1:8787/api/public/desktop-updates \
//	CONNECT_HUB_UPDATE_KEY_FILE=/tmp/update-key.pub.pem \
//	[CONNECT_HUB_UPDATE_CHANNEL=beta] \
//	go test -run TestLiveUpdateEndpoint ./internal/desktop/
//
// 默认跳过：普通单测不应该依赖任何外部进程。这里不限制 endpoint 的 scheme，
// 所以本地 http 也能跑通「取清单 → 验签 → 下载 → 摘要一致」整条链路；生产构建
// 的 scheme 由构建配置的 issuer 保证是 https。
func TestLiveUpdateEndpoint(t *testing.T) {
	endpoint := os.Getenv("CONNECT_HUB_UPDATE_ENDPOINT")
	keyFile := os.Getenv("CONNECT_HUB_UPDATE_KEY_FILE")
	if endpoint == "" || keyFile == "" {
		t.Skip("需要 CONNECT_HUB_UPDATE_ENDPOINT 与 CONNECT_HUB_UPDATE_KEY_FILE，见函数注释")
	}

	raw, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 {
		t.Fatalf("公钥文件格式不对：%s", keyFile)
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		t.Fatal("公钥不是 RSA")
	}

	channel := os.Getenv("CONNECT_HUB_UPDATE_CHANNEL")
	if channel == "" {
		channel = "stable"
	}
	source := manifestSource{
		Endpoint: endpoint,
		Product:  "connect-hub-desktop",
		Platform: "linux",
		Arch:     "amd64",
		Channel:  channel,
		Keys:     []*rsa.PublicKey{key},
	}

	// 真实安装包有二十多 MB，链路慢的时候 15 秒不够用；默认值保持短超时，
	// 需要跑真实包时用 CONNECT_HUB_UPDATE_TIMEOUT_SEC 放大。
	timeoutSec := 15
	if raw := os.Getenv("CONNECT_HUB_UPDATE_TIMEOUT_SEC"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			timeoutSec = parsed
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec+60)*time.Second)
	defer cancel()
	client := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}

	info, err := fetchManifest(ctx, client, source)
	if err != nil {
		t.Fatalf("取清单失败：%v", err)
	}
	if !info.Signed {
		t.Fatal("清单没有走签名路径")
	}
	if info.Format != "tar.gz" || info.FileName == "" || info.Size <= 0 {
		t.Fatalf("清单字段不对：%+v", info)
	}
	t.Logf("清单：version=%s format=%s size=%d sha=%s", info.Version, info.Format, info.Size, info.SHA256[:12])

	app := testApp(t)
	path, err := app.downloadArtifact(ctx, info)
	if err != nil {
		t.Fatalf("下载失败：%v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(body)) != info.Size {
		t.Fatalf("大小不符：%d != %d", len(body), info.Size)
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != info.SHA256 {
		t.Fatal("下载内容与清单摘要不一致")
	}
	t.Logf("下载并校验通过：%s（%d 字节）", path, len(body))
}
