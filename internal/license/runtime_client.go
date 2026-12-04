package license

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

const (
	desktopLicenseProtocol = 1
	issueLeaseAction       = "lease.issue"
	releaseLeaseAction     = "lease.release"
	maxDesktopLicenseBytes = 8192
)

var (
	ErrDesktopRuntime = errors.New("invalid desktop runtime request or response")
	desktopIDPattern  = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

type DesktopLeaseRequest struct {
	DeviceID          string
	BindingGeneration int64
	RunID             string
	OperationID       string
	Build             int64
	DeviceKey         *ecdsa.PrivateKey
	RunKey            *ecdsa.PrivateKey
	// Takeover 表示用户已确认「在这台机器上继续」，允许覆盖同设备上的旧会话。
	// 服务端默认拒绝新 run_id（desktop_run_occupied）。
	TakeoverRunID string
}

func validBindingGeneration(generation int64) bool { return generation > 0 && generation <= (1<<53)-1 }

type desktopLeaseInput struct {
	DeviceID        string          `json:"deviceId"`
	RunID           string          `json:"runId"`
	OperationID     string          `json:"operationId"`
	ProtocolVersion int             `json:"protocolVersion"`
	Build           int64           `json:"build"`
	RunPublicJWK    devicePublicJWK `json:"runPublicJwk"`
	Takeover        bool            `json:"takeover,omitempty"`
	TakeoverRunID   string          `json:"takeoverRunId,omitempty"`
}

func (client *OAuthClient) IssueDesktopLease(ctx context.Context, credentials OAuthCredentials, lease DesktopLeaseRequest) (string, error) {
	var response struct {
		License string `json:"license"`
	}
	if err := client.desktopLeaseOperation(ctx, credentials, lease, issueLeaseAction, http.MethodPost, "/api/desktop/leases", &response); err != nil {
		return "", err
	}
	if len(response.License) > maxDesktopLicenseBytes || strings.Count(response.License, ".") != 2 {
		return "", ErrDesktopRuntime
	}
	return response.License, nil
}

func (client *OAuthClient) ReleaseDesktopLease(ctx context.Context, credentials OAuthCredentials, lease DesktopLeaseRequest) error {
	var response struct {
		Released bool `json:"released"`
	}
	if err := client.desktopLeaseOperation(ctx, credentials, lease, releaseLeaseAction, http.MethodDelete, "/api/desktop/leases/current", &response); err != nil {
		return err
	}
	if !response.Released {
		return ErrDesktopRuntime
	}
	return nil
}

func (client *OAuthClient) desktopLeaseOperation(ctx context.Context, credentials OAuthCredentials, lease DesktopLeaseRequest, action, method, path string, response any) error {
	if credentials.Subject == "" || !desktopIDPattern.MatchString(lease.DeviceID) || !desktopIDPattern.MatchString(lease.RunID) ||
		!desktopIDPattern.MatchString(lease.OperationID) || lease.Build < 1 || lease.Build > (1<<53)-1 ||
		!validBindingGeneration(lease.BindingGeneration) {
		return ErrDesktopRuntime
	}
	_, deviceJKT, err := desktopDeviceKey(lease.DeviceKey)
	if err != nil {
		return ErrDesktopRuntime
	}
	runPublicJWK, runJKT, err := desktopDeviceKey(lease.RunKey)
	if err != nil || runJKT == deviceJKT {
		return ErrDesktopRuntime
	}
	input := desktopLeaseInput{DeviceID: lease.DeviceID, RunID: lease.RunID, OperationID: lease.OperationID,
		ProtocolVersion: desktopLicenseProtocol, Build: lease.Build, RunPublicJWK: runPublicJWK}
	if action == issueLeaseAction && lease.TakeoverRunID != "" {
		if !desktopIDPattern.MatchString(lease.TakeoverRunID) || lease.TakeoverRunID == lease.RunID {
			return ErrDesktopRuntime
		}
		input.Takeover, input.TakeoverRunID = true, lease.TakeoverRunID
	}
	// 挑战 + 签发是两次往返，共用一个预算，别用单次请求的 10 秒。
	ctx, cancel := context.WithTimeout(ctx, oauthFlowBudget)
	defer cancel()
	var challenge desktopChallenge
	_, err = client.desktopJSON(ctx, credentials.AccessToken, http.MethodPost, "/api/desktop/challenges", struct {
		desktopLeaseInput
		Action            string `json:"action"`
		BindingGeneration int64  `json:"bindingGeneration"`
	}{input, action, lease.BindingGeneration}, &challenge, http.StatusCreated)
	if err != nil {
		return err
	}
	fields := []any{lease.DeviceID, lease.RunID, lease.OperationID, desktopLicenseProtocol, lease.Build}
	if input.TakeoverRunID != "" {
		fields = append(fields, input.TakeoverRunID)
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return ErrDesktopRuntime
	}
	digest := sha256.Sum256(body)
	if !challenge.matches([]any{
		float64(1), client.issuer, credentials.Subject, client.clientID, desktopDeviceService, action,
		challenge.Nonce, deviceJKT, runJKT, hex.EncodeToString(digest[:]), lease.RunID, float64(lease.BindingGeneration),
	}) {
		return ErrDesktopRuntime
	}
	proof, err := signDesktopProof(challenge.ProofPayload, lease.DeviceKey)
	if err != nil {
		return err
	}
	runProof, err := signDesktopProof(challenge.ProofPayload, lease.RunKey)
	if err != nil {
		return err
	}
	_, err = client.desktopJSON(ctx, credentials.AccessToken, method, path, struct {
		desktopLeaseInput
		Nonce    string `json:"nonce"`
		Proof    string `json:"proof"`
		RunProof string `json:"runProof"`
	}{input, challenge.Nonce, proof, runProof}, response, http.StatusOK)
	return err
}
