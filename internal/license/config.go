package license

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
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
	// UpdateKeys 是更新清单的验签公钥。它和许可公钥是同一组 `publicKeys`：
	// 服务端用同一把 RSA 私钥分别签发许可与清单（typ 不同），客户端因此只需要
	// 内置一套公钥，也不需要第二个密钥轮换流程。
	UpdateKeys []*rsa.PublicKey
	// UpdateEndpoint 是清单接口地址，由 issuer 推导；为空表示这个构建不做清单检查。
	UpdateEndpoint string
	// UpdateChannel 是请求的更新渠道（stable / beta）。
	UpdateChannel string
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
		PublicKeys    []string `json:"publicKeys"`
		UpdateChannel string   `json:"updateChannel"`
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
	// product 与 serviceId 是同一个值：只写 product 时把它补进交给内核的那份配置。
	// 否则内核仍按 Connect Hub 判 service_id，第二产品签发的许可会被全部拒收，
	// 而客户端只报「无法完成授权检查」，查不出原因。
	if config.Product != "" && config.ServiceID == "" {
		patched, err := injectServiceID(raw, config.Product)
		if err != nil {
			return zero, ErrDesktopBuildConfig
		}
		raw = patched
	}
	trust, err := hublicense.ParseEmbeddedTrust(base64.RawURLEncoding.EncodeToString(raw))
	if err != nil {
		return zero, ErrDesktopBuildConfig
	}
	product := config.Product
	if product == "" {
		product = config.ServiceID
	}
	if product == "" {
		// 与 oauth_client.go 的默认产品保持一致：老配置不写 product 时，
		// 授权流程按 Connect Hub 处理，更新清单请求也必须用同一个值。
		// 这里留空会让请求变成 product=（空串），服务端直接 400。
		product = DefaultDesktopService
	}
	channel := strings.TrimSpace(config.UpdateChannel)
	if channel == "" {
		channel = "stable"
	}
	if channel != "stable" && channel != "beta" {
		return zero, ErrDesktopBuildConfig
	}
	updateKeys, err := parseUpdateKeys(config.PublicKeys)
	if err != nil {
		return zero, ErrDesktopBuildConfig
	}
	return DesktopBuildConfig{
		Issuer: config.Issuer, ClientID: config.ClientID, Build: config.Build, Trust: trust,
		Product: product, DocsURL: config.DocsURL,
		UpdateKeys:     updateKeys,
		UpdateEndpoint: strings.TrimSuffix(strings.TrimSpace(config.Issuer), "/") + updateEndpointPath,
		UpdateChannel:  channel,
	}, nil
}

// updateEndpointPath 是 cf-auth 的公开清单接口。它不走 /api/desktop/*：
// 许可失效的客户端也必须能查到修复版。
const updateEndpointPath = "/api/public/desktop-updates"

// parseUpdateKeys 与内核的 ParseEmbeddedTrust 采用同一套公钥规则。数据库里的
// 公钥是攻击面：接受弱密钥或不可解析的 PEM 等于把「验签」变成「谁也不验」。
func parseUpdateKeys(values []string) ([]*rsa.PublicKey, error) {
	if len(values) > 4 {
		return nil, ErrDesktopBuildConfig
	}
	keys := make([]*rsa.PublicKey, 0, len(values))
	for _, value := range values {
		block, rest := pem.Decode([]byte(value))
		if block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 {
			return nil, ErrDesktopBuildConfig
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		key, valid := parsed.(*rsa.PublicKey)
		if err != nil || !valid || key.N == nil || key.N.Sign() <= 0 || key.N.BitLen() < 2048 ||
			key.N.BitLen() > 8192 || key.E < 3 || key.E > (1<<31)-1 || key.E%2 == 0 {
			return nil, ErrDesktopBuildConfig
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// injectServiceID 在交给内核之前把 serviceId 补成产品标识。重新编码是为了让
// 「只写 product」的配置也能被内核正确解析；字段顺序无关紧要，内核只校验
// 结构、重复字段与值本身。
func injectServiceID(raw []byte, serviceID string) ([]byte, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, ErrDesktopBuildConfig
	}
	value, err := json.Marshal(serviceID)
	if err != nil {
		return nil, err
	}
	fields["serviceId"] = value
	patched, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return patched, nil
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
