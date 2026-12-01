package androidcore

import (
	"context"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
)

type probeTarget struct {
	Address      string `json:"address"`
	Connected    bool   `json:"connected"`
	Milliseconds int64  `json:"milliseconds"`
}

type serviceProbe struct {
	ApplicationID string        `json:"applicationId"`
	Targets       []probeTarget `json:"targets"`
}

func probeService(ctx context.Context, service *appcore.Service, message coreipc.Message) (serviceProbe, error) {
	var request struct {
		ApplicationID string `json:"applicationId"`
	}
	var result serviceProbe
	if coreipc.Decode(message.Payload, &request) != nil || len(request.ApplicationID) == 0 || len(request.ApplicationID) > 1024 {
		return result, coreipc.ErrProtocol
	}
	manager, err := service.Manager()
	if err != nil {
		return result, err
	}
	view, ok := manager.View(message.PointID)
	if !ok || view.Generation != message.Generation || view.ResourceVersion != message.ResourceVersion {
		return result, coreipc.ErrStale
	}
	if slices.Contains(view.DisabledApps, request.ApplicationID) {
		return result, coreipc.ErrProtocol
	}
	var app *contract.App
	for i := range view.Apps {
		if view.Apps[i].ID == request.ApplicationID {
			app = &view.Apps[i]
			break
		}
	}
	if app == nil {
		return result, coreipc.ErrProtocol
	}
	// Reuse the Manager's strict bound source, which rejects every direct or
	// unknown route and rechecks authorization after dialing. LocalAppConnection
	// intentionally permits public traffic and is not a probe boundary.
	source, err := manager.AcquireRelayShareSource(message.PointID)
	if err != nil {
		return result, err
	}
	defer source.Close()
	snapshot, err := source.Snapshot(ctx)
	if err != nil {
		return result, err
	}
	var targets []string
	add := func(host, port string) {
		normalized, err := routing.NormalizeHost(host)
		p, portErr := strconv.Atoi(port)
		if err != nil || portErr != nil || p < 1 || p > 65535 || len(targets) >= 4 {
			return
		}
		if ip := net.ParseIP(normalized); ip != nil && ip.To4() == nil {
			return
		}
		address := net.JoinHostPort(normalized, strconv.Itoa(p))
		if !slices.Contains(targets, address) {
			targets = append(targets, address)
		}
	}
	for _, address := range app.Addresses {
		protocol := strings.ToLower(address.Protocol)
		if protocol == "tcp" || protocol == "all" || protocol == "" {
			add(address.Host, address.Port)
		}
	}
	if len(targets) == 0 {
		if raw := publishedWebURL(app.AccessEntry, app.AppAddress, app.AccessAddress); raw != "" {
			u, _ := url.Parse(raw)
			port := u.Port()
			if port == "" {
				if u.Scheme == "https" {
					port = "443"
				} else {
					port = "80"
				}
			}
			add(u.Hostname(), port)
		}
	}
	result.ApplicationID = app.ID
	result.Targets = []probeTarget{}
	for _, address := range targets {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		attempt, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		started := time.Now()
		_, operation, owner := manager.BeginAccess(attempt, "connect", "service_probe", "tcp", address)
		operation.Event.Managed = true
		operation.Event.PlannedPointIDs = []string{message.PointID}
		conn, dialErr := source.DialVPN(attempt, snapshot.Revision, address)
		operation.AddAttempt(message.PointID, message.Generation, message.ResourceVersion, time.Since(started), dialErr)
		if owner {
			operation.Finish(dialErr)
		}
		connected := dialErr == nil
		if conn != nil {
			_ = conn.Close()
		}
		cancel()
		result.Targets = append(result.Targets, probeTarget{address, connected, time.Since(started).Milliseconds()})
	}
	current, ok := manager.View(message.PointID)
	if !ok || current.State != "online" || current.Generation != message.Generation || current.ResourceVersion != message.ResourceVersion {
		return serviceProbe{}, coreipc.ErrStale
	}
	return result, nil
}
