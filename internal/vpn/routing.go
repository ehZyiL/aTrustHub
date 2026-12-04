package vpn

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

func resourceVersion(s *workeripc.ResourceSnapshot) string { return routing.Version(s) }

type routedSession struct {
	candidate
	endpoint *endpoint
	gen      int
	version  string
}

func (m *Manager) routeSnapshot(boundID string) ([]routing.Gateway, map[string]routedSession, model.Settings) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	gateways := make([]routing.Gateway, 0, len(m.order))
	sessions := make(map[string]routedSession)
	for _, id := range m.order {
		ep := m.points[id]
		if ep == nil {
			continue
		}
		_, strict := ep.sess.(StrictSession)
		udp := supportsStrictUDP(ep.sess) && !ep.tunServed
		if s, ok := ep.sess.(*processSession); ok {
			f := s.flows.Load()
			strict = f != nil && f.vpnAddress != "" && f.prepare
		}
		version := ep.resourceVersion
		if version == "" {
			version = resourceVersion(ep.info.Resources)
		}
		gateways = append(gateways, routing.Gateway{ID: id, Name: ep.cfg.Name, Generation: ep.gen, Version: version, Online: !m.closed && ep.state == StateOnline && (ep.sess != nil || ep.tunServed), Excluded: !ep.cfg.InPool, Strict: strict || ep.tunServed, UDP: udp, Current: ep.info.Resources, Known: ep.knownResources})
		sessions[id] = routedSession{candidate: candidate{id: id, name: ep.cfg.Name, sess: ep.sess, apps: ep.info.Apps, served: ep.tunServed}, endpoint: ep, gen: ep.gen, version: version}
	}
	return gateways, sessions, m.settings
}

// PreviewRoute has no DNS, network, metrics or allocation side effects.
func (m *Manager) PreviewRoute(request routing.Request) routing.Decision {
	gateways, _, settings := m.routeSnapshot(request.GatewayID)
	return routing.Decide(request, gateways, settings.SharedExits, settings.RoutePolicies...)
}

func (m *Manager) currentRoute(c routedSession, boundID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ep := m.points[c.id]
	return !m.closed && ep != nil && ep == c.endpoint && ep.gen == c.gen && ep.tunServed == c.served && ep.state == StateOnline && (ep.cfg.InPool || boundID == c.id) && (ep.resourceVersion == "" || ep.resourceVersion == c.version)
}

func (m *Manager) dialResource(ctx context.Context, network, addr string) (net.Conn, error) {
	return m.dialRoute(ctx, routing.Request{Network: network, Address: addr, Entry: "统一代理"}, nil)
}

// dialBound retains a launcher's session identity. Public traffic keeps its
// original path; a known resource owned by another gateway is never borrowed.
func (m *Manager) dialBound(ctx context.Context, network, addr, id string, gen int, ep *endpoint, mapped bool, original ...string) (net.Conn, error) {
	r := routing.Request{Network: network, Address: addr, GatewayID: id, AllowUnmanaged: true, Mapped: mapped, Entry: "指定网关入口"}
	if len(original) > 0 {
		r.OriginalAddress = original[0]
	}
	return m.dialRoute(ctx, r, &routedSession{candidate: candidate{id: id}, endpoint: ep, gen: gen})
}

