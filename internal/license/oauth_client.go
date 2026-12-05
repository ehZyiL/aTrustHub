package license

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// 单次 HTTPS 请求的预算。客户端与 cf-auth 常常跨区（Worker 在 WNAM/DFW，
	// 客户端在国内），一次 TLS 握手 + D1 查询超过 5 秒并不罕见；5 秒会把正常的
	// 慢请求变成 context deadline exceeded，表现为「授权服务器不可达」。
	oauthHTTPBudget = 15 * time.Second
	// 一个流程里要连续多次往返时用这个预算：设备登记是「查设备 + 挑战 + 登记」，
	// 许可签发是「挑战 + 签发」，共用一个 5 秒预算时第二次请求很容易撞超时。
	oauthFlowBudget = 40 * time.Second
	oauthBodyLimit  = 64 << 10
)

// requestTimeoutError 把「超时」说清楚：只有 context deadline exceeded 时，日志里
// 看不出是哪个请求、崩在哪一步。
func requestTimeoutError(ctx context.Context, method, path string) error {
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("请求 %s %s 超时（本机到授权服务器的链路较慢）: %w", method, path, err)
	}
	return err
}

var (
	ErrOAuthExchange         = errors.New("desktop authorization exchange failed")
	ErrOAuthRefresh          = errors.New("desktop credentials require a new login")
	ErrOAuthNotSent          = errors.New("desktop authorization request could not connect")
	errOAuthUnavailable      = errors.New("desktop authorization server unavailable")
	ErrOAuthRefreshUncertain = errors.New("desktop credential rotation could not be confirmed")
)

type OAuthClient struct {
	issuer    string
	clientID  string
	serviceID string
	audience  string
	http      *http.Client
}

type OAuthCredentials struct {
	Subject      string
	AccessToken  string
	RefreshToken string
}

