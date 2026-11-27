package androidcore

import (
	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/workeripc"
	"slices"
)

type ResourcePageRequest struct {
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

type ResourceEntry struct {
	Kind        string                `json:"kind"`
	IP          *workeripc.IPRule     `json:"ip,omitempty"`
	Domain      *workeripc.DomainRule `json:"domain,omitempty"`
	DNS         *workeripc.DNSRecord  `json:"dns,omitempty"`
	Suffix      string                `json:"suffix,omitempty"`
	Application *ResourceApplication  `json:"application,omitempty"`
}

type ResourceApplication struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled"`
}

type ResourcePage struct {
	PointID         string          `json:"pointId"`
	Generation      int             `json:"gatewayGeneration"`
	ResourceVersion string          `json:"resourceVersion"`
	Entries         []ResourceEntry `json:"entries"`
	NextOffset      int             `json:"nextOffset"` // -1 is the last page; never silent truncation.
	Total           int             `json:"total"`
}

func resourcePage(service *appcore.Service, request coreipc.Message, page ResourcePageRequest) (ResourcePage, error) {
	if page.Offset < 0 || page.Limit < 1 || page.Limit > 64 {
		return ResourcePage{}, coreipc.ErrProtocol
	}
	manager, err := service.Manager()
	if err != nil {
		return ResourcePage{}, err
	}
	view, ok := manager.View(request.PointID)
	if !ok {
		return ResourcePage{}, appcore.ErrPointNotFound
	}
	if view.Generation != request.Generation || view.ResourceVersion != request.ResourceVersion {
		return ResourcePage{}, coreipc.ErrStale
	}
	for _, gateway := range manager.ResourceGateways() {
		if gateway.ID != request.PointID {
			continue
		}
		if !gateway.Online || gateway.Generation != request.Generation || gateway.Version != request.ResourceVersion || gateway.Current == nil {
			return ResourcePage{}, coreipc.ErrStale
		}
		snapshot := gateway.Current
		total := len(snapshot.IPRules) + len(snapshot.DomainRules) + len(snapshot.StaticDNS) + len(snapshot.InternalDomains) + len(view.Apps)
		if page.Offset > total {
			return ResourcePage{}, coreipc.ErrStale
		}
		out := ResourcePage{PointID: gateway.ID, Generation: gateway.Generation, ResourceVersion: gateway.Version, Total: total, NextOffset: -1, Entries: []ResourceEntry{}}
		end := min(total, page.Offset+page.Limit)
		for index := page.Offset; index < end; index++ {
			position := index
			if position < len(snapshot.IPRules) {
				out.Entries = append(out.Entries, ResourceEntry{Kind: "ip", IP: &snapshot.IPRules[position]})
				continue
			}
			position -= len(snapshot.IPRules)
			if position < len(snapshot.DomainRules) {
				out.Entries = append(out.Entries, ResourceEntry{Kind: "domain", Domain: &snapshot.DomainRules[position]})
				continue
			}
			position -= len(snapshot.DomainRules)
			if position < len(snapshot.StaticDNS) {
				out.Entries = append(out.Entries, ResourceEntry{Kind: "dns", DNS: &snapshot.StaticDNS[position]})
				continue
			}
			position -= len(snapshot.StaticDNS)
			if position < len(snapshot.InternalDomains) {
				out.Entries = append(out.Entries, ResourceEntry{Kind: "suffix", Suffix: snapshot.InternalDomains[position]})
				continue
			}
			position -= len(snapshot.InternalDomains)
			app := view.Apps[position]
			out.Entries = append(out.Entries, ResourceEntry{Kind: "application", Application: &ResourceApplication{ID: app.ID, Name: app.Name, Disabled: slices.Contains(view.DisabledApps, app.ID)}})
		}
		if end < total {
			out.NextOffset = end
		}
		return out, nil
	}
	return ResourcePage{}, appcore.ErrPointNotFound
}
