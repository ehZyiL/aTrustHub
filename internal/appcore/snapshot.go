package appcore

import "github.com/ehzyil/connect-hub/internal/vpn"

// PointStatus deliberately omits cookies, passwords, raw protocol errors and
// potentially large resource lists. Resource details use a separate page API.
type PointStatus struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Protocol        string `json:"protocol"`
	State           string `json:"state"`
	Generation      int    `json:"generation"`
	ResourceVersion string `json:"resourceVersion,omitempty"`
	ClientIP        string `json:"clientIp,omitempty"`
	HasError        bool   `json:"hasError"`
	FailureCode     string `json:"failureCode,omitempty"`
	RecoveryState   string `json:"recoveryState,omitempty"`
	RecoveryAttempt int    `json:"recoveryAttempt,omitempty"`
	FirstFailure    string `json:"firstFailure,omitempty"`
}

type Snapshot struct {
	State                 string        `json:"state"`
	Config                ConfigStatus  `json:"config"`
	Library               LibraryStatus `json:"library"`
	Points                []PointStatus `json:"points"`
	FirstFailure          string        `json:"firstFailure,omitempty"`
	AggregateRunning      bool          `json:"aggregateRunning"`
	AggregateFailed       bool          `json:"aggregateFailed"`
	PendingAuthentication []PendingAuth `json:"pendingAuthentication"`
}

func (s *Service) Snapshot() Snapshot {
	s.mu.Lock()
	out := Snapshot{State: s.state, FirstFailure: s.firstFailure}
	manager := s.manager
	s.mu.Unlock()
	_, out.Config = s.config.Snapshot()
	out.Library = s.library.Status()
	if s.options.PendingAuthentication != nil {
		out.PendingAuthentication = s.options.PendingAuthentication()
	}
	if out.PendingAuthentication == nil {
		out.PendingAuthentication = []PendingAuth{}
	}
	if manager != nil {
		aggregate := manager.Aggregate()
		out.AggregateRunning, out.AggregateFailed = aggregate.Running, aggregate.Error != ""
		for _, v := range manager.Views() {
			point := PointStatus{ID: v.ID, Name: v.Name, Protocol: v.Protocol,
				State: string(v.State), Generation: v.Generation, ResourceVersion: v.ResourceVersion,
				ClientIP: v.ClientIP, HasError: v.Error != "", FailureCode: v.FailureCode}
			s.mu.Lock()
			if r := s.recovery[v.ID]; r != nil {
				point.RecoveryState, point.RecoveryAttempt, point.FirstFailure = r.state, r.attempt, r.first
			}
			s.mu.Unlock()
			out.Points = append(out.Points, point)
		}
	}
	if out.Points == nil {
		out.Points = []PointStatus{}
	}
	return out
}

// Manager is exposed to host data-plane adapters only. They use its routing
// APIs; they must not maintain a second authorization or session registry.
func (s *Service) Manager() (*vpn.Manager, error) { return s.runningManager() }
