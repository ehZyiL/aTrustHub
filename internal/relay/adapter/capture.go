package adapter

import (
	"context"
	"errors"
	"net"
	"net/netip"

	"github.com/ehzyil/connect-hub/internal/capturealias"
	"github.com/ehzyil/connect-hub/internal/routing"
	"github.com/ehzyil/connect-hub/internal/workeripc"
	"github.com/miekg/dns"
)

// tcpRule reports whether a share rule can authorize TCP. The port is checked
// when the connection is opened; at DNS time only the existence of a usable
// TCP range can be proven.
func tcpRule(protocol string, min, max int) bool {
	return (protocol == "tcp" || protocol == "all") && min > 0 && max >= min && max <= 65535
}

// relayAuthorizer narrows a share snapshot to the TCP answers an application
// may be handed. A domain answer keeps the domain as its dial identity, because
// the sharing host authorizes domain rules by name; an address-only rule keeps
// the address.
func relayAuthorizer(resources *workeripc.ResourceSnapshot) capturealias.AuthorizeFunc {
	return func(domain string, ip netip.Addr) (string, bool) {
		if resources == nil {
			return "", false
		}
		for _, r := range resources.DomainRules {
			if tcpRule(r.Protocol, r.PortMin, r.PortMax) && routing.DomainSpecificity(r.Domain, domain) > 0 {
				return domain, true
			}
		}
		target := ip.Unmap()
		if !target.Is4() {
			return "", false
		}
		for _, r := range resources.IPRules {
			if !tcpRule(r.Protocol, r.PortMin, r.PortMax) {
				continue
			}
			lo, e1 := netip.ParseAddr(r.Min)
			hi, e2 := netip.ParseAddr(r.Max)
			if e1 != nil || e2 != nil {
				continue
			}
			lo, hi = lo.Unmap(), hi.Unmap()
			if lo.Is4() && hi.Is4() && lo.Compare(target) <= 0 && hi.Compare(target) >= 0 {
				return target.String(), true
			}
		}
		return "", false
	}
}

// ExchangeMappedDNS answers through the share's scoped resolver and rewrites A
// records into the platform-owned session prefix. The returned aliases are the
// only addresses the platform is allowed to publish; an answer the share cannot
// authorize for TCP is refused instead of leaking a real internal address.
func (s *relaySession) ExchangeMappedDNS(ctx context.Context, packet []byte, prefix string) (workeripc.Message, error) {
	if s.closed.Load() {
		return workeripc.Message{}, net.ErrClosed
	}
	query, err := capturealias.ParseQuery(packet)
	if err != nil {
		return workeripc.Message{}, err
	}
	raw, err := s.ExchangeDNS(ctx, packet)
	if err != nil {
		return workeripc.Message{}, err
	}
	answer := new(dns.Msg)
	if len(raw) > workeripc.MaxDNSMessage || answer.Unpack(raw) != nil {
		return workeripc.Message{}, errors.New("VPN DNS 返回了无效的应答")
	}
	if err := capturealias.VerifyAnswer(query, answer); err != nil {
		return workeripc.Message{}, err
	}
	m, err := s.aliasMapping(prefix)
	if err != nil {
		return workeripc.Message{}, err
	}
	s.mu.RLock()
	resources := s.raw
	s.mu.RUnlock()
	reply, aliases, err := m.Rewrite(query, answer, relayAuthorizer(resources))
	if err != nil {
		return workeripc.Message{}, err
	}
	packed, err := reply.Pack()
	if err != nil {
		return workeripc.Message{}, errors.New("VPN DNS 应答无法编码")
	}
	if len(packed) > workeripc.MaxDNSMessage {
		return workeripc.Message{}, errors.New("VPN DNS 应答超过大小上限")
	}
	return workeripc.Message{Type: "dns_result", DNS: packed, DNSAliases: aliases}, nil
}

// aliasMapping binds one capture prefix to the session. The platform cannot
// change the prefix without a new session: cached answers from the old pool
// must never point into a range that now belongs to another gateway.
func (s *relaySession) aliasMapping(prefix string) (*capturealias.Mapping, error) {
	s.aliasMu.Lock()
	defer s.aliasMu.Unlock()
	if s.aliases == nil {
		m, err := capturealias.New(prefix)
		if err != nil {
			return nil, err
		}
		s.aliases = m
		return m, nil
	}
	if s.aliases.Prefix() != prefix {
		return nil, errors.New("内网 DNS 映射池不能在同一会话内更换，请重新登录该网关")
	}
	return s.aliases, nil
}

// dialTarget restores the original destination when the platform hands the
// session a synthetic address. Unknown or expired aliases fail instead of
// dialing an address the share never authorized.
func (s *relaySession) dialTarget(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return "", errors.New("目标必须包含端口")
	}
	ip, perr := netip.ParseAddr(host)
	if perr != nil {
		return addr, nil
	}
	s.aliasMu.Lock()
	m := s.aliases
	s.aliasMu.Unlock()
	if m == nil || !m.Owns(ip.Unmap()) {
		return addr, nil
	}
	target, err := m.Lookup(ip.Unmap())
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(target.Name, port), nil
}
