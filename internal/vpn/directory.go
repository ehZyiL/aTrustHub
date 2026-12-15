package vpn

import (
	"slices"
	"strings"
)

// DirectoryVersion is cheap to read on the UI thread. Epoch changes for both
// published metadata and enable/disable changes without changing DNS identity.
type DirectoryVersion struct {
	ID, Name, ResourceVersion string
	Generation                int
	Epoch                     uint64
	State                     State
	Count                     int
	Disabled                  string
}

type DirectoryPoint struct {
	Version          DirectoryVersion
	Apps             []App
	DisabledApps     []string
	Incomplete       bool
	Truncated        bool
	ResourcesMissing bool
}

func directoryVersion(ep *endpoint) DirectoryVersion {
	return DirectoryVersion{ep.cfg.ID, ep.cfg.Name, ep.resourceVersion, ep.gen, ep.shareEpoch, ep.state, len(ep.info.Apps), strings.Join(ep.cfg.DisabledApps, "\x00")}
}

// DirectoryVersions never clones or walks application metadata.
func (m *Manager) DirectoryVersions() []DirectoryVersion {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DirectoryVersion, 0, len(m.order))
	for _, id := range m.order {
		if ep := m.points[id]; ep != nil {
			out = append(out, directoryVersion(ep))
		}
	}
	return out
}

// DirectorySnapshot bounds cloning before handing data to a background index.
// All point versions and their metadata come from the same locked snapshot.
func (m *Manager) DirectorySnapshot(perPoint, total int) []DirectoryPoint {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DirectoryPoint, 0, len(m.order))
	remaining := max(0, total)
	for _, id := range m.order {
		ep := m.points[id]
		if ep == nil {
			continue
		}
		p := DirectoryPoint{Version: directoryVersion(ep)}
		if ep.state == StateOnline {
			count := min(len(ep.info.Apps), max(0, perPoint), remaining)
			p.Apps = cloneApps(ep.info.Apps[:count])
			p.DisabledApps = slices.Clone(ep.cfg.DisabledApps)
			p.Truncated = count < len(ep.info.Apps)
			p.ResourcesMissing = ep.info.Resources == nil
			p.Incomplete = p.Truncated || p.ResourcesMissing
			remaining -= count
		} else if ep.state == StateConnecting {
			p.Incomplete = true
		}
		out = append(out, p)
	}
	return out
}

// DirectoryApp rejects stale identities and reads just one service. The
// returned metadata is isolated from the manager and is not an authorization.
func (m *Manager) DirectoryApp(pointID string, generation int, version, appID string) (App, bool, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ep := m.points[pointID]
	if ep == nil || m.closed || ep.state != StateOnline || ep.gen != generation || ep.resourceVersion != version {
		return App{}, false, false
	}
	for _, app := range ep.info.Apps {
		if app.ID == appID {
			app.Addresses = slices.Clone(app.Addresses)
			return app, ep.cfg.AppDisabled(appID), true
		}
	}
	return App{}, false, false
}
