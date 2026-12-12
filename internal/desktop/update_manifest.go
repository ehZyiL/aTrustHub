package desktop

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
)

// updateManifestType 是清单的 JWS 类型标识。许可令牌有自己的 typ，客户端据此
// 区分「这是一份更新清单」与「这是一张许可」，不能混用同一份验签代码。
const updateManifestType = "connect-hub-update+jwt"

const (
	manifestHeaderLimit  = 4 << 10
	manifestPayloadLimit = 64 << 10
	// 单个安装包上限：超过这个体积说明清单本身不可信，或我们的构建流程出了问题。
	updateArtifactLimit = 2 << 30
)

var (
	errUpdateManifest = errors.New("更新清单校验失败")
	// errReleaseNotFound 表示服务端查询成功、但当前平台/架构/渠道确实没有可
	// 下载的包。它与「网络挂了」必须分开：前者要清掉界面上的旧升级按钮，
	// 后者应该保留上一次查询结果，不拿一次瞬时失败去否定已经查到的版本。
	errReleaseNotFound = errors.New("当前渠道没有可用的安装包")
	// errUpdateConfig 表示服务端根本没有这个产品：构建配置里的 product 与
	// cf-auth 的桌面产品对不上。这类错误重试无用，必须让用户/管理员看到，
	// 否则只会表现为「永远没有新版本」。
	errUpdateConfig = errors.New("更新配置与服务端不一致")
	// errUpdateManualOnly 表示这个平台没有可用的静默安装路径，只能下载后
	// 交给用户自己安装（macOS 未公证、Linux 需要 root 装系统助手）。
	errUpdateManualOnly = errors.New("此平台只能手动安装")
)

// manifestSource 描述「去哪里问版本、拿什么公钥验签」。它来自构建时嵌入的
// 授权配置，所以换地址不用改代码，只换打包配置。
type manifestSource struct {
	Endpoint string
	Product  string
	Platform string
	Arch     string
	Channel  string
	Keys     []*rsa.PublicKey
	Build    int64
}

// updateManifestSource 只有带授权配置的构建才有：开发包与旧包继续走原来的
// GitHub 版本检查，不会因为缺配置而失去「检查更新」。
func (a *app) updateManifestSource() (manifestSource, bool) {
	if a.desktopAuth == nil {
		return manifestSource{}, false
	}
	config := a.desktopAuth.config
	if config.UpdateEndpoint == "" || len(config.UpdateKeys) == 0 {
		return manifestSource{}, false
	}
	platform, ok := updatePlatform(runtime.GOOS)
	if !ok {
		return manifestSource{}, false
	}
	arch, ok := updateArch(runtime.GOARCH)
	if !ok {
		return manifestSource{}, false
	}
	channel := config.UpdateChannel
	if channel == "" {
		channel = "stable"
	}
	return manifestSource{
		Endpoint: config.UpdateEndpoint,
		Product:  config.Product,
		Platform: platform,
		Arch:     arch,
		Channel:  channel,
		Keys:     config.UpdateKeys,
		Build:    config.Build,
	}, true
}

// updatePlatform 把 Go 的 GOOS 映射成清单里的平台名。名字必须与 cf-auth
// 发布记录里的一致，写错只会得到 400。
func updatePlatform(goos string) (string, bool) {
	switch goos {
	case "windows", "linux", "darwin":
		return goos, true
	default:
		return "", false
	}
}

func updateArch(goarch string) (string, bool) {
	switch goarch {
	case "amd64", "arm64", "386":
		return goarch, true
	default:
		return "", false
	}
}

// updateManifest 是清单 JWS 的载荷。字段与 cf-auth 的 desktop-releases.mjs
// 一一对应；少一个字段就意味着客户端少一道校验。
type updateManifest struct {
	Issuer      string `json:"iss"`
	Product     string `json:"product"`
	Channel     string `json:"channel"`
	Platform    string `json:"platform"`
	Arch        string `json:"arch"`
	Version     string `json:"version"`
	MinBuild    int64  `json:"minBuild"`
	ForceUpdate bool   `json:"forceUpdate"`
	FileName    string `json:"fileName"`
	Format      string `json:"format"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Notes       string `json:"notes"`
	URL         string `json:"url"`
}

// fetchManifest 只认 cf-auth 的公开清单接口。它不需要登录，也不走代理镜像：
// 与许可同一个域名，能不能登录授权本来就取决于这条链路通不通。
func fetchManifest(ctx context.Context, client *http.Client, source manifestSource) (*updateInfo, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL(source), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "aTrustHub/"+appBuild)
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		// 404 有两种来源，服务端用 body 里的 code 区分：产品没登记是配置错误，
		// 当前平台没发布只是「暂时没包」。混在一起会让配置写错也变成静默。
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 4<<10))
		var body struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(detail, &body)
		if body.Code == "desktop_product_not_found" {
			return nil, errUpdateConfig
		}
		return nil, errReleaseNotFound
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 256<<10))
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Manifest string `json:"manifest"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("解析清单响应：%w", err)
	}
	if strings.TrimSpace(envelope.Manifest) == "" {
		return nil, fmt.Errorf("清单响应里没有签名")
	}
	payload, err := verifyManifestToken(envelope.Manifest, source.Keys)
	if err != nil {
		return nil, err
	}
	var manifest updateManifest
	if err := json.Unmarshal(payload, &manifest); err != nil {
		return nil, fmt.Errorf("解析清单：%w", err)
	}
	if err := manifest.validate(source); err != nil {
		return nil, err
	}
	return &updateInfo{
		Version:     strings.TrimPrefix(strings.TrimSpace(manifest.Version), "v"),
		URL:         manifest.URL,
		Notes:       summaryLine(manifest.Notes),
		Source:      shortHost(source.Endpoint),
		SHA256:      manifest.SHA256,
		Size:        manifest.Size,
		FileName:    manifest.FileName,
		Format:      manifest.Format,
		ForceUpdate: manifest.ForceUpdate,
		Signed:      true,
		Outdated:    manifest.MinBuild > 0 && source.Build > 0 && source.Build < manifest.MinBuild,
	}, nil
}

