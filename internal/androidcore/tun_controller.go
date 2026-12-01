package androidcore

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/accesslog"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/dnsmapping"
	"github.com/ehzyil/connect-hub/internal/netpolicy"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/vpn"
	"github.com/mythologyli/zju-connect/underlay"
)

type TUNStatus struct {
	State          string `json:"state"`
	TUNEpoch       uint64 `json:"tunEpoch"`
	PlanHash       string `json:"planHash,omitempty"`
	Failure        string `json:"failure,omitempty"`
	DesiredVersion string `json:"desiredVersion,omitempty"`
}

type CommitTUN struct {
	PlanID string    `json:"planId"`
	FD     FDRequest `json:"fd"`
}

type AbortTUN struct {
	PlanID      string `json:"planId"`
	Established bool   `json:"established"`
}

type preparedTUN struct {
	plan    RoutePlan
	guards  []netpolicy.Range
	expires time.Time
}

// TUNController owns only Go-side duplicates and the data plane. The Android
// Service retains the new original interface even if Commit fails.
type TUNController struct {
	mu       sync.Mutex
	ctx      context.Context
	manager  *vpn.Manager
	revision func() uint64
	network  NetworkPolicy
	pending  *preparedTUN
	current  *preparedTUN
	data     *dataPlane
	history  []netpolicy.Range
	epoch    uint64
	status   TUNStatus
	closed   bool
	retired  []string
	domains  []string
}

func NewTUNController(ctx context.Context, manager *vpn.Manager, network NetworkPolicy, revision func() uint64) *TUNController {
	return &TUNController{ctx: ctx, manager: manager, network: network, revision: revision, status: TUNStatus{State: "inactive"}}
}

func (c *TUNController) Prepare(revision uint64, request PrepareTUN) (RoutePlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.ctx.Err() != nil {
		return RoutePlan{}, coreipc.ErrClosed
	}
	if revision == 0 || c.revision == nil || revision != c.revision() {
		return RoutePlan{}, coreipc.ErrStale
	}
	if c.pending != nil && time.Now().Before(c.pending.expires) {
		return RoutePlan{}, coreipc.ErrBusy
	}
	if netpolicy.Validate(request.History) != nil || dnsmapping.ValidateReservations(request.RetiredPools) != nil || len(request.GuardDomains) > 4096 {
		return RoutePlan{}, coreipc.ErrProtocol
	}
	if request.ApplicationMode != "all" && request.ApplicationMode != "include" && request.ApplicationMode != "exclude" || len(request.Packages) > 256 || request.ApplicationMode == "include" && len(request.Packages) == 0 || request.ApplicationMode == "all" && len(request.Packages) != 0 {
		return RoutePlan{}, coreipc.ErrProtocol
	}
	packageName := regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	for _, name := range request.Packages {
		if len(name) > 255 || !packageName.MatchString(name) {
			return RoutePlan{}, coreipc.ErrProtocol
		}
	}
	history := append(slices.Clone(c.history), request.History...)
	id, err := coreipc.NewID()
	if err != nil {
		return RoutePlan{}, err
	}
	c.epoch++
	expires := time.Now().Add(30 * time.Second)
	plan, guards, err := buildRoutePlan(RoutePlan{ID: id, ConfigRevision: revision, NetworkEpoch: c.network.Epoch,
		TUNEpoch: c.epoch, ExpiresAt: expires.UnixMilli()}, request.PhysicalPrefixes, history, c.manager.ResourceGateways())
	if err != nil {
		return RoutePlan{}, err
	}
	domains := append(append(slices.Clone(plan.GuardDomains), c.domains...), request.GuardDomains...)
	for _, domain := range domains {
		// Gateway DNS names can contain underscores and either wildcard form.
		// Keep their original attribution even when strict dialing cannot use
		// them. Validation here must not turn one such name into a failure of
		// every route; it grants no DNS or connection authorization.
		name := strings.TrimPrefix(strings.TrimPrefix(domain, "*."), ".")
		if _, err := routing.NormalizeHost(strings.ReplaceAll(name, "_", "a")); err != nil {
			return RoutePlan{}, coreipc.ErrProtocol
		}
	}
	sort.Strings(domains)
	plan.GuardDomains = slices.Compact(domains)
	if len(plan.GuardDomains) > 4096 {
		return RoutePlan{}, coreipc.ErrBusy
	}
	plan.Mappings = []MappingPlan{}
	plan.ApplicationMode, plan.Packages = request.ApplicationMode, slices.Clone(request.Packages)
	occupied := make([]netip.Prefix, 0)
	for _, raw := range append(slices.Clone(c.retired), request.RetiredPools...) {
		prefix, _ := netip.ParsePrefix(raw)
		occupied = append(occupied, prefix)
	}
	for _, raw := range plan.PhysicalPrefixes {
		prefix, _ := netip.ParsePrefix(raw)
		occupied = append(occupied, prefix)
	}
	for _, gateway := range c.manager.ResourceGateways() {
		if !gateway.Online || gateway.Excluded || gateway.Current == nil {
			continue
		}
		connection, err := c.manager.LocalAppConnection(gateway.ID)
		if err != nil || connection.MappedDNS == nil {
			return RoutePlan{}, &coreipc.Fault{Code: "dns_unavailable"}
		}
		required, err := connection.MappingPrefix()
		if err != nil {
			return RoutePlan{}, err
		}
		used := slices.Clone(occupied)
		// Existing live session pools retain their identity across interface
		// updates; reservations belonging to OTHER sessions remain excluded.
		if required != "" {
			used = slices.DeleteFunc(used, func(p netip.Prefix) bool { return p.String() == required })
		}
		for _, raw := range connection.ReservedPools {
			prefix, _ := netip.ParsePrefix(raw)
			used = append(used, prefix)
		}
		var prefix netip.Prefix
		if required != "" {
			prefix, err = dnsmapping.ChooseRequired(used, guards, required)
		} else {
			prefix, err = dnsmapping.Choose(used, guards)
		}
		if err != nil {
			return RoutePlan{}, err
		}
		occupied = append(occupied, prefix)
		plan.Mappings = append(plan.Mappings, MappingPlan{gateway.ID, connection.Key, connection.Identity.Generation, connection.Identity.Version, prefix.String()})
	}
	if err := hashRoutePlan(&plan); err != nil {
		return RoutePlan{}, err
	}
	c.pending = &preparedTUN{plan: plan, guards: guards, expires: expires}
	return plan, nil
}

