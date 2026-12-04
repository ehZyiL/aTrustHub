package vpn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	atrustclient "github.com/mythologyli/zju-connect/client/atrust"
	"github.com/mythologyli/zju-connect/client/atrust/auth"

	"github.com/ehzyil/connect-hub/internal/model"
)

// zjuLoginMethod builds what ZJU-Connect's Setup needs for this access
// point: a password login, or the callback of an external login such as
// the WeCom QR code.
func zjuLoginMethod(ctx context.Context, point model.AccessPoint, creds Credentials, hasSession bool, under ...Underlay) (auth.LoginMethod, error) {
	switch model.AuthMode(point.AuthMode) {
	case model.AuthModeAuto:
		return autoLoginMethod(ctx, point, creds, under...)
	case model.AuthModeWeCom:
		return externalLoginMethod(ctx, point, creds, under...)
	case model.AuthModeSSO:
		// 浏览器只负责走完单点登录并交回授权码；登录本身仍由客户端完成，
		// 这样隧道用的是它自己的设备号与签名，服务器不会拒绝。
		if creds.ExternalLogin == nil {
			return nil, errors.New("单点登录需要支持的 Chromium 浏览器：请安装 Chrome、Edge 或 Chromium")
		}
		return externalLoginMethod(ctx, point, creds, under...)
	default:
		// 密码模式也问一次服务端公告的登录域：LoginDomain 为空时 model 会预填
		// "Radius"（沿用 ZJU-Connect 的历史默认），但很多 aTrust 服务器只公告
		// local，直接拿预填值登录会报
		//   auth type/login domain combination not found: auth type: auth/psw, login domain: Radius
		// 而「自动识别」根本不会走到这里。配了域名且服务端确实有这个域时，
		// pickPasswordAuthInfo 仍然优先它，行为不变。
		if strings.TrimSpace(creds.Login) != "" {
			if infos, err := authInfoList(ctx, point, under...); err == nil {
				return passwordLoginMethod(point, creds, passwordDomain(infos, point.LoginDomain))
			}
		}
		return passwordLoginMethod(point, creds, point.LoginDomain)
	}
}

// autoLoginMethod asks the server what it offers: a stored password and
// auth/psw win, otherwise the first WeCom/enterprise external login.
func autoLoginMethod(ctx context.Context, point model.AccessPoint, creds Credentials, under ...Underlay) (auth.LoginMethod, error) {
	infos, err := authInfoList(ctx, point, under...)
	if err != nil {
		// A stored password still lets the login proceed without the
		// discovery call.
		if strings.TrimSpace(creds.Login) != "" {
			return passwordLoginMethod(point, creds, point.LoginDomain)
		}
		return nil, fmt.Errorf("获取登录方式失败：%w", err)
	}
	if strings.TrimSpace(creds.Login) != "" {
		if info, ok := pickPasswordAuthInfo(infos, point.LoginDomain); ok {
			return passwordLoginMethod(point, creds, info.LoginDomain)
		}
	}
	if strings.TrimSpace(creds.Login) == "" && strings.TrimSpace(point.Username) != "" {
		if _, ok := pickPasswordAuthInfo(infos, point.LoginDomain); ok {
			return nil, errors.New("该接入点填了用户名但没有保存密码：请在编辑里填写密码；不想用密码就把用户名清空")
		}
	}
	if info, ok := pickExternalAuthInfo(infos, point.LoginDomain); ok {
		return externalLoginMethodFromInfo(ctx, point, creds, info)
	}
	if _, ok := pickPasswordAuthInfo(infos, point.LoginDomain); ok {
		return nil, errors.New("服务器支持账号密码认证，但没有保存密码；请填写密码，或把认证方式改成扫码")
	}
	return nil, fmt.Errorf("服务器没有可用的登录方式；可用：%s", describeAuthInfo(infos))
}

func passwordLoginMethod(point model.AccessPoint, creds Credentials, domain string) (auth.LoginMethod, error) {
	if domain == "" {
		domain = "Radius"
	}
	return auth.NewLoginMethod(auth.LoginMethodOptions{
		AuthType: "auth/psw",
		Username: point.Username,
		Password: creds.Login,
		Domain:   domain,
	})
}

// passwordDomain 用服务端公告的域纠正配置：配了且公告了就用配置的，否则用
// 公告列表里第一个密码域；一个都没有时保留配置值（让服务端报出具体错误）。
func passwordDomain(infos []auth.AuthInfo, configured string) string {
	if info, ok := pickPasswordAuthInfo(infos, configured); ok {
		return info.LoginDomain
	}
	return configured
}

func pickPasswordAuthInfo(infos []auth.AuthInfo, preferredDomain string) (auth.AuthInfo, bool) {
	var first *auth.AuthInfo
	for i := range infos {
		info := infos[i]
		if info.AuthType != "auth/psw" {
			continue
		}
		if preferredDomain != "" && strings.EqualFold(info.LoginDomain, preferredDomain) {
			return info, true
		}
		if first == nil {
			first = &info
		}
	}
	if first == nil {
		return auth.AuthInfo{}, false
	}
	return *first, true
}

