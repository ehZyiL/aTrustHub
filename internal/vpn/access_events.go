package vpn

import (
	"context"
	"net/netip"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

func (m *Manager) BeginAccess(ctx context.Context, kind, entry, network, address string) (context.Context, *accesslog.Operation, bool) {
	return accesslog.Begin(ctx, m.accessObserver, kind, entry, network, address)
}

func accessDecision(op *accesslog.Operation, decision routing.Decision) {
	op.Event.Managed = op.Event.Managed || len(decision.Owners) > 0 || decision.GatewayID != "" || decision.RuleID != ""
	op.Event.RuleID = decision.RuleID
	if len(decision.Candidates) > 0 {
		op.Event.PlannedPointIDs = nil
		for _, c := range decision.Candidates {
			op.Event.PlannedPointIDs = append(op.Event.PlannedPointIDs, c.ID)
		}
	} else if len(decision.Owners) > 0 {
		op.Event.PlannedPointIDs = append([]string{}, decision.Owners...)
	}
}

// RecordAccessRejection covers host limits before the route dial is entered.
func (m *Manager) RecordAccessRejection(ctx context.Context, network, address string, err error) {
	kind := "connect"
	if network == "udp4" {
		kind = "udp_ready"
	}
	_, op, owner := m.BeginAccess(ctx, kind, "tun", network, address)
	accessDecision(op, m.PreviewRoute(routing.Request{Network: network, Address: address}))
	if target, err := netip.ParseAddrPort(address); err == nil && netip.MustParsePrefix(workeripc.CaptureAliasBlock).Contains(target.Addr()) {
		op.Event.Managed = true
	}
	if owner {
		op.Finish(err)
	}
}