func manifestURL(source manifestSource) string {
	query := url.Values{
		"product":  {source.Product},
		"platform": {source.Platform},
		"arch":     {source.Arch},
		"channel":  {source.Channel},
	}
	return source.Endpoint + "?" + query.Encode()
}

// verifyManifestToken 用构建时嵌入的公钥验 RS256 签名。逐把公钥试签而不是先
// 解析 kid：轮换密钥时旧公钥仍留在配置里，客户端不需要认识 kid 的编码规则。
func verifyManifestToken(token string, keys []*rsa.PublicKey) ([]byte, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errUpdateManifest
	}
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || len(header) > manifestHeaderLimit {
		return nil, errUpdateManifest
	}
	var protected struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if json.Unmarshal(header, &protected) != nil || protected.Alg != "RS256" || protected.Typ != updateManifestType {
		return nil, errUpdateManifest
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(payload) > manifestPayloadLimit {
		return nil, errUpdateManifest
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) == 0 {
		return nil, errUpdateManifest
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	for _, key := range keys {
		if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) == nil {
			return payload, nil
		}
	}
	return nil, errUpdateManifest
}

// validate 保证清单只描述「这次请求的那一份发布」。少了这一层，服务端一次
// 配置失误就能让 Windows 客户端去装 Linux 的包。
func (manifest updateManifest) validate(source manifestSource) error {
	if manifest.Issuer != strings.TrimSuffix(source.Endpoint, "/api/public/desktop-updates") {
		return errUpdateManifest
	}
	if manifest.Product != source.Product || manifest.Platform != source.Platform ||
		manifest.Arch != source.Arch || manifest.Channel != source.Channel {
		return errUpdateManifest
	}
	if strings.TrimSpace(manifest.Version) == "" || len(manifest.Version) > 64 {
		return errUpdateManifest
	}
	if len(manifest.SHA256) != 64 || strings.ToLower(manifest.SHA256) != manifest.SHA256 {
		return errUpdateManifest
	}
	if _, err := hex.DecodeString(manifest.SHA256); err != nil {
		return errUpdateManifest
	}
	if manifest.Size <= 0 || manifest.Size > updateArtifactLimit {
		return errUpdateManifest
	}
	if !validArtifactName(manifest.FileName) {
		return errUpdateManifest
	}
	// 下载地址必须与清单接口同源。签名已经保证内容，这里再钉住主机与协议是
	// 为了让「换 CDN」变成一个显式的配置改动，而不是清单里随便写的地址。
	download, err := url.Parse(manifest.URL)
	if err != nil || download.User != nil {
		return errUpdateManifest
	}
	endpoint, err := url.Parse(source.Endpoint)
	if err != nil || download.Scheme != endpoint.Scheme || download.Host != endpoint.Host ||
		download.Path != "/api/public/desktop-updates/download" {
		return errUpdateManifest
	}
	return nil
}

// validArtifactName 只允许单调的文件名：它会参与本地临时文件路径的拼装，
// 带上分隔符或 ".." 就等于让服务端决定文件写到哪。
func validArtifactName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '+' || r == '-':
		default:
			return false
		}
		if i == 0 && (r == '.' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// updateAutoInstallFormat 是每个平台「会自动装」的形态。服务端只会把这一种
// 形态放进清单，两边对不上时客户端必须放弃自动安装而不是硬装：
// 对 zip 执行 NSIS /S 只会留下一堆半成品文件。
func updateAutoInstallFormat(goos string) string {
	switch goos {
	case "windows":
		return "exe"
	case "darwin":
		return "dmg"
	case "linux":
		return "tar.gz"
	}
	return ""
}

// formatAllowsAutoInstall 判断这份清单产物能不能被静默安装。
func formatAllowsAutoInstall(goos, format string) bool {
	yes := updateAutoInstallFormat(goos)
	return yes != "" && format == yes
}

// updateCheckTimeout 覆盖整个检查（含一次重试空间），下载走自己的超时。
const updateCheckTimeout = 45 * time.Second
