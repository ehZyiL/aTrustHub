package androidcore

import (
	"context"
	"errors"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
	"github.com/mythologyli/zju-connect/underlay"
)

// NetworkPolicy is an immutable snapshot confirmed by VpnService. The host
// cancels/recreates sessions on epoch changes; it never mutates a live dialer.
type NetworkPolicy struct {
	UIDExcluded bool
	Epoch       uint64
	DNSServers  []string
}

func UnderlayFactory(policy NetworkPolicy) contract.UnderlayFactory {
	policy.DNSServers = append([]string(nil), policy.DNSServers...)
	return func(ctx context.Context, _ model.AccessPoint) (contract.Underlay, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !policy.UIDExcluded {
			return nil, errors.New("Android UID 绕过策略尚未确认")
		}
		return underlay.NewUIDExcluded(underlay.UIDExcludedOptions{
			Confirmed: policy.UIDExcluded, Epoch: policy.Epoch, DNSServers: policy.DNSServers,
		})
	}
}
