package license

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"time"
)

const idTokenLimit = 32 << 10

var ErrOAuthIdentity = errors.New("invalid desktop identity token")

type identityJWK struct {
	KeyID     string `json:"kid"`
	KeyType   string `json:"kty"`
	Use       string `json:"use"`
	Algorithm string `json:"alg"`
	Modulus   string `json:"n"`
	Exponent  string `json:"e"`
}

func (client *OAuthClient) verifyIDToken(ctx context.Context, token, nonce string) (string, error) {
	if nonce == "" {
		return "", ErrOAuthIdentity
	}
	return client.verifySignedIdentity(ctx, token, nonce)
}

func (client *OAuthClient) verifySignedIdentity(ctx context.Context, token, nonce string) (string, error) {
	if len(token) > idTokenLimit {
		return "", ErrOAuthIdentity
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", ErrOAuthIdentity
	}
	var header struct {
		Algorithm   string          `json:"alg"`
		Type        string          `json:"typ"`
		KeyID       string          `json:"kid"`
		Critical    json.RawMessage `json:"crit"`
		JWKURL      json.RawMessage `json:"jku"`
		X509URL     json.RawMessage `json:"x5u"`
		EmbeddedJWK json.RawMessage `json:"jwk"`
	}
	decoder := base64.RawURLEncoding.Strict()
	rawHeader, err := decoder.DecodeString(parts[0])
	if err != nil || json.Unmarshal(rawHeader, &header) != nil || header.Algorithm != "RS256" ||
		header.Type != "JWT" || header.KeyID == "" || len(header.KeyID) > 128 ||
		header.Critical != nil || header.JWKURL != nil || header.X509URL != nil || header.EmbeddedJWK != nil {
		return "", ErrOAuthIdentity
	}
	var jwks struct {
		Keys []identityJWK `json:"keys"`
	}
	if err := client.readJSON(ctx, http.MethodGet, "/.well-known/jwks.json", nil, &jwks); err != nil {
		return "", err
	}
	var publicKey *rsa.PublicKey
	for _, key := range jwks.Keys {
		if key.KeyID != header.KeyID {
			continue
		}
		if publicKey != nil || key.KeyType != "RSA" || key.Use != "sig" || key.Algorithm != "RS256" {
			return "", ErrOAuthIdentity
		}
		modulus, modulusErr := decoder.DecodeString(key.Modulus)
		exponent, exponentErr := decoder.DecodeString(key.Exponent)
		if modulusErr != nil || exponentErr != nil || len(modulus) < 256 || len(modulus) > 1024 ||
			modulus[0] == 0 || len(exponent) == 0 || len(exponent) > 4 || exponent[0] == 0 {
			return "", ErrOAuthIdentity
		}
		publicExponent := new(big.Int).SetBytes(exponent).Int64()
		publicKey = &rsa.PublicKey{N: new(big.Int).SetBytes(modulus), E: int(publicExponent)}
		if publicExponent < 3 || publicExponent > (1<<31)-1 || publicExponent%2 == 0 || publicKey.N.BitLen() < 2048 {
			return "", ErrOAuthIdentity
		}
	}
	if publicKey == nil {
		return "", ErrOAuthIdentity
	}
	signature, err := decoder.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err != nil || rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature) != nil {
		return "", ErrOAuthIdentity
	}
	return client.identitySubject(decoder, parts[1], nonce, time.Now().Unix())
}

func (client *OAuthClient) identitySubject(decoder *base64.Encoding, payload, nonce string, now int64) (string, error) {
	var claims struct {
		Issuer       string          `json:"iss"`
		Audience     json.RawMessage `json:"aud"`
		AuthorizedTo string          `json:"azp"`
		Subject      string          `json:"sub"`
		Nonce        string          `json:"nonce"`
		IssuedAt     int64           `json:"iat"`
		NotBefore    int64           `json:"nbf"`
		Expires      int64           `json:"exp"`
	}
	raw, err := decoder.DecodeString(payload)
	if err != nil || json.Unmarshal(raw, &claims) != nil || claims.Issuer != client.issuer ||
		claims.Subject == "" || claims.IssuedAt <= 0 || claims.IssuedAt > now+30 ||
		claims.NotBefore > now || claims.Expires <= now || claims.Expires <= claims.IssuedAt ||
		(claims.AuthorizedTo != "" && claims.AuthorizedTo != client.clientID) ||
		(nonce != "" && subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(nonce)) != 1) {
		return "", ErrOAuthIdentity
	}
	var audience string
	if err := json.Unmarshal(claims.Audience, &audience); err != nil {
		var audiences []string
		if json.Unmarshal(claims.Audience, &audiences) != nil || len(audiences) != 1 {
			return "", ErrOAuthIdentity
		}
		audience = audiences[0]
	}
	if audience != client.clientID {
		return "", ErrOAuthIdentity
	}
	return claims.Subject, nil
}