func (m *Manager) dialRoute(ctx context.Context, request routing.Request, required *routedSession) (result net.Conn, resultErr error) {
	ctx, run, finish, err := m.authorizedOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer finish()
	kind := "connect"
	if request.Network == "udp" || request.Network == "udp4" {
		kind = "udp_ready"
	}
	ctx, operation, owner := m.BeginAccess(ctx, kind, "proxy", request.Network, request.Address)
	if owner {
		defer func() { operation.Finish(resultErr) }()
	}
	if run != nil {
		defer func() {
			if result == nil || resultErr != nil {
				return
			}
			conn := result
			stop := context.AfterFunc(run, func() { _ = conn.Close() })
			if run.Err() != nil {
				if stop() {
					_ = conn.Close()
				}
				result, resultErr = nil, ErrWorkAuthorization
				return
			}
			result = &authorizedConn{Conn: conn, stop: stop}
		}()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	network := request.Network
	udp := network == "udp" || network == "udp4"
	if udp && ctx.Value(originalDialContextKey{}) == nil {
		return nil, ErrStrictUDPUnavailable
	}
	gateways, sessions, settings := m.routeSnapshot(request.GatewayID)
	decision := routing.Decide(request, gateways, settings.SharedExits, settings.RoutePolicies...)
	accessDecision(operation, decision)
	if required != nil {
		if request.Mapped {
			operation.Event.Managed = true
			operation.Event.PlannedPointIDs = []string{required.id}
		}
		current, ok := sessions[required.id]
		if !ok || current.gen != required.gen || current.endpoint != required.endpoint || !m.currentRoute(current, request.GatewayID) {
			return nil, net.ErrClosed
		}
	}
	if request.Mapped && request.OriginalAddress != "" {
		operation.Event.Target = accesslog.ParseTarget(network, request.OriginalAddress)
	}
	if udp && decision.Action == "direct" {
		decision.Action, decision.Reason = "blocked", "UDP 捕获没有可用的原网络出口"
		decision.ReasonCode = "unsupported"
	}
	m.mu.RLock()
	historyGate := m.relayHistoryUnverified
	m.mu.RUnlock()
	if decision.Action == "direct" && historyGate && request.GatewayID == "" {
		// A relay node's attribution could not be verified, so an unknown
		// target might actually be a managed resource of that share. Refuse
		// instead of silently sending it out the local network.
		decision.Action = "blocked"
		decision.Reason = "局域网分享的历史归属无法校验，暂不允许未知目标直连"
		decision.ReasonCode = "history_unverified"
	}
	accessDecision(operation, decision)
	if decision.Action == "blocked" {
		err := accesslog.WithCode(errors.New(decision.Reason), decision.ReasonCode)
		m.logRoute(request, decision, routedSession{}, 0, 0, err)
		return nil, err
	}
	total, each := settings.TotalTimeoutMS, settings.DialTimeoutMS
	if total <= 0 {
		total = 15000
	}
	if each <= 0 {
		each = 5000
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(total)*time.Millisecond)
	defer cancel()
	if decision.Action == "direct" {
		if err := checkCapturedDirect(ctx, decision); err != nil {
			operation.Event.Managed = true
			decision.Action = "blocked"
			decision.Reason = err.Error()
			m.logRoute(request, decision, routedSession{}, 0, 0, err)
			return nil, err
		}
		started := time.Now()
		conn, err := originalRouteDial(ctx, network, decision.Target)
		if required != nil && !m.currentRoute(sessions[required.id], request.GatewayID) {
			if conn != nil {
				conn.Close()
			}
			return nil, net.ErrClosed
		}
		m.logRoute(request, decision, routedSession{}, 1, time.Since(started), err)
		operation.AddAttempt("", 0, "", time.Since(started), err)
		return conn, err
	}
	if settings.Routing == model.RoutingHash {
		routing.Rendezvous(decision.Candidates, network+"/"+decision.Target)
	}
	pool := make([]candidate, 0, len(decision.Candidates))
	for _, c := range decision.Candidates {
		pool = append(pool, sessions[c.ID].candidate)
	}
	tried := make(map[string]bool)
	var lastErr error
	for range pool {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		selected, ok := m.pick(pool, settings.Routing, tried)
		if !ok {
			break
		}
		tried[selected.id] = true
		c := sessions[selected.id]
		if !m.currentRoute(c, decision.GatewayID) {
			lastErr = net.ErrClosed
			operation.AddAttempt(c.id, c.gen, c.version, 0, lastErr)
			continue
		}
		attempt, stop := context.WithTimeout(ctx, time.Duration(each)*time.Millisecond)
		started := time.Now()
		var conn net.Conn
		var err error
		if c.served {
			if udp {
				stop()
				return nil, ErrStrictUDPUnavailable
			}
			if ctx.Value(originalDialContextKey{}) != nil {
				stop()
				return nil, errors.New("新系统捕获不能使用旧 TUN 移交会话")
			}
			// Compatibility for the existing aTrust helper which owns this
			// session. New worker-backed system TUN must never use SetTunServed.
			conn, err = directDial(attempt, "tcp", decision.Target)
		} else if mapped, ok := c.sess.(interface {
			DialMappedVPN(context.Context, string, string, string) (net.Conn, error)
		}); request.Mapped && ok {
			current := routing.Decide(routing.Request{Network: network, Address: request.OriginalAddress, GatewayID: c.id}, gateways, settings.SharedExits)
			if current.Action != "vpn" {
				err = ErrStrictVPNUnavailable
			} else {
				conn, err = mapped.DialMappedVPN(attempt, network, decision.Target, request.OriginalAddress)
			}
		} else {
			conn, err = safeStrictDial(attempt, c.sess, network, decision.Target)
		}
		if err == nil {
			err = attempt.Err()
		}
		stop()
		if !m.currentRoute(c, decision.GatewayID) {
			err = net.ErrClosed
		}
		operation.AddAttempt(c.id, c.gen, c.version, time.Since(started), err)
		if err != nil {
			if conn != nil {
				conn.Close()
			}
			lastErr = err
			m.recordRouteResult(c, false, time.Since(started))
			m.logRoute(request, decision, c, len(tried), time.Since(started), err)
			continue
		}
		if !udp {
			m.recordRouteResult(c, true, time.Since(started), decision.Target)
		}
		m.logRoute(request, decision, c, len(tried), time.Since(started), nil)
		if udp {
			m.noteTraffic(c.id)
			conn = newScopedUDPConn(conn, c.sess.(StrictUDPSession).Done(), func() bool { return m.currentRoute(c, decision.GatewayID) })
		}
		return conn, nil
	}
	if lastErr == nil {
		lastErr = accesslog.WithCode(errors.New("所属网关不可用"), "gateway_offline")
	}
	return nil, lastErr
}

func safeStrictDial(ctx context.Context, sess Session, network, addr string) (conn net.Conn, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("严格 VPN 拨号失败：%v", r)
		}
	}()
	strict, ok := sess.(StrictSession)
	if !ok {
		return nil, ErrStrictVPNUnavailable
	}
	if (network == "udp" || network == "udp4") && !supportsStrictUDP(sess) {
		return nil, ErrStrictUDPUnavailable
	}
	conn, err = strict.DialVPN(ctx, network, addr)
	if err == nil && conn == nil {
		err = errors.New("核心未返回连接")
	}
	return
}

func (m *Manager) recordRouteResult(c routedSession, success bool, elapsed time.Duration, target ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ep := m.points[c.id]
	if ep == nil || ep != c.endpoint || ep.gen != c.gen || ep.state != StateOnline {
		return
	}
	if !success {
		ep.failed.Add(1)
		return
	}
	old := ep.latencyNS.Load()
	if old == 0 {
		ep.latencyNS.Store(int64(elapsed))
	} else {
		ep.latencyNS.Store(old - old/8 + int64(elapsed)/8)
	}
	ep.lastTraffic = time.Now()
	ep.tunnelFails = 0
	ep.tunnelRebuilds = 0
	ep.tunnelState = ""
	ep.tunnelErr = ""
	if len(target) > 0 && target[0] != "" {
		ep.lastTarget = target[0]
	}
}
