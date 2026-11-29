package androidcore

import (
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/ehzyil/connect-hub/internal/coreipc"
	relay "github.com/ehzyil/connect-hub/internal/relay/contract"
	"github.com/ehzyil/connect-hub/internal/relay/discovery"
)

const (
	// maxShareCandidates bounds one host snapshot. An Android device exposes a
	// handful of LAN networks at most; a larger list is not a snapshot.
	maxShareCandidates = 8
	// maxCandidateNameBytes bounds the kernel interface name carried over IPC.
	maxCandidateNameBytes = 32
)

// ErrShareCandidatesInvalid reports a candidate list that failed validation. It
// is a refusal, not a state: the previous snapshot stays in force.
var ErrShareCandidatesInvalid = errors.New("局域网候选不合法")

// ShareCandidate is one LAN address reported by the host. The handle is the
// Android Network identity, so a rebuild of the same address on another network
// is a different candidate. Prefix is the on-link prefix length.
type ShareCandidate struct {
	Handle    int64  `json:"handle"`
	Interface string `json:"interface"`
	IPv4      string `json:"ipv4"`
	Prefix    int    `json:"prefix"`
}

// ShareCandidateSnapshot is the complete LAN view of one host run. An empty list
// is meaningful: the LAN is gone.
type ShareCandidateSnapshot struct {
	RunID      string           `json:"runId"`
	Generation uint64           `json:"generation"`
	Candidates []ShareCandidate `json:"candidates"`
}

// ShareNetwork is the Android NetworkProvider. It carries the host's snapshots
// and enforces the invariants the relay controller relies on: only up, private,
// non-loopback IPv4 addresses, one current run and one monotonic LAN generation.
type ShareNetwork struct {
	mu         sync.Mutex
	runID      string
	generation uint64
	identity   string
	lan        []relay.Interface
	advertise  []discovery.Interface
	onChange   func()
}

// NewShareNetwork binds the provider to one core run. onChange fires whenever a
// new generation replaces the previous one, so a share can be invalidated before
// the old instance keeps serving a stale network.
func NewShareNetwork(runID string, onChange func()) *ShareNetwork {
	return &ShareNetwork{runID: runID, onChange: onChange}
}

// LANCandidates implements relay.NetworkProvider. The returned slice is a copy:
// the controller must never observe a partially applied snapshot.
func (n *ShareNetwork) LANCandidates() []relay.Interface {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]relay.Interface(nil), n.lan...)
}

// DiscoveryInterfaces returns the same snapshot in the DNS-SD shape. Only the
// interface the share actually bound is published.
func (n *ShareNetwork) DiscoveryInterfaces() []discovery.Interface {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]discovery.Interface(nil), n.advertise...)
}

// Generation is the LAN generation currently in force.
func (n *ShareNetwork) Generation() uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.generation
}

// Identity is a stable description of the current candidate set. Two snapshots
// with the same identity differ only in the generation counter.
func (n *ShareNetwork) Identity() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.identity
}

// Has reports whether ipv4 is a current candidate. A resume checks this before
// asking the controller to reuse a persisted address.
func (n *ShareNetwork) Has(ipv4 string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, cand := range n.lan {
		if cand.IPv4 == ipv4 {
			return true
		}
	}
	return false
}

// Interface returns the candidate with the given name.
func (n *ShareNetwork) Interface(name string) (discovery.Interface, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, iface := range n.advertise {
		if iface.Name == name {
			return iface, true
		}
	}
	return discovery.Interface{}, false
}

// InterfaceByAddress finds the candidate the controller actually bound. It is
// the fallback when the recorded interface name no longer matches the host's
// current view (the address is what the certificate pins).
func (n *ShareNetwork) InterfaceByAddress(ipv4 string) (discovery.Interface, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, iface := range n.advertise {
		if iface.IPv4 == ipv4 {
			return iface, true
		}
	}
	return discovery.Interface{}, false
}

// Names lists the current candidate interface names, for bounded diagnostics.
func (n *ShareNetwork) Names() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	names := make([]string, 0, len(n.advertise))
	for _, iface := range n.advertise {
		names = append(names, iface.Name+" / "+iface.IPv4)
	}
	return names
}

