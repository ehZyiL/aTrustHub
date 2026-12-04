package vpn

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mythologyli/zju-connect/client/atrust/auth"

	"github.com/ehzyil/connect-hub/internal/model"
)

func TestClientDataRoundTrip(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`{"deviceID":"abc","cookies":[{"name":"a","value":"b"}]}`)
	if err := writeClientData(dir, "point1", data); err != nil {
		t.Fatal(err)
	}
	got, err := readClientData(dir, "point1")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Errorf("got %q", got)
	}
	path := clientDataPath(dir, "point1")
	if !strings.HasSuffix(path, filepath.Join("atrust", "point1.json")) {
		t.Errorf("path = %q", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); runtime.GOOS != "windows" && mode != 0o600 {
		t.Errorf("mode = %o", mode)
	}
}

func TestClientDataMissingAndInvalid(t *testing.T) {
	dir := t.TempDir()
	if data, err := readClientData(dir, "nope"); err != nil || data != nil {
		t.Fatalf("missing gave %q, %v", data, err)
	}
	path := clientDataPath(dir, "bad")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := readClientData(dir, "bad"); err != nil || data != nil {
		t.Fatalf("invalid gave %q, %v", data, err)
	}
}

func TestFriendlyConnectError(t *testing.T) {
	if got := friendlyConnectError(context.DeadlineExceeded); !strings.Contains(got, "超时") {
		t.Errorf("deadline = %q", got)
	}
	if got := friendlyConnectError(context.Canceled); !strings.Contains(got, "取消") {
		t.Errorf("canceled = %q", got)
	}
	if got := friendlyConnectError(os.ErrPermission); !strings.Contains(got, "permission") {
		t.Errorf("other = %q", got)
	}
}

func TestRecoveryFailureCodeRecognizesGatewayCertificate(t *testing.T) {
	if got := RecoveryFailureCode(errors.New("网关证书指纹不匹配")); got != "gateway_certificate" {
		t.Fatalf("certificate failure code = %q", got)
	}
}

func TestRecoveryFailureCodeAuthenticationRejectionNeedsUserAction(t *testing.T) {
	if got := RecoveryFailureCode(errors.New("网关拒绝认证，错误码 1，请检查密码或验证码")); got != "action_required" {
		t.Fatalf("authentication rejection code = %q", got)
	}
}

func TestRecoveryFailureCodeOnlyExtractsBoundedWorkerAuthenticationCode(t *testing.T) {
	for _, code := range []string{"1", "99999999"} {
		message := "网关拒绝认证，错误码 " + code + "；请检查密码或验证码后重新连接"
		if got := RecoveryFailureCode(errors.New(message)); got != "gateway_auth_rejected_"+code {
			t.Fatalf("authentication rejection code = %q", got)
		}
	}
	for _, message := range []string{
		"网关拒绝认证，错误码 123456789；请检查密码或验证码后重新连接",
		"网关拒绝认证，错误码 private；请检查密码或验证码后重新连接",
		"网关拒绝认证，错误码 1；请检查密码或验证码后重新连接\nprivate",
	} {
		if got := RecoveryFailureCode(errors.New(message)); got != "action_required" {
			t.Fatalf("unrecognized rejection code = %q", got)
		}
	}
}

func TestConnectToClosedPortFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := NewZJUConnector(ZJUOptions{DataDir: t.TempDir()})(ctx,
		model.AccessPoint{
			ID: "test", Name: "test", Server: "127.0.0.1", Port: 1,
			Username: "alice", LoginDomain: "Radius",
		},
		Credentials{Login: "pw-for-test"},
	)
	if err == nil {
		t.Fatal("login to a closed port succeeded")
	}
}

func TestPickExternalAuthInfo(t *testing.T) {
	infos := []auth.AuthInfo{
		{LoginDomain: "Radius", AuthType: "auth/psw", AuthName: "上网账号"},
		{LoginDomain: "wecom", AuthType: "auth/httpsOauth2", AuthName: "企业微信认证", LoginURL: "https://idp.example/qr"},
		{LoginDomain: "ding", AuthType: "auth/httpsOauth2", AuthName: "钉钉", LoginURL: "https://idp.example/ding"},
	}
	got, ok := pickExternalAuthInfo(infos, "Radius")
	if !ok {
		t.Fatal("no external method")
	}
	if got.AuthName != "企业微信认证" {
		t.Errorf("picked %q", got.AuthName)
	}
}

