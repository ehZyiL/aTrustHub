package license

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/mythologyli/zju-connect/hublicense"
)

var ErrDesktopBuildConfig = errors.New("invalid desktop license build configuration")

type DesktopBuildConfig struct {
	Issuer   string
	ClientID string
	Build    int64
	Trust    *hublicense.Trust
	// 以下字段是多产品化后新增的：同一个授权服务器可以给多个软件发许可，
	// 客户端只换这份配置就能接入第二个产品，代码不用改。
	// product 是服务端的 service_id（缺省按 Connect Hub 处理）。
	Product string
	// DocsURL 是该产品的使用说明地址；为空时「关于 → 使用说明」退回随包 README。
	DocsURL string
}

func ParseDesktopBuildConfig(raw []byte) (DesktopBuildConfig, error) {
	var zero DesktopBuildConfig
	if len(raw) > oauthBodyLimit || !uniqueJSONObject(raw) {
		return zero, ErrDesktopBuildConfig
	}
	var config struct {
		Issuer   string `json:"issuer"`
		ClientID string `json:"clientId"`
		Build    int64  `json:"build"`
		Product  string `json:"product"`
		// audience / serviceId / features / baseFeature / maxTtlSeconds 由内核
		// 的 ParseEmbeddedTrust 读取并校验；这里只做一遍形状检查，
		// 让打包门禁在配置写错时立刻失败，而不是等客户端运行才发现。
		Audience      string   `json:"audience"`
		ServiceID     string   `json:"serviceId"`
		Features      []string `json:"features"`
		MaxTTLSeconds int64    `json:"maxTtlSeconds"`
		DocsURL       string   `json:"docsUrl"`
	}
	if json.Unmarshal(raw, &config) != nil || config.Build < 1 || config.Build > (1<<53)-1 {
		return zero, ErrDesktopBuildConfig
	}
	if _, err := oauthIssuer(config.Issuer, config.ClientID); err != nil {
		return zero, ErrDesktopBuildConfig
	}
	if config.ServiceID != "" && config.Product != "" && config.ServiceID != config.Product {
		// 两个字段指向不同产品时，签发的许可与客户端期望的必然对不上。
		return zero, ErrDesktopBuildConfig
	}
	if config.DocsURL != "" && !validDocsURL(config.DocsURL) {
		return zero, ErrDesktopBuildConfig
	}
	trust, err := hublicense.ParseEmbeddedTrust(base64.RawURLEncoding.EncodeToString(raw))
	if err != nil {
		return zero, ErrDesktopBuildConfig
	}
	product := config.Product
	if product == "" {
		product = config.ServiceID
	}
	return DesktopBuildConfig{
		Issuer: config.Issuer, ClientID: config.ClientID, Build: config.Build, Trust: trust,
		Product: product, DocsURL: config.DocsURL,
	}, nil
}

// validDocsURL 只接受带主机的 https 链接：文档地址会交给系统浏览器打开，
// 放开 http 或自定义 scheme 等于把「点一下」变成任意程序执行。
func validDocsURL(raw string) bool {
	if len(raw) > 500 || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return false
	}
	return true
}