func (c *TUNController) Commit(ctx context.Context, message coreipc.Message, request CommitTUN) (TUNStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return c.status, coreipc.ErrClosed
	}
	pending := c.pending
	if pending == nil || pending.plan.ID != request.PlanID || request.FD.InstanceID != message.InstanceID ||
		request.FD.RequestID != message.RequestID || request.FD.Epoch != pending.plan.TUNEpoch || request.FD.PlanHash != pending.plan.Hash ||
		message.ConfigRevision != pending.plan.ConfigRevision || message.NetworkEpoch != pending.plan.NetworkEpoch || message.TUNEpoch != pending.plan.TUNEpoch {
		return c.status, coreipc.ErrStale
	}
	// A valid commit means the trusted host established the replacement. The
	// old kernel interface is already deactivated and cannot be rolled back by
	// retaining its fd. Stop its data plane before accepting the new duplicate.
	c.status = TUNStatus{State: "failed_protected", TUNEpoch: pending.plan.TUNEpoch, PlanHash: pending.plan.Hash, Failure: "attach_failed"}
	c.current, c.history, c.pending = pending, slices.Clone(pending.guards), nil
	c.remember(pending.plan)
	if c.data != nil {
		c.data.Close()
		c.data = nil
	}
	if time.Now().After(pending.expires) || pending.plan.ConfigRevision != c.revision() || !slices.Equal(pending.plan.Gateways, versions(c.manager.ResourceGateways())) {
		c.status.Failure = "stale"
		return c.status, coreipc.ErrStale
	}
	file, err := ReceiveTUN(ctx, request.FD)
	if err != nil {
		return c.status, err
	}
	accepted := false
	defer func() {
		if !accepted {
			_ = file.Close()
		}
	}()
	if ctx.Err() != nil || time.Now().After(pending.expires) || pending.plan.ConfigRevision != c.revision() || !slices.Equal(pending.plan.Gateways, versions(c.manager.ResourceGateways())) {
		c.status.Failure = "stale"
		return c.status, coreipc.ErrStale
	}
	original, err := underlay.NewUIDExcluded(underlay.UIDExcludedOptions{Confirmed: c.network.UIDExcluded, Epoch: c.network.Epoch, DNSServers: c.network.DNSServers})
	if err != nil {
		return c.status, err
	}
	dnsEngine := &mobileDNS{manager: c.manager, original: original, servers: slices.Clone(c.network.DNSServers), domains: slices.Clone(pending.plan.GuardDomains),
		metadata: accesslog.Metadata{Entry: "tun", NetworkEpoch: pending.plan.NetworkEpoch, TUNEpoch: pending.plan.TUNEpoch},
		bindings: make(map[string]dnsBinding), slots: make(chan struct{}, 32), current: func() bool {
			return c.ctx.Err() == nil && c.revision() == pending.plan.ConfigRevision && slices.Equal(pending.plan.Gateways, versions(c.manager.ResourceGateways()))
		}}
	for _, mapping := range pending.plan.Mappings {
		connection, err := c.manager.LocalAppConnection(mapping.PointID)
		if err != nil || connection.Key != mapping.Key || connection.Identity.Generation != mapping.Generation || connection.Identity.Version != mapping.Version {
			_ = original.Close()
			return c.status, coreipc.ErrStale
		}
		finish, err := connection.BeginPublication(mapping.Prefix)
		if err != nil {
			_ = original.Close()
			return c.status, err
		}
		finish()
		dnsEngine.bindings[mapping.PointID] = dnsBinding{connection, mapping.Prefix}
	}
	data, err := startDataPlane(c.ctx, file, c.manager, original, pending.guards, pending.plan.DNSServer, dnsEngine)
	if err != nil {
		_ = original.Close()
		return c.status, err
	}
	accepted = true
	if ctx.Err() != nil || pending.plan.ConfigRevision != c.revision() || !slices.Equal(pending.plan.Gateways, versions(c.manager.ResourceGateways())) {
		data.Close()
		c.status.Failure = "stale"
		return c.status, coreipc.ErrStale
	}
	c.data = data
	c.status.State, c.status.Failure = "running", ""
	return c.status, nil
}