func TestLoginMethodFromCallback(t *testing.T) {
	info := auth.AuthInfo{LoginDomain: "wecom", AuthType: "auth/httpsOauth2"}
	callback := "https://vpn.example.edu.cn/passport/v1/auth/httpsOauth2?code=abc&state=x"
	method, err := loginMethodFromCallback(info, callback, "vpn.example.edu.cn")
	if err != nil {
		t.Fatal(err)
	}
	oauth, ok := method.(auth.HTTPSOauth2Login)
	if !ok {
		t.Fatalf("method = %T", method)
	}
	if oauth.Callback != callback || oauth.LoginDomain() != "wecom" {
		t.Errorf("method = %+v", oauth)
	}

	if _, err := loginMethodFromCallback(info, callback, "other.example"); err == nil {
		t.Error("callback for another host was accepted")
	}
	if _, err := loginMethodFromCallback(info, "https://vpn.example.edu.cn/passport/v1/auth/httpsOauth2", "vpn.example.edu.cn"); err == nil {
		t.Error("callback without a code was accepted")
	}

	casInfo := auth.AuthInfo{LoginDomain: "wecom", AuthType: "auth/cas"}
	cas, err := loginMethodFromCallback(casInfo, "https://vpn.example.edu.cn/passport/v1/auth/cas?ticket=ST-1", "vpn.example.edu.cn")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := cas.(auth.CASLogin); !ok || got.Ticket != "ST-1" {
		t.Errorf("cas = %#v", cas)
	}
}

func TestDescribeAuthInfo(t *testing.T) {
	got := describeAuthInfo([]auth.AuthInfo{{AuthType: "auth/psw", AuthName: "上网账号", LoginDomain: "Radius"}})
	if !strings.Contains(got, "auth/psw") || !strings.Contains(got, "Radius") {
		t.Errorf("describe = %q", got)
	}
}

func TestExternalLoginToClosedPortFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	called := false
	_, err := zjuLoginMethod(ctx, model.AccessPoint{
		ID: "test", Name: "test", Server: "127.0.0.1", Port: 1,
		AuthMode: string(model.AuthModeWeCom),
	}, Credentials{ExternalLogin: func(context.Context, string) (string, error) {
		called = true
		return "", nil
	}}, false)
	if err == nil {
		t.Fatal("external login to a closed port succeeded")
	}
	if called {
		t.Error("the login window was opened without an auth URL")
	}
}

func TestQyWechatLoginURL(t *testing.T) {
	info := auth.AuthInfo{
		LoginDomain: "wechat",
		AuthType:    "auth/qywechat",
		AuthName:    "企业微信认证",
		QyWechatQrcodeConf: auth.QyWechatQrcodeConf{
			AppID:       "ww-app",
			AgentID:     "1000030",
			RedirectURI: "https://vpn.example.edu.cn:44892/passport/v1/auth/qywechat?sfDomain=wechat",
			RequireURL:  "https://qyapi.weixin.qq.com/wwopen/sso/qrConnect",
			State:       "state-1",
		},
	}
	u, err := authLoginURL(info, model.AccessPoint{Server: "vpn.example.edu.cn", Port: 44892})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"open.work.weixin.qq.com", "appid=ww-app", "agentid=1000030", "state=state-1", "redirect_uri="} {
		if !strings.Contains(u, want) {
			t.Errorf("URL %q lacks %q", u, want)
		}
	}

	picked, ok := pickExternalAuthInfo([]auth.AuthInfo{
		{LoginDomain: "local", AuthType: "auth/psw", AuthName: "本地密码认证"},
		info,
	}, "Radius")
	if !ok || picked.AuthType != "auth/qywechat" {
		t.Errorf("picked = %+v, %v", picked, ok)
	}

	callback := "https://vpn.example.edu.cn:44892/passport/v1/auth/qywechat?sfDomain=wechat&code=abc&state=state-1"
	method, err := loginMethodFromCallback(info, callback, "vpn.example.edu.cn")
	if err != nil {
		t.Fatal(err)
	}
	qy, ok := method.(auth.QyWechatLogin)
	if !ok {
		t.Fatalf("method = %T", method)
	}
	if qy.Callback != callback || qy.LoginDomain() != "wechat" {
		t.Errorf("method = %+v", qy)
	}
}

func TestPickPasswordAuthInfo(t *testing.T) {
	infos := []auth.AuthInfo{
		{LoginDomain: "local", AuthType: "auth/psw", AuthName: "Local"},
		{LoginDomain: "Radius", AuthType: "auth/psw", AuthName: "上网账号"},
		{LoginDomain: "wechat", AuthType: "auth/qywechat", AuthName: "企业微信"},
	}
	info, ok := pickPasswordAuthInfo(infos, "Radius")
	if !ok || info.LoginDomain != "Radius" {
		t.Errorf("picked %+v, %v", info, ok)
	}
	info, ok = pickPasswordAuthInfo(infos, "")
	if !ok || info.LoginDomain != "local" {
		t.Errorf("default picked %+v, %v", info, ok)
	}
	if _, ok := pickPasswordAuthInfo(infos[2:], "Radius"); ok {
		t.Error("picked psw from external-only list")
	}
}

