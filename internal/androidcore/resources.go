package androidcore

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/ehzyil/connect-hub/internal/appcore"
	"github.com/ehzyil/connect-hub/internal/coreipc"
	"github.com/ehzyil/connect-hub/internal/workeripc"
)

type ResourcePageRequest struct {
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	Kind   string `json:"kind,omitempty"`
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
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Disabled          bool     `json:"disabled"`
	Type              string   `json:"type,omitempty"`
	Description       string   `json:"description,omitempty"`
	URL               string   `json:"url,omitempty"`
	Addresses         []string `json:"addresses,omitempty"`
	AddressCount      int      `json:"addressCount"`
	MetadataTruncated bool     `json:"metadataTruncated,omitempty"`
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
	if page.Offset < 0 || page.Limit < 1 || page.Limit > 64 || (page.Kind != "" && page.Kind != "applications") {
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
		ipRules, domainRules, dnsRecords, suffixes := snapshot.IPRules, snapshot.DomainRules, snapshot.StaticDNS, snapshot.InternalDomains
		if page.Kind == "applications" {
			ipRules, domainRules, dnsRecords, suffixes = nil, nil, nil, nil
		}
		total := len(ipRules) + len(domainRules) + len(dnsRecords) + len(suffixes) + len(view.Apps)
		if page.Offset > total {
			return ResourcePage{}, coreipc.ErrStale
		}
		out := ResourcePage{PointID: gateway.ID, Generation: gateway.Generation, ResourceVersion: gateway.Version, Total: total, NextOffset: -1, Entries: []ResourceEntry{}}
		end := min(total, page.Offset+page.Limit)
		for index := page.Offset; index < end; index++ {
			position := index
			if position < len(ipRules) {
				out.Entries = append(out.Entries, ResourceEntry{Kind: "ip", IP: &ipRules[position]})
				continue
			}
			position -= len(ipRules)
			if position < len(domainRules) {
				out.Entries = append(out.Entries, ResourceEntry{Kind: "domain", Domain: &domainRules[position]})
				continue
			}
			position -= len(domainRules)
			if position < len(dnsRecords) {
				out.Entries = append(out.Entries, ResourceEntry{Kind: "dns", DNS: &dnsRecords[position]})
				continue
			}
			position -= len(dnsRecords)
			if position < len(suffixes) {
				out.Entries = append(out.Entries, ResourceEntry{Kind: "suffix", Suffix: suffixes[position]})
				continue
			}
			position -= len(suffixes)
			app := view.Apps[position]
			addresses := app.AddressLines()
			addressCount := len(addresses)
			truncated := addressCount > 16 || len(app.Name) > 1024 || len(app.Description) > 1024 || len(app.TypeLabel()) > 256 ||
				len(app.AccessEntry) > 4096 || len(app.AppAddress) > 4096 || len(app.AccessAddress) > 4096
			if len(addresses) > 16 {
				addresses = addresses[:16]
			}
			for i, address := range addresses {
				truncated = truncated || len(address) > 512
				addresses[i] = boundedResourceText(address, 512)
			}
			out.Entries = append(out.Entries, ResourceEntry{Kind: "application", Application: &ResourceApplication{
				ID: app.ID, Name: boundedResourceText(app.Name, 1024), Disabled: slices.Contains(view.DisabledApps, app.ID),
				Type: boundedResourceText(app.TypeLabel(), 256), Description: boundedResourceText(app.Description, 1024),
				URL: publishedWebURL(app.AccessEntry, app.AppAddress, app.AccessAddress), Addresses: addresses,
				AddressCount: addressCount, MetadataTruncated: truncated,
			}})
		}
		if end < total {
			out.NextOffset = end
		}
		return out, nil
	}
	return ResourcePage{}, appcore.ErrPointNotFound
}

func boundedResourceText(value string, maximum int) string {
	value = strings.ToValidUTF8(value, "")
	if len(value) <= maximum {
		return value
	}
	return strings.ToValidUTF8(value[:maximum], "")
}

// A backend network permission does not describe a website's protocol. Only
// explicit published HTTP(S) addresses are offered for opening in a browser.
func publishedWebURL(candidates ...string) string {
	for _, raw := range candidates {
		if len(raw) > 4096 {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(raw))
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil {
			if port := u.Port(); port != "" {
				number, err := strconv.Atoi(port)
				if err != nil || number < 1 || number > 65535 {
					continue
				}
			}
			if strings.HasSuffix(u.Host, ":") || strings.ContainsAny(raw, "\r\n\t\\") {
				continue
			}
			return u.String()
		}
	}
	return ""
}