// Update applies one complete host snapshot. A stale run, a replayed generation
// or an invalid candidate list is refused without touching the current state, so
// a late host message can never revive an old network.
func (n *ShareNetwork) Update(s ShareCandidateSnapshot) (bool, error) {
	if n == nil {
		return false, ErrShareCandidatesInvalid
	}
	if s.RunID == "" || s.RunID != n.runID {
		// Another process generation owns this snapshot.
		return false, coreipc.ErrStale
	}
	if s.Generation == 0 {
		return false, ErrShareCandidatesInvalid
	}
	if len(s.Candidates) > maxShareCandidates {
		return false, ErrShareCandidatesInvalid
	}
	lan := make([]relay.Interface, 0, len(s.Candidates))
	advertise := make([]discovery.Interface, 0, len(s.Candidates))
	identities := make([]string, 0, len(s.Candidates))
	seen := make(map[string]bool, len(s.Candidates))
	seenIP := make(map[string]bool, len(s.Candidates))
	for _, cand := range s.Candidates {
		_, subnet, err := validateShareCandidate(cand)
		if err != nil {
			return false, err
		}
		if seen[cand.Interface] || seenIP[cand.IPv4] {
			// Two candidates sharing a name or address cannot be told apart by
			// the controller or the publisher.
			return false, ErrShareCandidatesInvalid
		}
		seen[cand.Interface], seenIP[cand.IPv4] = true, true
		lan = append(lan, relay.Interface{Name: cand.Interface, IPv4: cand.IPv4})
		advertise = append(advertise, discovery.Interface{Name: cand.Interface, IPv4: cand.IPv4, Subnet: subnet})
		identities = append(identities, strings.Join([]string{
			cand.Interface, cand.IPv4, strconv.Itoa(cand.Prefix), strconv.FormatInt(cand.Handle, 10),
		}, ":"))
	}
	sort.Strings(identities)
	identity := strings.Join(identities, ",")

	n.mu.Lock()
	if s.Generation < n.generation {
		n.mu.Unlock()
		return false, coreipc.ErrStale
	}
	if s.Generation == n.generation {
		if identity == n.identity {
			n.mu.Unlock()
			return false, nil
		}
		// A different snapshot cannot reuse a generation: that would let a
		// delayed host message overwrite the current network.
		n.mu.Unlock()
		return false, coreipc.ErrStale
	}
	n.generation, n.identity, n.lan, n.advertise = s.Generation, identity, lan, advertise
	changed := n.onChange
	n.mu.Unlock()
	if changed != nil {
		changed()
	}
	return true, nil
}

// validateShareCandidate enforces the LAN shape. The address must be private
// RFC1918 IPv4 and a usable host address of its own prefix; cellular 10/8
// addresses are not provably LAN, which is why the host reports only Wi-Fi and
// Ethernet candidates and this layer still rejects anything unusable.
func validateShareCandidate(c ShareCandidate) (ip, subnet string, err error) {
	if c.Handle <= 0 || c.Prefix < 1 || c.Prefix > 32 {
		return "", "", ErrShareCandidatesInvalid
	}
	if len(c.Interface) == 0 || len(c.Interface) > maxCandidateNameBytes {
		return "", "", ErrShareCandidatesInvalid
	}
	for _, r := range c.Interface {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.' || r == ':' {
			continue
		}
		return "", "", ErrShareCandidatesInvalid
	}
	parsed := net.ParseIP(c.IPv4)
	if parsed == nil || parsed.To4() == nil {
		return "", "", ErrShareCandidatesInvalid
	}
	ip4 := parsed.To4()
	if ip4[0] == 127 || ip4.IsUnspecified() || ip4.IsMulticast() {
		return "", "", ErrShareCandidatesInvalid
	}
	if !privateIPv4(ip4) {
		return "", "", ErrShareCandidatesInvalid
	}
	_, network, maskErr := net.ParseCIDR(c.IPv4 + "/" + strconv.Itoa(c.Prefix))
	if maskErr != nil {
		return "", "", ErrShareCandidatesInvalid
	}
	if !network.Contains(ip4) {
		return "", "", ErrShareCandidatesInvalid
	}
	if c.Prefix <= 30 {
		// Reject the subnet and broadcast addresses: nothing may bind there.
		networkIP := network.IP.To4()
		broadcast := make(net.IP, len(networkIP))
		for i := range networkIP {
			broadcast[i] = networkIP[i] | ^network.Mask[i]
		}
		if ip4.Equal(networkIP) || ip4.Equal(broadcast) {
			return "", "", ErrShareCandidatesInvalid
		}
	}
	return c.IPv4, network.String(), nil
}

// privateIPv4 is the RFC1918 test the relay contract and model use.
func privateIPv4(ip net.IP) bool {
	if len(ip) != 4 {
		return false
	}
	return ip[0] == 10 ||
		ip[0] == 172 && ip[1]&0xf0 == 16 ||
		ip[0] == 192 && ip[1] == 168
}