func TestAuthMethodLabel(t *testing.T) {
	if got := (AuthMethod{Name: "企业微信认证", Domain: "wechat", Type: "auth/qywechat"}).Label(); got != "企业微信认证（wechat）" {
		t.Errorf("label = %q", got)
	}
	if got := (AuthMethod{Type: "auth/psw"}).Label(); got != "auth/psw" {
		t.Errorf("label = %q", got)
	}
}

func TestSavedSessionIDs(t *testing.T) {
	data := []byte(`{"device_id":"abc123","cookies":[{"name":"lang","value":"zh"},{"name":"sid","value":"SID-9"}]}`)
	sid, dev := savedSessionIDs(data)
	if sid != "SID-9" || dev != "abc123" {
		t.Fatalf("sid=%q dev=%q", sid, dev)
	}
	if sid, dev := savedSessionIDs(nil); sid != "" || dev != "" {
		t.Fatal("空数据应返回空值")
	}
	if sid, dev := savedSessionIDs([]byte("not json")); sid != "" || dev != "" {
		t.Fatal("坏数据应返回空值")
	}
	// 没有 sid 的会话不能当作可复用
	sid, _ = savedSessionIDs([]byte(`{"device_id":"d","cookies":[{"name":"lang","value":"zh"}]}`))
	if sid != "" {
		t.Fatalf("无 sid 时不应返回 %q", sid)
	}
}

func TestReadResourceDump(t *testing.T) {
	dir := t.TempDir()
	if _, err := readResourceDump(dir, "p1"); err == nil {
		t.Fatal("文件不存在时应报错")
	}
	if err := os.MkdirAll(filepath.Join(dir, "atrust"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := []byte(`{"data":{"appList":{}}}`)
	if err := os.WriteFile(filepath.Join(dir, "atrust", "p1.resource.json"), want, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readResourceDump(dir, "p1")
	if err != nil || string(got) != string(want) {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

// 单点登录：浏览器只交授权码，登录仍由客户端自己完成；没有浏览器时报错。
func TestSSOLoginMethod(t *testing.T) {
	point := model.AccessPoint{ID: "sso", Server: "127.0.0.1", Port: 1, AuthMode: string(model.AuthModeSSO)}
	creds := Credentials{ExternalLogin: func(context.Context, string) (string, error) {
		return "", errors.New("浏览器不会真的打开")
	}}
	if _, err := zjuLoginMethod(context.Background(), point, creds, false); err == nil {
		t.Fatal("浏览器取不到票时应当报错")
	}
	if _, err := zjuLoginMethod(context.Background(), point, Credentials{}, false); err == nil {
		t.Fatal("没有浏览器时应当报错")
	}
}

// 门户快捷登录页把票放在 data 参数里，必须能解析出来。
func TestTicketFromShortcut(t *testing.T) {
	raw := "https://zeroportal.cnyeig.net:8888/portal/shortcut.html?source=auth_cas&username=u" +
		"&data=%7B%22ticket%22%3A%22t1_t2%22%2C%22env%22%3A%7B%22need%22%3Atrue%7D%7D"
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := ticketFromShortcut(u); got != "t1_t2" {
		t.Fatalf("ticket = %q", got)
	}
	if got := ticketFromShortcut(&url.URL{}); got != "" {
		t.Fatalf("空地址应当返回空，得到 %q", got)
	}
	method, err := loginMethodFromCallback(auth.AuthInfo{AuthType: "auth/cas", LoginDomain: "cas09519"}, raw, "zeroportal.cnyeig.net")
	if err != nil {
		t.Fatalf("登录方式解析失败：%v", err)
	}
	cas, ok := method.(auth.CASLogin)
	if !ok || cas.Ticket != "t1_t2" {
		t.Fatalf("method = %#v", method)
	}
}

// 接入点的登录域允许为空，model 会预填 ZJU-Connect 的历史默认 "Radius"；但很多
// aTrust 服务器只公告 local，于是密码登录直接报
// "auth type/login domain combination not found"。密码模式也按公告的域纠正。
func TestPasswordDomainFollowsAdvertisedDomains(t *testing.T) {
	onlyLocal := []auth.AuthInfo{{LoginDomain: "local", AuthType: "auth/psw"}}
	if got := passwordDomain(onlyLocal, "Radius"); got != "local" {
		t.Fatalf("configured Radius but server advertises local: got %q", got)
	}
	both := []auth.AuthInfo{
		{LoginDomain: "local", AuthType: "auth/psw"},
		{LoginDomain: "Radius", AuthType: "auth/psw"},
	}
	if got := passwordDomain(both, "Radius"); got != "Radius" {
		t.Fatalf("explicitly configured domain must win: got %q", got)
	}
	// 公告里没有任何密码域（例如只开扫码）：保留配置值，交给服务端报错。
	externalOnly := []auth.AuthInfo{{LoginDomain: "wechat", AuthType: "auth/qywechat"}}
	if got := passwordDomain(externalOnly, "Radius"); got != "Radius" {
		t.Fatalf("no password domain advertised: got %q", got)
	}
}
