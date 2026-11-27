package vpn

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/dnsmapping"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/workeripc"
	"github.com/miekg/dns"
)

type aTrustAlias struct {
	domain, original string
	expires          time.Time
}

// One session keeps one pool. Addresses are never rebound to another domain
// or destination during that session, even after an entry's TTL expires.
type aTrustAliases struct {
	mu      sync.Mutex
	prefix  netip.Prefix
	next    netip.Addr
	byPair  map[string]string
	byAlias map[string]aTrustAlias
}

func (a *aTrustAliases) configure(raw string, resources *workeripc.ResourceSnapshot) error {
	prefix, err := netip.ParsePrefix(raw)
	if err != nil || !dnsmapping.ValidPrefix(prefix) {
		return errors.New("invalid aTrust mapping prefix")
	}
	if a.prefix.IsValid() {
		if a.prefix != prefix {
			return errors.New("aTrust mapping pool cannot change during a session")
		}
		return nil
	}
	if resources != nil {
		for _, rule := range resources.IPRules {
			lo, e1 := netip.ParseAddr(rule.Min)
			hi, e2 := netip.ParseAddr(rule.Max)
			if e1 != nil || e2 != nil || prefix.Contains(lo) || prefix.Contains(hi) || lo.Is4() && lo.Compare(prefix.Addr()) <= 0 && hi.Compare(prefix.Addr()) >= 0 {
				return errors.New("aTrust mapping prefix conflicts with a resource")
			}
		}
	}
	a.prefix, a.next = prefix, prefix.Addr().Next()
	a.byPair, a.byAlias = make(map[string]string), make(map[string]aTrustAlias)
	return nil
}

func canonicalDNSName(value string) string { return strings.TrimSuffix(strings.ToLower(value), ".") }

// completeMappedAddresses accepts only a complete VPN-provided CNAME/A chain.
// No public resolver is consulted to complete or publish an internal alias.
func completeMappedAddresses(query, response *dns.Msg) ([]netip.Addr, uint32, error) {
	name := canonicalDNSName(query.Question[0].Name)
	ttl := uint32(60)
	seen := make(map[string]bool)
	for range 16 {
		if seen[name] {
			break
		}
		seen[name] = true
		next := ""
		var addresses []netip.Addr
		for _, rr := range response.Answer {
			if canonicalDNSName(rr.Header().Name) != name {
				continue
			}
			switch record := rr.(type) {
			case *dns.CNAME:
				target, err := routing.NormalizeHost(record.Target)
				if err != nil || next != "" && next != target {
					return nil, 0, errors.New("invalid VPN alias chain")
				}
				next = target
				ttl = min(ttl, record.Hdr.Ttl)
			case *dns.A:
				ip, ok := netip.AddrFromSlice(record.A.To4())
				if !ok || !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || netip.MustParsePrefix("198.18.0.0/15").Contains(ip) {
					return nil, 0, errors.New("invalid VPN mapped IPv4 destination")
				}
				addresses = append(addresses, ip)
				ttl = min(ttl, record.Hdr.Ttl)
			}
		}
		if len(addresses) > 0 {
			if next != "" || len(addresses) > 32 {
				return nil, 0, errors.New("ambiguous or excessive VPN addresses")
			}
			return addresses, ttl, nil
		}
		if next == "" {
			if len(seen) == 1 {
				return nil, ttl, nil
			}
			break
		}
		name = next
	}
	return nil, 0, errors.New("incomplete VPN alias chain")
}

