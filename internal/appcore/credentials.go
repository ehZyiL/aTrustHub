package appcore

import (
	"context"
	"errors"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/store"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

// CredentialStore is implemented by Store and context-aware host RPC adapters.
// Mobile implementations must observe the supplied login context.
type CredentialStore interface {
	Password(context.Context, string) (string, error)
	TOTP(context.Context, string) (string, error)
}

type StoredCredentials struct{ Store *store.Store }

func (s StoredCredentials) Password(ctx context.Context, id string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return s.Store.Password(id)
}
func (s StoredCredentials) TOTP(ctx context.Context, id string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return s.Store.TOTP(id)
}

// AuthenticationHost contains only callbacks. The host owns browser windows,
// challenge display and answers; policy never reads standard input.
type AuthenticationHost struct {
	ExternalLogin func(context.Context, string) (string, error)
	Challenge     func(context.Context, vpn.Challenge) (string, error)
	CodeTimeout   time.Duration
}

func Credentials(ctx context.Context, point model.AccessPoint, secrets CredentialStore, host AuthenticationHost) (vpn.Credentials, error) {
	if err := ctx.Err(); err != nil {
		return vpn.Credentials{}, err
	}
	mode := model.AuthMode(point.AuthMode)
	if mode == "" {
		mode = model.AuthModePassword
	}
	switch mode {
	case model.AuthModeWeCom:
		if host.ExternalLogin == nil {
			return vpn.Credentials{}, vpn.ErrNoCredentials
		}
		return vpn.Credentials{ExternalLogin: host.ExternalLogin}, nil
	case model.AuthModeSSO:
		return vpn.Credentials{ExternalLogin: host.ExternalLogin}, nil
	}
	password, err := secrets.Password(ctx, point.ID)
	if err != nil {
		if errors.Is(err, store.ErrSecretNotFound) {
			if mode == model.AuthModeAuto {
				return vpn.Credentials{ExternalLogin: host.ExternalLogin}, nil
			}
			return vpn.Credentials{}, vpn.ErrNoCredentials
		}
		return vpn.Credentials{}, err
	}
	var totp string
	if point.Protocol != model.ProtocolEasyConnect {
		totp, err = secrets.TOTP(ctx, point.ID)
		if err != nil && !errors.Is(err, store.ErrSecretNotFound) {
			return vpn.Credentials{}, err
		}
	}
	challenge := func(ctx context.Context, ch vpn.Challenge) (string, error) {
		if host.Challenge == nil {
			return "", vpn.ErrNoCredentials
		}
		return host.Challenge(ctx, ch)
	}
	creds := vpn.Credentials{Login: password, TOTP: totp, ExternalLogin: host.ExternalLogin, Challenge: challenge}
	creds.PromptCode = func(ctx context.Context, req vpn.CodeRequest) (string, error) {
		budget := host.CodeTimeout
		if budget <= 0 {
			budget = 3 * time.Minute
		}
		ctx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		return challenge(ctx, CodeChallenge(req))
	}
	return creds, nil
}

func CodeChallenge(req vpn.CodeRequest) vpn.Challenge {
	kind := "totp"
	switch req.Kind {
	case vpn.CodeSMS, vpn.CodeCustomSMS:
		kind = "sms"
	case vpn.CodeRADIUS:
		kind = "radius"
	}
	return vpn.Challenge{Kind: kind, Tip: req.Tip}
}
