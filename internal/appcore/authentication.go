package appcore

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn"
)

var ErrAuthStale = errors.New("authentication request is no longer active")

type LoginScope struct {
	PointID    string `json:"pointId"`
	AttemptID  string `json:"attemptId"`
	Generation int    `json:"gatewayGeneration"`
}

type PendingAuth struct {
	ID        string     `json:"id"`
	Scope     LoginScope `json:"scope"`
	Kind      string     `json:"kind"`
	ExpiresAt int64      `json:"expiresAt"`
}

// AuthDetails belongs only on the private auth.get response. Snapshots contain
// PendingAuth alone, and never contain login URLs, answers or captcha bytes.
type AuthDetails struct {
	PendingAuth
	Tip   string `json:"tip,omitempty"`
	URL   string `json:"url,omitempty"`
	Image []byte `json:"-"`
}

type authAnswer struct {
	value string
	err   error
}
type authWaiter struct {
	details  AuthDetails
	answer   chan authAnswer
	ctx      context.Context
	answered bool
}

type Authentication struct {
	mu         sync.Mutex
	pending    map[string]*authWaiter
	imageBytes int
	notify     func()
}

func NewAuthentication(notify func()) *Authentication {
	return &Authentication{pending: make(map[string]*authWaiter), notify: notify}
}
func (a *Authentication) changed() {
	if a.notify != nil {
		a.notify()
	}
}

func (a *Authentication) Host(scope LoginScope) AuthenticationHost {
	return AuthenticationHost{
		Challenge: func(ctx context.Context, ch vpn.Challenge) (string, error) {
			return a.request(ctx, scope, ch.Kind, ch.Tip, "", ch.Image)
		},
		ExternalLogin: func(ctx context.Context, url string) (string, error) {
			return a.request(ctx, scope, "external", "", url, nil)
		},
	}
}

func (a *Authentication) request(ctx context.Context, scope LoginScope, kind, tip, url string, image []byte) (string, error) {
	if len(image) > 512<<10 || len(tip) > 4096 || len(url) > 16384 || len(kind) > 64 || kind == "" {
		return "", errors.New("authentication challenge exceeds host budget")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	deadline, _ := ctx.Deadline()
	id := model.NewID()
	waiter := &authWaiter{details: AuthDetails{PendingAuth: PendingAuth{ID: id, Scope: scope, Kind: kind, ExpiresAt: deadline.UnixMilli()}, Tip: tip, URL: url, Image: append([]byte(nil), image...)}, answer: make(chan authAnswer, 1), ctx: ctx}
	a.mu.Lock()
	if len(a.pending) >= 8 || a.imageBytes+len(image) > 1<<20 {
		a.mu.Unlock()
		return "", errors.New("authentication host is busy")
	}
	a.pending[id] = waiter
	a.imageBytes += len(image)
	a.mu.Unlock()
	a.changed()
	defer func() { a.mu.Lock(); delete(a.pending, id); a.imageBytes -= len(image); a.mu.Unlock(); a.changed() }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case reply := <-waiter.answer:
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return reply.value, reply.err
	}
}

func (a *Authentication) Pending() []PendingAuth {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]PendingAuth, 0, len(a.pending))
	for _, waiter := range a.pending {
		if waiter.ctx.Err() == nil && !waiter.answered {
			out = append(out, waiter.details.PendingAuth)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ExpiresAt == out[j].ExpiresAt {
			return out[i].ID < out[j].ID
		}
		return out[i].ExpiresAt < out[j].ExpiresAt
	})
	return out
}

func (a *Authentication) Details(id string, scope LoginScope) (AuthDetails, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	waiter := a.pending[id]
	if waiter == nil || waiter.details.Scope != scope || waiter.ctx.Err() != nil || waiter.answered {
		return AuthDetails{}, ErrAuthStale
	}
	details := waiter.details
	details.Image = append([]byte(nil), details.Image...)
	return details, nil
}

func (a *Authentication) Answer(id string, scope LoginScope, value string, canceled bool) error {
	if len(value) > 16384 {
		return errors.New("authentication answer exceeds host budget")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	waiter := a.pending[id]
	if waiter == nil || waiter.details.Scope != scope || waiter.ctx.Err() != nil || waiter.answered {
		return ErrAuthStale
	}
	var err error
	if canceled {
		value = ""
		err = context.Canceled
	}
	select {
	case waiter.answer <- authAnswer{value: value, err: err}:
		waiter.answered = true
		return nil
	default:
		return ErrAuthStale
	}
}
