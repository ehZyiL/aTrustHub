package license

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"time"
)

// 离线宽限：把最近一次成功签发的许可连同本次运行密钥缓存到系统凭据库，供启动时
// 网络不可用的情况下复用，直到许可自身的 exp（最长 70 分钟）。
//
// 边界：
//   - 只在“拿不到服务端答复”（网络/超时/响应损坏）时启用；任何明确的 4xx 拒绝都会
//     清掉缓存并锁定，撤销不会因为离线缓存被绕过。
//   - 缓存里的许可必须能通过内置公钥验签、未过期、设备指纹与当前设备一致、
//     运行密钥与 cnf.jkt 一致，才会被采用。
//   - 采用后沿用缓存的 run_id 与运行密钥，续期成功即覆盖缓存。

const leaseCacheKeySuffix = "/lease"

type cachedLease struct {
	License   string `json:"license"`
	RunID     string `json:"runId"`
	RunKey    string `json:"runKey"`
	DeviceJKT string `json:"deviceJkt"`
	Expires   int64  `json:"expires"`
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
	// 留出余量：只剩几十秒的许可不值得让用户以为还能用。
	if cached.Expires <= now.Add(2*time.Minute).Unix() {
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

// restoreableTransportError 判断这次失败是否属于“够不着服务端”，而不是服务端的
// 明确拒绝。只有前者才允许使用缓存许可。
func restoreableTransportError(err error) bool {
	var response *DesktopAPIError
	return !errors.As(err, &response)
}

// cacheCurrentLease 把当前许可与运行密钥写入缓存，供下次启动在离线时复用。
func (run *DesktopRun) cacheCurrentLease() {
	if run.token == "" || run.request.RunID == "" || run.request.RunKey == nil || run.claims.Expires <= 0 {
		return
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(run.request.RunKey)
	if err != nil {
		return
	}
	run.identity.saveLease(cachedLease{
		License:   run.token,
		RunID:     run.request.RunID,
		RunKey:    string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded})),
		DeviceJKT: run.claims.DeviceJKT,
		Expires:   run.claims.Expires,
	})
}
