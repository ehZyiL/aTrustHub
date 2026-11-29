// Package capturealias rewrites VPN DNS answers into a synthetic range owned by
// one session and remembers which original destination every alias stands for.
//
// The platform still allocates and publishes the prefix. This package only
// allocates addresses inside that prefix; it never installs routes and never
// grants a destination that the session did not authorize first.
//
// The worker-side implementation in
// third_party/zju-connect/internal/desktop/capture_alias.go is the reference
// for these semantics. TestCaptureAlias* pins the shared contract, and
// scripts/buildtool verifies the worker's batch/TTL literals against
// workeripc.MaxCaptureAliases/MaxCaptureAliasTTL so the two cannot drift
// silently.
package capturealias

import (
	"errors"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/ehzyil/connect-hub/internal/workeripc"
)

var (
	// ErrNoAlias means the address does not belong to this session's prefix.
	ErrNoAlias = errors.New("目标不是本会话分配的内网映射地址")
	// ErrAliasExpired means the address was allocated but its answer lifetime
	// has passed; a new DNS answer must be requested.
	ErrAliasExpired = errors.New("内网映射地址已过期，请重新解析域名")
)

const aliasReuseDelay = time.Duration(workeripc.CaptureAliasReuseDelaySeconds) * time.Second
const invalidationHold = time.Duration(workeripc.MaxCaptureAliasTTL)*time.Second + aliasReuseDelay

// Target is the destination an alias stands for. Name is the host that must be
// dialed: the declared domain when a domain rule authorized the answer, or the
// original address when only an IP rule did.
type Target struct {
	Name     string
	Original netip.Addr
	Expires  time.Time
	reusable time.Time
}

// Mapping is one session's alias table. It is safe for concurrent use.
type Mapping struct {
	prefix      netip.Prefix
	first, last uint32
	now         func() time.Time

	mu      sync.Mutex
	next    uint32
	byKey   map[string]netip.Addr
	byAlias map[netip.Addr]Target
}

// New validates a platform-assigned prefix and returns an empty mapping.
func New(prefix string) (*Mapping, error) {
	return newMapping(prefix, time.Now)
}

func newMapping(prefix string, now func() time.Time) (*Mapping, error) {
	p, err := netip.ParsePrefix(prefix)
	if err != nil || p != p.Masked() || !p.Addr().Is4() || p.Bits() < 20 || p.Bits() > 24 ||
		!netip.MustParsePrefix(workeripc.CaptureAliasBlock).Contains(p.Addr()) ||
		p.Overlaps(netip.MustParsePrefix("198.18.0.0/16")) {
		return nil, errors.New("内网 DNS 映射池无效")
	}
	base := addrUint32(p.Addr())
	size := uint32(1) << (32 - p.Bits())
	if size <= 2 {
		return nil, errors.New("内网 DNS 映射池过小")
	}
	return &Mapping{
		prefix: p, first: base + 1, last: base + size - 2, now: now,
		next:    base + 1,
		byKey:   map[string]netip.Addr{},
		byAlias: map[netip.Addr]Target{},
	}, nil
}

// Prefix returns the platform-assigned prefix this mapping allocates from.
func (m *Mapping) Prefix() string { return m.prefix.String() }

// Owns reports whether addr is inside this mapping's prefix.
func (m *Mapping) Owns(addr netip.Addr) bool {
	return addr.Is4() && m.prefix.Contains(addr)
}

// Lookup resolves a synthetic address to its dial target.
func (m *Mapping) Lookup(addr netip.Addr) (Target, error) {
	if !m.Owns(addr) {
		return Target{}, ErrNoAlias
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.byAlias[addr]
	if !ok {
		return Target{}, ErrNoAlias
	}
	if !m.now().Before(t.Expires) {
		return Target{}, ErrAliasExpired
	}
	return t, nil
}

// Invalidate expires every published alias without making its address
// available for reuse. Platform DNS caches may still contain those addresses.
func (m *Mapping) Invalidate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for alias, target := range m.byAlias {
		target.Expires = now
		target.reusable = now.Add(invalidationHold)
		m.byAlias[alias] = target
	}
	m.byKey = map[string]netip.Addr{}
}

func addrUint32(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func uint32Addr(v uint32) netip.Addr {
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

func key(name string, ip netip.Addr) string {
	return strings.TrimSuffix(strings.ToLower(name), ".") + "/" + ip.Unmap().String()
}

// allocate returns a stable alias for domain+ip. It cannot be retargeted while
// a DNS answer or platform retirement record may still be live; after the
// shared reuse delay, both Hub and platform records may recycle the slot.
func (m *Mapping) allocate(domain string, ip netip.Addr, dialName string, ttl time.Duration) (netip.Addr, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked()
	k := key(domain, ip) + "/" + strings.TrimSuffix(strings.ToLower(dialName), ".")
	if alias, ok := m.byKey[k]; ok {
		t := m.byAlias[alias]
		expires := m.now().Add(ttl)
		if expires.After(t.Expires) {
			t.Expires = expires
			t.reusable = expires.Add(aliasReuseDelay)
			m.byAlias[alias] = t
		}
		return alias, nil
	}
	for tries := uint32(0); tries < m.last-m.first+1; tries++ {
		v := m.next
		m.next++
		if m.next > m.last {
			m.next = m.first
		}
		alias := uint32Addr(v)
		if _, used := m.byAlias[alias]; used {
			continue
		}
		expires := m.now().Add(ttl)
		m.byAlias[alias] = Target{Name: dialName, Original: ip.Unmap(), Expires: expires, reusable: expires.Add(aliasReuseDelay)}
		m.byKey[k] = alias
		return alias, nil
	}
	return netip.Addr{}, errors.New("内网 DNS 映射池已用尽，请重新登录该网关")
}

func (m *Mapping) sweepLocked() {
	now := m.now()
	for alias, target := range m.byAlias {
		if now.Before(target.reusable) {
			continue
		}
		delete(m.byAlias, alias)
	}
	for k, alias := range m.byKey {
		if _, exists := m.byAlias[alias]; !exists {
			delete(m.byKey, k)
		}
	}
}
