package appcore

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/ehzyil/connect-hub/internal/vpn"
)

type pointRecovery struct {
	key     vpn.SessionKey
	state   string
	first   string
	attempt int
	next    time.Time
	stable  time.Time
}

func (s *Service) wantPoint(id string, connect bool) {
	if !s.options.RecoverTransient {
		return
	}
	cfg := s.options.Store.Config()
	s.mu.Lock()
	defer s.mu.Unlock()
	if point := cfg.Find(id); connect && point != nil {
		s.recovery[id] = &pointRecovery{key: vpn.SessionKeyFor(*point), state: "connecting"}
	} else {
		delete(s.recovery, id)
	}
}

func (s *Service) recoveryLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			// Close and user commands must never wait for an automatic retry.
			if !s.commands.TryLock() {
				continue
			}
			if ctx.Err() == nil {
				s.recoverPoints()
			}
			s.commands.Unlock()
		}
	}
}

func (s *Service) recoverPoints() {
	manager, err := s.runningManager()
	if err != nil {
		return
	}
	cfg := s.options.Store.Config()
	views := manager.Views()
	now := time.Now()
	delays := [...]time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second}
	for _, view := range views {
		s.mu.Lock()
		r := s.recovery[view.ID]
		point := cfg.Find(view.ID)
		if r == nil || point == nil || r.key != vpn.SessionKeyFor(*point) {
			delete(s.recovery, view.ID)
			s.mu.Unlock()
			continue
		}
		switch view.State {
		case vpn.StateOnline:
			r.state, r.next = "online", time.Time{}
			if r.stable.IsZero() {
				r.stable = now
			}
			if now.Sub(r.stable) >= 30*time.Second {
				r.attempt, r.first = 0, ""
			}
		case vpn.StateConnecting:
			r.state, r.next, r.stable = "connecting", time.Time{}, time.Time{}
		case vpn.StateError:
			r.stable = time.Time{}
			code := view.FailureCode
			if code == "" {
				code = "action_required"
			}
			if r.first == "" {
				r.first = code
			}
			if code != "network_transient" {
				r.state = "waitingForAction"
				break
			}
			if r.attempt >= len(delays) {
				r.state = "retryExhausted"
				break
			}
			r.state = "backoff"
			if r.next.IsZero() {
				r.next = now.Add(delays[r.attempt] + time.Duration(rand.IntN(251))*time.Millisecond)
			}
			if !now.Before(r.next) {
				s.mu.Unlock()
				err := manager.ConnectAt(view.ID, view.Generation)
				s.mu.Lock()
				if err == nil {
					r.attempt++
					r.state = "connecting"
					r.next = time.Time{}
				}
			}
		default:
			r.state = "waitingForAction"
		}
		s.mu.Unlock()
	}
}