func (c *TUNController) Abort(request AbortTUN) (TUNStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pending := c.pending
	if !c.closed && pending == nil && request.Established && c.current != nil && c.current.plan.ID == request.PlanID {
		if c.data != nil {
			c.data.Close()
			c.data = nil
		}
		c.status.State, c.status.Failure = "failed_protected", "unconfirmed_commit"
		return c.status, nil
	}
	if c.closed || pending == nil || pending.plan.ID != request.PlanID {
		return c.status, coreipc.ErrStale
	}
	c.pending = nil
	if request.Established {
		c.current, c.history = pending, slices.Clone(pending.guards)
		c.remember(pending.plan)
		if c.data != nil {
			c.data.Close()
			c.data = nil
		}
		c.status = TUNStatus{State: "failed_protected", TUNEpoch: pending.plan.TUNEpoch, PlanHash: pending.plan.Hash, Failure: "aborted_after_establish"}
	}
	return c.status, nil
}

func (c *TUNController) remember(plan RoutePlan) {
	c.domains = slices.Clone(plan.GuardDomains)
	for _, mapping := range plan.Mappings {
		c.retired = append(c.retired, mapping.Prefix)
	}
	sort.Strings(c.retired)
	c.retired = slices.Compact(c.retired)
}

func (c *TUNController) Snapshot() TUNStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	revision := c.revision()
	gateways := versions(c.manager.ResourceGateways())
	c.status.DesiredVersion = captureVersion(revision, gateways)
	if c.data != nil && c.data.failed.Load() {
		c.status.State, c.status.Failure = "failed_protected", "data_plane_failed"
	} else if c.data != nil && c.current != nil && (c.current.plan.ConfigRevision != revision || !slices.Equal(c.current.plan.Gateways, gateways)) {
		c.status.State = "needs_update"
	}
	return c.status
}

func (c *TUNController) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	c.pending = nil
	if c.data != nil {
		c.data.Close()
		c.data = nil
	}
	c.status.State = "stopped"
	return nil
}