// externalLoginMethod asks the server which external login methods it
// offers, opens the first WeCom/enterprise one, and turns the callback the
// provider redirected to into the login method ZJU-Connect takes.
func externalLoginMethod(ctx context.Context, point model.AccessPoint, creds Credentials, under ...Underlay) (auth.LoginMethod, error) {
	if creds.ExternalLogin == nil {
		return nil, errors.New("扫码登录需要主窗口")
	}
	infos, err := authInfoList(ctx, point, under...)
	if err != nil {
		return nil, fmt.Errorf("获取登录方式失败：%w", err)
	}
	info, ok := pickExternalAuthInfo(infos, point.LoginDomain)
	if !ok {
		return nil, fmt.Errorf("服务器没有可用的企业微信/外部登录方式；可用：%s", describeAuthInfo(infos))
	}
	if info.AuthType != "auth/qywechat" && strings.TrimSpace(info.LoginURL) == "" {
		return nil, fmt.Errorf("服务器没有给出 %s 的登录地址", info.AuthType)
	}

	return externalLoginMethodFromInfo(ctx, point, creds, info)
}

func externalLoginMethodFromInfo(ctx context.Context, point model.AccessPoint, creds Credentials, info auth.AuthInfo) (auth.LoginMethod, error) {
	if creds.ExternalLogin == nil {
		return nil, errors.New("扫码登录需要主窗口")
	}
	if info.AuthType == "auth/qywechat" {
		// Let the login method build the QR URL from its own session's
		// auth config: the state in that URL is the one the callback is
		// checked against.
		return auth.QyWechatLogin{Domain: info.LoginDomain, WebLogin: true, Open: func(loginURL string) (string, error) {
			return creds.ExternalLogin(ctx, loginURL)
		}}, nil
	}
	loginURL, err := authLoginURL(info, point)
	if err != nil {
		return nil, err
	}
	callback, err := creds.ExternalLogin(ctx, loginURL)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("登录未完成：%w", err)
	}
	return loginMethodFromCallback(info, callback, point.Server)
}

// authInfoList propagates cancellation into the actual request and borrows the
// active connector's network policy. Legacy callers own a temporary default.
func authInfoList(ctx context.Context, point model.AccessPoint, supplied ...Underlay) (infos []auth.AuthInfo, err error) {
	defer func() {
		if recover() != nil {
			infos, err = nil, errors.New("获取登录方式发生异常")
		}
	}()
	var under Underlay
	if len(supplied) != 0 {
		under = supplied[0]
	} else {
		under, err = desktopUnderlayFactory("114.114.114.114")(ctx, point)
		if err != nil {
			return nil, err
		}
		defer under.Close()
	}
	return atrustclient.GetAuthInfoListContext(ctx, point.Server, point.Port, under)
}

// pickExternalAuthInfo chooses the WeCom/enterprise external login among
// what the server offers. The server's authName ("企业微信认证") is the
// clearest signal; the login domain breaks ties.
func pickExternalAuthInfo(infos []auth.AuthInfo, preferredDomain string) (auth.AuthInfo, bool) {
	type scored struct {
		info  auth.AuthInfo
		score int
	}
	var candidates []scored
	for _, info := range infos {
		if info.AuthType != "auth/httpsOauth2" && info.AuthType != "auth/cas" && info.AuthType != "auth/qywechat" {
			continue
		}
		name := strings.ToLower(info.AuthName)
		score := 0
		switch {
		case containsAny(name, "企业微信", "wework", "wecom", "wxwork"):
			score += 20
		case containsAny(name, "微信", "wechat"):
			score += 8
		}
		switch info.AuthType {
		case "auth/qywechat":
			score += 10
		case "auth/httpsOauth2":
			score += 2
		case "auth/cas":
			score++
		}
		if preferredDomain != "" && strings.EqualFold(info.LoginDomain, preferredDomain) {
			score++
		}
		candidates = append(candidates, scored{info: info, score: score})
	}
	if len(candidates) == 0 {
		return auth.AuthInfo{}, false
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].score > candidates[j].score })
	return candidates[0].info, true
}

