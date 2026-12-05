package license

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/mythologyli/zju-connect/hublicense"
)

var ErrDesktopLicense = hublicense.ErrLicense

type DesktopLeaseClaims = hublicense.Claims

var leaseUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// reject 把「为什么拒绝」带进错误里。hublicense.Verify 只有 ErrLicense 一个返回值，
// 线上只看到「许可无效」时无法判断是本机时钟、issuer 还是签名的问题，只能靠猜。
func reject(format string, args ...any) error {
	return fmt.Errorf("%w：%s", ErrDesktopLicense, fmt.Sprintf(format, args...))
}

func (client *OAuthClient) VerifyDesktopLease(token string, trust *hublicense.Trust, subject string, lease DesktopLeaseRequest, now time.Time) (DesktopLeaseClaims, error) {
	claims, err := trust.Verify(token, now)
	if err != nil {
		return DesktopLeaseClaims{}, reject("%s", explainLeaseRejection(token, client.issuer, client.audienceOrDefault(), client.serviceIDOrDefault(), now))
	}
	if claims.Issuer != client.issuer {
		return DesktopLeaseClaims{}, reject("许可 issuer=%q，本机打包配置的 issuer=%q", claims.Issuer, client.issuer)
	}
	if claims.Subject != subject {
		return DesktopLeaseClaims{}, reject("许可 subject=%q 与本次登录账号 %q 不一致", claims.Subject, subject)
	}
	if claims.DeviceID != lease.DeviceID {
		return DesktopLeaseClaims{}, reject("许可 device_id=%q 与本次请求的设备 %q 不一致", claims.DeviceID, lease.DeviceID)
	}
	if claims.RunID != lease.RunID {
		return DesktopLeaseClaims{}, reject("许可 run_id=%q 与本次运行 %q 不一致", claims.RunID, lease.RunID)
	}
	_, deviceJKT, deviceErr := desktopDeviceKey(lease.DeviceKey)
	_, runJKT, runErr := desktopDeviceKey(lease.RunKey)
	if deviceErr != nil || runErr != nil || deviceJKT == runJKT {
		return DesktopLeaseClaims{}, reject("本机设备密钥与运行密钥不可用（或相同）")
	}
	if claims.DeviceJKT != deviceJKT {
		return DesktopLeaseClaims{}, reject("许可 device_jkt 与本机设备公钥不符")
	}
	if claims.Confirmation.JKT != runJKT {
		return DesktopLeaseClaims{}, reject("许可 cnf.jkt 与本次运行公钥不符")
	}
	return claims, nil
}

// explainLeaseRejection 对着许可的明文声明复述一遍 Claims.valid 的条件，把第一个
// 不成立的说出来。只用于生成可读的原因，判断仍以 trust.Verify 为准。
func explainLeaseRejection(token, issuer, audience, serviceID string, now time.Time) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "许可不是三段式 JWT"
	}
	encoding := base64.RawURLEncoding.Strict()
	headerRaw, headerErr := encoding.DecodeString(parts[0])
	payloadRaw, payloadErr := encoding.DecodeString(parts[1])
	if headerErr != nil || payloadErr != nil {
		return "许可的 header/claims 不是合法的 base64url"
	}
	if !uniqueJSONObject(headerRaw) {
		return "许可头包含重复字段"
	}
	if !uniqueJSONObject(payloadRaw) {
		return "许可声明包含重复字段"
	}
	var header map[string]string
	var claims DesktopLeaseClaims
	if json.Unmarshal(headerRaw, &header) != nil || json.Unmarshal(payloadRaw, &claims) != nil {
		return "许可的 header/claims 不是合法 JSON 对象"
	}
	if header["alg"] != "RS256" {
		return fmt.Sprintf("许可签名算法 alg=%q，只接受 RS256", header["alg"])
	}
	if header["typ"] != "connect-hub-license+jwt" {
		return fmt.Sprintf("许可类型 typ=%q，应为 connect-hub-license+jwt", header["typ"])
	}
	kind := "签名校验失败"
	if header["kid"] == "" {
		kind = "许可头缺少 kid，签名校验失败"
	} else {
		kind = fmt.Sprintf("签名校验失败（kid=%s）：打包进本机的公钥不是签发这把密钥", header["kid"])
	}
	switch {
	case claims.Issuer != issuer:
		return fmt.Sprintf("许可 issuer=%q，本机打包配置的 issuer=%q", claims.Issuer, issuer)
	case claims.Audience != audience:
		return fmt.Sprintf("许可 aud=%q，应为 %q", claims.Audience, audience)
	case claims.ServiceID != serviceID:
		return fmt.Sprintf("许可 service_id=%q，应为 %q", claims.ServiceID, serviceID)
	case claims.Subject == "":
		return "许可缺少 sub"
	case !leaseUUID.MatchString(claims.DeviceID):
		return fmt.Sprintf("许可 device_id=%q 不是 UUID", claims.DeviceID)
	case !leaseUUID.MatchString(claims.RunID):
		return fmt.Sprintf("许可 run_id=%q 不是 UUID", claims.RunID)
	case !leaseUUID.MatchString(claims.ID):
		return fmt.Sprintf("许可 jti=%q 不是 UUID", claims.ID)
	case claims.IssuedAt < 1:
		return "许可缺少 iat"
	case claims.IssuedAt > now.Unix()+120:
		return fmt.Sprintf("许可签发时间比本机时钟晚 %s：本机时钟偏慢或未同步，校准系统时间后重试",
			time.Duration(claims.IssuedAt-now.Unix())*time.Second)
	case claims.NotBefore != claims.IssuedAt:
		return "许可 nbf 与 iat 不一致"
	case claims.Expires <= now.Unix():
		return fmt.Sprintf("许可已过期（本机时钟比签发端快 %s）",
			time.Duration(now.Unix()-claims.Expires)*time.Second)
	case claims.Expires-claims.IssuedAt > 4200:
		return fmt.Sprintf("许可有效期 %s 超过协议上限 70 分钟",
			time.Duration(claims.Expires-claims.IssuedAt)*time.Second)
	case claims.Sequence < 1:
		return "许可缺少 lease_seq"
	case claims.PolicyRevision < 1:
		return "许可缺少 policy_revision"
	case len(claims.Features) == 0:
		return "许可没有任何 feature"
	}
	seen := make(map[string]bool, len(claims.Features))
	for _, feature := range claims.Features {
		switch feature {
		case "desktop.use", "relay.share", "relay.join", "cleanup.run":
			seen[feature] = true
		default:
			return fmt.Sprintf("许可包含未知 feature %q", feature)
		}
	}
	if !seen["desktop.use"] {
		return "许可不含 desktop.use"
	}
	return kind
}

func uniqueJSONObject(raw []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for decoder.More() {
		field, err := decoder.Token()
		name, valid := field.(string)
		folded := strings.ToLower(name)
		if err != nil || !valid || seen[folded] {
			return false
		}
		seen[folded] = true
		var value json.RawMessage
		if decoder.Decode(&value) != nil || (folded == "cnf" && !uniqueJSONObject(value)) {
			return false
		}
	}
	closing, err := decoder.Token()
	if err != nil || closing != json.Delim('}') {
		return false
	}
	_, err = decoder.Token()
	return err == io.EOF
}