type oauthTokenResponse struct {
	TokenType    string `json:"token_type"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
}

func (response oauthTokenResponse) valid() bool {
	return strings.EqualFold(response.TokenType, "Bearer") && response.AccessToken != "" &&
		response.RefreshToken != "" && response.IDToken != "" && response.IDToken != response.AccessToken
}

// DefaultDesktopService / DefaultDesktopAudience 是未声明产品时的约定（Connect Hub）。
const (
	DefaultDesktopService  = "connect-hub-desktop"
	DefaultDesktopAudience = "connect-hub-runtime"
)

// SetAudience 记录产品声明的许可受众，只用于生成可读的拒绝原因：
// 真正的校验在 hublicense.Trust 的策略里完成。
func (client *OAuthClient) SetAudience(audience string) {
	if value := strings.TrimSpace(audience); value != "" {
		client.audience = value
	}
}

func (client *OAuthClient) serviceIDOrDefault() string {
	if client.serviceID != "" {
		return client.serviceID
	}
	return DefaultDesktopService
}

func (client *OAuthClient) audienceOrDefault() string {
	if client.audience != "" {
		return client.audience
	}
	return DefaultDesktopAudience
}

func NewOAuthClient(issuer, clientID string, dial func(context.Context, string, string) (net.Conn, error)) (*OAuthClient, error) {
	client, err := NewOAuthClientForProduct(issuer, clientID, "", dial)
	return client, err
}

// NewOAuthClientForProduct 指定产品（service_id）。客户端要把这个值写进证明
// 载荷，服务端按它校验挑战；多产品部署下它与 clientID 一起决定「是哪个软件」。
func NewOAuthClientForProduct(issuer, clientID, serviceID string, dial func(context.Context, string, string) (net.Conn, error)) (*OAuthClient, error) {
	if _, err := oauthIssuer(issuer, clientID); err != nil {
		return nil, err
	}
	if dial == nil {
		return nil, errors.New("desktop authorization requires an independent dialer")
	}
	service := strings.TrimSpace(serviceID)
	if service == "" {
		service = DefaultDesktopService
	}
	return &OAuthClient{
		issuer:    issuer,
		clientID:  clientID,
		serviceID: service,
		http: &http.Client{
			Transport: &http.Transport{
				DialContext:            dial,
				MaxResponseHeaderBytes: 16 << 10,
				// 以前完全关掉复用：跨区一次 TLS 握手 0.5-1 秒，而设备登记与许可
				// 签发各要两次往返，一半时间花在握手上。改成「短空闲超时」：
				// 同一流程内（挑战→签发、查询→登记）复用连接，空闲 20 秒就丢弃，
				// 避免隧道切换网络后拿到已经断掉的连接再等一次超时。
				IdleConnTimeout:     20 * time.Second,
				MaxIdleConnsPerHost: 2,
				MaxIdleConns:        4,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (client *OAuthClient) Login(ctx context.Context, openBrowser func(context.Context, string) error) (OAuthCredentials, error) {
	transaction, err := AuthorizeCode(ctx, client.issuer, client.clientID, openBrowser)
	if err != nil {
		return OAuthCredentials{}, err
	}
	return client.exchange(ctx, transaction)
}

func (client *OAuthClient) exchange(ctx context.Context, transaction AuthorizationCode) (OAuthCredentials, error) {
	// 登录是用户手动触发的一次性动作，慢链路上不该 10 秒就判失败：
	// 失败一次就要重走浏览器流程。
	ctx, cancel := context.WithTimeout(ctx, oauthFlowBudget)
	defer cancel()
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {client.clientID},
		"code":          {transaction.Code},
		"redirect_uri":  {transaction.RedirectURI},
		"code_verifier": {transaction.PKCEVerifier},
	}
	var tokens oauthTokenResponse
	if err := client.readJSON(ctx, http.MethodPost, "/oauth2/token", form, &tokens); err != nil {
		return OAuthCredentials{}, err
	}
	if !tokens.valid() {
		return OAuthCredentials{}, ErrOAuthExchange
	}
	subject, err := client.verifyIDToken(ctx, tokens.IDToken, transaction.Nonce)
	if err != nil {
		return OAuthCredentials{}, err
	}
	return OAuthCredentials{
		Subject: subject, AccessToken: tokens.AccessToken, RefreshToken: tokens.RefreshToken,
	}, nil
}

func (client *OAuthClient) refresh(ctx context.Context, previous OAuthCredentials) (OAuthCredentials, error) {
	if previous.Subject == "" || previous.RefreshToken == "" {
		return OAuthCredentials{}, ErrOAuthRefresh
	}
	// 刷新超时会被判成「轮换结果未知」，代价是让用户重新登录一次，所以给足时间。
	ctx, cancel := context.WithTimeout(ctx, oauthFlowBudget)
	defer cancel()
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {client.clientID},
		"refresh_token": {previous.RefreshToken},
	}
	var tokens oauthTokenResponse
	if err := client.readJSON(ctx, http.MethodPost, "/oauth2/token", form, &tokens); err != nil {
		return OAuthCredentials{}, classifyOAuthRefreshError(err)
	}
	if !tokens.valid() ||
		tokens.RefreshToken == previous.RefreshToken {
		return OAuthCredentials{}, ErrOAuthRefresh
	}
	subject, err := client.verifySignedIdentity(ctx, tokens.IDToken, "")
	if err != nil {
		return OAuthCredentials{}, classifyOAuthRefreshError(err)
	}
	if subject != previous.Subject {
		return OAuthCredentials{}, ErrOAuthRefresh
	}
	return OAuthCredentials{Subject: subject, AccessToken: tokens.AccessToken, RefreshToken: tokens.RefreshToken}, nil
}

func classifyOAuthRefreshError(err error) error {
	if errors.Is(err, ErrOAuthNotSent) {
		return err
	}
	if errors.Is(err, errOAuthUnavailable) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return ErrOAuthRefreshUncertain
	}
	return ErrOAuthRefresh
}

func (client *OAuthClient) readJSON(ctx context.Context, method, path string, form url.Values, dest any) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, client.issuer+path, body)
	if err != nil {
		return ErrOAuthExchange
	}
	request.Header.Set("Accept", "application/json")
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	var connected atomic.Bool
	if method == http.MethodPost {
		request = request.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
		}))
	}
	response, err := client.http.Do(request)
	if err != nil {
		if method == http.MethodPost && !connected.Load() {
			if errors.Is(ctx.Err(), context.Canceled) {
				return ctx.Err()
			}
			return ErrOAuthNotSent
		}
		if timeout := requestTimeoutError(ctx, method, path); timeout != nil {
			return timeout
		}
		return errOAuthUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode >= http.StatusInternalServerError || response.StatusCode == http.StatusTooManyRequests {
		return errOAuthUnavailable
	}
	if response.StatusCode != http.StatusOK {
		return ErrOAuthExchange
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, oauthBodyLimit+1))
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errOAuthUnavailable
	}
	if len(raw) > oauthBodyLimit || json.Unmarshal(raw, dest) != nil {
		return ErrOAuthExchange
	}
	return nil
}
