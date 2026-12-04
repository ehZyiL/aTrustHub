package vpn

import (
	"context"
	"errors"
	"net"
	"sync"

	"github.com/ehzyil/connect-hub/internal/workeripc"
)

var ErrWorkAuthorization = errors.New("desktop runtime authorization required")

func (m *Manager) newWorkAllowedLocked() bool {
	return m.existingWorkAllowedLocked() && (!m.workAuthorizationRequired ||
		(!m.workPaused && (m.workAdmission == nil || m.workAdmission())))
}

func (m *Manager) existingWorkAllowedLocked() bool {
	return !m.closed && (!m.workAuthorizationRequired || m.workContext != nil)
}

func (m *Manager) PauseNewWork() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.workAuthorizationRequired || m.workContext == nil || m.workPaused {
		return
	}
	m.workPaused = true
	for id, endpoint := range m.points {
		if endpoint.state == StateConnecting {
			var closing []closeLater
			m.stopEndpointLocked(id, &closing)
		}
	}
}

func (m *Manager) SetWorkAuthorized(authorized bool) {
	m.workTransition.Lock()
	defer m.workTransition.Unlock()
	m.mu.Lock()
	if !m.workAuthorizationRequired || m.closed || (!authorized && m.workContext == nil) ||
		(authorized && m.workContext != nil && !m.workPaused) {
		m.mu.Unlock()
		return
	}
	if authorized {
		if m.workContext == nil {
			m.workContext, m.cancelWork = context.WithCancel(m.lifetime)
		}
		m.workPaused = false
		started := m.started
		needsListener := m.aggregate == nil
		m.mu.Unlock()
		if started {
			if needsListener {
				m.restartAggregate()
			}
			m.ConnectAll(true)
		}
		return
	}
	m.cancelWork()
	m.workContext, m.cancelWork = nil, nil
	var closing []closeLater
	for id := range m.points {
		m.stopEndpointLocked(id, &closing)
	}
	aggregate := m.aggregate
	m.aggregate, m.aggregateErr = nil, ""
	m.mu.Unlock()

	var cleanup sync.WaitGroup
	if aggregate != nil {
		cleanup.Go(func() { _ = aggregate.Close() })
	}
	for _, connection := range closing {
		if connection.proxy != nil {
			cleanup.Go(func() { _ = connection.proxy.Close() })
		}
		if connection.sess != nil {
			cleanup.Go(func() { _ = connection.sess.Close() })
		}
	}
	cleanup.Wait()
	m.changed()
}

func (m *Manager) authorizedOperation(parent context.Context) (context.Context, context.Context, func(), error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.workAuthorizationRequired {
		return parent, nil, func() {}, nil
	}
	if !m.newWorkAllowedLocked() {
		return nil, nil, nil, ErrWorkAuthorization
	}
	run := m.workContext
	operation, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(run, cancel)
	return operation, run, func() { stop(); cancel() }, nil
}

type authorizedConn struct {
	net.Conn
	stop func() bool
}

func (connection *authorizedConn) Close() error {
	if connection.stop() {
		return connection.Conn.Close()
	}
	return nil
}

func (connection *authorizedConn) CloseWrite() error {
	if writer, ok := connection.Conn.(interface{ CloseWrite() error }); ok {
		return writer.CloseWrite()
	}
	return nil
}

func (connection *authorizedConn) FlowResult() workeripc.FlowResult {
	return workeripc.ConnectionResult(connection.Conn, nil)
}
