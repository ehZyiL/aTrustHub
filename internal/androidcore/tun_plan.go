package androidcore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"slices"
	"sort"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/netpolicy"
	"github.com/ehzyil/connect-hub/internal/packetstack"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

type GatewayVersion struct {
	ID         string `json:"id"`
	Generation int    `json:"generation"`
	Version    string `json:"resourceVersion"`
	History    string `json:"historyVersion"`
	Online     bool   `json:"online"`
	Excluded   bool   `json:"excluded"`
}

type RoutePlan struct {
	ID               string            `json:"id"`
	Hash             string            `json:"hash"`
	ConfigRevision   uint64            `json:"configRevision"`
	NetworkEpoch     uint64            `json:"networkEpoch"`
	TUNEpoch         uint64            `json:"tunEpoch"`
	Address          string            `json:"address"`
	AddressPrefix    int               `json:"addressPrefix"`
	DNSServer        string            `json:"dnsServer"`
	MTU              int               `json:"mtu"`
	Routes           []string          `json:"routes"`
	PhysicalPrefixes []string          `json:"physicalPrefixes"`
	Gateways         []GatewayVersion  `json:"gateways"`
	Mappings         []MappingPlan     `json:"mappings"`
	GuardRanges      []netpolicy.Range `json:"guardRanges"`
	GuardDomains     []string          `json:"guardDomains"`
	ApplicationMode  string            `json:"applicationMode"`
	Packages         []string          `json:"packages"`
	ExpiresAt        int64             `json:"expiresAt"`
}

type PrepareTUN struct {
	PhysicalPrefixes []string          `json:"physicalPrefixes"`
	History          []netpolicy.Range `json:"history,omitempty"`
	RetiredPools     []string          `json:"retiredPools,omitempty"`
	GuardDomains     []string          `json:"guardDomains,omitempty"`
	ApplicationMode  string            `json:"applicationMode"`
	Packages         []string          `json:"packages"`
}

type MappingPlan struct {
	PointID    string `json:"pointId"`
	Key        string `json:"key"`
	Generation int    `json:"generation"`
	Version    string `json:"resourceVersion"`
	Prefix     string `json:"prefix"`
}

