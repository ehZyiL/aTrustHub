package vpn

import (
	"context"
	"errors"
	"net"

	"github.com/ehzyil/connect-hub/internal/vpn/contract"
)

// RecoveryFailureCode is deliberately conservative. Unknown protocol/auth
// errors require user action; no retry policy depends on localized log text.
func RecoveryFailureCode(err error) string {
	switch {
	case err != nil && IsGatewayCertificateError(err.Error()):
		return "gateway_certificate"
	case errors.Is(err, contract.ErrSessionKeyInvalidated):
		return "storage_key_invalidated"
	case errors.Is(err, contract.ErrSessionLocked):
		return "storage_locked"
	case errors.Is(err, contract.ErrSessionCorrupt):
		return "storage_corrupt"
	case errors.Is(err, contract.ErrSessionUnavailable):
		return "storage_unavailable"
	case errors.Is(err, contract.ErrSessionScope):
		return "scope_mismatch"
	case errors.Is(err, contract.ErrSessionNotPersisted):
		return "not_persisted"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	var operation *net.OpError
	var dns *net.DNSError
	if errors.As(err, &operation) || errors.As(err, &dns) {
		return "network_transient"
	}
	return "action_required"
}
