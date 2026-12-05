package license

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"strings"
	"time"
)

// 离线宽限：把最近一次成功签发的许可连同本次运行密钥缓存到系统凭据库，供启动时
// 网络不可用的情况下复用，直到许可自身的 exp（最长 70 分钟）。
//
// 边界：
//   - 只在网络/服务暂时不可用时启用；明确的 4xx 拒绝（限流除外）会
//     清掉缓存并锁定，撤销不会因为离线缓存被绕过。
//   - 缓存里的许可必须能通过内置公钥验签、未过期、设备指纹与当前设备一致、
//     运行密钥与 cnf.jkt 一致，才会被采用。
//   - 采用后沿用缓存的 run_id 与运行密钥，续期成功即覆盖缓存。

const leaseCacheKeySuffix = "/lease"

type cachedLease struct {
	License           string `json:"license"`
	RunID             string `json:"runId"`
	RunKey            string `json:"runKey"`
	DeviceJKT         string `json:"deviceJkt"`
	Expires           int64  `json:"expires"`
	BindingGeneration int64  `json:"bindingGeneration"`
}

func (identity *DesktopIdentity) leaseCacheKey() string {
	return identity.prefix + leaseCacheKeySuffix
}

func (identity *DesktopIdentity) saveLease(cached cachedLease) {
	if identity.backend == nil {
		return
	}
	encoded, err := json.Marshal(cached)
	if err != nil || len(encoded) > oauthBodyLimit {
		return
	}
	// 缓存失败不影响授权：最坏情况是这次重启没有离线宽限。
	_ = identity.backend.Set(identity.leaseCacheKey(), string(encoded))
}

func (identity *DesktopIdentity) loadLease() (cachedLease, bool) {
	if identity.backend == nil {
		return cachedLease{}, false
	}
	encoded, err := identity.backend.Get(identity.leaseCacheKey())
	if err != nil || len(encoded) > oauthBodyLimit {
		return cachedLease{}, false
	}
	var cached cachedLease
	if json.Unmarshal([]byte(encoded), &cached) != nil {
		return cachedLease{}, false
	}
	return cached, true
}

// lastRunCacheKey 单独存「本机上一次成功运行的 run_id」：它必须在清掉许可缓存
// 之后仍然存在，否则用户主动退出后重新登录时无法认出「占用者就是自己上次那次」。
func (identity *DesktopIdentity) lastRunCacheKey() string {
	return identity.prefix + "/last-run"
}

func (identity *DesktopIdentity) saveLastRunID(runID string) {
	if identity.backend == nil || runID == "" {
		return
	}
	_ = identity.backend.Set(identity.lastRunCacheKey(), runID)
}

func (identity *DesktopIdentity) lastRunID() string {
	if identity.backend == nil {
		return ""
	}
	value, err := identity.backend.Get(identity.lastRunCacheKey())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

func (identity *DesktopIdentity) clearLease() {
	if identity.backend == nil {
		return
	}
	_ = identity.backend.Delete(identity.leaseCacheKey())
}

// adoptCachedLease 在拿不到服务端答复时，用缓存里的许可把当前运行恢复成 active。
// 调用方必须已确认 err 不是明确的拒绝（不是 *DesktopAPIError）。
func (run *DesktopRun) adoptCachedLease(now time.Time) error {
	cached, ok := run.identity.loadLease()
	if !ok || cached.License == "" || cached.RunID == "" || cached.RunKey == "" || cached.Expires <= 0 {
		return ErrDesktopLicense
	}
	if cached.Expires <= now.Unix() {
		run.identity.clearLease()
		return ErrDesktopLicense
	}
	block, _ := pem.Decode([]byte(cached.RunKey))
	if block == nil || block.Type != "PRIVATE KEY" {
		run.identity.clearLease()
		return ErrDesktopLicense
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		run.identity.clearLease()
		return ErrDesktopLicense
	}
	runKey, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || runKey.Curve.Params().Name != "P-256" {
		run.identity.clearLease()
		return ErrDesktopLicense
	}
	lease := run.request
	lease.RunID, lease.RunKey = cached.RunID, runKey
	claims, err := run.identity.client.VerifyDesktopLease(cached.License, run.trust, run.subject, lease, now)
	if err != nil {
		run.identity.clearLease()
		return ErrDesktopLicense
	}
	if claims.DeviceJKT != cached.DeviceJKT || claims.Expires <= now.Unix() || !claimsAllows(claims, "desktop.use") {
		run.identity.clearLease()
		return ErrDesktopLicense
	}
	// 沿用缓存的运行身份：续期时服务端看到的是同一个 run_id，不会被当成新实例。
	run.request.RunID, run.request.RunKey = cached.RunID, runKey
	run.operation = ""
	run.claims = claims
	run.token = cached.License
	run.phase = DesktopRunActive
	run.deadline = now.Add(time.Unix(claims.Expires, 0).Sub(now))
	// 网络恢复后立刻尝试续期，成功即覆盖缓存。
	run.nextAttempt = now.Add(desktopRenewalRetry)
	return nil
}

func claimsAllows(claims DesktopLeaseClaims, feature string) bool {
	for _, value := range claims.Features {
		if value == feature {
			return true
		}
	}
	return false
}

// Local validation errors and definitive denials cannot fall back to cache.
//
// 只把「服务暂时不可用」当成可以沿用缓存许可：5xx 里只放行 502/503/504。
// 服务端自己的 500 是 bug，静默把旧许可续到 exp（最长 70 分钟）只会把故障
// 藏起来；这类错误应该直接暴露给用户和日志。
func restoreableTransportError(err error) bool {
	var response *DesktopAPIError
	if errors.As(err, &response) {
		switch response.Status {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		}
		return false
	}
	return errors.Is(err, errDesktopTransport) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, ErrOAuthNotSent)
}