func containsAny(s string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

func describeAuthInfo(infos []auth.AuthInfo) string {
	if len(infos) == 0 {
		return "（无）"
	}
	parts := make([]string, 0, len(infos))
	for _, info := range infos {
		label := info.AuthType
		if info.AuthName != "" {
			label += "（" + info.AuthName + "）"
		}
		if info.LoginDomain != "" {
			label += " 域=" + info.LoginDomain
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, "；")
}

// loginMethodFromCallback validates the callback against the configured
// server and builds the matching ZJU-Connect login method. The callback's
// code or ticket is what the aTrust server exchanges for a portal ticket.
func loginMethodFromCallback(info auth.AuthInfo, callback, server string) (auth.LoginMethod, error) {
	u, err := url.Parse(callback)
	if err != nil {
		return nil, fmt.Errorf("回调地址无效：%w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, errors.New("回调地址不是 https")
	}
	if !strings.EqualFold(u.Hostname(), server) {
		return nil, fmt.Errorf("回调地址的主机是 %s，不是配置的服务器 %s", u.Hostname(), server)
	}
	domain := info.LoginDomain
	if domain == "" {
		domain = "Radius"
	}
	path := strings.TrimSuffix(u.Path, "/")
	switch info.AuthType {
	case "auth/httpsOauth2":
		if path != "/passport/v1/auth/httpsOauth2" || u.Query().Get("code") == "" {
			return nil, errors.New("回调地址缺少 code")
		}
		return auth.HTTPSOauth2Login{Domain: domain, Callback: callback}, nil
	case "auth/qywechat":
		if path != "/passport/v1/auth/qywechat" || u.Query().Get("code") == "" {
			return nil, errors.New("回调地址缺少 code")
		}
		return auth.QyWechatLogin{Domain: domain, Callback: callback}, nil
	case "auth/cas":
		// 门户自己的快捷登录页也带票：票藏在 data 参数里，
		// 页面脚本再把它交给服务器。
		if path == "/portal/shortcut.html" {
			ticket := ticketFromShortcut(u)
			if ticket == "" {
				return nil, errors.New("快捷登录地址里没有 ticket")
			}
			return auth.CASLogin{Domain: domain, Ticket: ticket}, nil
		}
		if path != "/passport/v1/auth/cas" || u.Query().Get("ticket") == "" {
			return nil, errors.New("回调地址缺少 ticket")
		}
		return auth.CASLogin{Domain: domain, Ticket: u.Query().Get("ticket")}, nil
	default:
		return nil, fmt.Errorf("不支持的登录方式：%s", info.AuthType)
	}
}

// authLoginURL opens the page the identity provider shows: WeCom's QR page
// for auth/qywechat, or the server's login page for OAuth2/CAS. aTrust
// returns some of these relative to its own origin.
func authLoginURL(info auth.AuthInfo, point model.AccessPoint) (string, error) {
	host := point.Server
	if point.Port != 0 && point.Port != 443 {
		host = net.JoinHostPort(point.Server, strconv.Itoa(point.Port))
	}
	base := "https://" + host

	if info.AuthType == "auth/qywechat" {
		return auth.QyWechatLoginURL(base, info)
	}
	raw := strings.TrimSpace(info.LoginURL)
	if raw == "" {
		return "", fmt.Errorf("服务器没有给出 %s 的登录地址", info.AuthType)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("登录地址无效：%w", err)
	}
	if !u.IsAbs() {
		u, err = url.Parse(base + "/" + strings.TrimPrefix(raw, "/"))
		if err != nil {
			return "", fmt.Errorf("登录地址无效：%w", err)
		}
	}
	return u.String(), nil
}

// AuthMethod is one login method the server offers, for the editor's
// "detect" button.
type AuthMethod struct {
	Type   string
	Domain string
	Name   string
}

// Label is the method as the UI lists it.
func (m AuthMethod) Label() string {
	name := m.Name
	if name == "" {
		name = m.Type
	}
	if m.Domain != "" {
		return name + "（" + m.Domain + "）"
	}
	return name
}

// DetectAuthMethods asks the server which login methods it offers. It does
// not log in.
func DetectAuthMethods(ctx context.Context, point model.AccessPoint) ([]AuthMethod, error) {
	return DetectAuthMethodsWithUnderlay(ctx, point, desktopUnderlayFactory("114.114.114.114"))
}

// DetectAuthMethodsWithUnderlay applies the same host network policy used by
// login, including when another access point already owns the system VPN.
func DetectAuthMethodsWithUnderlay(ctx context.Context, point model.AccessPoint, factory UnderlayFactory) ([]AuthMethod, error) {
	if factory == nil {
		return nil, errors.New("认证探测缺少底层拨号工厂")
	}
	under, err := factory(ctx, point)
	if err != nil {
		return nil, err
	}
	if under == nil {
		return nil, errors.New("认证探测缺少底层拨号实例")
	}
	defer under.Close()
	infos, err := authInfoList(ctx, point, under)
	if err != nil {
		return nil, err
	}
	out := make([]AuthMethod, 0, len(infos))
	for _, info := range infos {
		out = append(out, AuthMethod{Type: info.AuthType, Domain: info.LoginDomain, Name: info.AuthName})
	}
	return out, nil
}

// loginErrorFor turns a client's low-level error into what the user has to do
// about it, for the modes that cannot fall back on a password.
func loginErrorFor(point model.AccessPoint, err error) error {
	if err == nil {
		return nil
	}
	if model.AuthMode(point.AuthMode) != model.AuthModeSSO {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "not logged in") || strings.Contains(msg, "login method is nil") {
		return errors.New("单点登录的会话已失效：请点接入点上的「登录」，用浏览器重新登录")
	}
	return err
}

// ticketFromShortcut pulls the ticket out of the portal's shortcut page, whose
// data parameter carries {"ticket":"…","env":{…}}.
func ticketFromShortcut(u *url.URL) string {
	raw := u.Query().Get("data")
	if raw == "" {
		return ""
	}
	var payload struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Ticket)
}
