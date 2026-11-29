package capturealias

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/ehzyil/connect-hub/internal/workeripc"
	"github.com/miekg/dns"
)

// Authorize reports whether the session's resources authorize this name and
// answer address for TCP. It returns the host that must be dialed: the declared
// domain when a domain rule matched, otherwise the address itself. A false
// result never becomes an alias.
type AuthorizeFunc func(domain string, ip netip.Addr) (dialName string, ok bool)

// ParseQuery validates the one DNS query shape a capture path accepts.
func ParseQuery(packet []byte) (*dns.Msg, error) {
	if len(packet) < 12 || len(packet) > workeripc.MaxDNSMessage {
		return nil, errors.New("DNS 请求长度无效")
	}
	q := new(dns.Msg)
	if q.Unpack(packet) != nil || q.Response || q.Opcode != dns.OpcodeQuery || len(q.Question) != 1 ||
		q.IsTsig() != nil || q.Question[0].Qclass != dns.ClassINET ||
		q.Question[0].Qtype == dns.TypeAXFR || q.Question[0].Qtype == dns.TypeIXFR {
		return nil, errors.New("DNS 请求格式无效")
	}
	return q, nil
}

// VerifyAnswer binds a response to the question that was asked. A relay or a
// worker that answers a different name or id must not be able to poison a
// captured application's cache.
func VerifyAnswer(query, answer *dns.Msg) error {
	invalid := errors.New("VPN DNS 返回了不匹配的应答")
	if query == nil || answer == nil || len(query.Question) != 1 || len(answer.Question) != 1 ||
		!answer.Response || answer.Opcode != query.Opcode || answer.Id != query.Id {
		return invalid
	}
	q, a := query.Question[0], answer.Question[0]
	if !strings.EqualFold(q.Name, a.Name) || q.Qtype != a.Qtype || q.Qclass != a.Qclass {
		return invalid
	}
	return nil
}

func nameKey(name string) string { return strings.TrimSuffix(strings.ToLower(name), ".") }

func servfail(query *dns.Msg) *dns.Msg { return new(dns.Msg).SetRcode(query, dns.RcodeServerFailure) }

// stripAddressRecords removes everything that could hand an application an
// address this capture path does not own. AAAA, HTTPS and SVCB address hints
// would send internal traffic outside the IPv4 tunnel; RRSIG would outlive the
// rewritten records it signs.
func stripAddressRecords(section []dns.RR) []dns.RR {
	kept := section[:0]
	for _, rr := range section {
		switch rr.Header().Rrtype {
		case dns.TypeA, dns.TypeAAAA, dns.TypeHTTPS, dns.TypeSVCB, dns.TypeRRSIG:
			continue
		}
		kept = append(kept, rr)
	}
	return kept
}

func emptyAnswer(query *dns.Msg) *dns.Msg {
	reply := new(dns.Msg).SetReply(query)
	reply.RecursionAvailable = true
	return reply
}