func definitiveDesktopDenial(err error) bool {
	var response *DesktopAPIError
	return errors.Is(err, ErrOAuthRefresh) || errors.Is(err, ErrOAuthIdentity) ||
		errors.As(err, &response) && response.Status >= 400 && response.Status < 500 && response.Status != http.StatusTooManyRequests
}

// RestoreDesktopRun revalidates a previously issued lease after device lookup
// fails at startup. DeviceID comes from the signed lease and the device key must
// still match the identity stored for the current account.
func RestoreDesktopRun(identity *DesktopIdentity, config DesktopBuildConfig, failure error) (*DesktopRun, error) {
	if !restoreableTransportError(failure) {
		if definitiveDesktopDenial(failure) {
			identity.clearLease()
		}
		return nil, failure
	}
	cached, ok := identity.loadLease()
	if !ok || config.Trust == nil {
		return nil, failure
	}
	claims, err := config.Trust.Verify(cached.License, time.Now())
	if err != nil {
		identity.clearLease()
		return nil, failure
	}
	key, err := identity.DeviceKey(identity.Current().Subject)
	if err != nil {
		return nil, failure
	}
	run, err := NewDesktopRun(identity, config.Trust, DesktopDevice{ID: claims.DeviceID, State: "approved",
		DeviceJKT: claims.DeviceJKT, BindingGeneration: cached.BindingGeneration}, key, config.Build)
	if err != nil {
		return nil, failure
	}
	if err = run.adoptCachedLease(run.now()); err != nil {
		run.cancel()
		return nil, failure
	}
	return run, nil
}

// persistLeaseCache 把当前许可与运行密钥写入缓存，供下次启动在离线时复用。
// 快照在锁内取，凭据库写入放到锁外：Linux 的 Secret Service 被锁住时会弹窗，
// 不能让这次写入卡住 View/SignComponent。
func (run *DesktopRun) persistLeaseCache() {
	run.mu.Lock()
	snapshot, ok := run.leaseSnapshotLocked()
	run.mu.Unlock()
	if ok {
		run.identity.saveLease(snapshot)
	}
}

// leaseSnapshotLocked 组装缓存快照；调用方必须持有 run.mu。
func (run *DesktopRun) leaseSnapshotLocked() (cachedLease, bool) {
	if run.token == "" || run.request.RunID == "" || run.request.RunKey == nil || run.claims.Expires <= 0 {
		return cachedLease{}, false
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(run.request.RunKey)
	if err != nil {
		return cachedLease{}, false
	}
	return cachedLease{
		License:           run.token,
		RunID:             run.request.RunID,
		RunKey:            string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded})),
		DeviceJKT:         run.claims.DeviceJKT,
		Expires:           run.claims.Expires,
		BindingGeneration: run.request.BindingGeneration,
	}, true
}
