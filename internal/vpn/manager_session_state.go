package vpn

import (
	"context"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
)

func nativeSessionPoint(point model.AccessPoint) bool {
	return point.Protocol == "" || point.Protocol == model.ProtocolATrust || point.Protocol == model.ProtocolEasyConnect
}

// Capture the storage epoch before rechecking the Manager generation. A logout
// or point edit between the check and the eventual write invalidates the lease.
// Waiting on the host store never holds Manager.mu.
func (m *Manager) sessionLease(ctx context.Context, id string) (*sessionStateLease, Session, string, error) {
	m.mu.RLock()
	ep := m.points[id]
	states := m.sessionStates
	var key SessionKey
	var generation int
	if ep != nil {
		key = SessionKeyFor(ep.cfg)
		generation = ep.gen
	}
	m.mu.RUnlock()
	if ep == nil {
		return nil, nil, "", contract.ErrSessionScope
	}
	lease, err := states.lease(ctx, key)
	if err != nil {
		return nil, nil, "", err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	current := m.points[id]
	if current != ep || current.gen != generation || SessionKeyFor(current.cfg) != key || m.sessionStates != states {
		return nil, nil, "", contract.ErrSessionStale
	}
	return lease, current.sess, current.cfg.Name, nil
}