func (s *zjuSession) ExchangeMappedDNS(ctx context.Context, packet []byte, rawPrefix string) (workeripc.Message, error) {
	if s.closed.Load() {
		return workeripc.Message{}, net.ErrClosed
	}
	query := new(dns.Msg)
	if len(packet) > workeripc.MaxDNSMessage || query.Unpack(packet) != nil || query.Response || query.Opcode != dns.OpcodeQuery ||
		len(query.Question) != 1 || query.Question[0].Qclass != dns.ClassINET || query.IsTsig() != nil {
		return workeripc.Message{}, errors.New("invalid mapped DNS query")
	}
	response := new(dns.Msg).SetReply(query)
	response.RecursionAvailable = true
	if !s.resolver.MustUseVPNDNS(query.Question[0].Name) {
		response.Rcode = dns.RcodeRefused
	} else if query.Question[0].Qtype != dns.TypeA {
		// IPv6 and address hints must not escape capture through another stack.
		switch query.Question[0].Qtype {
		case dns.TypeAAAA, dns.TypeHTTPS, dns.TypeSVCB:
		default:
			response.Rcode = dns.RcodeRefused
		}
	} else {
		ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
		defer cancel()
		resolved, err := s.resolver.ExchangeInternal(ctx, query)
		if err != nil {
			return workeripc.Message{}, err
		}
		if resolved == nil || !resolved.Response || resolved.Id != query.Id || len(resolved.Question) != 1 || resolved.Question[0] != query.Question[0] || resolved.Truncated {
			return workeripc.Message{}, errors.New("invalid VPN DNS response")
		}
		response.Rcode = resolved.Rcode
		if resolved.Rcode == dns.RcodeSuccess {
			addresses, ttl, err := completeMappedAddresses(query, resolved)
			if err != nil {
				return workeripc.Message{}, err
			}
			name, err := routing.NormalizeHost(query.Question[0].Name)
			if err != nil {
				return workeripc.Message{}, err
			}
			s.aliases.mu.Lock()
			defer s.aliases.mu.Unlock()
			if err := s.aliases.configure(rawPrefix, s.info.Resources); err != nil {
				return workeripc.Message{}, err
			}
			var aliases []workeripc.DNSAlias
			for _, real := range addresses {
				pair := name + "/" + real.String()
				alias := s.aliases.byPair[pair]
				if alias == "" {
					if !s.aliases.prefix.Contains(s.aliases.next) || !s.aliases.prefix.Contains(s.aliases.next.Next()) {
						return workeripc.Message{}, errors.New("aTrust mapping pool exhausted")
					}
					alias = s.aliases.next.String()
					s.aliases.next = s.aliases.next.Next()
					s.aliases.byPair[pair] = alias
				}
				lifetime := max(ttl, 1)
				entry := aTrustAlias{domain: name, original: real.String(), expires: time.Now().Add(time.Duration(lifetime) * time.Second)}
				if old := s.aliases.byAlias[alias]; old.expires.After(entry.expires) {
					entry.expires = old.expires
				}
				s.aliases.byAlias[alias] = entry
				response.Answer = append(response.Answer, &dns.A{Hdr: dns.RR_Header{Name: query.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: ttl}, A: net.ParseIP(alias).To4()})
				aliases = append(aliases, workeripc.DNSAlias{Address: alias, Original: real.String(), TTL: lifetime})
			}
			if s.closed.Load() || ctx.Err() != nil {
				return workeripc.Message{}, net.ErrClosed
			}
			packed, err := response.Pack()
			return workeripc.Message{DNS: packed, DNSAliases: aliases}, err
		}
	}
	packed, err := response.Pack()
	return workeripc.Message{DNS: packed}, err
}

// DialMappedVPN is reached only after Manager acquired a confirmed alias and
// checked its live session identity. It restores the domain context for the
// kernel's final port/protocol ACL check; it never changes raw IP authority.
func (s *zjuSession) DialMappedVPN(ctx context.Context, network, address, originalAddress string) (net.Conn, error) {
	if s.closed.Load() || network != "tcp" && network != "tcp4" {
		return nil, ErrStrictVPNUnavailable
	}
	host, port, err := net.SplitHostPort(address)
	name, originalPort, originalErr := net.SplitHostPort(originalAddress)
	normalized, nameErr := routing.NormalizeHost(name)
	p, portErr := strconv.Atoi(port)
	if err != nil || originalErr != nil || nameErr != nil || originalPort != port || portErr != nil || p < 1 || p > 65535 {
		return nil, ErrStrictVPNUnavailable
	}
	s.aliases.mu.Lock()
	entry, found := s.aliases.byAlias[host]
	s.aliases.mu.Unlock()
	if !found || entry.domain != normalized || !time.Now().Before(entry.expires) {
		return nil, errors.New("aTrust mapped identity expired or changed")
	}
	ctx = s.resolver.DomainContext(ctx, entry.domain)
	return s.dialer.DialVPNIPPort(ctx, "tcp", net.JoinHostPort(entry.original, port))
}