// Rewrite flattens an A answer and replaces every address with a synthetic
// alias inside the platform-owned prefix. The returned aliases must be
// installed by the platform before the packet is published.
func (m *Mapping) Rewrite(query, answer *dns.Msg, authorize AuthorizeFunc) (*dns.Msg, []workeripc.DNSAlias, error) {
	if query == nil || answer == nil || len(query.Question) != 1 || authorize == nil {
		return nil, nil, errors.New("没有可改写的 DNS 应答")
	}
	q := query.Question[0]
	if answer.Rcode != dns.RcodeSuccess {
		// A failure answer must not smuggle address records past the rewrite:
		// return it without any address the platform does not own.
		out := answer.Copy()
		out.Answer = stripAddressRecords(out.Answer)
		out.Ns = stripAddressRecords(out.Ns)
		out.Extra = stripAddressRecords(out.Extra)
		return out, nil, nil
	}
	if q.Qtype != dns.TypeA {
		switch q.Qtype {
		case dns.TypeANY:
			return new(dns.Msg).SetRcode(query, dns.RcodeRefused), nil, nil
		case dns.TypeAAAA, dns.TypeHTTPS, dns.TypeSVCB:
			// IPv6 and address hints are not captured. An empty answer lets the
			// client fall back to A/TCP instead of using an internal IPv6
			// address outside the share.
			return emptyAnswer(query), nil, nil
		}
		// Auxiliary records would be cached under the wrong authority; only the
		// asked-for type may leave this path.
		out := answer.Copy()
		out.Answer = stripAddressRecords(out.Answer)
		out.Ns = stripAddressRecords(out.Ns)
		out.Extra = stripAddressRecords(out.Extra)
		return out, nil, nil
	}
	original := nameKey(q.Name)
	current := original
	ttl := uint32(workeripc.MaxCaptureAliasTTL)
	seen := map[string]bool{}
	var addresses []*dns.A
	for hops := 0; hops < 16; hops++ {
		if seen[current] {
			return servfail(query), nil, nil
		}
		seen[current] = true
		next := ""
		for _, rr := range answer.Answer {
			if nameKey(rr.Header().Name) != current {
				continue
			}
			switch record := rr.(type) {
			case *dns.CNAME:
				if next != "" && next != nameKey(record.Target) {
					return servfail(query), nil, nil
				}
				next = nameKey(record.Target)
				if record.Hdr.Ttl < ttl {
					ttl = record.Hdr.Ttl
				}
			case *dns.A:
				addresses = append(addresses, record)
				if record.Hdr.Ttl < ttl {
					ttl = record.Hdr.Ttl
				}
			}
		}
		if len(addresses) > 0 {
			if next != "" {
				// An answer that carries both a CNAME and an A for the same owner
				// is ambiguous; refuse instead of choosing one interpretation.
				return servfail(query), nil, nil
			}
			break
		}
		if next == "" {
			break
		}
		// A complete VPN-provided CNAME chain may end outside the configured
		// suffix: it is flattened here, so the client never publicly resolves
		// that canonical name. An incomplete chain fails instead of escaping.
		if _, valid := dns.IsDomainName(dns.Fqdn(next)); !valid {
			return servfail(query), nil, nil
		}
		current = next
	}
	if len(addresses) == 0 {
		// No address to publish (NODATA/NXDOMAIN): return the answer without
		// unaliased address records the platform would not own.
		out := answer.Copy()
		out.Answer = stripAddressRecords(out.Answer)
		out.Extra = stripAddressRecords(out.Extra)
		out.Ns = stripAddressRecords(out.Ns)
		return out, nil, nil
	}
	if len(addresses) > workeripc.MaxCaptureAliases {
		return servfail(query), nil, nil
	}
	aliasTTL := ttl
	if aliasTTL == 0 {
		// A zero-TTL answer can serve the immediate connection but must never be
		// advertised as cacheable.
		aliasTTL = 1
	}
	if aliasTTL > workeripc.MaxCaptureAliasTTL {
		aliasTTL = workeripc.MaxCaptureAliasTTL
	}
	reply := new(dns.Msg).SetReply(query)
	reply.RecursionAvailable = true
	aliases := make([]workeripc.DNSAlias, 0, len(addresses))
	for _, record := range addresses {
		ip, ok := netip.AddrFromSlice(record.A.To4())
		if !ok {
			return servfail(query), nil, nil
		}
		dialName, ok := authorize(original, ip)
		if !ok {
			// The share declared the name but not this address for TCP: never
			// hand the application an address the session cannot dial.
			return servfail(query), nil, nil
		}
		alias, err := m.allocate(original, ip, dialName, time.Duration(aliasTTL)*time.Second)
		if err != nil {
			return nil, nil, err
		}
		reply.Answer = append(reply.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: ttl},
			A:   net.IP(alias.AsSlice()),
		})
		aliases = append(aliases, workeripc.DNSAlias{Address: alias.String(), Original: ip.Unmap().String(), TTL: aliasTTL})
	}
	return reply, aliases, nil
}
