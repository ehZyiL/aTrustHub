package license

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	oauthHTTPBudget = 5 * time.Second
	oauthBodyLimit  = 64 << 10
)

var (
	ErrOAuthExchange         = errors.New("desktop authorization exchange failed")
	ErrOAuthRefresh          = errors.New("desktop credentials require a new login")
	errOAuthUnavailable      = errors.New("desktop authorization server unavailable")
	ErrOAuthRefreshUncertain = errors.New("desktop credential rotation could not be confirmed")
)

type OAuthClient struct {
	issuer   string
	clientID string
	http     *http.Client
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

func NewOAuthClient(issuer, clientID string, dial func(context.Context, string, string) (net.Conn, error)) (*OAuthClient, error) {
	if _, err := oauthIssuer(issuer, clientID); err != nil {
		return nil, err
	}
	if dial == nil {
		return nil, errors.New("desktop authorization requires an independent dialer")
	}
	return &OAuthClient{
		issuer:   issuer,
		clientID: clientID,
		http: &http.Client{
			Transport: &http.Transport{
				DialContext:            dial,
				MaxResponseHeaderBytes: 16 << 10,
				DisableKeepAlives:      true,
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
	ctx, cancel := context.WithTimeout(ctx, oauthHTTPBudget)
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
	ctx, cancel := context.WithTimeout(ctx, oauthHTTPBudget)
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
	response, err := client.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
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