func versions(gateways []routing.Gateway) []GatewayVersion {
	result := make([]GatewayVersion, 0, len(gateways))
	for _, g := range gateways {
		result = append(result, GatewayVersion{g.ID, g.Generation, g.Version, routing.Version(g.Known), g.Online, g.Excluded})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

// The host uses this opaque version for synchronization and bounded retries.
// Point display status omits history and exclusion changes, so it cannot be
// used as the identity of the desired interface policy.
func captureVersion(revision uint64, gateways []GatewayVersion) string {
	data, _ := json.Marshal(struct {
		Revision uint64           `json:"revision"`
		Gateways []GatewayVersion `json:"gateways"`
	}{revision, gateways})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func resourceGuards(history []netpolicy.Range, gateways []routing.Gateway) ([]netpolicy.Range, error) {
	ranges := slices.Clone(history)
	for _, gateway := range gateways {
		for _, snapshot := range []*workeripc.ResourceSnapshot{gateway.Current, gateway.Known} {
			if snapshot == nil {
				continue
			}
			for _, rule := range snapshot.IPRules {
				ranges = append(ranges, netpolicy.Range{Min: rule.Min, Max: rule.Max})
				if len(ranges) > 65536 {
					return nil, coreipc.ErrBusy
				}
			}
			// Static DNS contributes attribution only. Do not infer a domain-only
			// dial grant from its raw IP; Manager still checks current ACLs.
			for _, record := range snapshot.StaticDNS {
				for _, raw := range record.Addresses {
					ip, err := netip.ParseAddr(raw)
					if err != nil || !ip.Is4() {
						return nil, coreipc.ErrProtocol
					}
					ranges = append(ranges, netpolicy.Range{Min: ip.String(), Max: ip.String()})
					if len(ranges) > 65536 {
						return nil, coreipc.ErrBusy
					}
				}
			}
		}
	}
	return netpolicy.Compact(ranges)
}

func buildRoutePlan(plan RoutePlan, physical []string, history []netpolicy.Range, gateways []routing.Gateway) (RoutePlan, []netpolicy.Range, error) {
	if len(physical) == 0 || len(physical) > 64 {
		return RoutePlan{}, nil, coreipc.ErrProtocol
	}
	var local []netip.Prefix
	for _, value := range physical {
		prefix, err := netip.ParsePrefix(value)
		if err != nil || !prefix.Addr().Is4() || prefix.Addr().Zone() != "" || prefix.Bits() == 0 {
			return RoutePlan{}, nil, coreipc.ErrProtocol
		}
		local = append(local, prefix.Masked())
	}
	guards, err := resourceGuards(history, gateways)
	if err != nil {
		return RoutePlan{}, nil, err
	}
	prefixes, err := netpolicy.ResourcePrefixes(guards)
	if err != nil {
		return RoutePlan{}, nil, &coreipc.Fault{Code: "capture_unavailable"}
	}
	// An empty authorization set is valid during recovery: the host installs
	// history and synthetic/DNS rejection before starting any session.
	for _, prefix := range local {
		if prefix.Overlaps(netip.MustParsePrefix(workeripc.CaptureAliasBlock)) {
			return RoutePlan{}, nil, &coreipc.Fault{Code: "network_conflict"}
		}
	}
	for _, resource := range prefixes {
		for _, physical := range local {
			if resource.Overlaps(physical) {
				return RoutePlan{}, nil, &coreipc.Fault{Code: "network_conflict"}
			}
		}
	}
	for _, candidate := range []string{"172.31.255.1", "192.168.255.1", "10.255.255.1", "192.0.2.1"} {
		ip := netip.MustParseAddr(candidate)
		conflict := false
		for _, prefix := range append(slices.Clone(prefixes), local...) {
			if prefix.Contains(ip) {
				conflict = true
			}
		}
		if !conflict {
			plan.Address = candidate
			break
		}
	}
	if plan.Address == "" {
		return RoutePlan{}, nil, &coreipc.Fault{Code: "network_conflict"}
	}
	plan.AddressPrefix, plan.MTU = 32, packetstack.MTU
	// Keep the whole synthetic block captured even when a pool is retired.
	// A stale application cache must fail instead of reaching another network.
	for _, candidate := range []string{"172.31.255.2", "192.168.255.2", "10.255.255.2", "192.0.2.2"} {
		ip := netip.MustParseAddr(candidate)
		conflict := false
		for _, prefix := range append(slices.Clone(prefixes), local...) {
			if prefix.Contains(ip) {
				conflict = true
			}
		}
		if candidate != plan.Address && !conflict {
			plan.DNSServer = candidate
			break
		}
	}
	if plan.DNSServer == "" {
		return RoutePlan{}, nil, &coreipc.Fault{Code: "network_conflict"}
	}
	plan.Routes = make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		plan.Routes = append(plan.Routes, prefix.String())
	}
	plan.Routes = append(plan.Routes, workeripc.CaptureAliasBlock, plan.DNSServer+"/32")
	if len(plan.Routes) > 2048 {
		return RoutePlan{}, nil, coreipc.ErrBusy
	}
	plan.PhysicalPrefixes = make([]string, 0, len(local))
	for _, prefix := range local {
		plan.PhysicalPrefixes = append(plan.PhysicalPrefixes, prefix.String())
	}
	sort.Strings(plan.Routes)
	sort.Strings(plan.PhysicalPrefixes)
	plan.PhysicalPrefixes = slices.Compact(plan.PhysicalPrefixes)
	plan.Gateways = versions(gateways)
	plan.GuardRanges = append([]netpolicy.Range{}, guards...)
	domains := map[string]bool{}
	for _, gateway := range gateways {
		for _, snapshot := range []*workeripc.ResourceSnapshot{gateway.Current, gateway.Known} {
			if snapshot == nil {
				continue
			}
			for _, rule := range snapshot.DomainRules {
				domains[rule.Domain] = true
			}
			for _, record := range snapshot.StaticDNS {
				domains[record.Name] = true
			}
			for _, domain := range snapshot.InternalDomains {
				domains[domain] = true
			}
		}
	}
	if len(domains) > 4096 {
		return RoutePlan{}, nil, coreipc.ErrBusy
	}
	plan.GuardDomains = make([]string, 0, len(domains))
	for domain := range domains {
		plan.GuardDomains = append(plan.GuardDomains, domain)
	}
	sort.Strings(plan.GuardDomains)
	return plan, guards, nil
}

func hashRoutePlan(plan *RoutePlan) error {
	plan.Hash = ""
	encoded, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(encoded)
	plan.Hash = hex.EncodeToString(digest[:])
	return nil
}
