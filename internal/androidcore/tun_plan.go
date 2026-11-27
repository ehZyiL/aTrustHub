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
	ID               string           `json:"id"`
	Hash             string           `json:"hash"`
	ConfigRevision   uint64           `json:"configRevision"`
	NetworkEpoch     uint64           `json:"networkEpoch"`
	TUNEpoch         uint64           `json:"tunEpoch"`
	Address          string           `json:"address"`
	AddressPrefix    int              `json:"addressPrefix"`
	MTU              int              `json:"mtu"`
	Routes           []string         `json:"routes"`
	PhysicalPrefixes []string         `json:"physicalPrefixes"`
	Gateways         []GatewayVersion `json:"gateways"`
	ExpiresAt        int64            `json:"expiresAt"`
}

type PrepareTUN struct {
	PhysicalPrefixes []string `json:"physicalPrefixes"`
}

func versions(gateways []routing.Gateway) []GatewayVersion {
	result := make([]GatewayVersion, 0, len(gateways))
	for _, g := range gateways {
		result = append(result, GatewayVersion{g.ID, g.Generation, g.Version, routing.Version(g.Known), g.Online, g.Excluded})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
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
	if err != nil || len(prefixes) == 0 {
		return RoutePlan{}, nil, &coreipc.Fault{Code: "capture_unavailable"}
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
	plan.Routes = make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		plan.Routes = append(plan.Routes, prefix.String())
	}
	plan.PhysicalPrefixes = make([]string, 0, len(local))
	for _, prefix := range local {
		plan.PhysicalPrefixes = append(plan.PhysicalPrefixes, prefix.String())
	}
	sort.Strings(plan.Routes)
	sort.Strings(plan.PhysicalPrefixes)
	plan.PhysicalPrefixes = slices.Compact(plan.PhysicalPrefixes)
	plan.Gateways = versions(gateways)
	plan.Hash = ""
	encoded, err := json.Marshal(plan)
	if err != nil {
		return RoutePlan{}, nil, err
	}
	digest := sha256.Sum256(encoded)
	plan.Hash = hex.EncodeToString(digest[:])
	return plan, guards, nil
}
