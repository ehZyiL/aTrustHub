package license

import (
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/mythologyli/zju-connect/hublicense"
)

var ErrDesktopBuildConfig = errors.New("invalid desktop license build configuration")

type DesktopBuildConfig struct {
	Issuer   string
	ClientID string
	Build    int64
	Trust    *hublicense.Trust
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
	}
	if json.Unmarshal(raw, &config) != nil || config.Build < 1 || config.Build > (1<<53)-1 {
		return zero, ErrDesktopBuildConfig
	}
	if _, err := oauthIssuer(config.Issuer, config.ClientID); err != nil {
		return zero, ErrDesktopBuildConfig
	}
	trust, err := hublicense.ParseEmbeddedTrust(base64.RawURLEncoding.EncodeToString(raw))
	if err != nil {
		return zero, ErrDesktopBuildConfig
	}
	return DesktopBuildConfig{Issuer: config.Issuer, ClientID: config.ClientID, Build: config.Build, Trust: trust}, nil
}
